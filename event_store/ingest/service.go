package ingest

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"sync/atomic"

	"github.com/solidtrace/event_store/ingest/normalise"
	"github.com/solidtrace/event_store/models"
	"github.com/solidtrace/event_store/pkg/clock"
	"github.com/solidtrace/event_store/pkg/logger"
)

var (
	ErrInvalidEnvelope   = errors.New("invalid envelope format")
	ErrInvalidItemHeader = errors.New("invalid item header")
	ErrInvalidEventJSON  = errors.New("invalid event JSON")
	ErrOverloaded        = errors.New("server overloaded")
)

type Service struct {
	events       EventWriter
	notifyEvents func(projectID uint32)
	logs         LogWriter
	notifyLogs   func(projectID uint32)
	transactions TransactionWriter
	notifySpans  func(projectID uint32)
	clock        clock.Clock
	retention    Retention

	waiting    atomic.Int64
	maxWaiting int64

	counts *ingestCounts
}

type Config struct {
	Events       EventWriter
	Logs         LogWriter
	NotifyEvents func(projectID uint32)
	NotifyLogs   func(projectID uint32)
	Transactions TransactionWriter
	NotifySpans  func(projectID uint32)
	Clock        clock.Clock
	Retention    Retention
	MaxWaiting   int
	IngestCounts IngestCountsWriter
}

func NewService(cfg Config) *Service {
	return &Service{
		events:       cfg.Events,
		notifyEvents: cfg.NotifyEvents,
		logs:         cfg.Logs,
		notifyLogs:   cfg.NotifyLogs,
		transactions: cfg.Transactions,
		notifySpans:  cfg.NotifySpans,
		clock:        cfg.Clock,
		retention:    cfg.Retention,
		maxWaiting:   int64(cfg.MaxWaiting),
		counts:       &ingestCounts{writer: cfg.IngestCounts, seconds: map[projectSecond]*models.IngestCount{}},
	}
}

type Body struct {
	Wire int
	read func() ([]byte, error)
}

func EncodedBody(wire int, decode func() ([]byte, error)) Body {
	return Body{Wire: wire, read: decode}
}

func RawBody(body []byte) Body {
	return Body{Wire: len(body), read: func() ([]byte, error) { return body, nil }}
}

func (b Body) Read() ([]byte, error) {
	return b.read()
}

func (s *Service) IngestStore(projectID uint32, body Body) error {
	if !s.enterGate() {
		return ErrOverloaded
	}
	defer s.leaveGate()

	rawJSON, err := body.Read()
	if err != nil {
		return err
	}
	if !json.Valid(rawJSON) {
		return ErrInvalidEventJSON
	}
	return s.writeEvent(projectID, rawJSON)
}

func (s *Service) IngestEnvelope(projectID uint32, body Body) error {
	if !s.enterGate() {
		return ErrOverloaded
	}
	defer s.leaveGate()

	envelope, err := body.Read()
	if err != nil {
		return err
	}
	items, err := readEnvelope(envelope)
	if err != nil {
		return err
	}
	if items.hasEvent && !json.Valid(items.event) {
		return ErrInvalidEventJSON
	}

	if items.hasEvent {
		if err := s.writeEvent(projectID, items.event); err != nil {
			return err
		}
	}
	if len(items.logs) > 0 {
		records, dropped := sentryLogRecords(items.logs)
		received := 0
		for _, payload := range items.logs {
			received += len(payload)
		}
		request := models.IngestCount{BytesReceived: int64(received), BytesOnWire: int64(body.Wire * received / max(len(envelope), 1))}
		if _, err := s.storeLogs(projectID, records, dropped, request, normalise.Sentry); err != nil {
			if !items.hasEvent {
				return err
			}
			logger.L.Error("Dropping an envelope's Logs, as its Event is stored",
				"project_id", projectID, "logs", len(records), "error", err)
		}
	}
	if len(items.transactions) > 0 && s.transactions != nil {
		if err := s.storeTransactions(projectID, items); err != nil {
			if !items.hasEvent && len(items.logs) == 0 {
				return err
			}
			logger.L.Error("Dropping an envelope's Transactions, as its other items are stored",
				"project_id", projectID, "transactions", len(items.transactions), "error", err)
		}
	}
	return nil
}

func (s *Service) storeTransactions(projectID uint32, items envelopeItems) error {
	var transactions []models.Transaction
	var counted models.IngestCount
	for _, payload := range items.transactions {
		if object, ok := jsonObject(payload); ok {
			transactions = append(transactions, models.Transaction{SampleRate: items.sampleRate, Payload: bytes.Clone(payload)})
			counted.SpansReceived += 1 + spansIn(object)
			counted.SpanBytesReceived += int64(len(payload))
		}
	}
	if len(transactions) == 0 {
		return nil
	}
	receivedAt := s.clock.Now().UTC()
	s.counts.count(projectID, receivedAt, counted)
	if err := s.transactions.WriteTransactionBatch(projectID, transactions, receivedAt); err != nil {
		return fmt.Errorf("write transaction batch: %w", err)
	}
	if s.notifySpans != nil {
		s.notifySpans(projectID)
	}
	return nil
}

func spansIn(transaction map[string]json.RawMessage) int64 {
	var spans []json.RawMessage
	if json.Unmarshal(transaction["spans"], &spans) != nil {
		return 0
	}
	return int64(len(spans))
}

type envelopeItems struct {
	hasEvent     bool
	event        []byte
	logs         [][]byte
	transactions [][]byte
	sampleRate   float64
}

func sampleRateOf(header map[string]json.RawMessage) float64 {
	var dsc struct {
		SampleRate json.RawMessage `json:"sample_rate"`
	}
	if json.Unmarshal(header["trace"], &dsc) != nil {
		return 1
	}
	raw := bytes.Trim(dsc.SampleRate, `"`)
	rate, err := strconv.ParseFloat(string(raw), 64)
	if err != nil || !(rate > 0 && rate <= 1) {
		return 1
	}
	return rate
}

// See https://develop.sentry.dev/sdk/data-model/envelopes/
//
//	Envelope = Headers { "\n" Item } [ "\n" ]
//	Item     = Headers "\n" Payload
//
// An item header with a "length" field owns exactly that many payload bytes,
// newlines included; without one, the payload runs to the next newline.
func readEnvelope(envelope []byte) (envelopeItems, error) {
	var items envelopeItems
	envelopeHeader, rest, _ := bytes.Cut(envelope, newline)
	var headers map[string]json.RawMessage
	if err := json.Unmarshal(envelopeHeader, &headers); err != nil {
		return items, ErrInvalidEnvelope
	}
	items.sampleRate = sampleRateOf(headers)

	for len(rest) > 0 {
		if rest[0] == '\n' {
			rest = rest[1:]
			continue
		}

		line, after, _ := bytes.Cut(rest, newline)
		var itemHeader struct {
			Type   string `json:"type"`
			Length *int   `json:"length"`
		}
		if err := json.Unmarshal(line, &itemHeader); err != nil || itemHeader.Type == "" {
			return items, ErrInvalidItemHeader
		}

		var payload []byte
		if itemHeader.Length != nil {
			length := *itemHeader.Length
			if length < 0 || length > len(after) {
				return items, ErrInvalidEnvelope
			}
			payload, after = after[:length], after[length:]
			if len(after) > 0 {
				if after[0] != '\n' {
					return items, ErrInvalidEnvelope
				}
				after = after[1:]
			}
		} else {
			payload, after, _ = bytes.Cut(after, newline)
		}
		rest = after

		switch {
		case itemHeader.Type == "event" && !items.hasEvent:
			items.hasEvent, items.event = true, payload
		case itemHeader.Type == "log":
			items.logs = append(items.logs, payload)
		case itemHeader.Type == "transaction":
			items.transactions = append(items.transactions, payload)
		}
	}

	return items, nil
}

var newline = []byte("\n")

func (s *Service) writeEvent(projectID uint32, rawJSON []byte) error {
	event := models.Event{
		ProjectID: projectID,
		RawJSON:   bytes.Clone(rawJSON), // rawJSON is fasthttp's request buffer, reused after the handler returns
	}

	if err := s.events.WriteEvent(&event); err != nil {
		return fmt.Errorf("write event: %w", err)
	}
	s.notifyEvents(projectID)
	return nil
}

func (s *Service) enterGate() bool {
	if s.waiting.Add(1) > s.maxWaiting {
		s.waiting.Add(-1)
		return false
	}
	return true
}

func (s *Service) leaveGate() {
	s.waiting.Add(-1)
}

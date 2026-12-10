package ingest

import (
	"bytes"
	"encoding/json"
	"fmt"

	"github.com/google/uuid"
	"github.com/solidtrace/event_store/ingest/normalise"
	"github.com/solidtrace/event_store/models"
)

type LogCounts struct {
	Accepted  int `json:"accepted"`
	Dropped   int `json:"dropped"`
	Truncated int `json:"truncated"`
}

func (s *Service) IngestLogs(projectID uint32, body Body, ndjson bool) (LogCounts, error) {
	if !s.enterGate() {
		s.counts.count(projectID, s.clock.Now(), models.IngestCount{RequestsOverloaded: 1})
		return LogCounts{}, ErrOverloaded
	}
	defer s.leaveGate()

	raw, err := body.Read()
	if err != nil {
		return LogCounts{}, err
	}
	objects, dropped := logObjects(raw, ndjson)
	request := models.IngestCount{BytesReceived: int64(len(raw)), BytesOnWire: int64(body.Wire)}
	return s.storeLogs(projectID, objects, dropped, request, normalise.JSON)
}

func (s *Service) storeLogs[R any](
	projectID uint32,
	records []R,
	dropped int,
	request models.IngestCount,
	normaliseLog func(R, normalise.Receipt) (models.Log, normalise.Outcome),
) (LogCounts, error) {
	retentionDays, err := s.retention.LogRetentionDays(projectID)
	if err != nil {
		return LogCounts{}, fmt.Errorf("read retention: %w", err)
	}
	receipt := normalise.Receipt{At: s.clock.Now().UTC(), RetentionDays: retentionDays}

	counts := LogCounts{Dropped: dropped}
	logs := make([]models.Log, 0, len(records))
	for _, record := range records {
		log, outcome := normaliseLog(record, receipt)
		switch outcome {
		case normalise.Dropped:
			counts.Dropped++
			continue
		case normalise.Truncated:
			counts.Truncated++
		}
		id, err := uuid.NewV7()
		if err != nil {
			return LogCounts{}, fmt.Errorf("generate log id: %w", err)
		}
		log.ID = id
		logs = append(logs, log)
	}

	counts.Accepted = len(logs)
	request.Requests = 1
	request.LogsReceived = int64(len(records)+dropped) + request.LogsFiltered
	request.LogsUnreadable = int64(counts.Dropped)
	s.counts.count(projectID, receipt.At, request)
	if len(logs) == 0 {
		return counts, nil
	}
	if err := s.logs.WriteLogBatch(projectID, logs, receipt.At); err != nil {
		return LogCounts{}, fmt.Errorf("write log batch: %w", err)
	}
	s.notifyLogs(projectID)
	return counts, nil
}

// See https://develop.sentry.dev/sdk/telemetry/logs/#log-envelope-item-payload
func sentryLogRecords(payloads [][]byte) (records []map[string]json.RawMessage, dropped int) {
	for _, payload := range payloads {
		var container struct {
			Items []json.RawMessage `json:"items"`
		}
		if json.Unmarshal(payload, &container) != nil {
			continue
		}
		for _, item := range container.Items {
			if record, ok := jsonObject(item); ok {
				records = append(records, record)
			} else {
				dropped++
			}
		}
	}
	return records, dropped
}

func logObjects(body []byte, ndjson bool) (objects []map[string]json.RawMessage, dropped int) {
	keep := func(raw []byte) {
		if object, ok := jsonObject(raw); ok {
			objects = append(objects, object)
		} else {
			dropped++
		}
	}

	if trimmed := bytes.TrimSpace(body); !ndjson && json.Valid(trimmed) {
		if trimmed[0] != '[' {
			keep(trimmed)
			return objects, dropped
		}
		var elements []json.RawMessage
		if err := json.Unmarshal(trimmed, &elements); err != nil {
			return nil, 1
		}
		for _, element := range elements {
			keep(element)
		}
		return objects, dropped
	}

	for line := range bytes.Lines(body) {
		if line = bytes.TrimSpace(line); len(line) > 0 {
			keep(line)
		}
	}
	return objects, dropped
}

func jsonObject(raw []byte) (map[string]json.RawMessage, bool) {
	var object map[string]json.RawMessage
	if err := json.Unmarshal(raw, &object); err != nil || object == nil {
		return nil, false
	}
	return object, true
}

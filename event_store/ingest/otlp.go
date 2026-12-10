package ingest

import (
	"errors"
	"slices"

	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/pdata/plog/plogotlp"
	"go.opentelemetry.io/collector/pdata/pmetric/pmetricotlp"

	"github.com/solidtrace/event_store/captured"
	"github.com/solidtrace/event_store/ingest/normalise"
	"github.com/solidtrace/event_store/models"
)

type OTLPEncoding int

const (
	OTLPProtobuf OTLPEncoding = iota
	OTLPJSON
)

var ErrInvalidOTLP = errors.New("request body is not an OTLP logs export request")

var ErrInvalidOTLPMetrics = errors.New("request body is not an OTLP metrics export request")

type otlpRecord struct {
	resource pcommon.Resource
	scope    pcommon.InstrumentationScope
	record   plog.LogRecord
}

func (r otlpRecord) Attributes() pcommon.Map {
	return r.record.Attributes()
}

type ownAttributed interface {
	Attributes() pcommon.Map
}

func (s *Service) IngestOTLPLogs(projectID uint32, body Body, encoding OTLPEncoding, filter *captured.Filter) (LogCounts, error) {
	request := plogotlp.NewExportRequest()
	records := func() []otlpRecord {
		records := make([]otlpRecord, 0, request.Logs().LogRecordCount())
		for _, resourceLogs := range request.Logs().ResourceLogs().All() {
			for _, scopeLogs := range resourceLogs.ScopeLogs().All() {
				for _, record := range scopeLogs.LogRecords().All() {
					records = append(records, otlpRecord{resourceLogs.Resource(), scopeLogs.Scope(), record})
				}
			}
		}
		return records
	}
	return s.ingestOTLP(projectID, body, encoding, filter, request, ErrInvalidOTLP, records, normaliseOTLP)
}

func (s *Service) IngestOTLPMetrics(projectID uint32, body Body, encoding OTLPEncoding, filter *captured.Filter) (LogCounts, error) {
	request := pmetricotlp.NewExportRequest()
	points := func() []normalise.MetricPoint { return metricPoints(request) }
	return s.ingestOTLP(projectID, body, encoding, filter, request, ErrInvalidOTLPMetrics, points, normalise.OTLPMetric)
}

func metricPoints(request pmetricotlp.ExportRequest) []normalise.MetricPoint {
	points := make([]normalise.MetricPoint, 0, request.Metrics().DataPointCount())
	for _, resourceMetrics := range request.Metrics().ResourceMetrics().All() {
		for _, scopeMetrics := range resourceMetrics.ScopeMetrics().All() {
			for _, metric := range scopeMetrics.Metrics().All() {
				points = normalise.AppendMetricPoints(points, resourceMetrics.Resource(), scopeMetrics.Scope(), metric)
			}
		}
	}
	return points
}

type otlpRequest interface {
	UnmarshalProto(data []byte) error
	UnmarshalJSON(data []byte) error
}

func (s *Service) ingestOTLP[R ownAttributed](
	projectID uint32,
	body Body,
	encoding OTLPEncoding,
	filter *captured.Filter,
	request otlpRequest,
	invalid error,
	records func() []R,
	normaliseLog func(R, normalise.Receipt) (models.Log, normalise.Outcome),
) (LogCounts, error) {
	if !s.enterGate() {
		s.counts.count(projectID, s.clock.Now(), models.IngestCount{RequestsOverloaded: 1})
		return LogCounts{}, ErrOverloaded
	}
	defer s.leaveGate()

	raw, err := body.Read()
	if err != nil {
		return LogCounts{}, err
	}
	counted := models.IngestCount{BytesReceived: int64(len(raw)), BytesOnWire: int64(body.Wire)}
	unmarshal := request.UnmarshalProto
	if encoding == OTLPJSON {
		unmarshal = request.UnmarshalJSON
	}
	if unmarshal(raw) != nil {
		counted.Requests = 1
		s.counts.count(projectID, s.clock.Now(), counted)
		return LogCounts{}, invalid
	}
	sent := records()
	if filter != nil {
		received := len(sent)
		sent = slices.DeleteFunc(sent, func(r R) bool { return !filter.Keeps(repositoryURL(r.Attributes())) })
		counted.LogsFiltered = int64(received - len(sent))
		normaliseRecord := normaliseLog
		normaliseLog = func(record R, receipt normalise.Receipt) (models.Log, normalise.Outcome) {
			receipt.File = otelFile
			return normaliseRecord(record, receipt)
		}
	}
	return s.storeLogs(projectID, sent, 0, counted, normaliseLog)
}

const otelFile = "otel"

func repositoryURL(own pcommon.Map) string {
	value, ok := own.Get("vcs.repository.url.full")
	if !ok || value.Type() != pcommon.ValueTypeStr {
		return ""
	}
	return value.Str()
}

func normaliseOTLP(r otlpRecord, receipt normalise.Receipt) (models.Log, normalise.Outcome) {
	return normalise.OTLP(r.resource, r.scope, r.record, receipt)
}

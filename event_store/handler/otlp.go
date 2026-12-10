package handler

import (
	"fmt"
	"strings"

	"github.com/gofiber/fiber/v2"
	"go.opentelemetry.io/collector/pdata/plog/plogotlp"
	"go.opentelemetry.io/collector/pdata/pmetric/pmetricotlp"

	"github.com/solidtrace/event_store/auth"
	"github.com/solidtrace/event_store/captured"
	"github.com/solidtrace/event_store/ingest"
	"github.com/solidtrace/event_store/pkg/logger"
)

var otlpContentTypes = map[ingest.OTLPEncoding]string{
	ingest.OTLPProtobuf: "application/x-protobuf",
	ingest.OTLPJSON:     "application/json",
}

func (h *IngestHandler) OTLPLogs(c *fiber.Ctx) error {
	return h.ingestLogs(c, true, anyProject, h.storeOTLPLogs)
}

func (h *IngestHandler) OTLPMetrics(c *fiber.Ctx) error {
	return h.ingestLogs(c, true, anyProject, h.storeOTLPMetrics)
}

func (h *IngestHandler) storeOTLPLogs(c *fiber.Ctx, key auth.ProjectKey, body ingest.Body) error {
	return h.storeOTLP(c, key, body, h.ingest.IngestOTLPLogs, func(dropped int) otlpResponse {
		response := plogotlp.NewExportResponse()
		if dropped > 0 {
			partial := response.PartialSuccess()
			partial.SetRejectedLogRecords(int64(dropped))
			partial.SetErrorMessage(fmt.Sprintf("%d log records are over 1 MB, after the per-Log limits, and are not stored", dropped))
		}
		return response
	})
}

func (h *IngestHandler) storeOTLPMetrics(c *fiber.Ctx, key auth.ProjectKey, body ingest.Body) error {
	return h.storeOTLP(c, key, body, h.ingest.IngestOTLPMetrics, func(dropped int) otlpResponse {
		response := pmetricotlp.NewExportResponse()
		if dropped > 0 {
			partial := response.PartialSuccess()
			partial.SetRejectedDataPoints(int64(dropped))
			partial.SetErrorMessage(fmt.Sprintf("%d metric data points are over 1 MB as Logs, after the per-Log limits, and are not stored", dropped))
		}
		return response
	})
}

type otlpResponse interface {
	MarshalProto() ([]byte, error)
	MarshalJSON() ([]byte, error)
}

func (h *IngestHandler) storeOTLP(
	c *fiber.Ctx,
	key auth.ProjectKey,
	body ingest.Body,
	ingestOTLP func(projectID uint32, body ingest.Body, encoding ingest.OTLPEncoding, filter *captured.Filter) (ingest.LogCounts, error),
	response func(dropped int) otlpResponse,
) error {
	encoding, ok := otlpEncoding(mediaType(c))
	if !ok {
		return c.Status(fiber.StatusUnsupportedMediaType).JSON(fiber.Map{"error": "The Content-Type must be application/x-protobuf or application/json"})
	}
	var filter *captured.Filter
	if key.Agent {
		filter = captured.NewFilter(key.CapturedRepositories)
	}
	counts, err := ingestOTLP(key.ProjectID, body, encoding, filter)
	if err != nil {
		return h.renderIngestError(c, err)
	}

	answer := response(counts.Dropped)
	marshal := answer.MarshalProto
	if encoding == ingest.OTLPJSON {
		marshal = answer.MarshalJSON
	}
	encoded, err := marshal()
	if err != nil {
		logger.L.Error("Marshal the OTLP export response failed", "error", err)
		encoded = nil
		if encoding == ingest.OTLPJSON {
			encoded = []byte("{}")
		}
	}
	c.Set(fiber.HeaderContentType, otlpContentTypes[encoding])
	return c.Send(encoded)
}

func otlpEncoding(mediaType string) (ingest.OTLPEncoding, bool) {
	for encoding, contentType := range otlpContentTypes {
		if strings.EqualFold(mediaType, contentType) {
			return encoding, true
		}
	}
	return 0, false
}

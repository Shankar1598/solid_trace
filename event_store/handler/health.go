package handler

import (
	"errors"

	"github.com/gofiber/fiber/v2"
)

type Pinger interface {
	Ping() error
}

var ErrClickHouseStarting = errors.New("ClickHouse is starting: EventStore takes Logs and Events, and answers reads when ClickHouse is ready")

type HealthHandler struct {
	pebble     Pinger
	clickhouse Pinger
}

func NewHealthHandler(pebble, clickhouse Pinger) *HealthHandler {
	return &HealthHandler{
		pebble:     pebble,
		clickhouse: clickhouse,
	}
}

func (h *HealthHandler) Health(c *fiber.Ctx) error {
	return h.health(c, false)
}

func (h *HealthHandler) IngestHealth(c *fiber.Ctx) error {
	return h.health(c, true)
}

func (h *HealthHandler) health(c *fiber.Ctx, ingestOnly bool) error {
	checks := fiber.Map{
		"pebble":     "ok",
		"clickhouse": "ok",
	}
	ingest, clickhouse := "up", "ready"
	if err := h.pebble.Ping(); err != nil {
		checks["pebble"] = err.Error()
		ingest = "down"
	}
	if err := h.clickhouse.Ping(); err != nil {
		checks["clickhouse"] = err.Error()
		clickhouse = "down"
		if errors.Is(err, ErrClickHouseStarting) {
			clickhouse = "starting"
		}
	}

	if ingestOnly {
		checks = fiber.Map{"pebble": "ok", "clickhouse": "ok"}
		if ingest != "up" {
			checks["pebble"] = "unreachable"
		}
		switch clickhouse {
		case "starting":
			checks["clickhouse"] = "starting"
		case "down":
			checks["clickhouse"] = "unreachable"
		}
	}

	status, httpStatus := "healthy", fiber.StatusOK
	if ingest != "up" || clickhouse != "ready" {
		status = "unhealthy"
	}
	if ingest != "up" || (!ingestOnly && clickhouse != "ready") {
		httpStatus = fiber.StatusServiceUnavailable
	}
	return c.Status(httpStatus).JSON(fiber.Map{
		"status":     status,
		"ingest":     ingest,
		"clickhouse": clickhouse,
		"checks":     checks,
	})
}

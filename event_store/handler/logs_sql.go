package handler

import (
	"errors"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/solidtrace/event_store/logquery"
	"github.com/solidtrace/event_store/pkg/logger"
	"github.com/solidtrace/event_store/sqlfilter"
	"github.com/solidtrace/event_store/storage"
)

type ConsoleSettings interface {
	Instance() (storage.InstanceSettings, error)
	TextMatchBudgetBytes() (int64, error)
	LogReadThreads() (int, error)
	ProjectSlug(projectID uint32) (string, error)
}

type sqlRequest struct {
	SQL              string              `json:"sql"`
	From             time.Time           `json:"from"`
	To               time.Time           `json:"to"`
	TimeoutSeconds   *float64            `json:"timeout_seconds"`
	Parameters       map[string][]string `json:"parameters"`
	HoldIfIncomplete bool                `json:"hold_if_incomplete"`
}

func sqlTimeout(limit time.Duration, asked *float64) *float64 {
	timeout := limit.Seconds()
	if asked != nil && (*asked < timeout || *asked > maxTimeoutSeconds) {
		timeout = *asked
	}
	return &timeout
}

const simplerSQL = "try a shorter time range or a simpler query"

func (h *LogsHandler) SQL(c *fiber.Ctx) error {
	projectID, err := parseProjectID(c)
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": err.Error()})
	}
	settings, err := h.settings.Instance()
	if err != nil {
		logger.L.Error("Reading the instance settings failed", "error", err)
		return c.Status(500).JSON(fiber.Map{"error": "Internal error"})
	}
	if !settings.SQLQueriesEnabled {
		return c.Status(403).JSON(fiber.Map{"error": "SQL queries are turned off on this instance"})
	}
	var req sqlRequest
	if err := c.BodyParser(&req); err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "body must be JSON with sql, from and to"})
	}
	if problem := parametersProblem(req.Parameters); problem != nil {
		return c.Status(400).JSON(problem)
	}
	filters, err := sqlfilter.Scan(req.SQL)
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": err.Error()})
	}
	run, problem := startRun(c, "sql", sqlTimeout(h.sql.Limits().Time, req.TimeoutSeconds))
	if problem != nil {
		return c.Status(400).JSON(problem)
	}
	defer run.end()
	if problem := rangeProblem(req.From, req.To); problem != nil {
		return c.Status(400).JSON(problem)
	}
	held, err := h.holdIfIncomplete(projectID, req.HoldIfIncomplete)
	if err != nil {
		logger.L.Error("Checking whether a Project's Logs are complete failed", "project_id", projectID, "error", err)
		return c.Status(500).JSON(fiber.Map{"error": "Internal error"})
	}
	if held != nil {
		return run.answer(c, fiber.Map{"incomplete": held})
	}
	result, err := h.sql.RunSQL(run.ctx, projectID, req.From, req.To, req.SQL, sqlfilter.Parameters(filters, req.Parameters), maxTableRows)
	var sqlErr *storage.SQLError
	isSQLErr := errors.As(err, &sqlErr)
	if err != nil && (run.timedOut() || isSQLErr && sqlErr.Stopped) {
		return run.stopped(c, simplerSQL)
	}
	if isSQLErr {
		return c.Status(400).JSON(fiber.Map{"error": sqlErr.Error()})
	}
	if err != nil {
		logger.L.Error("SQL query failed", "project_id", projectID, "error", err)
		return c.Status(500).JSON(fiber.Map{"error": "Internal error"})
	}
	columns := make([]logquery.Column, len(result.Columns))
	for i, col := range result.Columns {
		columns[i] = logquery.Column{Name: col.Name, Type: columnType(col.Type)}
	}
	return run.answer(c, fiber.Map{
		"table":      fiber.Map{"columns": columns, "rows": result.Rows, "truncated": result.Truncated},
		"parameters": sqlfilter.Names(filters),
	})
}

func columnType(clickHouseType string) string {
	t := clickHouseType
	for _, wrapper := range []string{"LowCardinality(", "Nullable("} {
		if strings.HasPrefix(t, wrapper) && strings.HasSuffix(t, ")") {
			t = strings.TrimSuffix(strings.TrimPrefix(t, wrapper), ")")
		}
	}
	name, _, _ := strings.Cut(t, "(")
	switch name {
	case "String", "FixedString", "UUID", "Enum8", "Enum16", "IPv4", "IPv6":
		return "string"
	case "Bool":
		return "bool"
	case "Int8", "Int16", "Int32", "Int64", "Int128", "Int256",
		"UInt8", "UInt16", "UInt32", "UInt64", "UInt128", "UInt256",
		"Float32", "Float64", "BFloat16", "Decimal", "Decimal32", "Decimal64", "Decimal128", "Decimal256":
		return "number"
	case "Date", "Date32", "DateTime", "DateTime64":
		return "datetime"
	}
	return "dynamic"
}

func (h *LogsHandler) ReadableSQL(c *fiber.Ctx) error {
	projectID, err := parseProjectID(c)
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": err.Error()})
	}
	var req queryRequest
	if err := c.BodyParser(&req); err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "body must be JSON with query, from and to"})
	}
	if problem := rangeProblem(req.From, req.To); problem != nil {
		return c.Status(400).JSON(problem)
	}
	query, err := h.compile(projectID, req.Query, logquery.Bounds{From: req.From, To: req.To, Now: h.clock.Now()}, nil)
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"errors": queryErrors(req.Query, err)})
	}
	return c.JSON(fiber.Map{"sql": query.ReadableSQL()})
}

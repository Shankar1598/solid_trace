package handler

import (
	"strconv"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/solidtrace/event_store/logquery"
	"github.com/solidtrace/event_store/pkg/logger"
	"github.com/solidtrace/event_store/storage"
)

const (
	defaultFieldAttributes = 100
	maxFieldAttributes     = 500
)

func (h *LogsHandler) Fields(c *fiber.Ctx) error {
	projectID, err := parseProjectID(c)
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": err.Error()})
	}
	from, fromErr := time.Parse(time.RFC3339Nano, c.Query("from"))
	to, toErr := time.Parse(time.RFC3339Nano, c.Query("to"))
	if fromErr != nil || toErr != nil {
		return c.Status(400).JSON(rangeProblem(time.Time{}, time.Time{}))
	}
	if problem := rangeProblem(from, to); problem != nil {
		return c.Status(400).JSON(problem)
	}
	limit := defaultFieldAttributes
	if text := c.Query("limit"); text != "" {
		if limit, err = strconv.Atoi(text); err != nil || limit < 1 {
			return c.Status(400).JSON(fiber.Map{"error": "limit must be a positive whole number"})
		}
		limit = min(limit, maxFieldAttributes)
	}

	attributes, truncated, err := h.clickHouse.AttributeCounts(storage.TagRead(c.UserContext(), projectID, storage.ReadFields), projectID, from, to, limit)
	if err != nil {
		logger.L.Error("Counting a Project's Attributes failed", "project_id", projectID, "error", err)
		return c.Status(500).JSON(fiber.Map{"error": "Internal error"})
	}
	return c.JSON(fiber.Map{
		"built_in":   logquery.BuiltInFields(),
		"attributes": attributes,
		"truncated":  truncated,
	})
}

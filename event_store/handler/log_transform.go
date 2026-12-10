package handler

import (
	"encoding/json"
	"errors"

	"github.com/gofiber/fiber/v2"
	"github.com/solidtrace/event_store/logtransform"
	"github.com/solidtrace/event_store/pkg/logger"
)

type LogTransformHandler struct {
	transforms *logtransform.Transforms
}

func NewLogTransformHandler(transforms *logtransform.Transforms) *LogTransformHandler {
	return &LogTransformHandler{transforms: transforms}
}

func (h *LogTransformHandler) Check(c *fiber.Ctx) error {
	if _, err := parseProjectID(c); err != nil {
		return c.Status(400).JSON(fiber.Map{"error": err.Error()})
	}
	var req struct {
		Program string `json:"program"`
	}
	if err := c.BodyParser(&req); err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "body must be JSON with program"})
	}
	return c.JSON(logtransform.CheckProgram(req.Program))
}

func (h *LogTransformHandler) Preview(c *fiber.Ctx) error {
	projectID, err := parseProjectID(c)
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": err.Error()})
	}
	var req struct {
		Program string            `json:"program"`
		Logs    []json.RawMessage `json:"logs"`
	}
	if err := c.BodyParser(&req); err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "body must be JSON with program, and logs as a list"})
	}
	preview, check, err := h.transforms.Preview(projectID, req.Program, req.Logs)
	var given *logtransform.GivenLogsError
	switch {
	case errors.As(err, &given):
		return c.Status(400).JSON(fiber.Map{"error": err.Error()})
	case err != nil:
		logger.L.Error("Log transform preview failed", "project_id", projectID, "error", err)
		return c.Status(500).JSON(fiber.Map{"error": "Internal error"})
	case len(check.Errors) > 0:
		return c.JSON(check)
	}
	return c.JSON(preview)
}

func (h *LogTransformHandler) Stats(c *fiber.Ctx) error {
	projectID, err := parseProjectID(c)
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": err.Error()})
	}
	stats, err := h.transforms.Stats(projectID)
	if err != nil {
		logger.L.Error("Reading Log transform stats failed", "project_id", projectID, "error", err)
		return c.Status(500).JSON(fiber.Map{"error": "Internal error"})
	}
	return c.JSON(stats)
}

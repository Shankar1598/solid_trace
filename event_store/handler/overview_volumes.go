package handler

import (
	"context"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/solidtrace/event_store/pkg/logger"
)

const volumesWindow = 24 * time.Hour

type (
	volumesRequest struct {
		ProjectIDs []uint32 `json:"project_ids"`
	}
	volumesAnswer struct {
		Projects []projectVolume `json:"projects"`
	}
	projectVolume struct {
		ProjectID    uint32  `json:"project_id"`
		LogsPerHour  float64 `json:"logs_per_hour"`
		BytesPerHour float64 `json:"bytes_per_hour"`
		Files        int64   `json:"files"`
	}
)

func (h *OverviewHandler) Volumes(c *fiber.Ctx) error {
	var req volumesRequest
	if err := c.BodyParser(&req); err != nil || len(req.ProjectIDs) == 0 {
		return c.Status(400).JSON(fiber.Map{"error": "body must be JSON with project_ids, at least one"})
	}
	to := h.clock.Now().UTC().Truncate(time.Minute).Add(time.Minute)
	from := to.Add(-volumesWindow)

	ctx, cancel := context.WithTimeout(c.UserContext(), overviewTimeout)
	defer cancel()
	logs, err := h.logs.CountedLogs(ctx, req.ProjectIDs, from, to)
	if err != nil {
		return h.volumesFailed(c, req, err)
	}
	sources, err := h.logs.SourceCounts(ctx, req.ProjectIDs, from, to.Add(-time.Minute))
	if err != nil {
		return h.volumesFailed(c, req, err)
	}

	type kept struct{ logs, bytes, files int64 }
	days := map[uint32]kept{}
	for _, source := range sources {
		if source.Logs == 0 {
			continue
		}
		k := days[source.ProjectID]
		k.logs += source.Logs
		k.bytes += source.Bytes
		k.files++
		days[source.ProjectID] = k
	}
	hours := volumesWindow.Hours()
	answer := volumesAnswer{Projects: make([]projectVolume, len(req.ProjectIDs))}
	for i, projectID := range req.ProjectIDs {
		n, k := logs[projectID], days[projectID]
		v := projectVolume{ProjectID: projectID, LogsPerHour: float64(n) / hours, Files: k.files}
		if k.logs > 0 {
			v.BytesPerHour = float64(n) * float64(k.bytes) / float64(k.logs) / hours
		}
		answer.Projects[i] = v
	}
	return c.JSON(answer)
}

func (h *OverviewHandler) volumesFailed(c *fiber.Ctx, req volumesRequest, err error) error {
	logger.L.Error("Answering Volumes failed", "projects", len(req.ProjectIDs), "error", err)
	return c.Status(500).JSON(fiber.Map{"error": "Internal error"})
}

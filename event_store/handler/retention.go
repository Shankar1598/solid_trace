package handler

import (
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/solidtrace/event_store/logprocessing"
	"github.com/solidtrace/event_store/pkg/logger"
)

type DailyPass interface {
	RunDailyPass() (logprocessing.RetentionPass, error)
}

func RegisterRetentionRoute(app *fiber.App, cleanup DailyPass) {
	app.Post("/retention", func(c *fiber.Ctx) error {
		pass, err := cleanup.RunDailyPass()
		answer := fiber.Map{
			"days_ms":                     milliseconds(pass.DaysTook),
			"artifacts_ms":                milliseconds(pass.ArtifactsTook),
			"artifacts_deleted":           pass.Deleted,
			"objects_with_no_row_deleted": pass.Unreferenced,
		}
		if err != nil {
			logger.L.Error("The daily pass of Retention failed", "error", err)
			answer["error"] = err.Error()
			return c.Status(fiber.StatusInternalServerError).JSON(answer)
		}
		return c.JSON(answer)
	})
}

func milliseconds(d time.Duration) float64 {
	return float64(d.Microseconds()) / 1000
}

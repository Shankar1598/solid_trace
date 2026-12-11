package handler

import (
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/solidtrace/event_store/storage"
)

const minUploadBytesPerSecond = 250_000

const ingestReadTimeout = time.Duration(agentBodyLimit/minUploadBytesPerSecond+1) * time.Second

// queryBodyLimit holds the largest text Artifact, which Console sends in
// the body of a change. Fiber's default of 4 MiB is less than it.
const queryBodyLimit = storage.MaxHTMLArtifactBytes + 1<<20

// NewQueryApp is an app of the internal query API.
func NewQueryApp() *fiber.App {
	return fiber.New(fiber.Config{DisableStartupMessage: true, BodyLimit: queryBodyLimit})
}

type IngestOptions struct {
	IdleTimeout         time.Duration
	RefuseForwardedHTTP bool
}

func NewIngestApp(ingestHandler *IngestHandler, healthHandler *HealthHandler, options IngestOptions) *fiber.App {
	app := fiber.New(fiber.Config{
		DisableStartupMessage: true,
		BodyLimit:             agentBodyLimit,
		// Caddy streams requests without buffering them, and Fiber's default
		// is to wait forever. ReadTimeout starts at a request's first byte,
		// so it doesn't end an idle keep-alive connection.
		ReadTimeout: ingestReadTimeout,
		IdleTimeout: options.IdleTimeout,
	})
	if options.RefuseForwardedHTTP {
		app.Use("/api", RefuseForwardedHTTP)
		app.Use("/v1", RefuseForwardedHTTP)
	}
	RegisterIngestRoutes(app, ingestHandler, healthHandler)
	return app
}

// A proxy may append its X-Forwarded-Proto to the client's, so the last
// value is the proxy's.
func RefuseForwardedHTTP(c *fiber.Ctx) error {
	proto := c.Get(fiber.HeaderXForwardedProto)
	if i := strings.LastIndexByte(proto, ','); i >= 0 {
		proto = proto[i+1:]
	}
	if strings.EqualFold(strings.TrimSpace(proto), "http") {
		return c.Status(fiber.StatusForbidden).SendString("Use an https:// URL: this ingest refuses plain HTTP that a proxy forwarded.")
	}
	return c.Next()
}

func RegisterIngestRoutes(app *fiber.App, ingestHandler *IngestHandler, healthHandler *HealthHandler) {
	app.Get("/health", healthHandler.IngestHealth)

	app.Post("/api/:project_id/store", ingestHandler.Store)
	app.Post("/api/:project_id/envelope", ingestHandler.Envelope)
	app.Post("/api/:project_id/logs", ingestHandler.Logs)
	app.Post("/api/logs", ingestHandler.KeyOnlyLogs)
	app.Post("/v1/logs", ingestHandler.OTLPLogs)
	app.Post("/v1/metrics", ingestHandler.OTLPMetrics)
}

func RegisterQueryRoutes(app *fiber.App, eventsHandler *EventsHandler, logsHandler *LogsHandler, transformHandler *LogTransformHandler, overviewHandler *OverviewHandler, tracesHandler *TracesHandler, healthHandler *HealthHandler, configHandler *ConfigHandler) {
	app.Use(logsHandler.readThreads)

	app.Get("/health", healthHandler.Health)
	app.Get("/config", configHandler.Config)

	app.Post("/overview", overviewHandler.Overview)
	app.Post("/volumes", overviewHandler.Volumes)
	app.Post("/trace", tracesHandler.Trace)

	app.Get("/api/:project_id/events", eventsHandler.List)
	app.Get("/api/:project_id/events/context", eventsHandler.GetEventWithContext)
	app.Get("/api/:project_id/events/count", eventsHandler.Count)
	// Fiber matches in registration order: this must follow context and count,
	// or those paths are captured as an event UUID.
	app.Get("/api/:project_id/events/:event_uuid", eventsHandler.GetEvent)

	app.Post("/api/:project_id/logs/query", logsHandler.Query)
	app.Post("/api/:project_id/logs/validate", logsHandler.Validate)
	app.Post("/api/:project_id/logs/histogram", logsHandler.Histogram)
	app.Post("/api/:project_id/logs/sql", logsHandler.SQL)
	app.Post("/api/:project_id/logs/readable-sql", logsHandler.ReadableSQL)
	app.Post("/api/:project_id/logs/transform/check", transformHandler.Check)
	app.Post("/api/:project_id/logs/transform/preview", transformHandler.Preview)
	app.Get("/api/:project_id/logs/transform/stats", transformHandler.Stats)
	app.Get("/api/:project_id/logs/fields", logsHandler.Fields)
	app.Get("/api/:project_id/logs/:log_id", logsHandler.Get)
}

func RegisterPerformanceRoutes(app *fiber.App, performanceHandler *PerformanceHandler) {
	app.Post("/api/:project_id/transactions", performanceHandler.Transactions)
	app.Post("/api/:project_id/transaction", performanceHandler.Transaction)
}

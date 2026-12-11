package main

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/solidtrace/event_store/agentprocessing"
	"github.com/solidtrace/event_store/config"
	"github.com/solidtrace/event_store/handler"
	"github.com/solidtrace/event_store/ingest"
	"github.com/solidtrace/event_store/ingestgap"
	"github.com/solidtrace/event_store/logprocessing"
	"github.com/solidtrace/event_store/logtransform"
	"github.com/solidtrace/event_store/pkg/clock"
	"github.com/solidtrace/event_store/pkg/logger"
	"github.com/solidtrace/event_store/processing"
	"github.com/solidtrace/event_store/spanprocessing"
	"github.com/solidtrace/event_store/storage"
	"github.com/valyala/fasthttp"
)

const (
	firstStepWait = time.Second
	maxStepWait   = 10 * time.Second
)

type startStep struct {
	name        string
	try         func() error
	start, stop func()
}

type clickHouseStart struct {
	clickHouse handler.Pinger
	queries    atomic.Pointer[fasthttp.RequestHandler]
	done       chan struct{}
	stopped    chan struct{}

	mu     sync.Mutex
	failed error
	stops  []func()
}

func newClickHouseStart(clickHouse handler.Pinger) *clickHouseStart {
	return &clickHouseStart{clickHouse: clickHouse, done: make(chan struct{}), stopped: make(chan struct{})}
}

func (s *clickHouseStart) run(ctx context.Context, steps []startStep) {
	defer close(s.done)
	for _, step := range steps {
		if s.stopping() {
			return
		}
		if step.try != nil && !s.retry(ctx, step.name, step.try) {
			return
		}
		if step.start != nil && !s.begin(step.start, step.stop) {
			return
		}
	}
}

func (s *clickHouseStart) retry(ctx context.Context, name string, try func() error) bool {
	wait := firstStepWait
	for {
		err := try()
		s.mu.Lock()
		s.failed = nil
		if err != nil {
			s.failed = fmt.Errorf("%w. The last try to %s failed: %w", handler.ErrClickHouseStarting, name, err)
		}
		s.mu.Unlock()
		if err == nil {
			return true
		}
		if ctx.Err() != nil {
			return false
		}
		logger.L.Warn("A step of the ClickHouse start failed; it runs again", "step", name, "error", err, "in", wait)
		select {
		case <-ctx.Done():
			return false
		case <-s.stopped:
			return false
		case <-time.After(wait):
		}
		wait = min(2*wait, maxStepWait)
	}
}

func (s *clickHouseStart) begin(start, stop func()) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopping() {
		return false
	}
	start()
	if stop != nil {
		s.stops = append(s.stops, stop)
	}
	return true
}

func (s *clickHouseStart) stopping() bool {
	select {
	case <-s.stopped:
		return true
	default:
		return false
	}
}

func (s *clickHouseStart) serve(app *fiber.App) {
	queries := app.Handler()
	s.queries.Store(&queries)
	logger.L.Info("ClickHouse is ready: the query port answers reads")
}

func (s *clickHouseStart) Ping() error {
	if s.queries.Load() == nil {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.failed != nil {
			return s.failed
		}
		return handler.ErrClickHouseStarting
	}
	return s.clickHouse.Ping()
}

func (s *clickHouseStart) serveQueries(c *fiber.Ctx) error {
	queries := s.queries.Load()
	if queries == nil {
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{"error": handler.ErrClickHouseStarting.Error()})
	}
	(*queries)(c.Context())
	return nil
}

func (s *clickHouseStart) stop(wait time.Duration) {
	s.mu.Lock()
	if !s.stopping() {
		close(s.stopped)
	}
	s.mu.Unlock()
	select {
	case <-s.done:
	case <-time.After(wait):
		logger.L.Warn("A step of the ClickHouse start still runs at shutdown", "waited", wait)
	}
}

func (s *clickHouseStart) workerStops() []func() {
	s.mu.Lock()
	stops := slices.Clone(s.stops)
	s.mu.Unlock()
	slices.Reverse(stops)
	return stops
}

type clickHouseWork struct {
	cfg                *config.Config
	pebble             *storage.PebbleWriter
	clickHouse         *storage.ClickHouse
	logs               *storage.ClickHouseLogs
	sqlQueries         *storage.ClickHouseSQL
	settings           *storage.ConsoleSettings
	artifacts          *storage.Artifacts
	logTransforms      *logtransform.Transforms
	ingest             *ingest.Service
	health             *handler.HealthHandler
	ingestGap          ingestgap.Gap
	eventProcessor     *processing.Processor
	eventCleanup       *processing.Cleanup
	logProcessor       *logprocessing.Processor
	spanProcessor      *spanprocessing.Processor
	agentFileProcessor *agentprocessing.Processor
	agentParser        *agentprocessing.Parser

	localCache *storage.LocalCacheFollower
	diskLimit  storage.LogDiskLimit
	logCleanup *logprocessing.Cleanup
}

func (w *clickHouseWork) steps(ctx context.Context, start *clickHouseStart) []startStep {
	return []startStep{
		{name: "ready EventStore's database", try: func() error { return w.clickHouse.Prepare(ctx) }},
		{name: "ready the Logs from before the switch to ClickHouse", try: func() error {
			return w.logs.UseOldLogFiles(storage.OldLogFiles{
				LogsDuckDB: w.cfg.LogsDuckDBPath,
				LocalDir:   w.cfg.LogsParquetPath,
				Bucket:     w.cfg.ObjectStore,
			})
		}},
		{
			start: func() {
				w.localCache = storage.FollowLocalCacheHours(w.clickHouse, w.settings, storage.LocalCacheHoursInterval)
			},
			stop: func() { w.localCache.Stop() },
		},
		{name: "prepare Event processing", try: w.eventProcessor.Prepare, start: w.eventProcessor.Start, stop: w.eventProcessor.Stop},
		{start: w.eventCleanup.Start, stop: w.eventCleanup.Stop},
		{name: "prepare Log processing", try: w.logProcessor.Prepare, start: w.logProcessor.Start, stop: w.logProcessor.Stop},
		{name: "prepare Span processing", try: w.spanProcessor.Prepare, start: w.spanProcessor.Start, stop: w.spanProcessor.Stop},
		{name: "prepare Agent file processing", try: w.agentFileProcessor.Prepare},
		{name: "prepare the parse of Agent sessions", try: w.agentParser.Prepare},
		{start: w.agentFileProcessor.Start, stop: w.agentFileProcessor.Stop},
		{start: w.agentParser.Start, stop: w.agentParser.Stop},
		{name: "work out the Log disk limit", try: func() error {
			limit, err := w.logs.DiskLimit(w.cfg.LogsDiskLimitBytes)
			if err != nil {
				return err
			}
			w.diskLimit = limit
			logger.L.Info("Log disk limit", "bytes", limit.Bytes)
			return nil
		}},
		{
			start: func() {
				w.logCleanup = logprocessing.NewCleanup(w.logs, w.sqlQueries, w.diskLimit, clock.System{},
					&logprocessing.Artifacts{Files: w.artifacts, Retention: w.settings.ArtifactRetention},
					logprocessing.Family{Days: storage.LogDays, Retention: w.settings.ProjectLogRetention},
					logprocessing.Family{Days: storage.CountDays, Retention: storage.CountRetention(w.settings.ProjectLogRetention)},
					logprocessing.Family{Days: storage.SpanDays, Retention: w.settings.ProjectTraceRetention},
					logprocessing.Family{Days: storage.AgentDays, Retention: w.settings.ProjectLogRetention})
				w.logCleanup.Start()
			},
			stop: func() { w.logCleanup.Stop() },
		},
		{start: w.ingest.StartFlushingIngestCounts},
		{start: func() { start.serve(w.queryRoutes()) }},
	}
}

func (w *clickHouseWork) queryRoutes() *fiber.App {
	app := fiber.New(fiber.Config{
		DisableStartupMessage: true,
	})
	logsHandler := handler.NewLogsHandler(w.logs, w.sqlQueries, w.settings, clock.System{})
	logsHandler.HeavyReads = handler.NewHeavyReads(w.cfg.LogsHeavyReadSlots)
	logsHandler.IngestGap = w.ingestGap
	overviewHandler := handler.NewOverviewHandler(handler.OverviewConfig{
		Logs: w.logs, Clock: clock.System{}, DiskLimit: w.diskLimit, Retention: w.settings,
		LocalCacheHours: w.clickHouse.LocalCacheHours,
	})
	handler.RegisterQueryRoutes(app, handler.NewEventsHandler(w.pebble, w.clickHouse), logsHandler,
		handler.NewLogTransformHandler(w.logTransforms), overviewHandler, handler.NewTracesHandler(w.clickHouse),
		w.health, handler.NewConfigHandler(w.cfg, w.diskLimit.Bytes))
	handler.RegisterPerformanceRoutes(app, handler.NewPerformanceHandler(w.clickHouse))
	handler.RegisterRedactionRoutes(app)
	handler.RegisterAgentQueryRoutes(app, handler.NewAgentSessionsHandler(w.logs))
	handler.RegisterReviewRecordRoutes(app, handler.NewReviewRecordsHandler(w.logs))
	handler.RegisterRunsQueryRoutes(app, handler.NewRunsHandler(w.logs, clock.System{}))
	handler.RegisterAgentArtifactRoute(app, handler.NewAgentArtifactHandler(w.clickHouse))
	handler.RegisterArtifactQueryRoutes(app, handler.NewArtifactsHandler(w.artifacts, clock.System{}))
	handler.RegisterRetentionRoute(app, w.logCleanup)
	return app
}

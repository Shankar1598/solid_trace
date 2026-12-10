package handler

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/solidtrace/event_store/models"
	"github.com/solidtrace/event_store/pkg/clock"
	"github.com/solidtrace/event_store/pkg/logger"
	"github.com/solidtrace/event_store/storage"
)

type OverviewHandler struct {
	logs            *storage.ClickHouseLogs
	clock           clock.Clock
	diskLimit       storage.LogDiskLimit
	retention       RetentionReader
	localCacheHours func() int
}

type OverviewConfig struct {
	Logs            *storage.ClickHouseLogs
	Clock           clock.Clock
	DiskLimit       storage.LogDiskLimit
	Retention       RetentionReader
	LocalCacheHours func() int
}

func NewOverviewHandler(cfg OverviewConfig) *OverviewHandler {
	return &OverviewHandler{
		logs: cfg.Logs, clock: cfg.Clock, diskLimit: cfg.DiskLimit, retention: cfg.Retention, localCacheHours: cfg.LocalCacheHours,
	}
}

const (
	maxOverviewDays = 31
	overviewTimeout = 10 * time.Second
	lastMinutes     = 5 * time.Minute
)

type overviewRequest struct {
	ProjectIDs     []uint32 `json:"project_ids"`
	From           string   `json:"from"`
	To             string   `json:"to"`
	IncludeStorage bool     `json:"include_storage"`
}

type overviewQuery struct {
	scope    storage.OverviewScope
	from, to time.Time
	now      time.Time
	storage  bool
}

func (q overviewQuery) elapsed() time.Duration {
	return min(max(q.now.Sub(q.scope.From), 0), q.scope.To.Sub(q.scope.From))
}

type overviewData struct {
	ingest          storage.IngestTotals
	since           time.Time
	hasSince        bool
	stored          []storage.StoredLogDay
	lastLogs        int64
	hasRecent       bool
	hasLogs         bool
	ingestDays      []storage.IngestDay
	projectDays     []storage.IngestDay
	storedProjects  []storage.StoredProject
	arrivals        map[uint32]time.Time
	sources         []storage.SourceCount
	sourceDays      []storage.SourceCountDay
	sourcesSince    time.Time
	hasSourcesSince bool
	spanDays        []storage.StoredLogDay
	health          overviewHealthData
	storage         overviewStorageData
}

func (h *OverviewHandler) overviewParts(q overviewQuery, d *overviewData) []func(context.Context) error {
	return []func(context.Context) error{
		func(ctx context.Context) (err error) {
			d.ingest, err = h.logs.IngestTotals(ctx, q.scope)
			return err
		},
		func(ctx context.Context) (err error) {
			d.since, d.hasSince, err = h.logs.IngestCountsSince(ctx)
			return err
		},
		func(ctx context.Context) (err error) {
			d.stored, err = h.logs.StoredLogDays(ctx, q.scope.ProjectIDs, q.from, q.to)
			return err
		},
		func(ctx context.Context) (err error) {
			d.hasLogs, err = h.logs.HasLogs(ctx, q.scope.ProjectIDs, q.now)
			return err
		},
		func(ctx context.Context) (err error) {
			d.spanDays, err = h.logs.StoredSpanDays(ctx, q.scope.ProjectIDs, q.from, q.to)
			return err
		},
		func(ctx context.Context) (err error) {
			d.ingestDays, err = h.logs.IngestDays(ctx, q.scope)
			return err
		},
		func(ctx context.Context) (err error) {
			d.projectDays, err = h.logs.ProjectIngestDays(ctx, q.scope)
			return err
		},
		func(ctx context.Context) (err error) {
			d.storedProjects, err = h.logs.StoredProjects(ctx, q.scope.ProjectIDs)
			return err
		},
		func(ctx context.Context) (err error) {
			d.arrivals, err = h.logs.LastLogArrivals(ctx, q.scope.ProjectIDs, q.now)
			return err
		},
		func(ctx context.Context) (err error) {
			d.sources, err = h.logs.SourceCounts(ctx, q.scope.ProjectIDs, q.from, q.to)
			return err
		},
		func(ctx context.Context) (err error) {
			d.sourceDays, err = h.logs.SourceCountDays(ctx, q.scope.ProjectIDs, q.from, q.to)
			return err
		},
		func(ctx context.Context) (err error) {
			d.sourcesSince, d.hasSourcesSince, err = h.logs.SourceCountsSince(ctx)
			return err
		},
		func(ctx context.Context) (err error) {
			if q.now.Before(q.scope.From) || !q.now.Before(q.scope.To) {
				return nil
			}
			d.hasRecent = true
			d.lastLogs, err = h.logs.IngestLogsBetween(ctx, q.scope.ProjectIDs, q.now.Add(-lastMinutes), q.now)
			return err
		},
	}
}

func (h *OverviewHandler) Overview(c *fiber.Ctx) error {
	var req overviewRequest
	if err := c.BodyParser(&req); err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "body must be JSON with project_ids, from and to"})
	}
	q, problem := h.readOverviewRequest(req)
	if problem != "" {
		return c.Status(400).JSON(fiber.Map{"error": problem})
	}

	ctx, cancel := context.WithTimeout(c.UserContext(), overviewTimeout)
	defer cancel()
	var d overviewData
	parts := append(h.overviewParts(q, &d), h.healthParts(q, &d.health)...)
	parts = append(parts, h.storageParts(q, &d.storage)...)
	errs := make([]error, len(parts))
	var wg sync.WaitGroup
	for i, part := range parts {
		wg.Go(func() { errs[i] = part(ctx) })
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		logger.L.Error("Answering an Overview failed", "projects", len(req.ProjectIDs), "error", err)
		return c.Status(500).JSON(fiber.Map{"error": "Internal error"})
	}
	a := assembleOverview(q, d)
	a.Storage = assembleStorage(q, h.diskLimit, h.localCacheHours(), d.storage)
	return c.JSON(a)
}

func (h *OverviewHandler) readOverviewRequest(req overviewRequest) (overviewQuery, string) {
	if len(req.ProjectIDs) == 0 {
		return overviewQuery{}, "project_ids must name at least one Project"
	}
	from, fromErr := time.Parse(time.DateOnly, req.From)
	to, toErr := time.Parse(time.DateOnly, req.To)
	if fromErr != nil || toErr != nil {
		return overviewQuery{}, "from and to must be days, as 2026-10-02"
	}
	if to.Before(from) || to.Sub(from) >= maxOverviewDays*24*time.Hour {
		return overviewQuery{}, "to must be from or after it, at most 31 days in all"
	}
	return overviewQuery{
		scope:   storage.OverviewScope{ProjectIDs: req.ProjectIDs, From: from, To: to.AddDate(0, 0, 1)},
		from:    from,
		to:      to,
		now:     h.clock.Now().UTC(),
		storage: req.IncludeStorage,
	}, ""
}

type (
	overviewAnswer struct {
		From              string            `json:"from"`
		To                string            `json:"to"`
		IngestCountsSince *time.Time        `json:"ingest_counts_since"`
		SourceCountsSince *string           `json:"source_counts_since"`
		HasLogs           bool              `json:"has_logs"`
		Band              overviewBand      `json:"band"`
		Spans             overviewSpans     `json:"spans"`
		Rates             overviewRates     `json:"rates"`
		Days              []overviewDay     `json:"days"`
		Projects          []overviewProject `json:"projects"`
		Sources           overviewSources   `json:"sources"`
		Health            healthAnswer      `json:"health"`
		Storage           *storageAnswer    `json:"storage,omitempty"`
	}
	overviewBand struct {
		Received           overviewReceived `json:"received"`
		UnreadableLogs     int64            `json:"unreadable_logs"`
		FilteredLogs       int64            `json:"filtered_logs"`
		OverloadedRequests int64            `json:"overloaded_requests"`
		Kept               overviewKept     `json:"kept"`
		DroppedByTransform int64            `json:"dropped_by_transform"`
		Stored             overviewStored   `json:"stored"`
		KeptCountedBytes   int64            `json:"kept_counted_bytes"`
		StoredCountedBytes int64            `json:"stored_counted_bytes"`
	}
	overviewSpans struct {
		Received      int64 `json:"received"`
		ReceivedBytes int64 `json:"received_bytes"`
		Stored        int64 `json:"stored"`
		StoredBytes   int64 `json:"stored_bytes"`
		LocalBytes    int64 `json:"local_bytes"`
		BucketBytes   int64 `json:"bucket_bytes"`
	}
	overviewReceived struct {
		Logs        int64 `json:"logs"`
		Bytes       int64 `json:"bytes"`
		BytesOnWire int64 `json:"bytes_on_wire"`
		Requests    int64 `json:"requests"`
	}
	overviewStored struct {
		Logs        int64 `json:"logs"`
		Bytes       int64 `json:"bytes"`
		LocalBytes  int64 `json:"local_bytes"`
		BucketBytes int64 `json:"bucket_bytes"`
		RawBytes    int64 `json:"raw_bytes"`
	}
	overviewRates struct {
		Seconds         int64                `json:"seconds"`
		Logs            overviewRate         `json:"logs"`
		Bytes           overviewRate         `json:"bytes"`
		Requests        overviewRate         `json:"requests"`
		LastFiveMinutes *overviewRecentRates `json:"last_five_minutes"`
	}
	overviewRate struct {
		Average float64    `json:"average"`
		Peak    int64      `json:"peak"`
		PeakAt  *time.Time `json:"peak_at"`
	}
	overviewRecentRates struct {
		LogsPerSecond float64 `json:"logs_per_second"`
	}
	overviewDay struct {
		Day           string               `json:"day"`
		Stored        overviewStored       `json:"stored"`
		Received      overviewReceived     `json:"received"`
		LogsPerSecond overviewRate         `json:"logs_per_second"`
		Projects      []overviewDayProject `json:"projects"`
	}
	overviewDayProject struct {
		ProjectID    uint32 `json:"project_id"`
		ReceivedLogs int64  `json:"received_logs"`
	}
	overviewProject struct {
		ProjectID          uint32           `json:"project_id"`
		Received           overviewReceived `json:"received"`
		Stored             overviewStored   `json:"stored"`
		LogsPerSecond      overviewRate     `json:"logs_per_second"`
		AllDays            overviewAllDays  `json:"all_days"`
		LastLogAt          *time.Time       `json:"last_log_at"`
		Kept               overviewKept     `json:"kept"`
		DroppedByTransform int64            `json:"dropped_by_transform"`
		FilteredLogs       int64            `json:"filtered_logs"`
		KeptCountedBytes   int64            `json:"kept_counted_bytes"`
		StoredCountedBytes int64            `json:"stored_counted_bytes"`
		Spans              overviewSpans    `json:"spans"`
	}
	overviewAllDays struct {
		Logs      int64   `json:"logs"`
		Bytes     int64   `json:"bytes"`
		OldestDay *string `json:"oldest_day"`
	}
)

func (r *overviewReceived) add(c models.IngestCount) {
	r.Logs += c.LogsReceived
	r.Bytes += c.BytesReceived
	r.BytesOnWire += c.BytesOnWire
	r.Requests += c.Requests
}

func rateOver(seconds, total int64, peak storage.Peak) overviewRate {
	r := overviewRate{Peak: peak.Count}
	if seconds > 0 {
		r.Average = float64(total) / float64(seconds)
	}
	if !peak.At.IsZero() {
		r.PeakAt = &peak.At
	}
	return r
}

func busier(a, b storage.Peak) storage.Peak {
	if b.Count > a.Count || (b.Count == a.Count && b.Count > 0 && b.At.Before(a.At)) {
		return b
	}
	return a
}

func (s *overviewSpans) receive(c models.IngestCount) {
	s.Received += c.SpansReceived
	s.ReceivedBytes += c.SpanBytesReceived
}

func (s *overviewSpans) store(d storage.StoredLogDay) {
	s.Stored += d.Logs
	s.LocalBytes += d.LocalBytes
	s.BucketBytes += d.BucketBytes
	s.StoredBytes += d.LocalBytes + d.BucketBytes
}

func (s *overviewStored) add(d storage.StoredLogDay) {
	s.Logs += d.Logs
	s.LocalBytes += d.LocalBytes
	s.BucketBytes += d.BucketBytes
	s.Bytes += d.LocalBytes + d.BucketBytes
	s.RawBytes += d.RawBytes
}

func assembleOverview(q overviewQuery, d overviewData) overviewAnswer {
	a := overviewAnswer{From: q.from.Format(time.DateOnly), To: q.to.Format(time.DateOnly)}
	if d.hasSince {
		a.IngestCountsSince = &d.since
	}
	a.HasLogs = d.hasLogs

	i := d.ingest
	a.Band.Received = overviewReceived{Logs: i.LogsReceived, Bytes: i.BytesReceived, BytesOnWire: i.BytesOnWire, Requests: i.Requests}
	a.Band.UnreadableLogs = i.LogsUnreadable
	a.Band.FilteredLogs = i.LogsFiltered
	a.Band.OverloadedRequests = i.RequestsOverloaded
	a.Spans.receive(i.IngestCount)

	seconds := int64(q.elapsed() / time.Second)
	rate := func(total int64, peak storage.Peak) overviewRate { return rateOver(seconds, total, peak) }
	a.Rates = overviewRates{
		Seconds:  seconds,
		Logs:     rate(i.LogsReceived, i.PeakLogs),
		Bytes:    rate(i.BytesReceived, i.PeakBytes),
		Requests: rate(i.Requests, i.PeakRequests),
	}
	if d.hasRecent {
		a.Rates.LastFiveMinutes = &overviewRecentRates{LogsPerSecond: float64(d.lastLogs) / lastMinutes.Seconds()}
	}

	byProject := map[uint32]int{}
	for i, projectID := range q.scope.ProjectIDs {
		byProject[projectID] = i
		a.Projects = append(a.Projects, overviewProject{ProjectID: projectID})
	}
	byDay := map[time.Time]int{}
	for day := q.from; !day.After(q.to); day = day.AddDate(0, 0, 1) {
		byDay[day] = len(a.Days)
		projects := make([]overviewDayProject, len(q.scope.ProjectIDs))
		for i, projectID := range q.scope.ProjectIDs {
			projects[i].ProjectID = projectID
		}
		a.Days = append(a.Days, overviewDay{Day: day.Format(time.DateOnly), Projects: projects})
	}
	for _, stored := range d.stored {
		a.Band.Stored.add(stored)
		a.Days[byDay[stored.Day]].Stored.add(stored)
		a.Projects[byProject[stored.ProjectID]].Stored.add(stored)
	}
	for _, in := range d.ingestDays {
		day := &a.Days[byDay[in.Day]]
		day.Received.add(in.IngestCount)
		elapsed := min(max(q.now.Sub(in.Day), 0), 24*time.Hour)
		day.LogsPerSecond = rateOver(int64(elapsed/time.Second), in.LogsReceived, in.PeakLogs)
	}
	peaks := make([]storage.Peak, len(a.Projects))
	for _, in := range d.projectDays {
		i := byProject[in.ProjectID]
		a.Days[byDay[in.Day]].Projects[i].ReceivedLogs += in.LogsReceived
		a.Projects[i].Received.add(in.IngestCount)
		a.Projects[i].FilteredLogs += in.LogsFiltered
		a.Projects[i].Spans.receive(in.IngestCount)
		peaks[i] = busier(peaks[i], in.PeakLogs)
	}
	for _, stored := range d.spanDays {
		a.Spans.store(stored)
		a.Projects[byProject[stored.ProjectID]].Spans.store(stored)
	}
	for i := range a.Projects {
		a.Projects[i].LogsPerSecond = rate(a.Projects[i].Received.Logs, peaks[i])
	}
	for _, stored := range d.storedProjects {
		oldest := stored.OldestDay.Format(time.DateOnly)
		a.Projects[byProject[stored.ProjectID]].AllDays = overviewAllDays{Logs: stored.Logs, Bytes: stored.Bytes, OldestDay: &oldest}
	}
	for projectID, at := range d.arrivals {
		a.Projects[byProject[projectID]].LastLogAt = &at
	}
	assembleSources(&a, byProject, d)
	a.Health = assembleHealth(q, d.health)
	return a
}

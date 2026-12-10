package handler

import (
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/solidtrace/event_store/logquery"
	"github.com/solidtrace/event_store/pkg/logger"
	"github.com/solidtrace/event_store/storage"
)

const (
	maxHistogramBuckets = 10000
	maxBucketSeconds    = 366 * 24 * 60 * 60
)

var histogramLevels = []string{"trace", "debug", "info", "warn", "error", "fatal", "none"}

type levelCounts map[string]int64

func newLevelCounts() levelCounts {
	counts := levelCounts{}
	for _, level := range histogramLevels {
		counts[level] = 0
	}
	return counts
}

type histogramBucket struct {
	Time   time.Time   `json:"time"`
	Count  int64       `json:"count"`
	Levels levelCounts `json:"levels"`
}

func (h *LogsHandler) Histogram(c *fiber.Ctx) error {
	projectID, err := parseProjectID(c)
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": err.Error()})
	}
	var req struct {
		Query          string    `json:"query"`
		From           time.Time `json:"from"`
		To             time.Time `json:"to"`
		BucketSeconds  int64     `json:"bucket_seconds"`
		TimeoutSeconds *float64  `json:"timeout_seconds"`
		budgetOptions
	}
	if err := c.BodyParser(&req); err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "body must be JSON with query, from and to"})
	}
	run, problem := startRun(c, "histogram", req.TimeoutSeconds)
	if problem != nil {
		return c.Status(400).JSON(problem)
	}
	defer run.end()
	if problem := rangeProblem(req.From, req.To); problem != nil {
		return c.Status(400).JSON(problem)
	}
	bucket := time.Duration(req.BucketSeconds) * time.Second
	if req.BucketSeconds < 0 || req.BucketSeconds > maxBucketSeconds {
		return c.Status(400).JSON(fiber.Map{"error": "bucket_seconds must be a positive whole number, at most a year"})
	} else if req.BucketSeconds == 0 {
		bucket = logquery.AutoBucket(req.To.Sub(req.From))
	}
	starts := bucketStarts(req.From, req.To, bucket)
	if starts == nil {
		return c.Status(400).JSON(fiber.Map{"error": "bucket_seconds is too small for the range: at most 10,000 buckets"})
	}
	query, err := h.compile(projectID, req.Query, logquery.Bounds{From: req.From, To: req.To, Now: h.clock.Now()}, nil)
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"errors": queryErrors(req.Query, err)})
	}
	from, to := query.Range()
	if answered, err := h.sizeUp(c, run, projectID, req.Query, query.Histogram(bucket), from, to, req.budgetOptions); answered {
		return err
	}
	if answered, err := h.holdSlot(c, run, projectID, req.Query, req.budgetOptions); answered {
		return err
	}

	var counted []storage.LevelCount
	limit := len(starts) * len(histogramLevels)
	if !query.Filters() && bucket%time.Minute == 0 {
		split := h.clickHouse.CountedByMinuteFrom(projectID, from, to, bucket)
		if from.Before(split) {
			counted, err = h.countByLevel(run, projectID, query.Histogram(bucket), from, split, limit)
		}
		if err == nil && split.Before(to) {
			var byMinute []storage.LevelCount
			byMinute, err = h.clickHouse.CountLogsByLevel(run.ctx, projectID, split, to, bucket)
			counted = append(counted, byMinute...)
		}
	} else {
		counted, err = h.countByLevel(run, projectID, query.Histogram(bucket), from, to, limit)
	}
	if err != nil {
		if run.timedOut() {
			return run.stopped(c, shorterRange)
		}
		if run.replaced() {
			return run.answerReplaced(c)
		}
		logger.L.Error("Log histogram failed", "project_id", projectID, "error", err)
		return c.Status(500).JSON(fiber.Map{"error": "Internal error"})
	}

	buckets := make([]histogramBucket, len(starts))
	index := map[int64]int{}
	for i, start := range starts {
		buckets[i] = histogramBucket{Time: start, Levels: newLevelCounts()}
		index[start.UnixMilli()] = i
	}
	total, levels := int64(0), newLevelCounts()
	for _, count := range counted {
		level := count.Level
		if level == "" {
			level = "none"
		}
		n := int64(count.Logs)
		i, ok := index[count.Bucket.UnixMilli()]
		if !ok {
			continue
		}
		buckets[i].Count += n
		buckets[i].Levels[level] += n
		total += n
		levels[level] += n
	}
	return run.answer(c, fiber.Map{
		"bucket_seconds": int64(bucket / time.Second),
		"buckets":        buckets,
		"count":          total,
		"levels":         levels,
	})
}

func (h *LogsHandler) countByLevel(run *run, projectID uint32, counts *logquery.Query, from, to time.Time, limit int) ([]storage.LevelCount, error) {
	scan := storage.TableScan{
		ProjectID: projectID,
		From:      from,
		To:        to,
		Where:     func(cols storage.LogColumns) storage.Filter { return counts.Filter(cols) },
		Select:    func(cols storage.LogColumns) string { return counts.Select(cols) },
		Query:     func(logs string) string { return counts.TableSQL(logs, limit) },
		Now:       h.clock.Now(),
	}
	if b, ok := counts.Bins(); ok {
		scan.Bins = &storage.TableBins{Size: b.Size, Query: b.Key, Limit: limit}
	}
	raw, err := h.clickHouse.ScanLogTable(run.ctx, scan)
	if err != nil {
		return nil, err
	}
	counted := make([]storage.LevelCount, len(raw))
	for i, row := range raw {
		start, _ := row[0].(time.Time)
		level, _ := row[1].(string)
		n, _ := row[2].(uint64)
		counted[i] = storage.LevelCount{Bucket: start, Level: level, Logs: n}
	}
	return counted, nil
}

func bucketStarts(from, to time.Time, bucket time.Duration) []time.Time {
	size := bucket.Milliseconds()
	first := from.UnixMilli()
	first -= ((first % size) + size) % size
	starts := []time.Time{}
	for at := first; at < to.UnixMilli(); at += size {
		if len(starts) == maxHistogramBuckets {
			return nil
		}
		starts = append(starts, time.UnixMilli(at).UTC())
	}
	return starts
}

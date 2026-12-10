package handler

import (
	"context"
	"time"

	"github.com/solidtrace/event_store/storage"
)

const slowestReads = 10

type overviewHealthData struct {
	oldest []storage.WaitingLogBatch
	reads  storage.LogReadTimes
	events []storage.ProjectEvents
}

func (h *OverviewHandler) healthParts(q overviewQuery, d *overviewHealthData) []func(context.Context) error {
	return []func(context.Context) error{
		func(context.Context) (err error) {
			d.oldest, err = h.logs.WaitingLogBatches(q.scope.ProjectIDs, q.now)
			return err
		},
		func(ctx context.Context) (err error) {
			d.reads, err = h.logs.LogReadTimes(ctx, q.scope.ProjectIDs, slowestReads)
			return err
		},
		func(ctx context.Context) (err error) {
			d.events, err = h.logs.CountEventsBetween(ctx, q.scope.ProjectIDs, q.scope.From, q.scope.To)
			return err
		},
	}
}

type (
	healthAnswer struct {
		Processing []overviewWaiting `json:"processing"`
		Reads      overviewReads     `json:"reads"`
		Events     []overviewEvents  `json:"events"`
	}
	overviewWaiting struct {
		ProjectID     uint32    `json:"project_id"`
		OldestBatchAt time.Time `json:"oldest_batch_at"`
		WaitedSeconds float64   `json:"waited_seconds"`
	}
	overviewReads struct {
		Projects []overviewProjectReads `json:"projects"`
		Slowest  []overviewRead         `json:"slowest"`
	}
	overviewProjectReads struct {
		ProjectID uint32  `json:"project_id"`
		Reads     int64   `json:"reads"`
		MedianMs  float64 `json:"median_ms"`
		P95Ms     float64 `json:"p95_ms"`
	}
	overviewRead struct {
		ProjectID  uint32    `json:"project_id"`
		Kind       string    `json:"kind"`
		At         time.Time `json:"at"`
		DurationMs float64   `json:"duration_ms"`
	}
	overviewEvents struct {
		ProjectID uint32 `json:"project_id"`
		Events    int64  `json:"events"`
	}
)

func assembleHealth(q overviewQuery, d overviewHealthData) healthAnswer {
	health := healthAnswer{
		Processing: []overviewWaiting{},
		Reads:      overviewReads{Projects: []overviewProjectReads{}, Slowest: []overviewRead{}},
		Events:     []overviewEvents{},
	}
	for _, batch := range d.oldest {
		waited := max(batch.Waited, 0)
		health.Processing = append(health.Processing, overviewWaiting{
			ProjectID: batch.ProjectID, OldestBatchAt: q.now.Add(-waited).UTC(), WaitedSeconds: waited.Seconds(),
		})
	}
	for _, p := range d.reads.Projects {
		health.Reads.Projects = append(health.Reads.Projects, overviewProjectReads(p))
	}
	for _, r := range d.reads.Slowest {
		health.Reads.Slowest = append(health.Reads.Slowest, overviewRead(r))
	}
	for _, e := range d.events {
		health.Events = append(health.Events, overviewEvents(e))
	}
	return health
}

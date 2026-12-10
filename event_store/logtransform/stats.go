package logtransform

import (
	"fmt"
	"math"
	"sync/atomic"
	"time"

	"github.com/solidtrace/event_store/storage"
	"github.com/solidtrace/event_store/vrl"
)

type Stats struct {
	VersionID     *int64  `json:"version_id"`
	Processed     int64   `json:"processed"`
	Dropped       int64   `json:"dropped"`
	Failed        int64   `json:"failed"`
	AverageMicros float64 `json:"average_micros"`
	CompileError  string  `json:"compile_error,omitempty"`
}

func (t *Transforms) Stats(projectID uint32) (Stats, error) {
	version, err := t.console.LogTransform(projectID)
	if err != nil {
		return Stats{}, fmt.Errorf("read log transform: %w", err)
	}
	if empty(version.Program) {
		return Stats{}, nil
	}
	stats := Stats{VersionID: &version.ID}

	t.mu.Lock()
	c := t.projects[projectID]
	t.mu.Unlock()
	if c == nil || c.versionID != version.ID {
		program, diagnostics := vrl.Compile(version.Program)
		if program == nil {
			stats.CompileError = compileError(diagnostics)
		} else {
			program.Free()
		}
		return stats, nil
	}

	stats.CompileError = c.compileError
	stats.Processed = c.counts.processed.Load()
	stats.Dropped = c.counts.dropped.Load()
	stats.Failed = c.counts.failed.Load()
	if stats.Processed > 0 {
		micros := float64(c.counts.took.Load()) / float64(time.Microsecond) / float64(stats.Processed)
		stats.AverageMicros = math.Round(micros*10) / 10
	}
	return stats, nil
}

type counts struct {
	processed, dropped, failed atomic.Int64
	took                       atomic.Int64
}

type tally struct {
	processed, dropped, failed int64
	took                       time.Duration
}

func (t *tally) add(o outcome) {
	t.processed++
	switch {
	case o.dropped:
		t.dropped++
	case o.err != "":
		t.failed++
	}
}

func (c *counts) add(t tally) {
	c.processed.Add(t.processed)
	c.dropped.Add(t.dropped)
	c.failed.Add(t.failed)
	c.took.Add(int64(t.took))
}

func logCount(batches []storage.LogBatch) int {
	n := 0
	for _, batch := range batches {
		n += len(batch.Logs)
	}
	return n
}

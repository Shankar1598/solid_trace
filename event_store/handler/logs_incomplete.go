package handler

import (
	"time"

	"github.com/solidtrace/event_store/storage"
)

const (
	IncompleteIngestGap           = "ingest_gap"
	IncompleteLogProcessingBehind = "log_processing_behind"
)

type incompleteLogs struct {
	Reason        string     `json:"reason"`
	BehindSeconds int64      `json:"behind_seconds,omitempty"`
	Until         *time.Time `json:"until,omitempty"`
}

func (h *LogsHandler) holdIfIncomplete(projectID uint32, hold bool) (*incompleteLogs, error) {
	if !hold {
		return nil, nil
	}
	now := h.clock.Now()
	if h.IngestGap.Holds(now) {
		until := h.IngestGap.Until.UTC()
		return &incompleteLogs{Reason: IncompleteIngestGap, Until: &until}, nil
	}
	oldest, waiting, err := h.waiting.WaitingLogBatch(projectID, now)
	if err != nil || !waiting {
		return nil, err
	}
	if oldest.Waited > storage.LogProcessingLag {
		return &incompleteLogs{Reason: IncompleteLogProcessingBehind, BehindSeconds: int64(oldest.Waited.Seconds())}, nil
	}
	return nil, nil
}

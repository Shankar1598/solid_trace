package storage

import (
	"sync"
	"time"

	"github.com/google/uuid"
)

type WaitingLogBatch struct {
	ProjectID uint32
	BatchID   uuid.UUID
	Waited    time.Duration
}

type waitingSeen struct {
	mu      sync.Mutex
	batches map[uint32]seenBatch
}

type seenBatch struct {
	id uuid.UUID
	at time.Time
}

func (w *PebbleWriter) WaitingLogBatch(projectID uint32, now time.Time) (WaitingLogBatch, bool, error) {
	batchID, waiting, err := w.OldestWaitingLogBatch(projectID)
	if err != nil {
		return WaitingLogBatch{}, false, err
	}
	w.seen.mu.Lock()
	defer w.seen.mu.Unlock()
	if !waiting {
		delete(w.seen.batches, projectID)
		return WaitingLogBatch{}, false, nil
	}
	seen, ok := w.seen.batches[projectID]
	if !ok || seen.id != batchID {
		seen = seenBatch{batchID, now}
		if w.seen.batches == nil {
			w.seen.batches = map[uint32]seenBatch{}
		}
		w.seen.batches[projectID] = seen
	}
	waited := max(now.Sub(LogBatchWrittenAt(batchID)), now.Sub(seen.at))
	return WaitingLogBatch{ProjectID: projectID, BatchID: batchID, Waited: waited}, true, nil
}

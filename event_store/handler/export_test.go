package handler

import (
	"time"

	"github.com/solidtrace/event_store/storage"
)

func FailWaitingLogBatchReads(h *LogsHandler, err error) {
	h.waiting = failingWaiting{err}
}

type failingWaiting struct{ err error }

func (f failingWaiting) WaitingLogBatch(uint32, time.Time) (storage.WaitingLogBatch, bool, error) {
	return storage.WaitingLogBatch{}, false, f.err
}

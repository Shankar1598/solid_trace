package logprocessing

import (
	"bytes"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/solidtrace/event_store/models"
	"github.com/solidtrace/event_store/pkg/clock"
	"github.com/solidtrace/event_store/pkg/logger"
	"github.com/solidtrace/event_store/storage"
)

const (
	maxLogsPerCommit = 10000
	tickInterval     = time.Second

	contentRetries = 3

	minBackoff = 100 * time.Millisecond
	maxBackoff = 30 * time.Second

	backlogInterval = time.Minute
)

var ErrStopped = errors.New("log processing stopped")

type contentError struct{ err error }

func (e contentError) Error() string { return e.err.Error() }
func (e contentError) Unwrap() error { return e.err }

func isContentError(err error) bool {
	var content contentError
	return errors.As(err, &content)
}

type Store interface {
	InsertLogBatches(projectID uint32, insert storage.LogInsert) error
	TryLogBatches(projectID uint32, batches []storage.LogBatch) error
	Ping() error
}

type Transform interface {
	Apply(projectID uint32, batches []storage.LogBatch) ([]storage.LogBatch, error)
}

type Processor struct {
	batches   *storage.PebbleWriter
	store     Store
	transform Transform
	clock     clock.Clock

	mu      sync.Mutex
	pending map[uint32]struct{}
	wake    chan struct{}

	failing          map[uint32]*failure
	lastBacklogCheck time.Time
	commits          map[uint32]*commitCounts

	*worker
}

type failure struct {
	retryAt time.Time
	backoff time.Duration
	content int
}

type commitCounts struct {
	commits int
	batches int
	logs    int
	took    time.Duration
	slowest time.Duration
}

func New(batches *storage.PebbleWriter, store Store, transform Transform, clock clock.Clock) *Processor {
	return &Processor{
		batches:   batches,
		store:     store,
		transform: transform,
		clock:     clock,
		pending:   make(map[uint32]struct{}),
		wake:      make(chan struct{}, 1),
		failing:   make(map[uint32]*failure),
		commits:   make(map[uint32]*commitCounts),
		worker:    newWorker(),
	}
}

func (p *Processor) Prepare() error {
	projects, err := p.batches.ProjectsWithLogBatches()
	if err != nil {
		return fmt.Errorf("list projects with log batches: %w", err)
	}
	for _, projectID := range projects {
		cursor, err := p.batches.LogProcessingCursor(projectID)
		if err != nil {
			return fmt.Errorf("read log processing cursor of project %d: %w", projectID, err)
		}
		if cursor != uuid.Nil {
			if err := p.batches.DeleteLogBatchesUpTo(projectID, cursor); err != nil {
				return fmt.Errorf("delete stored log batches of project %d: %w", projectID, err)
			}
		}
		p.Notify(projectID)
	}
	return nil
}

func (p *Processor) Notify(projectID uint32) {
	p.markPending(projectID)
	select {
	case p.wake <- struct{}{}:
	default:
	}
}

func (p *Processor) markPending(projectID uint32) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.pending[projectID] = struct{}{}
}

func (p *Processor) takeDue() (projectID uint32, ok bool, retryAt time.Time) {
	now := time.Now()
	p.mu.Lock()
	defer p.mu.Unlock()
	for projectID := range p.pending {
		failed := p.failing[projectID]
		if failed == nil || !failed.retryAt.After(now) {
			delete(p.pending, projectID)
			return projectID, true, time.Time{}
		}
		if retryAt.IsZero() || failed.retryAt.Before(retryAt) {
			retryAt = failed.retryAt
		}
	}
	return 0, false, retryAt
}

func (p *Processor) Start() {
	p.start(p.run)
}

func (p *Processor) Stop() {
	p.halt()
}

func (p *Processor) run() {
	tick := time.NewTicker(tickInterval)
	defer tick.Stop()

	for {
		if err := p.ProcessUntilCaughtUp(); errors.Is(err, ErrStopped) {
			return
		}
		select {
		case <-p.stop:
			return
		case <-p.wake:
		case <-tick.C:
		}
	}
}

func (p *Processor) ProcessUntilCaughtUp() error {
	for {
		p.checkBacklog()
		if p.stopped() {
			return ErrStopped
		}
		projectID, ok, retryAt := p.takeDue()
		if ok {
			p.processProject(projectID)
			continue
		}
		if retryAt.IsZero() {
			return nil
		}
		if !p.waitUntil(retryAt) {
			return ErrStopped
		}
	}
}

func (p *Processor) waitUntil(t time.Time) bool {
	timer := time.NewTimer(time.Until(t))
	defer timer.Stop()
	select {
	case <-p.stop:
		return false
	case <-p.wake:
	case <-timer.C:
	}
	return true
}

func (p *Processor) processProject(projectID uint32) {
	more, err := p.storeLogs(projectID)
	switch {
	case errors.Is(err, ErrStopped):
		p.markPending(projectID)
	case err != nil:
		p.retryLater(projectID, err)
	default:
		delete(p.failing, projectID)
		if more {
			p.markPending(projectID)
		}
	}
}

func (p *Processor) retryLater(projectID uint32, err error) {
	failed := p.failing[projectID]
	if failed == nil {
		failed = &failure{backoff: minBackoff}
		p.failing[projectID] = failed
	}
	if isContentError(err) {
		failed.content++
		logger.L.Error("Log processing content error, retrying", "project_id", projectID, "error", err, "retry_in", failed.backoff)
	} else {
		logger.L.Error("Log processing store error, retrying", "project_id", projectID, "error", err, "retry_in", failed.backoff)
	}
	failed.retryAt = time.Now().Add(failed.backoff)
	failed.backoff = min(2*failed.backoff, maxBackoff)
	p.markPending(projectID)
}

func (p *Processor) storeLogs(projectID uint32) (more bool, err error) {
	cursor, err := p.batches.LogProcessingCursor(projectID)
	if err != nil {
		return false, fmt.Errorf("read log processing cursor: %w", err)
	}
	recorded, err := p.batches.RecordedLogInsert(projectID)
	if err != nil {
		return false, fmt.Errorf("read the recorded range of log batches: %w", err)
	}
	batches, err := p.batches.LogBatchesAfter(projectID, cursor, maxLogsPerCommit)
	if err != nil {
		return false, fmt.Errorf("read log batches: %w", err)
	}
	again := bytes.Compare(recorded[:], cursor[:]) > 0
	if again {
		if kept := upTo(batches, recorded); len(kept) > 0 {
			batches = kept
		} else {
			again = false
		}
	}
	if len(batches) == 0 {
		return false, nil
	}
	logs := 0
	for _, batch := range batches {
		logs += len(batch.Logs)
	}
	last := batches[len(batches)-1].ID
	if !again {
		if err := p.batches.RecordLogInsert(projectID, last); err != nil {
			return false, fmt.Errorf("record the range of log batches: %w", err)
		}
	}

	arrived := batches
	batches, err = p.transform.Apply(projectID, batches)
	if err != nil {
		return false, fmt.Errorf("run log transform: %w", err)
	}

	insert := storage.LogInsert{After: cursor, UpTo: last, Batches: batches, Again: again, Dropped: droppedLogs(arrived, batches)}
	began := time.Now()
	err = p.classify(p.store.InsertLogBatches(projectID, insert))
	if failed := p.failing[projectID]; isContentError(err) && failed != nil && failed.content >= contentRetries {
		err = p.storeApart(projectID, insert)
	}
	if err != nil {
		return false, fmt.Errorf("store logs: %w", err)
	}
	p.countCommit(projectID, len(batches), logs, time.Since(began))

	if err := p.batches.SetLogProcessingCursor(projectID, last); err != nil {
		return false, fmt.Errorf("move log processing cursor: %w", err)
	}
	if err := p.batches.DeleteLogBatchesUpTo(projectID, last); err != nil {
		logger.L.Warn("Deleting stored log batches failed", "project_id", projectID, "error", err)
	}
	return logs >= maxLogsPerCommit || again, nil
}

func droppedLogs(arrived, kept []storage.LogBatch) map[storage.LogSource]int64 {
	logs, left := 0, 0
	for i := range arrived {
		logs += len(arrived[i].Logs)
	}
	for i := range kept {
		left += len(kept[i].Logs)
	}
	if left == logs {
		return nil
	}
	ids := make(map[uuid.UUID]bool, left)
	for _, batch := range kept {
		for _, log := range batch.Logs {
			ids[log.ID] = true
		}
	}
	dropped := map[storage.LogSource]int64{}
	for _, batch := range arrived {
		for _, log := range batch.Logs {
			if !ids[log.ID] {
				dropped[storage.SourceOf(log)]++
			}
		}
	}
	return dropped
}

func upTo(batches []storage.LogBatch, last uuid.UUID) []storage.LogBatch {
	for i, batch := range batches {
		if bytes.Compare(batch.ID[:], last[:]) > 0 {
			return batches[:i]
		}
	}
	return batches
}

func (p *Processor) classify(err error) error {
	if err == nil || storage.StoreFailure(err) || p.store.Ping() != nil {
		return err
	}
	return contentError{err}
}

type batchedLog struct {
	batchID uuid.UUID
	log     models.Log
}

type rejectedLog struct {
	batchedLog
	err error
}

func (p *Processor) storeApart(projectID uint32, insert storage.LogInsert) error {
	var logs []batchedLog
	for _, batch := range insert.Batches {
		for _, log := range batch.Logs {
			logs = append(logs, batchedLog{batch.ID, log})
		}
	}
	rejected, err := p.rejectedLogs(projectID, logs)
	if err != nil {
		return err
	}

	skip := make(map[uuid.UUID]bool, len(rejected))
	for _, r := range rejected {
		skip[r.log.ID] = true
	}
	kept := insert
	kept.Batches = make([]storage.LogBatch, len(insert.Batches))
	for i, batch := range insert.Batches {
		kept.Batches[i] = storage.LogBatch{ID: batch.ID}
		for _, log := range batch.Logs {
			if !skip[log.ID] {
				kept.Batches[i].Logs = append(kept.Batches[i].Logs, log)
			}
		}
	}
	if err := p.classify(p.store.InsertLogBatches(projectID, kept)); err != nil {
		return err
	}

	for _, r := range rejected {
		logger.L.Error("Log processing skipped a Log",
			"project_id", projectID,
			"batch_id", r.batchID.String(),
			"log_id", r.log.ID.String(),
			"error", r.err)
	}
	return nil
}

func (p *Processor) rejectedLogs(projectID uint32, logs []batchedLog) ([]rejectedLog, error) {
	if len(logs) == 0 {
		return nil, nil
	}
	if p.stopped() {
		return nil, ErrStopped
	}
	err := p.classify(p.store.TryLogBatches(projectID, batchesOf(logs)))
	if err == nil || !isContentError(err) {
		return nil, err
	}
	if len(logs) == 1 {
		return []rejectedLog{{logs[0], err}}, nil
	}
	half := len(logs) / 2
	first, err := p.rejectedLogs(projectID, logs[:half])
	if err != nil {
		return nil, err
	}
	second, err := p.rejectedLogs(projectID, logs[half:])
	if err != nil {
		return nil, err
	}
	return append(first, second...), nil
}

func batchesOf(logs []batchedLog) []storage.LogBatch {
	var batches []storage.LogBatch
	for _, l := range logs {
		if n := len(batches); n == 0 || batches[n-1].ID != l.batchID {
			batches = append(batches, storage.LogBatch{ID: l.batchID})
		}
		last := &batches[len(batches)-1]
		last.Logs = append(last.Logs, l.log)
	}
	return batches
}

func (p *Processor) countCommit(projectID uint32, batches, logs int, took time.Duration) {
	c := p.commits[projectID]
	if c == nil {
		c = &commitCounts{}
		p.commits[projectID] = c
	}
	c.commits++
	c.batches += batches
	c.logs += logs
	c.took += took
	c.slowest = max(c.slowest, took)
}

func (p *Processor) checkBacklog() {
	now := p.clock.Now()
	if now.Sub(p.lastBacklogCheck) < backlogInterval {
		return
	}
	if !p.lastBacklogCheck.IsZero() {
		p.logCommits(now.Sub(p.lastBacklogCheck))
	}
	clear(p.commits)
	p.lastBacklogCheck = now
	p.logBacklog(now)
}

func (p *Processor) logCommits(window time.Duration) {
	for projectID, c := range p.commits {
		logger.L.Info("Log processing commits",
			"kind", "log_commits",
			"project_id", projectID,
			"seconds", window.Seconds(),
			"commits", c.commits,
			"batches", c.batches,
			"logs", c.logs,
			"took_ms", float64(c.took.Microseconds())/1000,
			"slowest_ms", float64(c.slowest.Microseconds())/1000)
	}
}

func (p *Processor) logBacklog(now time.Time) {
	oldest, err := p.batches.OldestLogBatches()
	if err != nil {
		logger.L.Error("Log backlog check failed", "error", err)
		return
	}
	for _, batch := range oldest {
		if behind := now.Sub(storage.LogBatchWrittenAt(batch.BatchID)); behind > storage.LogProcessingLag {
			logger.L.Warn("Log processing is behind", "project_id", batch.ProjectID, "behind", behind.Round(time.Second).String())
		}
	}
}

func (p *Processor) stopped() bool {
	select {
	case <-p.stop:
		return true
	default:
		return false
	}
}

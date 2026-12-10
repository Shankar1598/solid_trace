package spanprocessing

import (
	"bytes"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/solidtrace/event_store/models"
	"github.com/solidtrace/event_store/pkg/logger"
	"github.com/solidtrace/event_store/storage"
)

const (
	maxBytesPerInsert = 8 << 20
	tickInterval      = time.Second

	minBackoff = 100 * time.Millisecond
	maxBackoff = 30 * time.Second
)

var ErrStopped = errors.New("span processing stopped")

type Store interface {
	InsertSpans(projectID uint32, insert storage.SpanInsert) error
}

type Processor struct {
	batches *storage.PebbleWriter
	store   Store

	mu      sync.Mutex
	pending map[uint32]struct{}
	wake    chan struct{}

	failing map[uint32]*failure

	stop     chan struct{}
	stopOnce sync.Once
	done     chan struct{}
	started  bool
}

type failure struct {
	retryAt time.Time
	backoff time.Duration
}

func New(batches *storage.PebbleWriter, store Store) *Processor {
	return &Processor{
		batches: batches,
		store:   store,
		pending: map[uint32]struct{}{},
		wake:    make(chan struct{}, 1),
		failing: map[uint32]*failure{},
		stop:    make(chan struct{}),
		done:    make(chan struct{}),
	}
}

func (p *Processor) Prepare() error {
	projects, err := p.batches.ProjectsWithTransactionBatches()
	if err != nil {
		return fmt.Errorf("list projects with transaction batches: %w", err)
	}
	for _, projectID := range projects {
		cursor, err := p.batches.SpanProcessingCursor(projectID)
		if err != nil {
			return fmt.Errorf("read span processing cursor of project %d: %w", projectID, err)
		}
		if cursor != uuid.Nil {
			if err := p.batches.DeleteTransactionBatchesUpTo(projectID, cursor); err != nil {
				return fmt.Errorf("delete stored transaction batches of project %d: %w", projectID, err)
			}
		}
		p.Notify(projectID)
	}
	return nil
}

func (p *Processor) Notify(projectID uint32) {
	p.mu.Lock()
	p.pending[projectID] = struct{}{}
	p.mu.Unlock()
	select {
	case p.wake <- struct{}{}:
	default:
	}
}

func (p *Processor) Start() {
	p.started = true
	go func() {
		defer close(p.done)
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
	}()
}

func (p *Processor) Stop() {
	p.stopOnce.Do(func() { close(p.stop) })
	if p.started {
		<-p.done
	}
}

func (p *Processor) ProcessUntilCaughtUp() error {
	for {
		select {
		case <-p.stop:
			return ErrStopped
		default:
		}
		projectID, ok, retryAt := p.takeDue()
		if ok {
			p.processProject(projectID)
			continue
		}
		if retryAt.IsZero() {
			return nil
		}
		timer := time.NewTimer(time.Until(retryAt))
		select {
		case <-p.stop:
			timer.Stop()
			return ErrStopped
		case <-p.wake:
		case <-timer.C:
		}
		timer.Stop()
	}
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

func (p *Processor) processProject(projectID uint32) {
	more, err := p.storeSpans(projectID)
	if err != nil {
		failed := p.failing[projectID]
		if failed == nil {
			failed = &failure{backoff: minBackoff}
			p.failing[projectID] = failed
		}
		logger.L.Error("Span processing failed, retrying", "project_id", projectID, "error", err, "retry_in", failed.backoff)
		failed.retryAt = time.Now().Add(failed.backoff)
		failed.backoff = min(2*failed.backoff, maxBackoff)
		more = true
	} else {
		delete(p.failing, projectID)
	}
	if more {
		p.mu.Lock()
		p.pending[projectID] = struct{}{}
		p.mu.Unlock()
	}
}

func (p *Processor) storeSpans(projectID uint32) (more bool, err error) {
	cursor, err := p.batches.SpanProcessingCursor(projectID)
	if err != nil {
		return false, fmt.Errorf("read span processing cursor: %w", err)
	}
	recorded, err := p.batches.RecordedSpanInsert(projectID)
	if err != nil {
		return false, fmt.Errorf("read the recorded range of transaction batches: %w", err)
	}
	batches, err := p.batches.TransactionBatchesAfter(projectID, cursor, maxBytesPerInsert)
	if err != nil {
		return false, fmt.Errorf("read transaction batches: %w", err)
	}
	again := bytes.Compare(recorded[:], cursor[:]) > 0
	if again {
		for i, batch := range batches {
			if bytes.Compare(batch.ID[:], recorded[:]) > 0 {
				batches = batches[:i]
				break
			}
		}
		again = len(batches) > 0
	}
	if len(batches) == 0 {
		return false, nil
	}
	last := batches[len(batches)-1].ID
	if !again {
		if err := p.batches.RecordSpanInsert(projectID, last); err != nil {
			return false, fmt.Errorf("record the range of transaction batches: %w", err)
		}
	}

	var spans []models.Span
	for _, batch := range batches {
		for _, transaction := range batch.Transactions {
			rows, err := spansOf(transaction)
			if err != nil {
				logger.L.Error("Span processing skipped a Transaction", "project_id", projectID, "batch_id", batch.ID.String(), "error", err)
				continue
			}
			spans = append(spans, rows...)
		}
	}
	if err := p.store.InsertSpans(projectID, storage.SpanInsert{After: cursor, UpTo: last, Spans: spans}); err != nil {
		return false, fmt.Errorf("store spans: %w", err)
	}
	if err := p.batches.SetSpanProcessingCursor(projectID, last); err != nil {
		return false, fmt.Errorf("move span processing cursor: %w", err)
	}
	if err := p.batches.DeleteTransactionBatchesUpTo(projectID, last); err != nil {
		logger.L.Warn("Deleting stored transaction batches failed", "project_id", projectID, "error", err)
	}
	return true, nil
}

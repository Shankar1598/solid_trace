package processing

import (
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/solidtrace/event_store/pkg/clock"
	"github.com/solidtrace/event_store/pkg/logger"
)

type CleanupEvents interface {
	ProjectsWithEvents() ([]uint32, error)
	DeleteProjectEvents(projectID uint32) error
}

type CleanupIndex interface {
	DeleteProjectEventRows(projectID uint32) error
}

type CleanupIssues interface {
	DeleteProjectIssues(projectID uint32) error
}

type Projects interface {
	ProjectLogRetention() (map[uint32]int, error)
}

const retryCleanupAfter = time.Minute

type Cleanup struct {
	events   CleanupEvents
	index    CleanupIndex
	issues   CleanupIssues
	projects Projects
	clock    clock.Clock

	batchLock sync.Locker

	stop     chan struct{}
	stopOnce sync.Once
	started  bool
	done     chan struct{}
}

func NewCleanup(events CleanupEvents, index CleanupIndex, issues CleanupIssues, projects Projects, batchLock sync.Locker, clock clock.Clock) *Cleanup {
	return &Cleanup{
		events: events, index: index, issues: issues, projects: projects, batchLock: batchLock, clock: clock,
		stop: make(chan struct{}), done: make(chan struct{}),
	}
}

func (c *Cleanup) Start() {
	c.started = true
	go c.run()
}

func (c *Cleanup) Stop() {
	c.stopOnce.Do(func() { close(c.stop) })
	if c.started {
		<-c.done
	}
}

func (c *Cleanup) run() {
	defer close(c.done)
	for {
		wait := retryCleanupAfter
		if err := c.DeleteEventsOfDeletedProjects(); err != nil {
			logger.L.Error("Deleting the Events of deleted Projects failed, retrying", "error", err, "retry_in", wait)
		} else {
			now := c.clock.Now().UTC()
			wait = now.Truncate(24 * time.Hour).Add(24 * time.Hour).Sub(now)
		}
		timer := time.NewTimer(wait)
		select {
		case <-c.stop:
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

func (c *Cleanup) DeleteEventsOfDeletedProjects() error {
	existing, err := c.projects.ProjectLogRetention()
	if err != nil {
		return fmt.Errorf("read projects: %w", err)
	}
	if len(existing) == 0 {
		logger.L.Warn("Console's projects table has no rows, so no Project's Events are deleted this pass")
		return nil
	}
	withEvents, err := c.events.ProjectsWithEvents()
	if err != nil {
		return fmt.Errorf("list projects with events: %w", err)
	}
	var failed []error
	for _, projectID := range withEvents {
		if _, ok := existing[projectID]; ok {
			continue
		}
		logger.L.Info("Deleting the Events of a deleted Project", "project_id", projectID)
		if err := c.deleteProject(projectID); err != nil {
			logger.L.Error("Deleting the Events of a deleted Project failed", "project_id", projectID, "error", err)
			failed = append(failed, fmt.Errorf("project %d: %w", projectID, err))
		}
	}
	return errors.Join(failed...)
}

func (c *Cleanup) deleteProject(projectID uint32) error {
	c.batchLock.Lock()
	defer c.batchLock.Unlock()

	if err := c.index.DeleteProjectEventRows(projectID); err != nil {
		return fmt.Errorf("delete event rows: %w", err)
	}
	if err := c.issues.DeleteProjectIssues(projectID); err != nil {
		return fmt.Errorf("delete issues: %w", err)
	}
	if err := c.events.DeleteProjectEvents(projectID); err != nil {
		return fmt.Errorf("delete events: %w", err)
	}
	return nil
}

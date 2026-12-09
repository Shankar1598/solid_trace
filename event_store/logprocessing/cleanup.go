package logprocessing

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/solidtrace/event_store/pkg/clock"
	"github.com/solidtrace/event_store/pkg/logger"
	"github.com/solidtrace/event_store/storage"
)

type CleanupStore interface {
	DayProjects(f storage.DayFamily) ([]uint32, error)
	DeleteDaysBefore(f storage.DayFamily, projectID uint32, day time.Time) error
	DeleteProjectDays(f storage.DayFamily, projectID uint32) error
	EnforceDiskLimit(limit storage.LogDiskLimit, families []storage.DayFamily) error
}

type SQLUsers interface {
	DropProjectUser(projectID uint32) error
}

type Family struct {
	Days      storage.DayFamily
	Retention func() (map[uint32]int, error)
}

type ArtifactStore interface {
	DeletePastRetention(ctx context.Context, now time.Time, retention map[int64]int) (storage.ArtifactSweep, error)
}

type Artifacts struct {
	Files     ArtifactStore
	Retention func() (map[int64]int, error)
}

type RetentionPass struct {
	DaysTook      time.Duration
	ArtifactsTook time.Duration
	storage.ArtifactSweep
}

const (
	cleanupAfterHour  = 5 * time.Minute
	retryCleanupAfter = time.Minute
)

var artifactPassTimeout = 30 * time.Minute

// Cleanup is the timer inside EventStore that keeps each family's days, as
// Logs, from outliving their Retention or their Project, and from passing
// the disk limit, and Artifacts from outliving Artifact Retention.
// Once a UTC day by its clock, and when it starts, it deletes the days past
// their family's Retention and every day of a deleted Project, then the
// Artifacts past Artifact Retention; a few minutes past each hour
// start, it enforces the disk limit. A failed run is tried again a minute
// later. A run of Artifact Retention that read the setting is not: a file
// that it could not delete waits for the next day's run.
type Cleanup struct {
	store     CleanupStore
	sqlUsers  SQLUsers
	families  []Family
	diskLimit storage.LogDiskLimit
	clock     clock.Clock
	artifacts *Artifacts
	passLock  sync.Mutex

	*worker
}

// NewCleanup constructs the cleanup of families, which drops a deleted
// Project's SQL user with its days, and of artifacts, which is nil for none.
// It reads the time from clock.
func NewCleanup(store CleanupStore, sqlUsers SQLUsers, diskLimit storage.LogDiskLimit, clock clock.Clock,
	artifacts *Artifacts, families ...Family) *Cleanup {
	return &Cleanup{
		store: store, sqlUsers: sqlUsers, families: families, diskLimit: diskLimit, clock: clock, artifacts: artifacts,
		worker: newWorker(),
	}
}

func (c *Cleanup) Start() {
	c.start(c.run)
}

func (c *Cleanup) Stop() {
	c.halt()
}

func (c *Cleanup) run() {
	var lastPass, lastArtifactPass time.Time
	for {
		c.passLock.Lock()
		now := c.clock.Now()
		day := storage.LogDay(now)
		failed := false
		if !day.Equal(lastPass) {
			if err := c.DeleteDaysPastRetention(now); err != nil {
				logRetry("Deleting days past their Retention failed, retrying", err)
				failed = true
			} else {
				lastPass = day
			}
		}
		if c.artifacts != nil && !day.Equal(lastArtifactPass) {
			retention, err := c.artifacts.Retention()
			if err != nil {
				logRetry("Reading Artifact Retention failed, retrying", err)
				failed = true
			} else {
				lastArtifactPass = day
				if _, err := c.deleteArtifactPastRetention(now, retention); err != nil {
					logger.L.Error("Deleting Artifacts past Artifact Retention failed, the next day's run tries again", "error", err)
				}
			}
		}
		if err := c.store.EnforceDiskLimit(c.diskLimit, c.days()); err != nil {
			logRetry("Enforcing the disk limit failed, retrying", err)
			failed = true
		}
		c.passLock.Unlock()

		wait := retryCleanupAfter
		if !failed {
			now = c.clock.Now()
			next := now.Truncate(time.Hour).Add(cleanupAfterHour)
			if !next.After(now) {
				next = next.Add(time.Hour)
			}
			wait = next.Sub(now)
		}
		select {
		case <-c.stop:
			return
		case <-c.clock.After(wait):
		}
	}
}

// RunDailyPass runs the daily pass now, apart from the timer's runs: the
// days past their family's Retention, then the Artifacts past Artifact
// Retention. It is the hook of the query API's POST /retention, for an
// operator or a test that cannot wait for the next UTC day.
func (c *Cleanup) RunDailyPass() (RetentionPass, error) {
	c.passLock.Lock()
	defer c.passLock.Unlock()
	now := c.clock.Now()
	var pass RetentionPass
	start := time.Now()
	daysErr := c.DeleteDaysPastRetention(now)
	pass.DaysTook = time.Since(start)
	if c.artifacts == nil {
		return pass, daysErr
	}
	start = time.Now()
	retention, artifactErr := c.artifacts.Retention()
	if artifactErr != nil {
		artifactErr = fmt.Errorf("read Artifact Retention: %w", artifactErr)
	} else {
		pass.ArtifactSweep, artifactErr = c.deleteArtifactPastRetention(now, retention)
	}
	pass.ArtifactsTook = time.Since(start)
	return pass, errors.Join(daysErr, artifactErr)
}

func (c *Cleanup) deleteArtifactPastRetention(now time.Time, retention map[int64]int) (storage.ArtifactSweep, error) {
	start := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), artifactPassTimeout)
	defer cancel()
	sweep, err := c.artifacts.Files.DeletePastRetention(ctx, now, retention)
	if sweep != (storage.ArtifactSweep{}) {
		logger.L.Info("Deleted Artifacts past Artifact Retention", "files", sweep.Deleted,
			"objects_with_no_row", sweep.Unreferenced, "took", time.Since(start))
	}
	return sweep, err
}

func logRetry(message string, err error) {
	logger.L.Error(message, "error", err, "retry_in", retryCleanupAfter)
}

func (c *Cleanup) days() []storage.DayFamily {
	days := make([]storage.DayFamily, len(c.families))
	for i, f := range c.families {
		days[i] = f.Days
	}
	return days
}

func (c *Cleanup) DeleteDaysPastRetention(now time.Time) error {
	var failed []error
	for _, f := range c.families {
		if err := c.deletePastRetention(f, now); err != nil {
			failed = append(failed, fmt.Errorf("%s: %w", f.Days.Name, err))
		}
	}
	return errors.Join(failed...)
}

func (c *Cleanup) deletePastRetention(f Family, now time.Time) error {
	name := f.Days.Name
	retention, err := f.Retention()
	if err != nil {
		return fmt.Errorf("read projects: %w", err)
	}
	if len(retention) == 0 {
		logger.L.Warn("Console's projects table has no rows, so no Project's days are deleted this pass", "family", name)
		return nil
	}
	projects, err := c.store.DayProjects(f.Days)
	if err != nil {
		return err
	}
	var failed []error
	for _, projectID := range projects {
		days, exists := retention[projectID]
		switch {
		case !exists:
			logger.L.Info("Deleting the days of a deleted Project", "family", name, "project_id", projectID)
			err = errors.Join(c.store.DeleteProjectDays(f.Days, projectID), c.sqlUsers.DropProjectUser(projectID))
		case days < 1:
			logger.L.Error("Keeping the days of a Project with no valid Retention", "family", name, "project_id", projectID)
			continue
		default:
			err = c.store.DeleteDaysBefore(f.Days, projectID, storage.FirstLogDayKept(now, days))
		}
		if err != nil {
			logger.L.Error("Deleting days past their Retention failed", "family", name, "project_id", projectID, "error", err)
			failed = append(failed, fmt.Errorf("project %d: %w", projectID, err))
		}
	}
	return errors.Join(failed...)
}

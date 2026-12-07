package logprocessing

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/solidtrace/event_store/pkg/clock"
	"github.com/solidtrace/event_store/pkg/logger"
	"github.com/solidtrace/event_store/storage"
)

type fakeCleanup struct {
	mu           sync.Mutex
	steps        []string
	artifactRuns []artifactRun
	daysErr      error
	deleteErr    error
	retentionErr error
}

type artifactRun struct {
	now       time.Time
	retention map[int64]int
}

func (f *fakeCleanup) step(name string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.steps = append(f.steps, name)
}

func (f *fakeCleanup) done() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.steps)
}

func (f *fakeCleanup) fail(days, delete, retention error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.daysErr, f.deleteErr, f.retentionErr = days, delete, retention
}

func (f *fakeCleanup) DayProjects(storage.DayFamily) ([]uint32, error) { return []uint32{1}, nil }

func (f *fakeCleanup) DeleteDaysBefore(storage.DayFamily, uint32, time.Time) error {
	f.step("days")
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.daysErr
}

func (f *fakeCleanup) DeleteProjectDays(storage.DayFamily, uint32) error { return nil }

func (f *fakeCleanup) EnforceDiskLimit(storage.LogDiskLimit, []storage.DayFamily) error {
	f.step("disk limit")
	return nil
}

func (f *fakeCleanup) DeletePastRetention(_ context.Context, now time.Time, retention map[int64]int) (storage.ArtifactSweep, error) {
	f.step("artifact")
	f.mu.Lock()
	defer f.mu.Unlock()
	f.artifactRuns = append(f.artifactRuns, artifactRun{now, retention})
	return storage.ArtifactSweep{Deleted: 3, Unreferenced: 1}, f.deleteErr
}

func (f *fakeCleanup) artifactRetention() (map[int64]int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.retentionErr != nil {
		return nil, f.retentionErr
	}
	return map[int64]int{1: 7}, nil
}

type noSQLUsers struct{}

func (noSQLUsers) DropProjectUser(uint32) error { return nil }

var testStart = time.Date(2026, 12, 1, 6, 0, 0, 0, time.UTC)

func newTestCleanup() (*Cleanup, *fakeCleanup, *clock.Manual) {
	logger.Init()
	fake := &fakeCleanup{}
	manual := clock.NewManual(testStart)
	cleanup := NewCleanup(fake, noSQLUsers{}, storage.LogDiskLimit{}, manual,
		&Artifacts{Files: fake, Retention: fake.artifactRetention},
		Family{Days: storage.LogDays, Retention: func() (map[uint32]int, error) { return map[uint32]int{1: 30}, nil }})
	return cleanup, fake, manual
}

func tick(manual *clock.Manual, d time.Duration) {
	manual.Advance(d)
	manual.BlockUntilTimers(1)
}

func expectSteps(t *testing.T, fake *fakeCleanup, want ...string) {
	t.Helper()
	if got := fake.done(); !slices.Equal(got, want) {
		t.Errorf("Expected the steps %q, got %q", want, got)
	}
}

func TestTheDailyPassAtStartRunsArtifactRetentionAfterTheDays(t *testing.T) {
	cleanup, fake, manual := newTestCleanup()
	cleanup.Start()
	defer cleanup.Stop()
	manual.BlockUntilTimers(1)

	expectSteps(t, fake, "days", "artifact", "disk limit")
	if run := fake.artifactRuns[0]; !run.now.Equal(testStart) || run.retention[1] != 7 {
		t.Errorf("Expected Artifact Retention at %v with 7 days, got %+v", testStart, run)
	}
}

func TestAnArtifactThatCannotBeDeletedWaitsForTheNextDaysRun(t *testing.T) {
	cleanup, fake, manual := newTestCleanup()
	fake.fail(nil, errors.New("the bucket refused"), nil)
	cleanup.Start()
	defer cleanup.Stop()
	manual.BlockUntilTimers(1)

	tick(manual, time.Minute)
	expectSteps(t, fake, "days", "artifact", "disk limit")
	tick(manual, 4*time.Minute)
	expectSteps(t, fake, "days", "artifact", "disk limit", "disk limit")

	tick(manual, 24*time.Hour)
	expectSteps(t, fake, "days", "artifact", "disk limit", "disk limit", "days", "artifact", "disk limit")
}

func TestTheDaysAndArtifactRetentionKeepTheirOwnDays(t *testing.T) {
	t.Run("a failed delete of days runs again a minute later, Artifact Retention does not", func(t *testing.T) {
		cleanup, fake, manual := newTestCleanup()
		fake.fail(errors.New("ClickHouse refused"), nil, nil)
		cleanup.Start()
		defer cleanup.Stop()
		manual.BlockUntilTimers(1)

		fake.fail(nil, nil, nil)
		tick(manual, time.Minute)
		expectSteps(t, fake, "days", "artifact", "disk limit", "days", "disk limit")
	})
	t.Run("a failed read of Artifact Retention runs again a minute later, the days do not", func(t *testing.T) {
		cleanup, fake, manual := newTestCleanup()
		fake.fail(nil, nil, errors.New("Console's database is locked"))
		cleanup.Start()
		defer cleanup.Stop()
		manual.BlockUntilTimers(1)

		fake.fail(nil, nil, nil)
		tick(manual, time.Minute)
		expectSteps(t, fake, "days", "disk limit", "artifact", "disk limit")
	})
}

func TestRunDailyPassRunsTheDaysAndArtifactRetentionNow(t *testing.T) {
	cleanup, fake, _ := newTestCleanup()
	pass, err := cleanup.RunDailyPass()
	if err != nil {
		t.Fatal(err)
	}
	if pass.ArtifactSweep != (storage.ArtifactSweep{Deleted: 3, Unreferenced: 1}) {
		t.Errorf("Expected the sweep's counts, got %+v", pass.ArtifactSweep)
	}
	expectSteps(t, fake, "days", "artifact")
}

type stuckArtifact struct{}

func (stuckArtifact) DeletePastRetention(ctx context.Context, _ time.Time, _ map[int64]int) (storage.ArtifactSweep, error) {
	<-ctx.Done()
	return storage.ArtifactSweep{}, ctx.Err()
}

func TestAnArtifactRetentionThatHangsEndsAtItsTimeoutAndFreesTheNextPass(t *testing.T) {
	timeout := artifactPassTimeout
	artifactPassTimeout = 50 * time.Millisecond
	t.Cleanup(func() { artifactPassTimeout = timeout })
	cleanup, _, _ := newTestCleanup()
	cleanup.artifacts.Files = stuckArtifact{}

	for pass := 1; pass <= 2; pass++ {
		ended := make(chan error, 1)
		go func() {
			_, err := cleanup.RunDailyPass()
			ended <- err
		}()
		select {
		case err := <-ended:
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("pass %d: Expected the Artifact part's deadline error, got %v", pass, err)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("pass %d did not end at the Artifact part's timeout", pass)
		}
	}
}

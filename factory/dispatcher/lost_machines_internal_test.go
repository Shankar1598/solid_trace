package dispatcher

import (
	"database/sql"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
)

// endedExecution is an ended Execution of a Run, as the store keeps it.
type endedExecution struct {
	id, endReason, form, by, lost string
	// started is false for an Execution that did not start.
	started bool
}

// The Restore of a new Execution after a take-over: the walk over the
// Run's ended Executions, newest first, passes over a take-over that did
// not start and a take-over whose setup failed, and stops at a headless
// Execution that ended for another reason.
func TestTheRestoreAfterATakeOver(t *testing.T) {
	takeOver := endedExecution{id: "t1", endReason: dispatcherapi.EndSessionEnded, form: dispatcherapi.FormInteractive,
		by: "ana@example.com", started: true}
	for _, c := range []struct {
		name string
		// executions are the Run's ended Executions, oldest first.
		executions []endedExecution
		want       *dispatcherapi.Restore
	}{
		{"a take-over", []endedExecution{takeOver},
			&dispatcherapi.Restore{Reason: dispatcherapi.TakeOverEnded, Executions: []string{"t1"}, By: "ana@example.com"}},
		{"a take-over that did not start after a take-over", []endedExecution{takeOver,
			{id: "t2", endReason: dispatcherapi.EndStopped, form: dispatcherapi.FormInteractive, by: "ben@example.com"}},
			&dispatcherapi.Restore{Reason: dispatcherapi.TakeOverEnded, Executions: []string{"t1"}, By: "ana@example.com"}},
		{"a take-over whose setup failed after a take-over", []endedExecution{takeOver,
			{id: "t2", endReason: dispatcherapi.EndSetupFailed + ": clone", form: dispatcherapi.FormInteractive,
				by: "ben@example.com", started: true}},
			&dispatcherapi.Restore{Reason: dispatcherapi.TakeOverEnded, Executions: []string{"t1"}, By: "ana@example.com"}},
		{"a lost machine after a take-over", []endedExecution{takeOver,
			{id: "h1", endReason: dispatcherapi.EndPreempted, lost: dispatcherapi.EndPreempted, started: true}},
			&dispatcherapi.Restore{Reason: dispatcherapi.EndPreempted, Executions: []string{"h1", "t1"}}},
		{"a headless Execution that ended after a take-over", []endedExecution{takeOver,
			{id: "h1", endReason: dispatcherapi.EndReported, started: true}}, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := testStore(t, filepath.Join(t.TempDir(), "d.sqlite3"))
			at := time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC)
			if err := s.insertRun(storedRun{Run: dispatcherapi.Run{ID: "run1", Organization: "example", Project: "shop",
				Prompt: "Fix the cart", State: dispatcherapi.StateQueued, CreatedAt: at}, organizationID: "1",
				projectID: "2", repository: "bitbucket.org/example/shop", trigger: triggerPerson}); err != nil {
				t.Fatal(err)
			}
			for i, e := range c.executions {
				dispatched := at.Add(time.Duration(i) * time.Minute)
				started := sql.NullInt64{Int64: dispatched.Add(time.Second).UnixMicro(), Valid: e.started}
				ended := endOf(c.executions, e.id, at)
				if _, err := s.db.Exec(`INSERT INTO executions (id, run_id, state, dispatched_at, started_at, ended_at,
					end_reason, form, taken_over_by_name, machine_lost, lost_restarted) VALUES (?, 'run1', ?, ?, ?, ?, ?, ?, ?, ?, 1)`,
					e.id, dispatcherapi.ExecutionEnded, dispatched.UnixMicro(), started, ended.UnixMicro(), e.endReason,
					e.form, e.by, e.lost); err != nil {
					t.Fatal(err)
				}
			}
			tx, err := s.db.Begin()
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback()

			got, err := restoreOf(tx, "run1", "new")
			if err != nil {
				t.Fatal(err)
			}
			if c.want == nil {
				if got != nil {
					t.Errorf("the Restore is %+v, want none", got)
				}
				return
			}
			if got == nil || got.Reason != c.want.Reason || !slices.Equal(got.Executions, c.want.Executions) ||
				got.By != c.want.By {
				t.Fatalf("the Restore is %+v, want %+v", got, c.want)
			}
			// The end of the newest Execution that the Restore names.
			if want := endOf(c.executions, c.want.Executions[0], at); !got.LostAt.Equal(want) {
				t.Errorf("the Restore's time is %s, want %s", got.LostAt, want)
			}
		})
	}
}

// endOf is the end time that TestTheRestoreAfterATakeOver gives the
// Execution id.
func endOf(executions []endedExecution, id string, at time.Time) time.Time {
	i := slices.IndexFunc(executions, func(e endedExecution) bool { return e.id == id })
	return at.Add(time.Duration(i)*time.Minute + 30*time.Second)
}

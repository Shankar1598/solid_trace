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
	id, endReason, form, by, lost, notSaved string
	// started is false for an Execution that did not start.
	started bool
	// worked is true when its harness or its terminal started: the end
	// has an exit code.
	worked bool
}

// The Restore of a new Execution after a take-over: the walk over the
// Run's ended Executions, newest first, passes over an Execution that
// changed no saved work, or whose work can be lost. It stops at an
// Execution that worked, and whose end kept its work.
func TestTheRestoreAfterATakeOver(t *testing.T) {
	takeOver := endedExecution{id: "t1", endReason: dispatcherapi.EndSessionEnded, form: dispatcherapi.FormInteractive,
		by: "ana@example.com", started: true, worked: true}
	headless := func(endReason string, worked bool) endedExecution {
		return endedExecution{id: "h1", endReason: endReason, started: true, worked: worked}
	}
	second := func(endReason string) endedExecution {
		return endedExecution{id: "t2", endReason: endReason, form: dispatcherapi.FormInteractive, by: "ben@example.com",
			started: true}
	}
	saveFailed, wrapperDied := takeOver, second("the wrapper exited with code 137")
	saveFailed.notSaved = notSavedFailed
	wrapperDied.worked, wrapperDied.notSaved = true, notSavedNoEndCall
	died := headless("the wrapper exited with code 137", true)
	died.notSaved = notSavedNoEndCall
	failedAfterTakeOver := second(dispatcherapi.EndSessionEnded)
	failedAfterTakeOver.worked, failedAfterTakeOver.notSaved = true, notSavedFailed
	restoreOfT1 := &dispatcherapi.Restore{Reason: dispatcherapi.TakeOverEnded, Executions: []string{"t1"}, By: "ana@example.com"}
	restoreOfT2AndT1 := &dispatcherapi.Restore{Reason: dispatcherapi.TakeOverEnded, Executions: []string{"t2", "t1"},
		By: "ben@example.com"}
	for _, c := range []struct {
		name string
		// executions are the Run's ended Executions, oldest first.
		executions []endedExecution
		want       *dispatcherapi.Restore
	}{
		{"a take-over", []endedExecution{takeOver}, restoreOfT1},
		{"a take-over that did not start after a take-over", []endedExecution{takeOver,
			{id: "t2", endReason: dispatcherapi.EndStopped, form: dispatcherapi.FormInteractive, by: "ben@example.com"}},
			restoreOfT1},
		{"a take-over whose setup failed after a take-over", []endedExecution{takeOver,
			second(dispatcherapi.EndSetupFailed + ": clone")}, restoreOfT2AndT1},
		{"a take-over that was stopped in its setup after a take-over", []endedExecution{takeOver,
			second(dispatcherapi.EndStopped)}, restoreOfT2AndT1},
		{"a headless Execution that was stopped in its setup after a take-over", []endedExecution{takeOver,
			headless(dispatcherapi.EndStopped, false)}, restoreOfT1},
		{"a take-over of a headless Execution in its setup, stopped in its own setup", []endedExecution{takeOver,
			headless(dispatcherapi.EndTakenOver, false), second(dispatcherapi.EndStopped)}, restoreOfT2AndT1},
		{"a headless Execution whose setup failed after a take-over", []endedExecution{takeOver,
			headless(dispatcherapi.EndSetupFailed+": clone", false)}, restoreOfT1},
		{"a headless Execution that was stopped at work after a take-over", []endedExecution{takeOver,
			headless(dispatcherapi.EndStopped, true)}, nil},
		{"a take-over whose terminal did not start, after a headless Execution that worked", []endedExecution{takeOver,
			headless(dispatcherapi.EndTakenOver, true), second(dispatcherapi.EndSetupFailed + ": start the take-over")},
			&dispatcherapi.Restore{Reason: dispatcherapi.TakeOverEnded, Executions: []string{"t2"}, By: "ben@example.com"}},
		{"a take-over whose save failed", []endedExecution{saveFailed},
			&dispatcherapi.Restore{Reason: dispatcherapi.TakeOverEnded, Executions: []string{"t1"}, By: "ana@example.com",
				SaveFailed: true}},
		{"a take-over whose save failed after a take-over", []endedExecution{takeOver, failedAfterTakeOver},
			&dispatcherapi.Restore{Reason: dispatcherapi.TakeOverEnded, Executions: []string{"t2", "t1"},
				By: "ben@example.com", SaveFailed: true}},
		{"a take-over whose wrapper died after a take-over", []endedExecution{takeOver, wrapperDied},
			&dispatcherapi.Restore{Reason: dispatcherapi.TakeOverEnded, Executions: []string{"t2", "t1"},
				By: "ben@example.com", SaveFailed: true}},
		{"a headless Execution whose wrapper died after a take-over", []endedExecution{takeOver, died},
			&dispatcherapi.Restore{Reason: dispatcherapi.WrapperLost, Executions: []string{"h1", "t1"}}},
		{"a headless Execution whose wrapper died, with no take-over before it", []endedExecution{died}, nil},
		{"a lost machine after a take-over", []endedExecution{takeOver,
			{id: "h1", endReason: dispatcherapi.EndPreempted, lost: dispatcherapi.EndPreempted, started: true}},
			&dispatcherapi.Restore{Reason: dispatcherapi.EndPreempted, Executions: []string{"h1", "t1"}}},
		{"a headless Execution that ended after a take-over", []endedExecution{takeOver,
			headless(dispatcherapi.EndReported, true)}, nil},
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
				exit := sql.NullInt64{Valid: e.worked}
				if _, err := s.db.Exec(`INSERT INTO executions (id, run_id, state, dispatched_at, started_at, ended_at,
					end_reason, form, taken_over_by_name, machine_lost, lost_restarted, exit_code, not_saved)
					VALUES (?, 'run1', ?, ?, ?, ?, ?, ?, ?, ?, 1, ?, ?)`,
					e.id, dispatcherapi.ExecutionEnded, dispatched.UnixMicro(), started, ended.UnixMicro(), e.endReason,
					e.form, e.by, e.lost, exit, e.notSaved); err != nil {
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
				got.By != c.want.By || got.SaveFailed != c.want.SaveFailed {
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

// The ends that the Dispatcher keeps, through a hand-back: a failed save
// at the end of the take-over is in the Restore. The take-over stays in
// the Restore when the wrapper of the next Execution dies in its setup,
// and when the setup of the one after it fails.
func TestTheRestoreKeepsTheSaveOfATakeOverUntilAnExecutionWorks(t *testing.T) {
	w := newAdminWorld(t)
	handBackPeople(w)
	takenOverRun(t, w, "0.28.0")
	s := w.d.store
	if rec := handBackCall(w, "stk_ana", "r-1", `{"text":"Go on"}`); rec.Code != 200 {
		t.Fatal(rec.Code, rec.Body)
	}
	if err := s.endExecution("t-1", dispatcherapi.ExecutionEnd{Reason: dispatcherapi.EndHandedBack, SaveFailed: true},
		w.clock()); err != nil {
		t.Fatal(err)
	}
	code := 137
	for _, e := range []struct {
		id, reason string
		executions []string
		saveFailed bool
		end        func(id string) error
	}{
		{"e-2", dispatcherapi.TakeOverEnded, []string{"t-1"}, true, func(id string) error {
			_, err := s.failExecution(id, "the wrapper exited with code 137", &code, w.clock())
			return err
		}},
		{"e-3", dispatcherapi.WrapperLost, []string{"e-2", "t-1"}, false, func(id string) error {
			return s.endExecution(id, dispatcherapi.ExecutionEnd{Reason: dispatcherapi.EndSetupFailed, Error: "clone"}, w.clock())
		}},
		{"e-4", dispatcherapi.WrapperLost, []string{"e-2", "t-1"}, false, nil},
	} {
		if _, err := s.db.Exec(`UPDATE runs SET state = ? WHERE id = 'r-1'`, dispatcherapi.StateQueued); err != nil {
			t.Fatal(err)
		}
		if ok, err := s.addExecution("r-1", e.id, w.clock()); !ok || err != nil {
			t.Fatalf("add %s: %v %v (%+v)", e.id, ok, err, runState(t, s, "r-1"))
		}
		started, err := s.startExecution(e.id, w.clock(), defaultLimits)
		if err != nil {
			t.Fatal(err)
		}
		if r := started.restore; r == nil || r.Reason != e.reason || !slices.Equal(r.Executions, e.executions) ||
			r.SaveFailed != e.saveFailed {
			t.Errorf("%s: the Restore is %+v, want %q of %v (save failed %v)", e.id, r, e.reason, e.executions, e.saveFailed)
		}
		if e.end != nil {
			if err := e.end(e.id); err != nil {
				t.Fatal(err)
			}
		}
	}
}

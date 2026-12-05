package dispatcher

import (
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
)

// restoreWorld is a store with dev environments, for the choice of the
// save that a dev environment restores.
type restoreWorld struct {
	t  *testing.T
	s  *store
	at time.Time
}

// devEnvironment is one dev environment of the world.
type devEnvironment struct {
	id, organization, project, person, branch, state string
	fresh, closed                                    bool
}

// mine is a dev environment of Ana in the Organization 7, Project 42, on
// the base branch main, that a stop ended.
func mine(id string) devEnvironment {
	return devEnvironment{id: id, organization: "7", project: "42", person: ana.id, branch: "main",
		state: dispatcherapi.StateStopped}
}

func newRestoreWorld(t *testing.T) *restoreWorld {
	return &restoreWorld{t: t, s: testStore(t, filepath.Join(t.TempDir(), "d.sqlite3")),
		at: time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)}
}

func (w *restoreWorld) add(r devEnvironment) {
	w.t.Helper()
	run := storedRun{Run: dispatcherapi.Run{ID: r.id, Organization: "example", Project: "shop",
		State: dispatcherapi.StateQueued, StartedBy: dispatcherapi.Person{ID: r.person, Name: r.person},
		CreatedAt: w.at}, organizationID: r.organization, projectID: r.project, baseBranch: r.branch}
	run.asEnvironment(MachineKind{Name: "dev-us-east1", Purpose: PurposeEnvironment, Max: 15},
		person{id: r.person, email: r.person}, r.fresh)
	if err := w.s.insertRun(run); err != nil {
		w.t.Fatal(err)
	}
	var closed *int64
	if r.closed {
		at := w.at.UnixMicro()
		closed = &at
	}
	if _, err := w.s.db.Exec(`UPDATE runs SET state = ?, closed_at = ? WHERE id = ?`, r.state, closed, r.id); err != nil {
		w.t.Fatal(err)
	}
}

// ended adds the ended Execution id of the Run, which ended minute
// minutes after the world's time. ready is true when its shell was ready:
// its end call then said that it made a save.
func (w *restoreWorld) ended(run, id string, minute int, ready bool) {
	w.t.Helper()
	end := w.at.Add(time.Duration(minute) * time.Minute)
	var readyAt *int64
	if ready {
		at := w.at.UnixMicro()
		readyAt = &at
	}
	if _, err := w.s.db.Exec(`INSERT INTO executions (id, run_id, state, dispatched_at, started_at, ended_at,
		end_reason, form, taken_over_by_name, ready_at, saved) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, run, dispatcherapi.ExecutionEnded, w.at.UnixMicro(), w.at.UnixMicro(), end.UnixMicro(),
		dispatcherapi.EndStopped, dispatcherapi.FormInteractive, "ana@example.com", readyAt, ready); err != nil {
		w.t.Fatal(err)
	}
}

// saved sets what the Execution id saved: saved from its end call, and
// notSaved (notSavedFailed, notSavedNoEndCall or "").
func (w *restoreWorld) saved(id string, saved bool, notSaved string) {
	w.t.Helper()
	if _, err := w.s.db.Exec(`UPDATE executions SET saved = ?, not_saved = ? WHERE id = ?`, saved, notSaved,
		id); err != nil {
		w.t.Fatal(err)
	}
}

// restoreOf is the Restore of the new Execution "new" of the Run.
func (w *restoreWorld) restoreOf(run string) *dispatcherapi.Restore {
	w.t.Helper()
	tx, err := w.s.db.Begin()
	if err != nil {
		w.t.Fatal(err)
	}
	defer tx.Rollback()
	got, err := restoreOf(tx, run, "new")
	if err != nil {
		w.t.Fatal(err)
	}
	return got
}

// The first Execution of a dev environment restores the last save of the
// person's dev environments of the same Project and base branch: of the
// dev environment whose shell ended last, not of the one that started
// last.
func TestADevEnvironmentRestoresTheNewestSaveOfTheSamePersonProjectAndBranch(t *testing.T) {
	w := newRestoreWorld(t)
	for _, r := range []devEnvironment{mine("old"), mine("newest"), mine("late")} {
		w.add(r)
	}
	w.ended("old", "x-old", 10, true)
	w.ended("newest", "x-newest", 30, true)
	w.ended("late", "x-late", 20, true)
	w.add(mine("next"))

	got := w.restoreOf("next")
	if got == nil || got.Run != "newest" || !slices.Equal(got.Executions, []string{"x-newest"}) ||
		got.Reason != dispatcherapi.EnvironmentEnded || got.By != "ana@example.com" ||
		!got.LostAt.Equal(w.at.Add(30*time.Minute)) {
		t.Fatalf("the Restore is %+v, want the save of newest (x-newest), ended at +30m", got)
	}
}

// A dev environment of another person, Project, base branch or
// Organization is not the person's work on that branch, and its save is
// not restored.
func TestADevEnvironmentRestoresNoSaveOfAnotherPersonProjectBranchOrOrganization(t *testing.T) {
	w := newRestoreWorld(t)
	other := func(id string, change func(*devEnvironment)) devEnvironment {
		r := mine(id)
		change(&r)
		return r
	}
	w.add(mine("mine"))
	w.ended("mine", "x-mine", 1, true)
	for i, r := range []devEnvironment{
		other("ben", func(r *devEnvironment) { r.person = "202" }),
		other("project", func(r *devEnvironment) { r.project = "43" }),
		other("branch", func(r *devEnvironment) { r.branch = "release/2.0" }),
		other("default", func(r *devEnvironment) { r.branch = "" }),
		other("organization", func(r *devEnvironment) { r.organization = "8" }),
	} {
		w.add(r)
		w.ended(r.id, "x-"+r.id, 10+i, true)
	}
	w.add(mine("next"))

	if got := w.restoreOf("next"); got == nil || got.Run != "mine" || !slices.Equal(got.Executions, []string{"x-mine"}) {
		t.Fatalf("the Restore is %+v, want the save of mine", got)
	}
}

// A dev environment whose shell was never ready made no save of the
// person's work, a Run that runs did not end with its save, and a closed
// Run's WIP ref is deleted: the restore passes over each of them.
func TestTheRestorePassesOverADevEnvironmentWithNoShellOneThatRunsAndAClosedOne(t *testing.T) {
	w := newRestoreWorld(t)
	w.add(mine("saved"))
	w.ended("saved", "x-saved", 1, true)
	w.add(mine("no-shell"))
	w.ended("no-shell", "x-no-shell", 10, false)
	running := mine("running")
	running.state = dispatcherapi.StateTakenOver
	w.add(running)
	w.ended("running", "x-running", 11, true)
	closed := mine("closed")
	closed.closed = true
	w.add(closed)
	w.ended("closed", "x-closed", 12, true)
	w.add(mine("next"))

	if got := w.restoreOf("next"); got == nil || got.Run != "saved" || !slices.Equal(got.Executions, []string{"x-saved"}) {
		t.Fatalf("the Restore is %+v, want the save of saved", got)
	}
}

// A dev environment started fresh restores no save of an earlier dev
// environment.
func TestAFreshDevEnvironmentRestoresNoEarlierSave(t *testing.T) {
	w := newRestoreWorld(t)
	w.add(mine("saved"))
	w.ended("saved", "x-saved", 1, true)
	fresh := mine("fresh")
	fresh.fresh = true
	w.add(fresh)

	if got := w.restoreOf("fresh"); got != nil {
		t.Fatalf("the Restore of a fresh dev environment is %+v, want none", got)
	}
}

// A later Execution of the same dev environment (a new VM for the same
// Run) restores the Run's own save first, also when another dev
// environment of the branch ended after it, and also when the Run is
// fresh. A failed save at the end is in the Restore.
func TestALaterExecutionOfADevEnvironmentRestoresItsOwnSaveFirst(t *testing.T) {
	w := newRestoreWorld(t)
	same := mine("same")
	same.fresh, same.state = true, dispatcherapi.StateQueued
	w.add(same)
	w.ended("same", "x-first", 5, true)
	// The save at the end failed, after a checkpoint.
	w.saved("x-first", true, notSavedFailed)
	w.add(mine("other"))
	w.ended("other", "x-other", 20, true)

	got := w.restoreOf("same")
	if got == nil || got.Run != "" || !slices.Equal(got.Executions, []string{"x-first"}) || !got.SaveFailed {
		t.Fatalf("the Restore is %+v, want the Run's own save of x-first, which failed", got)
	}
}

// A dev environment that made no save (the person changed nothing, so
// the save at the end was skipped) does not hide the save of an earlier
// one. An Execution with no end call can have pushed a checkpoint, so it
// counts.
func TestTheRestorePassesOverADevEnvironmentThatMadeNoSave(t *testing.T) {
	w := newRestoreWorld(t)
	w.add(mine("saved"))
	w.ended("saved", "x-saved", 1, true)
	w.add(mine("untouched"))
	w.ended("untouched", "x-untouched", 10, true)
	w.saved("x-untouched", false, "")
	w.add(mine("next"))

	if got := w.restoreOf("next"); got == nil || got.Run != "saved" || !slices.Equal(got.Executions, []string{"x-saved"}) {
		t.Fatalf("the Restore is %+v, want the save of saved", got)
	}

	w.add(mine("lost"))
	w.ended("lost", "x-lost", 20, true)
	w.saved("x-lost", false, notSavedNoEndCall)
	if got := w.restoreOf("next"); got == nil || got.Run != "lost" || !slices.Equal(got.Executions, []string{"x-lost"}) {
		t.Fatalf("the Restore is %+v, want the save of lost, which had no end call", got)
	}
}

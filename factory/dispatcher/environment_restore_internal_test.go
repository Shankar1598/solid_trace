package dispatcher

import (
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
)

type restoreWorld struct {
	t  *testing.T
	s  *store
	at time.Time
}

type devEnvironment struct {
	id, organization, project, person, branch, state string
	fresh, closed                                    bool
}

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

func (w *restoreWorld) saved(id string, saved bool, notSaved string) {
	w.t.Helper()
	if _, err := w.s.db.Exec(`UPDATE executions SET saved = ?, not_saved = ? WHERE id = ?`, saved, notSaved,
		id); err != nil {
		w.t.Fatal(err)
	}
}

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

func TestALaterExecutionOfADevEnvironmentRestoresItsOwnSaveFirst(t *testing.T) {
	w := newRestoreWorld(t)
	same := mine("same")
	same.fresh, same.state = true, dispatcherapi.StateQueued
	w.add(same)
	w.ended("same", "x-first", 5, true)
	w.saved("x-first", true, notSavedFailed)
	w.add(mine("other"))
	w.ended("other", "x-other", 20, true)

	got := w.restoreOf("same")
	if got == nil || got.Run != "" || !slices.Equal(got.Executions, []string{"x-first"}) || !got.SaveFailed {
		t.Fatalf("the Restore is %+v, want the Run's own save of x-first, which failed", got)
	}
}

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
	if got := w.restoreOf("next"); got == nil || got.Run != "lost" || !slices.Equal(got.Executions, []string{"x-lost"}) ||
		!slices.Equal(restoreRuns(got), []string{"lost", "saved"}) {
		t.Fatalf("the Restore is %+v, want the save of lost, which had no end call, then the save of saved", got)
	}
}

func restoreRuns(r *dispatcherapi.Restore) []string {
	if r == nil {
		return nil
	}
	runs := []string{r.Run}
	for _, o := range r.Older {
		runs = append(runs, o.Run)
	}
	return runs
}

func TestAFailedEndSaveWithNoCheckpointComesFirstAndTheOlderSaveAfterIt(t *testing.T) {
	w := newRestoreWorld(t)
	w.add(mine("older"))
	w.ended("older", "x-older", 1, true)
	w.add(mine("failed"))
	w.ended("failed", "x-failed", 10, true)
	w.saved("x-failed", false, notSavedFailed)
	w.add(mine("next"))

	got := w.restoreOf("next")
	if got == nil || got.Run != "failed" || !got.SaveFailed || !slices.Equal(got.Executions, []string{"x-failed"}) ||
		!slices.Equal(restoreRuns(got), []string{"failed", "older"}) || got.Older[0].SaveFailed ||
		!slices.Equal(got.Older[0].Executions, []string{"x-older"}) {
		t.Fatalf("the Restore is %+v, want the Run failed with SaveFailed, then the save of older", got)
	}
}

func newEnvironment(t *testing.T, s *store, id string, at time.Time) {
	t.Helper()
	run := storedRun{Run: dispatcherapi.Run{ID: id, Organization: "example", Project: "shop",
		State: dispatcherapi.StateQueued, StartedBy: dispatcherapi.Person{ID: ana.id, Name: ana.name},
		CreatedAt: at}, organizationID: "7", projectID: "42", baseBranch: "main"}
	run.asEnvironment(MachineKind{Name: "dev-us-east1", Purpose: PurposeEnvironment, Max: 15},
		person{id: ana.id, email: ana.name}, false)
	if err := s.insertEnvironmentRun(run, 15); err != nil {
		t.Fatal(err)
	}
}

func startShell(t *testing.T, s *store, run, id string, at time.Time) startedRun {
	t.Helper()
	if ok, err := s.addExecution(run, id, at); !ok || err != nil {
		t.Fatalf("add %s: %v %v", id, ok, err)
	}
	r, err := s.startExecution(id, at, defaultLimits, logsStart{})
	if err != nil {
		t.Fatal(err)
	}
	readyShell(t, s, id, at)
	return r
}

func TestALostExecutionWithNoSaveDoesNotHideTheSaveThatItRestored(t *testing.T) {
	s := testStore(t, filepath.Join(t.TempDir(), "d.sqlite3"))
	at := time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)
	newEnvironment(t, s, "ra", at)
	startShell(t, s, "ra", "ea", at)
	if err := s.endExecution("ea", dispatcherapi.ExecutionEnd{Reason: dispatcherapi.EndStopped, Saved: true},
		at.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}

	t0 := at.Add(2 * time.Hour)
	newEnvironment(t, s, "rb", t0)
	if b1 := startShell(t, s, "rb", "eb1", t0); !slices.Equal(restoreRuns(b1.restore), []string{"ra"}) {
		t.Fatalf("B's first Execution restores %+v, want A's save", b1.restore)
	}
	if _, err := s.loseMachine("eb1", t0.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.replaceVM("rb", DefaultEnvironmentReturnWait, t0.Add(20*time.Minute)); err != nil {
		t.Fatal(err)
	}
	b2 := startShell(t, s, "rb", "eb2", t0.Add(25*time.Minute))
	if got := b2.restore; got == nil || !slices.Equal(got.Executions, []string{"eb1"}) ||
		!slices.Equal(restoreRuns(got), []string{"", "ra"}) {
		t.Errorf("B on the new VM restores %+v: want B's own save of eb1 first, then A's save", got)
	}
	if err := s.endExecution("eb2", dispatcherapi.ExecutionEnd{Reason: dispatcherapi.EndStopped},
		t0.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}

	newEnvironment(t, s, "rc", at.Add(4*time.Hour))
	c := startShell(t, s, "rc", "ec", at.Add(4*time.Hour))
	if got := c.restore; !slices.Equal(restoreRuns(got), []string{"rb", "ra"}) ||
		!slices.Equal(got.Executions, []string{"eb1"}) || !slices.Equal(got.Older[0].Executions, []string{"ea"}) {
		t.Errorf("C restores %+v: want B's save of eb1 (if it pushed a checkpoint), then A's save", got)
	}
}

func TestTheNextDevEnvironmentWaitsForTheSaveAtTheEndOfTheOneThatAStopEnded(t *testing.T) {
	s := testStore(t, filepath.Join(t.TempDir(), "d.sqlite3"))
	at := time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)
	newEnvironment(t, s, "rz", at)
	startShell(t, s, "rz", "ez", at)
	if err := s.endExecution("ez", dispatcherapi.ExecutionEnd{Reason: dispatcherapi.EndStopped, Saved: true},
		at.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	newEnvironment(t, s, "ra", at.Add(2*time.Hour))
	startShell(t, s, "ra", "ea", at.Add(2*time.Hour))
	stopAt := at.Add(6 * time.Hour)
	if err := s.stopRun("7", "ra", actor{kind: actorPerson, id: ana.id, name: ana.name}, "stopped by "+ana.name,
		stopAt); err != nil {
		t.Fatal(err)
	}

	newEnvironment(t, s, "rb", stopAt.Add(time.Second))
	if ok, err := s.addExecution("rb", "eb", stopAt.Add(40*time.Second)); ok || err != nil {
		t.Fatalf("B got an Execution while A's save at the end runs: %v %v", ok, err)
	}
	if got, want := runState(t, s, "rb").Reason, reasonWaitingForSave("ra"); got != want {
		t.Errorf("B's reason is %q, want %q", got, want)
	}
	if err := s.endExecution("ea", dispatcherapi.ExecutionEnd{Reason: dispatcherapi.EndStopped, Saved: true},
		stopAt.Add(50*time.Second)); err != nil {
		t.Fatal(err)
	}
	if b := startShell(t, s, "rb", "eb", stopAt.Add(time.Minute)); !slices.Equal(restoreRuns(b.restore),
		[]string{"ra", "rz"}) {
		t.Errorf("B restores %+v: want A's save first", b.restore)
	}

	stopB := at.Add(8 * time.Hour)
	if err := s.stopRun("7", "rb", actor{kind: actorPerson, id: ana.id, name: ana.name}, "stopped by "+ana.name,
		stopB); err != nil {
		t.Fatal(err)
	}
	newEnvironment(t, s, "rc", stopB)
	if ok, err := s.addExecution("rc", "ec", stopB.Add(endSaveWait-time.Second)); ok || err != nil {
		t.Fatalf("C got an Execution before the limit: %v %v", ok, err)
	}
	if c := startShell(t, s, "rc", "ec", stopB.Add(endSaveWait)); !slices.Equal(restoreRuns(c.restore),
		[]string{"ra", "rz"}) {
		t.Errorf("C restores %+v after the limit: want the saves that exist", c.restore)
	}
}

func TestAnExecutionThatSavedBeforeItsShellHasASave(t *testing.T) {
	w := newRestoreWorld(t)
	w.add(mine("kept"))
	w.ended("kept", "x-kept", 5, false)
	w.saved("x-kept", true, "")
	w.add(mine("next"))

	if got := w.restoreOf("next"); !slices.Equal(restoreRuns(got), []string{"kept"}) {
		t.Fatalf("the Restore is %+v, want the save of kept", got)
	}
}

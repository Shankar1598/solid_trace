package dispatcher

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
)

// readyShell records that the shell of the running Execution id was
// ready.
func readyShell(t *testing.T, s *store, id string, at time.Time) {
	t.Helper()
	if err := s.recordStartStep(id, dispatcherapi.StartStep{Step: dispatcherapi.StepReady, At: at}, at); err != nil {
		t.Fatal(err)
	}
}

// nextExecution adds the Execution id to the queued Run r1, and starts
// it when started: it gives what the task call gives.
func nextExecution(t *testing.T, s *store, id string, at time.Time, started bool) startedRun {
	t.Helper()
	if ok, err := s.addExecution("r1", id, at); !ok || err != nil {
		t.Fatalf("add the Execution %s: %v %v", id, ok, err)
	}
	if !started {
		return startedRun{}
	}
	run, err := s.startExecution(id, at, defaultLimits)
	if err != nil {
		t.Fatal(err)
	}
	return run
}

// A dev environment whose machine is lost (a Spot preemption with the
// wrapper's end call, or with no call) is not stopped: it waits for its
// VM to come back. The next Execution goes to the same VM, as a take-over
// by the same person, and its Restore is the Run's own save, which the
// wrapper uses only when the VM's disk has no checkout of the Run.
func TestALostDevEnvironmentWaitsForTheSameVM(t *testing.T) {
	for _, c := range []struct {
		name    string
		started bool
		lose    func(*store, time.Time) error
		lost    string
	}{
		{"a preemption", true, func(s *store, at time.Time) error {
			return s.endExecution("e1", dispatcherapi.ExecutionEnd{Reason: dispatcherapi.EndPreempted, Saved: true}, at)
		}, dispatcherapi.EndPreempted},
		{"a stopped machine", true, func(s *store, at time.Time) error {
			return s.endExecution("e1", dispatcherapi.ExecutionEnd{Reason: dispatcherapi.EndMachineStopped, Saved: true},
				at)
		}, dispatcherapi.EndMachineStopped},
		{"a machine lost with no notice", true, func(s *store, at time.Time) error {
			_, err := s.loseMachine("e1", at)
			return err
		}, dispatcherapi.MachineLost},
		{"a machine lost before the wrapper started", false, func(s *store, at time.Time) error {
			_, err := s.loseMachine("e1", at)
			return err
		}, dispatcherapi.MachineLost},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := testStore(t, filepath.Join(t.TempDir(), "d.sqlite3"))
			at := time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)
			environmentRun(t, s, at, c.started)
			if c.started {
				readyShell(t, s, "e1", at)
			}
			if err := c.lose(s, at.Add(time.Hour)); err != nil {
				t.Fatal(err)
			}
			got := runState(t, s, "r1")
			if got.State != dispatcherapi.StateQueued || got.Reason != reasonWaitingForVMReturn(c.lost) {
				t.Fatalf("the dev environment is %s (%q), want queued, waiting for its VM", got.State, got.Reason)
			}
			if queued, err := s.queuedRuns(); err != nil || !slices.Contains(queued, "r1") {
				t.Errorf("the queue is %v (%v), want r1", queued, err)
			}
			if cmds := vmCommands([]runVM{vmOf(t, s)}, true); len(cmds) != 1 || cmds[0].op != vmCreate {
				t.Errorf("the VM commands are %+v: the VM that is lost is not deleted", cmds)
			}
			run := nextExecution(t, s, "e2", at.Add(time.Hour+time.Second), true)
			if c, err := s.runCheckout("r1"); err != nil || c.vm != "env-r1" {
				t.Errorf("the next Execution goes to the node %q (%v), want env-r1", c.vm, err)
			}
			if run.form != dispatcherapi.FormInteractive {
				t.Errorf("the next Execution's form is %q, want a take-over", run.form)
			}
			want := dispatcherapi.LostMachine{Reason: c.lost, At: at.Add(time.Hour)}
			if run.lostMachine == nil || *run.lostMachine != want {
				t.Errorf("the next Execution's lost machine is %+v, want %+v", run.lostMachine, want)
			}
			if got := runState(t, s, "r1"); got.State != dispatcherapi.StateTakenOver ||
				got.Reason != "taken over by "+ana.name {
				t.Errorf("the dev environment is %s (%q), want taken over by Ana", got.State, got.Reason)
			}
			if c.started && (run.restore == nil || run.restore.Run != "" ||
				!slices.Equal(run.restore.Executions, []string{"e1"})) {
				t.Errorf("the next Execution's Restore is %+v, want the Run's own save of e1", run.restore)
			}
		})
	}
}

// The total limit of a dev environment counts from the start of its
// first Execution: the Execution after a lost machine gets the time that
// was used (UsedSeconds), and the Dispatcher's backstop stops it at the
// total limit of the Run plus backstopMargin, not of the Execution.
func TestTheTotalLimitOfADevEnvironmentCountsFromItsFirstStart(t *testing.T) {
	s := testStore(t, filepath.Join(t.TempDir(), "d.sqlite3"))
	at := time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)
	environmentRun(t, s, at, true)
	readyShell(t, s, "e1", at)
	lost := at.Add(3 * time.Hour)
	if _, err := s.loseMachine("e1", lost); err != nil {
		t.Fatal(err)
	}
	next := lost.Add(5 * time.Minute)
	run := nextExecution(t, s, "e2", next, true)
	if run.limits.Used() != next.Sub(at) || run.limits.Total() != defaultLimits.Total() {
		t.Errorf("the limits of e2 are %+v, want the total limit with %s used", run.limits, next.Sub(at))
	}
	end := at.Add(defaultLimits.Total() + backstopMargin)
	if due, err := s.pastTheBackstop(end.Add(-time.Second)); err != nil || len(due) != 0 {
		t.Errorf("before the Run's total limit plus the margin, the backstop stops %v (%v), want none", due, err)
	}
	if due, err := s.pastTheBackstop(end.Add(time.Second)); err != nil || !slices.Equal(due, []string{"e2"}) {
		t.Errorf("after the Run's total limit plus the margin, the backstop stops %v (%v), want e2", due, err)
	}
}

// The Run's reason says that it waits for its VM until the Runner gives
// the next Execution a machine: then the VM is back.
func TestTheReasonSaysThatTheRunWaitsForItsVMUntilTheVMIsBack(t *testing.T) {
	s := testStore(t, filepath.Join(t.TempDir(), "d.sqlite3"))
	at := time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)
	environmentRun(t, s, at, true)
	if _, err := s.loseMachine("e1", at); err != nil {
		t.Fatal(err)
	}
	nextExecution(t, s, "e2", at, false)
	if got := runState(t, s, "r1"); got.Reason != reasonWaitingForVMReturn(dispatcherapi.MachineLost) {
		t.Errorf("the dev environment's reason is %q, want that it waits for its VM", got.Reason)
	}
	if err := s.markPlaced("e2", at.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if got := runState(t, s, "r1"); got.Reason != reasonPlaced {
		t.Errorf("after the placement, the dev environment's reason is %q, want %q", got.Reason, reasonPlaced)
	}
	if runs, err := s.lostVMs(at.Add(time.Hour)); err != nil || len(runs) != 0 {
		t.Errorf("after the placement, the Runs whose VM is lost are %v (%v), want none", runs, err)
	}
}

// The return of the VM does not count toward MaxLostInARow: a VM that
// gives the person a shell after each return comes back each time.
func TestTheReturnOfTheVMDoesNotCountTowardMaxLostInARow(t *testing.T) {
	s := testStore(t, filepath.Join(t.TempDir(), "d.sqlite3"))
	at := time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)
	environmentRun(t, s, at, true)
	id := "e1"
	for i := range dispatcherapi.MaxLostInARow + 2 {
		readyShell(t, s, id, at)
		if _, err := s.loseMachine(id, at); err != nil {
			t.Fatal(err)
		}
		if got := runState(t, s, "r1"); got.State != dispatcherapi.StateQueued {
			t.Fatalf("after lost machine %d, the dev environment is %s (%q), want queued", i+1, got.State, got.Reason)
		}
		id = "e" + string(rune('2'+i))
		nextExecution(t, s, id, at, true)
	}
}

// A VM that is lost again and again before the shell is ready does not
// come back for ever: the fourth time in a row ends the dev environment.
func TestAVMLostTooOftenBeforeTheShellEndsTheDevEnvironment(t *testing.T) {
	s := testStore(t, filepath.Join(t.TempDir(), "d.sqlite3"))
	at := time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)
	environmentRun(t, s, at, true)
	// The shell of e1 was ready: its loss does not count.
	readyShell(t, s, "e1", at)
	if _, err := s.loseMachine("e1", at); err != nil {
		t.Fatal(err)
	}
	for i, id := range []string{"e2", "e3", "e4", "e5"} {
		nextExecution(t, s, id, at, true)
		if _, err := s.loseMachine(id, at); err != nil {
			t.Fatal(err)
		}
		got := runState(t, s, "r1")
		if i < maxLostBeforeShell && got.State != dispatcherapi.StateQueued {
			t.Fatalf("after %d lost machines before the shell, the dev environment is %s (%q), want queued", i+1,
				got.State, got.Reason)
		}
		if i == maxLostBeforeShell && (got.State != dispatcherapi.StateStopped || got.Reason != reasonLostBeforeShell(4)) {
			t.Fatalf("after 4 lost machines before the shell, the dev environment is %s (%q), want stopped", got.State,
				got.Reason)
		}
	}
	if cmds := vmCommands([]runVM{vmOf(t, s)}, false); len(cmds) != 1 || cmds[0].op != vmDelete {
		t.Errorf("the VM commands are %+v, want the delete of the ended dev environment's VM", cmds)
	}
}

// The Execution that waited for a VM until its replacement did not start
// and lost no machine: the count of lost machines before the shell
// passes over it. So the VM that is lost before the shell on each side of
// a replacement reaches the limit all the same.
func TestTheCountOfLostMachinesPassesOverAReplacement(t *testing.T) {
	s := testStore(t, filepath.Join(t.TempDir(), "d.sqlite3"))
	at := time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)
	environmentRun(t, s, at, true)
	if _, err := s.loseMachine("e1", at); err != nil {
		t.Fatal(err)
	}
	nextExecution(t, s, "e2", at, false)
	wait := DefaultEnvironmentReturnWait
	if _, err := s.replaceVM("r1", wait, at.Add(wait)); err != nil {
		t.Fatal(err)
	}
	for i, id := range []string{"e3", "e4", "e5"} {
		nextExecution(t, s, id, at.Add(wait), true)
		if _, err := s.loseMachine(id, at.Add(wait)); err != nil {
			t.Fatal(err)
		}
		n := i + 2
		got := runState(t, s, "r1")
		if n <= maxLostBeforeShell && got.State != dispatcherapi.StateQueued {
			t.Fatalf("after %d lost machines before the shell, the dev environment is %s (%q), want queued", n,
				got.State, got.Reason)
		}
		if n > maxLostBeforeShell && (got.State != dispatcherapi.StateStopped || got.Reason != reasonLostBeforeShell(n)) {
			t.Fatalf("after %d lost machines before the shell, with a replacement between them, the dev environment "+
				"is %s (%q), want stopped", n, got.State, got.Reason)
		}
	}
}

// A stop while the dev environment waits for its VM ends it: the
// Execution that waits ends at once, and the VM goes.
func TestAStopEndsADevEnvironmentThatWaitsForItsVM(t *testing.T) {
	s := testStore(t, filepath.Join(t.TempDir(), "d.sqlite3"))
	at := time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)
	environmentRun(t, s, at, true)
	if _, err := s.loseMachine("e1", at); err != nil {
		t.Fatal(err)
	}
	nextExecution(t, s, "e2", at, false)
	if err := s.stopRun("7", "r1", ana, "stopped by "+ana.name, at); err != nil {
		t.Fatal(err)
	}
	if cmds := vmCommands([]runVM{vmOf(t, s)}, false); len(cmds) != 1 || cmds[0].op != vmDelete {
		t.Errorf("the VM commands are %+v, want the delete of the stopped dev environment's VM", cmds)
	}
	if runs, err := s.lostVMs(at.Add(time.Hour)); err != nil || len(runs) != 0 {
		t.Errorf("the Runs whose VM is lost are %v (%v): a stopped one gets no new VM", runs, err)
	}
}

// The person stops the dev environment, and its VM is lost during the
// wrapper's end save (a preemption with the end call, or a machine lost
// with no call): the Run stays stopped. It is not queued for its VM, and
// the VM goes.
func TestAStoppedDevEnvironmentWhoseVMIsLostAtTheEndStaysStopped(t *testing.T) {
	for _, c := range []struct {
		name string
		lose func(*store, time.Time) error
	}{
		{"a preemption", func(s *store, at time.Time) error {
			return s.endExecution("e1", dispatcherapi.ExecutionEnd{Reason: dispatcherapi.EndPreempted}, at)
		}},
		{"a machine lost with no notice", func(s *store, at time.Time) error {
			_, err := s.loseMachine("e1", at)
			return err
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := testStore(t, filepath.Join(t.TempDir(), "d.sqlite3"))
			at := time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)
			environmentRun(t, s, at, true)
			readyShell(t, s, "e1", at)
			if err := s.stopRun("7", "r1", ana, "stopped by "+ana.name, at); err != nil {
				t.Fatal(err)
			}
			if err := c.lose(s, at.Add(time.Minute)); err != nil {
				t.Fatal(err)
			}
			if got := runState(t, s, "r1"); got.State != dispatcherapi.StateStopped ||
				got.Reason != "stopped by "+ana.name {
				t.Errorf("the dev environment is %s (%q), want stopped by Ana", got.State, got.Reason)
			}
			if queued, err := s.queuedRuns(); err != nil || len(queued) != 0 {
				t.Errorf("the queue is %v (%v), want empty", queued, err)
			}
			if runs, err := s.lostVMs(at.Add(time.Hour)); err != nil || len(runs) != 0 {
				t.Errorf("the Runs whose VM is lost are %v (%v): a stopped one waits for no VM", runs, err)
			}
			if cmds := vmCommands([]runVM{vmOf(t, s)}, false); len(cmds) != 1 || cmds[0].op != vmDelete {
				t.Errorf("the VM commands are %+v, want the delete of the stopped dev environment's VM", cmds)
			}
		})
	}
}

// lostAndWaiting makes the dev environment r1 whose shell was ready on
// env-r1, and whose machine was lost at lost: the Execution e2 (of the
// workload w2) waits for the VM.
func lostAndWaiting(t *testing.T, s *store, at, lost time.Time) {
	t.Helper()
	if _, err := s.startExecution("e1", at, defaultLimits); err != nil {
		t.Fatal(err)
	}
	if err := s.recordVMCommand(vmCommand{op: vmCreate, run: "r1", vm: "env-r1"}, nil, at); err != nil {
		t.Fatal(err)
	}
	readyShell(t, s, "e1", at)
	if _, err := s.loseMachine("e1", lost); err != nil {
		t.Fatal(err)
	}
	nextExecution(t, s, "e2", lost, false)
	if err := s.setWorkload("e2", "w2"); err != nil {
		t.Fatal(err)
	}
}

// When the VM does not come back in the wait limit, the Dispatcher ends
// the Execution that waits for it and stops its workload, gives the Run
// a new VM, and deletes the old VM, also when the create of the new one
// fails. A run event says so.
func TestAVMThatDoesNotComeBackInTheWaitLimitIsReplaced(t *testing.T) {
	w := newVMWorld(t, "echo create {vm} >>LOG; exit 1", "echo delete {vm} >>LOG", func(s *store, at time.Time) {
		lostAndWaiting(t, s, at, at.Add(-DefaultEnvironmentReturnWait-time.Second))
	})
	got := w.log(t, 3)
	if !slices.Contains(got, "stop w2") || !slices.Contains(got, "delete env-r1") ||
		!slices.Contains(got, "create env-r1-2") {
		t.Fatalf("the commands are %q, want the stop of w2, the delete of env-r1 and the create of env-r1-2", got)
	}
	if n := count(t, w.s, `SELECT count(*) FROM executions WHERE id = 'e2' AND state = ? AND end_reason = ?`,
		dispatcherapi.ExecutionEnded, "the VM env-r1 did not come back in 15m0s"); n != 1 {
		t.Error("the Execution that waited for env-r1 did not end with the reason")
	}
	replaced := func() bool {
		for _, ev := range w.solidTrace.RunEvents() {
			reason, _ := ev["run.reason"].(string)
			if ev["event.kind"] == eventQueued && ev["vm.replaced"] == "env-r1" && ev["run.vm"] == "env-r1-2" &&
				strings.HasPrefix(reason, "the VM env-r1 did not come back in 15m0s") {
				return true
			}
		}
		return false
	}
	for deadline := time.Now().Add(5 * time.Second); !replaced(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("no queued run event says that env-r1-2 replaced env-r1")
		}
	}
}

// The delete of a replaced VM stops no workload of the Run: only the
// replacement stops the workload of the Execution that waited (w2). The
// commands are exactly that stop, the delete of the old VM and the create
// of the new one, in any order: the VM loop runs the two VMs at the same
// time. The Run's next Execution, on the new VM, is dispatched with the
// factory file of e1.
func TestTheDeleteOfAReplacedVMStopsNoWorkload(t *testing.T) {
	w := newVMWorld(t, "echo create {vm} >>LOG", "echo delete {vm} >>LOG", func(s *store, at time.Time) {
		file, err := encodeFactoryFile(factoryFile{Path: FactoryFileName})
		if err == nil {
			err = s.setFactoryFile("e1", file)
		}
		if err != nil {
			t.Fatal(err)
		}
		lostAndWaiting(t, s, at, at.Add(-DefaultEnvironmentReturnWait-time.Second))
	})
	w.log(t, 3)
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if vms, err := w.s.runVMs(); err == nil && len(vms) == 1 && vms[0].vm == "env-r1-2" && vms[0].created {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the VM loop did not delete env-r1 and make env-r1-2: the commands are %q", w.log(t, 1))
		}
	}
	// A retry pass after the commands adds no command.
	time.Sleep(200 * time.Millisecond)
	got := w.log(t, 3)
	slices.Sort(got)
	if want := []string{"create env-r1-2", "delete env-r1", "stop w2"}; !slices.Equal(got, want) {
		t.Errorf("the commands are %q, want %q", got, want)
	}
}

// After the replacement, the next Execution goes to the new VM and
// restores the Run's own save. The old VM is to delete with no stop of
// the Run's workloads, and the new VM is to make. Before the wait limit,
// and after the VM came back, there is no replacement.
func TestTheNextExecutionOnTheNewVMRestoresTheRunsOwnSave(t *testing.T) {
	s := testStore(t, filepath.Join(t.TempDir(), "d.sqlite3"))
	at := time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)
	environmentRun(t, s, at, false)
	lost := at.Add(time.Hour)
	lostAndWaiting(t, s, at, lost)
	wait := DefaultEnvironmentReturnWait
	if runs, err := s.lostVMs(lost.Add(wait - time.Second).Add(-wait)); err != nil || len(runs) != 0 {
		t.Errorf("before the wait limit, the Runs whose VM is lost are %v (%v), want none", runs, err)
	}
	if runs, err := s.lostVMs(lost.Add(wait).Add(-wait)); err != nil || !slices.Equal(runs, []string{"r1"}) {
		t.Fatalf("at the wait limit, the Runs whose VM is lost are %v (%v), want r1", runs, err)
	}
	r, err := s.replaceVM("r1", wait, lost.Add(wait))
	if err != nil || r.old != "env-r1" || r.vm != "env-r1-2" || !slices.Equal(r.workloads, []string{"w2"}) {
		t.Fatalf("the replacement is %+v (%v), want env-r1-2 for env-r1, and the stop of w2", r, err)
	}
	vms, err := s.runVMs()
	if err != nil {
		t.Fatal(err)
	}
	want := []vmCommand{{op: vmDelete, run: "r1", vm: "env-r1", machineKind: "dev-us-east1", replaced: true},
		{op: vmCreate, run: "r1", vm: "env-r1-2", machineKind: "dev-us-east1"}}
	if got := vmCommands(vms, false); !slices.Equal(got, want) {
		t.Errorf("the VM commands are %+v, want %+v", got, want)
	}
	run := nextExecution(t, s, "e3", lost.Add(wait), true)
	if c, err := s.runCheckout("r1"); err != nil || c.vm != "env-r1-2" {
		t.Errorf("the next Execution goes to the node %q (%v), want env-r1-2", c.vm, err)
	}
	if run.restore == nil || run.restore.Run != "" || !slices.Equal(run.restore.Executions, []string{"e1"}) {
		t.Errorf("the Restore on the new VM is %+v, want the Run's own save of e1", run.restore)
	}
	// The Execution that the replacement ended lost no machine: the last
	// lost machine is still e1's.
	wantLost := dispatcherapi.LostMachine{Reason: dispatcherapi.MachineLost, At: lost}
	if run.lostMachine == nil || *run.lostMachine != wantLost {
		t.Errorf("the lost machine on the new VM is %+v, want %+v", run.lostMachine, wantLost)
	}
	// A third VM after a second loss is the Run's third.
	if _, err := s.loseMachine("e3", lost.Add(wait)); err != nil {
		t.Fatal(err)
	}
	if r, err := s.replaceVM("r1", wait, lost.Add(2*wait)); err != nil || r.vm != "env-r1-3" {
		t.Errorf("the second replacement is %+v (%v), want env-r1-3", r, err)
	}
}

// A VM that came back (the Runner placed the waiting Execution) is not
// replaced.
func TestAVMThatCameBackIsNotReplaced(t *testing.T) {
	s := testStore(t, filepath.Join(t.TempDir(), "d.sqlite3"))
	at := time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)
	environmentRun(t, s, at, false)
	lostAndWaiting(t, s, at, at)
	if err := s.markPlaced("e2", at.Add(20*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.replaceVM("r1", DefaultEnvironmentReturnWait, at.Add(20*time.Minute)); err != errNotLost {
		t.Errorf("the replacement of a VM that came back gives %v, want errNotLost", err)
	}
}

// A dev environment that waits for its lost VM to come back gets no
// warning Log of a long VM wait: its wait has its own limit. After the
// replacement, the Execution on the new VM can get one.
func TestAReturnWaitGetsNoVMWaitWarning(t *testing.T) {
	s := testStore(t, filepath.Join(t.TempDir(), "d.sqlite3"))
	at := time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)
	environmentRun(t, s, at, false)
	lostAndWaiting(t, s, at, at)
	if waits, err := s.longVMWaits(at.Add(time.Hour)); err != nil || len(waits) != 0 {
		t.Errorf("the Executions that wait long for a VM are %+v (%v), want none while the VM may come back", waits,
			err)
	}
	if _, err := s.replaceVM("r1", DefaultEnvironmentReturnWait, at.Add(DefaultEnvironmentReturnWait)); err != nil {
		t.Fatal(err)
	}
	nextExecution(t, s, "e3", at.Add(DefaultEnvironmentReturnWait), false)
	waits, err := s.longVMWaits(at.Add(time.Hour))
	if want := []vmWait{{run: "r1", execution: "e3"}}; err != nil || !slices.Equal(waits, want) {
		t.Errorf("after the replacement, the Executions that wait long for a VM are %+v (%v), want %+v", waits, err,
			want)
	}
}

// eventsOf are the run events of kind in the outbox, oldest first.
func eventsOf(t *testing.T, s *store, kind string) []map[string]any {
	t.Helper()
	rows, err := s.db.Query(`SELECT body FROM outbox ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var events []map[string]any
	for rows.Next() {
		var body []byte
		if err := rows.Scan(&body); err != nil {
			t.Fatal(err)
		}
		var ev map[string]any
		if err := json.Unmarshal(body, &ev); err != nil {
			t.Fatal(err)
		}
		if ev["event.kind"] == kind {
			events = append(events, ev)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return events
}

// The run event of a dev environment's lost machine says whether the Run
// waits for its VM (restart), and the count of lost machines before the
// shell in a row: a preemption with the end call, and a machine lost with
// no call. At the limit, the restart is false.
func TestTheLostMachineEventOfADevEnvironmentHasTheReturnFields(t *testing.T) {
	s := testStore(t, filepath.Join(t.TempDir(), "d.sqlite3"))
	at := time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)
	environmentRun(t, s, at, true)
	if err := s.endExecution("e1", dispatcherapi.ExecutionEnd{Reason: dispatcherapi.EndPreempted, Saved: true},
		at); err != nil {
		t.Fatal(err)
	}
	type fields struct {
		restart bool
		inARow  any
	}
	preemptions := eventsOf(t, s, eventPreemption)
	if len(preemptions) != 1 {
		t.Fatalf("the preemption events are %v, want one", preemptions)
	}
	p := preemptions[0]
	if got := (fields{p["preemption.restart"] == true, p["preemption.lost_in_a_row"]}); got != (fields{true, 1.0}) ||
		p["execution.id"] != "e1" {
		t.Errorf("the preemption event of e1 has %+v (%v), want the restart and 1 in a row", got, p)
	}
	// The shell of e1 was not ready: each loss counts, and e4's is the
	// fourth.
	for i, id := range []string{"e2", "e3", "e4"} {
		nextExecution(t, s, id, at, true)
		if _, err := s.loseMachine(id, at); err != nil {
			t.Fatal(err)
		}
		lost := eventsOf(t, s, eventMachineLost)
		if len(lost) != i+1 {
			t.Fatalf("the machine lost events are %v, want %d", lost, i+1)
		}
		ev := lost[i]
		n := i + 2
		want := fields{n <= maxLostBeforeShell, float64(n)}
		if got := (fields{ev["machine_lost.restart"] == true, ev["machine_lost.in_a_row"]}); got != want ||
			ev["execution.id"] != id || ev["machine_lost.reason"] != dispatcherapi.MachineLost {
			t.Errorf("the machine lost event of %s has %+v (%v), want %+v", id, got, ev, want)
		}
	}
}

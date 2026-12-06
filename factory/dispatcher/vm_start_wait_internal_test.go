package dispatcher

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
)

// The create command of a dev environment's VM fails: the Run's reason
// says so with the error, also when the failure came before the
// dispatch. A create that then works brings the reason back to the wait
// for a VM.
func TestAFailedCreateOfTheVMIsTheReasonOfTheDevEnvironment(t *testing.T) {
	for _, before := range []bool{false, true} {
		s := testStore(t, filepath.Join(t.TempDir(), "d.sqlite3"))
		at := time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)
		newEnvironment(t, s, "ra", at)
		create := vmCommand{op: vmCreate, run: "ra", vm: environmentVM("ra"), machineKind: "dev-us-east1"}
		failed := errors.New("ZONE_RESOURCE_POOL_EXHAUSTED")
		if before {
			if err := s.recordVMCommand(create, failed, at); err != nil {
				t.Fatal(err)
			}
		}
		if ok, err := s.addExecution("ra", "ea", at); !ok || err != nil {
			t.Fatalf("add: %v %v", ok, err)
		}
		if !before {
			if err := s.recordVMCommand(create, failed, at); err != nil {
				t.Fatal(err)
			}
		}
		if got, want := runState(t, s, "ra").Reason, vmCreateFailed+"ZONE_RESOURCE_POOL_EXHAUSTED"; got != want {
			t.Errorf("a create that failed (before the dispatch %v): the reason is %q, want %q", before, got, want)
		}
		if err := s.recordVMCommand(create, nil, at.Add(time.Minute)); err != nil {
			t.Fatal(err)
		}
		if got := runState(t, s, "ra").Reason; got != reasonWaitingForVM {
			t.Errorf("a create that worked (before the dispatch %v): the reason is %q, want %q", before, got,
				reasonWaitingForVM)
		}
	}
}

// A dev environment whose first VM does not join in the start wait ends,
// with the create's error in its reason. Its Execution that waits ends,
// and the VM loop then deletes its VM. A dev environment whose Execution
// the Runner placed does not end so.
func TestADevEnvironmentWithNoVMEndsAfterTheStartWait(t *testing.T) {
	s := testStore(t, filepath.Join(t.TempDir(), "d.sqlite3"))
	at := time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)
	newEnvironment(t, s, "ra", at)
	newEnvironment(t, s, "rb", at)
	for _, id := range []string{"ra", "rb"} {
		if ok, err := s.addExecution(id, "e"+id, at); !ok || err != nil {
			t.Fatalf("add: %v %v", ok, err)
		}
	}
	if err := s.setWorkload("era", "job-ra"); err != nil {
		t.Fatal(err)
	}
	if err := s.markPlaced("erb", at.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := s.recordVMCommand(vmCommand{op: vmCreate, run: "ra", vm: environmentVM("ra"),
		machineKind: "dev-us-east1"}, errors.New("quota exceeded"), at); err != nil {
		t.Fatal(err)
	}

	if ended, err := s.endEnvironmentsWithNoVM(DefaultEnvironmentStartWait, at.Add(29*time.Minute)); err != nil ||
		len(ended) != 0 {
		t.Fatalf("before the wait: %+v, %v, want none", ended, err)
	}
	ended, err := s.endEnvironmentsWithNoVM(DefaultEnvironmentStartWait, at.Add(30*time.Minute))
	if err != nil || len(ended) != 1 || ended[0].run != "ra" || len(ended[0].workloads) != 1 ||
		ended[0].workloads[0] != "job-ra" {
		t.Fatalf("after the wait: %+v, %v, want ra with its workload", ended, err)
	}
	run := runState(t, s, "ra")
	want := "no VM joined in 30m (DISPATCHER_ENVIRONMENT_START_WAIT): the dev environment ended; the create command " +
		"of its VM failed: quota exceeded"
	if run.State != dispatcherapi.StateStopped || run.Reason != want {
		t.Errorf("ra is %s with %q, want stopped with %q", run.State, run.Reason, want)
	}
	if state := runState(t, s, "rb").State; state != dispatcherapi.StateQueued {
		t.Errorf("rb, whose Execution the Runner placed, is %s, want queued", state)
	}
	vms, err := s.runVMs()
	if err != nil {
		t.Fatal(err)
	}
	commands := vmCommands(vms, true)
	if len(commands) != 2 || commands[0].op != vmDelete || commands[0].run != "ra" {
		t.Errorf("the VM commands are %+v, want the delete of ra's VM first", commands)
	}
}

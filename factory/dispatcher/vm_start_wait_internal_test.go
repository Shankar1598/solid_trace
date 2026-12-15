package dispatcher

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
)

func TestAFailedCreateOfTheVMIsTheReasonOfTheDevEnvironment(t *testing.T) {
	for _, before := range []bool{false, true} {
		s := testStore(t, filepath.Join(t.TempDir(), "d.sqlite3"))
		at := time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)
		newEnvironment(t, s, "ra", at)
		create := vmCommand{op: vmCreate, run: "ra", vm: environmentVM("ana", "ra"), machineKind: "dev-us-east1"}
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
	if err := s.recordVMCommand(vmCommand{op: vmCreate, run: "ra", vm: environmentVM("ana", "ra"),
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

func TestADevEnvironmentWithNoVMOnAReusedDataDiskSaysThatTheDiskMayNotMount(t *testing.T) {
	s := testStore(t, filepath.Join(t.TempDir(), "d.sqlite3"))
	at := time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)
	insertDataDisk(t, s, dataDiskRow{name: "data-r0", run: "r0", person: ana.id, project: "42", branch: "main",
		kind: "dev-us-east1", lastUsed: at.Add(-time.Hour)})
	for _, id := range []string{"ra", "rb"} {
		newEnvironment(t, s, id, at)
		choose(t, s, environmentVM("ana", id), at)
		if ok, err := s.addExecution(id, "e"+id, at); !ok || err != nil {
			t.Fatalf("add: %v %v", ok, err)
		}
		if err := s.recordVMCommand(vmCommand{op: vmCreate, run: id, vm: environmentVM("ana", id),
			machineKind: "dev-us-east1"}, nil, at); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.endEnvironmentsWithNoVM(DefaultEnvironmentStartWait, at.Add(30*time.Minute)); err != nil {
		t.Fatal(err)
	}
	const ended = "no VM joined in 30m (DISPATCHER_ENVIRONMENT_START_WAIT): the dev environment ended"
	for id, want := range map[string]string{
		"ra": ended + "; its data disk data-r0 may not mount: a start with --fresh gets a new disk, and the operator " +
			"finds the error on the serial console of the VM",
		"rb": ended,
	} {
		if got := runState(t, s, id).Reason; got != want {
			t.Errorf("the reason of %s is %q, want %q", id, got, want)
		}
	}
}

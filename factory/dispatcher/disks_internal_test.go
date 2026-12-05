package dispatcher

import (
	"errors"
	"testing"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
)

// The delete of a dev VM keeps its disk: the Dispatcher records the disk
// with the VM's Run, and the Run gets the run event disk_kept with the end
// of the keep time. A VM that no create made has no disk.
func TestTheDeleteOfADevVMKeepsItsDisk(t *testing.T) {
	at := time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)
	deleted := at.Add(time.Hour)
	for _, c := range []struct {
		name     string
		create   error
		created  bool
		wantDisk bool
	}{
		{"a VM that the create made", nil, true, true},
		// The create can have made the VM before it failed.
		{"a VM whose create failed", errors.New("no capacity in the zone"), true, true},
		{"a VM with no create", nil, false, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := testStore(t, t.TempDir()+"/d.sqlite3")
			environmentRun(t, s, at, false)
			if c.created {
				if err := s.recordVMCommand(vmCommand{op: vmCreate, run: "r1", vm: "env-r1"}, c.create, at); err != nil {
					t.Fatal(err)
				}
			}
			if err := s.stopRun("7", "r1", ana, "stopped by "+ana.name, at); err != nil {
				t.Fatal(err)
			}
			commands := vmCommands([]runVM{vmOf(t, s)}, true)
			if len(commands) != 1 || commands[0].op != vmDelete {
				t.Fatalf("the commands are %+v, want the delete", commands)
			}
			for range 2 {
				if err := s.recordVMCommand(commands[0], nil, deleted); err != nil {
					t.Fatal(err)
				}
			}
			n := count(t, s, `SELECT count(*) FROM disks WHERE name = 'env-r1' AND run_id = 'r1'
				AND machine_kind = 'dev-us-east1' AND kept_at = ? AND deleted_at IS NULL`, deleted.UnixMicro())
			events := eventsOf(t, s, eventDiskKept)
			if !c.wantDisk {
				if n != 0 || len(events) != 0 {
					t.Errorf("%d disks and the events %v, want none", n, events)
				}
				return
			}
			if n != 1 {
				t.Errorf("%d kept disks env-r1 of r1, want 1", n)
			}
			if len(events) != 1 || events[0]["disk.name"] != "env-r1" ||
				events[0]["disk.deletes_at"] != "2026-12-12T10:00:00Z" ||
				events[0]["run.state"] != dispatcherapi.StateStopped {
				t.Errorf("the disk_kept events are %v, want one of env-r1 that ends 7 days after the delete", events)
			}
		})
	}
}

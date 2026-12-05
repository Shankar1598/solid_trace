package dispatcher

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
)

// keptDiskOf adds the kept disk name of the dev environment runID, kept at
// at, with the row of its VM.
func keptDiskOf(t *testing.T, s *store, name, runID string, at time.Time) {
	t.Helper()
	if _, err := s.db.Exec(`INSERT INTO vms (name, run_id, machine_kind, created_at, deleted_at)
		VALUES (?, ?, 'dev-us-east1', ?, ?)`, name, runID, at.Add(-time.Hour).UnixMicro(), at.UnixMicro()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO disks (name, run_id, machine_kind, kept_at) VALUES (?, ?, 'dev-us-east1', ?)`,
		name, runID, at.UnixMicro()); err != nil {
		t.Fatal(err)
	}
}

// diskDeleted waits until the kept disk name is deleted, or fails after
// 5 s.
func diskDeleted(t *testing.T, s *store, name string) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if count(t, s, `SELECT count(*) FROM disks WHERE name = ? AND deleted_at IS NOT NULL`, name) == 1 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the disk %s is not deleted after 5 s", name)
		}
	}
}

// The VM loop deletes each kept disk after its keep time (7 days), and
// tries a failed delete again, with one warning Log. A disk that a VM
// mounts stays until that VM is deleted: its keep time does not start
// again.
func TestTheDispatcherDeletesAKeptDiskAfterItsKeepTime(t *testing.T) {
	var now time.Time
	w := newVMWorld(t, "true", "true", func(s *store, at time.Time) {
		now = at
		keptDiskOf(t, s, "env-old", "r1", at.Add(-7*24*time.Hour-time.Minute))
		keptDiskOf(t, s, "env-new", "r1", at.Add(-7*24*time.Hour+time.Minute))
		keptDiskOf(t, s, "env-mounted", "r1", at.Add(-8*24*time.Hour))
		if _, err := s.db.Exec(`UPDATE vms SET previous_disk = 'env-mounted' WHERE name = 'env-r1'`); err != nil {
			t.Fatal(err)
		}
	})
	if got := w.log(t, 2); !slices.Equal(got[:2], []string{"disk-delete env-old dev-us-east1",
		"disk-delete env-old dev-us-east1"}) {
		t.Fatalf("the commands are %q, want the delete of env-old, again after it failed", got)
	}
	if warnings := w.vmWarnings(t, 1); len(warnings) != 1 || warnings[0]["factory.disk"] != "env-old" {
		t.Errorf("the warning Logs are %v, want one of the disk env-old", warnings)
	}
	if err := os.WriteFile(filepath.Join(w.dir, "disk-deletable"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	diskDeleted(t, w.s, "env-old")
	if n := count(t, w.s, `SELECT count(*) FROM disks WHERE name = 'env-old' AND delete_error = ''`); n != 1 {
		t.Error("the deleted disk env-old keeps the error of its failed delete")
	}
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		i := slices.IndexFunc(w.solidTrace.RunEvents(), func(ev map[string]any) bool {
			return ev["event.kind"] == eventDiskDeleted && ev["disk.name"] == "env-old"
		})
		if i >= 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("SolidTrace has no run event disk_deleted of env-old")
		}
	}
	// The VM that mounts env-mounted goes: then env-mounted goes too.
	if err := w.s.stopRun("7", "r1", ana, "stopped by "+ana.name, now); err != nil {
		t.Fatal(err)
	}
	diskDeleted(t, w.s, "env-mounted")
	for _, line := range w.log(t, 1) {
		if line == "disk-delete env-new dev-us-east1" {
			t.Errorf("the disk env-new was deleted before the end of its keep time")
		}
	}
}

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

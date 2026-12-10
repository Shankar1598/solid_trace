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

type devRun struct {
	id, person, project, branch, state string
	fresh                              bool
	created                            time.Time
}

func insertDevRun(t *testing.T, s *store, r devRun) {
	t.Helper()
	if _, err := s.db.Exec(`INSERT INTO runs (id, organization_id, organization_slug, project, project_id, prompt,
		state, started_by_id, started_by_name, created_at, kind, machine_kind, base_branch, vm, fresh) VALUES (?, '7',
		'example', 'shop', ?, '', ?, ?, ?, ?, 'environment', 'dev-us-east1', ?, ?, ?)`, r.id, r.project, r.state,
		r.person, r.person+"@example.com", r.created.UnixMicro(), r.branch, "env-"+r.id, r.fresh); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO vms (name, run_id, machine_kind) VALUES (?, ?, 'dev-us-east1')`,
		"env-"+r.id, r.id); err != nil {
		t.Fatal(err)
	}
}

func TestTheCreateOfADevVMAfterAnEarlierOneOfThePersonAndBranchHasNoKeptDisk(t *testing.T) {
	w := newVMWorld(t, `echo "create {vm} [{previous_disk}]" >>LOG`, "true", func(s *store, at time.Time) {
		insertDevRun(t, s, devRun{id: "r0", person: ana.id, project: "42", state: dispatcherapi.StateStopped,
			created: at.Add(-2 * time.Hour)})
		if _, err := s.db.Exec(`UPDATE vms SET created_at = ?, deleted_at = ? WHERE name = 'env-r0'`,
			at.Add(-2*time.Hour).UnixMicro(), at.Add(-time.Hour).UnixMicro()); err != nil {
			t.Fatal(err)
		}
		if _, err := s.db.Exec(`INSERT INTO disks (name, run_id, machine_kind, kept_at)
			VALUES ('env-r0', 'r0', 'dev-us-east1', ?)`, at.Add(-time.Hour).UnixMicro()); err != nil {
			t.Fatal(err)
		}
	})
	if got := w.log(t, 1); !slices.Equal(got, []string{"create env-r1 []"}) {
		t.Fatalf("the creates are %q, want one of env-r1 with no kept disk", got)
	}
	within(t, "create of env-r1", func() bool { return vmOf(t, w.s).created })
	disks, err := w.s.disksToDelete(w.now.Add(-time.Hour).Add(DefaultEnvironmentDiskKeep))
	if err != nil || len(disks) != 1 || disks[0].name != "env-r0" {
		t.Errorf("the disks to delete at the end of the keep time are %+v (%v), want env-r0", disks, err)
	}
}

func TestThePoolMaximumCountsNoKeptDisk(t *testing.T) {
	at := time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)
	s := testStore(t, t.TempDir()+"/d.sqlite3")
	insertDevRun(t, s, devRun{id: "old", person: ana.id, project: "42", state: dispatcherapi.StateStopped,
		created: at.Add(-time.Hour)})
	if _, err := s.db.Exec(`UPDATE vms SET created_at = 1 WHERE name = 'env-old'`); err != nil {
		t.Fatal(err)
	}
	if err := s.recordVMCommand(vmCommand{op: vmDelete, run: "old", vm: "env-old"}, nil, at); err != nil {
		t.Fatal(err)
	}
	if n := count(t, s, `SELECT count(*) FROM disks WHERE name = 'env-old'`); n != 1 {
		t.Fatalf("%d kept disks of env-old, want 1", n)
	}
	run := storedRun{Run: dispatcherapi.Run{ID: "r1", Organization: "example", Project: "shop",
		State: dispatcherapi.StateQueued, StartedBy: dispatcherapi.Person{ID: ana.id, Name: ana.name}, CreatedAt: at},
		organizationID: "7", projectID: "42"}
	run.asEnvironment(MachineKind{Name: "dev-us-east1", Purpose: PurposeEnvironment, Max: 1},
		person{id: ana.id, email: ana.name}, false)
	if err := s.insertEnvironmentRun(run, 1); err != nil {
		t.Errorf("a start on a pool of 1 with a kept disk and no VM: %v, want the start", err)
	}
}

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

func TestTheDispatcherDeletesAKeptDiskAfterItsKeepTime(t *testing.T) {
	w := newVMWorld(t, "true", "true", func(s *store, at time.Time) {
		keptDiskOf(t, s, "env-old", "r1", at.Add(-7*24*time.Hour-time.Minute))
		keptDiskOf(t, s, "env-new", "r1", at.Add(-7*24*time.Hour+time.Minute))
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
	for _, line := range w.log(t, 1) {
		if line == "disk-delete env-new dev-us-east1" {
			t.Errorf("the disk env-new was deleted before the end of its keep time")
		}
	}
}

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

func TestTheVMLoopDeletesADiskAfterTheKeepTimeOfTheConfig(t *testing.T) {
	w := newVMWorldOf(t, []MachineKind{{Name: "dev-us-east1", MemoryMB: 1024, Purpose: PurposeEnvironment, Max: 15}},
		"true", "true", func(s *store, at time.Time) {
			keptDiskOf(t, s, "env-old", "r1", at.Add(-2*time.Hour))
			keptDiskOf(t, s, "env-new", "r1", at.Add(-30*time.Minute))
		}, func(c *Config) { c.EnvironmentDiskKeep = time.Hour })
	if err := os.WriteFile(filepath.Join(w.dir, "disk-deletable"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	diskDeleted(t, w.s, "env-old")
	for _, line := range w.log(t, 1) {
		if line == "disk-delete env-new dev-us-east1" {
			t.Error("the disk env-new was deleted before the end of its keep time of 1 hour")
		}
	}
}

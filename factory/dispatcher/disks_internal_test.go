package dispatcher

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
)

// devRun is a dev environment of the Organization 7, for insertDevRun.
type devRun struct {
	id, person, project, branch, state string
	fresh                              bool
	created                            time.Time
}

// insertDevRun adds the dev environment r, with its VM env-<id> (not made
// yet).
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

// chosenDisk is choosePreviousDisk of the VM vm, which must not wait.
func chosenDisk(t *testing.T, s *store, vm string, at time.Time) string {
	t.Helper()
	disk, wait, err := s.choosePreviousDisk(vm, at)
	if err != nil || wait {
		t.Fatalf("the disk of %s: %q, wait %v, %v", vm, disk, wait, err)
	}
	return disk
}

// The new VM of a dev environment mounts the newest kept disk of the same
// Organization, Project, person and base branch: never the disk of
// another person, branch or Project, nor a disk that another VM mounts, nor
// a disk whose keep time ended. Its later creates give the same disk. A
// fresh dev environment mounts no disk of another Run, and a VM that
// replaces a lost VM mounts the lost VM's disk, also in a fresh one.
func TestANewDevVMMountsTheNewestKeptDiskOfThePersonAndBranch(t *testing.T) {
	at := time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)
	s := testStore(t, t.TempDir()+"/d.sqlite3")
	ended := dispatcherapi.StateStopped
	for _, r := range []struct {
		run  devRun
		kept time.Duration
	}{
		{devRun{id: "older", person: "ana", project: "42", branch: "main", state: ended}, 2 * 24 * time.Hour},
		{devRun{id: "newest", person: "ana", project: "42", branch: "main", state: ended}, 24 * time.Hour},
		{devRun{id: "expired", person: "ana", project: "42", branch: "main", state: ended}, 8 * 24 * time.Hour},
		{devRun{id: "bob", person: "bob", project: "42", branch: "main", state: ended}, time.Hour},
		{devRun{id: "branch", person: "ana", project: "42", branch: "feature", state: ended}, time.Hour},
		{devRun{id: "project", person: "ana", project: "43", branch: "main", state: ended}, time.Hour},
		{devRun{id: "mounted", person: "ana", project: "42", branch: "main", state: ended}, time.Hour},
	} {
		r.run.created = at.Add(-r.kept - time.Hour)
		insertDevRun(t, s, r.run)
		if _, err := s.db.Exec(`UPDATE vms SET created_at = ?, deleted_at = ? WHERE name = ?`,
			r.run.created.UnixMicro(), at.Add(-r.kept).UnixMicro(), "env-"+r.run.id); err != nil {
			t.Fatal(err)
		}
		if _, err := s.db.Exec(`INSERT INTO disks (name, run_id, machine_kind, kept_at) VALUES (?, ?, 'dev-us-east1', ?)`,
			"env-"+r.run.id, r.run.id, at.Add(-r.kept).UnixMicro()); err != nil {
			t.Fatal(err)
		}
	}
	// A live dev environment of Ana's branch mounts the disk env-mounted.
	insertDevRun(t, s, devRun{id: "live", person: "ana", project: "42", branch: "main",
		state: dispatcherapi.StateTakenOver, created: at.Add(-time.Minute)})
	if _, err := s.db.Exec(`UPDATE vms SET previous_disk = 'env-mounted' WHERE name = 'env-live'`); err != nil {
		t.Fatal(err)
	}

	insertDevRun(t, s, devRun{id: "next", person: "ana", project: "42", branch: "main",
		state: dispatcherapi.StateQueued, created: at})
	if got := chosenDisk(t, s, "env-next", at); got != "env-newest" {
		t.Errorf("the next dev environment mounts %q, want env-newest", got)
	}
	if got := chosenDisk(t, s, "env-next", at.Add(time.Minute)); got != "env-newest" {
		t.Errorf("the next create gives %q, want env-newest again", got)
	}
	// The disk is on the VM env-next: another dev environment of the branch
	// gets the next one.
	insertDevRun(t, s, devRun{id: "second", person: "ana", project: "42", branch: "main",
		state: dispatcherapi.StateQueued, created: at})
	if got := chosenDisk(t, s, "env-second", at); got != "env-older" {
		t.Errorf("a second dev environment mounts %q, want env-older", got)
	}
	insertDevRun(t, s, devRun{id: "fresh", person: "ana", project: "42", branch: "main",
		state: dispatcherapi.StateQueued, fresh: true, created: at})
	if got := chosenDisk(t, s, "env-fresh", at); got != "" {
		t.Errorf("a fresh dev environment mounts %q, want no disk", got)
	}
	// The VM env-fresh was lost and deleted: the VM that replaces it mounts
	// its disk.
	if _, err := s.db.Exec(`UPDATE vms SET created_at = ?, deleted_at = ? WHERE name = 'env-fresh'`,
		at.UnixMicro(), at.Add(time.Hour).UnixMicro()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO disks (name, run_id, machine_kind, kept_at)
		VALUES ('env-fresh', 'fresh', 'dev-us-east1', ?)`, at.Add(time.Hour).UnixMicro()); err != nil {
		t.Fatal(err)
	}
	tx, err := s.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if err := setRunVM(tx, "fresh", "env-fresh-2"); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if got := chosenDisk(t, s, "env-fresh-2", at.Add(time.Hour)); got != "env-fresh" {
		t.Errorf("the VM that replaces env-fresh mounts %q, want env-fresh", got)
	}
}

// waitsFor fails the test when the create of the VM vm at at does not
// wait.
func waitsFor(t *testing.T, s *store, vm string, at time.Time) {
	t.Helper()
	if disk, wait, err := s.choosePreviousDisk(vm, at); err != nil || !wait {
		t.Fatalf("the create of %s at %s: disk %q, wait %v (%v), want a wait", vm, at.Format("15:04:05"), disk,
			wait, err)
	}
}

// skippedOf is what the first shell of the VM vm says about the disk that
// it does not mount after its wait.
func skippedOf(t *testing.T, s *store, vm string) string {
	t.Helper()
	var skipped string
	if err := s.db.QueryRow(`SELECT previous_skipped FROM vms WHERE name = ?`, vm).Scan(&skipped); err != nil {
		t.Fatal(err)
	}
	return skipped
}

// The create of a VM of a dev environment waits for the delete of the VM whose disk is to
// be the newest: the VM of an ended dev environment of the same branch, and
// the Run's own VM that the new VM replaces. It waits for at most
// previousDiskWait from its first wait, also while the delete fails (the VM
// loop tries it again each minute). After the wait, it chooses from the
// disks that are kept, and the first shell says which disk is not mounted,
// and why.
func TestTheCreateOfADevVMWaitsForTheDeleteOfTheVMWhoseDiskItMounts(t *testing.T) {
	at := time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)
	prepare := func(t *testing.T) *store {
		s := testStore(t, t.TempDir()+"/d.sqlite3")
		insertDevRun(t, s, devRun{id: "ended", person: "ana", project: "42", branch: "main",
			state: dispatcherapi.StateStopped, created: at.Add(-time.Hour)})
		if _, err := s.db.Exec(`UPDATE vms SET created_at = ? WHERE name = 'env-ended'`, at.UnixMicro()); err != nil {
			t.Fatal(err)
		}
		insertDevRun(t, s, devRun{id: "next", person: "ana", project: "42", branch: "main",
			state: dispatcherapi.StateQueued, created: at})
		return s
	}
	t.Run("the VM of an ended dev environment", func(t *testing.T) {
		s := prepare(t)
		if _, wait, err := s.choosePreviousDisk("env-next", at.Add(time.Minute)); err != nil || !wait {
			t.Fatalf("the create waits %v (%v), want a wait for the delete of env-ended", wait, err)
		}
		if err := s.recordVMCommand(vmCommand{op: vmDelete, run: "ended", vm: "env-ended"}, nil,
			at.Add(2*time.Minute)); err != nil {
			t.Fatal(err)
		}
		if got := chosenDisk(t, s, "env-next", at.Add(2*time.Minute)); got != "env-ended" {
			t.Errorf("after the delete, the create gives %q, want env-ended", got)
		}
	})
	t.Run("after the longest wait", func(t *testing.T) {
		s := prepare(t)
		waitsFor(t, s, "env-next", at.Add(time.Minute))
		waitsFor(t, s, "env-next", at.Add(previousDiskWait))
		if got := chosenDisk(t, s, "env-next", at.Add(time.Minute+previousDiskWait)); got != "" {
			t.Errorf("the create gives %q, want no disk", got)
		}
		if got := skippedOf(t, s, "env-next"); !strings.Contains(got, "the files of ended's VM env-ended are not at "+
			"~/previous") || !strings.Contains(got, "its delete did not end") {
			t.Errorf("the shell says %q, want that the disk env-ended is not mounted because its delete did not end",
				got)
		}
	})
	t.Run("a delete that failed", func(t *testing.T) {
		s := prepare(t)
		if err := s.recordVMCommand(vmCommand{op: vmDelete, run: "ended", vm: "env-ended"},
			errors.New("exit status 1: the API refused"), at); err != nil {
			t.Fatal(err)
		}
		waitsFor(t, s, "env-next", at.Add(time.Minute))
		if got := chosenDisk(t, s, "env-next", at.Add(time.Minute+previousDiskWait)); got != "" {
			t.Errorf("the create gives %q, want no disk", got)
		}
		if got := skippedOf(t, s, "env-next"); !strings.Contains(got, "env-ended") ||
			!strings.Contains(got, "its delete failed: exit status 1: the API refused") {
			t.Errorf("the shell says %q, want that the disk env-ended is not mounted because its delete failed", got)
		}
		tx, err := s.db.Begin()
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		if p, err := previousDiskOf(tx, "next", DefaultEnvironmentDiskKeep); err != nil || p == nil ||
			p.Disk != "" || p.Skipped != skippedOf(t, s, "env-next") {
			t.Errorf("the task's disk is %+v (%v), want no disk and the line about env-ended", p, err)
		}
	})
	// The delete of the lost VM fails, and the VM loop tries it again each
	// minute: the new VM waits through the failures, and mounts the lost
	// VM's disk after the delete.
	t.Run("the Run's own VM that the new VM replaces", func(t *testing.T) {
		s := prepare(t)
		if _, err := s.db.Exec(`UPDATE vms SET created_at = ? WHERE name = 'env-next'`, at.UnixMicro()); err != nil {
			t.Fatal(err)
		}
		tx, err := s.db.Begin()
		if err != nil {
			t.Fatal(err)
		}
		if err := setRunVM(tx, "next", "env-next-2"); err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
		lost := vmCommand{op: vmDelete, run: "next", vm: "env-next", replaced: true}
		waitsFor(t, s, "env-next-2", at.Add(time.Hour))
		if err := s.recordVMCommand(lost, errors.New("exit status 1"), at.Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
		waitsFor(t, s, "env-next-2", at.Add(time.Hour+time.Minute))
		if err := s.recordVMCommand(lost, nil, at.Add(time.Hour+2*time.Minute)); err != nil {
			t.Fatal(err)
		}
		if got := chosenDisk(t, s, "env-next-2", at.Add(time.Hour+2*time.Minute)); got != "env-next" {
			t.Errorf("after the delete, the create gives %q, want env-next", got)
		}
		if got := skippedOf(t, s, "env-next-2"); got != "" {
			t.Errorf("the shell says %q, want no line about a disk that is not mounted", got)
		}
	})
	// The lost VM's delete fails for all of the wait: the new VM mounts no
	// disk, and its first shell says why the lost VM's disk is not there.
	t.Run("the Run's own VM whose delete fails for all of the wait", func(t *testing.T) {
		s := prepare(t)
		if _, err := s.db.Exec(`UPDATE vms SET created_at = ?, delete_error = 'exit status 1: quota'
			WHERE name = 'env-next'`, at.UnixMicro()); err != nil {
			t.Fatal(err)
		}
		tx, err := s.db.Begin()
		if err != nil {
			t.Fatal(err)
		}
		if err := setRunVM(tx, "next", "env-next-2"); err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
		waitsFor(t, s, "env-next-2", at.Add(time.Hour))
		if got := chosenDisk(t, s, "env-next-2", at.Add(time.Hour+previousDiskWait)); got != "" {
			t.Errorf("the create gives %q, want no disk", got)
		}
		if got := skippedOf(t, s, "env-next-2"); !strings.Contains(got, "the files of next's VM env-next are not") ||
			!strings.Contains(got, "its delete failed: exit status 1: quota") {
			t.Errorf("the shell says %q, want that the lost VM's disk is not mounted because its delete failed", got)
		}
	})
}

// A create with the kept disk that fails maxCreatesWithDisk times (the
// disk's zone has no capacity) is tried again with no disk. The task says
// why the VM has no disk, and the disk is free for another VM.
func TestADevVMIsMadeWithNoDiskAfterTwoFailedCreatesWithIt(t *testing.T) {
	w := newVMWorld(t, `echo create {vm} {previous_disk} >>LOG; test -z "{previous_disk}" ||
		{ echo "ZONE_RESOURCE_POOL_EXHAUSTED in us-east1-b" >&2; exit 1; }`, "true",
		func(s *store, at time.Time) {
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
	want := []string{"create env-r1 env-r0", "create env-r1 env-r0", "create env-r1"}
	if got := w.log(t, 3); !slices.Equal(got, want) {
		t.Fatalf("the creates are %q, want %q", got, want)
	}
	for deadline := time.Now().Add(5 * time.Second); !vmOf(t, w.s).created; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the create with no disk is not done")
		}
	}
	tx, err := w.s.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	p, err := previousDiskOf(tx, "r1", DefaultEnvironmentDiskKeep)
	if err != nil || p == nil || p.Disk != "env-r0" || p.Run != "r0" ||
		!strings.Contains(p.NotMounted, "The last error: exit status 1: ZONE_RESOURCE_POOL_EXHAUSTED in us-east1-b") ||
		!p.KeptUntil.Equal(w.now.Add(-time.Hour).Add(DefaultEnvironmentDiskKeep)) {
		t.Errorf("the task's disk is %+v (%v), want env-r0 of r0, not mounted", p, err)
	}
	tx.Rollback()
	disks, err := w.s.disksToDelete(w.now)
	if err != nil || len(disks) != 1 || disks[0].name != "env-r0" {
		t.Errorf("the disks to delete at the end of the keep time are %+v (%v), want env-r0: no VM mounts it",
			disks, err)
	}
}

// The maximum of a pool counts its VMs, not the kept disks of VMs that are
// deleted.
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

// The delete of a dev environment's VM keeps its disk: the Dispatcher records the disk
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

// The operator's DISPATCHER_ENVIRONMENT_DISK_KEEP gets to the VM loop: with
// a keep time of 1 hour, a disk kept 2 hours ago is deleted, and a disk
// kept 30 minutes ago stays.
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

// Each part of the key chooses the disk: a dev environment of another
// Organization, kind or kind of starter, with the same person id, Project
// and branch, does not give its disk, also when its disk is newer.
func TestEachPartOfTheKeyChoosesTheKeptDisk(t *testing.T) {
	at := time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)
	s := testStore(t, t.TempDir()+"/d.sqlite3")
	for i, r := range []struct{ id, change string }{
		{"same", ""},
		{"organization", "organization_id = '8'"},
		{"kind", "kind = 'task'"},
		{"starter", "started_by_kind = 'schedule'"},
	} {
		// The disks of the other keys are newer than the disk of the same key.
		kept := at.Add(-time.Hour + time.Duration(i)*time.Minute)
		insertDevRun(t, s, devRun{id: r.id, person: "ana", project: "42", branch: "main",
			state: dispatcherapi.StateStopped, created: kept.Add(-time.Hour)})
		if r.change != "" {
			if _, err := s.db.Exec(`UPDATE runs SET `+r.change+` WHERE id = ?`, r.id); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := s.db.Exec(`UPDATE vms SET created_at = ?, deleted_at = ? WHERE name = ?`,
			kept.Add(-time.Hour).UnixMicro(), kept.UnixMicro(), "env-"+r.id); err != nil {
			t.Fatal(err)
		}
		if _, err := s.db.Exec(`INSERT INTO disks (name, run_id, machine_kind, kept_at) VALUES (?, ?, 'dev-us-east1', ?)`,
			"env-"+r.id, r.id, kept.UnixMicro()); err != nil {
			t.Fatal(err)
		}
	}
	insertDevRun(t, s, devRun{id: "next", person: "ana", project: "42", branch: "main",
		state: dispatcherapi.StateQueued, created: at})
	if got := chosenDisk(t, s, "env-next", at); got != "env-same" {
		t.Errorf("the next dev environment mounts %q, want env-same", got)
	}
}

// Only a failed create with the disk counts toward maxCreatesWithDisk. A
// failed delete does not count, and a failed create keeps its error for
// the shell.
func TestOnlyAFailedCreateCountsTowardTheCreatesWithADisk(t *testing.T) {
	at := time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)
	s := testStore(t, t.TempDir()+"/d.sqlite3")
	environmentRun(t, s, at, false)
	if _, err := s.db.Exec(`UPDATE vms SET previous_disk = 'env-old' WHERE name = 'env-r1'`); err != nil {
		t.Fatal(err)
	}
	failures := func() (n int, why string) {
		t.Helper()
		if err := s.db.QueryRow(`SELECT previous_failures, previous_error FROM vms WHERE name = 'env-r1'`).
			Scan(&n, &why); err != nil {
			t.Fatal(err)
		}
		return n, why
	}
	for range 2 {
		if err := s.recordVMCommand(vmCommand{op: vmDelete, run: "r1", vm: "env-r1"}, errors.New("delete refused"),
			at); err != nil {
			t.Fatal(err)
		}
	}
	if n, why := failures(); n != 0 || why != "" {
		t.Errorf("after 2 failed deletes: %d failures (%q), want none", n, why)
	}
	if err := s.recordVMCommand(vmCommand{op: vmCreate, run: "r1", vm: "env-r1"}, errors.New("no capacity"),
		at); err != nil {
		t.Fatal(err)
	}
	if n, why := failures(); n != 1 || why != "no capacity" {
		t.Errorf("after a failed create: %d failures (%q), want 1 (no capacity)", n, why)
	}
}

// A fresh dev environment mounts no disk of another Run, so it does not
// wait for the delete of another Run's VM.
func TestAFreshDevEnvironmentDoesNotWaitForAnotherRunsVM(t *testing.T) {
	at := time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)
	s := testStore(t, t.TempDir()+"/d.sqlite3")
	insertDevRun(t, s, devRun{id: "ended", person: "ana", project: "42", branch: "main",
		state: dispatcherapi.StateStopped, created: at.Add(-time.Hour)})
	if _, err := s.db.Exec(`UPDATE vms SET created_at = ? WHERE name = 'env-ended'`, at.UnixMicro()); err != nil {
		t.Fatal(err)
	}
	insertDevRun(t, s, devRun{id: "fresh", person: "ana", project: "42", branch: "main",
		state: dispatcherapi.StateQueued, fresh: true, created: at})
	if got := chosenDisk(t, s, "env-fresh", at.Add(time.Minute)); got != "" {
		t.Errorf("the fresh dev environment mounts %q, want no disk", got)
	}
}

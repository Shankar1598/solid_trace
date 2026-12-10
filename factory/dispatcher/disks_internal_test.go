package dispatcher

import (
	"os"
	"path/filepath"
	"slices"
	"sync"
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

type dataDiskRow struct {
	name, run, person, project, branch, kind, vm string
	lastUsed                                     time.Time
	neverAttached                                bool
}

func insertDataDisk(t *testing.T, s *store, d dataDiskRow) {
	t.Helper()
	var attached any = d.lastUsed.UnixMicro()
	if d.neverAttached {
		attached = nil
	}
	if _, err := s.db.Exec(`INSERT INTO disks (name, run_id, machine_kind, last_used_at, organization_id, project_id,
		started_by_kind, started_by_id, base_branch, vm, attached_at) VALUES (?, ?, ?, ?, '7', ?, '', ?, ?, ?, ?)`,
		d.name, d.run, d.kind, d.lastUsed.UnixMicro(), d.project, d.person, d.branch, d.vm, attached); err != nil {
		t.Fatal(err)
	}
}

func runWithDisk(t *testing.T, s *store, id string) dispatcherapi.Run {
	t.Helper()
	run, err := s.runWithExecutions("7", id)
	if err != nil {
		t.Fatal(err)
	}
	return run
}

func choose(t *testing.T, s *store, vm string, at time.Time) string {
	t.Helper()
	disk, err := s.chooseDataDisk(vm, at)
	if err != nil {
		t.Fatal(err)
	}
	return disk
}

func TestADevVMGetsTheFreeDataDiskOfItsKeyThatWasUsedLast(t *testing.T) {
	at := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	s := testStore(t, t.TempDir()+"/d.sqlite3")
	insertDevRun(t, s, devRun{id: "r1", person: ana.id, project: "42", branch: "main",
		state: dispatcherapi.StateQueued, created: at})
	key := dataDiskRow{run: "r0", person: ana.id, project: "42", branch: "main", kind: "dev-us-east1"}
	for _, d := range []struct {
		name   string
		change func(*dataDiskRow)
	}{
		{"data-older", func(d *dataDiskRow) { d.lastUsed = at.Add(-2 * time.Hour) }},
		{"data-want", func(d *dataDiskRow) { d.lastUsed = at.Add(-time.Hour) }},
		{"data-other-person", func(d *dataDiskRow) { d.person = "202" }},
		{"data-other-project", func(d *dataDiskRow) { d.project = "43" }},
		{"data-other-branch", func(d *dataDiskRow) { d.branch = "dev" }},
		{"data-other-region", func(d *dataDiskRow) { d.kind = "dev-us-west1" }},
		{"data-with-a-vm", func(d *dataDiskRow) { d.vm = "env-r9" }},
		{"data-no-vm-used-it", func(d *dataDiskRow) { d.neverAttached = true }},
		{"data-at-its-keep-time", func(d *dataDiskRow) { d.lastUsed = at.Add(-DefaultEnvironmentDiskKeep) }},
	} {
		row := key
		row.name, row.lastUsed = d.name, at.Add(-time.Minute)
		d.change(&row)
		insertDataDisk(t, s, row)
	}

	if got := choose(t, s, "env-r1", at); got != "data-want" {
		t.Fatalf("the data disk of env-r1 is %s, want data-want: the free disk of its person, Project, branch and "+
			"region that was used last", got)
	}
	if n := count(t, s, `SELECT count(*) FROM disks WHERE name = 'data-want' AND vm = 'env-r1'`); n != 1 {
		t.Error("data-want does not have the VM env-r1")
	}
	if got := choose(t, s, "env-r1", at.Add(time.Minute)); got != "data-want" {
		t.Errorf("a create of env-r1 that runs again gets %s, want data-want", got)
	}
}

func TestTwoCreatesOfTheSameKeyAtTheSameTimeGetTwoDisks(t *testing.T) {
	at := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	s := testStore(t, t.TempDir()+"/d.sqlite3")
	for _, id := range []string{"r1", "r2"} {
		insertDevRun(t, s, devRun{id: id, person: ana.id, project: "42", branch: "main",
			state: dispatcherapi.StateQueued, created: at})
	}
	insertDataDisk(t, s, dataDiskRow{name: "data-r0", run: "r0", person: ana.id, project: "42", branch: "main",
		kind: "dev-us-east1", lastUsed: at.Add(-time.Hour)})
	got := make([]string, 2)
	var wg sync.WaitGroup
	for i, vm := range []string{"env-r1", "env-r2"} {
		wg.Go(func() { got[i] = choose(t, s, vm, at) })
	}
	wg.Wait()
	slices.Sort(got)
	if got[0] == got[1] || !slices.Contains(got, "data-r0") ||
		!(slices.Contains(got, "data-r1") || slices.Contains(got, "data-r2")) {
		t.Errorf("the data disks of two creates at the same time are %q, want data-r0 and a new disk", got)
	}
}

func TestAFreshDevEnvironmentGetsANewDataDiskAndTheOldOneStaysFree(t *testing.T) {
	at := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	s := testStore(t, t.TempDir()+"/d.sqlite3")
	insertDevRun(t, s, devRun{id: "R1_x", person: ana.id, project: "42", branch: "main", fresh: true,
		state: dispatcherapi.StateQueued, created: at})
	insertDataDisk(t, s, dataDiskRow{name: "data-r0", run: "r0", person: ana.id, project: "42", branch: "main",
		kind: "dev-us-east1", lastUsed: at.Add(-time.Hour)})
	if got := choose(t, s, "env-R1_x", at); got != "data-r1-x" {
		t.Fatalf("the data disk of the fresh dev environment is %s, want the new disk data-r1-x", got)
	}
	if n := count(t, s, `SELECT count(*) FROM disks WHERE name = 'data-r1-x' AND run_id = 'R1_x' AND project_id = '42'
		AND started_by_id = ? AND base_branch = 'main' AND machine_kind = 'dev-us-east1' AND attached_at IS NULL`,
		ana.id); n != 1 {
		t.Error("the new disk does not have the key of its Run")
	}
	if n := count(t, s, `SELECT count(*) FROM disks WHERE name = 'data-r0' AND vm = '' AND last_used_at = ?
		AND deleted_at IS NULL`, at.Add(-time.Hour).UnixMicro()); n != 1 {
		t.Error("data-r0 is not free with its last use")
	}
}

func TestTheDeleteOfADevVMFreesItsDataDiskForTheNextDevEnvironmentOfTheKey(t *testing.T) {
	at := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	deleted := at.Add(time.Hour)
	s := testStore(t, t.TempDir()+"/d.sqlite3")
	environmentRun(t, s, at, false)
	if got := choose(t, s, "env-r1", at); got != "data-r1" {
		t.Fatalf("the data disk of the first dev environment is %s, want data-r1", got)
	}
	if err := s.recordVMCommand(vmCommand{op: vmCreate, run: "r1", vm: "env-r1"}, nil, at); err != nil {
		t.Fatal(err)
	}
	if err := s.stopRun("7", "r1", ana, "stopped by "+ana.name, at); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := s.recordVMCommand(vmCommand{op: vmDelete, run: "r1", vm: "env-r1"}, nil, deleted); err != nil {
			t.Fatal(err)
		}
	}
	run := runWithDisk(t, s, "r1")
	if d := run.DataDisk; d == nil || d.Name != "data-r1" || d.Run != "r1" || !d.New || d.DeletesAt == nil ||
		!d.DeletesAt.Equal(deleted.Add(30*24*time.Hour)) || d.DeletedAt != nil {
		t.Errorf("the data disk of r1 is %+v, want the new disk data-r1, free, deleted 30 days after the delete of "+
			"its VM", d)
	}

	insertDevRun(t, s, devRun{id: "r2", person: ana.id, project: "42", state: dispatcherapi.StateQueued,
		created: deleted})
	if got := choose(t, s, "env-r2", deleted); got != "data-r1" {
		t.Fatalf("the data disk of the next dev environment is %s, want data-r1", got)
	}
	if err := s.recordVMCommand(vmCommand{op: vmCreate, run: "r2", vm: "env-r2"}, nil, deleted); err != nil {
		t.Fatal(err)
	}
	if d := runWithDisk(t, s, "r2").DataDisk; d == nil || d.Name != "data-r1" || d.Run != "r1" || d.New ||
		d.DeletesAt != nil {
		t.Errorf("the data disk of r2 is %+v, want data-r1 of r1, reused, with a VM", d)
	}
	created, attached := eventsOf(t, s, eventDiskCreated), eventsOf(t, s, eventDiskAttached)
	if len(created) != 1 || created[0]["run.id"] != "r1" || created[0]["disk.name"] != "data-r1" ||
		created[0]["disk.vm"] != "env-r1" {
		t.Errorf("the disk_created events are %v, want one of data-r1 on r1", created)
	}
	if len(attached) != 1 || attached[0]["run.id"] != "r2" || attached[0]["disk.name"] != "data-r1" ||
		attached[0]["disk.run"] != "r1" {
		t.Errorf("the disk_attached events are %v, want one of data-r1 on r2", attached)
	}
}

func TestTheCreateOfADevVMGetsItsDataDiskAndNoKeptDisk(t *testing.T) {
	w := newVMWorld(t, `echo "create {vm} [{previous_disk}] {data_disk}" >>LOG`, "true", func(s *store, at time.Time) {
		insertDevRun(t, s, devRun{id: "r0", person: ana.id, project: "42", state: dispatcherapi.StateStopped,
			created: at.Add(-2 * time.Hour)})
		if _, err := s.db.Exec(`UPDATE vms SET created_at = ?, deleted_at = ? WHERE name = 'env-r0'`,
			at.Add(-2*time.Hour).UnixMicro(), at.Add(-time.Hour).UnixMicro()); err != nil {
			t.Fatal(err)
		}
		if _, err := s.db.Exec(`INSERT INTO disks (name, run_id, machine_kind, last_used_at)
			VALUES ('env-r0', 'r0', 'dev-us-east1', ?)`, at.Add(-30*time.Minute).UnixMicro()); err != nil {
			t.Fatal(err)
		}
		insertDataDisk(t, s, dataDiskRow{name: "data-r0", run: "r0", person: ana.id, project: "42",
			kind: "dev-us-east1", lastUsed: at.Add(-time.Hour)})
	})
	if got := w.log(t, 1); !slices.Equal(got, []string{"create env-r1 [] data-r0"}) {
		t.Fatalf("the creates are %q, want one of env-r1 with the data disk data-r0 and no kept disk", got)
	}
}

func TestAReplacementVMGetsItsRunsDataDiskAfterTheDeleteOfTheOldVM(t *testing.T) {
	w := newVMWorld(t, "echo create {vm} {data_disk} >>LOG", "sleep 0.3; echo delete {vm} >>LOG",
		func(s *store, at time.Time) {
			choose(t, s, "env-r1", at.Add(-time.Hour))
			insertDataDisk(t, s, dataDiskRow{name: "data-r0", run: "r0", person: ana.id, project: "42",
				kind: "dev-us-east1", lastUsed: at.Add(-time.Minute)})
			lostAndWaiting(t, s, at, at.Add(-DefaultEnvironmentReturnWait-time.Second))
		})
	within(t, "the create of env-r1-2", func() bool { return slices.Contains(w.log(t, 1), "create env-r1-2 data-r1") })
	got := w.log(t, 3)
	if i, j := slices.Index(got, "delete env-r1"), slices.Index(got, "create env-r1-2 data-r1"); i < 0 || j < i {
		t.Errorf("the commands are %q, want the delete of env-r1, then the create of env-r1-2 with its Run's disk "+
			"data-r1", got)
	}
	if n := count(t, w.s, `SELECT count(*) FROM disks WHERE name = 'data-r1' AND vm = 'env-r1-2'`); n != 1 {
		t.Error("the delete of the replaced VM freed the data disk of its Run")
	}
}

func TestThePoolMaximumCountsNoFreeDataDisk(t *testing.T) {
	at := time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)
	s := testStore(t, t.TempDir()+"/d.sqlite3")
	insertDevRun(t, s, devRun{id: "old", person: ana.id, project: "42", state: dispatcherapi.StateStopped,
		created: at.Add(-time.Hour)})
	choose(t, s, "env-old", at.Add(-time.Hour))
	if err := s.recordVMCommand(vmCommand{op: vmCreate, run: "old", vm: "env-old"}, nil, at); err != nil {
		t.Fatal(err)
	}
	if err := s.recordVMCommand(vmCommand{op: vmDelete, run: "old", vm: "env-old"}, nil, at); err != nil {
		t.Fatal(err)
	}
	run := storedRun{Run: dispatcherapi.Run{ID: "r1", Organization: "example", Project: "shop",
		State: dispatcherapi.StateQueued, StartedBy: dispatcherapi.Person{ID: ana.id, Name: ana.name}, CreatedAt: at},
		organizationID: "7", projectID: "42"}
	run.asEnvironment(MachineKind{Name: "dev-us-east1", Purpose: PurposeEnvironment, Max: 1},
		person{id: ana.id, email: ana.name}, false)
	if err := s.insertEnvironmentRun(run, 1); err != nil {
		t.Errorf("a start on a pool of 1 with a free data disk and no VM: %v, want the start", err)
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

func TestTheDispatcherDeletesAFreeDataDiskAfterItsKeepTime(t *testing.T) {
	keep := DefaultEnvironmentDiskKeep
	w := newVMWorld(t, "true {data_disk}", "true", func(s *store, at time.Time) {
		insertDevRun(t, s, devRun{id: "r0", person: ana.id, project: "42", state: dispatcherapi.StateStopped,
			created: at.Add(-keep - time.Hour)})
		insertDevRun(t, s, devRun{id: "r9", person: ana.id, project: "42", state: dispatcherapi.StateTakenOver,
			created: at.Add(-time.Hour)})
		if _, err := s.db.Exec(`UPDATE vms SET created_at = 1, data_disk = 'data-old'
			WHERE name IN ('env-r0', 'env-r9')`); err != nil {
			t.Fatal(err)
		}
		if _, err := s.db.Exec(`UPDATE vms SET deleted_at = 2 WHERE name = 'env-r0'`); err != nil {
			t.Fatal(err)
		}
		for _, d := range []dataDiskRow{
			{name: "data-old", run: "r0", lastUsed: at.Add(-keep - time.Minute)},
			{name: "data-new", run: "r0", lastUsed: at.Add(-keep + time.Minute)},
			{name: "data-with-a-vm", run: "r0", lastUsed: at.Add(-keep - time.Hour), vm: "env-r9"},
		} {
			d.person, d.project, d.branch, d.kind = ana.id, "42", "main", "dev-us-east1"
			insertDataDisk(t, s, d)
		}
	})
	if got := w.log(t, 2); !slices.Equal(got[:2], []string{"disk-delete data-old dev-us-east1",
		"disk-delete data-old dev-us-east1"}) {
		t.Fatalf("the commands are %q, want the delete of data-old, again after it failed", got)
	}
	if warnings := w.vmWarnings(t, 1); len(warnings) != 1 || warnings[0]["factory.disk"] != "data-old" {
		t.Errorf("the warning Logs are %v, want one of the disk data-old", warnings)
	}
	if err := os.WriteFile(filepath.Join(w.dir, "disk-deletable"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	diskDeleted(t, w.s, "data-old")
	if n := count(t, w.s, `SELECT count(*) FROM disks WHERE name = 'data-old' AND delete_error = ''`); n != 1 {
		t.Error("the deleted disk data-old keeps the error of its failed delete")
	}
	within(t, "the run event disk_deleted of data-old on r9, the Run of its last VM", func() bool {
		return slices.ContainsFunc(w.solidTrace.RunEvents(), func(ev map[string]any) bool {
			return ev["event.kind"] == eventDiskDeleted && ev["disk.name"] == "data-old" && ev["run.id"] == "r9"
		})
	})
	for _, line := range w.log(t, 1) {
		if line == "disk-delete data-new dev-us-east1" || line == "disk-delete data-with-a-vm dev-us-east1" {
			t.Errorf("%q: a disk before the end of its keep time, or a disk with a VM, was deleted", line)
		}
	}
}

func TestTheVMLoopDeletesADiskAfterTheKeepTimeOfTheConfig(t *testing.T) {
	w := newVMWorldOf(t, []MachineKind{{Name: "dev-us-east1", MemoryMB: 1024, Purpose: PurposeEnvironment, Max: 15}},
		"true {data_disk}", "true", func(s *store, at time.Time) {
			for _, d := range []dataDiskRow{
				{name: "data-old", lastUsed: at.Add(-2 * time.Hour)},
				{name: "data-new", lastUsed: at.Add(-30 * time.Minute)},
			} {
				d.run, d.person, d.project, d.branch, d.kind = "r1", ana.id, "42", "main", "dev-us-east1"
				insertDataDisk(t, s, d)
			}
		}, func(c *Config) { c.EnvironmentDiskKeep = time.Hour })
	if err := os.WriteFile(filepath.Join(w.dir, "disk-deletable"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	diskDeleted(t, w.s, "data-old")
	for _, line := range w.log(t, 1) {
		if line == "disk-delete data-new dev-us-east1" {
			t.Error("the disk data-new was deleted before the end of its keep time of 1 hour")
		}
	}
}

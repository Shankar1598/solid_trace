package dispatcher

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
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
	neverAttached, deleted                       bool
}

func insertDataDisk(t *testing.T, s *store, d dataDiskRow) {
	t.Helper()
	var attached, deleted any = d.lastUsed.UnixMicro(), nil
	if d.neverAttached {
		attached = nil
	}
	if d.deleted {
		deleted = d.lastUsed.UnixMicro()
	}
	if _, err := s.db.Exec(`INSERT INTO disks (name, run_id, machine_kind, last_used_at, organization_id, project_id,
		started_by_kind, started_by_id, base_branch, vm, attached_at, deleted_at)
		VALUES (?, ?, ?, ?, '7', ?, '', ?, ?, ?, ?, ?)`,
		d.name, d.run, d.kind, d.lastUsed.UnixMicro(), d.project, d.person, d.branch, d.vm, attached, deleted); err != nil {
		t.Fatal(err)
	}
}

func runWithDisk(t *testing.T, s *store, id string, at time.Time) dispatcherapi.Run {
	t.Helper()
	run, err := s.runWithExecutions("7", id, at)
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
	errs := make([]error, 2)
	var wg sync.WaitGroup
	for i, vm := range []string{"env-r1", "env-r2"} {
		wg.Go(func() { got[i], errs[i] = s.chooseDataDisk(vm, at) })
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		t.Fatal(err)
	}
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
	if got := choose(t, s, "env-ana-r1", at); got != "data-r1" {
		t.Fatalf("the data disk of the first dev environment is %s, want data-r1", got)
	}
	if err := s.recordVMCommand(vmCommand{op: vmCreate, run: "r1", vm: "env-ana-r1"}, nil, at); err != nil {
		t.Fatal(err)
	}
	if err := s.stopRun("7", "r1", ana, "stopped by "+ana.name, at); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := s.recordVMCommand(vmCommand{op: vmDelete, run: "r1", vm: "env-ana-r1"}, nil, deleted); err != nil {
			t.Fatal(err)
		}
	}
	run := runWithDisk(t, s, "r1", deleted)
	if d := run.DataDisk; d == nil || d.Name != "data-r1" || d.Run != "r1" || !d.New || d.DeletesAt == nil ||
		!d.DeletesAt.Equal(deleted.Add(30*24*time.Hour)) || d.DeletedAt != nil {
		t.Errorf("the data disk of r1 is %+v, want the new disk data-r1, free, deleted 30 days after the delete of "+
			"its VM", d)
	}

	insertDevRun(t, s, devRun{id: "r2", person: ana.id, project: "42", branch: "main",
		state: dispatcherapi.StateQueued, created: deleted})
	if got := choose(t, s, "env-r2", deleted); got != "data-r1" {
		t.Fatalf("the data disk of the next dev environment is %s, want data-r1", got)
	}
	if err := s.recordVMCommand(vmCommand{op: vmCreate, run: "r2", vm: "env-r2"}, nil, deleted); err != nil {
		t.Fatal(err)
	}
	if d := runWithDisk(t, s, "r2", deleted).DataDisk; d == nil || d.Name != "data-r1" || d.Run != "r1" || d.New ||
		d.DeletesAt != nil {
		t.Errorf("the data disk of r2 is %+v, want data-r1 of r1, reused, with a VM", d)
	}
	created, attached := eventsOf(t, s, eventDiskCreated), eventsOf(t, s, eventDiskAttached)
	if len(created) != 1 || created[0]["run.id"] != "r1" || created[0]["disk.name"] != "data-r1" ||
		created[0]["disk.vm"] != "env-ana-r1" {
		t.Errorf("the disk_created events are %v, want one of data-r1 on r1", created)
	}
	if len(attached) != 1 || attached[0]["run.id"] != "r2" || attached[0]["disk.name"] != "data-r1" ||
		attached[0]["disk.run"] != "r1" {
		t.Errorf("the disk_attached events are %v, want one of data-r1 on r2", attached)
	}
}

func TestAReplacementVMGetsItsRunsDataDiskAfterTheDeleteOfTheOldVM(t *testing.T) {
	w := newVMWorld(t, "echo create {vm} {data_disk} >>LOG", "sleep 0.3; echo delete {vm} >>LOG",
		func(s *store, at time.Time) {
			choose(t, s, "env-ana-r1", at.Add(-time.Hour))
			insertDataDisk(t, s, dataDiskRow{name: "data-r0", run: "r0", person: ana.id, project: "42",
				branch: "main", kind: "dev-us-east1", lastUsed: at.Add(-time.Minute)})
			lostAndWaiting(t, s, at, at.Add(-DefaultEnvironmentReturnWait-time.Second))
		})
	within(t, "the create of env-ana-r1-2", func() bool { return slices.Contains(w.log(t, 1), "create env-ana-r1-2 data-r1") })
	got := w.log(t, 3)
	if i, j := slices.Index(got, "delete env-ana-r1"), slices.Index(got, "create env-ana-r1-2 data-r1"); i < 0 || j < i {
		t.Errorf("the commands are %q, want the delete of env-ana-r1, then the create of env-ana-r1-2 with its Run's disk "+
			"data-r1", got)
	}
	if n := count(t, w.s, `SELECT count(*) FROM disks WHERE name = 'data-r1' AND vm = 'env-ana-r1-2'`); n != 1 {
		t.Error("the delete of the replaced VM freed the data disk of its Run")
	}
}

func TestThePoolMaximumCountsNoFreeDataDisk(t *testing.T) {
	at := time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)
	s := testStore(t, t.TempDir()+"/d.sqlite3")
	insertDevRun(t, s, devRun{id: "old", person: ana.id, project: "42", branch: "main",
		state: dispatcherapi.StateStopped, created: at.Add(-time.Hour)})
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
		insertDevRun(t, s, devRun{id: "r9", person: ana.id, project: "42", state: dispatcherapi.StateStopped,
			created: at.Add(-time.Hour)})
		insertDevRun(t, s, devRun{id: "r8", person: ana.id, project: "42", state: dispatcherapi.StateTakenOver,
			created: at.Add(-time.Hour)})
		if _, err := s.db.Exec(`UPDATE vms SET created_at = 1, data_disk = 'data-old'
			WHERE name IN ('env-r0', 'env-r9')`); err != nil {
			t.Fatal(err)
		}
		if _, err := s.db.Exec(`UPDATE vms SET deleted_at = 2 WHERE name IN ('env-r0', 'env-r9')`); err != nil {
			t.Fatal(err)
		}
		if _, err := s.db.Exec(`UPDATE vms SET created_at = 1, data_disk = 'data-with-a-vm'
			WHERE name = 'env-r8'`); err != nil {
			t.Fatal(err)
		}
		for _, d := range []dataDiskRow{
			{name: "data-old", run: "r0", lastUsed: at.Add(-keep - time.Minute)},
			{name: "data-new", run: "r0", lastUsed: at.Add(-keep + time.Minute)},
			{name: "data-with-a-vm", run: "r0", lastUsed: at.Add(-keep - time.Hour), vm: "env-r8"},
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

func TestADevVMGetsNoDataDiskWhileItsBaseBranchIsNotKnown(t *testing.T) {
	at := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	s := testStore(t, t.TempDir()+"/d.sqlite3")
	insertDevRun(t, s, devRun{id: "r1", person: ana.id, project: "42", state: dispatcherapi.StateQueued, created: at})
	insertDataDisk(t, s, dataDiskRow{name: "data-r0", run: "r0", person: ana.id, project: "42", kind: "dev-us-east1",
		lastUsed: at.Add(-time.Hour)})
	if disk, err := s.chooseDataDisk("env-r1", at); !errors.Is(err, errDefaultBranchWait) {
		t.Errorf("a create with no base branch gets the data disk %q (%v), want the error %q", disk, err,
			errDefaultBranchWait)
	}
	if n := count(t, s, `SELECT count(*) FROM disks WHERE name != 'data-r0' OR vm != ''`); n != 0 {
		t.Errorf("%d disks are new or have a VM, want none", n)
	}
}

func TestACreateWaitsForAnUnknownDefaultBranchAndFailsAtAForgeError(t *testing.T) {
	var answer atomic.Value
	answer.Store(`{"mainbranch": null}`)
	forge := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if a := answer.Load().(string); a != "" {
			w.Write([]byte(a))
			return
		}
		http.Error(w, `{"error": {"message": "the token is revoked"}}`, http.StatusUnauthorized)
	}))
	t.Cleanup(forge.Close)
	w := newVMWorldOf(t, []MachineKind{{Name: "dev-us-east1", MemoryMB: 1024, Purpose: PurposeEnvironment, Max: 15}},
		"echo create {vm} {data_disk} >>LOG", "true", func(s *store, _ time.Time) {
			if _, err := s.db.Exec(`UPDATE runs SET base_branch = '', repository = 'bitbucket.org/example/shop'
				WHERE id = 'r1'`); err != nil {
				t.Fatal(err)
			}
		}, func(c *Config) { c.BitbucketAPIURL = forge.URL })
	reason := func() string {
		t.Helper()
		var r string
		if err := w.s.db.QueryRow(`SELECT reason FROM runs WHERE id = 'r1'`).Scan(&r); err != nil {
			t.Fatal(err)
		}
		return r
	}
	const wait = "waiting for a VM: waiting for the default branch of the Project's repository"
	within(t, "the reason of the unknown default branch", func() bool { return reason() == wait })
	if warnings := w.vmWarnings(t, 0); len(warnings) != 0 {
		t.Errorf("the wait for the default branch wrote the warning Logs %v", warnings)
	}

	answer.Store("")
	const failed = "waiting for a VM: its create command failed, and the Dispatcher tries it again each minute: "
	within(t, "the reason of the forge error", func() bool {
		r := reason()
		return strings.HasPrefix(r, failed) && strings.Contains(r, "HTTP 401")
	})
	if warnings := w.vmWarnings(t, 1); len(warnings) != 1 {
		t.Errorf("the forge error wrote the warning Logs %v, want one", warnings)
	}
	if data, _ := os.ReadFile(filepath.Join(w.dir, "log")); len(data) != 0 {
		t.Errorf("the create ran with no base branch: %q", data)
	}
	if n := count(t, w.s, `SELECT count(*) FROM disks`); n != 0 {
		t.Errorf("%d data disks with no base branch, want none", n)
	}

	answer.Store(`{"mainbranch": {"name": "main"}}`)
	if got := w.log(t, 1); got[0] != "create env-ana-r1 data-r1" {
		t.Fatalf("the commands are %q, want the create of env-ana-r1 with data-r1", got)
	}
	if n := count(t, w.s, `SELECT count(*) FROM disks WHERE name = 'data-r1' AND base_branch = 'main'`); n != 1 {
		t.Error("the data disk data-r1 does not have the default branch main in its key")
	}
}

func TestAReplacementVMShowsWhyItsCreateWaits(t *testing.T) {
	s := testStore(t, t.TempDir()+"/d.sqlite3")
	at := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	environmentRun(t, s, at, false)
	choose(t, s, "env-ana-r1", at)
	lostAndWaiting(t, s, at, at)
	if _, err := s.replaceVM("r1", DefaultEnvironmentReturnWait, at.Add(DefaultEnvironmentReturnWait)); err != nil {
		t.Fatal(err)
	}
	createError := func() string {
		t.Helper()
		var e string
		if err := s.db.QueryRow(`SELECT create_error FROM vms WHERE name = 'env-ana-r1-2'`).Scan(&e); err != nil {
			t.Fatal(err)
		}
		return e
	}
	const wait = "waiting for the delete of env-ana-r1, which has the data disk data-r1"
	if got := createError(); got != wait {
		t.Errorf("the create error of env-ana-r1-2 is %q, want %q", got, wait)
	}
	if ok, err := s.addExecution("r1", "e3", at.Add(DefaultEnvironmentReturnWait)); !ok || err != nil {
		t.Fatalf("add e3: %v %v", ok, err)
	}
	if got := runState(t, s, "r1").Reason; got != vmWaitPrefix+" "+wait {
		t.Errorf("the reason of r1 is %q, want %q", got, vmWaitPrefix+" "+wait)
	}
	deleted := at.Add(time.Hour)
	if err := s.recordVMCommand(vmCommand{op: vmDelete, run: "r1", vm: "env-ana-r1", replaced: true},
		errors.New("exit status 1: the zone is busy"), deleted); err != nil {
		t.Fatal(err)
	}
	failed := wait + ": its delete failed, and the Dispatcher tries it again each minute: exit status 1: the zone is busy"
	if got := createError(); got != failed {
		t.Errorf("after a failed delete of env-ana-r1, the create error of env-ana-r1-2 is %q, want %q", got, failed)
	}
	if got := runState(t, s, "r1").Reason; got != vmWaitPrefix+" "+failed {
		t.Errorf("after a failed delete of env-ana-r1, the reason of r1 is %q, want %q", got, vmWaitPrefix+" "+failed)
	}
	if err := s.recordVMCommand(vmCommand{op: vmDelete, run: "r1", vm: "env-ana-r1", replaced: true}, nil,
		deleted); err != nil {
		t.Fatal(err)
	}
	if got := runState(t, s, "r1").Reason; got != reasonWaitingForVM {
		t.Errorf("after the delete of env-ana-r1, the reason of r1 is %q, want %q", got, reasonWaitingForVM)
	}
	vms, err := s.runVMs()
	if err != nil {
		t.Fatal(err)
	}
	want := []vmCommand{{op: vmCreate, run: "r1", vm: "env-ana-r1-2", machineKind: "dev-us-east1"}}
	if got := vmCommands(vms, false); !slices.Equal(got, want) || createError() != "" {
		t.Errorf("after the delete of env-ana-r1, the VM commands are %+v and the create error is %q, want %+v and none",
			got, createError(), want)
	}
}

func TestAFreeDataDiskAtItsKeepTimeOrDeletedIsNotChosen(t *testing.T) {
	at := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		name   string
		change func(*dataDiskRow)
	}{
		{"at its keep time", func(d *dataDiskRow) { d.lastUsed = at.Add(-DefaultEnvironmentDiskKeep) }},
		{"deleted", func(d *dataDiskRow) { d.deleted = true }},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := testStore(t, t.TempDir()+"/d.sqlite3")
			insertDevRun(t, s, devRun{id: "r1", person: ana.id, project: "42", branch: "main",
				state: dispatcherapi.StateQueued, created: at})
			row := dataDiskRow{name: "data-r0", run: "r0", person: ana.id, project: "42", branch: "main",
				kind: "dev-us-east1", lastUsed: at.Add(-time.Hour)}
			c.change(&row)
			insertDataDisk(t, s, row)
			if got := choose(t, s, "env-r1", at); got != "data-r1" {
				t.Errorf("the data disk of env-r1 is %s, want the new disk data-r1", got)
			}
		})
	}
}

func TestAFailedCreateLeavesItsNewDataDiskUnused(t *testing.T) {
	at := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	later := at.Add(time.Hour)
	s := testStore(t, t.TempDir()+"/d.sqlite3")
	environmentRun(t, s, at, false)
	choose(t, s, "env-ana-r1", at)
	if err := s.recordVMCommand(vmCommand{op: vmCreate, run: "r1", vm: "env-ana-r1"},
		errors.New("exit status 1: no capacity in the zone"), at); err != nil {
		t.Fatal(err)
	}
	if created := eventsOf(t, s, eventDiskCreated); len(created) != 0 {
		t.Errorf("the disk_created events are %v, want none after a failed create", created)
	}
	if n := count(t, s, `SELECT count(*) FROM disks WHERE name = 'data-r1' AND attached_at IS NULL`); n != 1 {
		t.Error("data-r1 has a first use after a failed create")
	}
	if err := s.stopRun("7", "r1", ana, "stopped by "+ana.name, later); err != nil {
		t.Fatal(err)
	}
	if err := s.recordVMCommand(vmCommand{op: vmDelete, run: "r1", vm: "env-ana-r1"}, nil, later); err != nil {
		t.Fatal(err)
	}
	if d := runWithDisk(t, s, "r1", later).DataDisk; d == nil || d.Used || d.Next || d.DeletesAt == nil ||
		!d.DeletesAt.Equal(later) {
		t.Errorf("the data disk of r1 is %+v, want data-r1 not used, not the next one, deleted at the delete of "+
			"its VM", d)
	}
	disks, err := s.disksToDelete(later.Add(-DefaultEnvironmentDiskKeep))
	if err != nil {
		t.Fatal(err)
	}
	if len(disks) != 1 || disks[0].name != "data-r1" {
		t.Errorf("the disks to delete are %+v, want data-r1 before its keep time: no VM used it", disks)
	}
	insertDevRun(t, s, devRun{id: "r2", person: ana.id, project: "42", branch: "main",
		state: dispatcherapi.StateQueued, created: later})
	if got := choose(t, s, "env-r2", later); got != "data-r2" {
		t.Errorf("the next dev environment of the key gets %s, want the new disk data-r2: no VM used data-r1", got)
	}
}

func TestOnlyTheDataDiskThatTheNextDevEnvironmentGetsIsTheNextOne(t *testing.T) {
	t1 := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	t2, t3 := t1.Add(time.Hour), t1.Add(2*time.Hour)
	s := testStore(t, t.TempDir()+"/d.sqlite3")
	start := func(id string, fresh bool, at time.Time) {
		t.Helper()
		insertDevRun(t, s, devRun{id: id, person: ana.id, project: "42", branch: "main", fresh: fresh,
			state: dispatcherapi.StateQueued, created: at})
		choose(t, s, "env-"+id, at)
		if err := s.recordVMCommand(vmCommand{op: vmCreate, run: id, vm: "env-" + id}, nil, at); err != nil {
			t.Fatal(err)
		}
	}
	stop := func(id string, at time.Time) {
		t.Helper()
		if _, err := s.db.Exec(`UPDATE runs SET state = 'stopped' WHERE id = ?`, id); err != nil {
			t.Fatal(err)
		}
		if err := s.recordVMCommand(vmCommand{op: vmDelete, run: id, vm: "env-" + id}, nil, at); err != nil {
			t.Fatal(err)
		}
	}
	next := func(id string) bool {
		t.Helper()
		d := runWithDisk(t, s, id, t3).DataDisk
		if d == nil || !d.Used {
			t.Fatalf("the data disk of %s is %+v, want a used disk", id, d)
		}
		return d.Next
	}
	start("r1", false, t1)
	stop("r1", t1.Add(time.Minute))
	start("r2", true, t2)
	stop("r2", t2.Add(time.Minute))
	if r1, r2 := next("r1"), next("r2"); r1 || !r2 {
		t.Errorf("next of data-r1 is %v and of data-r2 is %v, want only data-r2: the free disk used last", r1, r2)
	}
	start("r3", false, t3)
	if got := runWithDisk(t, s, "r3", t3).DataDisk; got == nil || got.Name != "data-r2" {
		t.Errorf("the data disk of r3 is %+v, want data-r2", got)
	}
	if r1, r2 := next("r1"), next("r2"); r1 || r2 {
		t.Errorf("while r3 has data-r2, next of data-r1 is %v and of data-r2 is %v, want neither: a second dev "+
			"environment at the same time gets a new disk, not the older free data-r1", r1, r2)
	}
}

func TestASecondDevEnvironmentAtTheSameTimeGetsANewDataDiskAndNotAnOlderFreeOne(t *testing.T) {
	t1 := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	t2, t3 := t1.Add(24*time.Hour), t1.Add(48*time.Hour)
	s := testStore(t, t.TempDir()+"/d.sqlite3")
	start := func(id string, at time.Time) string {
		t.Helper()
		insertDevRun(t, s, devRun{id: id, person: ana.id, project: "42", branch: "main",
			state: dispatcherapi.StateQueued, created: at})
		disk := choose(t, s, "env-"+id, at)
		if err := s.recordVMCommand(vmCommand{op: vmCreate, run: id, vm: "env-" + id}, nil, at); err != nil {
			t.Fatal(err)
		}
		return disk
	}
	stop := func(id string, at time.Time) {
		t.Helper()
		if _, err := s.db.Exec(`UPDATE runs SET state = 'stopped' WHERE id = ?`, id); err != nil {
			t.Fatal(err)
		}
		if err := s.recordVMCommand(vmCommand{op: vmDelete, run: id, vm: "env-" + id}, nil, at); err != nil {
			t.Fatal(err)
		}
	}
	// Day 1: r1 and r2 at the same time get data-r1 and data-r2. Day 2: r3
	// gets data-r2, the disk used last.
	start("r1", t1)
	start("r2", t1.Add(time.Minute))
	stop("r1", t1.Add(time.Hour))
	stop("r2", t1.Add(2*time.Hour))
	if got := start("r3", t2); got != "data-r2" {
		t.Fatalf("r3 gets %s, want data-r2, the disk used last", got)
	}
	stop("r3", t2.Add(time.Hour))
	// Day 3: r4 gets data-r2. r5, at the same time as r4, gets a new disk.
	if got := start("r4", t3); got != "data-r2" {
		t.Fatalf("r4 gets %s, want data-r2, the disk used last", got)
	}
	if d := runWithDisk(t, s, "r1", t3).DataDisk; d == nil || d.Next {
		t.Errorf("while r4 has data-r2, the data disk of r1 is %+v, want data-r1, not the next one", d)
	}
	if got := start("r5", t3.Add(time.Minute)); got != "data-r5" {
		t.Errorf("r5, at the same time as r4, gets %s, want the new disk data-r5: data-r1 has the checkout of "+
			"two days ago", got)
	}
}

func TestAStartRightAfterAStopWaitsForTheStoppedDiskWhileAnotherDevEnvironmentRuns(t *testing.T) {
	at := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	s := testStore(t, t.TempDir()+"/d.sqlite3")
	endableDevRun(t, s, "r1", at)
	endableDevRun(t, s, "r2", at.Add(time.Minute))
	if _, err := s.db.Exec(`UPDATE runs SET state = ? WHERE id = 'r1'`, dispatcherapi.StateStopped); err != nil {
		t.Fatal(err)
	}
	stopped := at.Add(time.Hour)
	insertDevRun(t, s, devRun{id: "r3", person: ana.id, project: "42", branch: "main",
		state: dispatcherapi.StateQueued, created: stopped})
	const wait = "waiting for the end of r1, which has the data disk data-r1; " + freshStartHint
	if disk, err := s.chooseDataDisk("env-r3", stopped); err == nil || err.Error() != wait {
		t.Errorf("the data disk of env-r3 is %q (%v), want the wait %q: r1 and r2 both used their disks until now, "+
			"and the disk of r1 comes free", disk, err, wait)
	}
}

// endableDevRun starts the dev environment id of Ana's key at t with a data
// disk and an Execution, and gives a func that ends it at a time. The func
// records the delete of its VM with the result deleteErr.
func endableDevRun(t *testing.T, s *store, id string, at time.Time) func(time.Time, error) {
	t.Helper()
	insertDevRun(t, s, devRun{id: id, person: ana.id, project: "42", branch: "main",
		state: dispatcherapi.StateQueued, created: at})
	choose(t, s, "env-"+id, at)
	if err := s.recordVMCommand(vmCommand{op: vmCreate, run: id, vm: "env-" + id}, nil, at); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO executions (id, run_id, state, dispatched_at) VALUES (?, ?, ?, ?)`,
		"e-"+id, id, dispatcherapi.ExecutionRunning, at.UnixMicro()); err != nil {
		t.Fatal(err)
	}
	return func(ended time.Time, deleteErr error) {
		t.Helper()
		if _, err := s.db.Exec(`UPDATE runs SET state = ? WHERE id = ?`, dispatcherapi.StateStopped, id); err != nil {
			t.Fatal(err)
		}
		if _, err := s.db.Exec(`UPDATE executions SET state = ?, ended_at = ? WHERE run_id = ?`,
			dispatcherapi.ExecutionEnded, ended.UnixMicro(), id); err != nil {
			t.Fatal(err)
		}
		if err := s.recordVMCommand(vmCommand{op: vmDelete, run: id, vm: "env-" + id}, deleteErr,
			ended); err != nil {
			t.Fatal(err)
		}
	}
}

func TestAStartWaitsForADiskOnAVMOnlyWhenItIsTheDiskOfTheKeyThatWasUsedLast(t *testing.T) {
	t1 := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	t2, t3, t4 := t1.Add(time.Hour), t1.Add(2*time.Hour), t1.Add(3*time.Hour)
	busy := errors.New("the zone is busy")
	for _, c := range []struct {
		name, want     string
		r1Ends, r2Ends time.Time
	}{
		{name: "the free disk was used later", r1Ends: t2, r2Ends: t3, want: "data-r2"},
		{name: "the disk on a VM was used later", r1Ends: t3, r2Ends: t2, want: "data-r1"},
	} {
		s := testStore(t, t.TempDir()+"/d.sqlite3")
		endR1 := endableDevRun(t, s, "r1", t1)
		endR2 := endableDevRun(t, s, "r2", t1)
		endR1(c.r1Ends, busy)
		endR2(c.r2Ends, nil)
		for _, id := range []string{"r1", "r2"} {
			d := runWithDisk(t, s, id, t4).DataDisk
			if d == nil || d.Next != (d.Name == c.want) {
				t.Errorf("%s: the data disk of %s is %+v, want next only for %s", c.name, id, d, c.want)
			}
		}
		insertDevRun(t, s, devRun{id: "r3", person: ana.id, project: "42", branch: "main",
			state: dispatcherapi.StateQueued, created: t4})
		disk, err := s.chooseDataDisk("env-r3", t4)
		switch c.want {
		case "data-r2":
			if err != nil || disk != "data-r2" {
				t.Errorf("%s: the data disk of env-r3 is %q (%v), want data-r2: the free disk used last, with no "+
					"wait for data-r1 on env-r1", c.name, disk, err)
			}
		case "data-r1":
			if err == nil || !isCreateWait(err.Error()) || !strings.Contains(err.Error(), "data disk data-r1") {
				t.Errorf("%s: the data disk of env-r3 is %q (%v), want a wait for data-r1, the disk used last",
					c.name, disk, err)
			}
		}
	}
}

func TestTheWaitForTheDiskOfAnEndedRunGivesTheFailedDeleteAndTheFreshStart(t *testing.T) {
	t1 := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	ended := t1.Add(time.Hour)
	s := testStore(t, t.TempDir()+"/d.sqlite3")
	endableDevRun(t, s, "r1", t1)(ended, errors.New("exit status 1: the zone is busy"))
	insertDevRun(t, s, devRun{id: "r2", person: ana.id, project: "42", branch: "main",
		state: dispatcherapi.StateQueued, created: ended})
	if _, err := s.db.Exec(`UPDATE runs SET reason = ? WHERE id = 'r2'`, reasonWaitingForVM); err != nil {
		t.Fatal(err)
	}
	const want = "waiting for the delete of env-r1, the VM of r1 that has the data disk data-r1; to start at once " +
		"on a new data disk, stop this dev environment and start one with --fresh; the delete failed, and the " +
		"Dispatcher tries it again each minute: exit status 1: the zone is busy"
	_, err := s.chooseDataDisk("env-r2", ended)
	if err == nil || err.Error() != want {
		t.Fatalf("the wait of env-r2 is %v, want %q", err, want)
	}
	if err := s.recordVMCommand(vmCommand{op: vmCreate, run: "r2", vm: "env-r2"}, err, ended); err != nil {
		t.Fatal(err)
	}
	if got := runState(t, s, "r2").Reason; got != vmWaitPrefix+" "+want {
		t.Errorf("the reason of r2 is %q, want %q", got, vmWaitPrefix+" "+want)
	}
	gone, err := s.endEnvironmentsWithNoVM(DefaultEnvironmentStartWait, ended.Add(DefaultEnvironmentStartWait))
	if err != nil {
		t.Fatal(err)
	}
	if len(gone) != 1 || !strings.Contains(gone[0].reason, "start one with --fresh") {
		t.Errorf("the dev environments that no VM joined are %+v, want r2 with the hint of --fresh", gone)
	}
}

// replacedThenStopped: env-ana-r1, the VM of r1 with data-r1, is lost and a new
// VM env-ana-r1-2 replaces it. Then r1 stops, the delete of env-ana-r1 fails, and
// the delete of env-ana-r1-2, which Google did not make, is done.
func replacedThenStopped(t *testing.T, s *store, at time.Time) time.Time {
	t.Helper()
	choose(t, s, "env-ana-r1", at)
	lostAndWaiting(t, s, at, at)
	if _, err := s.replaceVM("r1", DefaultEnvironmentReturnWait, at.Add(DefaultEnvironmentReturnWait)); err != nil {
		t.Fatal(err)
	}
	stopped := at.Add(DefaultEnvironmentReturnWait + time.Minute)
	if err := s.stopRun("7", "r1", ana, "stopped by "+ana.name, stopped); err != nil {
		t.Fatal(err)
	}
	if err := s.recordVMCommand(vmCommand{op: vmDelete, run: "r1", vm: "env-ana-r1", replaced: true},
		errors.New("the zone is busy"), stopped); err != nil {
		t.Fatal(err)
	}
	if err := s.recordVMCommand(vmCommand{op: vmDelete, run: "r1", vm: "env-ana-r1-2"}, nil, stopped); err != nil {
		t.Fatal(err)
	}
	return stopped
}

func TestADataDiskIsNotFreeWhileAVMThatIsNotDeletedHasIt(t *testing.T) {
	at := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	s := testStore(t, t.TempDir()+"/d.sqlite3")
	environmentRun(t, s, at, false)
	stopped := replacedThenStopped(t, s, at)
	insertDevRun(t, s, devRun{id: "r2", person: ana.id, project: "42", branch: "main",
		state: dispatcherapi.StateQueued, created: stopped})
	const wait = "waiting for the delete of env-ana-r1, the VM of r1 that has the data disk data-r1; " + freshStartHint +
		"; the delete failed, and the Dispatcher tries it again each minute: the zone is busy"
	if disk, err := s.chooseDataDisk("env-r2", stopped); err == nil || err.Error() != wait {
		t.Errorf("the data disk of env-r2 is %q (%v), want the wait %q: env-ana-r1 is not deleted", disk, err, wait)
	}
	if d := runWithDisk(t, s, "r1", stopped).DataDisk; d == nil || d.DeletesAt != nil {
		t.Errorf("the data disk of r1 is %+v, want data-r1 with no delete time", d)
	}
	if disks, err := s.disksToDelete(stopped.Add(DefaultEnvironmentDiskKeep)); err != nil || len(disks) != 0 {
		t.Errorf("the disks to delete after the keep time are %+v (%v), want none", disks, err)
	}

	deleted := stopped.Add(time.Hour)
	if err := s.recordVMCommand(vmCommand{op: vmDelete, run: "r1", vm: "env-ana-r1", replaced: true}, nil,
		deleted); err != nil {
		t.Fatal(err)
	}
	if d := runWithDisk(t, s, "r1", deleted).DataDisk; d == nil || d.DeletesAt == nil ||
		!d.DeletesAt.Equal(deleted.Add(DefaultEnvironmentDiskKeep)) || !d.Next {
		t.Errorf("after the delete of env-ana-r1, the data disk of r1 is %+v, want data-r1, free from the delete of "+
			"env-ana-r1, the next one", d)
	}
	if got := choose(t, s, "env-r2", deleted); got != "data-r1" {
		t.Errorf("after the delete of env-ana-r1, the data disk of env-r2 is %s, want data-r1", got)
	}
}

// waitingExecution gives a Run an Execution that waits for its VM, so that
// the Dispatcher does not dispatch the Run in a test of the VM loop.
func waitingExecution(t *testing.T, s *store, run, id string, at time.Time) {
	t.Helper()
	if _, err := s.db.Exec(`INSERT INTO executions (id, run_id, state, dispatched_at) VALUES (?, ?, ?, ?)`, id, run,
		dispatcherapi.ExecutionDispatched, at.UnixMicro()); err != nil {
		t.Fatal(err)
	}
}

func createErrorOf(t *testing.T, s *store, vm string) string {
	t.Helper()
	var e string
	if err := s.db.QueryRow(`SELECT create_error FROM vms WHERE name = ?`, vm).Scan(&e); err != nil {
		t.Fatal(err)
	}
	return e
}

func TestTheNextDevEnvironmentWaitsForTheFailedDeleteOfAVMThatHasTheDisk(t *testing.T) {
	w := newVMWorld(t, "echo create {vm} {data_disk} >>LOG",
		"case {vm} in env-ana-r1) test -e DIR/deletable || { echo delete-failed {vm} >>LOG; exit 1; };; esac; "+
			"echo delete {vm} >>LOG",
		func(s *store, at time.Time) {
			stopped := replacedThenStopped(t, s, at)
			insertDevRun(t, s, devRun{id: "r2", person: ana.id, project: "42", branch: "main",
				state: dispatcherapi.StateQueued, created: stopped})
			waitingExecution(t, s, "r2", "e9", stopped)
		})
	const wait = "waiting for the delete of env-ana-r1, the VM of r1 that has the data disk data-r1; " + freshStartHint +
		"; the delete failed, and the Dispatcher tries it again each minute: "
	within(t, "the wait of env-r2", func() bool { return strings.HasPrefix(createErrorOf(t, w.s, "env-r2"), wait) })
	if got := w.log(t, 1); slices.ContainsFunc(got, func(l string) bool { return strings.HasPrefix(l, "create ") }) {
		t.Errorf("the commands are %q, want no create while env-ana-r1 is not deleted", got)
	}
	if err := os.WriteFile(filepath.Join(w.dir, "deletable"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	within(t, "the create of env-r2", func() bool { return slices.Contains(w.log(t, 1), "create env-r2 data-r1") })
	got := w.log(t, 1)
	if i, j := slices.Index(got, "delete env-ana-r1"), slices.Index(got, "create env-r2 data-r1"); i < 0 || j < i {
		t.Errorf("the commands are %q, want the delete of env-ana-r1, then the create of env-r2 with data-r1", got)
	}
}

func TestADevEnvironmentStartedRightAfterAStopWaitsForTheDataDiskOfTheStoppedOne(t *testing.T) {
	w := newVMWorld(t, "echo create {vm} {data_disk} >>LOG", "echo delete {vm} >>LOG", func(s *store, at time.Time) {
		choose(t, s, "env-ana-r1", at)
		if _, err := s.startExecution("e1", at, defaultLimits, logsStart{}); err != nil {
			t.Fatal(err)
		}
		if err := s.recordVMCommand(vmCommand{op: vmCreate, run: "r1", vm: "env-ana-r1"}, nil, at); err != nil {
			t.Fatal(err)
		}
		if err := s.stopRun("7", "r1", ana, "stopped by "+ana.name, at); err != nil {
			t.Fatal(err)
		}
		insertDevRun(t, s, devRun{id: "r2", person: ana.id, project: "42", branch: "main",
			state: dispatcherapi.StateQueued, created: at.Add(time.Second)})
		waitingExecution(t, s, "r2", "e9", at.Add(time.Second))
	})
	const wait = "waiting for the end of r1, which has the data disk data-r1; " + freshStartHint
	within(t, "the wait of env-r2", func() bool { return createErrorOf(t, w.s, "env-r2") == wait })
	if err := w.s.endExecution("e1", dispatcherapi.ExecutionEnd{Reason: dispatcherapi.EndStopped}, w.now); err != nil {
		t.Fatal(err)
	}
	within(t, "the create of env-r2", func() bool {
		return slices.ContainsFunc(w.log(t, 1), func(l string) bool { return strings.HasPrefix(l, "create env-r2") })
	})
	if got := w.log(t, 1); !slices.Equal(got, []string{"stop w", "delete env-ana-r1", "create env-r2 data-r1"}) {
		t.Errorf("the commands are %q, want the delete of env-ana-r1, then the create of env-r2 with data-r1, the disk "+
			"of the stopped dev environment", got)
	}
}

func TestTheRunShowsTheDeleteOfItsDataDisk(t *testing.T) {
	at := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	deleted := at.Add(DefaultEnvironmentDiskKeep + time.Hour)
	s := testStore(t, t.TempDir()+"/d.sqlite3")
	environmentRun(t, s, at, false)
	choose(t, s, "env-ana-r1", at)
	if err := s.recordVMCommand(vmCommand{op: vmCreate, run: "r1", vm: "env-ana-r1"}, nil, at); err != nil {
		t.Fatal(err)
	}
	if err := s.stopRun("7", "r1", ana, "stopped by "+ana.name, at); err != nil {
		t.Fatal(err)
	}
	if err := s.recordVMCommand(vmCommand{op: vmDelete, run: "r1", vm: "env-ana-r1"}, nil, at); err != nil {
		t.Fatal(err)
	}
	if err := s.recordDiskDelete(vmCommand{op: diskDelete, run: "r1", disk: "data-r1"}, nil, deleted); err != nil {
		t.Fatal(err)
	}
	if d := runWithDisk(t, s, "r1", deleted).DataDisk; d == nil || d.DeletedAt == nil || !d.DeletedAt.Equal(deleted) ||
		d.DeletesAt != nil {
		t.Errorf("the data disk of r1 is %+v, want data-r1 with its delete time and no deletes_at", d)
	}
}

func TestASecondNewDataDiskOfARunHasTheSuffix2(t *testing.T) {
	at := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	s := testStore(t, t.TempDir()+"/d.sqlite3")
	environmentRun(t, s, at, false)
	choose(t, s, "env-ana-r1", at)
	if _, err := s.db.Exec(`INSERT INTO vms (name, run_id, machine_kind) VALUES ('env-ana-r1-2', 'r1', 'dev-us-east1')`); err != nil {
		t.Fatal(err)
	}
	if got := choose(t, s, "env-ana-r1-2", at); got != "data-r1-2" {
		t.Errorf("the second new data disk of r1 is %s, want data-r1-2", got)
	}
}

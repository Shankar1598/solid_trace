package dispatcher

import (
	"context"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
	"github.com/solidtrace/factory/internal/recorder"
)

func TestTheVMOfADevEnvironmentIsAValidInstanceName(t *testing.T) {
	for runID, want := range map[string]string{
		"abcdefgh234567qr":             "env-abcdefgh234567qr",
		"ABCD_efgh.2":                  "env-abcd-efgh-2",
		strings.Repeat("a", 70):        "env-" + strings.Repeat("a", 59),
		strings.Repeat("a", 58) + "_b": "env-" + strings.Repeat("a", 58),
	} {
		got := environmentVM("", runID)
		if got != want {
			t.Errorf("the VM of the Run %q is %q, want %q", runID, got, want)
		}
		if len(got) > 63 || !shellSafe.MatchString(got) {
			t.Errorf("the VM %q is not a valid instance name", got)
		}
	}
	s := testStore(t, t.TempDir()+"/d.sqlite3")
	environmentRun(t, s, time.Date(2026, 11, 14, 9, 0, 0, 0, time.UTC), false)
	if c, err := s.runCheckout("r1"); err != nil || c.vm != "env-ana-r1" {
		t.Errorf("the dev environment's Execution goes to the node %q (%v), want env-ana-r1", c.vm, err)
	}
}

func TestTheVMOfADevEnvironmentHasTheFirstNameOfItsStarter(t *testing.T) {
	const id = "abcdefgh234567qr"
	for _, c := range []struct {
		name, email, runID, want string
	}{
		{"Alice Smith", "asmith@example.com", id, "env-alice-" + id},
		{"José", "jose@example.com", id, "env-jos-" + id},
		{"  Ana\tLima", "ana@example.com", id, "env-ana-" + id},
		{"Bartholomew Jones", "bj@example.com", id, "env-bartholo-" + id},
		{"Christophe Martin", "cm@example.com", id, "env-christop-" + id},
		{"Иван Петров", "Ivan.Petrov+dev@example.com", id, "env-ivanpetr-" + id},
		{"Иван", "иван@example.com", id, "env-" + id},
		{"", "", id, "env-" + id},
		{"Alice", "alice@example.com", strings.Repeat("a", 70), "env-alice-" + strings.Repeat("a", 53)},
	} {
		run := storedRun{Run: dispatcherapi.Run{ID: c.runID}}
		run.asEnvironment(MachineKind{Name: "dev-us-east1", Purpose: PurposeEnvironment},
			person{id: "1", name: c.name, email: c.email}, false)
		if run.vm != c.want {
			t.Errorf("the VM of %q <%s> is %q, want %q", c.name, c.email, run.vm, c.want)
		}
		if len(run.vm) > 63 || !shellSafe.MatchString(run.vm) {
			t.Errorf("the VM %q is not a valid instance name", run.vm)
		}
	}
}

func TestTheLongestVMNameIsAValidHerdrMachineName(t *testing.T) {
	const id = "abcdefgh234567qr"
	run := storedRun{Run: dispatcherapi.Run{ID: id}}
	run.asEnvironment(MachineKind{Name: "dev-us-east1", Purpose: PurposeEnvironment},
		person{id: "1", name: "Maximiliano Christophersen", email: "max@example.com"}, false)
	vm := replacementVM(run.vm, id, 99)
	if vm != "env-maximili-"+id+"-99" || len(vm) > 32 {
		t.Errorf("the 99th VM is %q (%d characters), want env-maximili-%s-99, at most 32 characters, as hc takes",
			vm, len(vm), id)
	}
}

func TestTheVMCommandsBringEachVMToWhatItsRunNeeds(t *testing.T) {
	vms := []runVM{
		{run: "queued", vm: "env-queued", machineKind: "dev"},
		{run: "made", vm: "env-made", machineKind: "dev", created: true},
		{run: "create-failed", vm: "env-create-failed", machineKind: "dev", createError: "no capacity"},
		{run: "ended", vm: "env-ended", machineKind: "dev", ended: true, created: true},
		{run: "ended-before-create", vm: "env-ended-before-create", machineKind: "dev", ended: true, createError: "x"},
		{run: "delete-failed", vm: "env-delete-failed", machineKind: "dev", ended: true, created: true, deleteError: "x"},
		{run: "replaced", vm: "env-replaced", machineKind: "dev", created: true, replaced: true},
		{run: "replaced", vm: "env-replaced-2", machineKind: "dev"},
	}
	cmd := func(op vmOp, run string, failed bool) vmCommand {
		return vmCommand{op: op, run: run, vm: "env-" + run, machineKind: "dev", failed: failed}
	}
	replacedDelete := vmCommand{op: vmDelete, run: "replaced", vm: "env-replaced", machineKind: "dev", replaced: true}
	newCreate := vmCommand{op: vmCreate, run: "replaced", vm: "env-replaced-2", machineKind: "dev"}
	want := []vmCommand{cmd(vmCreate, "queued", false), cmd(vmDelete, "ended", false),
		cmd(vmDelete, "ended-before-create", false), replacedDelete, newCreate}
	if got := vmCommands(vms, false); !reflect.DeepEqual(got, want) {
		t.Errorf("at a wake: %+v, want %+v", got, want)
	}
	want = []vmCommand{cmd(vmCreate, "queued", false), cmd(vmCreate, "create-failed", true),
		cmd(vmDelete, "ended", false), cmd(vmDelete, "ended-before-create", false),
		cmd(vmDelete, "delete-failed", true), replacedDelete, newCreate}
	if got := vmCommands(vms, true); !reflect.DeepEqual(got, want) {
		t.Errorf("at a retry: %+v, want %+v", got, want)
	}

	create := Config{EnvironmentCreate: "vm create {vm} --kind={kind} {vm} {data_disk}"}
	line, err := create.environmentCommand(vmCommand{op: vmCreate, vm: "env-queued", machineKind: "dev",
		dataDisk: "data-queued"})
	if err != nil || line != "vm create env-queued --kind=dev env-queued data-queued" {
		t.Errorf("the create command is %q (%v), want the VM, the kind and the data disk", line, err)
	}
	for _, disk := range []string{"", "data-x;reboot"} {
		if _, err := create.environmentCommand(vmCommand{op: vmCreate, vm: "env-queued", machineKind: "dev",
			dataDisk: disk}); err == nil || !strings.Contains(err.Error(), "the data disk") {
			t.Errorf("a create with the data disk %q: %v, want an error that names the data disk", disk, err)
		}
	}
	diskRemove := Config{EnvironmentDiskDelete: "disk rm {disk} {kind} {vm}"}
	line, err = diskRemove.environmentCommand(vmCommand{op: diskDelete, disk: "env-old", machineKind: "dev"})
	if err != nil || line != "disk rm env-old dev {vm}" {
		t.Errorf("the disk delete command is %q (%v)", line, err)
	}
	if _, err := diskRemove.environmentCommand(vmCommand{op: diskDelete, disk: "env-old;reboot",
		machineKind: "dev"}); err == nil || !strings.Contains(err.Error(), "the disk") {
		t.Errorf("a disk delete of a disk name that sh does not read as itself: %v, want an error that names the disk",
			err)
	}
	remove := Config{EnvironmentDelete: "rm {vm}"}
	if _, err := remove.environmentCommand(vmCommand{op: vmDelete, vm: "env-x; rm -rf /",
		machineKind: "dev"}); err == nil || !strings.Contains(err.Error(), "the VM") {
		t.Errorf("a VM name that sh does not read as itself: %v, want an error that names the VM", err)
	}
}

func TestTheVMOfADevEnvironmentIsDeletedAtEachEnd(t *testing.T) {
	code := 1
	at := time.Date(2026, 11, 14, 9, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		name    string
		started bool
		end     func(*store) error
	}{
		{"a stop", true, func(s *store) error {
			if err := s.stopRun("7", "r1", ana, "stopped by "+ana.name, at); err != nil {
				return err
			}
			if vmOf(t, s).ended {
				t.Error("the VM is to delete before the wrapper's end")
			}
			return s.endExecution("e1", dispatcherapi.ExecutionEnd{Reason: dispatcherapi.EndStopped}, at)
		}},
		{"a stop before the wrapper started", false, func(s *store) error {
			return s.stopRun("7", "r1", ana, "stopped by "+ana.name, at)
		}},
		{"the limit's end", true, func(s *store) error {
			return s.endExecution("e1", dispatcherapi.ExecutionEnd{Reason: dispatcherapi.EndTimeout}, at)
		}},
		{"a wrapper that exited", true, func(s *store) error {
			_, err := s.failExecution("e1", "the wrapper exited with code 1", &code, at)
			return err
		}},
		{"a failed start", false, func(s *store) error {
			_, err := s.failExecution("e1", "the Runner could not start the Execution", nil, at)
			return err
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := testStore(t, t.TempDir()+"/d.sqlite3")
			environmentRun(t, s, at, c.started)
			if got := vmCommands([]runVM{vmOf(t, s)}, false); len(got) != 1 || got[0].op != vmCreate {
				t.Fatalf("the queued dev environment's commands are %+v, want a create", got)
			}
			if err := c.end(s); err != nil {
				t.Fatal(err)
			}
			want := []vmCommand{{op: vmDelete, run: "r1", vm: "env-ana-r1", machineKind: "dev-us-east1"}}
			if got := vmCommands([]runVM{vmOf(t, s)}, false); !reflect.DeepEqual(got, want) {
				t.Errorf("the ended dev environment's commands are %+v, want %+v", got, want)
			}
			if err := s.recordVMCommand(want[0], nil, at); err != nil {
				t.Fatal(err)
			}
			if vms, err := s.runVMs(); err != nil || len(vms) != 0 {
				t.Errorf("after the delete, the VMs are %+v (%v), want none", vms, err)
			}
		})
	}
}

func vmOf(t *testing.T, s *store) runVM {
	t.Helper()
	vms, err := s.runVMs()
	if err != nil || len(vms) != 1 || vms[0].run != "r1" {
		t.Fatalf("the VMs are %+v (%v), want the VM of r1", vms, err)
	}
	return vms[0]
}

type vmWorld struct {
	d          *Dispatcher
	s          *store
	dir        string
	now        time.Time
	solidTrace *recorder.Recorder
}

type stopLogRunner struct {
	jwtRunner
	mu  sync.Mutex
	log string
}

func (r *stopLogRunner) Stop(_ context.Context, workload string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	f, err := os.OpenFile(r.log, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.WriteString("stop " + workload + "\n")
	return err
}

func newVMWorld(t *testing.T, create, remove string, prepare func(*store, time.Time)) *vmWorld {
	t.Helper()
	return newVMWorldOf(t, []MachineKind{{Name: "standard", MemoryMB: 1024},
		{Name: "dev-us-east1", MemoryMB: 1024, Purpose: PurposeEnvironment, Max: 15}}, create, remove, prepare)
}

func newVMWorldOf(t *testing.T, kinds []MachineKind, create, remove string, prepare func(*store, time.Time),
	configure ...func(*Config)) *vmWorld {
	t.Helper()
	w := &vmWorld{dir: t.TempDir(), now: time.Date(2026, 11, 14, 9, 0, 0, 0, time.UTC)}
	solidTrace := recorder.New(adminCallerToken)
	t.Cleanup(solidTrace.Close)
	w.solidTrace = solidTrace
	solidTrace.Token(adminCallerToken, recorder.Answer{Sub: "1", Scope: "run_events:write",
		Organizations: []recorder.Organization{{ID: 7, Slug: "example", Name: "Example", Role: "admin"}}})
	solidTrace.Token(anaToken, recorder.Answer{Sub: ana.id, Username: ana.name, Scope: "factory",
		Organizations: []recorder.Organization{{ID: 7, Slug: "example", Name: "Example", Role: "member"}}})
	path := filepath.Join(w.dir, "dispatcher.sqlite3")
	key, _ := base64.StdEncoding.DecodeString(testEncryptionKey)
	s, err := openStore(path, key)
	if err != nil {
		t.Fatal(err)
	}
	environmentRun(t, s, w.now, false)
	if err := s.setWorkload("e1", "w"); err != nil {
		t.Fatal(err)
	}
	if prepare != nil {
		prepare(s, w.now)
	}
	s.close()
	_, srv := newTestJWKS(t)
	replace := strings.NewReplacer("LOG", filepath.Join(w.dir, "log"), "DIR", w.dir)
	config := Config{SolidTraceURL: solidTrace.URL(), SolidTraceToken: adminCallerToken, Database: path,
		EncryptionKey: testEncryptionKey, MachineKinds: kinds,
		EnvironmentCreate: replace.Replace(create), EnvironmentDelete: replace.Replace(remove),
		EnvironmentDiskDelete: replace.Replace("echo disk-delete {disk} {kind} >>LOG; test -e DIR/disk-deletable")}
	for _, c := range configure {
		c(&config)
	}
	d, err := Open(config,
		Options{Now: func() time.Time { return w.now },
			Runner:       &stopLogRunner{jwtRunner: jwtRunner{jwks: srv.URL}, log: filepath.Join(w.dir, "log")},
			VMRetryEvery: 50 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	w.d, w.s = d, d.store
	return w
}

func within(t *testing.T, what string, done func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !done(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("no %s after 5 s", what)
		}
	}
}

func (w *vmWorld) log(t *testing.T, n int) []string {
	t.Helper()
	var lines []string
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		data, _ := os.ReadFile(filepath.Join(w.dir, "log"))
		lines = strings.Split(strings.TrimSpace(string(data)), "\n")
		if len(data) > 0 && len(lines) >= n {
			return lines
		}
		if time.Now().After(deadline) {
			t.Fatalf("the commands wrote %q, want %d lines", data, n)
		}
	}
}

func TestTheDispatcherMakesTheVMOfADevEnvironmentAndDeletesItAtTheEnd(t *testing.T) {
	w := newVMWorld(t, "echo create {vm} {kind} {data_disk} >>LOG", "echo delete {vm} {kind} >>LOG", nil)
	if got := w.log(t, 1); got[0] != "create env-ana-r1 dev-us-east1 data-r1" {
		t.Fatalf("the commands are %q, want the create of env-ana-r1", got)
	}
	within(t, "the record of the create", func() bool { v := vmOf(t, w.s); return v.created && v.createError == "" })
	if err := w.s.stopRun("7", "r1", ana, "stopped by "+ana.name, w.now); err != nil {
		t.Fatal(err)
	}
	if got := w.log(t, 3); got[1] != "stop w" || got[2] != "delete env-ana-r1 dev-us-east1" {
		t.Fatalf("the commands are %q, want the stop of the workload w, then the delete of env-ana-r1", got)
	}
	within(t, "the time of the VM's delete", func() bool {
		return count(t, w.s, `SELECT count(*) FROM vms WHERE name = 'env-ana-r1' AND deleted_at IS NOT NULL`) == 1
	})
	time.Sleep(200 * time.Millisecond)
	if got := w.log(t, 3); len(got) != 3 {
		t.Errorf("the commands are %q: a VM that is deleted gets no more command", got)
	}
}

func TestAFailedCreateIsTriedAgain(t *testing.T) {
	w := newVMWorld(t, "echo try {data_disk} >>LOG; test -e DIR/capacity || { echo no capacity in the zone; exit 1; }",
		"true", nil)
	w.log(t, 3)
	v := vmOf(t, w.s)
	if v.created || !strings.Contains(v.createError, "no capacity in the zone") {
		t.Errorf("the Run's VM is %+v, want the create's error", v)
	}
	warnings := w.vmWarnings(t, 1)
	if len(warnings) != 1 || warnings[0]["factory.run"] != "r1" || warnings[0]["factory.vm"] != "env-ana-r1" ||
		warnings[0]["factory.machine_kind"] != "dev-us-east1" {
		t.Errorf("the warning Logs after 3 failures are %v, want one, with the Run r1 and the VM env-ana-r1", warnings)
	}
	if err := os.WriteFile(filepath.Join(w.dir, "capacity"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(5 * time.Second); !vmOf(t, w.s).created; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the create was not tried again")
		}
	}
	if v := vmOf(t, w.s); v.createError != "" {
		t.Errorf("the Run keeps the error %q after the create", v.createError)
	}
}

func TestAFailedCreateShowsNoCommandLine(t *testing.T) {
	const secret = "marker-secret-7f3a"
	w := newVMWorld(t, "TOKEN="+secret+" DISK={data_disk}; echo no capacity in the zone; exit 3", "true", nil)
	warnings := w.vmWarnings(t, 1)
	v := vmOf(t, w.s)
	var reason string
	if err := w.s.db.QueryRow(`SELECT reason FROM runs WHERE id = 'r1'`).Scan(&reason); err != nil {
		t.Fatal(err)
	}
	if v.createError != "no capacity in the zone" {
		t.Errorf("the VM's create error is %q, want the output with no exit status", v.createError)
	}
	if want := vmCreateFailed + "no capacity in the zone"; reason != want {
		t.Errorf("the Run's reason is %q, want %q", reason, want)
	}
	if len(warnings) != 1 || warnings[0]["error"] != "no capacity in the zone" {
		t.Errorf("the warning Logs are %v, want one with the output", warnings)
	}
	for _, text := range []string{v.createError, reason, fmt.Sprint(warnings),
		reasonNoVMJoined(time.Minute, v.createError, "")} {
		if strings.Contains(text, secret) || strings.Contains(text, "TOKEN=") {
			t.Errorf("%q has the command line", text)
		}
	}
}

func TestACommandWithNoOutputKeepsItsExitStatusAndAKilledCommandKeepsItsSignal(t *testing.T) {
	for _, c := range []struct{ create, want string }{
		{"exit 1", "exit status 1"},
		{"echo partial; kill -9 $$", "signal: killed: partial"},
	} {
		w := newVMWorld(t, ": {data_disk}; "+c.create, "true", nil)
		within(t, "the create error of "+c.create, func() bool { return vmOf(t, w.s).createError != "" })
		if got := vmOf(t, w.s).createError; got != c.want {
			t.Errorf("%s: the create error is %q, want %q", c.create, got, c.want)
		}
	}
}

func TestACreateThatWaitsForSpotCapacityDoesNotSayThatItFailed(t *testing.T) {
	const wait = "waiting for Spot capacity in us-east1-b: the data disk data-r1 is in that zone"
	w := newVMWorld(t, ": {data_disk}; echo '"+wait+"' >&2; exit 1", "true", nil)
	within(t, "the reason of the wait", func() bool {
		var reason string
		if err := w.s.db.QueryRow(`SELECT reason FROM runs WHERE id = 'r1'`).Scan(&reason); err != nil {
			t.Fatal(err)
		}
		return reason == "waiting for a VM: "+wait
	})
	if warnings := w.vmWarnings(t, 0); len(warnings) != 0 {
		t.Errorf("the wait wrote the warning Logs %v, want none", warnings)
	}
	if got, want := reasonNoVMJoined(time.Minute, vmOf(t, w.s).createError, ""), "; the create of its VM was "+wait; !strings.HasSuffix(got, want) {
		t.Errorf("the reason of the end with no VM is %q, want it to end with %q", got, want)
	}
}

func TestTheDeleteOfAnEndedDevEnvironmentRunsAfterARestart(t *testing.T) {
	w := newVMWorld(t, "echo create {data_disk} >>LOG", "echo delete {vm} >>LOG; test -e DIR/deletable",
		func(s *store, at time.Time) {
			if err := s.recordVMCommand(vmCommand{op: vmCreate, run: "r1", vm: "env-ana-r1"}, nil, at); err != nil {
				t.Fatal(err)
			}
			if err := s.stopRun("7", "r1", ana, "stopped by "+ana.name, at); err != nil {
				t.Fatal(err)
			}
		})
	got := w.log(t, 4)
	if want := []string{"stop w", "delete env-ana-r1", "stop w", "delete env-ana-r1"}; !reflect.DeepEqual(got[:4], want) {
		t.Errorf("the commands are %q, want %q: the delete of env-ana-r1, again after it failed", got, want)
	}
	if err := os.WriteFile(filepath.Join(w.dir, "deletable"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if vms, _ := w.s.runVMs(); len(vms) == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the delete was not tried again")
		}
	}
}

func TestTheVMWaitWarningIsForEachExecutionThatTheRunnerDispatched(t *testing.T) {
	at := time.Date(2026, 11, 14, 9, 0, 0, 0, time.UTC)
	s := testStore(t, t.TempDir()+"/d.sqlite3")
	environmentRun(t, s, at, false)
	if _, err := s.db.Exec(`INSERT INTO executions (id, run_id, state, dispatched_at, form, after_execution)
		VALUES ('e2', 'r1', ?, ?, ?, 'e1')`, dispatcherapi.ExecutionDispatched, at.UnixMicro(),
		dispatcherapi.FormInteractive); err != nil {
		t.Fatal(err)
	}
	waits, err := s.longVMWaits(at)
	if want := []vmWait{{run: "r1", execution: "e1"}}; err != nil || !reflect.DeepEqual(waits, want) {
		t.Errorf("the Executions that wait for a VM are %+v (%v), want %+v", waits, err, want)
	}
}

func (w *vmWorld) vmWarnings(t *testing.T, n int) []map[string]any {
	t.Helper()
	found := func() []map[string]any {
		var warnings []map[string]any
		for _, ev := range w.solidTrace.RunEvents() {
			if message, _ := ev["message"].(string); ev["level"] == "warn" &&
				strings.Contains(message, "command of a dev environment's VM failed") {
				warnings = append(warnings, ev)
			}
		}
		return warnings
	}
	for deadline := time.Now().Add(5 * time.Second); len(found()) < n && time.Now().Before(deadline); {
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(200 * time.Millisecond)
	return found()
}

func TestTheVMLoopRunsOneCommandAtATimeForEachVM(t *testing.T) {
	w := newVMWorld(t, "DISK={data_disk}; echo start >>LOG; while [ ! -e DIR/go ]; do sleep 0.02; done; "+
		"echo end >>LOG", "true", nil)
	w.log(t, 1)
	for range 20 {
		w.s.wakeVMs()
		time.Sleep(10 * time.Millisecond)
	}
	if got := w.log(t, 1); len(got) != 1 {
		t.Fatalf("the commands are %q while the create runs, want one create", got)
	}
	if err := os.WriteFile(filepath.Join(w.dir, "go"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(5 * time.Second); !vmOf(t, w.s).created; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the create did not end")
		}
	}
	if got := w.log(t, 2); !reflect.DeepEqual(got, []string{"start", "end"}) {
		t.Errorf("the commands are %q, want one create", got)
	}
}

func TestACommandThatTheDispatchersCloseKillsKeepsNoError(t *testing.T) {
	w := newVMWorld(t, "DISK={data_disk}; echo start >>LOG; exec sleep 30", "true", nil)
	w.log(t, 1)
	if err := w.d.Close(); err != nil {
		t.Fatal(err)
	}
	key, _ := base64.StdEncoding.DecodeString(testEncryptionKey)
	s, err := openStore(filepath.Join(w.dir, "dispatcher.sqlite3"), key)
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	if v := vmOf(t, s); v.created || v.createError != "" {
		t.Errorf("after the Close, the Run's VM is %+v, want no create and no error", v)
	}
	if warnings := w.vmWarnings(t, 0); len(warnings) != 0 {
		t.Errorf("the killed create wrote the warning Logs %v", warnings)
	}
}

type deadlineRunner struct {
	jwtRunner
	deadline time.Time
	ok       bool
}

func (r *deadlineRunner) Stop(ctx context.Context, _ string) error {
	r.deadline, r.ok = ctx.Deadline()
	return nil
}

func TestTheStopOfADevEnvironmentsWorkloadHasALimit(t *testing.T) {
	r := &deadlineRunner{}
	d := &Dispatcher{runner: r}
	before := time.Now()
	if err := d.stopWorkload(context.Background(), "w"); err != nil {
		t.Fatal(err)
	}
	if !r.ok || r.deadline.Before(before) || r.deadline.After(time.Now().Add(runnerStopWait)) {
		t.Errorf("the Stop's deadline is %v (%v), want at most %s from now", r.deadline, r.ok, runnerStopWait)
	}
}

func TestTheVMOfAnEndedDevEnvironmentIsDeletedWhenNoEnvironmentKindIsLeft(t *testing.T) {
	w := newVMWorldOf(t, []MachineKind{{Name: "standard", MemoryMB: 1024}}, "",
		"echo delete {vm} >>LOG", func(s *store, at time.Time) {
			if err := s.recordVMCommand(vmCommand{op: vmCreate, run: "r1", vm: "env-ana-r1"}, nil, at); err != nil {
				t.Fatal(err)
			}
			if err := s.stopRun("7", "r1", ana, "stopped by "+ana.name, at); err != nil {
				t.Fatal(err)
			}
		})
	if got, want := w.log(t, 2), []string{"stop w", "delete env-ana-r1"}; !reflect.DeepEqual(got, want) {
		t.Errorf("the commands are %q, want %q", got, want)
	}
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if vms, _ := w.s.runVMs(); len(vms) == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the VM of the ended dev environment is not deleted")
		}
	}
}

func TestAFreeDataDiskIsDeletedWhenNoEnvironmentKindAndNoVMIsLeft(t *testing.T) {
	w := newVMWorldOf(t, []MachineKind{{Name: "standard", MemoryMB: 1024}}, "", "true", func(s *store, at time.Time) {
		if _, err := s.db.Exec(`UPDATE runs SET state = 'stopped' WHERE id = 'r1'`); err != nil {
			t.Fatal(err)
		}
		if _, err := s.db.Exec(`UPDATE vms SET created_at = 1, deleted_at = 2, data_disk = 'data-r1'
			WHERE name = 'env-r1'`); err != nil {
			t.Fatal(err)
		}
		insertDataDisk(t, s, dataDiskRow{name: "data-r1", run: "r1", person: ana.id, project: "42", branch: "main",
			kind: "dev-us-east1", lastUsed: at.Add(-DefaultEnvironmentDiskKeep - time.Hour)})
	})
	if err := os.WriteFile(filepath.Join(w.dir, "disk-deletable"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	diskDeleted(t, w.s, "data-r1")
}

func TestAVMCommandWithNoTemplateIsAnError(t *testing.T) {
	c := Config{EnvironmentCreate: "make {vm}"}
	vm := vmCommand{vm: "env-r1", machineKind: "dev-us-east1", dataDisk: "data-r1"}
	vm.op = vmDelete
	if _, err := c.environmentCommand(vm); err == nil || !strings.Contains(err.Error(), EnvEnvironmentDelete) {
		t.Errorf("a delete with no template: %v, want an error that names %s", err, EnvEnvironmentDelete)
	}
	vm.op = vmCreate
	if line, err := c.environmentCommand(vm); err != nil || line != "make env-r1" {
		t.Errorf("a create: %q, %v", line, err)
	}
}

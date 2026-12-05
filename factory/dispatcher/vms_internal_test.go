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
		"abcdefgh234567qr":      "env-abcdefgh234567qr",
		"ABCD_efgh.2":           "env-abcd-efgh-2",
		strings.Repeat("a", 70): "env-" + strings.Repeat("a", 59),
		// No - at the end, also after the cut.
		strings.Repeat("a", 58) + "_b": "env-" + strings.Repeat("a", 58),
	} {
		got := environmentVM(runID)
		if got != want {
			t.Errorf("the VM of the Run %q is %q, want %q", runID, got, want)
		}
		if len(got) > 63 || !shellSafe.MatchString(got) {
			t.Errorf("the VM %q is not a valid instance name", got)
		}
	}
	// The Run's Execution goes to the node of the same name.
	s := testStore(t, t.TempDir()+"/d.sqlite3")
	environmentRun(t, s, time.Date(2026, 11, 14, 9, 0, 0, 0, time.UTC), false)
	if c, err := s.runCheckout("r1"); err != nil || c.vm != "env-r1" {
		t.Errorf("the dev environment's Execution goes to the node %q (%v), want env-r1", c.vm, err)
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
		// A Run whose VM a new VM replaced: the old VM goes, the new one
		// comes.
		{run: "replaced", vm: "env-replaced", machineKind: "dev", created: true, replaced: true},
		{run: "replaced", vm: "env-replaced-2", machineKind: "dev"},
	}
	cmd := func(op vmOp, run string, failed bool) vmCommand {
		return vmCommand{op: op, run: run, vm: "env-" + run, machineKind: "dev", failed: failed}
	}
	replacedDelete := vmCommand{op: vmDelete, run: "replaced", vm: "env-replaced", machineKind: "dev", replaced: true}
	newCreate := vmCommand{op: vmCreate, run: "replaced", vm: "env-replaced-2", machineKind: "dev"}
	// A wake runs only the commands that did not fail.
	want := []vmCommand{cmd(vmCreate, "queued", false), cmd(vmDelete, "ended", false),
		cmd(vmDelete, "ended-before-create", false), replacedDelete, newCreate}
	if got := vmCommands(vms, false); !reflect.DeepEqual(got, want) {
		t.Errorf("at a wake: %+v, want %+v", got, want)
	}
	// A retry pass runs the failed ones again too.
	want = []vmCommand{cmd(vmCreate, "queued", false), cmd(vmCreate, "create-failed", true),
		cmd(vmDelete, "ended", false), cmd(vmDelete, "ended-before-create", false),
		cmd(vmDelete, "delete-failed", true), replacedDelete, newCreate}
	if got := vmCommands(vms, true); !reflect.DeepEqual(got, want) {
		t.Errorf("at a retry: %+v, want %+v", got, want)
	}

	create := Config{EnvironmentCreate: "vm create {vm} --kind={kind} {vm} {previous_disk}"}
	line, err := create.environmentCommand(vmCommand{op: vmCreate, vm: "env-queued", machineKind: "dev"}, "")
	if err != nil || line != "vm create env-queued --kind=dev env-queued " {
		t.Errorf("the create command is %q (%v)", line, err)
	}
	line, err = create.environmentCommand(vmCommand{op: vmCreate, vm: "env-queued", machineKind: "dev"}, "env-old")
	if err != nil || line != "vm create env-queued --kind=dev env-queued env-old" {
		t.Errorf("the create command with a kept disk is %q (%v)", line, err)
	}
	diskRemove := Config{EnvironmentDiskDelete: "disk rm {disk} {kind} {vm}"}
	line, err = diskRemove.environmentCommand(vmCommand{op: diskDelete, disk: "env-old", machineKind: "dev"}, "")
	if err != nil || line != "disk rm env-old dev {vm}" {
		t.Errorf("the disk delete command is %q (%v)", line, err)
	}
	if _, err := diskRemove.environmentCommand(vmCommand{op: diskDelete, disk: "env-old;reboot", machineKind: "dev"},
		""); err == nil || !strings.Contains(err.Error(), "the disk") {
		t.Errorf("a disk delete of a disk name that sh does not read as itself: %v, want an error that names the disk",
			err)
	}
	remove := Config{EnvironmentDelete: "rm {vm}"}
	if _, err := remove.environmentCommand(vmCommand{op: vmDelete, vm: "env-x; rm -rf /", machineKind: "dev"},
		""); err == nil || !strings.Contains(err.Error(), "the VM") {
		t.Errorf("a VM name that sh does not read as itself: %v, want an error that names the VM", err)
	}
	if _, err := create.environmentCommand(vmCommand{op: vmCreate, vm: "env-x", machineKind: "dev"},
		"env-old;reboot"); err == nil {
		t.Error("a disk name that sh does not read as itself is in a command")
	}
}

// The VM of a dev environment needs its delete at each end of the Run,
// only after the Run's Execution ended: the wrapper's end saves the work
// on the VM.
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
			// The stop command is with the wrapper, which saves the work:
			// the VM stays.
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
			want := []vmCommand{{op: vmDelete, run: "r1", vm: "env-r1", machineKind: "dev-us-east1"}}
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

// vmOf is the VM of the dev environment r1.
func vmOf(t *testing.T, s *store) runVM {
	t.Helper()
	vms, err := s.runVMs()
	if err != nil || len(vms) != 1 || vms[0].run != "r1" {
		t.Fatalf("the VMs are %+v (%v), want the VM of r1", vms, err)
	}
	return vms[0]
}

// vmWorld is a Dispatcher with the environment kind dev-us-east1,
// whose commands write to log, and the dev environment r1 of Ana as
// environmentRun makes it (its Execution e1 of the workload w
// dispatched), after prepare. Its Runner writes "stop <workload>" to log
// at each Stop.
type vmWorld struct {
	d          *Dispatcher
	s          *store
	dir        string
	now        time.Time
	solidTrace *recorder.Recorder
}

// stopLogRunner is a jwtRunner that writes each Stop to a file.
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

// newVMWorldOf is newVMWorld with the machine kinds kinds. Each function
// of configure changes the Dispatcher's Config before Open.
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
		// A disk delete fails until DIR/disk-deletable is there.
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

// within waits up to 5 s for done, and fails with what after that.
func within(t *testing.T, what string, done func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !done(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("no %s after 5 s", what)
		}
	}
}

// log is what the commands wrote, once it has n lines, or fails after
// 5 s.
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
	w := newVMWorld(t, "echo create {vm} {kind} >>LOG", "echo delete {vm} {kind} >>LOG", nil)
	if got := w.log(t, 1); got[0] != "create env-r1 dev-us-east1" {
		t.Fatalf("the commands are %q, want the create of env-r1", got)
	}
	// A command writes its line before it exits, and the Dispatcher
	// records the exit after that.
	within(t, "the record of the create", func() bool { v := vmOf(t, w.s); return v.created && v.createError == "" })
	// Ana stops the Run before its wrapper started: the Execution ends at
	// once, and the VM goes. The Run's workload stops first: a job that
	// waits for the VM's node would wait for ever.
	if err := w.s.stopRun("7", "r1", ana, "stopped by "+ana.name, w.now); err != nil {
		t.Fatal(err)
	}
	if got := w.log(t, 3); got[1] != "stop w" || got[2] != "delete env-r1 dev-us-east1" {
		t.Fatalf("the commands are %q, want the stop of the workload w, then the delete of env-r1", got)
	}
	within(t, "the time of the VM's delete", func() bool {
		return count(t, w.s, `SELECT count(*) FROM vms WHERE name = 'env-r1' AND deleted_at IS NOT NULL`) == 1
	})
	time.Sleep(200 * time.Millisecond)
	if got := w.log(t, 3); len(got) != 3 {
		t.Errorf("the commands are %q: a VM that is deleted gets no more command", got)
	}
}

// A create that fails is tried again at each retry pass, with its error
// on the Run, until it exits 0. Only its first failure writes a warning
// Log.
func TestAFailedCreateIsTriedAgain(t *testing.T) {
	w := newVMWorld(t, "echo try >>LOG; test -e DIR/capacity || { echo no capacity in the zone; exit 1; }",
		"true", nil)
	w.log(t, 3)
	v := vmOf(t, w.s)
	if v.created || !strings.Contains(v.createError, "no capacity in the zone") {
		t.Errorf("the Run's VM is %+v, want the create's error", v)
	}
	warnings := w.vmWarnings(t, 1)
	if len(warnings) != 1 || warnings[0]["factory.run"] != "r1" || warnings[0]["factory.vm"] != "env-r1" ||
		warnings[0]["factory.machine_kind"] != "dev-us-east1" {
		t.Errorf("the warning Logs after 3 failures are %v, want one, with the Run r1 and the VM env-r1", warnings)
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

// The error of a failed create is the exit status and the command's
// output: the Run's reason and the warning Log, which each member sees,
// never have the operator's command line, which can have a secret.
func TestAFailedCreateShowsNoCommandLine(t *testing.T) {
	const secret = "marker-secret-7f3a"
	w := newVMWorld(t, "TOKEN="+secret+"; echo no capacity in the zone; exit 3", "true", nil)
	warnings := w.vmWarnings(t, 1)
	v := vmOf(t, w.s)
	var reason string
	if err := w.s.db.QueryRow(`SELECT reason FROM runs WHERE id = 'r1'`).Scan(&reason); err != nil {
		t.Fatal(err)
	}
	if v.createError != "exit status 3: no capacity in the zone" {
		t.Errorf("the VM's create error is %q, want the exit status and the output", v.createError)
	}
	if want := vmCreateFailed + "exit status 3: no capacity in the zone"; reason != want {
		t.Errorf("the Run's reason is %q, want %q", reason, want)
	}
	if len(warnings) != 1 || warnings[0]["error"] != "exit status 3: no capacity in the zone" {
		t.Errorf("the warning Logs are %v, want one with the exit status and the output", warnings)
	}
	for _, text := range []string{v.createError, reason, fmt.Sprint(warnings),
		reasonNoVMJoined(time.Minute, v.createError)} {
		if strings.Contains(text, secret) || strings.Contains(text, "TOKEN=") {
			t.Errorf("%q has the command line", text)
		}
	}
}

// A dev environment that ended while the Dispatcher was stopped gets its
// delete at the start. A delete that fails is tried again.
func TestTheDeleteOfAnEndedDevEnvironmentRunsAfterARestart(t *testing.T) {
	w := newVMWorld(t, "echo create >>LOG", "echo delete {vm} >>LOG; test -e DIR/deletable",
		func(s *store, at time.Time) {
			if err := s.recordVMCommand(vmCommand{op: vmCreate, run: "r1", vm: "env-r1"}, nil, at); err != nil {
				t.Fatal(err)
			}
			if err := s.stopRun("7", "r1", ana, "stopped by "+ana.name, at); err != nil {
				t.Fatal(err)
			}
		})
	got := w.log(t, 4)
	if want := []string{"stop w", "delete env-r1", "stop w", "delete env-r1"}; !reflect.DeepEqual(got[:4], want) {
		t.Errorf("the commands are %q, want %q: the delete of env-r1, again after it failed", got, want)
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

// The VM wait warning is for each Execution that the Runner dispatched,
// also a dev environment's (form interactive). A take-over of a running
// Run runs in the workload of the Execution before it: it waits for no
// VM.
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

// vmWarnings are the warning Logs about a failed VM command that
// SolidTrace got, once it has n of them, or after 5 s. Then it waits
// 200 ms more, so that a warning too many arrives too.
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

// The VM loop runs one command at a time for each VM: wakes and retry
// passes while a create runs do not start a second one.
func TestTheVMLoopRunsOneCommandAtATimeForEachVM(t *testing.T) {
	w := newVMWorld(t, "echo start >>LOG; while [ ! -e DIR/go ]; do sleep 0.02; done; echo end >>LOG", "true", nil)
	w.log(t, 1)
	// 20 wakes, and 4 retry passes (each 50 ms).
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

// A command that the Dispatcher's Close kills keeps no result: it is not
// a failure, and the next start runs it again.
func TestACommandThatTheDispatchersCloseKillsKeepsNoError(t *testing.T) {
	w := newVMWorld(t, "echo start >>LOG; exec sleep 30", "true", nil)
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

// deadlineRunner is a jwtRunner that keeps the deadline of each Stop.
type deadlineRunner struct {
	jwtRunner
	deadline time.Time
	ok       bool
}

func (r *deadlineRunner) Stop(ctx context.Context, _ string) error {
	r.deadline, r.ok = ctx.Deadline()
	return nil
}

// A Stop of a dev environment's workload has the limit of each Runner
// Stop: a Runner that does not answer does not hold the VM loop or the
// dispatch loop.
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

// The operator removed the last environment kind while a VM of an ended
// dev environment was not deleted: the VM loop still runs at the start,
// and deletes it.
func TestTheVMOfAnEndedDevEnvironmentIsDeletedWhenNoEnvironmentKindIsLeft(t *testing.T) {
	w := newVMWorldOf(t, []MachineKind{{Name: "standard", MemoryMB: 1024}}, "",
		"echo delete {vm} >>LOG", func(s *store, at time.Time) {
			if err := s.recordVMCommand(vmCommand{op: vmCreate, run: "r1", vm: "env-r1"}, nil, at); err != nil {
				t.Fatal(err)
			}
			if err := s.stopRun("7", "r1", ana, "stopped by "+ana.name, at); err != nil {
				t.Fatal(err)
			}
		})
	if got, want := w.log(t, 2), []string{"stop w", "delete env-r1"}; !reflect.DeepEqual(got, want) {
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

// A command with no template is an error, not a VM made or deleted: sh -c
// "" exits 0.
func TestAVMCommandWithNoTemplateIsAnError(t *testing.T) {
	c := Config{EnvironmentCreate: "make {vm}"}
	vm := vmCommand{vm: "env-r1", machineKind: "dev-us-east1"}
	vm.op = vmDelete
	if _, err := c.environmentCommand(vm, ""); err == nil || !strings.Contains(err.Error(), EnvEnvironmentDelete) {
		t.Errorf("a delete with no template: %v, want an error that names %s", err, EnvEnvironmentDelete)
	}
	vm.op = vmCreate
	if line, err := c.environmentCommand(vm, ""); err != nil || line != "make env-r1" {
		t.Errorf("a create: %q, %v", line, err)
	}
}

// While a create waits for a disk, the VM loop runs it at each pass. The
// read of the default branch of a dev environment that names no base
// branch runs once each vmRetryEvery for a Run: a forge that fails is not
// called at each pass.
func TestTheDefaultBranchIsReadOnceAMinuteForARun(t *testing.T) {
	var reads branchReads
	at := time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		run  string
		at   time.Duration
		want bool
	}{
		{"r1", 0, true},
		{"r1", time.Second, false},
		{"r2", time.Second, true},
		{"r1", vmRetryEvery - time.Second, false},
		{"r1", vmRetryEvery, true},
		{"r2", vmRetryEvery + time.Second, true},
	} {
		if got := reads.due(c.run, at.Add(c.at)); got != c.want {
			t.Errorf("a read for %s at %s: %v, want %v", c.run, c.at, got, c.want)
		}
	}
	if len(reads.runs) != 2 {
		t.Errorf("the reads keep %d Runs, want 2", len(reads.runs))
	}
}

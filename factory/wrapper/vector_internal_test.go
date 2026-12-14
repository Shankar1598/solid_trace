package wrapper

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
	"github.com/solidtrace/factory/internal/factorytest/testvector"
	"github.com/solidtrace/factory/internal/killboundary"
	"gopkg.in/yaml.v3"
)

const testLogsKey = "st_run-logs-key-for-the-vector-tests"

func TestTheLinesProgramIsTheSameAsTheOneOfSolidTracesOwnVector(t *testing.T) {
	b, err := os.ReadFile("../../deploy/vector/vector.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Transforms map[string]struct {
			Source string `yaml:"source"`
		} `yaml:"transforms"`
	}
	if err := yaml.Unmarshal(b, &file); err != nil {
		t.Fatal(err)
	}
	if got := file.Transforms["lines"].Source; got != linesProgram {
		t.Errorf("vector_lines.vrl is not the same as the lines program of deploy/vector/vector.yaml. Copy it again.\n"+
			"deploy/vector/vector.yaml:\n%s\nvector_lines.vrl:\n%s", got, linesProgram)
	}
}

func TestTheAgentVMsVectorIsTheVersionOfSolidTracesOwnVector(t *testing.T) {
	recipe, err := os.ReadFile("../image/agent-vm.sh")
	if err != nil {
		t.Fatal(err)
	}
	compose, err := os.ReadFile("../../deploy/docker-compose.yml")
	if err != nil {
		t.Fatal(err)
	}
	vm := regexp.MustCompile(`(?m)^VECTOR_VERSION=(\S+)$`).FindSubmatch(recipe)
	own := regexp.MustCompile(`(?m)^\s*image: timberio/vector:(\S+)-alpine$`).FindSubmatch(compose)
	if vm == nil || own == nil {
		t.Fatalf("no VECTOR_VERSION in factory/image/agent-vm.sh (%q), or no timberio/vector image in "+
			"deploy/docker-compose.yml (%q)", vm, own)
	}
	if string(vm[1]) != string(own[1]) {
		t.Errorf("the agent VM installs Vector %s, but deploy/docker-compose.yml runs Vector %s", vm[1], own[1])
	}
}

func TestTheVectorConfigurationReadsTheContainersOnlyWithDockerAndAlwaysTheListedFiles(t *testing.T) {
	// The branch has a { and control characters. vector validate checks
	// that vrlString's escapes are valid VRL.
	task := dispatcherapi.Task{RunID: "r1", ExecutionID: "x1", Repository: `example.com/shop/"{{shop}}"`,
		Branch: "agent/r1-{{x}}-\x07\t\x1b", IngestURL: "https://ingest.example.com/",
		Logs:    &dispatcherapi.TaskLogs{Project: "run-logs", Key: testLogsKey, Files: []string{"log/test.log", "tmp/*.log"}},
		Secrets: []string{"lin_api_{{shop}}-value", testLogsKey}}
	const checkout = "/workspace/example.com/shop/shop"
	for _, c := range []struct {
		docker, continues bool
		readFrom          string
	}{{true, false, "beginning"}, {false, false, "beginning"}, {true, true, "end"}} {
		t.Run(fmt.Sprintf("docker %v, continues %v", c.docker, c.continues), func(t *testing.T) {
			f := newVectorFile(task, checkout, "/var/lib/factory/executions/x1/vector-x1", c.docker, c.continues)

			if _, ok := f.Sources["containers"]; ok != c.docker {
				t.Errorf("the configuration has the containers source: %v, want %v", ok, c.docker)
			}
			include := f.Sources["files"]["include"]
			if want := []string{checkout + "/log/test.log", checkout + "/tmp/*.log"}; !slices.Equal(include.([]string), want) {
				t.Errorf("the files source reads %v, want %v", include, want)
			}
			if got := f.Sources["files"]["read_from"]; got != c.readFrom {
				t.Errorf("the files source reads from the %v, want the %s", got, c.readFrom)
			}
			sink := f.Sinks["solidtrace"]
			if sink["uri"] != "https://ingest.example.com/api/logs" || sink["auth"].(map[string]any)["token"] != testLogsKey {
				t.Errorf("the sink sends to %v with %v, want the ingest's /api/logs with the key", sink["uri"], sink["auth"])
			}
			if limit := sink["request"].(map[string]any)["rate_limit_num"]; limit != sendsPerSecond {
				t.Errorf("the sink sends %v requests each second, want at most %d", limit, sendsPerSecond)
			}
			validate(t, f)
		})
	}
}

func validate(t *testing.T, f vectorFile) {
	t.Helper()
	program := os.Getenv(testvector.Env)
	if program == "" {
		t.Logf("no %s, so vector validate does not run", testvector.Env)
		return
	}
	b, err := json.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "vector.json")
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(program, "validate", "--no-environment", path).CombinedOutput(); err != nil {
		t.Errorf("vector validate: %v\n%s\n%s", err, out, b)
	}
}

func needCgroups(t *testing.T) {
	t.Helper()
	if err := killboundary.Check(); err != nil {
		if os.Getenv(killboundary.EnvRequired) != "" {
			t.Fatalf("the kill boundary is not available, and %s is set: %v", killboundary.EnvRequired, err)
		}
		t.Skipf("no delegated cgroup v2 here, so Vector has no cgroup of its own: %v", err)
	}
}

var vectorExecutions atomic.Int64

// executionWithLogs is an Execution with Task.Logs for a file of its
// checkout, a machine with no Docker program, and program as its Vector.
func executionWithLogs(t *testing.T, program string) (*execution, *fakeDispatcher) {
	t.Helper()
	needCgroups(t)
	e, d := executionWithDispatcher(t, &fakeBoundary{emptyAfter: 1})
	e.cfg.execution = fmt.Sprintf("x%d-%d", os.Getpid(), vectorExecutions.Add(1))
	e.cfg.dir, e.cfg.vector, e.cfg.docker, e.cfg.clock = t.TempDir(), program, "", time.Now
	e.checkout = t.TempDir()
	cgroup := "vector-" + e.cfg.execution
	t.Cleanup(func() {
		// A test that fails before stopLogs leaves Vector and its cgroup.
		if b, err := killboundary.Reopen(cgroup); err == nil {
			_ = b.Kill()
			_ = b.Remove(emptyWait)
		}
	})
	if err := os.Mkdir(e.cfg.secrets(), 0o700); err != nil {
		t.Fatal(err)
	}
	e.task = dispatcherapi.Task{RunID: "r1", ExecutionID: e.cfg.execution, Repository: "example.com/shop/shop",
		Branch: "agent/r1", Logs: &dispatcherapi.TaskLogs{Project: "run-logs", Key: testLogsKey,
			Files: []string{"log/test.log"}}}
	return e, d
}

// fakeVector writes a program that plays Vector: it keeps its arguments
// in dir/args, then runs script, in which $DIR is dir.
func fakeVector(t *testing.T, script string) (program, dir string) {
	t.Helper()
	dir = t.TempDir()
	program = filepath.Join(dir, "vector")
	text := "#!/bin/sh\necho \"$@\" >" + dir + "/args\n" + strings.ReplaceAll(script, "$DIR", dir) + "\n"
	if err := os.WriteFile(program, []byte(text), 0o755); err != nil {
		t.Fatal(err)
	}
	return program, dir
}

func logsEvents(t *testing.T, d *fakeDispatcher) []dispatcherapi.LogsEvent {
	t.Helper()
	var events []dispatcherapi.LogsEvent
	for _, body := range d.got("logs") {
		var ev dispatcherapi.LogsEvent
		if err := json.Unmarshal(body, &ev); err != nil {
			t.Fatal(err)
		}
		events = append(events, ev)
	}
	return events
}

func waitForLogsEvents(t *testing.T, d *fakeDispatcher, n int) []dispatcherapi.LogsEvent {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); len(d.got("logs")) < n; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("after 20 s, the logs events are %+v, want %d", logsEvents(t, d), n)
		}
	}
	return logsEvents(t, d)
}

func eventNames(events []dispatcherapi.LogsEvent) []string {
	var names []string
	for _, ev := range events {
		names = append(names, ev.Event)
	}
	return names
}

func TestAVectorThatExitsAtOnceSendsLogsNotSentWithItsExitStatusAndItsLastLines(t *testing.T) {
	program, _ := fakeVector(t, `echo "Configuration error: no sink" >&2; exit 78`)
	e, d := executionWithLogs(t, program)

	e.startLogs(nil, false)
	events := waitForLogsEvents(t, d, 2)
	e.stopLogs()

	if names := eventNames(logsEvents(t, d)); !slices.Equal(names, []string{"started", "not_sent"}) {
		t.Fatalf("the logs events are %q, want started, then not sent, and no stopped", names)
	}
	if reason := events[1].Reason; !strings.Contains(reason, "exit status 78") ||
		!strings.Contains(reason, "Configuration error: no sink") {
		t.Errorf("the reason is %q, want the exit status and the last line of Vector", reason)
	}
}

func TestTheEndKillsAVectorThatDoesNotStopInItsWait(t *testing.T) {
	program, dir := fakeVector(t, `trap 'echo term >>$DIR/signals' TERM
touch $DIR/ready
while :; do sleep 0.05; done`)
	e, d := executionWithLogs(t, program)
	e.cfg.docker, e.task.Logs.Files = fakeDocker(t), nil
	e.vectorWait = 300 * time.Millisecond

	e.startLogs(nil, false)
	waitForReady(t, d, dir)
	e.stopLogs()

	events := logsEvents(t, d)
	if names := eventNames(events); !slices.Equal(names, []string{"started", "stopped"}) {
		t.Fatalf("the logs events are %q, want started and stopped", names)
	}
	if stopped := events[1]; !strings.Contains(stopped.Reason, "killed") || stopped.DrainSeconds < 0.3 {
		t.Errorf("the stopped event is %+v, want the kill after the wait of 0.3 s", stopped)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "signals")); !strings.Contains(string(b), "term") {
		t.Errorf("Vector got no SIGTERM before the kill")
	}
	if _, err := killboundary.Reopen("vector-" + e.cfg.execution); err == nil {
		t.Errorf("the cgroup of Vector is still there")
	}
	if _, err := os.Stat(e.cfg.vectorData()); !os.IsNotExist(err) {
		t.Errorf("the Vector data directory is still there: %v", err)
	}
}

// fakeDocker is a Docker program that does nothing.
func fakeDocker(t *testing.T) string {
	t.Helper()
	docker := filepath.Join(t.TempDir(), "docker")
	if err := os.WriteFile(docker, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return docker
}

func waitForReady(t *testing.T, d *fakeDispatcher, dir string) {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if _, err := os.Stat(filepath.Join(dir, "ready")); err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("after 20 s, the fake Vector is not ready; the logs events are %+v", logsEvents(t, d))
		}
	}
}

func TestEachStartFailureStartsNoVectorAndSendsOnlyNotSentWithItsReason(t *testing.T) {
	refuse := func(status int) func(*execution) {
		return func(e *execution) {
			ingest := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(status)
				io.WriteString(w, `{"error":"Invalid project key"}`)
			}))
			t.Cleanup(ingest.Close)
			e.task.IngestURL = ingest.URL
		}
	}
	for _, c := range []struct {
		name   string
		change func(*execution)
		reason []string
	}{
		{"no such Vector program", func(e *execution) { e.cfg.vector = "/no/such/vector" },
			[]string{"no Vector (/no/such/vector) on the machine"}},
		{"nothing to send", func(e *execution) { e.task.Logs.Files = nil },
			[]string{"nothing to send", EnvDocker, "logs.files is empty"}},
		{"key answered 401", refuse(http.StatusUnauthorized), []string{"401", "Invalid project key"}},
		{"key answered 403", refuse(http.StatusForbidden), []string{"403", "Invalid project key"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			program, dir := fakeVector(t, "exit 0")
			e, d := executionWithLogs(t, program)
			c.change(e)

			e.startLogs(nil, false)
			e.stopLogs()

			events := logsEvents(t, d)
			if names := eventNames(events); !slices.Equal(names, []string{"not_sent"}) {
				t.Fatalf("the logs events are %q, want only not_sent", names)
			}
			for _, part := range c.reason {
				if !strings.Contains(events[0].Reason, part) {
					t.Errorf("the reason is %q, want %q in it", events[0].Reason, part)
				}
			}
			if _, err := os.Stat(filepath.Join(dir, "args")); err == nil {
				t.Errorf("Vector started")
			}
		})
	}
}

func TestTheEndStopsVectorAfterItKillsTheContainers(t *testing.T) {
	order := filepath.Join(t.TempDir(), "order")
	docker := filepath.Join(t.TempDir(), "docker")
	script := "#!/bin/sh\ncase $1 in\nps) echo c1 ;;\nkill) echo kill >>" + order + " ;;\nesac\n"
	if err := os.WriteFile(docker, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	program, dir := fakeVector(t, `trap 'echo term >>`+order+`; exit 0' TERM
touch $DIR/ready
while :; do sleep 0.05; done`)
	e, d := executionWithLogs(t, program)
	e.cfg.docker, e.task.Logs.Files = docker, nil

	e.startLogs(nil, false)
	waitForReady(t, d, dir)
	e.finish()

	if b, _ := os.ReadFile(order); string(b) != "kill\nterm\n" {
		t.Errorf("the end did %q, want the docker kill, then the SIGTERM of Vector", b)
	}
	if step := e.containerStep; step != "killed 1 containers" {
		t.Errorf("the container step is %q", step)
	}
}

func TestInAPreemptionTheVectorStepFitsInTheHaltLimit(t *testing.T) {
	program, dir := fakeVector(t, `trap 'echo term >>$DIR/signals' TERM
touch $DIR/ready
while :; do sleep 0.05; done`)
	e, d := executionWithLogs(t, program)
	e.owner.Store(ownerPreemption)

	e.startLogs(nil, false)
	waitForReady(t, d, dir)
	start := time.Now()
	e.halt(context.Background(), dispatcherapi.EndPreempted)
	took := time.Since(start)

	if left := haltLimit - haltInterruptWait - haltEndWait - dockerWait; took > left {
		t.Errorf("the halt took %s with a Vector that does not stop, want at most %s", took, left)
	}
	events := logsEvents(t, d)
	if names := eventNames(events); !slices.Equal(names, []string{"started", "stopped"}) ||
		!strings.Contains(events[1].Reason, "killed") {
		t.Errorf("the logs events are %+v, want started, then stopped with the kill", events)
	}
}

// testIngest is an ingest of the test for the real Vector. It keeps the
// Logs and the path and Authorization of each request.
type testIngest struct {
	mu   sync.Mutex
	logs []map[string]any
	auth []string
}

func newTestIngest(t *testing.T) (*testIngest, string) {
	t.Helper()
	in := &testIngest{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		in.mu.Lock()
		defer in.mu.Unlock()
		in.auth = append(in.auth, r.URL.Path+" "+r.Header.Get("Authorization"))
		for s := bufio.NewScanner(bytes.NewReader(body)); s.Scan(); {
			var log map[string]any
			if err := json.Unmarshal(s.Bytes(), &log); err != nil {
				t.Errorf("a line of the body is not JSON: %q", s.Text())
			}
			in.logs = append(in.logs, log)
		}
		w.Write([]byte(`{}`))
	}))
	t.Cleanup(server.Close)
	return in, server.URL
}

func (in *testIngest) got() []map[string]any {
	in.mu.Lock()
	defer in.mu.Unlock()
	return slices.Clone(in.logs)
}

func realVector(t *testing.T) string {
	t.Helper()
	program := os.Getenv(testvector.Env)
	if program == "" {
		t.Skipf("no %s: this test runs the real Vector", testvector.Env)
	}
	return program
}

func writeTestLog(t *testing.T, e *execution, text string) string {
	t.Helper()
	path := filepath.Join(e.checkout, "log", "test.log")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func appendLine(t *testing.T, path, line string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err == nil {
		_, err = f.WriteString(line + "\n")
		f.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
}

// lockedLog is a wrapper log that a test reads while Vector writes it.
type lockedLog struct {
	mu sync.Mutex
	b  strings.Builder
}

func (l *lockedLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// TestVectorSendsTheLinesOfTheListedFilesAndTheLastLinesAtTheEnd runs the
// real Vector against an ingest of the test.
func TestVectorSendsTheLinesOfTheListedFilesAndTheLastLinesAtTheEnd(t *testing.T) {
	program := realVector(t)
	ingest, url := newTestIngest(t)
	e, d := executionWithLogs(t, program)
	e.task.IngestURL = url
	path := writeTestLog(t, e, `{"level":"INFO","message":"Started GET /cart"}`+"\n"+"A line with no format\n")
	got := ingest.got

	e.startLogs([]string{"PATH=" + os.Getenv("PATH")}, false)
	for deadline := time.Now().Add(20 * time.Second); len(got()) < 2; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("after 20 s, the ingest has the Logs %v; the logs events are %+v", got(), logsEvents(t, d))
		}
	}
	// Vector then waits its longest time before it reads the file again.
	time.Sleep(fileReadWait)
	appendLine(t, path, "WARN The last line before the end")
	e.stopLogs()

	want := []map[string]any{
		{"level": "INFO", "message": "Started GET /cart"},
		{"message": "A line with no format"},
		{"level": "WARN", "message": "The last line before the end"},
	}
	all := got()
	if len(all) != len(want) {
		t.Fatalf("the ingest has %d Logs, want %d (the last one written just before the stop): %v", len(all), len(want), all)
	}
	for i, log := range all {
		for k, v := range want[i] {
			if log[k] != v {
				t.Errorf("Log %d: %s = %v, want %v (%v)", i, k, log[k], v, log)
			}
		}
		for k, v := range map[string]any{"run_id": "r1", "execution_id": e.cfg.execution, "repository": "example.com/shop/shop",
			"branch": "agent/r1", "file": "log/test.log", "service": "file"} {
			if log[k] != v {
				t.Errorf("Log %d: %s = %v, want %v (%v)", i, k, log[k], v, log)
			}
		}
		if _, ok := log["container"]; ok {
			t.Errorf("Log %d of a file has a container: %v", i, log)
		}
	}
	ingest.mu.Lock()
	for _, a := range ingest.auth {
		if a != "/api/logs Bearer "+testLogsKey {
			t.Errorf("a request to the ingest is %q, want /api/logs with the key", a)
		}
	}
	ingest.mu.Unlock()
	events := logsEvents(t, d)
	if names := eventNames(events); !slices.Equal(names, []string{"started", "stopped"}) || events[1].Reason != "" {
		t.Errorf("the logs events are %+v, want started, then stopped with no reason", events)
	}
	t.Logf("Vector stopped in %.2f s", events[len(events)-1].DrainSeconds)
}

// TestTheVectorOfAContinuedCheckoutSendsOnlyTheNewLinesOfAFile runs the
// real Vector on a file that has the lines of an earlier Execution.
func TestTheVectorOfAContinuedCheckoutSendsOnlyTheNewLinesOfAFile(t *testing.T) {
	program := realVector(t)
	ingest, url := newTestIngest(t)
	e, d := executionWithLogs(t, program)
	e.task.IngestURL = url
	log := &lockedLog{}
	e.log = log
	path := writeTestLog(t, e, "A line of the Execution before\n")

	e.startLogs([]string{"PATH=" + os.Getenv("PATH")}, true)
	for deadline := time.Now().Add(20 * time.Second); !strings.Contains(log.String(), "Found new file to watch"); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("after 20 s, Vector watches no file; the logs events are %+v\n%s", logsEvents(t, d), log)
		}
	}
	appendLine(t, path, "A line of this Execution")
	for deadline := time.Now().Add(20 * time.Second); len(ingest.got()) < 1; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("after 20 s, the ingest has no Log; the logs events are %+v", logsEvents(t, d))
		}
	}
	e.stopLogs()

	all := ingest.got()
	if len(all) != 1 || all[0]["message"] != "A line of this Execution" {
		t.Errorf("the ingest has the Logs %v, want only the line of this Execution", all)
	}
}

// TestAProcessThatVectorStartsDoesNotOutliveTheEnd plays an agent that
// changes Vector's configuration and makes it start a program. The test
// runs as the owner of the file; on an agent VM the run user cannot
// change it.
func TestAProcessThatVectorStartsDoesNotOutliveTheEnd(t *testing.T) {
	program := realVector(t)
	_, url := newTestIngest(t)
	e, _ := executionWithLogs(t, program)
	e.task.IngestURL = url
	log := &lockedLog{}
	e.log = log
	writeTestLog(t, e, "a line\n")

	e.startLogs([]string{"PATH=" + os.Getenv("PATH")}, false)
	waitForVectorLine(t, log, "Vector has started")
	config := e.cfg.vectorConfig()
	if info, err := os.Stat(config); err != nil || info.Mode().Perm() != 0o440 {
		t.Fatalf("vector.json is %v (%v), want 0440: root's, and only read by the run user's group", info.Mode(), err)
	}
	var f map[string]any
	b, _ := os.ReadFile(config)
	if err := json.Unmarshal(b, &f); err != nil {
		t.Fatal(err)
	}
	pidFile := filepath.Join(t.TempDir(), "pid")
	f["sources"].(map[string]any)["agent"] = map[string]any{"type": "exec", "mode": "streaming",
		"streaming": map[string]any{"respawn_on_exit": false},
		"command":   []string{"/bin/sh", "-c", "setsid sleep 600 </dev/null >/dev/null 2>&1 & echo $! >" + pidFile}}
	lines := f["transforms"].(map[string]any)["lines"].(map[string]any)
	lines["inputs"] = append(lines["inputs"].([]any), "agent")
	b, _ = json.Marshal(f)
	if err := os.Chmod(config, 0o600); err == nil {
		err = os.WriteFile(config, b, 0o600)
	}
	if err := e.vector.cmd.Process.Signal(syscall.SIGHUP); err != nil {
		t.Fatal(err)
	}
	var pid int
	for deadline := time.Now().Add(20 * time.Second); pid == 0; time.Sleep(50 * time.Millisecond) {
		if b, err := os.ReadFile(pidFile); err == nil {
			pid, _ = strconv.Atoi(strings.TrimSpace(string(b)))
		}
		if time.Now().After(deadline) {
			t.Fatalf("Vector did not start the program:\n%s", log)
		}
	}
	t.Cleanup(func() { syscall.Kill(pid, syscall.SIGKILL) })

	e.stopLogs()

	// A killed process that its parent has not reaped yet is a zombie (Z).
	if stat, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid)); err == nil &&
		!strings.Contains(string(stat), ") Z ") {
		t.Errorf("the program %d that Vector started runs after the end's Vector step", pid)
	}
}

func waitForVectorLine(t *testing.T, log *lockedLog, line string) {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); !strings.Contains(log.String(), line); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("after 20 s, Vector did not write %q:\n%s", line, log)
		}
	}
}

// TestOnAMachineWithNoDockerVectorSendsTheListedFiles: the Nomad job sets
// WRAPPER_DOCKER, but the machine has no Docker program.
func TestOnAMachineWithNoDockerVectorSendsTheListedFiles(t *testing.T) {
	program := realVector(t)
	ingest, url := newTestIngest(t)
	e, d := executionWithLogs(t, program)
	e.task.IngestURL = url
	e.cfg.docker = filepath.Join(t.TempDir(), "docker")
	writeTestLog(t, e, "a line of the test log\n")

	// DOCKER_HOST keeps a Vector that reads containers off this machine's Docker.
	e.startLogs([]string{"PATH=" + os.Getenv("PATH"), "DOCKER_HOST=unix://" + filepath.Join(t.TempDir(), "docker.sock")}, false)
	waitForLogs(t, ingest, d, 1)
	e.stopContainers()
	e.stopLogs()

	if names := eventNames(logsEvents(t, d)); !slices.Equal(names, []string{"started", "stopped"}) {
		t.Errorf("the logs events are %+v, want started and stopped", logsEvents(t, d))
	}
	if got := ingest.got(); len(got) != 1 || got[0]["message"] != "a line of the test log" {
		t.Errorf("the ingest has the Logs %v, want the line of log/test.log", got)
	}
}

func waitForLogs(t *testing.T, ingest *testIngest, d *fakeDispatcher, n int) {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); len(ingest.got()) < n; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("after 20 s, the ingest has the Logs %v, want %d; the logs events are %+v", ingest.got(), n,
				logsEvents(t, d))
		}
	}
}

func TestVectorSendsTheLinesOfTwoFilesWithTheSameFirstLine(t *testing.T) {
	program := realVector(t)
	ingest, url := newTestIngest(t)
	e, d := executionWithLogs(t, program)
	e.task.IngestURL = url
	e.task.Logs.Files = []string{"log/worker-*.log"}
	for _, name := range []string{"1", "2"} {
		path := filepath.Join(e.checkout, "log", "worker-"+name+".log")
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("Starting worker\nworker "+name+" ran a job\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	e.startLogs([]string{"PATH=" + os.Getenv("PATH")}, false)
	waitForLogs(t, ingest, d, 4)
	e.stopLogs()

	var got []string
	for _, log := range ingest.got() {
		got = append(got, log["file"].(string)+": "+log["message"].(string))
	}
	slices.Sort(got)
	want := []string{"log/worker-1.log: Starting worker", "log/worker-1.log: worker 1 ran a job",
		"log/worker-2.log: Starting worker", "log/worker-2.log: worker 2 ran a job"}
	if !slices.Equal(got, want) {
		t.Errorf("the ingest has the Logs %q, want %q", got, want)
	}
}

func TestTheRunLogsMaskTheTokensOfADevEnvironment(t *testing.T) {
	task := dispatcherapi.Task{Kind: dispatcherapi.RunEnvironment, ForgeToken: "ATATT-ana-secret",
		ClaudeToken: "sk-ant-oat01-ana-secret", DevEnvironmentToken: &dispatcherapi.DevEnvironmentToken{Token: "st_child_ana_secret"}}
	for _, token := range []string{task.ForgeToken, task.ClaudeToken, task.DevEnvironmentToken.Token} {
		if !slices.Contains(maskedInLogs(task), token) {
			t.Errorf("the Run Logs do not mask %q", token)
		}
	}
}

func TestVectorMasksTheRunSecretsInEachStringOfALog(t *testing.T) {
	program := realVector(t)
	ingest, url := newTestIngest(t)
	e, d := executionWithLogs(t, program)
	e.task.IngestURL = url
	const secret, inside = "lin_api_{{run}}-secret-value", "secret-value"
	const pin, account = "12345678", "sk-ant-oat01-account-token"
	e.task.Secrets = []string{inside, secret, testLogsKey, pin}
	e.task.AccountToken = account
	writeTestLog(t, e, "the dev stack starts with LINEAR_TOKEN="+secret+"\n"+
		`{"message":"a call","headers":{"authorization":"Bearer `+testLogsKey+`"},"tokens":["`+inside+`"]}`+"\n"+
		`{"message":"env CLAUDE_CODE_OAUTH_TOKEN=`+account+`","`+secret+`":true,"pin":`+pin+`,"count":3}`+"\n")

	e.startLogs([]string{"PATH=" + os.Getenv("PATH")}, false)
	waitForLogs(t, ingest, d, 3)
	e.stopLogs()

	got := ingest.got()
	if m := got[0]["message"]; m != "the dev stack starts with LINEAR_TOKEN="+strings.Repeat("*", len(secret)) {
		t.Errorf("the message is %q, want the secret as * of the same length", m)
	}
	if h := got[1]["headers"]; !reflect.DeepEqual(h, map[string]any{"authorization": "Bearer " +
		strings.Repeat("*", len(testLogsKey))}) {
		t.Errorf("the headers are %v, want the key masked", h)
	}
	if tokens := got[1]["tokens"]; !reflect.DeepEqual(tokens, []any{strings.Repeat("*", len(inside))}) {
		t.Errorf("the tokens are %v, want the secret masked", tokens)
	}
	if m := got[2]["message"]; m != "env CLAUDE_CODE_OAUTH_TOKEN="+strings.Repeat("*", len(account)) {
		t.Errorf("the message is %q, want the account token masked", m)
	}
	if _, ok := got[2][strings.Repeat("*", len(secret))]; !ok || got[2][secret] != nil {
		t.Errorf("the Log is %v, want the secret in its key masked", got[2])
	}
	if got[2]["pin"] != strings.Repeat("*", len(pin)) || got[2]["count"] != 3.0 {
		t.Errorf("pin is %v and count is %v, want the number secret masked and the other number kept",
			got[2]["pin"], got[2]["count"])
	}
}

// TestTheLogsStoppedEventSaysWhenTheIngestRefusedLogs: the ingest accepts
// the key check, then refuses each batch with 401, as after a rotation of
// the key.
func TestTheLogsStoppedEventSaysWhenTheIngestRefusedLogs(t *testing.T) {
	program := realVector(t)
	var refused atomic.Int64
	ingest := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if body, _ := io.ReadAll(r.Body); len(body) == 0 {
			return
		}
		refused.Add(1)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	t.Cleanup(ingest.Close)
	e, d := executionWithLogs(t, program)
	e.task.IngestURL = ingest.URL
	writeTestLog(t, e, "a line\n")

	e.startLogs([]string{"PATH=" + os.Getenv("PATH")}, false)
	for deadline := time.Now().Add(20 * time.Second); refused.Load() == 0; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("after 20 s, Vector sent no Log; the logs events are %+v", logsEvents(t, d))
		}
	}
	e.stopLogs()

	events := logsEvents(t, d)
	if names := eventNames(events); !slices.Equal(names, []string{"started", "stopped"}) ||
		events[1].Reason != "the ingest refused some Logs (Unauthorized), and Vector dropped them" {
		t.Errorf("the logs events are %+v, want stopped with the refusal", events)
	}
}

func TestAPreemptionDuringTheVectorStepOfANormalEndMakesItsWaitsShorter(t *testing.T) {
	program, dir := fakeVector(t, `trap 'echo term >>$DIR/signals' TERM
touch $DIR/ready
while :; do sleep 0.05; done`)
	e, d := executionWithLogs(t, program)

	e.startLogs(nil, false)
	waitForReady(t, d, dir)
	go e.endProcedure(context.Background())
	time.Sleep(200 * time.Millisecond)
	// What the preemption handler does before its halt.
	if !e.owner.CompareAndSwap(ownerNone, ownerPreemption) {
		t.Fatal("the owner is not none")
	}
	e.setMarker(dispatcherapi.EndPreempted)
	start := time.Now()
	e.halt(context.Background(), dispatcherapi.EndPreempted)
	took := time.Since(start)

	if left := haltLimit - haltInterruptWait - haltEndWait - dockerWait; took > left {
		t.Errorf("the halt took %s, want at most %s", took, left)
	}
	if events := logsEvents(t, d); len(events) != 2 || !strings.Contains(events[1].Reason, "killed") {
		t.Errorf("the logs events are %+v, want stopped with the kill after the preemption's wait", events)
	}
}

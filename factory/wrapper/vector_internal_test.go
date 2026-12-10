package wrapper

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
	"github.com/solidtrace/factory/internal/killboundary"
	"gopkg.in/yaml.v3"
)

// envTestVector names the real Vector program (0.63.0) for the tests that
// run it. With none, they skip.
const envTestVector = "FACTORYTEST_VECTOR"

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
		t.Errorf("vector_lines.vrl is not the lines program of deploy/vector/vector.yaml: copy it again.\n"+
			"deploy/vector/vector.yaml:\n%s\nvector_lines.vrl:\n%s", got, linesProgram)
	}
}

func TestTheVectorConfigurationReadsTheContainersOnlyWithDockerAndAlwaysTheListedFiles(t *testing.T) {
	task := dispatcherapi.Task{RunID: "r1", ExecutionID: "x1", Repository: `example.com/shop/"{{shop}}"`,
		Branch: "agent/r1", IngestURL: "https://ingest.example.com/",
		Logs: &dispatcherapi.TaskLogs{Project: "run-logs", Key: testLogsKey, Files: []string{"log/test.log", "tmp/*.log"}}}
	const checkout = "/workspace/example.com/shop/shop"
	for _, docker := range []bool{true, false} {
		t.Run(fmt.Sprintf("docker %v", docker), func(t *testing.T) {
			f := newVectorFile(task, checkout, "/var/lib/factory/executions/x1/vector-x1", docker)

			if _, ok := f.Sources["containers"]; ok != docker {
				t.Errorf("the configuration has the containers source: %v, want %v", ok, docker)
			}
			include := f.Sources["files"]["include"]
			if want := []string{checkout + "/log/test.log", checkout + "/tmp/*.log"}; !slices.Equal(include.([]string), want) {
				t.Errorf("the files source reads %v, want %v", include, want)
			}
			sink := f.Sinks["solidtrace"]
			if sink["uri"] != "https://ingest.example.com/api/logs" || sink["auth"].(map[string]any)["token"] != testLogsKey {
				t.Errorf("the sink sends to %v with %v, want the ingest's /api/logs with the key", sink["uri"], sink["auth"])
			}
			validate(t, f)
		})
	}
}

// validate runs vector validate on f with the real Vector.
func validate(t *testing.T, f vectorFile) {
	t.Helper()
	program := os.Getenv(envTestVector)
	if program == "" {
		t.Logf("no %s, so vector validate does not run", envTestVector)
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

	e.startLogs(nil)
	events := waitForLogsEvents(t, d, 2)
	e.stopLogs()

	if names := eventNames(logsEvents(t, d)); !slices.Equal(names, []string{"started", "not sent"}) {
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
	e.cfg.docker, e.task.Logs.Files = "/no/docker", nil
	e.vectorWait = 300 * time.Millisecond

	e.startLogs(nil)
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if _, err := os.Stat(filepath.Join(dir, "ready")); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("after 20 s, the fake Vector is not ready; the logs events are %+v", logsEvents(t, d))
		}
	}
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

func TestAKeyThatTheIngestRefusesStartsNoVector(t *testing.T) {
	program, dir := fakeVector(t, "exit 0")
	e, d := executionWithLogs(t, program)
	ingest := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		io.WriteString(w, `{"error":"Invalid project key"}`)
	}))
	t.Cleanup(ingest.Close)
	e.task.IngestURL = ingest.URL

	e.startLogs(nil)
	e.stopLogs()

	events := logsEvents(t, d)
	if names := eventNames(events); !slices.Equal(names, []string{"not sent"}) {
		t.Fatalf("the logs events are %q, want only not sent", names)
	}
	if reason := events[0].Reason; !strings.Contains(reason, "401") || !strings.Contains(reason, "Invalid project key") {
		t.Errorf("the reason is %q, want the ingest's answer", reason)
	}
	if _, err := os.Stat(filepath.Join(dir, "args")); err == nil {
		t.Errorf("Vector started with a key that the ingest refuses")
	}
}

// TestVectorSendsTheLinesOfTheListedFilesAndTheLastLinesAtTheEnd runs the
// real Vector against an ingest of the test.
func TestVectorSendsTheLinesOfTheListedFilesAndTheLastLinesAtTheEnd(t *testing.T) {
	program := os.Getenv(envTestVector)
	if program == "" {
		t.Skipf("no %s: this test runs the real Vector", envTestVector)
	}
	var mu sync.Mutex
	var logs []map[string]any
	var auth []string
	ingest := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		defer mu.Unlock()
		auth = append(auth, r.URL.Path+" "+r.Header.Get("Authorization"))
		for s := bufio.NewScanner(bytes.NewReader(body)); s.Scan(); {
			var log map[string]any
			if err := json.Unmarshal(s.Bytes(), &log); err != nil {
				t.Errorf("a line of the body is not JSON: %q", s.Text())
			}
			logs = append(logs, log)
		}
		w.Write([]byte(`{}`))
	}))
	t.Cleanup(ingest.Close)
	e, d := executionWithLogs(t, program)
	e.task.IngestURL = ingest.URL
	path := filepath.Join(e.checkout, "log", "test.log")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"level":"INFO","message":"Started GET /cart"}`+"\n"+
		"A line with no format\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := func() []map[string]any {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(logs)
	}

	e.startLogs([]string{"PATH=" + os.Getenv("PATH")})
	for deadline := time.Now().Add(20 * time.Second); len(got()) < 2; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("after 20 s, the ingest has the Logs %v; the logs events are %+v", got(), logsEvents(t, d))
		}
	}
	// Vector then waits its longest time before it reads the file again.
	time.Sleep(fileReadWait)
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err == nil {
		_, err = f.WriteString("WARN The last line before the end\n")
		f.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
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
	mu.Lock()
	for _, a := range auth {
		if a != "/api/logs Bearer "+testLogsKey {
			t.Errorf("a request to the ingest is %q, want /api/logs with the key", a)
		}
	}
	mu.Unlock()
	events := logsEvents(t, d)
	if names := eventNames(events); !slices.Equal(names, []string{"started", "stopped"}) || events[1].Reason != "" {
		t.Errorf("the logs events are %+v, want started, then stopped with no reason", events)
	}
	t.Logf("Vector stopped in %.2f s", events[len(events)-1].DrainSeconds)
}

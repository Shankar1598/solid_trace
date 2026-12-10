package wrapper_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/solidtrace/cli/dispatcherapi"
	"github.com/solidtrace/factory/internal/factorytest"
)

const runLogsFile = `
[logs]
project = "run-logs"
key = "${RUN_LOGS_KEY}"
files = ["log/test.log"]
`

const runLogsKey = "st_run-logs-key-for-the-wrapper-tests"

// useFakeVector gives the next Executions a program that plays Vector. It
// keeps its arguments and a copy of its configuration in the directory
// that it gives back: vector.json, and <execution>.json with the
// execution of its data directory. At SIGTERM, it writes term there, then
// exits.
func useFakeVector(t *testing.T, env *factorytest.Env) string {
	t.Helper()
	dir := env.Runner.SharedDir("vector")
	program := filepath.Join(dir, "vector")
	script := `#!/bin/sh
echo "$@" >DIR/args
cat "$2" >DIR/vector.json
cat "$2" >"DIR/$(sed -E 's/^\{"data_dir":"[^"]*\/vector-([^"]*)".*/\1/' "$2").json"
trap 'echo term >DIR/term; exit 0' TERM
while :; do sleep 0.05; done
`
	if err := os.WriteFile(program, []byte(strings.ReplaceAll(script, "DIR", dir)), 0o755); err != nil {
		t.Fatal(err)
	}
	env.Runner.UseVector(program)
	return dir
}

func endedEvents(t *testing.T, env *factorytest.Env, id string) []map[string]any {
	t.Helper()
	var events []map[string]any
	waitUntil(t, "the execution_ended event", func() bool {
		events = env.RunEvents(id)
		return len(events) > 0 && events[len(events)-1]["event.kind"] == "execution_ended"
	})
	return events
}

func logsKinds(events []map[string]any) []string {
	return slices.DeleteFunc(kinds(events), func(kind string) bool { return !strings.HasPrefix(kind, "logs_") })
}

func TestARunWithLogsStartsVectorWithTheTasksConfigurationAndStopsItAtTheEnd(t *testing.T) {
	env, ana := newEnv(t)
	env.Forge.Push("example/shop", "main", map[string]string{factoryFile(""): runLogsFile}, "The Run Logs")
	setRunSecret(t, env, "RUN_LOGS_KEY", runLogsKey)
	dir := useFakeVector(t, env)
	env.Runner.Agent(reportsDone()...)

	id := start(t, env, ana, "Fix the cart")
	execution := onlyExecution(t, waitFor(t, env, ana, id, dispatcherapi.StateDone)).ID
	events := endedEvents(t, env, id)

	task := env.Task(execution)
	config := filepath.Join(env.Runner.ExecutionDir(execution), "secrets", "vector.json")
	if b, _ := os.ReadFile(filepath.Join(dir, "args")); strings.TrimSpace(string(b)) != "--config "+config {
		t.Errorf("Vector started with %q, want --config %s", b, config)
	}
	var file struct {
		Sources    map[string]map[string]any `json:"sources"`
		Transforms map[string]map[string]any `json:"transforms"`
		Sinks      map[string]map[string]any `json:"sinks"`
	}
	b, err := os.ReadFile(filepath.Join(dir, "vector.json"))
	if err == nil {
		err = json.Unmarshal(b, &file)
	}
	if err != nil {
		t.Fatalf("the configuration that Vector got: %v", err)
	}
	if file.Sources["containers"]["type"] != "docker_logs" {
		t.Errorf("with a Docker program, Vector reads no containers: %v", file.Sources)
	}
	checkout := filepath.Join(env.Runner.Workspace(execution), task.Repository)
	if include, _ := file.Sources["files"]["include"].([]any); len(include) != 1 ||
		include[0] != filepath.Join(checkout, "log/test.log") {
		t.Errorf("Vector reads the files %v, want %s", file.Sources["files"]["include"], filepath.Join(checkout, "log/test.log"))
	}
	if source, _ := file.Transforms["run"]["source"].(string); !strings.Contains(source, `.run_id = "`+id+`"`) {
		t.Errorf("the Logs get no run_id %s: %q", id, source)
	}
	sink := file.Sinks["solidtrace"]
	if auth, _ := sink["auth"].(map[string]any); sink["uri"] != task.IngestURL+"/api/logs" || auth["token"] != runLogsKey {
		t.Errorf("Vector sends to %v with %v, want %s/api/logs with the Run secret", sink["uri"], sink["auth"], task.IngestURL)
	}
	if _, err := os.Stat(filepath.Join(dir, "term")); err != nil {
		t.Errorf("the end did not stop Vector with SIGTERM: %v", err)
	}
	if _, err := os.Stat(config); !os.IsNotExist(err) {
		t.Errorf("the configuration with the key is still on the machine: %v", err)
	}
	if got := logsKinds(events); !slices.Equal(got, []string{"logs_started", "logs_stopped"}) {
		t.Fatalf("the Run's logs events are %v, want logs_started and logs_stopped", got)
	}
	stopped := eventOf(t, events, "logs_stopped")
	checkFields(t, stopped, map[string]any{"execution.id": execution})
	if _, ok := stopped["logs.drain_seconds"].(float64); !ok || stopped["logs.reason"] != nil {
		t.Errorf("the logs_stopped event is %v, want logs.drain_seconds and no reason", stopped)
	}
}

func TestWithNoVectorProgramARunWithLogsIsDoneAndItsEventsSayWhy(t *testing.T) {
	env, ana := newEnv(t)
	env.Forge.Push("example/shop", "main", map[string]string{factoryFile(""): runLogsFile}, "The Run Logs")
	setRunSecret(t, env, "RUN_LOGS_KEY", runLogsKey)
	env.Runner.Agent(reportsDone()...)

	id := start(t, env, ana, "Fix the cart")
	execution := onlyExecution(t, waitFor(t, env, ana, id, dispatcherapi.StateDone)).ID
	events := endedEvents(t, env, id)

	if got := logsKinds(events); !slices.Equal(got, []string{"logs_not_sent"}) {
		t.Fatalf("the Run's logs events are %v, want logs_not_sent", got)
	}
	checkFields(t, eventOf(t, events, "logs_not_sent"), map[string]any{"execution.id": execution,
		"logs.reason": "the machine has no Vector program (WRAPPER_VECTOR is not set)"})
}

func TestARunWithNoLogsStartsNoVector(t *testing.T) {
	env, ana := newEnv(t)
	dir := useFakeVector(t, env)
	env.Runner.Agent(reportsDone()...)

	id := start(t, env, ana, "Fix the cart")
	waitFor(t, env, ana, id, dispatcherapi.StateDone)
	events := endedEvents(t, env, id)

	if _, err := os.Stat(filepath.Join(dir, "args")); err == nil {
		t.Errorf("Vector started for a Run whose Factory file has no [logs]")
	}
	if got := logsKinds(events); len(got) != 0 {
		t.Errorf("the Run has the logs events %v, want none", got)
	}
}

func TestATakeOverThatKeepsTheCheckoutStartsAVectorThatSendsNoLineOfTheExecutionBefore(t *testing.T) {
	env, ana := newEnv(t)
	env.Forge.Push("example/shop", "main", map[string]string{factoryFile(""): runLogsFile}, "The Run Logs")
	setRunSecret(t, env, "RUN_LOGS_KEY", runLogsKey)
	dir := useFakeVector(t, env)
	id := inToolCallRun(t, env, ana)

	takeOverCLI(t, env, ana, id)
	run, terminal := takeOverTerminal(t, env, ana, id)
	headless, takeOver := run.Executions[0], run.Executions[1]
	readFrom := func(execution string) any {
		t.Helper()
		var file struct {
			Sources map[string]map[string]any `json:"sources"`
		}
		path := filepath.Join(dir, execution+".json")
		waitUntil(t, "the Vector configuration of "+execution, func() bool {
			b, err := os.ReadFile(path)
			return err == nil && json.Unmarshal(b, &file) == nil
		})
		return file.Sources["files"]["read_from"]
	}
	if got := readFrom(headless.ID); got != "beginning" {
		t.Errorf("the Vector of the first Execution reads the files from the %v, want the beginning", got)
	}
	if got := readFrom(takeOver.ID); got != "end" {
		t.Errorf("the Vector of the take-over reads the kept files from the %v, want the end: "+
			"the lines that the Execution before sent go again", got)
	}
	leave(t, env, terminal)
	waitFor(t, env, ana, id, dispatcherapi.StateWaitingOnPerson)

	var started []any
	for _, ev := range eventsOf(env, id, "logs_started") {
		started = append(started, ev["execution.id"])
	}
	if !slices.Equal(started, []any{headless.ID, takeOver.ID}) {
		t.Errorf("the logs_started events are of the Executions %v, want %s and %s", started, headless.ID, takeOver.ID)
	}
}

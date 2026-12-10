package command_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/solidtrace/cli/command"
	"github.com/solidtrace/cli/credentials"
	"github.com/solidtrace/cli/dispatcherapi"
)

const attachCommand = "ssh -t agent-vm-x1 sudo -u agent hc attach take-over"

// fakeRun is a Dispatcher with one Run, r1. A POST (start, take-over)
// gets posted, and the nth read of r1 gets reads[n] (the last one after
// the end). sleep is the CLI's Sleep (nil: no wait).
type fakeRun struct {
	posted dispatcherapi.Run
	reads  []dispatcherapi.Run
	sleep  func(context.Context, time.Duration) error
}

// attachResult is what the CLI did: its exit code and output, and the
// attach commands that it ran, each with the count of reads of r1 before
// it.
type attachResult struct {
	code           int
	stdout, stderr string
	ran            []string
	readsBefore    []int
}

// run runs the CLI with args and --dispatcher. A nil exit means that the
// CLI has no terminal (no RunAttach); else the attach command exits with
// *exit.
func (f fakeRun) run(t *testing.T, exit *int, args ...string) attachResult {
	t.Helper()
	var mu sync.Mutex
	reads := 0
	dispatcher := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		var run dispatcherapi.Run
		switch {
		case r.Method == http.MethodPost:
			run = f.posted
		case r.Method == http.MethodGet && r.URL.Path == dispatcherapi.Path+"/runs/r1":
			mu.Lock()
			run = f.reads[min(reads, len(f.reads)-1)]
			reads++
			mu.Unlock()
		default:
			http.NotFound(w, r)
			return
		}
		run.ID, run.URL = "r1", queuedRunURL
		json.NewEncoder(w).Encode(run)
	}))
	t.Cleanup(dispatcher.Close)
	config := t.TempDir()
	if err := (credentials.Store{Dir: config}).Save(credentials.Credentials{InstanceURL: "https://console.example.com",
		AccessToken: "access", AccessTokenExpiresAt: time.Now().Add(time.Hour), RefreshToken: "refresh"}); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	var result attachResult
	env := command.Env{Stdout: &stdout, Stderr: &stderr, ConfigDir: config, HTTP: dispatcher.Client(), Now: time.Now,
		Sleep: noWait}
	if f.sleep != nil {
		env.Sleep = f.sleep
	}
	if exit != nil {
		env.RunAttach = func(command string) (int, error) {
			mu.Lock()
			defer mu.Unlock()
			result.ran = append(result.ran, command)
			result.readsBefore = append(result.readsBefore, reads)
			return *exit, nil
		}
	}
	result.code = command.Run(context.Background(), append(args, "--dispatcher", dispatcher.URL), env)
	result.stdout, result.stderr = stdout.String(), stderr.String()
	return result
}

func exitCode(n int) *int { return &n }

func takenOver(e dispatcherapi.Execution) dispatcherapi.Run {
	return dispatcherapi.Run{State: dispatcherapi.StateTakenOver, Reason: "taken over by ana@example.com",
		Executions: []dispatcherapi.Execution{{ID: "x0", State: dispatcherapi.ExecutionEnded}, e}}
}

var readyAt = time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)

func takeOverExecution(state string, ready bool) dispatcherapi.Execution {
	e := dispatcherapi.Execution{ID: "x1", State: state, VM: "agent-vm-x1", Attach: attachCommand,
		Form: dispatcherapi.FormInteractive}
	if ready {
		e.ReadyAt = &readyAt
	}
	return e
}

func TestTakeOverAttachesOnceWhenTheTerminalIsReady(t *testing.T) {
	f := fakeRun{posted: takenOver(takeOverExecution(dispatcherapi.ExecutionDispatched, false)),
		reads: []dispatcherapi.Run{takenOver(takeOverExecution(dispatcherapi.ExecutionRunning, false)),
			takenOver(takeOverExecution(dispatcherapi.ExecutionRunning, true))}}
	got := f.run(t, exitCode(0), "take-over", "r1")

	if got.code != 0 || len(got.ran) != 1 || got.ran[0] != attachCommand || got.readsBefore[0] != 2 {
		t.Fatalf("exit %d, ran %q after %v reads; want exit 0 and the command once, after the second read\n"+
			"stdout:\n%s\nstderr:\n%s", got.code, got.ran, got.readsBefore, got.stdout, got.stderr)
	}
	want := "Run r1 is taken over. Its Agent session continues in a terminal on agent-vm-x1.\n" +
		"Waiting until the terminal is ready (Ctrl-C stops the wait, not the take-over).\n" +
		"Attaching: " + attachCommand + "\n" +
		"\nYou left the terminal. The take-over goes on.\n" +
		"help[2]:\n  Run `solidtrace attach r1` to attach again\n" +
		"  Run `solidtrace hand-back r1 \"message\"` to give the Run back to the agent\n"
	if got.stdout != want {
		t.Errorf("stdout:\n%s\nwant:\n%s", got.stdout, want)
	}
}

func TestTakeOverOfAQueuedRunWaitsUntilItsTerminalIsReady(t *testing.T) {
	queued := dispatcherapi.Run{State: dispatcherapi.StateQueued, Reason: "queued for the take-over by ana@example.com"}
	f := fakeRun{posted: queued, reads: []dispatcherapi.Run{queued,
		{State: dispatcherapi.StateQueued, Reason: "waiting for a VM"},
		takenOver(takeOverExecution(dispatcherapi.ExecutionRunning, false)),
		takenOver(takeOverExecution(dispatcherapi.ExecutionRunning, true))}}
	got := f.run(t, exitCode(0), "take-over", "r1")

	if got.code != 0 || len(got.ran) != 1 || got.readsBefore[0] != 4 {
		t.Fatalf("exit %d, ran %q after %v reads; want the command once, after the fourth read\nstderr:\n%s",
			got.code, got.ran, got.readsBefore, got.stderr)
	}
	if !strings.HasPrefix(got.stdout, "Run r1 is queued for the take-over") ||
		strings.Count(got.stdout, "The Run is queued (waiting for a VM).\n") != 1 {
		t.Errorf("stdout:\n%s", got.stdout)
	}
}

func TestNoAttachAndNoTerminalPrintTheCommandAndRunNothing(t *testing.T) {
	f := fakeRun{posted: takenOver(takeOverExecution(dispatcherapi.ExecutionRunning, false)),
		reads: []dispatcherapi.Run{takenOver(takeOverExecution(dispatcherapi.ExecutionRunning, true))}}
	for name, got := range map[string]attachResult{
		"--no-attach": f.run(t, exitCode(0), "take-over", "--no-attach", "r1"),
		"no terminal": f.run(t, nil, "take-over", "r1"),
	} {
		want := "The terminal is ready.\nAttach with:\n  " + attachCommand + "\n"
		if got.code != 0 || len(got.ran) != 0 || !strings.Contains(got.stdout, want) ||
			strings.Contains(got.stdout, "Attaching") {
			t.Errorf("%s: exit %d, ran %q\nstdout:\n%s\nstderr:\n%s", name, got.code, got.ran, got.stdout, got.stderr)
		}
	}
}

func TestAnAttachCommandThatFailsGivesItsExitCodeAndTheCommand(t *testing.T) {
	f := fakeRun{posted: takenOver(takeOverExecution(dispatcherapi.ExecutionRunning, true))}
	f.reads = []dispatcherapi.Run{f.posted}
	got := f.run(t, exitCode(255), "take-over", "r1")

	want := "The attach command ended with exit code 255.\n  " + attachCommand + "\n"
	if got.code != 255 || got.stderr != want || strings.Contains(got.stdout, "You left") {
		t.Errorf("exit %d\nstdout:\n%s\nstderr:\n%s\nwant exit 255 and stderr:\n%s", got.code, got.stdout, got.stderr, want)
	}
}

func TestAnEmptyAttachCommandAsksForANewAgentImage(t *testing.T) {
	e := takeOverExecution(dispatcherapi.ExecutionRunning, false)
	e.Attach = ""
	f := fakeRun{posted: takenOver(e)}
	f.reads = []dispatcherapi.Run{f.posted}
	got := f.run(t, exitCode(0), "take-over", "r1")

	if got.code != 1 || len(got.ran) != 0 || !strings.Contains(got.stderr, "must bake the agent image again") {
		t.Errorf("exit %d, ran %q\nstderr:\n%s", got.code, got.ran, got.stderr)
	}
}

func TestTakeOverSaysThatTheRunGoesOnWhenTheWaitStops(t *testing.T) {
	f := fakeRun{posted: takenOver(takeOverExecution(dispatcherapi.ExecutionRunning, false)),
		sleep: func(context.Context, time.Duration) error { return context.Canceled }}
	f.reads = []dispatcherapi.Run{f.posted}
	got := f.run(t, exitCode(0), "take-over", "r1")

	want := "solidtrace take-over: the wait stopped, and the Run goes on.\n" + queuedRunURL + "\n"
	if got.code != 1 || len(got.ran) != 0 || got.stderr != want {
		t.Errorf("exit %d, ran %q, stderr %q; want 1, nothing, %q", got.code, got.ran, got.stderr, want)
	}
}

func shell(state string, ready bool) dispatcherapi.Run {
	e := takeOverExecution(state, ready)
	e.Attach = "ssh -t env-vm-x1 sudo -u agent hc attach shell"
	return dispatcherapi.Run{State: dispatcherapi.StateTakenOver, Kind: dispatcherapi.RunEnvironment,
		MachineKind: "env-asia-south1", Executions: []dispatcherapi.Execution{e}}
}

func TestEnvStartAttachesToTheShellWhenItIsReady(t *testing.T) {
	queued := dispatcherapi.Run{State: dispatcherapi.StateQueued, Kind: dispatcherapi.RunEnvironment,
		MachineKind: "env-asia-south1"}
	f := fakeRun{posted: queued, reads: []dispatcherapi.Run{shell(dispatcherapi.ExecutionRunning, false),
		shell(dispatcherapi.ExecutionRunning, true)}}
	got := f.run(t, exitCode(0), "env", "start", "--project", "shop", "--region", "asia-south1")

	if got.code != 0 || len(got.ran) != 1 || got.readsBefore[0] != 2 {
		t.Fatalf("exit %d, ran %q after %v reads; want the command once, after the second read\nstderr:\n%s",
			got.code, got.ran, got.readsBefore, got.stderr)
	}
	want := "\nYou left the shell. The dev environment goes on.\n" +
		"help[2]:\n  Run `solidtrace attach r1` to attach again\n  Run `solidtrace stop r1` to end it\n"
	if !strings.HasSuffix(got.stdout, want) {
		t.Errorf("stdout:\n%s\nwant the end:\n%s", got.stdout, want)
	}
}

func TestEnvStartSaysThatTheDevEnvironmentGoesOnWhenTheWaitStops(t *testing.T) {
	queued := dispatcherapi.Run{State: dispatcherapi.StateQueued, Kind: dispatcherapi.RunEnvironment}
	f := fakeRun{posted: queued, reads: []dispatcherapi.Run{queued},
		sleep: func(context.Context, time.Duration) error { return context.Canceled }}
	got := f.run(t, exitCode(0), "env", "start", "--project", "shop", "--region", "asia-south1")

	want := "solidtrace env start: the wait stopped, and the dev environment goes on.\n" + queuedRunURL + "\n"
	if got.code != 1 || len(got.ran) != 0 || got.stderr != want {
		t.Errorf("exit %d, ran %q, stderr %q; want 1, nothing, %q", got.code, got.ran, got.stderr, want)
	}
}

func TestAttachRefusesARunWithNoTerminalThatRuns(t *testing.T) {
	running := dispatcherapi.Run{State: dispatcherapi.StateRunning, Reason: "the agent works"}
	got := fakeRun{reads: []dispatcherapi.Run{running}}.run(t, exitCode(0), "attach", "r1")

	want := "solidtrace attach: the Run is running, not taken over (the agent works)\n"
	if got.code != 1 || len(got.ran) != 0 || got.stderr != want {
		t.Errorf("exit %d, ran %q, stderr %q; want 1, nothing, %q", got.code, got.ran, got.stderr, want)
	}
}

func TestAttachWaitsUntilTheShellIsReady(t *testing.T) {
	f := fakeRun{reads: []dispatcherapi.Run{shell(dispatcherapi.ExecutionRunning, false),
		shell(dispatcherapi.ExecutionRunning, false), shell(dispatcherapi.ExecutionRunning, true)}}
	got := f.run(t, exitCode(0), "attach", "r1")

	if got.code != 0 || len(got.ran) != 1 || got.readsBefore[0] != 3 {
		t.Fatalf("exit %d, ran %q after %v reads; want the command once, after the third read\nstderr:\n%s",
			got.code, got.ran, got.readsBefore, got.stderr)
	}
	if !strings.HasPrefix(got.stdout, "Waiting until the shell is ready (Ctrl-C stops the wait, not the dev environment).\n") {
		t.Errorf("stdout:\n%s", got.stdout)
	}
}

func TestEnvListSaysIfEachShellIsReady(t *testing.T) {
	ready, waiting := shell(dispatcherapi.ExecutionRunning, true), shell(dispatcherapi.ExecutionRunning, false)
	ready.ID, waiting.ID = "e1", "e2"
	code, stdout, stderr := dispatcherCLI(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(dispatcherapi.Runs{Runs: []dispatcherapi.Run{ready, waiting}})
	}, "env", "list")

	want := "environments[2]{id,kind,branch,state,ready}:\n" +
		"  e1,env-asia-south1,\"\",taken_over,yes\n  e2,env-asia-south1,\"\",taken_over,no\n"
	if code != 0 || !strings.HasPrefix(stdout, want) || strings.Contains(stdout, "hc attach") {
		t.Errorf("exit %d\nstdout:\n%s\nstderr:\n%s\nwant the start:\n%s", code, stdout, stderr, want)
	}
	if !strings.Contains(stdout, "Run `solidtrace attach <id>` to attach to a dev environment's shell") {
		t.Errorf("no attach help in:\n%s", stdout)
	}
}

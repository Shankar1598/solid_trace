package command_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/solidtrace/cli/command"
	"github.com/solidtrace/cli/credentials"
	"github.com/solidtrace/cli/dispatcherapi"
)

const attachCommand = "ssh -t agent-vm-x1 sudo -u agent hc attach take-over"

type fakeRun struct {
	posted    dispatcherapi.Run
	reads     []dispatcherapi.Run
	forbidden map[int]bool
	// noAnswer gives 503 to these reads.
	noAnswer  map[int]bool
	sleep     func(context.Context, time.Duration) error
	attachErr error
	// dispatcherURL is the URL that the CLI gets with --dispatcher. Each
	// request still goes to the fake Dispatcher.
	dispatcherURL string
	// proxied sends each request to the fake Dispatcher as to a proxy.
	proxied bool
	now     func() time.Time
	// width and rows are the size of the terminal (no terminal when width
	// is 0; 24 rows when rows is 0).
	width, rows int
	// others are the Runs other than r1, by id.
	others map[string]dispatcherapi.Run
	// unavailable are the ids of other Runs whose reads get 503.
	unavailable map[string]bool
}

type attachResult struct {
	code           int
	stdout, stderr string
	ran            []string
	readsBefore    []int
	reads          int
}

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
			n := reads
			reads++
			mu.Unlock()
			if f.forbidden[n] {
				http.Error(w, `{"error":"forbidden"}`, http.StatusForbidden)
				return
			}
			if f.noAnswer[n] {
				http.Error(w, `{"error":"unavailable"}`, http.StatusServiceUnavailable)
				return
			}
			run = f.reads[min(n, len(f.reads)-1)]
		case r.Method == http.MethodGet && f.unavailable[strings.TrimPrefix(r.URL.Path, dispatcherapi.Path+"/runs/")]:
			http.Error(w, `{"error":"unavailable"}`, http.StatusServiceUnavailable)
			return
		case r.Method == http.MethodGet && f.others[strings.TrimPrefix(r.URL.Path, dispatcherapi.Path+"/runs/")].State != "":
			id := strings.TrimPrefix(r.URL.Path, dispatcherapi.Path+"/runs/")
			other := f.others[id]
			other.ID = id
			json.NewEncoder(w).Encode(other)
			return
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
	client, dispatcherURL := dispatcher.Client(), dispatcher.URL
	if f.dispatcherURL != "" {
		dispatcherURL = f.dispatcherURL
		toFake := dispatcher.Client().Transport
		client.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
			r.URL.Host = dispatcher.Listener.Addr().String()
			return toFake.RoundTrip(r)
		})
	}
	if f.proxied {
		proxy, _ := url.Parse(dispatcher.URL)
		client.Transport = &http.Transport{Proxy: http.ProxyURL(proxy)}
	}
	env := command.Env{Stdout: &stdout, Stderr: &stderr, ConfigDir: config, HTTP: client, Now: time.Now,
		Sleep: noWait}
	if f.sleep != nil {
		env.Sleep = f.sleep
	}
	if f.now != nil {
		env.Now = f.now
	}
	if f.width > 0 {
		size := command.TerminalSize{Columns: f.width, Rows: f.rows}
		if size.Rows == 0 {
			size.Rows = 24
		}
		env.StdoutSize = func() command.TerminalSize { return size }
	}
	if exit != nil {
		env.RunAttach = func(command string) (int, error) {
			mu.Lock()
			defer mu.Unlock()
			result.ran = append(result.ran, command)
			result.readsBefore = append(result.readsBefore, reads)
			return *exit, f.attachErr
		}
	}
	result.code = command.Run(context.Background(), append(args, "--dispatcher", dispatcherURL), env)
	result.stdout, result.stderr, result.reads = stdout.String(), stderr.String(), reads
	return result
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func exitCode(n int) *int { return &n }

func takenOver(e dispatcherapi.Execution) dispatcherapi.Run {
	return dispatcherapi.Run{State: dispatcherapi.StateTakenOver, Reason: "taken over by ana@example.com",
		Executions: []dispatcherapi.Execution{{ID: "x0", State: dispatcherapi.ExecutionEnded}, e}}
}

var readyAt = time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)

func takeOverExecution(state string, ready bool) dispatcherapi.Execution {
	e := dispatcherapi.Execution{ID: "x1", State: state, VM: "agent-vm-x1", Attach: attachCommand,
		Terminal: dispatcherapi.TerminalTakeOver, Form: dispatcherapi.FormInteractive}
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
		"Waiting until the terminal is ready (Ctrl-C stops the wait, not the Run).\n" +
		"Attaching: " + attachCommand + "\n" + leftTheTerminal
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

func TestTakeOverOfARunningRunWithNoAttachOrNoTerminalPrintsTheCommandAtOnce(t *testing.T) {
	f := fakeRun{posted: takenOver(takeOverExecution(dispatcherapi.ExecutionDispatched, false)),
		reads: []dispatcherapi.Run{takenOver(takeOverExecution(dispatcherapi.ExecutionRunning, true))}}
	for name, got := range map[string]attachResult{
		"--no-attach": f.run(t, exitCode(0), "take-over", "--no-attach", "r1"),
		"no terminal": f.run(t, nil, "take-over", "r1"),
	} {
		want := "Run r1 is taken over. Its Agent session continues in a terminal on agent-vm-x1.\n" +
			"Attach with:\n  " + attachCommand + "\n" + queuedRunURL + "\n"
		if got.code != 0 || len(got.ran) != 0 || got.reads != 0 || !strings.HasPrefix(got.stdout, want) {
			t.Errorf("%s: exit %d, ran %q after %d reads\nstdout:\n%s\nstderr:\n%s\nwant exit 0, no read and the start:\n%s",
				name, got.code, got.ran, got.reads, got.stdout, got.stderr, want)
		}
	}
}

func TestTakeOverOfADoneRunWithNoAttachSaysThatItIsQueuedAtOnce(t *testing.T) {
	queued := dispatcherapi.Run{State: dispatcherapi.StateQueued, Reason: "queued for the take-over by ana@example.com"}
	got := fakeRun{posted: queued, reads: []dispatcherapi.Run{queued}}.run(t, exitCode(0), "take-over", "--no-attach", "r1")

	if got.code != 0 || len(got.ran) != 0 || got.reads != 0 ||
		!strings.HasPrefix(got.stdout, "Run r1 is queued for the take-over: a new Execution continues its Agent "+
			"session in a terminal.\n"+queuedRunURL+"\n") || strings.Contains(got.stdout, "Waiting") {
		t.Errorf("exit %d, ran %q after %d reads\nstdout:\n%s\nstderr:\n%s", got.code, got.ran, got.reads,
			got.stdout, got.stderr)
	}
}

func TestStartInteractiveWithNoAttachWaitsUntilTheRunStartsAndPrintsTheCommand(t *testing.T) {
	queued := dispatcherapi.Run{State: dispatcherapi.StateQueued, Reason: "queued to start in a terminal"}
	f := fakeRun{posted: queued, reads: []dispatcherapi.Run{queued,
		takenOver(takeOverExecution(dispatcherapi.ExecutionDispatched, false)),
		takenOver(takeOverExecution(dispatcherapi.ExecutionRunning, true))}}
	got := f.run(t, exitCode(0), "start", "--project", "shop", "--interactive", "--no-attach", "Fix the cart")

	want := "Run r1 is taken over. Its Agent session starts in a terminal on agent-vm-x1.\n" +
		"Attach with:\n  " + attachCommand + "\n"
	if got.code != 0 || len(got.ran) != 0 || got.reads != 2 || !strings.Contains(got.stdout, want) {
		t.Errorf("exit %d, ran %q after %d reads\nstdout:\n%s\nstderr:\n%s\nwant exit 0 after 2 reads, and:\n%s",
			got.code, got.ran, got.reads, got.stdout, got.stderr, want)
	}
}

func TestEnvStartWithNoAttachWaitsUntilTheShellIsReadyAndPrintsTheCommand(t *testing.T) {
	queued := dispatcherapi.Run{State: dispatcherapi.StateQueued, Kind: dispatcherapi.RunEnvironment,
		MachineKind: "env-asia-south1"}
	f := fakeRun{posted: queued, reads: []dispatcherapi.Run{shell(dispatcherapi.ExecutionRunning, false),
		shell(dispatcherapi.ExecutionRunning, true)}}
	got := f.run(t, exitCode(0), "env", "start", "--project", "shop", "--region", "asia-south1", "--no-attach")

	want := "Waiting until the shell is ready (Ctrl-C stops the wait, not the dev environment).\n" +
		"Dev environment r1 is ready on agent-vm-x1.\nAttach with:\n  ssh -t env-vm-x1 sudo -u agent hc attach shell\n"
	if got.code != 0 || len(got.ran) != 0 || got.reads != 2 || !strings.Contains(got.stdout, want) {
		t.Errorf("exit %d, ran %q after %d reads\nstdout:\n%s\nstderr:\n%s\nwant exit 0 after 2 reads, and:\n%s",
			got.code, got.ran, got.reads, got.stdout, got.stderr, want)
	}
}

func TestEnvStartSaysWhatFreshDoesAndThatTheDataDiskStaysAfterTheEnd(t *testing.T) {
	_, help, _ := cli(t, "env", "start", "--help")
	if help = strings.Join(strings.Fields(help), " "); !strings.Contains(help, "With --fresh, it starts on a new "+
		"empty data disk and restores nothing; the old data disk stays until its delete time.") {
		t.Errorf("solidtrace env start --help does not say what --fresh does:\n%s", help)
	}
	f := fakeRun{posted: dispatcherapi.Run{State: dispatcherapi.StateQueued, Kind: dispatcherapi.RunEnvironment,
		MachineKind: "env-asia-south1"}, reads: []dispatcherapi.Run{shell(dispatcherapi.ExecutionRunning, true)}}
	got := f.run(t, exitCode(0), "env", "start", "--project", "shop", "--region", "asia-south1", "--no-attach")
	if out := strings.Join(strings.Fields(got.stdout), " "); got.code != 0 || !strings.Contains(out,
		"Run `solidtrace stop r1` to end it: the work that you did not commit is saved, and the checkout, the home "+
			"and the Docker data stay on its data disk") {
		t.Errorf("exit %d\nstdout:\n%s\nwant the line that the data disk stays", got.code, got.stdout)
	}
}

func TestAttachWithNoAttachPrintsTheCommandAtOnceOrSaysThatItIsNotKnownYet(t *testing.T) {
	for _, c := range []struct {
		name string
		run  dispatcherapi.Run
		want string
	}{
		{"ready", takenOver(takeOverExecution(dispatcherapi.ExecutionRunning, true)),
			"The terminal is ready.\nAttach with:\n  " + attachCommand + "\n"},
		{"not ready", takenOver(takeOverExecution(dispatcherapi.ExecutionRunning, false)),
			"The terminal is not ready yet.\nAttach with:\n  " + attachCommand + "\n"},
		{"dispatched", takenOver(takeOverExecution(dispatcherapi.ExecutionDispatched, false)),
			"The attach command of Run r1 is not known yet: its Execution does not run yet.\n"},
		{"queued", dispatcherapi.Run{State: dispatcherapi.StateQueued, Kind: dispatcherapi.RunEnvironment},
			"The attach command of dev environment r1 is not known yet: its Execution does not run yet.\n"},
	} {
		for how, got := range map[string]attachResult{
			"--no-attach": fakeRun{reads: []dispatcherapi.Run{c.run}}.run(t, exitCode(0), "attach", "--no-attach", "r1"),
			"no terminal": fakeRun{reads: []dispatcherapi.Run{c.run}}.run(t, nil, "attach", "r1"),
		} {
			if got.code != 0 || len(got.ran) != 0 || got.reads != 1 || !strings.HasPrefix(got.stdout, c.want) {
				t.Errorf("%s, %s: exit %d, ran %q after %d reads\nstdout:\n%s\nstderr:\n%s\nwant the start:\n%s",
					c.name, how, got.code, got.ran, got.reads, got.stdout, got.stderr, c.want)
			}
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

func TestAnEmptyAttachCommandSaysThatTheImageOrTheExecutionIsOlderThanTheDispatcher(t *testing.T) {
	e := takeOverExecution(dispatcherapi.ExecutionRunning, false)
	e.Attach, e.Terminal = "", ""
	f := fakeRun{posted: takenOver(e)}
	f.reads = []dispatcherapi.Run{f.posted}
	got := f.run(t, exitCode(0), "take-over", "r1")

	want := "solidtrace take-over: the Dispatcher has no attach command for the terminal. The agent image is older " +
		"than the Dispatcher (the operator must bake the agent image again), or the Run started before the " +
		"Dispatcher's upgrade.\n"
	if got.code != 1 || len(got.ran) != 0 || got.stderr != want {
		t.Errorf("exit %d, ran %q\nstderr:\n%s\nwant:\n%s", got.code, got.ran, got.stderr, want)
	}
}

// olderDispatcherTakeOver is what a Dispatcher from before the Terminal
// field gives for a take-over: the command that its wrapper sent, and no
// ready time, because that wrapper reports no StepReady for a take-over.
func olderDispatcherTakeOver() dispatcherapi.Run {
	e := takeOverExecution(dispatcherapi.ExecutionRunning, false)
	e.Attach, e.Terminal = "ssh agent-vm-x1 sudo -u agent hc connect", ""
	return takenOver(e)
}

const olderDispatcherLine = "The Dispatcher is older than this CLI. This CLI runs only an attach command from a " +
	"Dispatcher of its release, so it does not run this one:\n  ssh agent-vm-x1 sudo -u agent hc connect\n"

func TestTakeOverOnAnOlderDispatcherPrintsItsAttachCommandAndDoesNotRunItOrWait(t *testing.T) {
	polls := 0
	f := fakeRun{posted: olderDispatcherTakeOver(), reads: []dispatcherapi.Run{olderDispatcherTakeOver()},
		sleep: func(context.Context, time.Duration) error {
			if polls++; polls > 100 {
				return context.Canceled
			}
			return nil
		}}
	for how, got := range map[string]attachResult{
		"take-over":   f.run(t, exitCode(0), "take-over", "r1"),
		"attach":      f.run(t, exitCode(0), "attach", "r1"),
		"--no-attach": f.run(t, exitCode(0), "attach", "--no-attach", "r1"),
	} {
		if got.code != 0 || len(got.ran) != 0 || !strings.HasSuffix(got.stdout, olderDispatcherLine) || got.stderr != "" {
			t.Errorf("%s: exit %d, ran %q\nstdout:\n%s\nstderr:\n%s\nwant exit 0, no command run, and the end:\n%s",
				how, got.code, got.ran, got.stdout, got.stderr, olderDispatcherLine)
		}
	}
	if polls != 0 {
		t.Errorf("the CLI waited %d polls for a ready time that an older wrapper never sends", polls)
	}
	got := f.run(t, exitCode(0), "take-over", "--no-attach", "r1")
	if got.code != 0 || len(got.ran) != 0 || !strings.Contains(got.stdout, olderDispatcherLine) ||
		strings.Contains(got.stdout, "Attach with") {
		t.Errorf("take-over --no-attach: exit %d\nstdout:\n%s\nwant the line:\n%s", got.code, got.stdout, olderDispatcherLine)
	}
}

func TestEnvStartOnAnOlderDispatcherDoesNotRunItsAttachCommand(t *testing.T) {
	older := shell(dispatcherapi.ExecutionRunning, true)
	older.Executions[0].Attach, older.Executions[0].Terminal = "ssh agent-vm-x1 sudo -u agent hc connect", ""
	f := fakeRun{posted: older, reads: []dispatcherapi.Run{older}}
	for how, got := range map[string]attachResult{
		"attach":      f.run(t, exitCode(0), "env", "start", "--region", "asia-south1", "--project", "shop"),
		"--no-attach": f.run(t, exitCode(0), "env", "start", "--region", "asia-south1", "--project", "shop", "--no-attach"),
	} {
		if got.code != 0 || len(got.ran) != 0 || !strings.HasSuffix(got.stdout, olderDispatcherLine) {
			t.Errorf("%s: exit %d, ran %q\nstdout:\n%s\nstderr:\n%s", how, got.code, got.ran, got.stdout, got.stderr)
		}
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
	e.Attach, e.Terminal = "ssh -t env-vm-x1 sudo -u agent hc attach shell", dispatcherapi.TerminalShell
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
	ready.DataDisk = &dispatcherapi.DataDisk{Name: "data-e0", Run: "e0"}
	code, stdout, stderr := dispatcherCLI(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(dispatcherapi.Runs{Runs: []dispatcherapi.Run{ready, waiting}})
	}, "env", "list")

	want := "environments[2]{id,kind,branch,state,ready,data_disk}:\n" +
		"  e1,env-asia-south1,\"\",taken_over,yes,data-e0\n  e2,env-asia-south1,\"\",taken_over,no,\"\"\n"
	if code != 0 || !strings.HasPrefix(stdout, want) || strings.Contains(stdout, "hc attach") {
		t.Errorf("exit %d\nstdout:\n%s\nstderr:\n%s\nwant the start:\n%s", code, stdout, stderr, want)
	}
	if !strings.Contains(stdout, "Run `solidtrace attach <id>` to attach to a dev environment's shell") ||
		!strings.Contains(stdout, "stay on the data disk after the end") {
		t.Errorf("no attach help or data disk help in:\n%s", stdout)
	}
}

func TestAfterTheAgentSessionEndsTheCLISaysHowTheRunEndedAndNotToAttachAgain(t *testing.T) {
	ready := takenOver(takeOverExecution(dispatcherapi.ExecutionRunning, true))
	done := dispatcherapi.Run{State: dispatcherapi.StateWaitingOnPerson, Reason: "the take-over ended with no report",
		Executions: []dispatcherapi.Execution{{ID: "x0", State: dispatcherapi.ExecutionEnded},
			takeOverExecution(dispatcherapi.ExecutionEnded, true)}}
	got := fakeRun{reads: []dispatcherapi.Run{ready, done}}.run(t, exitCode(0), "attach", "r1")

	want := "\nThe take-over ended. Run r1 is waiting_on_person (the take-over ended with no report).\n" +
		queuedRunURL + "\n"
	if got.code != 0 || len(got.ran) != 1 || !strings.HasSuffix(got.stdout, want) ||
		strings.Contains(got.stdout, "You left") || strings.Contains(got.stdout, "attach again") {
		t.Errorf("exit %d, ran %q\nstdout:\n%s\nstderr:\n%s\nwant the end:\n%s", got.code, got.ran, got.stdout,
			got.stderr, want)
	}
}

func TestAfterTheShellEndsTheCLISaysThatTheDevEnvironmentEnded(t *testing.T) {
	stopped := shell(dispatcherapi.ExecutionEnded, true)
	stopped.State, stopped.Reason = dispatcherapi.StateStopped, "the shell ended"
	got := fakeRun{reads: []dispatcherapi.Run{shell(dispatcherapi.ExecutionRunning, true), stopped}}.run(t,
		exitCode(0), "attach", "r1")

	want := "\nThe dev environment ended. Run r1 is stopped (the shell ended).\n" + queuedRunURL + "\n"
	if got.code != 0 || !strings.HasSuffix(got.stdout, want) || strings.Contains(got.stdout, "You left") {
		t.Errorf("exit %d\nstdout:\n%s\nwant the end:\n%s", got.code, got.stdout, want)
	}
}

const leftTheTerminal = "\nThe terminal closed. If you left it (Ctrl-\\), the take-over goes on. If you exited the " +
	"Agent session, the take-over ends.\n" +
	"help[3]:\n  Run `solidtrace attach r1` to attach again, if you left the terminal\n" +
	"  Run `solidtrace runs get r1` to see if the take-over ended\n" +
	"  Run `solidtrace hand-back r1 \"message\"` to give the Run back to the agent\n"

func TestWhenTheTakeOverStillRunsSecondsAfterTheAttachTheCLISaysBothWaysTheTerminalCanClose(t *testing.T) {
	ready := takenOver(takeOverExecution(dispatcherapi.ExecutionRunning, true))
	sleeps := 0
	got := fakeRun{reads: []dispatcherapi.Run{ready}, sleep: func(context.Context, time.Duration) error {
		sleeps++
		return nil
	}}.run(t, exitCode(0), "attach", "r1")

	if got.code != 0 || got.reads != 5 || sleeps != 3 || !strings.HasSuffix(got.stdout, leftTheTerminal) {
		t.Errorf("exit %d after %d reads and %d sleeps\nstdout:\n%s\nwant 4 reads one second apart after the attach, "+
			"and the end:\n%s", got.code, got.reads, sleeps, got.stdout, leftTheTerminal)
	}
}

func TestWhenTheReadsAfterTheAttachFailTheCLISaysBothWaysTheTerminalCanClose(t *testing.T) {
	ready := takenOver(takeOverExecution(dispatcherapi.ExecutionRunning, true))
	got := fakeRun{reads: []dispatcherapi.Run{ready}, forbidden: map[int]bool{1: true, 2: true, 3: true, 4: true}}.run(t,
		exitCode(0), "attach", "r1")

	if got.code != 0 || got.reads != 5 || !strings.HasSuffix(got.stdout, leftTheTerminal) {
		t.Errorf("exit %d after %d reads\nstdout:\n%s\nstderr:\n%s", got.code, got.reads, got.stdout, got.stderr)
	}
}

func TestWhenTheTakeOverEndsSecondsAfterTheAttachTheCLISaysHowTheRunEnded(t *testing.T) {
	ready := takenOver(takeOverExecution(dispatcherapi.ExecutionRunning, true))
	done := dispatcherapi.Run{State: dispatcherapi.StateWaitingOnPerson, Reason: "the take-over ended with no report",
		Executions: []dispatcherapi.Execution{{ID: "x0", State: dispatcherapi.ExecutionEnded},
			takeOverExecution(dispatcherapi.ExecutionEnded, true)}}
	got := fakeRun{reads: []dispatcherapi.Run{ready, ready, ready, done}}.run(t, exitCode(0), "attach", "r1")

	want := "\nThe take-over ended. Run r1 is waiting_on_person (the take-over ended with no report).\n" +
		queuedRunURL + "\n"
	if got.code != 0 || got.reads != 4 || !strings.HasSuffix(got.stdout, want) || strings.Contains(got.stdout, "Ctrl-\\") {
		t.Errorf("exit %d after %d reads\nstdout:\n%s\nwant the end:\n%s", got.code, got.reads, got.stdout, want)
	}
}

func TestAfterAVMLossTheCLISaysThatTheDevEnvironmentGoesOn(t *testing.T) {
	back := dispatcherapi.Run{State: dispatcherapi.StateQueued, Kind: dispatcherapi.RunEnvironment,
		Reason:     "waiting for the VM to come back (preempted)",
		Executions: []dispatcherapi.Execution{takeOverExecution(dispatcherapi.ExecutionEnded, true)}}
	got := fakeRun{reads: []dispatcherapi.Run{shell(dispatcherapi.ExecutionRunning, true), back}}.run(t,
		exitCode(0), "attach", "r1")

	want := "\nThe dev environment goes on. Run r1 is queued (waiting for the VM to come back (preempted)).\n" +
		queuedRunURL + "\nhelp[2]:\n  Run `solidtrace attach r1` to attach again\n  Run `solidtrace stop r1` to end it\n"
	if got.code != 0 || !strings.HasSuffix(got.stdout, want) || strings.Contains(got.stdout, "ended") {
		t.Errorf("exit %d\nstdout:\n%s\nwant the end:\n%s", got.code, got.stdout, want)
	}
}

func TestAnAttachCommandThatCannotStartGivesTheErrorAndExit1(t *testing.T) {
	ready := takenOver(takeOverExecution(dispatcherapi.ExecutionRunning, true))
	got := fakeRun{reads: []dispatcherapi.Run{ready}, attachErr: errors.New("exec: /bin/sh: no such file")}.run(t,
		exitCode(0), "attach", "r1")

	want := "solidtrace attach: exec: /bin/sh: no such file\n"
	if got.code != 1 || got.stderr != want || strings.Contains(got.stdout, "You left") {
		t.Errorf("exit %d\nstdout:\n%s\nstderr:\n%s\nwant exit 1 and stderr:\n%s", got.code, got.stdout, got.stderr, want)
	}
}

func TestAttachTakesOneRunIDOnly(t *testing.T) {
	got := fakeRun{reads: []dispatcherapi.Run{{}}}.run(t, exitCode(0), "attach", "r1", "r2")

	if got.code != 2 || !strings.HasPrefix(got.stderr, "solidtrace attach: give one RUN_ID\n") || got.reads != 0 {
		t.Errorf("exit %d after %d reads, stderr %q", got.code, got.reads, got.stderr)
	}
}

func TestAttachGivesTheErrorWhenItCannotReadTheRun(t *testing.T) {
	got := fakeRun{reads: []dispatcherapi.Run{{}}, forbidden: map[int]bool{0: true}}.run(t, exitCode(0), "attach", "r1")

	if got.code != 1 || len(got.ran) != 0 || !strings.HasPrefix(got.stderr, "solidtrace attach: ") ||
		!strings.Contains(got.stderr, "403") {
		t.Errorf("exit %d, ran %q, stderr %q; want 1, nothing and the 403", got.code, got.ran, got.stderr)
	}
}

func TestAttachToAReadyTerminalAttachesWithNoWait(t *testing.T) {
	got := fakeRun{reads: []dispatcherapi.Run{takenOver(takeOverExecution(dispatcherapi.ExecutionRunning, true))}}.run(t,
		exitCode(0), "attach", "r1")

	if got.code != 0 || len(got.ran) != 1 || got.readsBefore[0] != 1 ||
		!strings.HasPrefix(got.stdout, "Attaching: "+attachCommand+"\n") {
		t.Errorf("exit %d, ran %q after %v reads\nstdout:\n%s", got.code, got.ran, got.readsBefore, got.stdout)
	}
}

const plainHTTPWhy = "The Dispatcher is reached over plain http on another network or through a proxy, so this " +
	"CLI does not run a command that it got that way. Use an https Dispatcher URL (--dispatcher), or the tailnet " +
	"with no proxy (NO_PROXY). The attach command:\n  " + attachCommand + "\n"

func TestOverPlainHTTPToAnotherNetworkTheCLIPrintsTheAttachCommandAndDoesNotRunIt(t *testing.T) {
	const why = plainHTTPWhy
	ready := takenOver(takeOverExecution(dispatcherapi.ExecutionRunning, true))
	f := fakeRun{posted: ready, reads: []dispatcherapi.Run{ready}, dispatcherURL: "http://192.0.2.10:7600"}
	for how, got := range map[string]attachResult{
		"take-over": f.run(t, exitCode(0), "take-over", "r1"),
		"attach":    f.run(t, exitCode(0), "attach", "r1"),
	} {
		if got.code != 0 || len(got.ran) != 0 || !strings.HasSuffix(got.stdout, why) || got.stderr != "" {
			t.Errorf("%s: exit %d, ran %q\nstdout:\n%s\nstderr:\n%s\nwant exit 0, no command run, and the end:\n%s",
				how, got.code, got.ran, got.stdout, got.stderr, why)
		}
	}
	f.dispatcherURL = "http://100.101.102.103:7600"
	if got := f.run(t, exitCode(0), "attach", "r1"); len(got.ran) != 1 || got.ran[0] != attachCommand {
		t.Errorf("over the tailnet the CLI ran %q, want the attach command\nstdout:\n%s", got.ran, got.stdout)
	}
}

func TestOverPlainHTTPToTheTailnetThroughAProxyTheCLIPrintsTheAttachCommandAndDoesNotRunIt(t *testing.T) {
	ready := takenOver(takeOverExecution(dispatcherapi.ExecutionRunning, true))
	got := fakeRun{reads: []dispatcherapi.Run{ready}, dispatcherURL: "http://100.101.102.103:7600", proxied: true}.run(t,
		exitCode(0), "attach", "r1")

	if got.code != 0 || len(got.ran) != 0 || !strings.HasSuffix(got.stdout, plainHTTPWhy) || got.stderr != "" {
		t.Errorf("exit %d, ran %q\nstdout:\n%s\nstderr:\n%s\nwant exit 0, no command run, and the end:\n%s",
			got.code, got.ran, got.stdout, got.stderr, plainHTTPWhy)
	}
}

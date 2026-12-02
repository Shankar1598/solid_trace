package command_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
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

// The wait of 'solidtrace start --interactive' until the Run's Execution
// runs, against a Dispatcher that answers the start with a queued Run and
// each read of it with the next Run of reads (the last one again after
// the end).

const queuedRunURL = "https://console.example.com/acme/runs/r1"

// startInteractive runs 'solidtrace start --interactive' signed in, with
// sleep as the CLI's wait between two reads, and gives its exit code,
// stdout and stderr.
func startInteractive(t *testing.T, sleep func(context.Context, time.Duration) error,
	reads ...dispatcherapi.Run) (int, string, string) {
	t.Helper()
	return startInteractiveWith(t, sleep, nil, reads...)
}

// startInteractiveWith is startInteractive, with fail to answer the read n
// (from 0) in place of its Run when fail gives true.
func startInteractiveWith(t *testing.T, sleep func(context.Context, time.Duration) error,
	fail func(w http.ResponseWriter, n int) bool, reads ...dispatcherapi.Run) (int, string, string) {
	t.Helper()
	queued := dispatcherapi.Run{ID: "r1", State: dispatcherapi.StateQueued, URL: queuedRunURL,
		Reason: "queued to start in a terminal for ana@example.com"}
	var mu sync.Mutex
	n := 0
	dispatcher := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == dispatcherapi.Path+"/runs":
			w.WriteHeader(http.StatusCreated)
			json.NewEncoder(w).Encode(queued)
		case r.Method == http.MethodGet && r.URL.Path == dispatcherapi.Path+"/runs/r1":
			mu.Lock()
			read := n
			n++
			mu.Unlock()
			if fail != nil && fail(w, read) {
				return
			}
			run := reads[min(read, len(reads)-1)]
			run.ID, run.URL = "r1", queuedRunURL
			json.NewEncoder(w).Encode(run)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(dispatcher.Close)
	config := t.TempDir()
	if err := (credentials.Store{Dir: config}).Save(credentials.Credentials{InstanceURL: "https://console.example.com",
		AccessToken: "access", AccessTokenExpiresAt: time.Now().Add(time.Hour), RefreshToken: "refresh"}); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	code := command.Run(context.Background(), []string{"start", "--dispatcher", dispatcher.URL, "--project", "shop",
		"--interactive", "Fix the cart"}, command.Env{Stdout: &stdout, Stderr: &stderr, ConfigDir: config,
		HTTP: dispatcher.Client(), Now: time.Now, Sleep: sleep})
	return code, stdout.String(), stderr.String()
}

func noWait(context.Context, time.Duration) error { return nil }

// A Run that leaves queued for a state other than taken over, such as a
// stop while it waits for a machine: the command fails with the state and
// its reason, and prints no attach command. Each new reason of the queued
// Run is printed once.
func TestStartInteractiveFailsWhenTheRunIsNotTakenOver(t *testing.T) {
	waiting := dispatcherapi.Run{State: dispatcherapi.StateQueued, Reason: "waiting for a VM"}
	code, stdout, stderr := startInteractive(t, noWait, waiting, waiting,
		dispatcherapi.Run{State: dispatcherapi.StateStopped, Reason: "stopped by ben@example.com"})

	if code != 1 || stderr != "solidtrace start: the Run is stopped, not taken over (stopped by ben@example.com)\n" {
		t.Errorf("exit %d, stderr %q; want 1 and the state with its reason", code, stderr)
	}
	if strings.Count(stdout, "The Run is queued (waiting for a VM).\n") != 1 {
		t.Errorf("the new reason is not printed once:\n%s", stdout)
	}
	if strings.Contains(stdout, "queued (queued to start") || strings.Contains(stdout, "Attach with:") {
		t.Errorf("the output has the first reason again, or an attach command:\n%s", stdout)
	}
}

// A taken-over Run: the command prints the machine and the attach command
// of the take-over Execution.
func TestStartInteractivePrintsTheAttachCommandWhenTheRunIsTakenOver(t *testing.T) {
	code, stdout, stderr := startInteractive(t, noWait, dispatcherapi.Run{State: dispatcherapi.StateTakenOver,
		Executions: []dispatcherapi.Execution{{ID: "x1", VM: "agent-vm-x1", Attach: "ssh agent-vm-x1 -t hc connect"}}})

	want := "Run r1 is taken over. Its Agent session starts in a terminal on agent-vm-x1.\n" +
		"Attach with:\n  ssh agent-vm-x1 -t hc connect\n"
	if code != 0 || !strings.Contains(stdout, want) {
		t.Errorf("exit %d\nstdout:\n%s\nstderr:\n%s\nwant:\n%s", code, stdout, stderr, want)
	}
}

// A stopped wait (Ctrl-C cancels the context) ends the command at once,
// and says that the Run goes on.
func TestStartInteractiveStopsTheWaitWhenItsContextEnds(t *testing.T) {
	code, stdout, stderr := startInteractive(t, func(context.Context, time.Duration) error { return context.Canceled },
		dispatcherapi.Run{State: dispatcherapi.StateQueued})

	if code != 1 || stderr != "solidtrace start: the wait stopped, and the Run goes on.\n"+queuedRunURL+"\n" {
		t.Errorf("exit %d, stderr %q", code, stderr)
	}
	if strings.Contains(stdout, "Attach with:") {
		t.Errorf("the output has an attach command:\n%s", stdout)
	}
}

// A read with no answer, or with a server error, does not end the wait: a
// restart of the Dispatcher gives some of them.
func TestStartInteractiveWaitsThroughReadsWithNoAnswer(t *testing.T) {
	code, stdout, stderr := startInteractiveWith(t, noWait, func(w http.ResponseWriter, n int) bool {
		switch n {
		case 0:
			panic(http.ErrAbortHandler)
		case 1:
			w.WriteHeader(http.StatusBadGateway)
		case 2:
			w.Header().Set("Content-Length", "100")
			w.Write([]byte("{"))
		}
		return n < 3
	}, dispatcherapi.Run{State: dispatcherapi.StateTakenOver,
		Executions: []dispatcherapi.Execution{{ID: "x1", VM: "agent-vm-x1", Attach: "ssh agent-vm-x1 -t hc connect"}}})

	if code != 0 || !strings.Contains(stdout, "Attach with:\n  ssh agent-vm-x1 -t hc connect\n") {
		t.Errorf("exit %d\nstdout:\n%s\nstderr:\n%s\nwant the attach command", code, stdout, stderr)
	}
}

// A failure that lasts, or that a new read does not help, ends the wait:
// the command gives the error, and says that the Run goes on.
func TestStartInteractiveSaysThatTheRunGoesOnWhenItCannotReadIt(t *testing.T) {
	for status, reads := range map[int]int{http.StatusServiceUnavailable: 30, http.StatusForbidden: 1} {
		got := 0
		code, _, stderr := startInteractiveWith(t, noWait, func(w http.ResponseWriter, n int) bool {
			got = n + 1
			w.WriteHeader(status)
			return true
		})

		want := fmt.Sprintf("solidtrace start: the Dispatcher answered %d\n", status) +
			"solidtrace start: the wait stopped, and the Run goes on.\n" + queuedRunURL + "\n"
		if code != 1 || stderr != want || got != reads {
			t.Errorf("%d: exit %d after %d reads, stderr %q; want 1 after %d reads, %q", status, code, got, stderr, reads, want)
		}
	}
}

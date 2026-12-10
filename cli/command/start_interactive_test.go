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

const queuedRunURL = "https://console.example.com/acme/runs/r1"

func startInteractive(t *testing.T, sleep func(context.Context, time.Duration) error,
	reads ...dispatcherapi.Run) (int, string, string) {
	t.Helper()
	return startInteractiveWith(t, sleep, nil, reads...)
}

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

func TestStartInteractiveAttachesWhenTheTerminalIsReady(t *testing.T) {
	queued := dispatcherapi.Run{State: dispatcherapi.StateQueued, Reason: "queued to start in a terminal"}
	f := fakeRun{posted: queued, reads: []dispatcherapi.Run{queued,
		takenOver(takeOverExecution(dispatcherapi.ExecutionRunning, false)),
		takenOver(takeOverExecution(dispatcherapi.ExecutionRunning, true))}}
	got := f.run(t, exitCode(0), "start", "--project", "shop", "--interactive", "Fix the cart")

	if got.code != 0 || len(got.ran) != 1 || got.ran[0] != attachCommand || got.readsBefore[0] != 3 {
		t.Fatalf("exit %d, ran %q after %v reads; want the command once, after the third read\nstderr:\n%s",
			got.code, got.ran, got.readsBefore, got.stderr)
	}
	if !strings.Contains(got.stdout, "You left the terminal. The take-over goes on.\n") {
		t.Errorf("stdout:\n%s", got.stdout)
	}
}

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
	}, takenOver(takeOverExecution(dispatcherapi.ExecutionRunning, true)))

	if code != 0 || !strings.Contains(stdout, "Attach with:\n  "+attachCommand+"\n") {
		t.Errorf("exit %d\nstdout:\n%s\nstderr:\n%s\nwant the attach command", code, stdout, stderr)
	}
}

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

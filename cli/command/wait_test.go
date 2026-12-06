package command_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/solidtrace/cli/command"
	"github.com/solidtrace/cli/credentials"
	"github.com/solidtrace/cli/dispatcherapi"
)

// 'solidtrace wait' against a Dispatcher that answers the read n (from 0)
// of each Run with that Run's reads[n] (the last one again after the end),
// or with fail when it gives true.

type waitDispatcher struct {
	reads map[string][]dispatcherapi.Run
	fail  func(w http.ResponseWriter, id string, n int) bool

	mu    sync.Mutex
	count map[string]int
}

func (d *waitDispatcher) requests(id string) int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.count[id]
}

// wait runs 'solidtrace wait' signed in, with args after the command's
// name and sleep as the CLI's wait between two reads, and gives its exit
// code, stdout and stderr.
func (d *waitDispatcher) wait(t *testing.T, sleep func(context.Context, time.Duration) error,
	args ...string) (int, string, string) {
	t.Helper()
	d.count = map[string]int{}
	dispatcher := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, ok := strings.CutPrefix(r.URL.Path, dispatcherapi.Path+"/runs/")
		reads := d.reads[id]
		if r.Method != http.MethodGet || !ok || len(reads) == 0 {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusNotFound)
			json.NewEncoder(w).Encode(dispatcherapi.Problem{Error: "no Run " + id + " in this Organization"})
			return
		}
		d.mu.Lock()
		n := d.count[id]
		d.count[id]++
		d.mu.Unlock()
		if d.fail != nil && d.fail(w, id, n) {
			return
		}
		run := reads[min(n, len(reads)-1)]
		run.ID, run.URL = id, "https://console.example.com/acme/runs/"+id
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(run)
	}))
	t.Cleanup(dispatcher.Close)
	config := t.TempDir()
	if err := (credentials.Store{Dir: config}).Save(credentials.Credentials{InstanceURL: "https://console.example.com",
		AccessToken: "access", AccessTokenExpiresAt: time.Now().Add(time.Hour), RefreshToken: "refresh"}); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	code := command.Run(context.Background(), append([]string{"wait", "--dispatcher", dispatcher.URL}, args...),
		command.Env{Stdout: &stdout, Stderr: &stderr, ConfigDir: config, HTTP: dispatcher.Client(), Now: time.Now,
			Sleep: sleep})
	return code, stdout.String(), stderr.String()
}

func runIn(state string) dispatcherapi.Run { return dispatcherapi.Run{State: state} }

// Each state that ends the wait ends it at the first read: the wait looks
// at the state, not at a change. A closed Run ends it in any state.
func TestWaitEndsAtOnceForARunThatAlreadyWaitsOrEnded(t *testing.T) {
	closed := time.Date(2026, 12, 1, 9, 30, 0, 0, time.UTC)
	for name, run := range map[string]dispatcherapi.Run{
		"waiting_on_person": runIn(dispatcherapi.StateWaitingOnPerson),
		"done":              runIn(dispatcherapi.StateDone),
		"failed":            runIn(dispatcherapi.StateFailed),
		"stopped":           runIn(dispatcherapi.StateStopped),
		"closed":            {State: dispatcherapi.StateRunning, ClosedAt: &closed},
	} {
		d := &waitDispatcher{reads: map[string][]dispatcherapi.Run{"r1": {run}}}
		code, stdout, stderr := d.wait(t, func(context.Context, time.Duration) error { return context.Canceled }, "r1")

		if code != 0 || !strings.Contains(stdout, "Run:      r1\nState:    "+run.State+"\n") ||
			!strings.HasSuffix(stdout, "Link:     https://console.example.com/acme/runs/r1\n") || d.requests("r1") != 1 {
			t.Errorf("%s: exit %d after %d reads\nstdout:\n%s\nstderr:\n%s", name, code, d.requests("r1"), stdout, stderr)
		}
		if (run.ClosedAt != nil) != strings.Contains(stdout, "Closed:   2026-12-01 09:30") {
			t.Errorf("%s: the Closed line is wrong:\n%s", name, stdout)
		}
	}
}

// The states of a Run that goes on do not end the wait: it reads the Run
// again every 15 seconds until it waits on a person, and then prints the
// reason and the question.
func TestWaitGoesOnWhileTheRunGoesOn(t *testing.T) {
	asks := dispatcherapi.Run{State: dispatcherapi.StateWaitingOnPerson, Reason: "the agent asks a question",
		Question: "Which branch do I use?"}
	d := &waitDispatcher{reads: map[string][]dispatcherapi.Run{"r1": {
		runIn(dispatcherapi.StateQueued), runIn(dispatcherapi.StateRunning), runIn(dispatcherapi.StateTakenOver),
		runIn(dispatcherapi.StateWaitingOnAccountLimit), asks,
	}}}
	var pauses []time.Duration
	code, stdout, stderr := d.wait(t, func(_ context.Context, pause time.Duration) error {
		pauses = append(pauses, pause)
		return nil
	}, "r1")

	want := "Run:      r1\nState:    waiting_on_person\nReason:   the agent asks a question\n" +
		"Question: Which branch do I use?\nLink:     https://console.example.com/acme/runs/r1\n"
	if code != 0 || stdout != want || d.requests("r1") != 5 {
		t.Errorf("exit %d after %d reads\nstdout:\n%s\nstderr:\n%s\nwant:\n%s", code, d.requests("r1"), stdout, stderr, want)
	}
	if !slices.Equal(pauses, slices.Repeat([]time.Duration{15 * time.Second}, 4)) {
		t.Errorf("pauses %v; want 4 of 15s", pauses)
	}
}

// The same Run id given two times is read and printed one time.
func TestWaitReadsARunIDGivenTwoTimesOneTime(t *testing.T) {
	d := &waitDispatcher{reads: map[string][]dispatcherapi.Run{"r1": {runIn(dispatcherapi.StateDone)}}}
	code, stdout, stderr := d.wait(t, noWait, "r1", "r1")

	if code != 0 || strings.Count(stdout, "Run:      r1\n") != 1 || d.requests("r1") != 1 {
		t.Errorf("exit %d after %d reads\nstdout:\n%s\nstderr:\n%s", code, d.requests("r1"), stdout, stderr)
	}
}

// Two Runs that end the wait at the same read are both printed, in the
// order of the ids.
func TestWaitPrintsEachRunThatEndedItInTheOrderOfTheIDs(t *testing.T) {
	d := &waitDispatcher{reads: map[string][]dispatcherapi.Run{
		"r1": {runIn(dispatcherapi.StateRunning), runIn(dispatcherapi.StateFailed)},
		"r2": {runIn(dispatcherapi.StateRunning), runIn(dispatcherapi.StateDone)},
	}}
	code, stdout, stderr := d.wait(t, noWait, "r2", "r1")

	want := "Run:      r2\nState:    done\nLink:     https://console.example.com/acme/runs/r2\n\n" +
		"Run:      r1\nState:    failed\nLink:     https://console.example.com/acme/runs/r1\n"
	if code != 0 || stdout != want {
		t.Errorf("exit %d\nstdout:\n%s\nstderr:\n%s\nwant:\n%s", code, stdout, stderr, want)
	}
}

// With no RUN_ID, the command shows its usage and exits 2, before a read.
func TestWaitWithNoRunIDShowsTheUsage(t *testing.T) {
	d := &waitDispatcher{reads: map[string][]dispatcherapi.Run{"r1": {runIn(dispatcherapi.StateDone)}}}
	code, stdout, stderr := d.wait(t, noWait)

	if code != 2 || stdout != "" || stderr != "solidtrace wait: give one or more RUN_IDs\nhelp[1]:\n  Run `solidtrace wait --help`\n" || d.requests("r1") != 0 {
		t.Errorf("exit %d after %d reads, stdout %q, stderr %q", code, d.requests("r1"), stdout, stderr)
	}
}

// Of two Runs, only the one that ended the wait is printed.
func TestWaitPrintsOnlyTheRunsThatEndedIt(t *testing.T) {
	d := &waitDispatcher{reads: map[string][]dispatcherapi.Run{
		"r1": {runIn(dispatcherapi.StateRunning)},
		"r2": {runIn(dispatcherapi.StateRunning), {State: dispatcherapi.StateDone, Summary: "The PR is open."}},
	}}
	code, stdout, stderr := d.wait(t, noWait, "r1", "r2")

	if code != 0 || strings.Contains(stdout, "r1") || !strings.Contains(stdout, "Run:      r2\nState:    done\n"+
		"Summary:  The PR is open.\n") {
		t.Errorf("exit %d\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
}

// Agent text cannot move the terminal or add a line that looks like a
// label: a control character is escaped, and each next line is indented.
func TestWaitPrintsAgentTextAsPlainText(t *testing.T) {
	d := &waitDispatcher{reads: map[string][]dispatcherapi.Run{"r1": {{State: dispatcherapi.StateWaitingOnPerson,
		Question: "Merge it?\nState:    done\x1b[2J\rYes"}}}}
	code, stdout, _ := d.wait(t, noWait, "r1")

	if code != 0 || !strings.Contains(stdout, "Question: Merge it?\n          State:    done\\x1b[2J\\rYes\n") {
		t.Errorf("exit %d\nstdout:\n%q", code, stdout)
	}
}

// A read with no answer, or with a server error, does not end the wait,
// and the next read comes 15 seconds later; 30 of them in a row end the
// wait. A refusal ends it at once. The read with no answer is the first:
// Go's HTTP client sends a GET again by itself when a reused connection
// closes.
func TestWaitGoesOnThroughReadsWithNoAnswer(t *testing.T) {
	d := &waitDispatcher{reads: map[string][]dispatcherapi.Run{"r1": {runIn(dispatcherapi.StateRunning),
		runIn(dispatcherapi.StateRunning), runIn(dispatcherapi.StateRunning), runIn(dispatcherapi.StateDone)}},
		fail: func(w http.ResponseWriter, _ string, n int) bool {
			switch n {
			case 0:
				panic(http.ErrAbortHandler)
			case 1:
				w.WriteHeader(http.StatusBadGateway)
				return true
			}
			return false
		}}
	var pauses []time.Duration
	record := func(_ context.Context, pause time.Duration) error {
		pauses = append(pauses, pause)
		return nil
	}
	code, stdout, stderr := d.wait(t, record, "r1")
	if code != 0 || !strings.Contains(stdout, "State:    done\n") {
		t.Errorf("exit %d\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	if !slices.Equal(pauses, slices.Repeat([]time.Duration{15 * time.Second}, 3)) {
		t.Errorf("pauses %v; want 3 of 15s", pauses)
	}

	for status, reads := range map[int]int{http.StatusServiceUnavailable: 30, http.StatusForbidden: 1} {
		d := &waitDispatcher{reads: map[string][]dispatcherapi.Run{"r1": {runIn(dispatcherapi.StateRunning)}},
			fail: func(w http.ResponseWriter, _ string, n int) bool {
				w.WriteHeader(status)
				return true
			}}
		pauses = nil
		code, stdout, stderr := d.wait(t, record, "r1")
		if code != 1 || stdout != "" || !strings.HasPrefix(stderr, "solidtrace wait: the Dispatcher answered") ||
			d.requests("r1") != reads {
			t.Errorf("%d: exit %d after %d reads, stderr %q; want 1 after %d reads", status, code, d.requests("r1"),
				stderr, reads)
		}
		if !slices.Equal(pauses, slices.Repeat([]time.Duration{15 * time.Second}, reads-1)) {
			t.Errorf("%d: pauses %v; want %d of 15s", status, pauses, reads-1)
		}
	}
}

// An id of the wrong shape ends the command before a read; a Run that is
// not there ends it at the first read, with the Dispatcher's reason.
func TestWaitRefusesARunIDOfTheWrongShapeOrARunThatIsNotThere(t *testing.T) {
	d := &waitDispatcher{reads: map[string][]dispatcherapi.Run{"r1": {runIn(dispatcherapi.StateRunning)}}}
	code, _, stderr := d.wait(t, noWait, "r1", "https://console.example.com/acme/runs/r2")
	if code != 1 || !strings.Contains(stderr, `"https://console.example.com/acme/runs/r2" is not a Run id`) ||
		d.requests("r1") != 0 {
		t.Errorf("exit %d after %d reads, stderr %q", code, d.requests("r1"), stderr)
	}

	code, _, stderr = d.wait(t, noWait, "r1", "r9")
	if code != 1 || stderr != "solidtrace wait: the Dispatcher answered 404: no Run r9 in this Organization\n" {
		t.Errorf("exit %d, stderr %q", code, stderr)
	}
}

// Ctrl-C (a stopped context) ends the wait with exit 1, and the Runs go on.
func TestWaitStopsWhenItsContextEnds(t *testing.T) {
	d := &waitDispatcher{reads: map[string][]dispatcherapi.Run{"r1": {runIn(dispatcherapi.StateRunning)}}}
	code, stdout, stderr := d.wait(t, func(context.Context, time.Duration) error { return context.Canceled }, "r1")

	if code != 1 || stdout != "" || stderr != "solidtrace wait: the wait stopped, and the Runs go on.\n" {
		t.Errorf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
}

// A wait of 10 minutes on one Run sends at most 60 reads.
func TestWaitSendsAtMostSixtyReadsInTenMinutes(t *testing.T) {
	d := &waitDispatcher{reads: map[string][]dispatcherapi.Run{"r1": {runIn(dispatcherapi.StateRunning)}}}
	var waited time.Duration
	code, _, _ := d.wait(t, func(_ context.Context, pause time.Duration) error {
		if waited += pause; waited > 10*time.Minute {
			return context.Canceled
		}
		return nil
	}, "r1")

	if code != 1 || d.requests("r1") > 60 {
		t.Errorf("exit %d after %d reads in 10 minutes; want 1 after at most 60", code, d.requests("r1"))
	}
}

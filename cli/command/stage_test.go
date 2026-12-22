package command_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/solidtrace/cli/command"
	"github.com/solidtrace/cli/dispatcherapi"
)

type socketCall struct {
	method, path string
	body         []byte
}

type stageSocket struct {
	path  string
	mu    sync.Mutex
	calls []socketCall
}

func (s *stageSocket) got() []socketCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]socketCall(nil), s.calls...)
}

// serveStageSocket serves an agent's socket that records each call and
// gives the status and the JSON body of answer.
func serveStageSocket(t *testing.T, answer func(path string) (int, any)) *stageSocket {
	t.Helper()
	dir, err := os.MkdirTemp("", "stage-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	s := &stageSocket{path: filepath.Join(dir, "agent.sock")}
	listener, err := net.Listen("unix", s.path)
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		s.mu.Lock()
		s.calls = append(s.calls, socketCall{method: r.Method, path: r.URL.Path, body: body})
		s.mu.Unlock()
		status, v := answer(r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(v)
	})}
	go server.Serve(listener)
	t.Cleanup(func() { server.Close() })
	return s
}

func answerAlways(status int, v any) func(string) (int, any) {
	return func(string) (int, any) { return status, v }
}

func runAgentVerb(socket string, args ...string) (int, string, string) {
	var stdout, stderr bytes.Buffer
	code := command.Run(context.Background(), args, command.Env{Stdout: &stdout, Stderr: &stderr, AgentSocket: socket})
	return code, stdout.String(), stderr.String()
}

func TestStageSendsTheStageAndPrintsTheMoveOfTheRunStage(t *testing.T) {
	socket := serveStageSocket(t, answerAlways(http.StatusOK, dispatcherapi.StageAnswer{Applied: true,
		Change: dispatcherapi.StageChange{Event: "build", From: "design", To: "build", Applied: true},
		Stage:  "build"}))

	code, stdout, stderr := runAgentVerb(socket.path, "stage", "build")

	if code != 0 || stdout != "Run stage: design -> build\n" || stderr != "" {
		t.Errorf("exit %d\nstdout %q\nstderr %q\nwant exit 0 and %q", code, stdout, stderr, "Run stage: design -> build\n")
	}
	calls := socket.got()
	if len(calls) != 1 || calls[0].method != http.MethodPost || calls[0].path != "/stage" {
		t.Fatalf("the socket got %+v, want one POST /stage", calls)
	}
	var sent dispatcherapi.StageEvent
	if err := json.Unmarshal(calls[0].body, &sent); err != nil || sent != (dispatcherapi.StageEvent{Stage: "build"}) {
		t.Errorf("the stage call's body %s (%v), want {\"stage\":\"build\"}", calls[0].body, err)
	}
}

func TestTicketSendsTheEventAndPrintsTheMoveOfTheTicket(t *testing.T) {
	socket := serveStageSocket(t, answerAlways(http.StatusOK, dispatcherapi.StageAnswer{Applied: true,
		Change: dispatcherapi.StageChange{Ticket: "T1", Event: "red", From: "contract", To: "build", Applied: true},
		Stage:  "build", Ticket: &dispatcherapi.BuildTicket{ID: "T1", Title: "Dispatcher", Stage: "build"}}))

	code, stdout, stderr := runAgentVerb(socket.path, "ticket", "T1", "red")

	if code != 0 || stdout != "T1: contract -> build\n" || stderr != "" {
		t.Errorf("exit %d\nstdout %q\nstderr %q\nwant exit 0 and %q", code, stdout, stderr, "T1: contract -> build\n")
	}
	calls := socket.got()
	if len(calls) != 1 || calls[0].method != http.MethodPost || calls[0].path != "/ticket" {
		t.Fatalf("the socket got %+v, want one POST /ticket", calls)
	}
	var sent dispatcherapi.TicketEvent
	want := dispatcherapi.TicketEvent{Ticket: "T1", Event: "red"}
	if err := json.Unmarshal(calls[0].body, &sent); err != nil || !reflect.DeepEqual(sent, want) {
		t.Errorf("the ticket call's body %s (%v), want %+v", calls[0].body, err, want)
	}
}

func TestTicketSendsTheTitleAndEachContractCommitAndTestCommand(t *testing.T) {
	socket := serveStageSocket(t, answerAlways(http.StatusOK, dispatcherapi.StageAnswer{Applied: true,
		Change: dispatcherapi.StageChange{Ticket: "T2", Event: "contract", From: "contract", To: "contract", Applied: true},
		Stage:  "build", Ticket: &dispatcherapi.BuildTicket{ID: "T2", Title: "CLI and wrapper", Stage: "contract"}}))

	code, stdout, stderr := runAgentVerb(socket.path, "ticket", "T2", "contract", "--title", "CLI and wrapper",
		"--contract", "9ab1234", "--test", "cd /x/cli && go test -run 'TestStage' ./command/",
		"--contract", "0cd5678ef", "--test", "go vet ./...")

	if code != 0 || stderr != "" {
		t.Errorf("exit %d\nstdout %q\nstderr %q", code, stdout, stderr)
	}
	calls := socket.got()
	if len(calls) != 1 || calls[0].path != "/ticket" {
		t.Fatalf("the socket got %+v, want one POST /ticket", calls)
	}
	var sent dispatcherapi.TicketEvent
	want := dispatcherapi.TicketEvent{Ticket: "T2", Event: "contract", Title: "CLI and wrapper",
		ContractCommits: []string{"9ab1234", "0cd5678ef"},
		TestCommands:    []string{"cd /x/cli && go test -run 'TestStage' ./command/", "go vet ./..."}}
	if err := json.Unmarshal(calls[0].body, &sent); err != nil || !reflect.DeepEqual(sent, want) {
		t.Errorf("the ticket call's body %s (%v), want %+v", calls[0].body, err, want)
	}
}

func TestAChangeThatIsNotAppliedPrintsItsReasonAndExitsZero(t *testing.T) {
	cases := []struct {
		args   []string
		answer dispatcherapi.StageAnswer
		want   string
	}{
		{[]string{"ticket", "T1", "guard"}, dispatcherapi.StageAnswer{
			Change: dispatcherapi.StageChange{Ticket: "T1", Event: "guard", From: "contract",
				Reason: "T1: guard is not legal in contract"},
			Stage: "build", Ticket: &dispatcherapi.BuildTicket{ID: "T1", Stage: "contract"}},
			"not applied: T1: guard is not legal in contract\n"},
		{[]string{"stage", "criteria"}, dispatcherapi.StageAnswer{
			Change: dispatcherapi.StageChange{Event: "criteria", From: "build", To: "criteria",
				Reason: "the Run stage is build: it does not move back to criteria"},
			Stage: "build"},
			"not applied: the Run stage is build: it does not move back to criteria\n"},
	}
	for _, c := range cases {
		t.Run(strings.Join(c.args, " "), func(t *testing.T) {
			socket := serveStageSocket(t, answerAlways(http.StatusOK, c.answer))

			code, stdout, stderr := runAgentVerb(socket.path, c.args...)

			if code != 0 || stdout != c.want || stderr != "" {
				t.Errorf("exit %d\nstdout %q\nstderr %q\nwant exit 0 and %q", code, stdout, stderr, c.want)
			}
		})
	}
}

// TestEachAgentVerbExitsZeroWithOneNoteWhenItCannotRecord is the exit-code
// table of the design note: outside a Run, a factory that does not know
// the call, and each other error give one note line and exit 0.
func TestEachAgentVerbExitsZeroWithOneNoteWhenItCannotRecord(t *testing.T) {
	verbs := map[string][]string{
		"stage":  {"stage", "build"},
		"ticket": {"ticket", "T1", "add", "--title", "Dispatcher"},
		"status": {"status"},
	}
	const (
		notInARun   = "not in a Run"
		doesNotKnow = "this factory does not know the call (an older wrapper or Dispatcher)"
		couldNot    = "could not"
	)
	cases := []struct {
		name    string
		socket  func(t *testing.T) string
		note    string
		message string
	}{
		{"outside a Run", func(*testing.T) string { return "" }, notInARun, ""},
		{"an older wrapper", func(t *testing.T) string {
			return serveStageSocket(t, func(path string) (int, any) {
				return http.StatusNotFound, dispatcherapi.Problem{Error: "the agent's socket has no POST " + path}
			}).path
		}, doesNotKnow, ""},
		{"an older Dispatcher", func(t *testing.T) string {
			return serveStageSocket(t, answerAlways(http.StatusNotFound,
				dispatcherapi.Problem{Error: "the Dispatcher does not know this call"})).path
		}, doesNotKnow, ""},
		{"no wrapper on the socket", func(t *testing.T) string {
			return filepath.Join(t.TempDir(), "agent.sock")
		}, couldNot, ""},
		{"a 400", func(t *testing.T) string {
			return serveStageSocket(t, answerAlways(http.StatusBadRequest,
				dispatcherapi.Problem{Error: "a ticket id is at most 64 characters"})).path
		}, couldNot, "a ticket id is at most 64 characters"},
		{"a 409", func(t *testing.T) string {
			return serveStageSocket(t, answerAlways(http.StatusConflict,
				dispatcherapi.Problem{Error: "the Execution is ending: a stage now does not count"})).path
		}, couldNot, "the Execution is ending: a stage now does not count"},
		{"a 502", func(t *testing.T) string {
			return serveStageSocket(t, answerAlways(http.StatusBadGateway,
				dispatcherapi.Problem{Error: "the wrapper could not send the call: reach the Dispatcher"})).path
		}, couldNot, "the wrapper could not send the call: reach the Dispatcher"},
	}
	for verb, args := range verbs {
		for _, c := range cases {
			t.Run(verb+"/"+c.name, func(t *testing.T) {
				code, stdout, stderr := runAgentVerb(c.socket(t), args...)

				if code != 0 || stdout != "" {
					t.Errorf("exit %d, stdout %q, want exit 0 and no stdout\nstderr %q", code, stdout, stderr)
				}
				if strings.Count(stderr, "\n") != 1 || !strings.HasSuffix(stderr, "\n") {
					t.Errorf("stderr %q, want one note line", stderr)
				}
				prefix := "solidtrace " + verb + ": " + c.note
				if verb != "status" {
					switch c.note {
					case couldNot:
						prefix = "solidtrace " + verb + ": could not record: "
					default:
						prefix += ": nothing recorded\n"
					}
				}
				if !strings.HasPrefix(stderr, prefix) {
					t.Errorf("stderr %q, want it to start with %q", stderr, prefix)
				}
				if !strings.Contains(stderr, c.message) {
					t.Errorf("stderr %q, want the wrapper's message %q", stderr, c.message)
				}
			})
		}
	}
}

func TestEachAgentVerbWithWrongArgumentsExitsTwoWithItsHelpAndCallsNothing(t *testing.T) {
	for _, args := range [][]string{
		{"stage"},
		{"stage", "--bogus", "build"},
		{"ticket"},
		{"ticket", "T1"},
		{"ticket", "T1", "add", "--bogus", "x"},
		{"status", "--bogus"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			socket := serveStageSocket(t, answerAlways(http.StatusOK, dispatcherapi.StageAnswer{Applied: true}))

			code, stdout, stderr := runAgentVerb(socket.path, args...)

			if code != 2 {
				t.Errorf("exit %d, want 2\nstdout %q\nstderr %q", code, stdout, stderr)
			}
			if strings.Contains(stderr, "unknown command") || !strings.Contains(stderr, "solidtrace "+args[0]) {
				t.Errorf("stderr %q, want the help of solidtrace %s", stderr, args[0])
			}
			if calls := socket.got(); len(calls) != 0 {
				t.Errorf("the socket got %+v, want no call", calls)
			}
		})
	}
}

func TestStatusPrintsTheRunStageAndEachTicket(t *testing.T) {
	socket := serveStageSocket(t, answerAlways(http.StatusOK, dispatcherapi.Stages{Stage: "build",
		Tickets: []dispatcherapi.BuildTicket{
			{ID: "T1", Title: "Dispatcher", Stage: "done"},
			{ID: "T2", Title: "CLI and wrapper", Stage: "build", FailCount: 1},
		}}))

	code, stdout, stderr := runAgentVerb(socket.path, "status")

	if code != 0 || stderr != "" {
		t.Errorf("exit %d, stderr %q", code, stderr)
	}
	var lines []string
	for _, line := range strings.Split(strings.TrimRight(stdout, "\n"), "\n") {
		lines = append(lines, strings.Join(strings.Fields(line), " "))
	}
	want := []string{"Run stage: build", "T1 done Dispatcher", "T2 build CLI and wrapper (fails 1)"}
	if !reflect.DeepEqual(lines, want) {
		t.Errorf("stdout:\n%s\nwant the lines (spaces aside) %q", stdout, want)
	}
	calls := socket.got()
	if len(calls) != 1 || calls[0].method != http.MethodPost || calls[0].path != "/status" {
		t.Errorf("the socket got %+v, want one POST /status", calls)
	}
}

func TestStatusOfARunWithNoRunStageAndNoTickets(t *testing.T) {
	socket := serveStageSocket(t, answerAlways(http.StatusOK, dispatcherapi.Stages{Tickets: []dispatcherapi.BuildTicket{}}))

	code, stdout, stderr := runAgentVerb(socket.path, "status")

	if want := "This Run has no Run stage and no Build tickets.\n"; code != 0 || stdout != want || stderr != "" {
		t.Errorf("exit %d\nstdout %q\nstderr %q\nwant exit 0 and %q", code, stdout, stderr, want)
	}
}

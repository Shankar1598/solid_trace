package wrapper

import (
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/solidtrace/cli/agentsocket"
	"github.com/solidtrace/cli/agenttask"
	"github.com/solidtrace/cli/dispatcherapi"
)

// stopHookWorld is what the Stop hook reads: a run state, the list of the
// Agent tasks, and the path of an agent's socket that nobody serves yet.
type stopHookWorld struct {
	state, socket, transcript string
	session                   string
}

func newStopHookWorld(t *testing.T, state string) stopHookWorld {
	t.Helper()
	dir, err := os.MkdirTemp("", "st-") // the path of a socket must be short
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	w := stopHookWorld{state: filepath.Join(dir, "run-state.json"), socket: filepath.Join(dir, "agent.sock"),
		session: "6f1c2a7e-3b4d-4e5f-8a9b-0c1d2e3f4a5b"}
	w.transcript = filepath.Join(dir, "projects", w.session+".jsonl")
	if err := os.WriteFile(w.state, []byte(state), 0o600); err != nil {
		t.Fatal(err)
	}
	return w
}

// run runs the hook with only the variables of this world, so that it never
// reaches the socket of a real Run.
func (w stopHookWorld) run() (code int, stdout, stderr string) {
	input, _ := json.Marshal(map[string]any{"hook_event_name": "Stop", "session_id": w.session,
		"transcript_path": w.transcript})
	var out, errs strings.Builder
	code = StopHook(strings.NewReader(string(input)), &out, &errs, func(name string) string {
		return map[string]string{EnvRunState: w.state, agentsocket.Env: w.socket}[name]
	})
	return code, out.String(), errs.String()
}

// stop gives the reason of the refusal, or "" when the hook allows the stop.
func (w stopHookWorld) stop(t *testing.T) string {
	t.Helper()
	code, stdout, stderr := w.run()
	return refusalOf(t, code, stdout, stderr)
}

func refusalOf(t *testing.T, code int, stdout, stderr string) string {
	t.Helper()
	if code != 0 {
		t.Fatalf("the Stop hook: exit %d: %s", code, stderr)
	}
	if stdout == "" {
		return ""
	}
	var decision struct{ Decision, Reason string }
	if err := json.Unmarshal([]byte(stdout), &decision); err != nil || decision.Decision != "block" || decision.Reason == "" {
		t.Fatalf("the Stop hook wrote %q (%v), want a block decision with its reason", stdout, err)
	}
	return decision.Reason
}

// serve answers each POST /status on the socket with answer, and counts them.
func (w stopHookWorld) serve(t *testing.T, answer http.HandlerFunc) *atomic.Int32 {
	t.Helper()
	listener, err := net.Listen("unix", w.socket)
	if err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("POST "+agentsocket.StatusPath, func(rw http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		answer(rw, r)
	})
	server := &http.Server{Handler: mux}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { server.Close() })
	return &calls
}

// ticketsAnswer is the answer to POST /status, with each ticket as "ID stage".
func ticketsAnswer(tickets ...string) http.HandlerFunc {
	stages := dispatcherapi.Stages{Stage: "build", Tickets: []dispatcherapi.BuildTicket{}}
	for _, ticket := range tickets {
		id, stage, _ := strings.Cut(ticket, " ")
		stages.Tickets = append(stages.Tickets, dispatcherapi.BuildTicket{ID: id, Title: "The cart page", Stage: stage})
	}
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(stages)
	}
}

var dropCommand = regexp.MustCompile(`solidtrace ticket \S+ drop`)

// checkTicketRefusal checks that reason names each ticket of named ("ID
// stage"), none of the ids of hidden, and what the agent does next.
func checkTicketRefusal(t *testing.T, reason string, named, hidden []string) {
	t.Helper()
	if reason == "" {
		t.Errorf("the stop is allowed, want a refusal that names %q", named)
		return
	}
	for _, ticket := range named {
		id, stage, _ := strings.Cut(ticket, " ")
		if !regexp.MustCompile(`\b` + id + `\b[^;]*\b` + stage + `\b`).MatchString(reason) {
			t.Errorf("the refusal does not name %s with its stage %s: %q", id, stage, reason)
		}
	}
	for _, id := range hidden {
		if regexp.MustCompile(`\b` + id + `\b`).MatchString(reason) {
			t.Errorf("the refusal names %s: %q", id, reason)
		}
	}
	if !dropCommand.MatchString(reason) || !strings.Contains(reason, "report again") {
		t.Errorf("the refusal does not say to report again or to run 'solidtrace ticket ID drop': %q", reason)
	}
}

const reportedDone = `{"turn":1,"reports":1,"report_done":true,"delivered":1,"report_delivered":1}`

func TestTheStopHookRefusesADoneReportWithAnOpenBuildTicketOneTimeForEachReport(t *testing.T) {
	w := newStopHookWorld(t, reportedDone)
	w.serve(t, ticketsAnswer("T1 done", "T2 verify", "T3 dropped"))

	checkTicketRefusal(t, w.stop(t), []string{"T2 verify"}, []string{"T1", "T3"})
	if got := w.stop(t); got != "" {
		t.Errorf("the second stop after the same report: %q, want it allowed", got)
	}

	if err := changeRunState(w.state, false, func(s *runState) { s.Reports++ }); err != nil {
		t.Fatal(err)
	}
	checkTicketRefusal(t, w.stop(t), []string{"T2 verify"}, []string{"T1", "T3"})
	if got := w.stop(t); got != "" {
		t.Errorf("the second stop after the second report: %q, want it allowed", got)
	}
}

func TestTheStopHookNamesAtMostThreeOpenBuildTickets(t *testing.T) {
	w := newStopHookWorld(t, reportedDone)
	w.serve(t, ticketsAnswer("T1 done", "T2 verify", "T3 fixing", "T4 build", "T5 contract"))

	reason := w.stop(t)

	checkTicketRefusal(t, reason, []string{"T2 verify", "T3 fixing", "T4 build"}, []string{"T1", "T5"})
	if !strings.Contains(reason, "1 more") {
		t.Errorf("the refusal does not say that 1 more ticket is open: %q", reason)
	}
}

func TestTheStopHookRefusesForABuildTicketOnlyAfterADoneReport(t *testing.T) {
	cases := []struct {
		name, state string
		tickets     []string
		refused     bool
	}{
		{"done with an open ticket", reportedDone, []string{"T2 verify"}, true},
		{"needs-a-person or failed with an open ticket",
			`{"turn":1,"reports":1,"report_done":false,"delivered":1,"report_delivered":1}`, []string{"T2 verify"}, false},
		{"no report, after its two refusals", `{"turn":1,"delivered":1,"no_report_refusals":2}`,
			[]string{"T2 verify"}, false},
		{"a wait for a subagent, with a message after the report",
			`{"turn":1,"reports":1,"report_done":true,"delivered":2,"report_delivered":1,"agent_work":1}`,
			[]string{"T2 verify"}, false},
		{"done with each ticket ended", reportedDone, []string{"T1 done", "T3 dropped"}, false},
		{"done with no Build tickets", reportedDone, nil, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := newStopHookWorld(t, c.state)
			w.serve(t, ticketsAnswer(c.tickets...))

			reason := w.stop(t)

			if c.refused {
				checkTicketRefusal(t, reason, c.tickets, nil)
			} else if reason != "" {
				t.Errorf("the stop is refused: %q, want it allowed", reason)
			}
		})
	}
}

func TestTheStopHookRefusesForABuildTicketAfterItsOtherChecks(t *testing.T) {
	w := newStopHookWorld(t,
		`{"turn":1,"reports":1,"report_done":true,"delivered":1,"report_delivered":1,"background_tasks":1}`)
	w.serve(t, ticketsAnswer("T2 verify"))
	tasks := agenttask.File(w.transcript, w.session)
	if err := os.MkdirAll(filepath.Dir(tasks), 0o700); err != nil {
		t.Fatal(err)
	}
	list := `{"version":1,"next":2,"tasks":[{"id":"t1","title":"Write the tests","state":"in_progress",` +
		`"added_at":"2026-12-02T09:00:00Z"}]}`
	if err := os.WriteFile(tasks, []byte(list), 0o600); err != nil {
		t.Fatal(err)
	}

	if got := w.stop(t); !strings.Contains(got, "1 background task still runs") {
		t.Errorf("the first stop: %q, want the refusal for the background task", got)
	}
	if got := w.stop(t); !strings.Contains(got, "t1 Write the tests") || dropCommand.MatchString(got) {
		t.Errorf("the second stop: %q, want the refusal for the Agent task only", got)
	}
	checkTicketRefusal(t, w.stop(t), []string{"T2 verify"}, []string{"t1"})
	if got := w.stop(t); got != "" {
		t.Errorf("the fourth stop: %q, want it allowed", got)
	}
}

func TestTheStopHookAllowsTheStopWhenItCannotReadTheBuildTickets(t *testing.T) {
	// The design gives the read 5 seconds. The other 2 are for a slow machine.
	const limit = 7 * time.Second
	answers := func(status int, body string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(status)
			_, _ = w.Write([]byte(body))
		}
	}
	cases := []struct {
		name   string
		answer http.HandlerFunc // nil: nobody serves the socket
		noPath bool
	}{
		{"no socket variable", nil, true},
		{"a socket that nobody serves", nil, false},
		{"a socket that never answers", func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }, false},
		{"an older Dispatcher", answers(http.StatusNotFound, `{"error":"not found"}`), false},
		{"an answer that is not JSON", answers(http.StatusOK, "<html>"), false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			w := newStopHookWorld(t, reportedDone)
			var calls *atomic.Int32
			if c.answer != nil {
				calls = w.serve(t, c.answer)
			}
			if c.noPath {
				w.socket = ""
			}

			start := time.Now()
			reason := w.stop(t)

			if took := time.Since(start); reason != "" || took > limit {
				t.Errorf("the reason is %q after %s, want the stop allowed in less than %s", reason, took, limit)
			}
			if calls != nil && calls.Load() == 0 {
				t.Error("the hook did not ask for the Build tickets")
			}
		})
	}
}

func TestTheStopHookLetsTheWrapperChangeTheRunStateWhileItReadsTheBuildTickets(t *testing.T) {
	w := newStopHookWorld(t, reportedDone)
	asked, answer := make(chan struct{}, 1), make(chan struct{})
	w.serve(t, func(rw http.ResponseWriter, r *http.Request) {
		asked <- struct{}{}
		<-answer
		ticketsAnswer("T2 verify")(rw, r)
	})
	type result struct {
		code           int
		stdout, stderr string
	}
	ended := make(chan result, 1)
	go func() {
		var r result
		r.code, r.stdout, r.stderr = w.run()
		ended <- r
	}()
	select {
	case <-asked:
	case r := <-ended:
		t.Fatalf("the hook ended and did not ask for the Build tickets: %+v", r)
	}

	err := changeRunState(w.state, false, func(s *runState) { s.Turn = 7 })
	close(answer)
	r := <-ended

	if err != nil {
		t.Errorf("the wrapper cannot change the run state while the hook reads the tickets: %v", err)
	}
	checkTicketRefusal(t, refusalOf(t, r.code, r.stdout, r.stderr), []string{"T2 verify"}, nil)
	var after runState
	b, _ := os.ReadFile(w.state)
	if err := json.Unmarshal(b, &after); err != nil || after.Turn != 7 {
		t.Errorf("the run state is %s (%v), want the change of the wrapper in it", b, err)
	}
}

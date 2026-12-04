package dispatcher

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
	"github.com/solidtrace/factory/internal/recorder"
)

// The hand-back through the API: who can hand a Run back, the message
// that the Run keeps, the one hand-back command, and the Run that the end
// of the take-over queues.

var ana = actor{kind: actorPerson, id: "201", name: "ana@example.com"}

// handBackPeople gives Ana (who takes the Run over) and Ben active
// factory tokens as members of Organization 7, and Dana as an Admin.
// SolidTrace refuses the run events, so the outbox keeps each event for
// the tests to count: else the send loop can send and remove an event
// before a test counts it.
func handBackPeople(w *adminWorld) {
	w.solidTrace.EventStoreDown(true)
	for _, p := range []struct{ token, sub, name, role string }{
		{"stk_ana", ana.id, ana.name, "member"}, {"stk_ben", "202", "ben@example.com", "member"},
		{"stk_dana", "203", "dana@example.com", "admin"},
	} {
		w.solidTrace.Token(p.token, recorder.Answer{Sub: p.sub, Username: p.name, Scope: "factory",
			Organizations: []recorder.Organization{{ID: 7, Slug: "example", Name: "Example", Role: p.role}}})
	}
}

// takeOverDispatched makes the Run r-1, whose headless Execution e-1 Ana
// took over. The wrapper of e-1 gave the version 0.28.0, and e-1 ended.
// The take-over Execution t-1 is dispatched: its wrapper made no task
// call.
func takeOverDispatched(t *testing.T, w *adminWorld) {
	t.Helper()
	s := w.d.store
	startedExecution(t, w)
	if _, err := s.db.Exec(`UPDATE executions SET workload = 'w-1' WHERE id = 'e-1'`); err != nil {
		t.Fatal(err)
	}
	if err := s.setPlace("e-1", dispatcherapi.TaskRequest{Version: "0.28.0"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.takeOver("7", "r-1", ana, "t-1", w.clock()); err != nil {
		t.Fatal(err)
	}
	if err := s.endExecution("e-1", dispatcherapi.ExecutionEnd{Reason: dispatcherapi.EndTakenOver}, w.clock()); err != nil {
		t.Fatal(err)
	}
}

// takenOverRun is takeOverDispatched, then the task call of t-1, whose
// wrapper gives version. As in the task call, the place comes first.
func takenOverRun(t *testing.T, w *adminWorld, version string) {
	t.Helper()
	takeOverDispatched(t, w)
	s := w.d.store
	if err := s.setPlace("t-1", dispatcherapi.TaskRequest{Version: version}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.startExecution("t-1", w.clock(), defaultLimits); err != nil {
		t.Fatal(err)
	}
}

func handBackCall(w *adminWorld, token, run, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, dispatcherapi.Path+"/runs/"+run+"/hand-back", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	w.d.Handler().ServeHTTP(rec, req)
	return rec
}

// keptMessages are the texts of the messages that r-1 keeps for its next
// Execution, oldest first.
func keptMessages(t *testing.T, s *store) []string {
	t.Helper()
	rows, err := s.db.Query(`SELECT text FROM messages WHERE run_id = 'r-1' AND execution_id = '' ORDER BY seq`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var texts []string
	for rows.Next() {
		var text string
		if err := rows.Scan(&text); err != nil {
			t.Fatal(err)
		}
		texts = append(texts, text)
	}
	return texts
}

func TestOnlyThePersonWhoTookTheRunOverOrAnAdminCanHandItBackAndOneCommandGoesToTheTakeOver(t *testing.T) {
	w := newAdminWorld(t)
	handBackPeople(w)
	takenOverRun(t, w, "0.28.0")
	s := w.d.store
	handBacks := func() int {
		return count(t, s, `SELECT count(*) FROM commands WHERE execution_id = 't-1' AND kind = ?`,
			dispatcherapi.CommandHandBack)
	}

	rec := handBackCall(w, "stk_ben", "r-1", `{"text":"Go on"}`)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "only ana@example.com") {
		t.Errorf("Ben's hand-back: %d %s, want 403 that names Ana", rec.Code, rec.Body)
	}
	if handBacks() != 0 || len(keptMessages(t, s)) != 0 {
		t.Fatalf("Ben's refused hand-back changed the Run")
	}

	// With no body, the Run keeps the default message.
	rec = handBackCall(w, "stk_ana", "r-1", "")
	var run dispatcherapi.Run
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &run) != nil || run.ID != "r-1" {
		t.Fatalf("Ana's hand-back: %d %s, want 200 with the Run", rec.Code, rec.Body)
	}
	want := []string{"ana@example.com handed the Run back: continue the task, and report when it is done."}
	if got := keptMessages(t, s); !slices.Equal(got, want) || handBacks() != 1 {
		t.Errorf("after the hand-back the Run keeps %q with %d hand-back commands, want %q and 1", got, handBacks(), want)
	}
	if n := count(t, s, `SELECT count(*) FROM outbox WHERE body LIKE '%"event.kind":"hand_back"%'
		AND body LIKE '%"actor.name":"ana@example.com"%'`); n != 1 {
		t.Errorf("%d hand_back events of Ana, want 1", n)
	}

	// A second hand-back keeps its message, and adds no command. An
	// Admin's hand-back with no message changes nothing more.
	if rec := handBackCall(w, "stk_ana", "r-1", `{"text":"Also fix the tax"}`); rec.Code != http.StatusOK {
		t.Fatalf("the second hand-back: %d %s", rec.Code, rec.Body)
	}
	if rec := handBackCall(w, "stk_dana", "r-1", `{}`); rec.Code != http.StatusOK {
		t.Fatalf("the Admin's hand-back: %d %s", rec.Code, rec.Body)
	}
	want = append(want, "Also fix the tax")
	if got := keptMessages(t, s); !slices.Equal(got, want) || handBacks() != 1 {
		t.Errorf("after three hand-backs the Run keeps %q with %d hand-back commands, want %q and 1", got, handBacks(),
			want)
	}

	// The end of the take-over queues the Run, and its next Execution
	// resumes the Agent session with the messages and the take-over's save.
	if err := s.endExecution("t-1", dispatcherapi.ExecutionEnd{Reason: dispatcherapi.EndHandedBack}, w.clock()); err != nil {
		t.Fatal(err)
	}
	if got := runState(t, s, "r-1"); got.State != dispatcherapi.StateQueued || got.Reason != reasonHandedBack {
		t.Fatalf("after the end of the take-over the Run is %s (%q), want queued by the hand-back", got.State, got.Reason)
	}
	if ok, err := s.addExecution("r-1", "e-2", w.clock()); !ok || err != nil {
		t.Fatalf("add the Execution: %v %v", ok, err)
	}
	started, err := s.startExecution("e-2", w.clock(), defaultLimits)
	if err != nil {
		t.Fatal(err)
	}
	var texts []string
	for _, m := range started.messages {
		texts = append(texts, m.Text)
	}
	if started.form != "" || !started.resume || !slices.Equal(texts, want) || started.restore == nil ||
		started.restore.Reason != dispatcherapi.TakeOverEnded || !slices.Equal(started.restore.Executions, []string{"t-1"}) {
		t.Errorf("the next Execution: form %q, resume %v, messages %q, restore %+v; want a headless resume with the "+
			"messages and the take-over's save", started.form, started.resume, texts, started.restore)
	}
}

// A take-over Execution that has not started is refused, also when the
// headless Execution's wrapper knows the hand-back: the hand-back reads the
// version that the take-over's own task call gives. Before that call, a
// hand-back could stop the take-over's setup before the headless agent's
// work is in the checkout, and the end would save nothing.
func TestAHandBackIsRefused(t *testing.T) {
	for name, c := range map[string]struct {
		run    string
		setup  func(*testing.T, *adminWorld)
		body   string
		status int
		says   string
	}{
		"no Run": {run: "r-9", setup: running("0.28.0"), status: http.StatusNotFound, says: "no Run r-9"},
		"a running Run": {run: "r-1", setup: func(t *testing.T, w *adminWorld) { startedExecution(t, w) },
			status: http.StatusConflict, says: "the Run is running: only a taken-over Run"},
		"a take-over that has not started": {run: "r-1", setup: takeOverDispatched, status: http.StatusConflict,
			says: "the take-over has not started: hand the Run back when its terminal runs"},
		"a take-over's wrapper from before": {run: "r-1", setup: running(""), status: http.StatusConflict,
			says: "from before the hand-back"},
		"a Run whose PR has an outcome": {run: "r-1", setup: func(t *testing.T, w *adminWorld) {
			running("0.28.0")(t, w)
			if _, err := w.d.store.db.Exec(`UPDATE runs SET pr_outcome = 'merged' WHERE id = 'r-1'`); err != nil {
				t.Fatal(err)
			}
		}, status: http.StatusConflict, says: "the Run is closed"},
		"a message over 64 KiB": {run: "r-1", setup: running("0.28.0"),
			body: `{"text":"` + strings.Repeat("a", dispatcherapi.MaxMessage+1) + `"}`, status: http.StatusBadRequest,
			says: "a message can have at most 64 KiB"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newAdminWorld(t)
			handBackPeople(w)
			c.setup(t, w)
			body := c.body
			if body == "" {
				body = `{"text":"Go on"}`
			}
			rec := handBackCall(w, "stk_ana", c.run, body)
			if rec.Code != c.status || !strings.Contains(rec.Body.String(), c.says) {
				t.Errorf("the hand-back: %d %s, want %d that says %q", rec.Code, rec.Body, c.status, c.says)
			}
			if n := count(t, w.d.store, `SELECT count(*) FROM messages`); n != 0 {
				t.Errorf("the refused hand-back kept %d messages", n)
			}
			if n := count(t, w.d.store, `SELECT count(*) FROM commands WHERE kind = ?`,
				dispatcherapi.CommandHandBack); n != 0 {
				t.Errorf("the refused hand-back added %d hand-back commands", n)
			}
		})
	}
}

// running is takenOverRun with version, as a set-up of a table case.
func running(version string) func(*testing.T, *adminWorld) {
	return func(t *testing.T, w *adminWorld) { takenOverRun(t, w, version) }
}

// An Admin's first hand-back of Ana's take-over: the default message and
// the hand_back event name the Admin.
func TestAnAdminsHandBackNamesTheAdmin(t *testing.T) {
	w := newAdminWorld(t)
	handBackPeople(w)
	takenOverRun(t, w, "0.28.0")
	if rec := handBackCall(w, "stk_dana", "r-1", ""); rec.Code != http.StatusOK {
		t.Fatalf("the Admin's hand-back: %d %s", rec.Code, rec.Body)
	}
	want := []string{"dana@example.com handed the Run back: continue the task, and report when it is done."}
	if got := keptMessages(t, w.d.store); !slices.Equal(got, want) {
		t.Errorf("the Run keeps %q, want %q", got, want)
	}
	if n := count(t, w.d.store, `SELECT count(*) FROM outbox WHERE body LIKE '%"event.kind":"hand_back"%'
		AND body LIKE '%"actor.name":"dana@example.com"%' AND body LIKE '%"actor.id":"203"%'`); n != 1 {
		t.Errorf("%d hand_back events of Dana, want 1", n)
	}
}

// Each end of a take-over after a hand-back queues the Run with the
// hand-back's message, on the end call and with no end call. A lost
// machine is no restart then: the person's hand-back queues the Run. With
// no hand-back, the Run waits on a person.
func TestEachEndOfAHandedBackTakeOverQueuesTheRunAndIsNoRestart(t *testing.T) {
	code := 1
	for name, end := range map[string]func(*store, time.Time) error{
		"the end call": func(s *store, at time.Time) error {
			return s.endExecution("t-1", dispatcherapi.ExecutionEnd{Reason: dispatcherapi.EndHandedBack}, at)
		},
		"the end call of a preempted machine": func(s *store, at time.Time) error {
			return s.endExecution("t-1", dispatcherapi.ExecutionEnd{Reason: dispatcherapi.EndPreempted}, at)
		},
		"no end call, after the save": func(s *store, at time.Time) error {
			_, err := s.failExecution("t-1", "the wrapper exited with code 1", &code, at)
			return err
		},
		"no end call, from a lost machine": func(s *store, at time.Time) error {
			_, err := s.loseMachine("t-1", at)
			return err
		},
	} {
		for _, hand := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s, hand-back %v", name, hand), func(t *testing.T) {
				w := newAdminWorld(t)
				handBackPeople(w)
				takenOverRun(t, w, "0.28.0")
				s := w.d.store
				if hand {
					if rec := handBackCall(w, "stk_ana", "r-1", ""); rec.Code != http.StatusOK {
						t.Fatalf("the hand-back: %d %s", rec.Code, rec.Body)
					}
				}
				if err := end(s, w.clock()); err != nil {
					t.Fatal(err)
				}
				got := runState(t, s, "r-1")
				switch {
				case hand && (got.State != dispatcherapi.StateQueued || got.Reason != reasonHandedBack):
					t.Errorf("the Run is %s (%q), want queued by the hand-back", got.State, got.Reason)
				case !hand && got.State != dispatcherapi.StateWaitingOnPerson:
					t.Errorf("the Run is %s (%q), want it to wait on a person", got.State, got.Reason)
				}
				if n := count(t, s, `SELECT count(*) FROM outbox WHERE body LIKE '%"preemption.restart":true%'
					OR body LIKE '%"machine_lost.restart":true%'`); n != 0 {
					t.Errorf("%d events of a restart after a lost machine, want none", n)
				}
				if n := count(t, s, `SELECT count(*) FROM executions WHERE lost_restarted = 1`); n != 0 {
					t.Errorf("%d Executions count as restarted, want none", n)
				}
			})
		}
	}
}

// A take-over that was idle for its idle limit: the wrapper's idle call
// hands the Run back with the message that Ana left, and the end queues
// the Run, on the end call and with no end call. The Dispatcher is the
// actor, so the message is no intervention. A second idle call (the
// wrapper's retry) keeps no second message.
func TestAnIdleTakeOverIsHandedBackWithTheMessageThatThePersonLeft(t *testing.T) {
	code := 1
	for name, end := range map[string]func(*store, time.Time) error{
		"the end call": func(s *store, at time.Time) error {
			return s.endExecution("t-1", dispatcherapi.ExecutionEnd{Reason: dispatcherapi.EndHandedBack,
				Error: "the take-over was idle for 30m0s (the idle limit)"}, at)
		},
		"no end call, after the save": func(s *store, at time.Time) error {
			_, err := s.failExecution("t-1", "the wrapper exited with code 1", &code, at)
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			w := newAdminWorld(t)
			handBackPeople(w)
			takenOverRun(t, w, "0.28.0")
			s := w.d.store
			e, err := s.execution("t-1")
			if err != nil {
				t.Fatal(err)
			}
			for range 2 {
				if err := s.handBackIdle(e, w.clock()); err != nil {
					t.Fatal(err)
				}
			}
			want := []string{"ana@example.com left the take-over: continue the task, and report when it is done."}
			if got := keptMessages(t, s); !slices.Equal(got, want) {
				t.Errorf("the Run keeps %q, want %q", got, want)
			}
			if got := handBackCommands(t, s); len(got) != 1 || !got[0].IdleLimit {
				t.Errorf("the hand-back commands %+v, want one of the idle limit", got)
			}
			if n := count(t, s, `SELECT count(*) FROM outbox WHERE body LIKE '%"event.kind":"hand_back"%'
				AND body LIKE '%"actor.kind":"dispatcher"%'`); n != 1 {
				t.Errorf("%d hand_back events of the Dispatcher, want 1", n)
			}
			if n := count(t, s, `SELECT count(*) FROM run_counts WHERE run_id = 'r-1' AND name = 'message'`); n != 0 {
				t.Errorf("the message of the idle take-over counts as %d interventions, want none", n)
			}
			if err := end(s, w.clock()); err != nil {
				t.Fatal(err)
			}
			if got := runState(t, s, "r-1"); got.State != dispatcherapi.StateQueued || got.Reason != reasonHandedBack {
				t.Errorf("the Run is %s (%q), want queued by the hand-back", got.State, got.Reason)
			}
			if err := s.handBackIdle(e, w.clock()); !errors.Is(err, errEnded) {
				t.Errorf("an idle call after the end gives %v, want errEnded", err)
			}
		})
	}
}

// handBackCommands are the hand-back commands of the take-over t-1, as the
// wrapper gets them.
func handBackCommands(t *testing.T, s *store) []dispatcherapi.Command {
	t.Helper()
	list, err := commandsIn(s.db, "t-1", 0, dispatcherapi.CommandHandBack)
	if err != nil {
		t.Fatal(err)
	}
	return list
}

// After a person's hand-back, the idle call keeps no message of its own:
// the person's message goes to the agent. The one hand-back command is the
// person's, so the take-over does not end with the idle limit as its
// error.
func TestAnIdleCallAfterAHandBackKeepsOnlyThePersonsMessage(t *testing.T) {
	w := newAdminWorld(t)
	handBackPeople(w)
	takenOverRun(t, w, "0.28.0")
	s := w.d.store
	if rec := handBackCall(w, "stk_ana", "r-1", `{"text":"Open the PR"}`); rec.Code != http.StatusOK {
		t.Fatalf("the hand-back: %d %s", rec.Code, rec.Body)
	}
	e, err := s.execution("t-1")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.handBackIdle(e, w.clock()); err != nil {
		t.Fatal(err)
	}
	if got := keptMessages(t, s); !slices.Equal(got, []string{"Open the PR"}) {
		t.Errorf("the Run keeps %q, want only Ana's message", got)
	}
	if got := handBackCommands(t, s); len(got) != 1 || got[0].IdleLimit {
		t.Errorf("the hand-back commands %+v, want only Ana's", got)
	}
}

// A report of the take-over is the end of its work: at the idle limit,
// the Dispatcher refuses the idle call, the wrapper ends the take-over
// with EndTimeout, and the Run gets the report's outcome. A report asks
// for no more work, so the Run keeps no message of its own.
func TestAnIdleTakeOverWithAReportKeepsTheReportsOutcome(t *testing.T) {
	for outcome, want := range map[string]dispatcherapi.Run{
		dispatcherapi.OutcomeDone: {State: dispatcherapi.StateDone, Summary: "The PR is open."},
		dispatcherapi.OutcomeNeedsAPerson: {State: dispatcherapi.StateWaitingOnPerson, Reason: "needs a person",
			Question: "Which cart?", Summary: "The PR is open."},
		dispatcherapi.OutcomeFailed: {State: dispatcherapi.StateFailed, Reason: "The PR is open.", Summary: "The PR is open."},
	} {
		t.Run(outcome, func(t *testing.T) {
			w := newAdminWorld(t)
			handBackPeople(w)
			takenOverRun(t, w, "0.28.0")
			s := w.d.store
			report := dispatcherapi.Report{Outcome: outcome, Summary: "The PR is open."}
			if outcome == dispatcherapi.OutcomeNeedsAPerson {
				report.Question = "Which cart?"
			}
			idleAfterReport(t, w, report)
			if got := keptMessages(t, s); len(got) != 0 {
				t.Errorf("the Run keeps %q, want no message", got)
			}
			if got := handBackCommands(t, s); len(got) != 0 {
				t.Errorf("the hand-back commands %+v, want none", got)
			}
			endIdleTakeOver(t, w)
			got := runState(t, s, "r-1")
			if got.State != want.State || got.Reason != want.Reason || got.Question != want.Question || got.Summary != want.Summary {
				t.Errorf("the Run is %s (%q), question %q, summary %q, want %s (%q), %q, %q", got.State, got.Reason,
					got.Question, got.Summary, want.State, want.Reason, want.Question, want.Summary)
			}
		})
	}
}

// A message that the Run kept during the take-over still continues it.
func TestAMessageToATakeOverWithAReportContinuesTheRunAtTheIdleLimit(t *testing.T) {
	w := newAdminWorld(t)
	handBackPeople(w)
	takenOverRun(t, w, "0.28.0")
	if _, err := w.d.store.acceptMessage("7", "r-1", ana, "Also fix the total", w.clock()); err != nil {
		t.Fatal(err)
	}
	idleAfterReport(t, w, dispatcherapi.Report{Outcome: dispatcherapi.OutcomeDone, Summary: "The PR is open."})
	endIdleTakeOver(t, w)
	if got := runState(t, w.d.store, "r-1"); got.State != dispatcherapi.StateQueued || got.Reason != reasonMessagesAfterTakeOver {
		t.Errorf("the Run is %s (%q), want queued for the message", got.State, got.Reason)
	}
}

// A person's hand-back continues the Run, also after a report and when
// the take-over is idle before it ends.
func TestAPersonsHandBackAfterAReportContinuesTheRun(t *testing.T) {
	w := newAdminWorld(t)
	handBackPeople(w)
	takenOverRun(t, w, "0.28.0")
	s := w.d.store
	if err := s.saveReport("t-1", dispatcherapi.Report{Outcome: dispatcherapi.OutcomeDone, Summary: "Done"}, w.clock()); err != nil {
		t.Fatal(err)
	}
	if rec := handBackCall(w, "stk_ana", "r-1", `{"text":"Open the PR"}`); rec.Code != http.StatusOK {
		t.Fatalf("the hand-back: %d %s", rec.Code, rec.Body)
	}
	e, err := s.execution("t-1")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.handBackIdle(e, w.clock()); err != nil {
		t.Errorf("the idle call after the hand-back gives %v, want none", err)
	}
	if err := s.endExecution("t-1", dispatcherapi.ExecutionEnd{Reason: dispatcherapi.EndHandedBack}, w.clock()); err != nil {
		t.Fatal(err)
	}
	if got := runState(t, s, "r-1"); got.State != dispatcherapi.StateQueued || got.Reason != reasonHandedBack {
		t.Errorf("the Run is %s (%q), want queued by the hand-back", got.State, got.Reason)
	}
}

// idleAfterReport makes the report of t-1, and then its idle call, which
// the Dispatcher refuses with a conflict.
func idleAfterReport(t *testing.T, w *adminWorld, report dispatcherapi.Report) {
	t.Helper()
	s := w.d.store
	if err := s.saveReport("t-1", report, w.clock()); err != nil {
		t.Fatal(err)
	}
	e, err := s.execution("t-1")
	if err != nil {
		t.Fatal(err)
	}
	idle := httptest.NewRecorder()
	w.d.takeOverIdle(idle, httptest.NewRequest(http.MethodPost, "/", nil), e)
	if idle.Code != http.StatusConflict {
		t.Fatalf("the idle call: %d %s, want 409", idle.Code, idle.Body)
	}
}

// endIdleTakeOver ends t-1 as the wrapper does after a conflict at the
// idle call.
func endIdleTakeOver(t *testing.T, w *adminWorld) {
	t.Helper()
	if err := w.d.store.endExecution("t-1", dispatcherapi.ExecutionEnd{Reason: dispatcherapi.EndTimeout,
		Error: "the take-over was idle for 30m0s (the idle limit)"}, w.clock()); err != nil {
		t.Fatal(err)
	}
}

// The idle call gives its hand-back command to the commands call that
// already waits: the command does not wait for the end of that call.
func TestTheIdleCallWakesTheCommandsCallThatWaits(t *testing.T) {
	w := newAdminWorld(t)
	handBackPeople(w)
	takenOverRun(t, w, "0.28.0")
	e, err := w.d.store.execution("t-1")
	if err != nil {
		t.Fatal(err)
	}
	polled := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		defer close(done)
		w.d.commands(polled, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"after":0}`)), e)
	}()
	// The commands call must read that there is no command, and wait.
	time.Sleep(200 * time.Millisecond)

	idle := httptest.NewRecorder()
	w.d.takeOverIdle(idle, httptest.NewRequest(http.MethodPost, "/", nil), e)

	if idle.Code != http.StatusNoContent {
		t.Fatalf("the idle call: %d %s", idle.Code, idle.Body)
	}
	select {
	case <-done:
	case <-time.After(pollWait / 2):
		t.Fatalf("the commands call still waits %s after the idle call", pollWait/2)
	}
	if !strings.Contains(polled.Body.String(), `"kind":"hand_back","idle_limit":true`) {
		t.Errorf("the commands call gave %s, want the hand-back of the idle limit", polled.Body)
	}
}

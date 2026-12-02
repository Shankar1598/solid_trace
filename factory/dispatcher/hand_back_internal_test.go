package dispatcher

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/solidtrace/cli/dispatcherapi"
	"github.com/solidtrace/factory/internal/recorder"
)

// The hand-back through the API: who can hand a Run back, the message
// that the Run keeps, the one hand-back command, and the Run that the end
// of the take-over queues.

var ana = actor{kind: actorPerson, id: "201", name: "ana@example.com"}

// handBackPeople gives Ana (who takes the Run over) and Ben active
// factory tokens as members of Organization 7, and Dana as an Admin.
func handBackPeople(w *adminWorld) {
	for _, p := range []struct{ token, sub, name, role string }{
		{"stk_ana", ana.id, ana.name, "member"}, {"stk_ben", "202", "ben@example.com", "member"},
		{"stk_dana", "203", "dana@example.com", "admin"},
	} {
		w.solidTrace.Token(p.token, recorder.Answer{Sub: p.sub, Username: p.name, Scope: "factory",
			Organizations: []recorder.Organization{{ID: 7, Slug: "example", Name: "Example", Role: p.role}}})
	}
}

// takenOverRun makes the Run r-1, whose headless Execution e-1 Ana took
// over: the take-over Execution t-1 runs, and its wrapper gave version.
func takenOverRun(t *testing.T, w *adminWorld, version string) {
	t.Helper()
	s := w.d.store
	startedExecution(t, w)
	if _, err := s.db.Exec(`UPDATE executions SET workload = 'w-1' WHERE id = 'e-1'`); err != nil {
		t.Fatal(err)
	}
	if err := s.setPlace("e-1", dispatcherapi.TaskRequest{Version: version}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.takeOver("7", "r-1", ana, "t-1", w.clock()); err != nil {
		t.Fatal(err)
	}
	if err := s.endExecution("e-1", dispatcherapi.ExecutionEnd{Reason: dispatcherapi.EndTakenOver}, w.clock()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.startExecution("t-1", w.clock(), defaultLimits); err != nil {
		t.Fatal(err)
	}
	if err := s.setPlace("t-1", dispatcherapi.TaskRequest{Version: version}); err != nil {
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

func TestAHandBackIsRefusedForNoRunARunThatIsNotTakenOverAndAWrapperFromBefore(t *testing.T) {
	for name, c := range map[string]struct {
		run, version string
		takeOver     bool
		status       int
		says         string
	}{
		"no Run":                {run: "r-9", version: "0.28.0", takeOver: true, status: http.StatusNotFound, says: "no Run r-9"},
		"a running Run":         {run: "r-1", status: http.StatusConflict, says: "the Run is running: only a taken-over Run"},
		"a wrapper from before": {run: "r-1", takeOver: true, status: http.StatusConflict, says: "from before the hand-back"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newAdminWorld(t)
			handBackPeople(w)
			if c.takeOver {
				takenOverRun(t, w, c.version)
			} else {
				startedExecution(t, w)
			}
			rec := handBackCall(w, "stk_ana", c.run, `{"text":"Go on"}`)
			if rec.Code != c.status || !strings.Contains(rec.Body.String(), c.says) {
				t.Errorf("the hand-back: %d %s, want %d that says %q", rec.Code, rec.Body, c.status, c.says)
			}
			if n := count(t, w.d.store, `SELECT count(*) FROM messages`); n != 0 {
				t.Errorf("the refused hand-back kept %d messages", n)
			}
		})
	}
}

// A wrapper that ends with no end call after a hand-back (it saved, then
// failed): the Run is queued with the hand-back's message, as at the end
// call. With no hand-back, the Run waits on a person.
func TestATakeOverThatEndsWithNoEndCallAfterAHandBackQueuesTheRun(t *testing.T) {
	for name, hand := range map[string]bool{"a hand-back": true, "no hand-back": false} {
		t.Run(name, func(t *testing.T) {
			w := newAdminWorld(t)
			handBackPeople(w)
			takenOverRun(t, w, "0.28.0")
			s := w.d.store
			if hand {
				if rec := handBackCall(w, "stk_ana", "r-1", ""); rec.Code != http.StatusOK {
					t.Fatalf("the hand-back: %d %s", rec.Code, rec.Body)
				}
			}
			code := 1
			if ended, err := s.failExecution("t-1", "the wrapper exited with code 1", &code, w.clock()); !ended || err != nil {
				t.Fatalf("the end with no end call: %v %v", ended, err)
			}
			got := runState(t, s, "r-1")
			switch {
			case hand && (got.State != dispatcherapi.StateQueued || got.Reason != reasonHandedBack):
				t.Errorf("the Run is %s (%q), want queued by the hand-back", got.State, got.Reason)
			case !hand && got.State != dispatcherapi.StateWaitingOnPerson:
				t.Errorf("the Run is %s (%q), want it to wait on a person", got.State, got.Reason)
			}
		})
	}
}

package dispatcher

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
)

// environmentRun makes the dev environment r-1 of Ana in the Organization
// 7 on dev-us-east1, with the Execution e-1 dispatched. With started,
// the wrapper of e-1 took its task: Ana has the Run.
func environmentRun(t *testing.T, s *store, at time.Time, started bool) {
	t.Helper()
	run := storedRun{Run: dispatcherapi.Run{ID: "r-1", Organization: "example", Project: "shop",
		State: dispatcherapi.StateQueued, CreatedAt: at}, organizationID: "7", projectID: "42"}
	run.asEnvironment(MachineKind{Name: "dev-us-east1", Purpose: PurposeEnvironment, Max: 15},
		person{id: ana.id, name: ana.name})
	if err := s.insertEnvironmentRun(run, 15); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.addExecution("r-1", "e-1", at); !ok || err != nil {
		t.Fatalf("add the Execution: %v %v", ok, err)
	}
	if !started {
		return
	}
	if _, err := s.startExecution("e-1", at, defaultLimits); err != nil {
		t.Fatal(err)
	}
	if got := runState(t, s, "r-1"); got.State != dispatcherapi.StateTakenOver {
		t.Fatalf("the started dev environment is %s, want taken over", got.State)
	}
}

// The wrapper of a dev environment's Execution has no report, PR, Stop
// hook or idle hand-back call. The same calls of a task Run go through.
func TestTheWrapperOfADevEnvironmentHasNoCallOfAnAgent(t *testing.T) {
	w := newAdminWorld(t)
	environmentRun(t, w.d.store, w.clock(), true)
	e, err := w.d.store.execution("e-1")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		action runAction
		next   executionHandler
		want   string
	}{
		{actionReport, w.d.report, "it takes no report"},
		{actionPR, w.d.pr, "it opens no PR"},
		{actionCompareEnd, w.d.compareEnd, "it has no Stop hook and takes no message"},
		{actionIdleHandBack, w.d.takeOverIdle, "its wrapper ends it at its idle limit, with no hand-back"},
	} {
		rec := httptest.NewRecorder()
		refusedByExecutionKind(c.action, c.next)(rec, httptest.NewRequest("POST", "/", strings.NewReader("{}")), e)
		if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "the Run is a dev environment: "+c.want) {
			t.Errorf("%q: %d %s, want 409", c.want, rec.Code, rec.Body)
		}
		called := false
		task := e
		task.kind = dispatcherapi.RunTask
		refusedByExecutionKind(c.action, func(http.ResponseWriter, *http.Request, storedExecution) { called = true })(
			httptest.NewRecorder(), httptest.NewRequest("POST", "/", nil), task)
		if !called {
			t.Errorf("%q: the call of a task Run did not go through", c.want)
		}
	}
	if n := count(t, w.d.store, `SELECT count(*) FROM commands`); n != 0 {
		t.Errorf("the refused calls made %d commands", n)
	}
}

// A trigger-word comment does not reach a dev environment. (A dev
// environment has no ticket, so this is the second guard.)
func TestATriggerCommentIsNoMessageToADevEnvironment(t *testing.T) {
	s := testStore(t, t.TempDir()+"/d.sqlite3")
	at := time.Date(2026, 11, 14, 9, 0, 0, 0, time.UTC)
	environmentRun(t, s, at, true)
	_, err := s.acceptTicketComment("c-1", "T-1", commentRun{id: "r-1", organizationID: "7", createdAt: at},
		TicketComment{ID: "k-1", Text: "/agent run the tests", CreatedAt: at, Insider: true,
			By: TrackerUser{ID: "u-1", Name: "Ana"}}, "run the tests", nil, at)
	var refused *notMessageable
	if !errors.As(err, &refused) || !strings.Contains(refused.Error(), "the Run is a dev environment") {
		t.Errorf("the comment: %v, want the refusal of a dev environment", err)
	}
	if n := count(t, s, `SELECT count(*) FROM messages`); n != 0 {
		t.Errorf("the dev environment keeps %d messages", n)
	}
}

// A dev environment ends as stopped, however its Execution ends: it
// never waits on a person, and it is never queued again, also after a
// lost machine.
func TestADevEnvironmentEndsAsStopped(t *testing.T) {
	code := 1
	for _, c := range []struct {
		name    string
		started bool
		end     func(*store, time.Time) error
		reason  string
	}{
		{"the wrapper's total limit", true, func(s *store, at time.Time) error {
			return s.endExecution("e-1", dispatcherapi.ExecutionEnd{Reason: dispatcherapi.EndTimeout,
				Error: "the total limit of 12h0m0s"}, at)
		}, "timeout: the total limit of 12h0m0s"},
		{"the end of the shell", true, func(s *store, at time.Time) error {
			return s.endExecution("e-1", dispatcherapi.ExecutionEnd{Reason: dispatcherapi.EndSessionEnded}, at)
		}, dispatcherapi.EndSessionEnded},
		{"a preempted machine", true, func(s *store, at time.Time) error {
			return s.endExecution("e-1", dispatcherapi.ExecutionEnd{Reason: dispatcherapi.EndPreempted}, at)
		}, dispatcherapi.EndPreempted},
		{"a lost machine", true, func(s *store, at time.Time) error {
			_, err := s.loseMachine("e-1", at)
			return err
		}, reasonMachineLost},
		{"a wrapper that exited", true, func(s *store, at time.Time) error {
			_, err := s.failExecution("e-1", "the wrapper exited with code 1", &code, at)
			return err
		}, "the wrapper exited with code 1"},
		{"a wrapper that did not start", false, func(s *store, at time.Time) error {
			_, err := s.failExecution("e-1", "the Runner could not start the Execution", nil, at)
			return err
		}, "the Runner could not start the Execution"},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := testStore(t, t.TempDir()+"/d.sqlite3")
			at := time.Date(2026, 11, 14, 9, 0, 0, 0, time.UTC)
			environmentRun(t, s, at, c.started)
			if err := c.end(s, at.Add(time.Hour)); err != nil {
				t.Fatal(err)
			}
			if got := runState(t, s, "r-1"); got.State != dispatcherapi.StateStopped || got.Reason != c.reason {
				t.Errorf("the dev environment is %s (%q), want stopped (%q)", got.State, got.Reason, c.reason)
			}
			if queued, err := s.queuedRuns(); err != nil || slices.Contains(queued, "r-1") {
				t.Errorf("the queue is %v (%v): a dev environment is never queued again", queued, err)
			}
			if n := count(t, s, `SELECT lost_restarted FROM executions WHERE id = 'e-1'`); n != 0 {
				t.Error("the lost machine restarted the dev environment")
			}
		})
	}
}

// A stop wins over the end that follows it: the Run keeps the stop's
// reason.
func TestTheEndAfterAStopKeepsTheStop(t *testing.T) {
	s := testStore(t, t.TempDir()+"/d.sqlite3")
	at := time.Date(2026, 11, 14, 9, 0, 0, 0, time.UTC)
	environmentRun(t, s, at, true)
	if err := s.stopRun("7", "r-1", ana, "stopped by "+ana.name, at.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := s.endExecution("e-1", dispatcherapi.ExecutionEnd{Reason: dispatcherapi.EndStopped},
		at.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if got := runState(t, s, "r-1"); got.State != dispatcherapi.StateStopped || got.Reason != "stopped by "+ana.name {
		t.Errorf("the dev environment is %s (%q), want stopped by Ana", got.State, got.Reason)
	}
}

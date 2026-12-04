package dispatcher

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
	"github.com/solidtrace/factory/internal/recorder"
)

// environmentRun makes the dev environment r1 of Ana in the Organization
// 7 on dev-us-east1, with the Execution e1 dispatched. With started,
// the wrapper of e1 took its task: Ana has the Run.
func environmentRun(t *testing.T, s *store, at time.Time, started bool) {
	t.Helper()
	run := storedRun{Run: dispatcherapi.Run{ID: "r1", Organization: "example", Project: "shop",
		State: dispatcherapi.StateQueued, StartedBy: dispatcherapi.Person{ID: ana.id, Name: ana.name}, CreatedAt: at},
		organizationID: "7", projectID: "42"}
	run.asEnvironment(MachineKind{Name: "dev-us-east1", Purpose: PurposeEnvironment, Max: 15},
		person{id: ana.id, email: ana.name}, false)
	if err := s.insertEnvironmentRun(run, 15); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.addExecution("r1", "e1", at); !ok || err != nil {
		t.Fatalf("add the Execution: %v %v", ok, err)
	}
	if !started {
		return
	}
	if _, err := s.startExecution("e1", at, defaultLimits); err != nil {
		t.Fatal(err)
	}
	if got := runState(t, s, "r1"); got.State != dispatcherapi.StateTakenOver {
		t.Fatalf("the started dev environment is %s, want taken over", got.State)
	}
}

// jwtRunner is a Runner whose workload is the subject of the JWT that a
// test signs (testJWKS), and that starts nothing.
type jwtRunner struct{ jwks string }

func (r jwtRunner) Dispatch(context.Context, RunnerExecution) (string, error) { return "w", nil }
func (r jwtRunner) Workload(_ context.Context, identity Identity) (string, error) {
	return identity.Subject, nil
}
func (r jwtRunner) Events(ctx context.Context, _ int) ([]RunnerEvent, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}
func (r jwtRunner) Stop(context.Context, string) error { return nil }
func (r jwtRunner) JWKSURL() string                    { return r.jwks }

// environmentWorld is a Dispatcher with a Runner, a pool with no account,
// the Factory settings of the Project 42, and the dev environment r1 of
// Ana, whose Execution e1 (of the workload w) is dispatched. call sends
// a call through the Dispatcher's handler: a person's call with Ana's
// token, a wrapper's call with the JWT of e1.
type environmentWorld struct {
	d    *Dispatcher
	jwks *testJWKS
	now  time.Time
}

const anaToken = "stk_ana"

func newEnvironmentWorld(t *testing.T) *environmentWorld {
	t.Helper()
	w := &environmentWorld{now: time.Date(2026, 11, 14, 9, 0, 0, 0, time.UTC)}
	solidTrace := recorder.New(adminCallerToken)
	t.Cleanup(solidTrace.Close)
	solidTrace.Token(adminCallerToken, recorder.Answer{Sub: "1", Scope: "run_events:write",
		Organizations: []recorder.Organization{{ID: 7, Slug: "example", Name: "Example", Role: "admin"}}})
	solidTrace.Token(anaToken, recorder.Answer{Sub: ana.id, Username: ana.name, Scope: "factory",
		Organizations: []recorder.Organization{{ID: 7, Slug: "example", Name: "Example", Role: "member"}}})
	// The store is ready before the Dispatcher's loops start, so that its
	// dispatch loop finds no queued Run with no Execution.
	path := filepath.Join(t.TempDir(), "dispatcher.sqlite3")
	key, _ := base64.StdEncoding.DecodeString(testEncryptionKey)
	s, err := openStore(path, key)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.saveSettings("7", "42", "shop", dispatcherapi.SaveFactorySettings{
		Repository: "bitbucket.org/example/shop", BaseBranch: "main"}, "", nil, person{id: "1", email: "dana@example.com"},
		w.now); err != nil {
		t.Fatal(err)
	}
	if err := s.setPersonForgeToken("7", ana.id, "ATATT-ana", dispatcherapi.Committer{Name: "Ana", Email: ana.name},
		w.now); err != nil {
		t.Fatal(err)
	}
	environmentRun(t, s, w.now, false)
	if err := s.setWorkload("e1", "w"); err != nil {
		t.Fatal(err)
	}
	s.close()
	jwks, srv := newTestJWKS(t)
	w.jwks = jwks
	d, err := Open(Config{SolidTraceURL: solidTrace.URL(), SolidTraceToken: adminCallerToken, Database: path,
		EncryptionKey: testEncryptionKey}, Options{Now: func() time.Time { return w.now },
		Runner: jwtRunner{jwks: srv.URL}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	w.d = d
	return w
}

// call sends POST path (under dispatcherapi.Path) with body: a wrapper's
// call (a path under /executions/) with the JWT of e1, else Ana's call.
func (w *environmentWorld) call(t *testing.T, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	data, _ := json.Marshal(body)
	req := httptest.NewRequest(http.MethodPost, dispatcherapi.Path+path, strings.NewReader(string(data)))
	token := anaToken
	if strings.HasPrefix(path, "/executions/") {
		token = w.jwks.sign(t, "k1", w.now)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	w.d.Handler().ServeHTTP(rec, req)
	return rec
}

// A dev environment's Execution takes no subscription account: it gets
// its Execution with no account in the pool, and its task gives no
// account token, no token for Agent sessions and no Agent session id.
func TestADevEnvironmentTakesNoAccount(t *testing.T) {
	w := newEnvironmentWorld(t)
	var account, reason string
	if err := w.d.store.db.QueryRow(`SELECT e.account, r.reason FROM executions e JOIN runs r ON r.id = e.run_id
		WHERE e.id = 'e1'`).Scan(&account, &reason); err != nil {
		t.Fatal(err)
	}
	if account != "" || reason != reasonWaitingForVM {
		t.Errorf("with no account in the pool, e1 has the account %q and its Run the reason %q; want none and %q",
			account, reason, reasonWaitingForVM)
	}

	rec := w.call(t, "/executions/e1/task", map[string]string{})
	var task dispatcherapi.Task
	if err := json.Unmarshal(rec.Body.Bytes(), &task); rec.Code != http.StatusOK || err != nil {
		t.Fatalf("the task call: %d %s", rec.Code, rec.Body)
	}
	if task.AccountToken != "" || task.Uploads.Token != "" || task.SessionID != "" || task.MCP != nil ||
		task.Form != dispatcherapi.FormInteractive {
		t.Errorf("the task is %+v, want no account token, no tokens of an agent, and the interactive form", task)
	}
	if n := count(t, w.d.store, `SELECT count(*) FROM run_sessions`); n != 0 {
		t.Errorf("the dev environment has %d Agent sessions", n)
	}

	// An end at the usage limit (no wrapper of a shell sends one) does not
	// mark an account or wait on one: the dev environment stops.
	if rec := w.call(t, "/executions/e1/end", dispatcherapi.ExecutionEnd{Reason: dispatcherapi.EndUsageLimit}); rec.Code != http.StatusNoContent {
		t.Fatalf("the end: %d %s", rec.Code, rec.Body)
	}
	if got := runState(t, w.d.store, "r1"); got.State != dispatcherapi.StateStopped {
		t.Errorf("the dev environment is %s (%q), want stopped", got.State, got.Reason)
	}
}

// Each action that a dev environment refuses is refused through its
// route, a person's or the wrapper's, with the reason, and changes
// nothing. The test reads the table of refusals: a new refused action
// with no route, or with a route that is not behind the check, fails it.
func TestEachRefusalOfADevEnvironmentGoesThroughItsRoute(t *testing.T) {
	w := newEnvironmentWorld(t)
	if rec := w.call(t, "/executions/e1/task", map[string]string{}); rec.Code != http.StatusOK {
		t.Fatalf("the task call: %d %s", rec.Code, rec.Body)
	}
	for a, why := range environmentRefusals {
		path, ok := actionPaths[a]
		if !ok {
			t.Errorf("the refusal %q has no route", why)
			continue
		}
		id := "r1"
		if strings.HasPrefix(path, "/executions/") {
			id = "e1"
		}
		rec := w.call(t, strings.Replace(path, "{id}", id, 1), map[string]string{})
		var problem dispatcherapi.Problem
		json.Unmarshal(rec.Body.Bytes(), &problem)
		if rec.Code != http.StatusConflict || problem.Error != why {
			t.Errorf("POST %s: %d %s, want 409 with %q", path, rec.Code, rec.Body, why)
		}
	}
	if got := runState(t, w.d.store, "r1"); got.State != dispatcherapi.StateTakenOver {
		t.Errorf("after the refused calls, the dev environment is %s (%q)", got.State, got.Reason)
	}
	for _, table := range []string{"commands", "messages", "run_sessions"} {
		if n := count(t, w.d.store, `SELECT count(*) FROM `+table); n != 0 {
			t.Errorf("the refused calls made %d rows in %s", n, table)
		}
	}
}

// A trigger-word comment does not reach a dev environment. (A dev
// environment has no ticket, so this is the second guard.)
func TestATriggerCommentIsNoMessageToADevEnvironment(t *testing.T) {
	s := testStore(t, t.TempDir()+"/d.sqlite3")
	at := time.Date(2026, 11, 14, 9, 0, 0, 0, time.UTC)
	environmentRun(t, s, at, true)
	_, err := s.acceptTicketComment("c-1", "T-1", commentRun{id: "r1", organizationID: "7", createdAt: at},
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
			return s.endExecution("e1", dispatcherapi.ExecutionEnd{Reason: dispatcherapi.EndTimeout,
				Error: "the total limit of 12h0m0s"}, at)
		}, "timeout: the total limit of 12h0m0s"},
		{"the end of the shell", true, func(s *store, at time.Time) error {
			return s.endExecution("e1", dispatcherapi.ExecutionEnd{Reason: dispatcherapi.EndSessionEnded}, at)
		}, dispatcherapi.EndSessionEnded},
		{"a preempted machine", true, func(s *store, at time.Time) error {
			return s.endExecution("e1", dispatcherapi.ExecutionEnd{Reason: dispatcherapi.EndPreempted}, at)
		}, dispatcherapi.EndPreempted},
		{"a lost machine", true, func(s *store, at time.Time) error {
			_, err := s.loseMachine("e1", at)
			return err
		}, reasonMachineLost},
		{"a wrapper that exited", true, func(s *store, at time.Time) error {
			_, err := s.failExecution("e1", "the wrapper exited with code 1", &code, at)
			return err
		}, "the wrapper exited with code 1"},
		{"a wrapper that did not start", false, func(s *store, at time.Time) error {
			_, err := s.failExecution("e1", "the Runner could not start the Execution", nil, at)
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
			if got := runState(t, s, "r1"); got.State != dispatcherapi.StateStopped || got.Reason != c.reason {
				t.Errorf("the dev environment is %s (%q), want stopped (%q)", got.State, got.Reason, c.reason)
			}
			if queued, err := s.queuedRuns(); err != nil || slices.Contains(queued, "r1") {
				t.Errorf("the queue is %v (%v): a dev environment is never queued again", queued, err)
			}
			if n := count(t, s, `SELECT lost_restarted FROM executions WHERE id = 'e1'`); n != 0 {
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
	if err := s.stopRun("7", "r1", ana, "stopped by "+ana.name, at.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := s.endExecution("e1", dispatcherapi.ExecutionEnd{Reason: dispatcherapi.EndStopped},
		at.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if got := runState(t, s, "r1"); got.State != dispatcherapi.StateStopped || got.Reason != "stopped by "+ana.name {
		t.Errorf("the dev environment is %s (%q), want stopped by Ana", got.State, got.Reason)
	}
}

// The step call takes only a start step of a running Execution: an
// unknown step is refused, as is a step after the end. A second step of
// the shell keeps the time that the shell was ready first.
func TestTheStepCallRefusesAnUnknownStepAndAnEndedExecution(t *testing.T) {
	w := newEnvironmentWorld(t)
	if rec := w.call(t, "/executions/e1/task", map[string]string{}); rec.Code != http.StatusOK {
		t.Fatalf("the task call: %d %s", rec.Code, rec.Body)
	}
	step := func(name string) *httptest.ResponseRecorder {
		return w.call(t, "/executions/e1/step", dispatcherapi.StartStep{Step: name, At: w.now})
	}
	readyAt := func() *time.Time {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, dispatcherapi.Path+"/runs/r1", nil)
		req.Header.Set("Authorization", "Bearer "+anaToken)
		rec := httptest.NewRecorder()
		w.d.Handler().ServeHTTP(rec, req)
		var run dispatcherapi.Run
		if err := json.Unmarshal(rec.Body.Bytes(), &run); rec.Code != http.StatusOK || err != nil ||
			len(run.Executions) != 1 {
			t.Fatalf("get the Run: %d %s", rec.Code, rec.Body)
		}
		return run.Executions[0].ReadyAt
	}

	rec := step("coffee")
	var problem dispatcherapi.Problem
	json.Unmarshal(rec.Body.Bytes(), &problem)
	if rec.Code != http.StatusBadRequest || problem.Error != "the step must be one of cloned, setup returned, shell ready" {
		t.Errorf("the unknown step: %d %s, want 400", rec.Code, rec.Body)
	}
	if got := readyAt(); got != nil {
		t.Errorf("before the shell's step, the Execution is ready at %s", got)
	}

	first := w.now
	if rec := step(dispatcherapi.StepReady); rec.Code != http.StatusNoContent {
		t.Fatalf("the shell's step: %d %s", rec.Code, rec.Body)
	}
	w.now = w.now.Add(time.Minute)
	if rec := step(dispatcherapi.StepReady); rec.Code != http.StatusNoContent {
		t.Fatalf("the second shell's step: %d %s", rec.Code, rec.Body)
	}
	if got := readyAt(); got == nil || !got.Equal(first) {
		t.Errorf("after two steps of the shell, the Execution is ready at %v, want the first, %s", got, first)
	}

	end := dispatcherapi.ExecutionEnd{Reason: dispatcherapi.EndStopped}
	if rec := w.call(t, "/executions/e1/end", end); rec.Code != http.StatusNoContent {
		t.Fatalf("the end: %d %s", rec.Code, rec.Body)
	}
	if rec := step(dispatcherapi.StepSetup); rec.Code != http.StatusConflict {
		t.Errorf("the step after the end: %d %s, want 409", rec.Code, rec.Body)
	}
}

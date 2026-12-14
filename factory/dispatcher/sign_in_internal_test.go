package dispatcher

import (
	"bytes"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
	"github.com/solidtrace/factory/internal/recorder"
)

const anaSignInToken = "st_ana_dev_environment_sign_in"

func turnSignInOn(t *testing.T, w *adminWorld, at time.Time) {
	t.Helper()
	w.solidTrace.Token(anaSignInToken, recorder.Answer{TokenType: "api_token", Sub: "1",
		Scope: "sessions:write mcp tokens:create", Organizations: []recorder.Organization{{ID: 7, Slug: "example"}}})
	if err := w.d.store.setPersonToken(signInToken, "7", "1", anaSignInToken, at); err != nil {
		t.Fatal(err)
	}
}

func childrenOf(r *recorder.Recorder, parent string) []recorder.ChildToken {
	var found []recorder.ChildToken
	for _, c := range r.ChildTokens() {
		if c.Parent == parent {
			found = append(found, c)
		}
	}
	return found
}

func TestOnlyTheStartersDevEnvironmentsGetAChildOfTheirSignInToken(t *testing.T) {
	w := newAdminWorld(t)
	d, now := w.d, w.clock()
	saveBitbucketProject(t, d, now)
	for _, id := range []string{"1", "2"} {
		setForgeToken(t, d.store, id, "ATATT-"+id, dispatcherapi.Committer{Name: id, Email: id}, now)
	}
	turnSignInOn(t, w, now)
	var sealed []byte
	if err := d.store.db.QueryRow(`SELECT token FROM person_sign_in_tokens WHERE person_id = '1'`).Scan(&sealed); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sealed, []byte(anaSignInToken)) {
		t.Fatal("the database holds the sign-in token in plain text")
	}
	insertStartedRun(t, d.store, "envana", dispatcherapi.RunEnvironment, now)
	insertStartedRun(t, d.store, "taskana", dispatcherapi.RunTask, now)
	insertStartedRun(t, d.store, "envben", dispatcherapi.RunEnvironment, now)
	if _, err := d.store.db.Exec(`UPDATE runs SET started_by_id = '2' WHERE id = 'envben'`); err != nil {
		t.Fatal(err)
	}

	rec, task := taskOf(t, d, "envana", "e-env-ana", now)
	children := childrenOf(w.solidTrace, anaSignInToken)
	if rec.Code != http.StatusOK || task.DevEnvironmentToken == nil || len(children) != 1 {
		t.Fatalf("Ana's dev environment: %d %s, %d children of her sign-in token", rec.Code, rec.Body, len(children))
	}
	limit, err := d.store.totalLimit("e-env-ana")
	if err != nil {
		t.Fatal(err)
	}
	child, expires := children[0], now.Add(limit+tokenMargin).Truncate(time.Second)
	want := dispatcherapi.DevEnvironmentToken{URL: w.solidTrace.URL(), MCPURL: w.solidTrace.URL() + "/mcp", IngestURL: w.solidTrace.URL(),
		Token: child.Secret, ExpiresAt: expires, Person: "ana@example.com", Organization: "example"}
	if *task.DevEnvironmentToken != want {
		t.Errorf("Ana's sign-in is %+v, want %+v", *task.DevEnvironmentToken, want)
	}
	if !slices.Equal(child.Scopes, []string{"sessions:write", "mcp"}) || child.AgentSessionIDs != nil ||
		!child.ExpiresAt.Equal(expires) {
		t.Errorf("the child token has %v, sessions %v, expiry %v; want sessions:write and mcp, no list, %v",
			child.Scopes, child.AgentSessionIDs, child.ExpiresAt, expires)
	}

	for run, why := range map[string]string{"taskana": "Ana's task Run", "envben": "Ben's dev environment"} {
		rec, _ := taskOf(t, d, run, "e-"+run, now)
		if rec.Code != http.StatusOK || bytes.Contains(rec.Body.Bytes(), []byte("dev_environment_token")) {
			t.Errorf("%s: %d, its task has a sign-in: %s", why, rec.Code, rec.Body)
		}
	}
	if got := len(childrenOf(w.solidTrace, anaSignInToken)); got != 1 {
		t.Errorf("Ana's sign-in token has %d children after the other Runs, want 1", got)
	}

	if err := d.store.clearPersonToken(signInToken, "7", "1"); err != nil {
		t.Fatal(err)
	}
	insertStartedRun(t, d.store, "envana2", dispatcherapi.RunEnvironment, now)
	if rec, task := taskOf(t, d, "envana2", "e-env-ana2", now); rec.Code != http.StatusOK || task.DevEnvironmentToken != nil {
		t.Errorf("Ana's dev environment with her switch off: %d, has a sign-in: %v", rec.Code, task.DevEnvironmentToken != nil)
	}
}

func TestTheSignInChildTokenEndsWithTheExecution(t *testing.T) {
	w := newAdminWorld(t)
	d, now := w.d, w.clock()
	saveBitbucketProject(t, d, now)
	setForgeToken(t, d.store, "1", "ATATT-ana", dispatcherapi.Committer{Name: "Ana", Email: "ana@example.com"}, now)
	turnSignInOn(t, w, now)
	insertStartedRun(t, d.store, "env1", dispatcherapi.RunEnvironment, now)
	if rec, task := taskOf(t, d, "env1", "e-env", now); rec.Code != http.StatusOK || task.DevEnvironmentToken == nil {
		t.Fatalf("the task: %d %s, want a sign-in", rec.Code, rec.Body)
	}

	d.endByDispatcher("e-env", "the VM stopped", nil)

	if children := childrenOf(w.solidTrace, anaSignInToken); len(children) != 1 || !children[0].Revoked {
		t.Errorf("Ana's children after the end: %+v, want one, revoked", children)
	}
	if left, err := d.store.tokensToRevoke("e-env"); err != nil || len(left) != 0 {
		t.Errorf("tokens to revoke after the end: %v %v, want none", left, err)
	}
}

func TestAChildTokenOfASwitchThatIsOffIsDoneWithNoRevoke(t *testing.T) {
	w := newAdminWorld(t)
	d, now := w.d, w.clock()
	saveBitbucketProject(t, d, now)
	setForgeToken(t, d.store, "1", "ATATT-ana", dispatcherapi.Committer{Name: "Ana", Email: "ana@example.com"}, now)
	turnSignInOn(t, w, now)
	insertStartedRun(t, d.store, "env1", dispatcherapi.RunEnvironment, now)
	if rec, task := taskOf(t, d, "env1", "e-env", now); rec.Code != http.StatusOK || task.DevEnvironmentToken == nil {
		t.Fatalf("the task: %d %s, want a sign-in", rec.Code, rec.Body)
	}
	if err := d.store.clearPersonToken(signInToken, "7", "1"); err != nil {
		t.Fatal(err)
	}

	d.endByDispatcher("e-env", "the VM stopped", nil)

	for _, c := range w.solidTrace.Calls() {
		if c.Method == http.MethodDelete {
			t.Errorf("the end revoked a token at SolidTrace: %s %s", c.Method, c.Path)
		}
	}
	if left, err := d.store.tokensToRevoke("e-env"); err != nil || len(left) != 0 {
		t.Errorf("tokens to revoke after the end: %v %v, want none", left, err)
	}
}

func TestADevEnvironmentStartsWhenSolidTraceRefusesTheSignInChild(t *testing.T) {
	w := newAdminWorld(t)
	d, now := w.d, w.clock()
	saveBitbucketProject(t, d, now)
	setForgeToken(t, d.store, "1", "ATATT-ana", dispatcherapi.Committer{Name: "Ana", Email: "ana@example.com"}, now)
	turnSignInOn(t, w, now)
	w.solidTrace.RefuseChildTokensWith("mcp", http.StatusUnprocessableEntity)
	insertStartedRun(t, d.store, "env1", dispatcherapi.RunEnvironment, now)

	rec, task := taskOf(t, d, "env1", "e-env", now)
	if rec.Code != http.StatusOK || task.DevEnvironmentToken != nil || task.ForgeToken != "ATATT-ana" ||
		task.SignInError != "the Dispatcher could not make your dev environment token at SolidTrace" {
		t.Errorf("the task with a refused sign-in child: %d %s, want 200 with no sign-in and its error", rec.Code,
			rec.Body)
	}
}

func TestADevEnvironmentGetsItsSignInAfterAShortOutageOfSolidTrace(t *testing.T) {
	w := newAdminWorld(t)
	d, now := w.d, w.clock()
	saveBitbucketProject(t, d, now)
	setForgeToken(t, d.store, "1", "ATATT-ana", dispatcherapi.Committer{Name: "Ana", Email: "ana@example.com"}, now)
	turnSignInOn(t, w, now)
	w.solidTrace.RefuseNextChildTokens(2, http.StatusServiceUnavailable)
	insertStartedRun(t, d.store, "env1", dispatcherapi.RunEnvironment, now)

	rec, task := taskOf(t, d, "env1", "e-env", now)

	if rec.Code != http.StatusOK || task.DevEnvironmentToken == nil || task.SignInError != "" ||
		len(childrenOf(w.solidTrace, anaSignInToken)) != 1 {
		t.Errorf("the task after two 503 answers: %d %s, want a sign-in", rec.Code, rec.Body)
	}
}

func TestADevEnvironmentThatSolidTraceDoesNotAnswerSaysWhyItHasNoSignIn(t *testing.T) {
	w := newAdminWorld(t)
	d, now := w.d, w.clock()
	saveBitbucketProject(t, d, now)
	setForgeToken(t, d.store, "1", "ATATT-ana", dispatcherapi.Committer{Name: "Ana", Email: "ana@example.com"}, now)
	turnSignInOn(t, w, now)
	w.solidTrace.RefuseChildTokens(http.StatusServiceUnavailable)
	insertStartedRun(t, d.store, "env1", dispatcherapi.RunEnvironment, now)

	rec, task := taskOf(t, d, "env1", "e-env", now)

	want := "the Dispatcher could not make your dev environment token at SolidTrace, because SolidTrace did not answer"
	if rec.Code != http.StatusOK || task.DevEnvironmentToken != nil || task.SignInError != want {
		t.Errorf("the task while SolidTrace answers 503: %d %s, want no sign-in and %q", rec.Code, rec.Body, want)
	}
}

func TestASecondExecutionsDevEnvironmentTokenEndsWithTheRunsTotalLimit(t *testing.T) {
	w := newAdminWorld(t)
	d, first := w.d, w.clock()
	saveBitbucketProject(t, d, first)
	setForgeToken(t, d.store, "1", "ATATT-ana", dispatcherapi.Committer{Name: "Ana", Email: "ana@example.com"}, first)
	turnSignInOn(t, w, first)
	insertStartedRun(t, d.store, "env1", dispatcherapi.RunEnvironment, first)
	if rec, task := taskOf(t, d, "env1", "e-1", first); rec.Code != http.StatusOK || task.DevEnvironmentToken == nil {
		t.Fatalf("the first task: %d %s, want a Dev environment token", rec.Code, rec.Body)
	}
	readyShell(t, d.store, "e-1", first)
	w.advance(3 * time.Hour)
	if _, err := d.store.loseMachine("e-1", w.clock()); err != nil {
		t.Fatal(err)
	}
	w.advance(5 * time.Minute)

	rec, task := taskOf(t, d, "env1", "e-2", w.clock())
	if rec.Code != http.StatusOK || task.DevEnvironmentToken == nil {
		t.Fatalf("the second task: %d %s, want a Dev environment token", rec.Code, rec.Body)
	}
	limit, err := d.store.totalLimit("e-2")
	if err != nil {
		t.Fatal(err)
	}
	want := first.Add(limit + tokenMargin).Truncate(time.Second)
	children := childrenOf(w.solidTrace, anaSignInToken)
	if len(children) != 2 || !task.DevEnvironmentToken.ExpiresAt.Equal(want) || !children[1].ExpiresAt.Equal(want) {
		t.Errorf("the second Execution's token expires at %v (at SolidTrace %v), want %v: the end of the total "+
			"limit from the first start, plus the margin", task.DevEnvironmentToken.ExpiresAt, children, want)
	}
}

func TestAFailedSignInTokenDoesNotStopTheRevokeOfTheDispatchersChildToken(t *testing.T) {
	w := newAdminWorld(t)
	d, now := w.d, w.clock()
	d.log = slog.New(slog.DiscardHandler)
	saveBitbucketProject(t, d, now)
	setForgeToken(t, d.store, "1", "ATATT-ana", dispatcherapi.Committer{Name: "Ana", Email: "ana@example.com"}, now)
	turnSignInOn(t, w, now)
	insertStartedRun(t, d.store, "env1", dispatcherapi.RunEnvironment, now)
	rec, _ := taskOf(t, d, "env1", "e-env", now)
	e, err := d.store.execution("e-env")
	if rec.Code != http.StatusOK || err != nil {
		t.Fatalf("the task: %d %s %v", rec.Code, rec.Body, err)
	}
	if _, err := d.executionToken(t.Context(), e, d.children, child{name: "the Dispatcher's child",
		scopes: mcpScopes, expires: now.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.store.db.Exec(`UPDATE person_sign_in_tokens SET token = X'00'`); err != nil {
		t.Fatal(err)
	}

	d.endByDispatcher("e-env", "the VM stopped", nil)

	var ofDispatcher []recorder.ChildToken
	for _, c := range w.solidTrace.ChildTokens() {
		if c.Parent == adminCallerToken {
			ofDispatcher = append(ofDispatcher, c)
		}
	}
	if len(ofDispatcher) != 1 || !ofDispatcher[0].Revoked {
		t.Errorf("the Dispatcher's child tokens after the end: %+v, want one, revoked", ofDispatcher)
	}
	if left, err := d.store.tokensToRevoke("e-env"); err != nil || len(left) != 1 || !left[0].ofStarter {
		t.Errorf("tokens to revoke after the end: %+v %v, want only the child of the sign-in token", left, err)
	}
}

func TestAChildOfASignInTokenBeforeAnOffAndAnOnIsDoneWithNoWarning(t *testing.T) {
	w := newAdminWorld(t)
	d, now := w.d, w.clock()
	var log bytes.Buffer
	d.log = slog.New(slog.NewTextHandler(&log, nil))
	saveBitbucketProject(t, d, now)
	setForgeToken(t, d.store, "1", "ATATT-ana", dispatcherapi.Committer{Name: "Ana", Email: "ana@example.com"}, now)
	turnSignInOn(t, w, now)
	insertStartedRun(t, d.store, "env1", dispatcherapi.RunEnvironment, now)
	if rec, task := taskOf(t, d, "env1", "e-env", now); rec.Code != http.StatusOK || task.DevEnvironmentToken == nil {
		t.Fatalf("the task: %d %s, want a Dev environment token", rec.Code, rec.Body)
	}
	newToken := "st_ana_second_sign_in"
	w.solidTrace.Token(newToken, recorder.Answer{TokenType: "api_token", Sub: "1",
		Scope: "sessions:write mcp tokens:create", Organizations: []recorder.Organization{{ID: 7, Slug: "example"}}})
	if err := d.store.setPersonToken(signInToken, "7", "1", newToken, now); err != nil {
		t.Fatal(err)
	}

	d.endByDispatcher("e-env", "the VM stopped", nil)

	var deletes []recorder.Call
	for _, c := range w.solidTrace.Calls() {
		if c.Method == http.MethodDelete {
			deletes = append(deletes, c)
		}
	}
	if len(deletes) != 1 || deletes[0].Authorization != "Bearer "+newToken {
		t.Errorf("the revokes at SolidTrace are %+v, want one with the new sign-in token", deletes)
	}
	if left, err := d.store.tokensToRevoke("e-env"); err != nil || len(left) != 0 {
		t.Errorf("tokens to revoke after the end: %v %v, want none", left, err)
	}
	if strings.Contains(log.String(), "could not revoke") {
		t.Errorf("the Dispatcher warns about a child that is gone with its parent:\n%s", log.String())
	}
}

func TestTheTaskIsAConflictWhenTheExecutionEndsAtTheDevEnvironmentToken(t *testing.T) {
	w := newAdminWorld(t)
	d, now := w.d, w.clock()
	saveBitbucketProject(t, d, now)
	setForgeToken(t, d.store, "1", "ATATT-ana", dispatcherapi.Committer{Name: "Ana", Email: "ana@example.com"}, now)
	turnSignInOn(t, w, now)
	insertStartedRun(t, d.store, "env1", dispatcherapi.RunEnvironment, now)
	base := d.children.http.Transport
	if base == nil {
		base = http.DefaultTransport
	}
	d.children.http = &http.Client{Transport: roundTrip(func(req *http.Request) (*http.Response, error) {
		if req.Method == http.MethodPost {
			if _, err := d.store.db.Exec(`UPDATE executions SET state = ? WHERE id = 'e-env'`,
				dispatcherapi.ExecutionEnded); err != nil {
				t.Error(err)
			}
		}
		return base.RoundTrip(req)
	})}

	if rec, _ := taskOf(t, d, "env1", "e-env", now); rec.Code != http.StatusConflict {
		t.Errorf("the task of an Execution that ends at its Dev environment token: %d %s, want 409", rec.Code, rec.Body)
	}
	if children := childrenOf(w.solidTrace, anaSignInToken); len(children) != 1 || !children[0].Revoked {
		t.Errorf("Ana's children: %+v, want one, revoked", children)
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

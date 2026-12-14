package dispatcher

import (
	"bytes"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
	"github.com/solidtrace/factory/internal/recorder"
)

const anaSignInToken = "st_ana_dev_environment_sign_in"

// turnSignInOn does what Console does when Ana turns on "Sign in my Dev
// environments": it makes her sign-in token and sends it to the Dispatcher.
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
	// Console revokes the sign-in token with each child, then clears it here.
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
	if rec.Code != http.StatusOK || task.DevEnvironmentToken != nil || task.ForgeToken != "ATATT-ana" {
		t.Errorf("the task with a refused sign-in child: %d %s, want 200 with no sign-in", rec.Code, rec.Body)
	}
}

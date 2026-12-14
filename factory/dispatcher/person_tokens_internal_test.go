package dispatcher

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
	"github.com/solidtrace/factory/forge"
)

func insertStartedRun(t *testing.T, s *store, id string, kind dispatcherapi.RunKind, at time.Time) {
	t.Helper()
	run := storedRun{Run: dispatcherapi.Run{ID: id, Organization: "example", Project: "shop", State: dispatcherapi.StateQueued,
		StartedBy: dispatcherapi.Person{ID: "1", Name: "ana@example.com"}, CreatedAt: at, Kind: kind},
		organizationID: "7", projectID: "42", repository: "bitbucket.org/example/shop"}
	if kind == dispatcherapi.RunEnvironment {
		run.MachineKind = "dev-local"
		run.takeOverBy = actor{kind: actorPerson, id: "1", name: "ana@example.com"}
	} else {
		run.Prompt = "Fix the cart"
	}
	if err := s.insertRun(run); err != nil {
		t.Fatal(err)
	}
}

func TestAPersonsForgeTokenIsSealedAndOpensOnlyForThatPerson(t *testing.T) {
	path := filepath.Join(t.TempDir(), "d.sqlite3")
	s := testStore(t, path)
	now := time.Now().UTC()
	ana := dispatcherapi.Committer{Name: "Ana Lima", Email: "ana@example.com"}
	if err := s.setPersonToken(forgeToken, "7", "1", "ATATT-ana-secret", ana, now); err != nil {
		t.Fatal(err)
	}
	if err := s.setPersonToken(forgeToken, "7", "2", "ATATT-ben-secret", dispatcherapi.Committer{Name: "Ben", Email: "ben@example.com"}, now); err != nil {
		t.Fatal(err)
	}
	var sealed []byte
	if err := s.db.QueryRow(`SELECT token FROM person_forge_tokens WHERE person_id = '1'`).Scan(&sealed); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sealed, []byte("ATATT-ana-secret")) {
		t.Fatal("the database holds the token in plain text")
	}
	insertStartedRun(t, s, "r1", dispatcherapi.RunEnvironment, now)
	s.close()

	s = testStore(t, path)
	got, err := s.starterToken(forgeToken, "r1")
	if err != nil || got.token != "ATATT-ana-secret" || got.committer != ana {
		t.Errorf("the token of the Run's person after a restart: %q %+v %v, want Ana's", got.token, got.committer, err)
	}
	if _, err := s.db.Exec(`UPDATE runs SET started_by_id = '2' WHERE id = 'r1'`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE person_forge_tokens SET token = ? WHERE person_id = '2'`, sealed); err != nil {
		t.Fatal(err)
	}
	if got, err := s.starterToken(forgeToken, "r1"); err == nil || got.token != "" {
		t.Errorf("Ana's sealed token opened in Ben's row: %q", got.token)
	}
	if _, err := s.db.Exec(`UPDATE runs SET started_by_kind = 'schedule', started_by_id = '1' WHERE id = 'r1'`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.starterToken(forgeToken, "r1"); err != errNotFound {
		t.Errorf("a scheduled Run's person token: %v, want not found", err)
	}
}

func taskOf(t *testing.T, d *Dispatcher, run, id string, at time.Time) (*httptest.ResponseRecorder, dispatcherapi.Task) {
	t.Helper()
	if ok, err := d.store.addExecution(run, id, at); !ok || err != nil {
		t.Fatalf("add the Execution: %v %v", ok, err)
	}
	e, err := d.store.execution(id)
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	d.task(rec, httptest.NewRequest("POST", "/task", strings.NewReader("{}")), e)
	var task dispatcherapi.Task
	if rec.Code == http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), &task); err != nil {
			t.Fatal(err)
		}
	}
	return rec, task
}

func saveBitbucketProject(t *testing.T, d *Dispatcher, now time.Time) {
	t.Helper()
	dana := person{id: "9", email: "dana@example.com"}
	if _, err := d.store.saveConnection("7", "bitbucket", connection{kind: "bitbucket", token: "connection-secret"}, dana, now); err != nil {
		t.Fatal(err)
	}
	connectionID, _, err := d.store.connectionKind("7", "bitbucket")
	if err != nil {
		t.Fatal(err)
	}
	if err := d.store.saveSettings("7", "42", "shop", dispatcherapi.SaveFactorySettings{
		Repository: "bitbucket.org/example/shop", Connection: "bitbucket"}, connectionID, nil, dana, now); err != nil {
		t.Fatal(err)
	}
}

func TestOnlyTheStartersDevEnvironmentsGetThePersonsClaudeToken(t *testing.T) {
	w := newAdminWorld(t)
	d, now := w.d, w.clock()
	saveBitbucketProject(t, d, now)
	for _, id := range []string{"1", "2"} {
		if err := d.store.setPersonToken(forgeToken, "7", id, "ATATT-"+id, dispatcherapi.Committer{Name: id, Email: id}, now); err != nil {
			t.Fatal(err)
		}
	}
	if err := d.store.setPersonToken(claudeToken, "7", "1", "sk-ant-oat01-ana-secret", dispatcherapi.Committer{}, now); err != nil {
		t.Fatal(err)
	}
	var sealed []byte
	if err := d.store.db.QueryRow(`SELECT token FROM person_claude_tokens WHERE person_id = '1'`).Scan(&sealed); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sealed, []byte("ana-secret")) {
		t.Fatal("the database holds the Claude token in plain text")
	}
	insertStartedRun(t, d.store, "envana", dispatcherapi.RunEnvironment, now)
	insertStartedRun(t, d.store, "taskana", dispatcherapi.RunTask, now)
	insertStartedRun(t, d.store, "envben", dispatcherapi.RunEnvironment, now)
	if _, err := d.store.db.Exec(`UPDATE runs SET started_by_id = '2' WHERE id = 'envben'`); err != nil {
		t.Fatal(err)
	}

	if rec, task := taskOf(t, d, "envana", "e-env-ana", now); rec.Code != http.StatusOK || task.ClaudeToken != "sk-ant-oat01-ana-secret" {
		t.Errorf("Ana's dev environment: %d, has her Claude token: %v", rec.Code, task.ClaudeToken == "sk-ant-oat01-ana-secret")
	}
	if rec, _ := taskOf(t, d, "taskana", "e-task-ana", now); rec.Code != http.StatusOK ||
		bytes.Contains(rec.Body.Bytes(), []byte("ana-secret")) || bytes.Contains(rec.Body.Bytes(), []byte("claude_token")) {
		t.Errorf("Ana's task Run: %d, its task has a Claude token", rec.Code)
	}
	if rec, _ := taskOf(t, d, "envben", "e-env-ben", now); rec.Code != http.StatusOK ||
		bytes.Contains(rec.Body.Bytes(), []byte("ana-secret")) {
		t.Errorf("Ben's dev environment: %d, its task has Ana's Claude token", rec.Code)
	}

	if err := d.store.clearPersonToken(claudeToken, "7", "1"); err != nil {
		t.Fatal(err)
	}
	insertStartedRun(t, d.store, "envana2", dispatcherapi.RunEnvironment, now)
	if rec, task := taskOf(t, d, "envana2", "e-env-ana2", now); rec.Code != http.StatusOK || task.ClaudeToken != "" {
		t.Errorf("Ana's dev environment after her clear: %d, has a Claude token: %v", rec.Code, task.ClaudeToken != "")
	}
}

func TestOnlyADevEnvironmentsTaskGetsThePersonsForgeToken(t *testing.T) {
	w := newAdminWorld(t)
	d, now := w.d, w.clock()
	dana := person{id: "9", email: "dana@example.com"}
	saveBitbucketProject(t, d, now)
	ana := dispatcherapi.Committer{Name: "Ana Lima", Email: "ana@example.com"}
	if err := d.store.setPersonToken(forgeToken, "7", "1", "ATATT-ana-secret", ana, now); err != nil {
		t.Fatal(err)
	}
	insertStartedRun(t, d.store, "env1", dispatcherapi.RunEnvironment, now)
	insertStartedRun(t, d.store, "task1", dispatcherapi.RunTask, now)

	rec, task := taskOf(t, d, "env1", "e-env", now)
	if rec.Code != http.StatusOK || task.ForgeToken != "ATATT-ana-secret" || task.ForgeUsername != forge.BitbucketAPITokenUser ||
		task.Committer == nil || *task.Committer != ana {
		t.Errorf("the dev environment's task: %d, user %q, committer %+v, token is Ana's: %v",
			rec.Code, task.ForgeUsername, task.Committer, task.ForgeToken == "ATATT-ana-secret")
	}
	rec, task = taskOf(t, d, "task1", "e-task", now)
	if rec.Code != http.StatusOK || task.ForgeToken != "connection-secret" || task.ForgeUsername != forge.BitbucketTokenUser ||
		task.Committer != nil {
		t.Errorf("the task Run's task: %d, user %q, committer %+v, token is the connection's: %v",
			rec.Code, task.ForgeUsername, task.Committer, task.ForgeToken == "connection-secret")
	}

	if _, err := d.store.saveConnection("7", "bitbucket", connection{kind: "bitbucket", token: "ATATT-bot-secret", email: "bot@example.com"}, dana, now); err != nil {
		t.Fatal(err)
	}
	insertStartedRun(t, d.store, "task2", dispatcherapi.RunTask, now)
	rec, task = taskOf(t, d, "task2", "e-task2", now)
	if rec.Code != http.StatusOK || task.ForgeToken != "ATATT-bot-secret" || task.ForgeUsername != forge.BitbucketAPITokenUser ||
		task.Committer != nil {
		t.Errorf("the task Run's task with an API token: %d, user %q, committer %+v, token is the connection's: %v",
			rec.Code, task.ForgeUsername, task.Committer, task.ForgeToken == "ATATT-bot-secret")
	}

	if err := d.store.clearPersonToken(forgeToken, "7", "1"); err != nil {
		t.Fatal(err)
	}
	insertStartedRun(t, d.store, "env2", dispatcherapi.RunEnvironment, now)
	rec, _ = taskOf(t, d, "env2", "e-env2", now)
	if rec.Code != http.StatusConflict || !bytes.Contains(rec.Body.Bytes(), []byte("set your Personal Bitbucket token in Settings first")) ||
		bytes.Contains(rec.Body.Bytes(), []byte("secret")) {
		t.Errorf("the task with no token: %d %s, want 409 with what to do", rec.Code, rec.Body)
	}
	if e, err := d.store.execution("e-env2"); err != nil || e.state != dispatcherapi.ExecutionEnded {
		t.Errorf("the Execution with no token is %q (%v), want ended", e.state, err)
	}
	var state, reason string
	var live int
	if err := d.store.db.QueryRow(`SELECT state, reason, (SELECT count(*) FROM executions WHERE run_id = r.id AND state != ?)
		FROM runs r WHERE id = 'env2'`, dispatcherapi.ExecutionEnded).Scan(&state, &reason, &live); err != nil {
		t.Fatal(err)
	}
	if state != dispatcherapi.StateStopped || reason != starterHasNoForgeToken || live != 0 {
		t.Errorf("the dev environment with no token is %q (%q) with %d live Executions, want stopped with the reason and none",
			state, reason, live)
	}
}

func TestTheCommitNameIsThePersonsNameMadeSafeElseTheEmail(t *testing.T) {
	long := strings.Repeat("a", maxCommitName-1) + "é"
	for _, c := range []struct{ name, want string }{
		{"Ana Lima", "Ana Lima"},
		{"", "ana@example.com"},
		{"  ", "ana@example.com"},
		{"<>\n", "ana@example.com"},
		{"Ana <ana@evil.example>", "Ana ana@evil.example"},
		{"Ana\nLima\x00\x7f", "AnaLima"},
		{"Ana \xff Lima", "Ana  Lima"},
		{strings.Repeat("a", maxCommitName+10), strings.Repeat("a", maxCommitName)},
		{long, strings.Repeat("a", maxCommitName-1)},
	} {
		if got := commitName(c.name, "ana@example.com"); got != c.want {
			t.Errorf("commitName(%q) = %q, want %q", c.name, got, c.want)
		}
	}
	p := person{email: "ana@example.com", name: "Ana\tLima"}
	if got := p.committer(); got != (dispatcherapi.Committer{Name: "AnaLima", Email: "ana@example.com"}) {
		t.Errorf("the committer of %+v is %+v", p, got)
	}
}

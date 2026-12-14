package dispatcher

import (
	"bytes"
	"encoding/json"
	"log/slog"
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

// setForgeToken sets the person's Personal Bitbucket token, and keeps c
// as their committer, as the start of a dev environment does.
func setForgeToken(t *testing.T, s *store, personID, token string, c dispatcherapi.Committer, at time.Time) {
	t.Helper()
	if err := s.setPersonToken(forgeToken, "7", personID, token, at); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.setStarterCommitter("7", personID, c); !ok || err != nil {
		t.Fatalf("keep the committer: %v %v", ok, err)
	}
}

func TestAPersonsForgeTokenIsSealedAndOpensOnlyForThatPerson(t *testing.T) {
	path := filepath.Join(t.TempDir(), "d.sqlite3")
	s := testStore(t, path)
	now := time.Now().UTC()
	ana := dispatcherapi.Committer{Name: "Ana Lima", Email: "ana@example.com"}
	setForgeToken(t, s, "1", "ATATT-ana-secret", ana, now)
	setForgeToken(t, s, "2", "ATATT-ben-secret", dispatcherapi.Committer{Name: "Ben", Email: "ben@example.com"}, now)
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
	token, err := s.starterToken(forgeToken, "r1")
	if err != nil || token != "ATATT-ana-secret" {
		t.Errorf("the token of the Run's person after a restart: %q %v, want Ana's", token, err)
	}
	if c, err := s.starterCommitter("r1"); err != nil || c != ana {
		t.Errorf("the committer of the Run's person after a restart: %+v %v, want Ana", c, err)
	}
	renamed := dispatcherapi.Committer{Name: "Ana Souza", Email: "ana@example.com"}
	if ok, err := s.setStarterCommitter("7", "1", renamed); !ok || err != nil {
		t.Errorf("a start of a person with a token: %v %v, want the committer kept", ok, err)
	}
	if c, err := s.starterCommitter("r1"); err != nil || c != renamed {
		t.Errorf("the committer after a start with a new name: %+v %v, want %+v", c, err, renamed)
	}
	if ok, err := s.setStarterCommitter("7", "3", renamed); ok || err != nil {
		t.Errorf("a start of a person with no token: %v %v, want no committer kept", ok, err)
	}
	if _, err := s.db.Exec(`UPDATE runs SET started_by_id = '2' WHERE id = 'r1'`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE person_forge_tokens SET token = ? WHERE person_id = '2'`, sealed); err != nil {
		t.Fatal(err)
	}
	if token, err := s.starterToken(forgeToken, "r1"); err == nil || token != "" {
		t.Errorf("Ana's sealed token opened in Ben's row: %q", token)
	}
	if _, err := s.db.Exec(`UPDATE runs SET started_by_kind = 'schedule', started_by_id = '1' WHERE id = 'r1'`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.starterToken(forgeToken, "r1"); err != errNotFound {
		t.Errorf("a scheduled Run's person token: %v, want not found", err)
	}
}

// The purposes seal the stored tokens: a change of the forge token's
// purpose makes each stored Personal Bitbucket token unusable.
func TestEachPersonTokenOpensOnlyWithItsOwnPurposeAndPerson(t *testing.T) {
	s := testStore(t, filepath.Join(t.TempDir(), "d.sqlite3"))
	now := time.Now().UTC()
	insertStartedRun(t, s, "r1", dispatcherapi.RunEnvironment, now)
	put := func(table, personID, purpose, token string) {
		t.Helper()
		if _, err := s.db.Exec(`INSERT INTO `+table+` (organization_id, person_id, token, set_at) VALUES ('7', ?, ?, 0)
			ON CONFLICT (organization_id, person_id) DO UPDATE SET token = excluded.token`,
			personID, s.sealer.seal(purpose, []byte(token))); err != nil {
			t.Fatal(err)
		}
	}
	opens := func(k personTokenKind) string {
		t.Helper()
		token, err := s.starterToken(k, "r1")
		if err != nil {
			return ""
		}
		return token
	}

	put("person_forge_tokens", "1", "person forge token 7/1", "ATATT-ana")
	if got := opens(forgeToken); got != "ATATT-ana" {
		t.Errorf("a Personal Bitbucket token sealed with \"person forge token 7/1\" opens as %q, want it", got)
	}
	put("person_claude_tokens", "1", "person claude token 7/1", "sk-ant-ana")
	if got := opens(claudeToken); got != "sk-ant-ana" {
		t.Errorf("a Personal Claude token sealed with \"person claude token 7/1\" opens as %q, want it", got)
	}
	for _, purpose := range []string{"person forge token 7/1", "person claude token 7/2", "person claude token 8/1"} {
		put("person_claude_tokens", "1", purpose, "sk-ant-other")
		if got := opens(claudeToken); got != "" {
			t.Errorf("a Personal Claude token sealed with %q opens as Ana's: %q", purpose, got)
		}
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
		setForgeToken(t, d.store, id, "ATATT-"+id, dispatcherapi.Committer{Name: id, Email: id}, now)
	}
	if err := d.store.setPersonToken(claudeToken, "7", "1", "sk-ant-oat01-ana-secret", now); err != nil {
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

func TestADevEnvironmentStartsWhenThePersonsClaudeTokenDoesNotOpen(t *testing.T) {
	w := newAdminWorld(t)
	d, now := w.d, w.clock()
	var log bytes.Buffer
	d.log = slog.New(slog.NewTextHandler(&log, nil))
	saveBitbucketProject(t, d, now)
	setForgeToken(t, d.store, "1", "ATATT-ana", dispatcherapi.Committer{Name: "Ana", Email: "ana@example.com"}, now)
	if _, err := d.store.db.Exec(`INSERT INTO person_claude_tokens (organization_id, person_id, token, set_at)
		VALUES ('7', '1', ?, 0)`, d.store.sealer.seal("person claude token 7/2", []byte("sk-ant-oat01-ana-secret"))); err != nil {
		t.Fatal(err)
	}
	insertStartedRun(t, d.store, "env1", dispatcherapi.RunEnvironment, now)

	rec, task := taskOf(t, d, "env1", "e-env", now)
	if rec.Code != http.StatusOK || task.ClaudeToken != "" || task.ForgeToken != "ATATT-ana" {
		t.Errorf("the task with a Claude token that does not open: %d %s, want 200 with no Claude token", rec.Code, rec.Body)
	}
	if !strings.Contains(log.String(), "a dev environment starts with no Personal Claude token") ||
		!strings.Contains(log.String(), "e-env") || strings.Contains(log.String(), "ana-secret") {
		t.Errorf("the Dispatcher's log is %q, want the Execution with no token value", log.String())
	}
}

func TestOnlyADevEnvironmentsTaskGetsThePersonsForgeToken(t *testing.T) {
	w := newAdminWorld(t)
	d, now := w.d, w.clock()
	dana := person{id: "9", email: "dana@example.com"}
	saveBitbucketProject(t, d, now)
	ana := dispatcherapi.Committer{Name: "Ana Lima", Email: "ana@example.com"}
	setForgeToken(t, d.store, "1", "ATATT-ana-secret", ana, now)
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

package dispatcher

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
	"github.com/solidtrace/factory/internal/factorytest/testvector"
)

const logsKey = "st_run-logs-key-value"

var runLogs = &dispatcherapi.TaskLogs{Project: "run-logs", Key: "${RUN_LOGS_KEY}", Files: []string{"log/test.log"}}

func addFileExecution(t *testing.T, w *adminWorld, run string, file factoryFile) {
	t.Helper()
	addMCPExecution(t, w, run, nil)
	encoded, err := encodeFactoryFile(file)
	if err == nil {
		err = w.d.store.setFactoryFile(run+"-e", encoded)
	}
	if err != nil {
		t.Fatal(err)
	}
}

func decodedTask(t *testing.T, rec *httptest.ResponseRecorder) dispatcherapi.Task {
	t.Helper()
	var task dispatcherapi.Task
	if rec.Code != http.StatusOK {
		t.Fatalf("the task call: %d %s", rec.Code, rec.Body)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &task); err != nil {
		t.Fatal(err)
	}
	return task
}

func onlyExecutionOf(t *testing.T, s *store, run string) dispatcherapi.Execution {
	t.Helper()
	r, err := s.runWithExecutions("7", run, time.Now())
	if err != nil || len(r.Executions) != 1 {
		t.Fatalf("the Run %s has the Executions %+v (%v), want one", run, r.Executions, err)
	}
	return r.Executions[0]
}

func TestTheLogsOfAFactoryFileKeepTheirRunSecretName(t *testing.T) {
	d := &Dispatcher{}
	f, problem := d.parseFactoryFile([]byte(`[logs]
project = " run-logs "
key = " ${RUN_LOGS_KEY} "
files = ["log/test.log", "tmp/**/*.log", "./log/a..b.log"]
`))
	if problem != "" {
		t.Fatal(problem)
	}
	want := dispatcherapi.TaskLogs{Project: "run-logs", Key: "${RUN_LOGS_KEY}",
		Files: []string{"log/test.log", "tmp/**/*.log", "./log/a..b.log"}}
	if f.Logs == nil || f.Logs.Project != want.Project || f.Logs.Key != want.Key || !slices.Equal(f.Logs.Files, want.Files) {
		t.Errorf("the Logs are %+v, want %+v", f.Logs, want)
	}
	if f.logsOf(dispatcherapi.RunEnvironment) != nil {
		t.Error("a dev environment gets the Logs, want none")
	}

	none, problem := d.parseFactoryFile([]byte("setup = \"bin/setup\"\n"))
	if problem != "" || none.Logs != nil {
		t.Errorf("a file with no [logs] gives the Logs %+v (%q), want none", none.Logs, problem)
	}
}

func TestALogsTableThatIsNotValidFailsTheFactoryFile(t *testing.T) {
	d := &Dispatcher{}
	logs := func(rest string) string { return "[logs]\n" + rest }
	const good = "project = \"run-logs\"\nkey = \"${RUN_LOGS_KEY}\"\n"
	for body, want := range map[string]string{
		logs(""):                            "logs.project is missing",
		logs("key = \"${RUN_LOGS_KEY}\"\n"): "logs.project is missing",
		logs("project = \"Run Logs\"\nkey = \"${RUN_LOGS_KEY}\"\n"): `logs.project must be the slug of a Project, ` +
			`such as run-logs, not "Run Logs"`,
		logs("project = \"run-logs\"\n"): "logs.key is missing: give the Run secret that holds the Project's key",
		logs("project = \"run-logs\"\nkey = \"st_plain-key\"\n"): `logs.key must be one Run secret, such as ` +
			`"${RUN_LOGS_KEY}", not "st_plain-key"`,
		logs("project = \"run-logs\"\nkey = \"Bearer ${RUN_LOGS_KEY}\"\n"): "logs.key must be one Run secret",
		logs("project = \"run-logs\"\nkey = \"${A}${B}\"\n"):               "logs.key must be one Run secret",
		logs("project = \"run-logs\"\nkey = \"${run_logs_key}\"\n"): "logs.key has ${run_logs_key}, but a Run " +
			"secret's name is 1 to 64 capital letters",
		logs(good + "files = [\"/var/log/syslog\"]\n"): `logs.files: "/var/log/syslog" is an absolute path; give a ` +
			"path relative to the checkout",
		logs(good + "files = [\"log/../../etc/passwd\"]\n"): `logs.files: "log/../../etc/passwd" has a .. element`,
		logs(good + "files = [\"..\"]\n"):                   `logs.files: ".." has a .. element`,
		logs(good + "files = [\" \"]\n"):                    `logs.files: " " is not a path`,
		logs(good + "files = [\"log/a\\u0000.log\"]\n"):     `logs.files: "log/a\x00.log" is not a path`,
		logs(good + "files = [\"log/a\\n.log\"]\n"):         `logs.files: "log/a\n.log" is not a path`,
		logs(good + "files = [\"log/a\\r.log\"]\n"):         `logs.files: "log/a\r.log" is not a path`,
		logs(good + "files = [\" log/test.log\"]\n"):        `logs.files: " log/test.log" has a space at its start or end`,
		logs(good + "files = [\"log/test.log \"]\n"):        `logs.files: "log/test.log " has a space at its start or end`,
		logs(good + "files = [\"log/[a.log\"]\n"):           `logs.files: "log/[a.log" is not a valid glob`,
		logs(good + "files = [\"log/*.log\\\\\"]\n"):        `logs.files: "log/*.log\\" is not a valid glob`,
		logs("project = \"-run-logs\"\nkey = \"${RUN_LOGS_KEY}\"\n"): `logs.project must be the slug of a Project, ` +
			`such as run-logs, not "-run-logs"`,
		logs(good + "url = \"https://example.com\"\n"): "unknown key logs.url; the keys are",
	} {
		if _, problem := d.parseFactoryFile([]byte(body)); !strings.Contains(problem, want) {
			t.Errorf("%q: the problem is %q, want %q", body, problem, want)
		}
	}
	if _, problem := d.parseFactoryFile([]byte("[logs]\nurl = \"x\"\n")); !strings.HasSuffix(problem,
		"and [logs] project, key and files") {
		t.Errorf("the unknown key problem is %q, want the [logs] keys in the list", problem)
	}
}

func TestTheLogsProjectCanBeEachSlugThatConsoleMakes(t *testing.T) {
	d := &Dispatcher{}
	// Console makes these from the names "_Run Logs", "Run Logs_" and "Run 2".
	for _, slug := range []string{"_run-logs", "run-logs_", "run-2"} {
		f, problem := d.parseFactoryFile([]byte("[logs]\nproject = \"" + slug + "\"\nkey = \"${RUN_LOGS_KEY}\"\n"))
		if problem != "" || f.Logs == nil || f.Logs.Project != slug {
			t.Errorf("project = %q gives the Logs %+v (%q), want the Project %s", slug, f.Logs, problem, slug)
		}
	}
}

// vectorGlobs are globs that the Factory file accepts, and globs that it
// refuses because Vector 0.63.0 refuses them.
var vectorGlobs = struct{ accepted, refused []string }{
	accepted: []string{"log/test.log", "tmp/**/*.log", "./log/a..b.log", "**/*.log", "log/**", "log/?.log",
		"log/[!a].log", "log/[a-c]*.log"},
	refused: []string{"log/**.log", "**.log", "log/test**", "tmp/a**/x.log", "log/***.log", "log/[!].log"},
}

func TestAGlobThatVectorRefusesIsAnErrorOfTheFactoryFile(t *testing.T) {
	d := &Dispatcher{}
	parse := func(glob string) (*factoryFile, string) {
		f, problem := d.parseFactoryFile([]byte("[logs]\nproject = \"run-logs\"\nkey = \"${RUN_LOGS_KEY}\"\nfiles = [\"" +
			glob + "\"]\n"))
		return &f, problem
	}
	for _, glob := range vectorGlobs.accepted {
		if f, problem := parse(glob); problem != "" || f.Logs == nil || !slices.Equal(f.Logs.Files, []string{glob}) {
			t.Errorf("files = [%q] gives %q, want no problem", glob, problem)
		}
	}
	for _, glob := range vectorGlobs.refused {
		want := fmt.Sprintf("logs.files: %q is not a valid glob", glob)
		if strings.Contains(glob, "**") && !strings.Contains(glob, "***") {
			want = fmt.Sprintf("logs.files: %q has ** in a part of the path with other characters; "+
				"** must be a whole part, such as log/**/*.log", glob)
		}
		if _, problem := parse(glob); !strings.Contains(problem, want) {
			t.Errorf("files = [%q] gives %q, want %q", glob, problem, want)
		}
	}
}

// TestTheRealVectorLoadsEachGlobThatTheFactoryFileAccepts runs the Vector
// of the agent VM on the globs of vectorGlobs.
func TestTheRealVectorLoadsEachGlobThatTheFactoryFileAccepts(t *testing.T) {
	program := os.Getenv(testvector.Env)
	if program == "" {
		t.Skipf("no %s: this test runs the real Vector", testvector.Env)
	}
	if out := vectorOnGlobs(t, program, vectorGlobs.accepted); strings.Contains(out, "panicked") ||
		!strings.Contains(out, "Found new file to watch") {
		t.Errorf("Vector does not load the globs %q:\n%s", vectorGlobs.accepted, out)
	}
	var wg sync.WaitGroup
	for _, glob := range vectorGlobs.refused {
		wg.Go(func() {
			if out := vectorOnGlobs(t, program, []string{glob}); !strings.Contains(out, "PatternError") {
				t.Errorf("Vector loads the glob %q, which the Factory file refuses:\n%s", glob, out)
			}
		})
	}
	wg.Wait()
}

// vectorOnGlobs runs Vector with a file source of globs in a checkout
// that has log/test.log. It gives the output of Vector after Vector found
// a file or stopped on a glob, or after 10 s.
func vectorOnGlobs(t *testing.T, program string, globs []string) string {
	checkout := t.TempDir()
	if err := os.Mkdir(filepath.Join(checkout, "log"), 0o755); err == nil {
		err = os.WriteFile(filepath.Join(checkout, "log", "test.log"), []byte("a line\n"), 0o644)
	}
	include := make([]string, len(globs))
	for i, glob := range globs {
		include[i] = filepath.Join(checkout, glob)
	}
	config, err := json.Marshal(map[string]any{"data_dir": t.TempDir(),
		"sources": map[string]any{"files": map[string]any{"type": "file", "include": include}},
		"sinks":   map[string]any{"none": map[string]any{"type": "blackhole", "inputs": []string{"files"}}}})
	path := filepath.Join(t.TempDir(), "vector.json")
	if err == nil {
		err = os.WriteFile(path, config, 0o600)
	}
	if err != nil {
		t.Error(err)
		return ""
	}
	var out lockedBuffer
	cmd := exec.Command(program, "--config", path)
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		t.Error(err)
		return ""
	}
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if text := out.String(); strings.Contains(text, "Found new file to watch") || strings.Contains(text, "panicked") {
			// A glob after the first one can still stop Vector.
			time.Sleep(500 * time.Millisecond)
			break
		}
	}
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
	return out.String()
}

type lockedBuffer struct {
	mu sync.Mutex
	b  strings.Builder
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func TestTheTaskGivesTheLogsWithTheValueOfTheRunSecretAndTheRunShowsTheProject(t *testing.T) {
	w := newAdminWorld(t)
	d := w.d
	saveShopSettings(t, w)
	setTestRunSecret(t, d.store, "7", "42", "RUN_LOGS_KEY", logsKey)
	setTestRunSecret(t, d.store, "7", "42", "LINEAR_TOKEN", "lin_api_shop-value")
	addFileExecution(t, w, "r1", factoryFile{Logs: runLogs, MCPServers: []dispatcherapi.MCPServer{{Name: "linear",
		URL: "https://mcp.linear.app/mcp", Headers: map[string]string{"Authorization": "Bearer ${LINEAR_TOKEN}"}}}})

	rec := callTaskAs(t, d, "r1-e", `{"knows_mcp_servers":true,"knows_logs":true}`)
	task := decodedTask(t, rec)
	if task.Logs == nil || task.Logs.Project != "run-logs" || task.Logs.Key != logsKey ||
		!slices.Equal(task.Logs.Files, []string{"log/test.log"}) {
		t.Errorf("the task's Logs are %+v, want run-logs with the value of RUN_LOGS_KEY", task.Logs)
	}
	if !slices.Equal(task.Secrets, []string{"lin_api_shop-value", logsKey}) {
		t.Errorf("the secrets are %q, want the MCP server's value and the Logs key", task.Secrets)
	}
	if e := onlyExecutionOf(t, d.store, "r1"); e.LogsProject != "run-logs" {
		t.Errorf("the Execution's Logs Project is %q, want run-logs", e.LogsProject)
	}

	setTestRunSecret(t, d.store, "7", "42", "SHARED", logsKey)
	addFileExecution(t, w, "r2", factoryFile{Logs: &dispatcherapi.TaskLogs{Project: "run-logs", Key: "${SHARED}"},
		MCPServers: []dispatcherapi.MCPServer{{Name: "docs", URL: "https://docs.example.com/mcp",
			Headers: map[string]string{"Authorization": "${RUN_LOGS_KEY}"}}}})
	rec = callTaskAs(t, d, "r2-e", `{"knows_mcp_servers":true,"knows_logs":true}`)
	if task := decodedTask(t, rec); !slices.Equal(task.Secrets, []string{logsKey}) {
		t.Errorf("the secrets are %q, want the one value one time", task.Secrets)
	}

	addFileExecution(t, w, "r3", factoryFile{})
	rec = callTaskAs(t, d, "r3-e", `{"knows_mcp_servers":true,"knows_logs":true}`)
	if task := decodedTask(t, rec); task.Logs != nil {
		t.Errorf("a file with no [logs] gives the Logs %+v", task.Logs)
	}
	if e := onlyExecutionOf(t, d.store, "r3"); e.LogsProject != "" {
		t.Errorf("the Execution with no [logs] has the Logs Project %q", e.LogsProject)
	}
}

func TestARunSecretOfTheLogsThatIsMissingFailsTheRunAtItsStart(t *testing.T) {
	w := newAdminWorld(t)
	d := w.d
	saveShopSettings(t, w)
	const want = "the Factory file's [logs] needs the Run secret RUN_LOGS_KEY: " +
		"an Admin sets it with solidtrace projects secrets set"

	file := factoryFile{Logs: runLogs}
	var secretErr runSecretError
	if err := d.store.checkRunSecretsOpen("7", "42", file, dispatcherapi.RunTask); !errors.As(err, &secretErr) ||
		err.Error() != want {
		t.Errorf("the dispatch check gives %v, want %q", err, want)
	}
	if err := d.store.checkRunSecretsOpen("7", "42", file, dispatcherapi.RunEnvironment); err != nil {
		t.Errorf("the dispatch check of a dev environment gives %v, want none: it gets no Logs", err)
	}

	addFileExecution(t, w, "r1", file)
	if rec := callTaskAs(t, d, "r1-e", `{"knows_logs":true}`); rec.Code != http.StatusConflict {
		t.Fatalf("the task call with no Run secret: %d %s, want 409", rec.Code, rec.Body)
	}
	if run := runState(t, d.store, "r1"); run.State != dispatcherapi.StateFailed || run.Reason != want {
		t.Errorf("the Run is %s with %q, want failed with %q", run.State, run.Reason, want)
	}
}

func TestAWrapperFromBeforeRunLogsGetsNoLogsAndTheRunSaysWhy(t *testing.T) {
	w := newAdminWorld(t)
	w.solidTrace.EventStoreDown(true)
	d := w.d
	saveShopSettings(t, w)
	setTestRunSecret(t, d.store, "7", "42", "RUN_LOGS_KEY", logsKey)
	addFileExecution(t, w, "r1", factoryFile{Logs: runLogs})
	addFileExecution(t, w, "r2", factoryFile{})
	if rec := callTaskAs(t, d, "r2-e", `{"knows_mcp_servers":true}`); rec.Code != http.StatusOK {
		t.Fatalf("the task call of the Run with no [logs]: %d %s", rec.Code, rec.Body)
	}

	for range 2 {
		rec := callTaskAs(t, d, "r1-e", `{"knows_mcp_servers":true}`)
		if task := decodedTask(t, rec); task.Logs != nil || slices.Contains(task.Secrets, logsKey) {
			t.Errorf("the older wrapper gets the Logs %+v and the secrets %q, want neither", task.Logs, task.Secrets)
		}
	}
	if run := runState(t, d.store, "r1"); run.State != dispatcherapi.StateRunning {
		t.Errorf("the Run is %s with %q, want running", run.State, run.Reason)
	}
	if e := onlyExecutionOf(t, d.store, "r1"); e.LogsProject != "" {
		t.Errorf("the Execution's Logs Project is %q, want none", e.LogsProject)
	}
	events := eventsOf(t, d.store, eventLogsNotSent)
	if len(events) != 1 || events[0]["logs.reason"] != wrapperDoesNotKnowLogs || events[0]["execution.id"] != "r1-e" {
		t.Errorf("the logs_not_sent events are %+v, want one with the reason %q", events, wrapperDoesNotKnowLogs)
	}
}

func TestADevEnvironmentGetsNoLogs(t *testing.T) {
	w := newAdminWorld(t)
	w.solidTrace.EventStoreDown(true)
	d := w.d
	environmentRun(t, d.store, w.clock(), false)
	file, err := encodeFactoryFile(factoryFile{Logs: runLogs, Environment: environmentFile{Setup: "make up"}})
	if err == nil {
		err = d.store.setFactoryFile("e1", file)
	}
	if err != nil {
		t.Fatal(err)
	}
	if err := d.store.setPersonToken(forgeToken, "7", ana.id, "ATATT-ana", dispatcherapi.Committer{Name: "Ana",
		Email: ana.name}, w.clock()); err != nil {
		t.Fatal(err)
	}
	saveShopSettings(t, w)

	for _, body := range []string{`{}`, `{"knows_logs":true}`} {
		if task := decodedTask(t, callTaskAs(t, d, "e1", body)); task.Logs != nil {
			t.Errorf("with %s, the dev environment gets the Logs %+v, want none", body, task.Logs)
		}
	}
	if events := eventsOf(t, d.store, eventLogsNotSent); len(events) != 0 {
		t.Errorf("the dev environment has the logs_not_sent events %+v, want none", events)
	}
}

func callLogs(t *testing.T, d *Dispatcher, execution, body string) *httptest.ResponseRecorder {
	t.Helper()
	e, err := d.store.execution(execution)
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	d.logsEvent(rec, httptest.NewRequest("POST", "/logs", strings.NewReader(body)), e)
	return rec
}

func TestTheLogsCallOfAWrapperRecordsEachLogsEventOfItsExecution(t *testing.T) {
	w := newAdminWorld(t)
	w.solidTrace.EventStoreDown(true)
	d := w.d
	saveShopSettings(t, w)
	setTestRunSecret(t, d.store, "7", "42", "RUN_LOGS_KEY", logsKey)
	addFileExecution(t, w, "r1", factoryFile{Logs: runLogs})
	decodedTask(t, callTaskAs(t, d, "r1-e", `{"knows_mcp_servers":true,"knows_logs":true}`))

	for _, body := range []string{`{"event":"started","at":"2026-12-10T10:00:00Z"}`,
		`{"event":"not_sent","reason":"Vector exited","at":"2026-12-10T10:01:00Z"}`,
		`{"event":"stopped","drain_seconds":1.5,"at":"2026-12-10T10:05:00Z"}`} {
		if rec := callLogs(t, d, "r1-e", body); rec.Code != http.StatusNoContent {
			t.Errorf("the logs call %s: %d %s, want 204", body, rec.Code, rec.Body)
		}
	}
	if rec := callLogs(t, d, "r1-e", `{"event":"paused","at":"2026-12-10T10:00:00Z"}`); rec.Code != http.StatusBadRequest {
		t.Errorf("the logs call with an unknown event: %d %s, want 400", rec.Code, rec.Body)
	}

	started, stopped := eventsOf(t, d.store, eventLogsStarted), eventsOf(t, d.store, eventLogsStopped)
	if len(started) != 1 || started[0]["execution.id"] != "r1-e" ||
		started[0]["logs.wrapper_time"] != "2026-12-10T10:00:00Z" {
		t.Errorf("the logs_started events are %+v", started)
	}
	if len(stopped) != 1 || stopped[0]["logs.drain_seconds"] != 1.5 {
		t.Errorf("the logs_stopped events are %+v, want one with logs.drain_seconds 1.5", stopped)
	}
	if notSent := eventsOf(t, d.store, eventLogsNotSent); len(notSent) != 1 || notSent[0]["logs.reason"] != "Vector exited" {
		t.Errorf("the logs_not_sent events are %+v, want one with the reason", notSent)
	}
}

func TestTheLogsCallOfAnExecutionThatDoesNotRunGets409AndRecordsNoEvent(t *testing.T) {
	w := newAdminWorld(t)
	w.solidTrace.EventStoreDown(true)
	d := w.d
	saveShopSettings(t, w)
	setTestRunSecret(t, d.store, "7", "42", "RUN_LOGS_KEY", logsKey)
	addFileExecution(t, w, "r1", factoryFile{Logs: runLogs})
	decodedTask(t, callTaskAs(t, d, "r1-e", `{"knows_mcp_servers":true,"knows_logs":true}`))
	if _, err := d.store.db.Exec(`UPDATE executions SET state = ? WHERE id = 'r1-e'`,
		dispatcherapi.ExecutionEnded); err != nil {
		t.Fatal(err)
	}

	for _, body := range []string{`{"event":"started","at":"2026-12-10T10:00:00Z"}`,
		`{"event":"not_sent","reason":"Vector exited","at":"2026-12-10T10:01:00Z"}`,
		`{"event":"stopped","drain_seconds":1.5,"at":"2026-12-10T10:05:00Z"}`} {
		if rec := callLogs(t, d, "r1-e", body); rec.Code != http.StatusConflict {
			t.Errorf("the logs call %s of an ended Execution: %d %s, want 409", body, rec.Code, rec.Body)
		}
	}
	for _, kind := range []string{eventLogsStarted, eventLogsNotSent, eventLogsStopped} {
		if events := eventsOf(t, d.store, kind); len(events) != 0 {
			t.Errorf("the ended Execution has the %s events %+v, want none", kind, events)
		}
	}
}

func TestTheExecutionStartedEventNamesTheLogsProjectOfAnExecutionThatSendsLogsAlsoForATakeOver(t *testing.T) {
	w := newAdminWorld(t)
	w.solidTrace.EventStoreDown(true)
	d := w.d
	saveShopSettings(t, w)
	setTestRunSecret(t, d.store, "7", "42", "RUN_LOGS_KEY", logsKey)
	addFileExecution(t, w, "r1", factoryFile{Logs: runLogs})
	addFileExecution(t, w, "r2", factoryFile{Logs: runLogs})
	addFileExecution(t, w, "r3", factoryFile{})
	addFileExecution(t, w, "r4", factoryFile{Logs: runLogs})
	if _, err := d.store.db.Exec(`UPDATE executions SET form = ?, taken_over_by_id = '9', taken_over_by_name = 'Cy'
		WHERE id = 'r4-e'`, dispatcherapi.FormInteractive); err != nil {
		t.Fatal(err)
	}
	for _, execution := range []string{"r1-e", "r3-e", "r4-e"} {
		decodedTask(t, callTaskAs(t, d, execution, `{"knows_mcp_servers":true,"knows_logs":true}`))
	}
	decodedTask(t, callTaskAs(t, d, "r2-e", `{"knows_mcp_servers":true}`))

	projects := map[any]any{}
	for _, ev := range eventsOf(t, d.store, eventExecutionStarted) {
		projects[ev["execution.id"]] = ev["logs.project"]
	}
	want := map[any]any{"r1-e": "run-logs", "r2-e": nil, "r3-e": nil, "r4-e": "run-logs"}
	if len(projects) != len(want) {
		t.Fatalf("the execution_started events name the Logs Projects %v, want %v", projects, want)
	}
	for execution, project := range want {
		if projects[execution] != project {
			t.Errorf("the execution_started event of %s names the Logs Project %v, want %v: "+
				"only an Execution that sends Run Logs names one", execution, projects[execution], project)
		}
	}
}

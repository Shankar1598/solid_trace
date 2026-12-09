package wrapper_test

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/solidtrace/cli/dispatcherapi"
	"github.com/solidtrace/factory/internal/factorytest"
	"github.com/solidtrace/factory/internal/fakeharness"
)

// The MCP servers of the factory file, with the Project's Run secrets.

const linearServer = `
[[mcp_servers]]
name = "linear"
url = "https://mcp.linear.app/mcp"
headers = { Authorization = "Bearer ${LINEAR_TOKEN}", "X-Team" = "shop" }
`

const linearToken = "lin_api_value-for-the-mcp-tests"

// docsServer is an MCP server with no header: it needs no Run secret.
const docsServer = `
[[mcp_servers]]
name = "docs"
url = "https://` + docsHost + `/mcp"
`

const docsHost = "mcp.docs.example.org"

// setRunSecret sets the Run secret name of the Project shop, as an Admin.
func setRunSecret(t *testing.T, env *factorytest.Env, name, value string) {
	t.Helper()
	a := env.Admin().API("PUT", "/api/v1/projects/shop/secrets/"+name, dispatcherapi.SetRunSecret{Value: value})
	if a.Status != http.StatusOK {
		t.Fatalf("set the Run secret %s: %d %s", name, a.Status, a.Body)
	}
}

// wantLinear fails the test unless the task has the linear server with
// the value of LINEAR_TOKEN in its header, and the value in Secrets.
func wantLinear(t *testing.T, task dispatcherapi.Task) {
	t.Helper()
	want := []dispatcherapi.MCPServer{{Name: "linear", URL: "https://mcp.linear.app/mcp",
		Headers: map[string]string{"Authorization": "Bearer " + linearToken, "X-Team": "shop"}}}
	if !reflect.DeepEqual(task.MCPServers, want) || !slices.Equal(task.Secrets, []string{linearToken}) {
		t.Errorf("the task has the MCP servers %+v and the secrets %q; want %+v and the value of LINEAR_TOKEN",
			task.MCPServers, task.Secrets, want)
	}
}

// harnessMCPServer is a server of the harness's MCP configuration.
type harnessMCPServer struct {
	Type          string            `json:"type"`
	URL           string            `json:"url"`
	Headers       map[string]string `json:"headers"`
	HeadersHelper string            `json:"headersHelper"`
}

// copyMCPConfig is the shell command that copies the harness's
// --mcp-config to the file kept.
func copyMCPConfig(kept string) string {
	return `cp "$` + fakeharness.EnvMCPConfig + `" ` + kept
}

// keepMCPConfig is a step that copies the harness's --mcp-config to the
// file kept.
func keepMCPConfig(kept string) string {
	return shell(copyMCPConfig(kept))
}

// keptMCPServers are the servers of the MCP configuration that
// keepMCPConfig kept.
func keptMCPServers(t *testing.T, kept string) map[string]harnessMCPServer {
	t.Helper()
	var config struct {
		MCPServers map[string]harnessMCPServer `json:"mcpServers"`
	}
	b, err := os.ReadFile(kept)
	if err == nil {
		err = json.Unmarshal(b, &config)
	}
	if err != nil {
		t.Fatalf("the harness's MCP configuration: %v", err)
	}
	return config.MCPServers
}

// wantHarnessLinear fails the test unless the harness's MCP servers are
// linear with the value of LINEAR_TOKEN in its header and, for an Issue or
// a Monitor Run (solidtrace), SolidTrace's server.
func wantHarnessLinear(t *testing.T, servers map[string]harnessMCPServer, solidtrace bool) {
	t.Helper()
	want := harnessMCPServer{Type: "http", URL: "https://mcp.linear.app/mcp",
		Headers: map[string]string{"Authorization": "Bearer " + linearToken, "X-Team": "shop"}}
	if !reflect.DeepEqual(servers["linear"], want) {
		t.Errorf("the harness's linear server is %+v, want %+v", servers["linear"], want)
	}
	wantNames := []string{"linear"}
	if solidtrace {
		wantNames = append(wantNames, "solidtrace")
	}
	if names := slices.Sorted(maps.Keys(servers)); !slices.Equal(names, wantNames) {
		t.Errorf("the harness has the MCP servers %v, want %v", names, wantNames)
	}
	if solidtrace && servers["solidtrace"].HeadersHelper == "" {
		t.Errorf("the harness's solidtrace server has no headersHelper: %+v", servers["solidtrace"])
	}
}

// Each way that starts a task Run gives its Execution the factory file's
// MCP servers with the Run secrets in their headers, and the harness gets
// them in its --mcp-config. An Issue or a Monitor Run also keeps its MCP
// token of SolidTrace.
func TestEachTaskRunGetsTheMCPServersWithTheRunSecrets(t *testing.T) {
	starts := maps.Clone(runStarts)
	for name, attributes := range map[string]map[string]string{
		"an Issue": issueAttributes("7"), "a Monitor": monitorAttributes("12"),
	} {
		starts[name] = func(t *testing.T, env *factorytest.Env, _ *factorytest.Person) string {
			sender, path := env.FactorySender("Factory")
			return factoryDelivery(t, env, path, sender.Secret, "d-1", attributes)
		}
	}
	for name, startRun := range starts {
		t.Run(name, func(t *testing.T) {
			env, ana := newEnv(t)
			env.Forge.Push("example/shop", "main", map[string]string{factoryFile(""): linearServer}, "The Linear server")
			setRunSecret(t, env, "LINEAR_TOKEN", linearToken)
			kept := filepath.Join(t.TempDir(), "mcp.json")
			env.Runner.Agent(append([]string{takeTask, keepMCPConfig(kept)}, reportsDone()[1:]...)...)
			execution := onlyExecution(t, waitFor(t, env, ana, startRun(t, env, ana), dispatcherapi.StateDone)).ID
			task := env.Task(execution)
			wantLinear(t, task)
			issueOrMonitor := name == "an Issue" || name == "a Monitor"
			if (task.MCP != nil) != issueOrMonitor {
				t.Errorf("the task has the MCP token %v, want one only for an Issue or a Monitor Run", task.MCP)
			}
			wantHarnessLinear(t, keptMCPServers(t, kept), issueOrMonitor)
		})
	}
}

// The host of each MCP server is in Squid's allowlist with no
// allowed_hosts line for it.
func TestTheHostOfAnMCPServerIsInTheAllowlist(t *testing.T) {
	env, ana := newEnv(t)
	env.Forge.Push("example/shop", "main", map[string]string{factoryFile(""): linearServer}, "The Linear server")
	setRunSecret(t, env, "LINEAR_TOKEN", linearToken)
	runDone(t, env, ana)
	if hosts := strings.Split(env.Allowlist(), "\n"); !slices.Contains(hosts, "mcp.linear.app") {
		t.Errorf("the allowlist has no mcp.linear.app:\n%s", env.Allowlist())
	}
}

const missingLinearToken = "the Factory file's MCP server linear needs the Run secret LINEAR_TOKEN: " +
	"an Admin sets it with solidtrace projects secrets set"

// A Run whose MCP server names a Run secret that the Project does not
// have fails at its dispatch with the reason, before a machine starts.
// After a delete of the secret, the next Run fails so too. When the
// delete comes after the dispatch, the task call fails the Run.
func TestAnMCPServerWithNoRunSecretFailsTheRunWithTheReason(t *testing.T) {
	env, ana := newEnv(t)
	env.Forge.Push("example/shop", "main", map[string]string{factoryFile(""): linearServer}, "The Linear server")
	wantFailed := func(id string) {
		t.Helper()
		if run := waitFor(t, env, ana, id, dispatcherapi.StateFailed); run.Reason != missingLinearToken {
			t.Errorf("the reason is %q, want %q", run.Reason, missingLinearToken)
		}
	}

	wantFailed(start(t, env, ana, "Fix the cart"))
	if got := env.Runner.Dispatched(); len(got) != 0 {
		t.Errorf("the Runner started %d Executions of a Run with no Run secret", len(got))
	}

	setRunSecret(t, env, "LINEAR_TOKEN", linearToken)
	runDone(t, env, ana)
	if a := env.Admin().API("DELETE", "/api/v1/projects/shop/secrets/LINEAR_TOKEN", nil); a.Status != http.StatusNoContent {
		t.Fatalf("delete the Run secret: %d %s", a.Status, a.Body)
	}
	wantFailed(start(t, env, ana, "Fix the cart again"))

	setRunSecret(t, env, "LINEAR_TOKEN", linearToken)
	env.Runner.BeforeDispatch(func(string) {
		env.Admin().API("DELETE", "/api/v1/projects/shop/secrets/LINEAR_TOKEN", nil)
	})
	env.Runner.Agent(reportsDone()...)
	wantFailed(start(t, env, ana, "Fix the cart a third time"))
	if runs := len(env.Runner.Dispatched()); runs != 2 {
		t.Errorf("the Runner started %d Executions, want 2: the done Run and the Run whose task call failed", runs)
	}
}

// The agent can read the value of a Run secret (its MCP configuration has
// it) and write it. What the wrapper sends out of the machine has '*' of
// the same length in its place: the uploaded Agent session and its
// artifacts, the report, and the PR's title and description.
func TestTheValueOfARunSecretIsMaskedInWhatTheWrapperSends(t *testing.T) {
	env, ana := newEnv(t)
	env.Forge.Push("example/shop", "main", map[string]string{factoryFile(""): linearServer}, "The Linear server")
	setRunSecret(t, env, "LINEAR_TOKEN", linearToken)
	masked := strings.Repeat("*", len(linearToken))
	says := strings.Replace(reply, "Done.", "The token is "+linearToken, 1)
	env.Runner.Agent(takeTask, initLine(t),
		shell(copyMCPConfig(`"$SOLIDTRACE_ARTIFACTS_DIR/mcp.json"`)), commitStep,
		shell(`solidtrace pr --title "Fix `+linearToken+`" --description "Uses `+linearToken+`"`),
		says, reportStep("--outcome", "done", "--summary", "Read "+linearToken), result, waitForEnd)

	id := start(t, env, ana, "Fix the cart")
	if run := waitFor(t, env, ana, id, dispatcherapi.StateDone); run.Summary != "Read "+masked {
		t.Errorf("the report's summary is %q, want %q", run.Summary, "Read "+masked)
	}
	prs := env.Forge.PRs("example/shop")
	if len(prs) != 1 {
		t.Fatalf("want one PR, got %+v", prs)
	}
	if prs[0].Title != "Fix "+masked || !strings.HasPrefix(prs[0].Description, "Uses "+masked) {
		t.Errorf("the PR has the title %q and the description %q", prs[0].Title, prs[0].Description)
	}
	if transcript := uploadedTranscript(t, env); !bytes.Contains(transcript, []byte("The token is "+masked)) {
		t.Errorf("the uploaded transcript has no masked value:\n%s", transcript)
	}
	session := firstToken(t, env).AgentSessionIDs[0]
	if artifact := env.SolidTrace.Stored(session, "artifacts/mcp.json"); !bytes.Contains(artifact, []byte("Bearer "+masked)) {
		t.Errorf("the artifact has no masked value: %s", artifact)
	}
	for _, up := range env.SolidTrace.Uploads() {
		if bytes.Contains(up.Bytes, []byte(linearToken)) {
			t.Errorf("the upload of %s has the value of LINEAR_TOKEN", up.Path)
		}
	}
}

// A value with '&', '<' or '>' is masked in the report and in the PR's
// title and description. The calls to the Dispatcher have no HTML
// escapes, so their JSON has the value as the mask finds it.
func TestAValueWithHTMLCharactersIsMaskedInTheReportAndThePR(t *testing.T) {
	const value = "lin&api<v>-value"
	env, ana := newEnv(t)
	env.Forge.Push("example/shop", "main", map[string]string{factoryFile(""): linearServer}, "The Linear server")
	setRunSecret(t, env, "LINEAR_TOKEN", value)
	masked := strings.Repeat("*", len(value))
	env.Runner.Agent(takeTask, initLine(t), commitStep,
		shell(`solidtrace pr --title "Fix `+value+`" --description "Uses `+value+`"`),
		reply, reportStep("--outcome", "done", "--summary", "Read "+value), result, waitForEnd)

	if run := waitFor(t, env, ana, start(t, env, ana, "Fix the cart"), dispatcherapi.StateDone); run.Summary != "Read "+masked {
		t.Errorf("the report's summary is %q, want %q", run.Summary, "Read "+masked)
	}
	prs := env.Forge.PRs("example/shop")
	if len(prs) != 1 {
		t.Fatalf("want one PR, got %+v", prs)
	}
	if prs[0].Title != "Fix "+masked || !strings.HasPrefix(prs[0].Description, "Uses "+masked) {
		t.Errorf("the PR has the title %q and the description %q", prs[0].Title, prs[0].Description)
	}
}

// A delete of a Run secret applies at the next Execution: a running
// Execution keeps the MCP servers that it got, and its Run ends done.
func TestARunningExecutionKeepsItsMCPServersAfterTheRunSecretIsDeleted(t *testing.T) {
	env, ana := newEnv(t)
	env.Forge.Push("example/shop", "main", map[string]string{factoryFile(""): linearServer}, "The Linear server")
	setRunSecret(t, env, "LINEAR_TOKEN", linearToken)
	here, reached := marker(t)
	wait, open := gate(t)
	kept := filepath.Join(t.TempDir(), "mcp.json")
	env.Runner.Agent(append([]string{takeTask, here, wait, keepMCPConfig(kept)}, reportsDone()[1:]...)...)
	id := start(t, env, ana, "Fix the cart")
	reached()
	if a := env.Admin().API("DELETE", "/api/v1/projects/shop/secrets/LINEAR_TOKEN", nil); a.Status != http.StatusNoContent {
		t.Fatalf("delete the Run secret: %d %s", a.Status, a.Body)
	}
	open()
	waitFor(t, env, ana, id, dispatcherapi.StateDone)
	wantHarnessLinear(t, keptMCPServers(t, kept), false)
}

// A Run secret whose value does not open with the Dispatcher's key fails
// the Run at its dispatch with the reason, before a machine starts.
func TestARunSecretThatDoesNotOpenFailsTheRunAtItsDispatch(t *testing.T) {
	env, ana := newEnv(t)
	env.Forge.Push("example/shop", "main", map[string]string{factoryFile(""): linearServer}, "The Linear server")
	setRunSecret(t, env, "LINEAR_TOKEN", linearToken)
	setRunSecret(t, env, "NOTION_TOKEN", "ntn_value-for-the-mcp-tests")
	// A sealed value opens only for its own name.
	db, err := sql.Open("sqlite3", "file:"+env.Config.Database+"?_busy_timeout=5000")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`UPDATE run_secrets SET value = (SELECT value FROM run_secrets WHERE name = 'NOTION_TOKEN')
		WHERE name = 'LINEAR_TOKEN'`); err != nil {
		t.Fatal(err)
	}

	run := waitFor(t, env, ana, start(t, env, ana, "Fix the cart"), dispatcherapi.StateFailed)
	want := "the Dispatcher could not open the Run secrets of the Project: " +
		"the Run secret LINEAR_TOKEN does not open with the Dispatcher's key"
	if run.Reason != want {
		t.Errorf("the reason is %q, want %q", run.Reason, want)
	}
	if got := env.Runner.Dispatched(); len(got) != 0 {
		t.Errorf("the Runner started %d Executions of a Run whose Run secret does not open", len(got))
	}
}

// A dev environment runs no agent: its task has no MCP server and no Run
// secret, and an MCP server whose Run secret the Project does not have
// does not stop it.
func TestADevEnvironmentGetsNoMCPServerAndNoRunSecret(t *testing.T) {
	env, ana := environmentEnv(t, linearServer+`
[[mcp_servers]]
name = "notion"
url = "https://mcp.notion.com/mcp"
headers = { Authorization = "Bearer ${NOTION_TOKEN}" }
`)
	setRunSecret(t, env, "LINEAR_TOKEN", linearToken)
	id, _ := startEnvironment(t, env, ana)
	task := env.Task(onlyExecution(t, getRun(t, ana, id)).ID)
	if task.RunID != id || len(task.MCPServers) != 0 || len(task.Secrets) != 0 {
		t.Errorf("the dev environment's task (of %q) has the MCP servers %+v and the secrets %q, want none",
			task.RunID, task.MCPServers, task.Secrets)
	}
	stopEnvironment(t, env, ana, id)
}

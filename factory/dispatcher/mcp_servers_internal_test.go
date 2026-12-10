package dispatcher

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/solidtrace/cli/dispatcherapi"
)

func mcpTask(t *testing.T, w *adminWorld, run string, servers []dispatcherapi.MCPServer) *httptest.ResponseRecorder {
	t.Helper()
	addMCPExecution(t, w, run, servers)
	return callTask(t, w.d, run+"-e")
}

func addMCPExecution(t *testing.T, w *adminWorld, run string, servers []dispatcherapi.MCPServer) {
	t.Helper()
	d, now := w.d, w.clock()
	if err := d.store.insertRun(storedRun{Run: dispatcherapi.Run{ID: run, Organization: "example", Project: "shop",
		Prompt: "Fix the cart", State: dispatcherapi.StateQueued, CreatedAt: now}, organizationID: "7",
		projectID: "42"}); err != nil {
		t.Fatal(err)
	}
	if ok, err := d.store.addExecution(run, run+"-e", now); !ok || err != nil {
		t.Fatalf("add the Execution: %v %v", ok, err)
	}
	file, err := encodeFactoryFile(factoryFile{MCPServers: servers})
	if err == nil {
		err = d.store.setFactoryFile(run+"-e", file)
	}
	if err != nil {
		t.Fatal(err)
	}
}

func callTask(t *testing.T, d *Dispatcher, execution string) *httptest.ResponseRecorder {
	t.Helper()
	return callTaskAs(t, d, execution, `{"knows_mcp_servers":true}`)
}

func callTaskAs(t *testing.T, d *Dispatcher, execution, body string) *httptest.ResponseRecorder {
	t.Helper()
	e, err := d.store.execution(execution)
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	d.task(rec, httptest.NewRequest("POST", "/task", strings.NewReader(body)), e)
	return rec
}

func saveShopSettings(t *testing.T, w *adminWorld) {
	t.Helper()
	if err := w.d.store.saveSettings("7", "42", "shop", dispatcherapi.SaveFactorySettings{
		Repository: "bitbucket.org/example/shop"}, "", nil, person{id: "1", email: "ana@example.com"}, w.clock()); err != nil {
		t.Fatal(err)
	}
}

func TestAWrapperFromBeforeMCPServersFailsARunWhoseFactoryFileHasAnMCPServer(t *testing.T) {
	w := newAdminWorld(t)
	d := w.d
	saveShopSettings(t, w)
	olderWrapper := `{"vm":"factory-agent-1","version":"v0.29.3"}`

	addMCPExecution(t, w, "r1", []dispatcherapi.MCPServer{{Name: "docs", URL: "https://docs.example.com/mcp"}})
	if rec := callTaskAs(t, d, "r1-e", olderWrapper); rec.Code != http.StatusConflict {
		t.Fatalf("the task call of the older wrapper: %d %s, want 409", rec.Code, rec.Body)
	}
	if run := runState(t, d.store, "r1"); run.State != dispatcherapi.StateFailed || run.Reason != wrapperDoesNotKnowMCPServers {
		t.Errorf("the Run is %s with %q, want failed with %q", run.State, run.Reason, wrapperDoesNotKnowMCPServers)
	}

	addMCPExecution(t, w, "r2", nil)
	if rec := callTaskAs(t, d, "r2-e", olderWrapper); rec.Code != http.StatusOK {
		t.Fatalf("the task call of the older wrapper with no MCP server: %d %s, want 200", rec.Code, rec.Body)
	}
	if run := runState(t, d.store, "r2"); run.State != dispatcherapi.StateRunning {
		t.Errorf("the Run with no MCP server is %s with %q, want running", run.State, run.Reason)
	}
}

func TestAStoreErrorAtTheFirstTaskCallOfARunSecretAnswers500AndDoesNotEndTheExecution(t *testing.T) {
	w := newAdminWorld(t)
	d := w.d
	saveShopSettings(t, w)
	setTestRunSecret(t, d.store, "7", "42", "LINEAR_TOKEN", "lin_api_shop-value")
	servers := []dispatcherapi.MCPServer{{Name: "linear", URL: "https://mcp.linear.app/mcp",
		Headers: map[string]string{"Authorization": "Bearer ${LINEAR_TOKEN}"}}}
	addMCPExecution(t, w, "r1", servers)

	if _, err := d.store.db.Exec(`ALTER TABLE run_secrets RENAME TO run_secrets_away`); err != nil {
		t.Fatal(err)
	}
	if rec := callTask(t, d, "r1-e"); rec.Code != http.StatusInternalServerError {
		t.Fatalf("the task call with a store error: %d %s, want 500", rec.Code, rec.Body)
	}
	if run := runState(t, d.store, "r1"); run.State != dispatcherapi.StateQueued {
		t.Errorf("after the store error, the Run is %s with %q, want queued", run.State, run.Reason)
	}

	if _, err := d.store.db.Exec(`ALTER TABLE run_secrets_away RENAME TO run_secrets`); err != nil {
		t.Fatal(err)
	}
	if rec := callTask(t, d, "r1-e"); rec.Code != http.StatusOK {
		t.Fatalf("the task call after the store error: %d %s, want 200", rec.Code, rec.Body)
	}
}

func TestTheTaskResolvesEachRunSecretAndAValueThatDoesNotOpenFailsTheRun(t *testing.T) {
	w := newAdminWorld(t)
	d := w.d
	if err := d.store.saveSettings("7", "42", "shop", dispatcherapi.SaveFactorySettings{
		Repository: "bitbucket.org/example/shop"}, "", nil, person{id: "1", email: "ana@example.com"}, w.clock()); err != nil {
		t.Fatal(err)
	}
	setTestRunSecret(t, d.store, "7", "42", "LINEAR_TOKEN", "lin_api_shop-value")
	setTestRunSecret(t, d.store, "7", "42", "NOTION_TOKEN", "ntn_shop-value")
	servers := []dispatcherapi.MCPServer{
		{Name: "linear", URL: "https://mcp.linear.app/mcp",
			Headers: map[string]string{"Authorization": "Bearer ${LINEAR_TOKEN}", "X-Both": "${NOTION_TOKEN}$B${LINEAR_TOKEN}"}},
		{Name: "notion", URL: "https://mcp.notion.com/mcp", Headers: map[string]string{"Authorization": "Bearer ${NOTION_TOKEN}"}},
		{Name: "docs", URL: "https://docs.example.com/mcp"},
	}

	rec := mcpTask(t, w, "r1", servers)
	var task dispatcherapi.Task
	if err := json.Unmarshal(rec.Body.Bytes(), &task); rec.Code != http.StatusOK || err != nil {
		t.Fatalf("the task call: %d %s", rec.Code, rec.Body)
	}
	if len(task.MCPServers) != 3 || task.MCPServers[0].Headers["Authorization"] != "Bearer lin_api_shop-value" ||
		task.MCPServers[0].Headers["X-Both"] != "ntn_shop-value$Blin_api_shop-value" ||
		task.MCPServers[1].Headers["Authorization"] != "Bearer ntn_shop-value" ||
		task.MCPServers[2].Name != "docs" || len(task.MCPServers[2].Headers) != 0 {
		t.Errorf("the servers are %+v", task.MCPServers)
	}
	if !slices.Equal(task.Secrets, []string{"lin_api_shop-value", "ntn_shop-value"}) {
		t.Errorf("the secrets are %q, want each value one time", task.Secrets)
	}

	if _, err := d.store.db.Exec(`UPDATE run_secrets SET value = (SELECT value FROM run_secrets WHERE name = 'LINEAR_TOKEN')
		WHERE name = 'NOTION_TOKEN'`); err != nil {
		t.Fatal(err)
	}
	if rec := mcpTask(t, w, "r2", servers); rec.Code != http.StatusConflict || strings.Contains(rec.Body.String(), "shop-value") {
		t.Fatalf("the task call with a value that does not open: %d %s, want 409", rec.Code, rec.Body)
	}
	run := runState(t, d.store, "r2")
	want := "the Dispatcher could not open the Run secrets of the Project: " +
		"the Run secret NOTION_TOKEN does not open with the Dispatcher's key"
	if run.State != dispatcherapi.StateFailed || run.Reason != want {
		t.Errorf("the Run is %s with %q, want failed with %q", run.State, run.Reason, want)
	}
}

func TestASecondTaskCallAfterADeleteOfARunSecretDoesNotEndTheExecution(t *testing.T) {
	w := newAdminWorld(t)
	d := w.d
	if err := d.store.saveSettings("7", "42", "shop", dispatcherapi.SaveFactorySettings{
		Repository: "bitbucket.org/example/shop"}, "", nil, person{id: "1", email: "ana@example.com"}, w.clock()); err != nil {
		t.Fatal(err)
	}
	setTestRunSecret(t, d.store, "7", "42", "LINEAR_TOKEN", "lin_api_first-value")
	servers := []dispatcherapi.MCPServer{{Name: "linear", URL: "https://mcp.linear.app/mcp",
		Headers: map[string]string{"Authorization": "Bearer ${LINEAR_TOKEN}"}}}
	if rec := mcpTask(t, w, "r1", servers); rec.Code != http.StatusOK {
		t.Fatalf("the first task call: %d %s", rec.Code, rec.Body)
	}

	if err := d.store.deleteRunSecret("7", "42", "LINEAR_TOKEN"); err != nil {
		t.Fatal(err)
	}
	if rec := callTask(t, d, "r1-e"); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("the second task call after the delete: %d %s, want 503", rec.Code, rec.Body)
	}
	if run := runState(t, d.store, "r1"); run.State != dispatcherapi.StateRunning {
		t.Errorf("after the second task call, the Run is %s with %q, want running", run.State, run.Reason)
	}

	setTestRunSecret(t, d.store, "7", "42", "LINEAR_TOKEN", "lin_api_second-value")
	rec := callTask(t, d, "r1-e")
	var task dispatcherapi.Task
	if err := json.Unmarshal(rec.Body.Bytes(), &task); rec.Code != http.StatusOK || err != nil {
		t.Fatalf("the third task call: %d %s", rec.Code, rec.Body)
	}
	if len(task.MCPServers) != 1 || task.MCPServers[0].Headers["Authorization"] != "Bearer lin_api_second-value" {
		t.Errorf("the servers are %+v, want the new value", task.MCPServers)
	}
}

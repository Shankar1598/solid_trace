package dispatcher

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/solidtrace/cli/dispatcherapi"
)

func callHarnessLoaded(t *testing.T, d *Dispatcher, execution, body string) *httptest.ResponseRecorder {
	t.Helper()
	e, err := d.store.execution(execution)
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	d.harnessLoadedEvent(rec, httptest.NewRequest("POST", "/harness", strings.NewReader(body)), e)
	return rec
}

func TestTheHarnessCallRecordsWhatClaudeCodeLoadedWithEachPluginVersion(t *testing.T) {
	w := newAdminWorld(t)
	w.solidTrace.EventStoreDown(true)
	d := w.d
	saveShopSettings(t, w)
	addFileExecution(t, w, "r1", factoryFile{})
	decodedTask(t, callTaskAs(t, d, "r1-e", `{"knows_mcp_servers":true,"knows_logs":true}`))

	body := `{"model":"claude-opus-5-5","effort":"xhigh","plugins":[{"name":"pstack","version":"0.15.51"},` +
		`{"name":"cc-plugin-sec-default"}],"skills":["solidtrace:autobuild","pstack:setup-pstack"],` +
		`"agents":["general-purpose"],"at":"2026-12-15T10:00:00Z"}`
	if rec := callHarnessLoaded(t, d, "r1-e", body); rec.Code != http.StatusNoContent {
		t.Fatalf("the harness call: %d %s, want 204", rec.Code, rec.Body)
	}
	if rec := callHarnessLoaded(t, d, "r1-e", `["x"]`); rec.Code != http.StatusBadRequest {
		t.Errorf("the harness call with a list: %d %s, want 400", rec.Code, rec.Body)
	}
	if rec := callHarnessLoaded(t, d, "r1-e", `{"model":"claude-sonnet-5-5","plugins":[],"skills":[],"agents":[],`+
		`"at":"2026-12-15T10:01:00Z"}`); rec.Code != http.StatusNoContent {
		t.Fatalf("the harness call with no effort: %d %s, want 204", rec.Code, rec.Body)
	}

	events := eventsOf(t, d.store, eventHarnessLoaded)
	if len(events) != 2 {
		t.Fatalf("want 2 harness_loaded events, got %+v", events)
	}
	want := map[string]any{"execution.id": "r1-e", "harness.wrapper_time": "2026-12-15T10:00:00Z",
		"harness.model": "claude-opus-5-5", "harness.effort": "xhigh", "harness.plugins": "pstack 0.15.51, cc-plugin-sec-default",
		"harness.skills": "solidtrace:autobuild, pstack:setup-pstack", "harness.agents": "general-purpose"}
	for k, v := range want {
		if events[0][k] != v {
			t.Errorf("the event's %s is %v, want %v", k, events[0][k], v)
		}
	}
	if events[1]["harness.effort"] != "" {
		t.Errorf("with no effort, harness.effort is %v, want empty: the account's default", events[1]["harness.effort"])
	}
}

func TestTheHarnessCallOfAnExecutionThatDoesNotRunGets409AndRecordsNoEvent(t *testing.T) {
	w := newAdminWorld(t)
	w.solidTrace.EventStoreDown(true)
	d := w.d
	saveShopSettings(t, w)
	addFileExecution(t, w, "r1", factoryFile{})
	decodedTask(t, callTaskAs(t, d, "r1-e", `{"knows_mcp_servers":true,"knows_logs":true}`))
	if _, err := d.store.db.Exec(`UPDATE executions SET state = ? WHERE id = 'r1-e'`,
		dispatcherapi.ExecutionEnded); err != nil {
		t.Fatal(err)
	}
	if rec := callHarnessLoaded(t, d, "r1-e", `{"model":"opus","plugins":[],"skills":[],"agents":[],`+
		`"at":"2026-12-15T10:00:00Z"}`); rec.Code != http.StatusConflict {
		t.Errorf("the harness call of an ended Execution: %d %s, want 409", rec.Code, rec.Body)
	}
	if events := eventsOf(t, d.store, eventHarnessLoaded); len(events) != 0 {
		t.Errorf("the ended Execution has the harness_loaded events %+v, want none", events)
	}
}

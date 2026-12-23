package main_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestTheQueryPortHasNoRouteForRuns(t *testing.T) {
	env := setupTestEnv(t)
	defer env.Cleanup()
	o := newRunEventsOrganization(t, env)
	// The real start reads the real time, and its Log retention would delete an old event.
	env.Clock.Set(time.Now())
	at := env.Clock.Now().Add(-time.Hour)
	run := runSnapshot{id: "a1b2c3d4e5f6g7h8", state: "running", executions: 1}
	expectStatus(t, sendRunEvents(t, env, o.dispatcherSecret, runEvent(run, 1, at, "execution_started")), 200)
	env.ProcessLogs(t)

	// TestEnv registers its own routes, so only the real start shows the routes that Console reaches.
	cfg := startConfig(t, env.SQLitePath, env.ClickHouseConfig)
	runEventStore(t, cfg)
	project := fmt.Sprintf("http://127.0.0.1:%s/api/%d", cfg.QueryPort, o.project)
	waitForHealth(t, "http://127.0.0.1:"+cfg.QueryPort+"/health")

	status, body := post(t, project+"/logs/query", queryRequest{Query: fmt.Sprintf(`where file == "runs/%s"`, run.id), From: allTime.from, To: allTime.to, Limit: 10})
	if status != 200 || !strings.Contains(body, run.id) {
		t.Fatalf("Expected the query port to give the event of the Run in the Logs, got %d: %s", status, body)
	}
	if status, body := post(t, project+"/runs", map[string]any{"from": allTime.from, "to": allTime.to}); status != 404 {
		t.Errorf("POST /runs: expected 404, got %d: %s", status, body)
	}
	if status, body := get(t, project+"/runs/"+run.id); status != 404 {
		t.Errorf("GET /runs/%s: expected 404, got %d: %s", run.id, status, body)
	}
}

func waitForHealth(t *testing.T, url string) {
	t.Helper()
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		resp, err := http.Get(url)
		if err != nil {
			continue
		}
		resp.Body.Close()
		if resp.StatusCode == 200 {
			return
		}
	}
	t.Fatalf("%s did not answer 200 in 30 s", url)
}

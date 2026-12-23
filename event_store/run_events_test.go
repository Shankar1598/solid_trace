package main_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http/httptest"
	"reflect"
	"slices"
	"testing"
	"time"
)

const runEventsPath = "/api/agent/v1/run-events"

type runEventsOrganization struct {
	agentOrganization
	dispatcherSecret string
}

func newRunEventsOrganization(t *testing.T, env *TestEnv) runEventsOrganization {
	t.Helper()
	o := runEventsOrganization{agentOrganization: newAgentOrganization(t, env)}
	o.dispatcherSecret, _ = o.rows.apiToken(apiTokenRow{user: o.user, organization: o.organization,
		scopes: []string{"run_events:write", "issues:comment", "tokens:create"}})
	return o
}

func sendRunEvents(t *testing.T, env *TestEnv, secret string, events ...map[string]any) agentAnswer {
	t.Helper()
	raw, _ := json.Marshal(events)
	req := httptest.NewRequest("POST", runEventsPath, bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	if secret != "" {
		req.Header.Set("Authorization", "Bearer "+secret)
	}
	resp, err := env.App.Test(req, 10000)
	if err != nil {
		t.Fatalf("POST %s: %v", runEventsPath, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	answer := agentAnswer{status: resp.StatusCode, raw: string(body)}
	_ = json.Unmarshal(body, &answer.body)
	return answer
}

type runSnapshot struct {
	id, state, reason, title, prURL, prOutcome string
	executions                                 int
}

func runEvent(run runSnapshot, seq int, at time.Time, kind string) map[string]any {
	return map[string]any{
		"time":    at.UTC().Format(time.RFC3339Nano),
		"level":   "info",
		"message": fmt.Sprintf("Run %s: %s", run.id, kind),
		"run": map[string]any{
			"id": run.id, "seq": seq, "state": run.state, "reason": run.reason, "trigger": "cli",
			"title": run.title, "executions": run.executions,
			"pr":         map[string]any{"url": run.prURL, "outcome": run.prOutcome},
			"started_by": map[string]any{"kind": "person", "id": "7", "name": "Ana"},
		},
		"event":           map[string]any{"id": fmt.Sprintf("%s-%d", run.id, seq), "kind": kind},
		"execution":       map[string]any{"id": fmt.Sprintf("%s-x%d", run.id, run.executions)},
		"factory.project": "checkout",
		"repository":      "bitbucket.org/acme/shop",
		"folder":          "web",
		"actor":           map[string]any{"kind": "person", "id": "7", "name": "Ana"},
	}
}

func TestRunEventsAreLogsInTheAgentProject(t *testing.T) {
	env := setupTestEnv(t)
	defer env.Cleanup()
	o := newRunEventsOrganization(t, env)
	at := env.Clock.Now().Add(-time.Hour)
	run := runSnapshot{id: "a1b2c3d4e5f6g7h8", state: "queued", title: "Fix the flaky cart test"}

	t.Run("a batch from the Dispatcher's token is stored, and a Query on the Agent Project returns each event", func(t *testing.T) {
		running := run
		running.state, running.executions = "running", 1
		warning := map[string]any{"time": at.Format(time.RFC3339Nano), "level": "warn",
			"message": "No VM is free for Run a1b2c3d4e5f6g7h8 after 10 minutes"}
		answer := sendRunEvents(t, env, o.dispatcherSecret,
			runEvent(run, 1, at, "created"), runEvent(run, 2, at.Add(time.Second), "queued"),
			runEvent(running, 3, at.Add(2*time.Second), "execution_started"), warning)
		expectStatus(t, answer, 200)
		if answer.body["accepted"] != float64(4) || answer.body["dropped"] != float64(0) {
			t.Fatalf("Expected 4 accepted and none dropped, got %s", answer.raw)
		}
		env.ProcessLogs(t)

		events := runQueryPages(t, env, uint32(o.project), queryRequest{Query: `where file == "runs/a1b2c3d4e5f6g7h8"`,
			From: allTime.from, To: allTime.to, Limit: 100})
		if len(events) != 3 {
			t.Fatalf("Expected the Run's 3 events, got %+v", events)
		}
		last := events[0]
		if last.Service != "bitbucket.org/acme/shop" || last.Attributes["event.kind"] != "execution_started" ||
			last.Attributes["run.seq"] != float64(3) || last.Attributes["run.state"] != "running" ||
			last.Attributes["actor.name"] != "Ana" || last.Attributes["factory.project"] != "checkout" ||
			!last.Time.Equal(at.Add(2*time.Second)) {
			t.Fatalf("Expected the Dispatcher's event with its time, service and Attributes, got %+v", last)
		}

		warnings := runQueryPages(t, env, uint32(o.project), queryRequest{Query: `where file == "dispatcher"`,
			From: allTime.from, To: allTime.to, Limit: 100})
		if len(warnings) != 1 || warnings[0].Level != "warn" || warnings[0].Message != warning["message"] {
			t.Fatalf("Expected the Dispatcher's warning Log with file dispatcher, got %+v", warnings)
		}
	})

	t.Run("a token without run_events:write gets 403, and no token gets 401", func(t *testing.T) {
		answer := sendRunEvents(t, env, o.secret, runEvent(run, 9, at, "queued"))
		expectStatus(t, answer, 403)
		if answer.body["scope"] != "run_events:write" {
			t.Fatalf("Expected the 403 to name run_events:write, got %s", answer.raw)
		}
		expectStatus(t, sendRunEvents(t, env, "", runEvent(run, 9, at, "queued")), 401)
	})

	t.Run("the Dispatcher's token uploads no Agent session", func(t *testing.T) {
		expectStatus(t, uploadUnit(t, env, o.dispatcherSecret, laptopSession, unitUpload{path: "session.jsonl", body: lines("Hi")}), 403)
	})

	t.Run("a run event with no run.seq, or a Run id that is not a plain name, is dropped", func(t *testing.T) {
		noSeq := runEvent(run, 1, at, "queued")
		delete(noSeq["run"].(map[string]any), "seq")
		badID := runEvent(runSnapshot{id: "../a1"}, 1, at, "queued")
		answer := sendRunEvents(t, env, o.dispatcherSecret, noSeq, badID)
		expectStatus(t, answer, 200)
		if answer.body["accepted"] != float64(0) || answer.body["dropped"] != float64(2) {
			t.Fatalf("Expected both dropped, got %s", answer.raw)
		}
	})

	t.Run("an Organization with Agent sessions off gets 403", func(t *testing.T) {
		off := o.rows.organization("No agents yet")
		o.rows.member(off, o.user)
		secret, _ := o.rows.apiToken(apiTokenRow{user: o.user, organization: off, scopes: []string{"run_events:write"}})
		expectStatus(t, sendRunEvents(t, env, secret, runEvent(run, 1, at, "created")), 403)
	})
}

func TestARunEventKeepsTheDetailsOfItsExecutionAndReport(t *testing.T) {
	env := setupTestEnv(t)
	defer env.Cleanup()
	o := newRunEventsOrganization(t, env)
	at := env.Clock.Now().Add(-time.Hour)
	run := runSnapshot{id: "run_details", state: "running", title: "Fix the cart total", executions: 1}

	started := runEvent(run, 1, at, "execution_started")
	started["run"].(map[string]any)["base_branch"] = "develop"
	started["execution"] = map[string]any{"id": "run_details-x1", "account": "team-2", "vm": "agent-vm-7"}
	started["agent"] = map[string]any{"session_id": runSession}
	done := run
	done.state, done.reason = "done", "checks passed"
	done.prURL, done.prOutcome = "https://bitbucket.org/acme/shop/pull-requests/7", "merged"
	report := runEvent(done, 2, at.Add(10*time.Minute), "report")
	report["report"] = map[string]any{"outcome": "done", "summary": "Fixed the total.", "checks": []any{
		map[string]any{"name": "unit", "command": "bun test", "exit_status": 0, "time": at.Format(time.RFC3339), "output_tail": "12 pass"},
		map[string]any{"name": "lint", "command": "bun lint", "exit_status": 1, "time": at.Format(time.RFC3339), "output_tail": "1 error"},
	}, "artifacts": []any{"artifacts/cart.png", "artifacts/report.md"}}
	expectStatus(t, sendRunEvents(t, env, o.dispatcherSecret, started, report), 200)
	env.ProcessLogs(t)

	events := runQueryPages(t, env, uint32(o.project), queryRequest{Query: `where file == "runs/run_details"`,
		From: allTime.from, To: allTime.to, Limit: 100})
	if len(events) != 2 {
		t.Fatalf("Expected the Run's 2 events, got %+v", events)
	}
	last, first := events[0].Attributes, events[1].Attributes
	if first["execution.account"] != "team-2" || first["execution.vm"] != "agent-vm-7" || first["agent.session_id"] != runSession ||
		first["run.base_branch"] != "develop" {
		t.Errorf("Expected the Execution's account, VM and Agent session, and the base branch, got %+v", first)
	}
	if last["run.state"] != "done" || last["report.summary"] != "Fixed the total." {
		t.Errorf("Expected the Run's state and the report's summary, got %+v", last)
	}
	for name, want := range map[string]any{
		"run.pr.url": done.prURL, "run.pr.outcome": "merged", "run.started_by.kind": "person", "run.started_by.name": "Ana",
		"run.reason": "checks passed", "run.trigger": "cli", "folder": "web", "run.executions": float64(1),
	} {
		if last[name] != want {
			t.Errorf("Expected %s %#v, got %#v", name, want, last[name])
		}
	}
	if !reflect.DeepEqual(last["report.artifacts"], []any{"artifacts/cart.png", "artifacts/report.md"}) {
		t.Errorf("Expected the report's artifact paths as a list, got %#v", last["report.artifacts"])
	}
	checks, ok := last["report.checks"].([]any)
	if !ok || len(checks) != 2 {
		t.Fatalf("Expected the report's 2 checks as a list, got %#v", last["report.checks"])
	}
	lint, _ := checks[1].(map[string]any)
	if lint["name"] != "lint" || lint["exit_status"] != float64(1) || lint["output_tail"] != "1 error" {
		t.Errorf("Expected each check with its exit status and output tail, got %#v", checks[1])
	}
}

func TestRunEventsGivesEachEventOneTimeInTheOrderOfItsSeq(t *testing.T) {
	env := setupTestEnv(t)
	defer env.Cleanup()
	o := newRunEventsOrganization(t, env)
	at := env.Clock.Now().Add(-time.Hour)
	run := runSnapshot{id: "a1b2c3d4e5f6g7h8", state: "running", executions: 1}
	other := runSnapshot{id: "b1b2c3d4e5f6g7h8", state: "running", executions: 1}
	batch := []map[string]any{runEvent(run, 3, at.Add(2*time.Minute), "report"), runEvent(run, 1, at, "queued"),
		runEvent(other, 1, at, "queued"), runEvent(run, 2, at.Add(3*time.Minute), "execution_started")}
	expectStatus(t, sendRunEvents(t, env, o.dispatcherSecret, batch...), 200)
	expectStatus(t, sendRunEvents(t, env, o.dispatcherSecret, batch...), 200)
	env.ProcessLogs(t)

	events, err := env.ClickHouseLogs.RunEvents(context.Background(), uint32(o.project), run.id)
	if err != nil {
		t.Fatal(err)
	}
	kinds := []string{}
	for _, event := range events {
		kinds = append(kinds, event.Attributes.String["event.kind"])
	}
	if want := []string{"queued", "execution_started", "report"}; !slices.Equal(kinds, want) {
		t.Errorf("Expected the Run's events %q, got %q", want, kinds)
	}
}

func TestAnAgentSessionFileUnderRunsIsNotARunEvent(t *testing.T) {
	env := setupTestEnv(t)
	defer env.Cleanup()
	o := newRunEventsOrganization(t, env)
	now := env.Clock.Now()

	expectStatus(t, uploadUnit(t, env, o.secret, laptopSession, unitUpload{path: "runs/notes.jsonl", folder: "web", body: jsonl(transcript...)}), 200)
	run := runSnapshot{id: "real0000000000001", state: "running", executions: 1}
	expectStatus(t, sendRunEvents(t, env, o.dispatcherSecret, runEvent(run, 1, now.Add(-time.Hour), "execution_started")), 200)
	logs := sessionLogs(t, env, o.project, laptopSession)
	if len(logs) != len(transcript) || logs[0].Attributes["file"] != "runs/notes.jsonl" {
		t.Fatalf("Expected %d Logs of the Agent session in the file runs/notes.jsonl, got %+v", len(transcript), logs)
	}
	env.ProcessLogs(t)

	events := runQueryPages(t, env, uint32(o.project), queryRequest{Query: `where file startswith "runs/" and isnotnull(run.id)`,
		From: allTime.from, To: allTime.to, Limit: 1000})
	if len(events) != 1 || events[0].Attributes["file"] != "runs/"+run.id || events[0].Attributes["run.id"] != run.id {
		t.Fatalf("Expected only the event of the real Run, got %+v", events)
	}
}

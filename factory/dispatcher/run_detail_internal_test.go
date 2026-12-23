package dispatcher

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
)

// rawRun reads the Run as a JSON object.
func (w *adminWorld) rawRun(id, query string) map[string]any {
	w.t.Helper()
	rec := w.getRuns(listReaderToken, "/"+id+query)
	var run map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &run); err != nil || rec.Code != http.StatusOK {
		w.t.Fatalf("GET /runs/%s%s: %d %s, want 200", id, query, rec.Code, rec.Body)
	}
	return run
}

// detailed reads the Run with its detail.
func (w *adminWorld) detailed(id string) (dispatcherapi.Run, dispatcherapi.RunDetail) {
	w.t.Helper()
	rec := w.getRuns(listReaderToken, "/"+id+"?detail=1")
	var run dispatcherapi.Run
	if err := json.Unmarshal(rec.Body.Bytes(), &run); err != nil || rec.Code != http.StatusOK {
		w.t.Fatalf("GET /runs/%s?detail=1: %d %s, want 200", id, rec.Code, rec.Body)
	}
	if run.Detail == nil {
		w.t.Fatalf("GET /runs/%s?detail=1 has no detail: %s", id, rec.Body)
	}
	return run, *run.Detail
}

// started gives the Run one more Execution that runs.
func (w *adminWorld) started(runID, executionID string) {
	w.t.Helper()
	if ok, err := w.d.store.addExecution(runID, executionID, w.clock()); !ok || err != nil {
		w.t.Fatalf("add the Execution %s: %v %v", executionID, ok, err)
	}
	if _, err := w.d.store.startExecution(executionID, w.clock(), defaultLimits, logsStart{}); err != nil {
		w.t.Fatal(err)
	}
}

func (w *adminWorld) reported(executionID string, report dispatcherapi.Report) {
	w.t.Helper()
	if err := w.d.store.saveReport(executionID, report, w.clock()); err != nil {
		w.t.Fatal(err)
	}
}

func (w *adminWorld) ended(executionID string) {
	w.t.Helper()
	if err := w.d.store.endExecution(executionID, dispatcherapi.ExecutionEnd{Reason: dispatcherapi.EndReported}, w.clock()); err != nil {
		w.t.Fatal(err)
	}
}

func (w *adminWorld) text(query string, args ...any) string {
	w.t.Helper()
	var value string
	if err := w.d.store.db.QueryRow(query, args...).Scan(&value); err != nil {
		w.t.Fatal(err)
	}
	return value
}

// outboxOf gives the outbox lines of the Run, in the order of their send.
func (w *adminWorld) outboxOf(runID string) []map[string]any {
	w.t.Helper()
	rows, err := w.d.store.db.Query(`SELECT body FROM outbox WHERE body ->> '$."run.id"' = ? ORDER BY id`, runID)
	if err != nil {
		w.t.Fatal(err)
	}
	defer rows.Close()
	var lines []json.RawMessage
	for rows.Next() {
		var body []byte
		if err := rows.Scan(&body); err != nil {
			w.t.Fatal(err)
		}
		lines = append(lines, body)
	}
	if err := rows.Err(); err != nil {
		w.t.Fatal(err)
	}
	return detailEvents(w.t, dispatcherapi.RunDetail{Events: lines})
}

func detailEvents(t *testing.T, d dispatcherapi.RunDetail) []map[string]any {
	t.Helper()
	var events []map[string]any
	for _, body := range d.Events {
		var event map[string]any
		if err := json.Unmarshal(body, &event); err != nil {
			t.Fatalf("the event %s is not a JSON object: %v", body, err)
		}
		events = append(events, event)
	}
	return events
}

func TestTheDetailHasEachEventOfTheRunInOrderAsTheOutboxHasIt(t *testing.T) {
	w := emptyListWorld(t)
	w.listed("r-1", w.ago(time.Hour), w.ago(time.Hour), "")
	w.listed("r-2", w.ago(time.Hour), w.ago(time.Hour), "")
	w.started("r-1", "e-1")
	w.advance(time.Second)
	if _, err := w.d.store.acceptMessage("7", "r-1", ana, "Also fix the tax line", w.clock()); err != nil {
		t.Fatal(err)
	}
	for range 8 {
		w.advance(time.Second)
		w.event("r-1", w.clock())
		w.event("r-2", w.clock())
	}
	w.reported("e-1", dispatcherapi.Report{Outcome: dispatcherapi.OutcomeDone, Summary: "Fixed <it> & more."})
	want := w.outboxOf("r-1")
	if len(want) < 12 {
		t.Fatalf("the outbox has %d lines of r-1, want 12 or more", len(want))
	}

	_, detail := w.detailed("r-1")

	got := detailEvents(t, detail)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("the events are\n%v\nwant the lines of the outbox\n%v", got, want)
	}
	for i, event := range got {
		if event["run.seq"] != float64(i+1) {
			t.Errorf("the event %d has run.seq %v, want %d", i, event["run.seq"], i+1)
		}
	}
	if detail.EventsMissing != 0 {
		t.Errorf("events_missing is %d, want 0", detail.EventsMissing)
	}

	w.exec(`DELETE FROM outbox`)

	if _, sent := w.detailed("r-1"); !reflect.DeepEqual(detailEvents(t, sent), want) {
		t.Errorf("after the send, the events are %d, want the same %d", len(sent.Events), len(want))
	}
}

func TestOnlyDetail1AddsTheDetailToTheRun(t *testing.T) {
	w := emptyListWorld(t)
	w.listed("r-1", w.ago(time.Hour), w.ago(time.Hour), `stage = 'build', model = 'opus', effort = 'high'`)
	putBuildTicket(t, w.d.store, "r-1", "T1", "build", 0)
	w.started("r-1", "e-1")

	plain, full := w.rawRun("r-1", ""), w.rawRun("r-1", "?detail=1")

	if _, ok := plain["detail"]; ok {
		t.Error("GET /runs/r-1 has a detail, want none: the polls of the CLI and of the board must stay small")
	}
	detail, ok := full["detail"].(map[string]any)
	if !ok {
		t.Fatalf("GET /runs/r-1?detail=1 has the detail %v, want an object", full["detail"])
	}
	delete(full, "detail")
	if !reflect.DeepEqual(full, plain) {
		t.Errorf("without its detail, the Run is\n%v\nwant the Run of today\n%v", full, plain)
	}
	if got, want := slices.Sorted(maps.Keys(detail)), []string{"events", "events_missing", "outcome", "reports", "row", "sessions"}; !slices.Equal(got, want) {
		t.Errorf("the detail has the fields %v, want %v", got, want)
	}
	if detail["outcome"] != nil {
		t.Errorf("outcome is %v, want null", detail["outcome"])
	}
	row, _ := w.rawRows(map[string][]string{"limit": {"1"}})
	if !reflect.DeepEqual(detail["row"], any(row[0])) {
		t.Errorf("the row of the detail is\n%v\nwant the row of the list\n%v", detail["row"], row[0])
	}
}

func TestAQueuedRunHasEmptyListsAndNotNullInItsDetail(t *testing.T) {
	w := emptyListWorld(t)
	w.listed("r-1", w.ago(time.Hour), w.ago(time.Hour), "")

	detail, _ := w.rawRun("r-1", "?detail=1")["detail"].(map[string]any)

	for _, name := range []string{"sessions", "reports"} {
		if list, ok := detail[name].([]any); !ok || len(list) != 0 {
			t.Errorf("%s is %v, want []", name, detail[name])
		}
	}
	if _, ok := detail["events"].([]any); !ok {
		t.Errorf("events is %v, want a list", detail["events"])
	}
}

func TestTheReportsHaveTheirTimeAndSessionAndOnlyTheLastOneHasItsChecks(t *testing.T) {
	w := emptyListWorld(t)
	w.listed("r-1", w.ago(time.Hour), w.ago(time.Hour), "")
	started := w.clock()
	check := func(name string) dispatcherapi.CheckResult {
		return dispatcherapi.CheckResult{Name: name, Command: "go test ./...", Passed: true, StartedAt: started,
			DurationMS: 5200, Output: "ok " + name}
	}
	session := func() string { return w.text(`SELECT session_id FROM runs WHERE id = 'r-1'`) }

	w.started("r-1", "e-1")
	firstSession := session()
	w.advance(time.Minute)
	w.reported("e-1", dispatcherapi.Report{Outcome: dispatcherapi.OutcomeFailed, Summary: "A first try."})
	w.advance(1500 * time.Millisecond)
	firstAt := w.clock()
	w.reported("e-1", dispatcherapi.Report{Outcome: dispatcherapi.OutcomeNeedsAPerson, Summary: "Two price rules fit.",
		Question: "Which rule wins?", Checks: []dispatcherapi.CheckResult{check("first")},
		Artifacts: []string{"artifacts/before.png"}, DeliveredMessages: 1})
	w.ended("e-1")
	w.exec(`UPDATE runs SET state = 'queued' WHERE id = 'r-1'`)
	w.advance(time.Minute)
	w.started("r-1", "e-2")
	w.advance(time.Second)
	if err := w.d.store.newCurrentSession("e-2", w.clock()); err != nil {
		t.Fatal(err)
	}
	secondSession := session()
	w.advance(time.Minute)
	secondAt := w.clock()
	w.reported("e-2", dispatcherapi.Report{Outcome: dispatcherapi.OutcomeDone, Summary: "Fixed.", CauseReport: "The cart rounded.",
		Checks: []dispatcherapi.CheckResult{check("test"), check("lint")}, Artifacts: []string{"artifacts/report.md"}})
	w.ended("e-2")
	w.exec(`UPDATE runs SET state = 'queued' WHERE id = 'r-1'`)
	w.started("r-1", "e-3")

	_, detail := w.detailed("r-1")

	if want := []string{firstSession, secondSession}; firstSession == secondSession || !slices.Equal(detail.Sessions, want) {
		t.Errorf("the sessions are %v, want %v: the oldest first", detail.Sessions, want)
	}
	want := []dispatcherapi.RunReport{
		{ExecutionID: "e-1", SessionID: firstSession, At: &firstAt, Report: dispatcherapi.Report{
			Outcome: dispatcherapi.OutcomeNeedsAPerson, Summary: "Two price rules fit.", Question: "Which rule wins?",
			Artifacts: []string{"artifacts/before.png"}, DeliveredMessages: 1}},
		{ExecutionID: "e-2", SessionID: secondSession, At: &secondAt, Report: dispatcherapi.Report{
			Outcome: dispatcherapi.OutcomeDone, Summary: "Fixed.", CauseReport: "The cart rounded.",
			Checks:    []dispatcherapi.CheckResult{check("test"), check("lint")},
			Artifacts: []string{"artifacts/report.md"}}},
	}
	gotJSON, _ := json.MarshalIndent(detail.Reports, "", " ")
	wantJSON, _ := json.MarshalIndent(want, "", " ")
	if string(gotJSON) != string(wantJSON) {
		t.Errorf("the reports are\n%s\nwant\n%s", gotJSON, wantJSON)
	}
}

func TestAnExecutionSaysWhyItsMachineIsLostAndWhenADevEnvironmentIsClonedAndSetUp(t *testing.T) {
	w := emptyListWorld(t)
	w.listed("r-1", w.ago(time.Hour), w.ago(time.Hour), "")
	w.started("r-1", "e-1")
	if ok, err := w.d.store.loseMachine("e-1", w.clock()); !ok || err != nil {
		t.Fatalf("lose the machine: %v %v", ok, err)
	}
	w.started("r-1", "e-2")
	w.listed("r-env", w.ago(time.Hour), w.ago(time.Hour), `kind = 'environment', prompt = '', machine_kind = 'dev-us-east1'`)
	w.exec(`INSERT INTO executions (id, run_id, state, form, dispatched_at, started_at, cloned_at, setup_at, ready_at)
		VALUES ('v-1', 'r-env', ?, ?, 1, 2000000, 3000000, 4500000, 5000000), ('v-2', 'r-env', ?, ?, 2, NULL, NULL, NULL, NULL)`,
		dispatcherapi.ExecutionRunning, dispatcherapi.FormInteractive, dispatcherapi.ExecutionDispatched, dispatcherapi.FormInteractive)

	for _, query := range []string{"", "?detail=1"} {
		lost, _ := w.rawRun("r-1", query)["executions"].([]any)
		if len(lost) != 2 {
			t.Fatalf("GET /runs/r-1%s has %d Executions, want 2", query, len(lost))
		}
		first, second := lost[0].(map[string]any), lost[1].(map[string]any)
		if first["machine_lost"] != dispatcherapi.MachineLost {
			t.Errorf("GET /runs/r-1%s: machine_lost of e-1 is %v, want %q", query, first["machine_lost"], dispatcherapi.MachineLost)
		}
		if _, ok := second["machine_lost"]; ok {
			t.Errorf("GET /runs/r-1%s: e-2 has machine_lost %v, want none", query, second["machine_lost"])
		}
		environment, _ := w.rawRun("r-env", query)["executions"].([]any)
		if len(environment) != 2 {
			t.Fatalf("GET /runs/r-env%s has %d Executions, want 2", query, len(environment))
		}
		first, second = environment[0].(map[string]any), environment[1].(map[string]any)
		for name, want := range map[string]string{"cloned_at": "1970-01-01T00:00:03Z", "setup_at": "1970-01-01T00:00:04.5Z",
			"ready_at": "1970-01-01T00:00:05Z"} {
			if first[name] != want {
				t.Errorf("GET /runs/r-env%s: %s of v-1 is %v, want %s", query, name, first[name], want)
			}
			if _, ok := second[name]; ok {
				t.Errorf("GET /runs/r-env%s: v-2 has %s %v, want none", query, name, second[name])
			}
		}
	}
}

func TestARunOfAnotherOrganizationIsNotFoundWithAndWithoutItsDetail(t *testing.T) {
	w := emptyListWorld(t)
	w.listed("theirs", w.ago(time.Hour), w.ago(time.Hour), "")
	w.started("theirs", "e-1")
	w.reported("e-1", dispatcherapi.Report{Outcome: dispatcherapi.OutcomeDone, Summary: "The secret of the other Organization."})
	if _, detail := w.detailed("theirs"); len(detail.Reports) != 1 {
		t.Fatalf("before the Run moves to Organization 8, it has %d reports, want 1", len(detail.Reports))
	}
	w.exec(`UPDATE runs SET organization_id = '8', organization_slug = 'other' WHERE id = 'theirs'`)

	for _, query := range []string{"", "?detail=1"} {
		rec := w.getRuns(listReaderToken, "/theirs"+query)
		if rec.Code != http.StatusNotFound || strings.Contains(rec.Body.String(), "secret") {
			t.Errorf("GET /runs/theirs%s: %d %s, want 404 and no text of the Run", query, rec.Code, rec.Body)
		}
		if rec := w.getRuns(otherOrgToken, "/theirs"+query); rec.Code != http.StatusForbidden {
			t.Errorf("GET /runs/theirs%s with a token of Organization 8: %d %s, want 403", query, rec.Code, rec.Body)
		}
	}
}

// databaseOfSchema62 is a database that has the Runs list and no detail.
func databaseOfSchema62(t *testing.T) (exec func(query string, args ...any), path string, done func()) {
	t.Helper()
	db, path, step := databaseBefore(t, "ADD COLUMN last_event_estimated")
	exec = func(query string, args ...any) {
		t.Helper()
		if _, err := db.Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(migrations[step])
	exec(fmt.Sprintf(`PRAGMA user_version = %d`, step+1))
	return exec, path, func() {
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestARunFromBeforeTheDetailSaysWhatIsNotRecordedAndHasTheSessionOfItsReportWhenItHasOne(t *testing.T) {
	exec, path, done := databaseOfSchema62(t)
	run := func(id string, seq int, sessions ...string) {
		exec(`INSERT INTO runs (id, organization_id, organization_slug, project, project_id, prompt, state, started_by_id,
			started_by_name, created_at, base_branch, repository, seq, last_event_at, last_event_estimated, model, effort)
			VALUES (?, '7', 'example', 'shop', '42', 'Fix it', 'running', ?, ?, 1, 'main', 'bitbucket.org/example/shop', ?, 9, 1,
			'opus', 'high')`, id, ana.id, ana.name, seq)
		for i, session := range sessions {
			exec(`INSERT INTO run_sessions (session_id, run_id, added_at) VALUES (?, ?, ?)`, session, id, i+1)
		}
	}
	execution := func(id, runID, outcome string, dispatched int) {
		exec(`INSERT INTO executions (id, run_id, state, dispatched_at, started_at, report_outcome, report_summary, report_checks)
			VALUES (?, ?, ?, ?, 2, ?, 'S', '[{"command": "go test", "exit_status": 1, "passed": false, "output": "FAIL"}]')`,
			id, runID, dispatcherapi.ExecutionRunning, dispatched, outcome)
	}
	run("one-session", 4, "s-1")
	execution("x-1", "one-session", "needs_a_person", 1)
	execution("x-2", "one-session", "done", 2)
	execution("x-3", "one-session", "", 3)
	run("two-sessions", 5, "s-2", "s-3")
	execution("x-4", "two-sessions", "done", 1)
	run("no-session", 6)
	execution("x-5", "no-session", "failed", 1)
	run("no-report", 7, "s-4")
	execution("x-6", "no-report", "", 1)
	done()

	w := newListWorld(t, path)

	for _, c := range []struct {
		id       string
		missing  int64
		sessions []string
		reports  []string // the Execution and the session of each report
	}{
		{"one-session", 4, []string{"s-1"}, []string{"x-1 s-1", "x-2 s-1"}},
		{"two-sessions", 5, []string{"s-2", "s-3"}, []string{"x-4 "}},
		{"no-session", 6, []string{}, []string{"x-5 "}},
		{"no-report", 7, []string{"s-4"}, []string{}},
	} {
		got, detail := w.detailed(c.id)
		if detail.EventsMissing != c.missing || detail.Events == nil || len(detail.Events) != 0 {
			t.Errorf("%s: %d events are missing, with the events %s, want %d and []", c.id, detail.EventsMissing, detail.Events, c.missing)
		}
		if !slices.Equal(detail.Sessions, c.sessions) {
			t.Errorf("%s: the sessions are %v, want %v", c.id, detail.Sessions, c.sessions)
		}
		reports := []string{}
		for i, r := range detail.Reports {
			reports = append(reports, r.ExecutionID+" "+r.SessionID)
			if r.At != nil {
				t.Errorf("%s: the report of %s has the time %s, want null: it is not recorded", c.id, r.ExecutionID, r.At)
			}
			if last := i == len(detail.Reports)-1; (len(r.Checks) == 1) != last {
				t.Errorf("%s: the report of %s has %d checks, want them only on the last report", c.id, r.ExecutionID, len(r.Checks))
			}
		}
		if !slices.Equal(reports, c.reports) {
			t.Errorf("%s: the reports are %q, want %q", c.id, reports, c.reports)
		}
		if got.Model != "opus" || got.Effort != "high" || !detail.Row.LastEventEstimated {
			t.Errorf("%s: model %q, effort %q, estimated %v, want opus, high and true", c.id, got.Model, got.Effort, detail.Row.LastEventEstimated)
		}
	}

	w.reported("x-6", dispatcherapi.Report{Outcome: dispatcherapi.OutcomeDone, Summary: "After the upgrade."})

	_, detail := w.detailed("no-report")
	if detail.EventsMissing != 7 || len(detail.Events) != 1 {
		t.Fatalf("after one new event, %d events are missing and %d are there, want 7 and 1", detail.EventsMissing, len(detail.Events))
	}
	if event := detailEvents(t, detail)[0]; event["run.seq"] != 8.0 || event["event.kind"] != eventReport {
		t.Errorf("the new event is %v, want the report with run.seq 8", event)
	}
	if len(detail.Reports) != 1 || detail.Reports[0].At == nil || !detail.Reports[0].At.Equal(w.clock()) {
		t.Errorf("the new report is %+v, want its exact time %s", detail.Reports, w.clock())
	}
}

func TestGetDetailReadsTheRunOfTheDispatcher(t *testing.T) {
	w := emptyListWorld(t)
	w.listed("r-1", w.ago(time.Hour), w.ago(time.Hour), "")
	w.started("r-1", "e-1")
	srv := httptest.NewServer(w.d.Handler())
	t.Cleanup(srv.Close)
	client := &dispatcherapi.Client{URL: srv.URL, HTTP: srv.Client(), Tokens: listTokens{}, Version: "dev"}

	got, err := client.GetDetail(context.Background(), "r-1")

	if err != nil {
		t.Fatal(err)
	}
	if got.ID != "r-1" || len(got.Executions) != 1 || got.Detail == nil {
		t.Fatalf("GetDetail gives %+v, want the Run r-1 with its Execution and its detail", got)
	}
	if got.Detail.Row.ID != "r-1" || got.Detail.Row.URL != got.URL || len(got.Detail.Sessions) != 1 || len(got.Detail.Events) < 3 {
		t.Errorf("the detail is %+v, want the row with the URL %s, one session and each event", got.Detail, got.URL)
	}
}

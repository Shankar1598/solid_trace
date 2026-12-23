package dispatcher

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
	"github.com/solidtrace/factory/internal/recorder"
)

const (
	listReaderToken = "stk_ana"
	otherOrgToken   = "stk_zoe"
)

// newListWorld opens a Dispatcher on database and waits for its first close
// pass, so that no loop changes the Runs of the test.
func newListWorld(t *testing.T, database string) *adminWorld {
	t.Helper()
	w := &adminWorld{t: t, solidTrace: recorder.New(adminCallerToken), now: time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)}
	t.Cleanup(w.solidTrace.Close)
	w.solidTrace.Token(adminCallerToken, recorder.Answer{Sub: "1", Scope: "run_events:write",
		Organizations: []recorder.Organization{{ID: 7, Slug: "example", Name: "Example", Role: "admin"}}})
	handBackPeople(w)
	w.solidTrace.Token(otherOrgToken, recorder.Answer{Sub: "301", Username: "zoe@example.com", Scope: "factory",
		Organizations: []recorder.Organization{{ID: 8, Slug: "other", Name: "Other", Role: "admin"}}})
	closed := make(chan struct{})
	var once sync.Once
	d, err := Open(Config{SolidTraceURL: w.solidTrace.URL(), SolidTraceToken: adminCallerToken, Database: database,
		EncryptionKey: testEncryptionKey}, Options{Now: w.clock, CloseEvery: time.Hour,
		CloseChecked: func(time.Time) { once.Do(func() { close(closed) }) }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	<-closed
	addTestAccount(t, d.store)
	w.d = d
	return w
}

func emptyListWorld(t *testing.T) *adminWorld {
	t.Helper()
	return newListWorld(t, filepath.Join(t.TempDir(), "dispatcher.sqlite3"))
}

// ago is a time before the clock of the test.
func (w *adminWorld) ago(d time.Duration) time.Time { return w.clock().Add(-d) }

// listed makes a queued Run at created with its last event at last, then sets
// its columns with set, such as "state = 'done'".
func (w *adminWorld) listed(id string, created, last time.Time, set string) {
	w.t.Helper()
	run := storedRun{Run: dispatcherapi.Run{ID: id, Organization: "example", Project: "shop",
		Prompt: "Fix the cart total\nThe tax is wrong.", State: dispatcherapi.StateQueued,
		StartedBy: dispatcherapi.Person{ID: ana.id, Name: ana.name}, CreatedAt: created}, organizationID: "7",
		projectID: "42", repository: "bitbucket.org/example/shop", folder: "web", baseBranch: "main", trigger: triggerPerson}
	if err := w.d.store.insertRun(run); err != nil {
		w.t.Fatal(err)
	}
	if !last.Equal(created) {
		w.event(id, last)
	}
	if set != "" {
		w.exec(`UPDATE runs SET `+set+` WHERE id = ?`, id)
	}
}

func (w *adminWorld) event(id string, at time.Time) {
	w.t.Helper()
	tx, err := w.d.store.db.Begin()
	if err != nil {
		w.t.Fatal(err)
	}
	defer tx.Rollback()
	if err := recordEvent(tx, at, id, eventPlugins, nil); err != nil {
		w.t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		w.t.Fatal(err)
	}
}

func (w *adminWorld) exec(query string, args ...any) {
	w.t.Helper()
	if _, err := w.d.store.db.Exec(query, args...); err != nil {
		w.t.Fatal(err)
	}
}

func (w *adminWorld) getRuns(token, query string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, dispatcherapi.Path+"/runs"+query, nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	w.d.Handler().ServeHTTP(rec, req)
	return rec
}

// rawRows reads the rows as JSON objects. An answer with no more is the
// answer of today.
func (w *adminWorld) rawRows(query url.Values) (rows []map[string]any, more bool) {
	w.t.Helper()
	rec := w.getRuns(listReaderToken, "?"+query.Encode())
	var answer struct {
		Runs []map[string]any `json:"runs"`
		More *bool            `json:"more"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &answer); err != nil || rec.Code != http.StatusOK {
		w.t.Fatalf("GET /runs?%s: %d %s, want 200", query.Encode(), rec.Code, rec.Body)
	}
	if answer.More == nil {
		w.t.Fatalf("GET /runs?%s has no more: it is the answer of a call with no parameter", query.Encode())
	}
	if answer.Runs == nil {
		w.t.Fatalf("GET /runs?%s: runs is null or missing, want a list", query.Encode())
	}
	return answer.Runs, *answer.More
}

func (w *adminWorld) rows(query url.Values) dispatcherapi.RunRows {
	w.t.Helper()
	w.rawRows(query)
	var rows dispatcherapi.RunRows
	if err := json.Unmarshal(w.getRuns(listReaderToken, "?"+query.Encode()).Body.Bytes(), &rows); err != nil {
		w.t.Fatal(err)
	}
	return rows
}

func (w *adminWorld) row(id string) dispatcherapi.RunRow {
	w.t.Helper()
	for _, r := range w.rows(url.Values{"limit": {"500"}}).Runs {
		if r.ID == id {
			return r
		}
	}
	w.t.Fatalf("the list has no Run %s", id)
	return dispatcherapi.RunRow{}
}

func rowIDs(rows dispatcherapi.RunRows) []string {
	ids := []string{}
	for _, r := range rows.Runs {
		ids = append(ids, r.ID)
	}
	return ids
}

func TestTheRunRowsAreTheActiveRunsFirstThenTheLatestEvent(t *testing.T) {
	const day, hour = 24 * time.Hour, time.Hour
	w := emptyListWorld(t)
	for _, r := range []struct {
		id            string
		created, last time.Duration
		set           string
	}{
		{"done", 2 * hour, 1 * time.Minute, `state = 'done'`},
		{"declined", 2 * hour, 2 * time.Minute, `state = 'waiting_on_person', pr_id = 4, pr_url = 'https://x/4', pr_outcome = 'declined'`},
		{"merged", 9 * day, 3 * time.Minute, `state = 'done', pr_id = 3, pr_url = 'https://x/3', pr_outcome = 'merged', closed_at = 1`},
		{"idle", 9 * day, 4 * time.Minute, `state = 'waiting_on_person', closed_at = 1`},
		{"stopped", 3 * hour, 5 * time.Minute, `state = 'stopped'`},
		{"failed", 3 * hour, 6 * time.Minute, `state = 'failed'`},
		{"late-event", 10 * day, 1 * hour, `state = 'running'`},
		{"late-start", 2 * hour, 2 * hour, `state = 'running'`},
		{"tie-b", 3 * hour, 3 * hour, ``},
		{"tie-a", 3 * hour, 3 * hour, ``},
		{"open-pr", 9 * day, 5 * hour, `state = 'done', pr_id = 5, pr_url = 'https://x/5'`},
		{"taken-over", 9 * day, 6 * hour, `state = 'taken_over'`},
		{"account-limit", 9 * day, 7 * hour, `state = 'waiting_on_account_limit'`},
		{"waiting", 25 * day, 24 * day, `state = 'waiting_on_person'`},
	} {
		w.listed(r.id, w.ago(r.created), w.ago(r.last), r.set)
	}

	rows := w.rows(url.Values{"limit": {"500"}})

	active := []string{"late-event", "late-start", "tie-a", "tie-b", "open-pr", "taken-over", "account-limit", "waiting"}
	others := []string{"done", "declined", "merged", "idle", "stopped", "failed"}
	if got, want := rowIDs(rows), slices.Concat(active, others); !slices.Equal(got, want) {
		t.Fatalf("the order is\n%v, want\n%v", got, want)
	}
	for _, r := range rows.Runs {
		if want := slices.Contains(active, r.ID); r.Active != want {
			t.Errorf("active of %s is %v, want %v", r.ID, r.Active, want)
		}
		if want := slices.Contains([]string{"declined", "merged", "idle"}, r.ID); r.Closed != want {
			t.Errorf("closed of %s is %v, want %v", r.ID, r.Closed, want)
		}
	}
	if rows.More {
		t.Error("more is true, want false: the answer has each Run")
	}
}

func TestEachFilterOfTheRunRowsSelectsItsRuns(t *testing.T) {
	const day = 24 * time.Hour
	w := emptyListWorld(t)
	states := []string{"queued", "running", "waiting_on_person", "waiting_on_account_limit", "taken_over", "done", "failed", "stopped"}
	for i, state := range states {
		w.listed(state, w.ago(time.Duration(i+1)*day), w.ago(time.Duration(i+1)*day), "state = '"+state+"'")
	}
	w.listed("old", w.ago(20*day), w.ago(15*day), `state = 'done', project = 'admin', closed_at = 1`)
	w.listed("long", w.ago(20*day), w.ago(12*time.Hour), `state = 'done', project = 'admin', pr_url = 'https://x/1', pr_id = 1`)
	at := func(d time.Duration) string { return w.ago(d).Format(time.RFC3339) }

	for _, c := range []struct {
		name  string
		query url.Values
		want  []string
	}{
		{"from, with the last event at from", url.Values{"from": {at(3 * day)}},
			[]string{"long", "queued", "running", "waiting_on_person"}},
		{"from, with no Active Run before it", url.Values{"from": {at(6 * day)}, "state": {"done"}}, []string{"long", "done"}},
		{"to, with a Run made at to and an event after to", url.Values{"to": {at(8 * day)}}, []string{"long", "stopped", "old"}},
		{"from and to", url.Values{"from": {at(5 * day)}, "to": {at(4 * day)}},
			[]string{"long", "waiting_on_account_limit", "taken_over"}},
		{"a time with another zone", url.Values{"from": {w.ago(3 * day).In(time.FixedZone("", -5*3600)).Format(time.RFC3339)}},
			[]string{"long", "queued", "running", "waiting_on_person"}},
		{"project", url.Values{"project": {"admin"}}, []string{"long", "old"}},
		{"a Project with no Run", url.Values{"project": {"none"}}, []string{}},
		{"active", url.Values{"active": {"1"}},
			[]string{"long", "queued", "running", "waiting_on_person", "waiting_on_account_limit", "taken_over"}},
		{"each filter", url.Values{"from": {at(30 * day)}, "to": {at(0)}, "project": {"admin"}, "state": {"done"},
			"active": {"1"}, "limit": {"5"}}, []string{"long"}},
	} {
		if got := rowIDs(w.rows(c.query)); !slices.Equal(got, c.want) {
			t.Errorf("%s: the Runs are %v, want %v", c.name, got, c.want)
		}
	}
	for _, state := range states {
		want := []string{state}
		if state == "done" {
			want = []string{"long", "done", "old"}
		}
		if got := rowIDs(w.rows(url.Values{"state": {state}})); !slices.Equal(got, want) {
			t.Errorf("state=%s: the Runs are %v, want %v", state, got, want)
		}
	}
}

func TestABadValueOfARunRowsParameterIs400(t *testing.T) {
	w := emptyListWorld(t)
	for _, query := range []string{"from=yesterday", "to=2026-12-22", "state=closed", "active=yes", "limit=0", "limit=-1",
		"limit=501", "limit=ten", "limit=10&state=closed"} {
		rec := w.getRuns(listReaderToken, "?"+query)
		var problem dispatcherapi.Problem
		_ = json.Unmarshal(rec.Body.Bytes(), &problem)
		if rec.Code != http.StatusBadRequest || problem.Error == "" {
			t.Errorf("GET /runs?%s: %d %s, want 400 with an error", query, rec.Code, rec.Body)
		}
	}
}

func TestTheLimitOfTheRunRowsKeepsTheFirstOnesAndMoreSaysThatRunsAreLeft(t *testing.T) {
	w := emptyListWorld(t)
	w.listed("active", w.ago(48*time.Hour), w.ago(48*time.Hour), "")
	for i := range 100 {
		at := w.ago(time.Duration(i+1) * time.Minute)
		w.listed(fmt.Sprintf("done-%03d", i), at, at, `state = 'done'`)
	}

	for _, c := range []struct {
		query url.Values
		n     int
		more  bool
	}{
		{url.Values{"limit": {"1"}}, 1, true},
		{url.Values{"limit": {"100"}}, 100, true},
		{url.Values{"limit": {"101"}}, 101, false},
		{url.Values{"limit": {"500"}}, 101, false},
		{url.Values{"from": {w.ago(72 * time.Hour).Format(time.RFC3339)}}, 100, true},
		{url.Values{"limit": {"100"}, "state": {"done"}}, 100, false},
	} {
		rows := w.rows(c.query)
		if len(rows.Runs) != c.n || rows.More != c.more {
			t.Errorf("GET /runs?%s: %d Runs and more %v, want %d and %v", c.query.Encode(), len(rows.Runs), rows.More, c.n, c.more)
			continue
		}
		if want := "active"; !c.query.Has("state") && rows.Runs[0].ID != want {
			t.Errorf("GET /runs?%s: the first Run is %s, want the Active Run", c.query.Encode(), rows.Runs[0].ID)
		}
	}
}

func TestARunRowHasEachFieldOfTheListAndNoPrompt(t *testing.T) {
	w := emptyListWorld(t)
	last := w.ago(time.Hour).Add(123456 * time.Microsecond)
	w.listed("r-full", w.ago(2*time.Hour), last, `state = 'waiting_on_person', reason = 'needs a person',
		summary = 'Two price rules fit.', question = 'Which rule wins?', stage = 'build', pr_id = 9,
		pr_url = 'https://bitbucket.org/example/shop/pull-requests/9'`)
	for i, stage := range []string{"done", "done", "dropped", "contract", "review"} {
		putBuildTicket(t, w.d.store, "r-full", fmt.Sprintf("T%d", i+1), stage, 0)
	}
	for _, id := range []string{"x-1", "x-2"} {
		w.exec(`INSERT INTO executions (id, run_id, state, dispatched_at, started_at, ended_at) VALUES (?, 'r-full', ?, 1, 1, 2)`,
			id, dispatcherapi.ExecutionEnded)
	}
	w.listed("r-plain", w.ago(3*time.Hour), w.ago(3*time.Hour), `title = 'The nightly fix', started_by_kind = 'schedule',
		started_by_id = 'sch-1', started_by_name = 'Nightly', trigger_kind = 'schedule', folder = ''`)
	w.listed("r-env", w.ago(4*time.Hour), w.ago(4*time.Hour), `state = 'taken_over', kind = 'environment', prompt = '',
		machine_kind = 'dev-us-east1', vm = 'env-r-env'`)

	rows, _ := w.rawRows(url.Values{"limit": {"10"}})

	page := w.d.config.SolidTraceURL + "/example/runs/"
	always := map[string]any{"state": "queued", "reason": "", "active": true, "closed": false, "kind": "task",
		"project": "shop", "repository": "bitbucket.org/example/shop", "folder": "web", "base_branch": "main",
		"trigger": "person", "title": "Fix the cart total",
		"started_by": map[string]any{"kind": "person", "id": ana.id, "name": ana.name}, "pr_url": "", "pr_outcome": "",
		"execution_count": 0.0, "last_event_estimated": false, "stage": "", "ticket_count": 0.0, "tickets_done": 0.0}
	want := []map[string]any{
		{"id": "r-full", "url": page + "r-full", "last_event_at": last.Format(time.RFC3339Nano),
			"state": "waiting_on_person", "reason": "needs a person", "summary": "Two price rules fit.",
			"question": "Which rule wins?", "stage": "build", "pr_url": "https://bitbucket.org/example/shop/pull-requests/9",
			"execution_count": 2.0, "ticket_count": 5.0, "tickets_done": 2.0},
		{"id": "r-plain", "url": page + "r-plain", "last_event_at": w.ago(3 * time.Hour).Format(time.RFC3339Nano),
			"title": "The nightly fix", "trigger": "schedule", "folder": "",
			"started_by": map[string]any{"kind": "schedule", "id": "sch-1", "name": "Nightly"}},
		{"id": "r-env", "url": page + "r-env", "last_event_at": w.ago(4 * time.Hour).Format(time.RFC3339Nano),
			"state": "taken_over", "kind": "environment", "title": "", "machine_kind": "dev-us-east1", "vm": "env-r-env"},
	}
	if len(rows) != len(want) {
		t.Fatalf("the list has %d Runs, want %d", len(rows), len(want))
	}
	for i, own := range want {
		full := maps.Clone(always)
		maps.Copy(full, own)
		gotJSON, _ := json.MarshalIndent(rows[i], "", " ")
		wantJSON, _ := json.MarshalIndent(full, "", " ")
		if string(gotJSON) != string(wantJSON) {
			t.Errorf("the row of %s is\n%s\nwant\n%s", own["id"], gotJSON, wantJSON)
		}
	}
}

func TestOnlyARunThatWaitsForAnAnswerHasItsQuestionAndSummaryCutAt1000Characters(t *testing.T) {
	w := emptyListWorld(t)
	const texts = `, summary = 'S', question = 'Q'`
	at := w.ago(time.Hour)
	w.listed("asks", at, at, `state = 'waiting_on_person', reason = 'needs a person'`+texts)
	w.listed("interrupted", at, at, `state = 'waiting_on_person', reason = 'interrupted'`+texts)
	w.listed("running", at, at, `state = 'running', reason = 'needs a person'`+texts)
	w.listed("done", at, at, `state = 'done'`+texts)
	w.listed("closed", at, at, `state = 'waiting_on_person', reason = 'needs a person', closed_at = 1`+texts)
	w.listed("decided", at, at, `state = 'waiting_on_person', reason = 'needs a person', pr_id = 1, pr_outcome = 'merged'`+texts)
	w.listed("long", at, at, `state = 'waiting_on_person', reason = 'needs a person'`)
	w.exec(`UPDATE runs SET summary = ?, question = ? WHERE id = 'long'`, strings.Repeat("é", 1000), strings.Repeat("é", 1001))

	for id, want := range map[string][2]string{"asks": {"S", "Q"}, "interrupted": {}, "running": {}, "done": {}, "closed": {},
		"decided": {}, "long": {strings.Repeat("é", 1000), strings.Repeat("é", 999) + "…"}} {
		if r := w.row(id); r.Summary != want[0] || r.Question != want[1] {
			t.Errorf("%s: summary %q and question %q, want %q and %q", id, r.Summary, r.Question, want[0], want[1])
		}
	}
}

func TestOnlyAKnownParameterChangesTheAnswerOfTheRunsList(t *testing.T) {
	w := emptyListWorld(t)
	w.listed("first", w.ago(3*time.Hour), w.ago(time.Minute), "")
	w.listed("second", w.ago(2*time.Hour), w.ago(2*time.Hour), `state = 'done', closed_at = 1`)

	for _, query := range []string{"", "?view=board"} {
		rec := w.getRuns(listReaderToken, query)
		var keys map[string]json.RawMessage
		var list dispatcherapi.Runs
		if err := json.Unmarshal(rec.Body.Bytes(), &keys); err != nil || rec.Code != http.StatusOK {
			t.Fatalf("GET /runs%s: %d %s", query, rec.Code, rec.Body)
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
			t.Fatal(err)
		}
		if len(keys) != 1 || len(list.Runs) != 2 {
			t.Fatalf("GET /runs%s: %s, want only the key runs, with two Runs", query, rec.Body)
		}
		if newest := list.Runs[0]; newest.ID != "second" || newest.Prompt == "" || newest.Organization != "example" ||
			newest.CreatedAt.IsZero() || newest.ClosedAt == nil {
			t.Errorf("GET /runs%s: the first Run is %+v, want the full Run second: the newest start first", query, newest)
		}
	}
	if got, want := rowIDs(w.rows(url.Values{"limit": {"500"}})), []string{"first", "second"}; !slices.Equal(got, want) {
		t.Errorf("GET /runs?limit=500: %v, want %v: the latest event first", got, want)
	}
}

func TestTheRunRowsHaveNoRunOfAnotherOrganizationForAnyFilter(t *testing.T) {
	w := emptyListWorld(t)
	w.listed("ours", w.ago(3*time.Hour), w.ago(2*time.Hour), "")
	for i := range 3 {
		id := fmt.Sprintf("theirs-%d", i)
		w.listed(id, w.ago(2*time.Hour), w.ago(time.Hour), `organization_id = '8', organization_slug = 'other'`)
		putBuildTicket(t, w.d.store, id, "T1", "done", 0)
	}
	from, to := w.ago(24*time.Hour).Format(time.RFC3339), w.clock().Format(time.RFC3339)

	for _, query := range []url.Values{{"limit": {"1"}}, {"from": {from}, "limit": {"1"}}, {"to": {to}, "limit": {"1"}},
		{"project": {"shop"}, "limit": {"1"}}, {"state": {"queued"}, "limit": {"1"}}, {"active": {"1"}, "limit": {"1"}},
		{"from": {from}, "to": {to}, "project": {"shop"}, "state": {"queued"}, "active": {"1"}, "limit": {"1"}}} {
		rows := w.rows(query)
		if got := rowIDs(rows); !slices.Equal(got, []string{"ours"}) || rows.More {
			t.Errorf("GET /runs?%s: %v and more %v, want [ours] and false", query.Encode(), got, rows.More)
		}
	}
	if rec := w.getRuns(otherOrgToken, "?limit=1"); rec.Code != http.StatusForbidden {
		t.Errorf("a member of another Organization: %d %s, want 403", rec.Code, rec.Body)
	}
}

func TestEachEventOfARunIsItsLastEventInTheList(t *testing.T) {
	w := emptyListWorld(t)
	s := w.d.store
	w.listed("r-1", w.clock(), w.clock(), "")
	check := func(what string) dispatcherapi.RunRow {
		t.Helper()
		r := w.row("r-1")
		if !r.LastEventAt.Equal(w.clock()) || r.LastEventEstimated {
			t.Errorf("after %s, the last event is at %s (estimated %v), want the exact time %s", what, r.LastEventAt,
				r.LastEventEstimated, w.clock())
		}
		return r
	}
	check("the start")
	if ok, err := s.addExecution("r-1", "e-1", w.clock()); !ok || err != nil {
		t.Fatalf("add the Execution: %v %v", ok, err)
	}

	w.advance(time.Minute)
	if _, err := s.startExecution("e-1", w.clock(), defaultLimits, logsStart{}); err != nil {
		t.Fatal(err)
	}
	if r := check("the start of the Execution"); r.State != dispatcherapi.StateRunning || r.ExecutionCount != 1 {
		t.Errorf("the Run is %s with %d Executions, want running with 1", r.State, r.ExecutionCount)
	}

	w.advance(1500 * time.Millisecond)
	if err := s.saveReport("e-1", dispatcherapi.Report{Outcome: dispatcherapi.OutcomeNeedsAPerson,
		Summary: "Two price rules fit.", Question: "Which rule wins?"}, w.clock()); err != nil {
		t.Fatal(err)
	}
	check("the report")

	w.advance(time.Minute)
	if err := s.endExecution("e-1", dispatcherapi.ExecutionEnd{Reason: dispatcherapi.EndReported}, w.clock()); err != nil {
		t.Fatal(err)
	}
	if r := check("the end of the Execution"); r.Question != "Which rule wins?" || r.Summary != "Two price rules fit." || !r.Active {
		t.Errorf("the row of the Run that waits is %+v, want its question, its summary and active", r)
	}

	w.advance(time.Hour)
	if closed, err := s.closeRun("r-1", closePRMerged, w.clock(), nil); !closed || err != nil {
		t.Fatalf("close the Run: %v %v", closed, err)
	}
	if r := check("the close"); !r.Closed || r.Active || r.Question != "" {
		t.Errorf("the row of the Closed Run is %+v, want closed, not active, no question", r)
	}
}

// databaseOfSchema61 is a database of the last release before the list.
func databaseOfSchema61(t *testing.T) (exec func(query string, args ...any), path string, done func()) {
	t.Helper()
	db, path, step := databaseBefore(t, "CREATE TABLE build_tickets")
	exec = func(query string, args ...any) {
		t.Helper()
		if _, err := db.Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(migrations[step])
	exec(`PRAGMA user_version = 61`)
	return exec, path, func() {
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestARunFromBeforeTheListHasTheNewestKnownTimeAsAnEstimate(t *testing.T) {
	exec, path, done := databaseOfSchema61(t)
	start := time.Date(2026, 12, 10, 8, 0, 0, 123_456_000, time.UTC)
	at := func(hours int) time.Time { return start.Add(time.Duration(hours) * time.Hour) }
	run := func(id string, hours int, state string) {
		exec(`INSERT INTO runs (id, organization_id, organization_slug, project, project_id, prompt, state, started_by_id,
			started_by_name, created_at, base_branch, repository, seq) VALUES (?, '7', 'example', 'shop', '42', 'Fix it', ?, ?, ?, ?,
			'main', 'bitbucket.org/example/shop', 4)`, id, state, ana.id, ana.name, at(hours).UnixMicro())
	}
	execution := func(id, runID string, dispatched, started, ready, ended any) {
		exec(`INSERT INTO executions (id, run_id, state, dispatched_at, started_at, ready_at, ended_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			id, runID, dispatcherapi.ExecutionEnded, dispatched, started, ready, ended)
	}
	micro := func(hours int) int64 { return at(hours).UnixMicro() }
	want := map[string]time.Time{}

	run("created", 1, "stopped")
	want["created"] = at(1)
	run("dispatched", 2, "stopped")
	execution("x-dispatched", "dispatched", micro(90), nil, nil, nil)
	want["dispatched"] = at(2)
	run("started", 3, "stopped")
	execution("x-started-1", "started", micro(3), micro(4), nil, micro(5))
	execution("x-started-2", "started", micro(6), micro(7), nil, nil)
	want["started"] = at(7)
	run("ready", 3, "stopped")
	execution("x-ready", "ready", micro(3), micro(4), micro(8), nil)
	want["ready"] = at(8)
	run("ended", 3, "done")
	execution("x-ended-1", "ended", micro(3), micro(4), nil, micro(9))
	execution("x-ended-2", "ended", micro(3), micro(4), nil, micro(6))
	want["ended"] = at(9)
	run("message", 3, "failed")
	execution("x-message", "message", micro(3), micro(4), nil, micro(5))
	exec(`INSERT INTO messages (id, run_id, text, actor_kind, actor_id, actor_name, accepted_at)
		VALUES ('m-1', 'message', 'Go on', 'person', '201', 'ana', ?), ('m-2', 'message', 'Stop', 'person', '201', 'ana', ?)`,
		micro(10), micro(6))
	want["message"] = at(10)
	run("counted", 3, "failed")
	exec(`INSERT INTO run_counts (run_id, name, n, first_at) VALUES ('counted', 'restart', 2, ?)`, micro(11))
	want["counted"] = at(11)
	run("closed", 3, "done")
	execution("x-closed", "closed", micro(3), micro(4), nil, micro(5))
	exec(`UPDATE runs SET closed_at = ?, pr_outcome = 'merged' WHERE id = 'closed'`, micro(12))
	want["closed"] = at(12)
	done()

	w := newListWorld(t, path)

	rows := w.rows(url.Values{"limit": {"500"}})
	if got, order := rowIDs(rows), []string{"closed", "counted", "message", "ended", "ready", "started", "dispatched", "created"}; !slices.Equal(got, order) {
		t.Errorf("the order is %v, want %v", got, order)
	}
	for _, r := range rows.Runs {
		if !r.LastEventAt.Equal(want[r.ID]) || !r.LastEventEstimated {
			t.Errorf("%s: the last event is at %s (estimated %v), want the estimate %s", r.ID, r.LastEventAt,
				r.LastEventEstimated, want[r.ID])
		}
	}

	w.event("created", w.clock())
	if r := w.row("created"); !r.LastEventAt.Equal(w.clock()) || r.LastEventEstimated {
		t.Errorf("after a new event, the last event is at %s (estimated %v), want the exact time %s", r.LastEventAt,
			r.LastEventEstimated, w.clock())
	}
	if r := w.row("closed"); !r.LastEventEstimated {
		t.Error("the event of another Run made the time of the Run closed exact")
	}
}

type listTokens struct{}

func (listTokens) Token(context.Context) (string, error)             { return listReaderToken, nil }
func (listTokens) Refreshed(context.Context, string) (string, error) { return listReaderToken, nil }

func TestListRowsReadsTheRunRowsOfTheDispatcher(t *testing.T) {
	const hour = time.Hour
	w := emptyListWorld(t)
	w.listed("ours", w.ago(3*hour), w.ago(2*hour), "")
	w.listed("next", w.ago(5*hour), w.ago(4*hour), "")
	w.listed("done", w.ago(3*hour), w.ago(hour), `state = 'done'`)
	w.listed("admin", w.ago(3*hour), w.ago(hour), `project = 'admin'`)
	srv := httptest.NewServer(w.d.Handler())
	t.Cleanup(srv.Close)
	client := &dispatcherapi.Client{URL: srv.URL, HTTP: srv.Client(), Tokens: listTokens{}, Version: "dev"}
	zone := time.FixedZone("", 2*3600)

	for _, c := range []struct {
		filter dispatcherapi.RunFilter
		want   []string
		more   bool
	}{
		{dispatcherapi.RunFilter{}, []string{"admin", "ours", "next", "done"}, false},
		{dispatcherapi.RunFilter{Limit: 2}, []string{"admin", "ours"}, true},
		{dispatcherapi.RunFilter{From: w.ago(3 * hour).In(zone), To: w.clock().In(zone), Project: "shop", Active: true,
			State: dispatcherapi.StateQueued, Limit: 10}, []string{"ours"}, false},
	} {
		got, err := client.ListRows(context.Background(), c.filter)
		if err != nil {
			t.Fatalf("%+v: %v", c.filter, err)
		}
		if ids := rowIDs(got); !slices.Equal(ids, c.want) || got.More != c.more {
			t.Errorf("%+v: %v and more %v, want %v and %v", c.filter, ids, got.More, c.want, c.more)
		}
	}
}

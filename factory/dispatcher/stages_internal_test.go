package dispatcher

import (
	"cmp"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
	"github.com/solidtrace/factory/internal/fakeforge"
	"github.com/solidtrace/factory/internal/recorder"
)

// stagesAdminToken is an Admin's token of the stagesWorld's Organization.
const stagesAdminToken = "stk_dana"

// stagesWorld is a Dispatcher with the test identity, a forge, and task Runs
// that each have one running Execution, "e-" + the Run's id.
type stagesWorld struct {
	d    *Dispatcher
	f    *fakeforge.Forge
	jwks *testJWKS
}

func newStagesWorld(t *testing.T, runIDs ...string) *stagesWorld {
	t.Helper()
	f := fakeforge.New(t)
	f.AddRepo("example/shop", nil)
	solidTrace := recorder.New(adminCallerToken)
	t.Cleanup(solidTrace.Close)
	solidTrace.Token(adminCallerToken, recorder.Answer{Sub: "1", Scope: "run_events:write mcp:read",
		Organizations: []recorder.Organization{{ID: 7, Slug: "example", Name: "Example", Role: "admin"}}})
	solidTrace.SetProject("example", recorder.Project{ID: 42, Slug: "shop", Name: "Shop"})
	solidTrace.Token(stagesAdminToken, recorder.Answer{Sub: "1", Username: "dana@example.com", Scope: "factory",
		Organizations: []recorder.Organization{{ID: 7, Slug: "example", Name: "Example", Role: "admin"}}})
	solidTrace.Token(stagesReaderToken, recorder.Answer{Sub: "100", Username: "ana@example.com", Scope: "factory",
		Organizations: []recorder.Organization{{ID: 7, Slug: "example", Name: "Example", Role: "member"}}})
	path := filepath.Join(t.TempDir(), "dispatcher.sqlite3")
	key, _ := base64.StdEncoding.DecodeString(testEncryptionKey)
	s, err := openStore(path, key)
	if err != nil {
		t.Fatal(err)
	}
	addTestAccount(t, s)
	now := time.Now().UTC()
	dana := person{id: "1", email: "dana@example.com"}
	if _, err := s.saveConnection("7", "bitbucket", connection{kind: "bitbucket", token: f.Token}, dana, now); err != nil {
		t.Fatal(err)
	}
	connection, err := s.connectionID("7", "bitbucket")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.saveSettings("7", "42", "shop", dispatcherapi.SaveFactorySettings{
		Repository: "bitbucket.org/example/shop", BaseBranch: "main"}, connection, nil, dana, now); err != nil {
		t.Fatal(err)
	}
	for _, id := range runIDs {
		startStagesRun(t, s, id, now)
	}
	s.close()
	jwks, srv := newTestJWKS(t)
	d, err := Open(Config{SolidTraceURL: solidTrace.URL(), SolidTraceToken: adminCallerToken, Database: path,
		EncryptionKey: testEncryptionKey, BitbucketAPIURL: f.APIURL(), BitbucketGitURL: f.GitURL()},
		Options{Now: time.Now, Runner: jwtRunner{jwks: srv.URL}, DispatchEvery: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	return &stagesWorld{d: d, f: f, jwks: jwks}
}

func startStagesRun(t *testing.T, s *store, runID string, at time.Time) {
	t.Helper()
	run := storedRun{Run: dispatcherapi.Run{ID: runID, Organization: "example", Project: "shop", Prompt: "Build it",
		State: dispatcherapi.StateQueued, CreatedAt: at}, organizationID: "7", projectID: "42",
		repository: "bitbucket.org/example/shop", baseBranch: "main"}
	if err := s.insertRun(run); err != nil {
		t.Fatal(err)
	}
	startStagesExecution(t, s, runID, "e-"+runID, at)
}

func startStagesExecution(t *testing.T, s *store, runID, executionID string, at time.Time) {
	t.Helper()
	if ok, err := s.addExecution(runID, executionID, at); !ok || err != nil {
		t.Fatalf("add the Execution %s: %v %v", executionID, ok, err)
	}
	if _, err := s.startExecution(executionID, at, defaultLimits, logsStart{}); err != nil {
		t.Fatal(err)
	}
	if err := s.setWorkload(executionID, "w"); err != nil {
		t.Fatal(err)
	}
}

// push puts a commit on the Run's branch and gives its SHA.
func (w *stagesWorld) push(t *testing.T, runID string) string {
	t.Helper()
	return w.f.Push("example/shop", dispatcherapi.RunBranch(runID), map[string]string{"fix.txt": runID + "\n"}, "Fix")
}

// post sends a wrapper call of the Execution. A string body goes as it is.
func (w *stagesWorld) post(t *testing.T, executionID, call string, body any) *httptest.ResponseRecorder {
	t.Helper()
	data, ok := body.(string)
	if !ok {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		data = string(b)
	}
	req := httptest.NewRequest(http.MethodPost, dispatcherapi.Path+"/executions/"+executionID+"/"+call,
		strings.NewReader(data))
	req.Header.Set("Authorization", "Bearer "+w.jwks.sign(t, "k1", time.Now()))
	rec := httptest.NewRecorder()
	w.d.Handler().ServeHTTP(rec, req)
	return rec
}

// stageReply is the JSON of a StageAnswer.
type stageReply struct {
	Applied bool `json:"applied"`
	Change  struct {
		Ticket  string `json:"ticket"`
		Event   string `json:"event"`
		From    string `json:"from"`
		To      string `json:"to"`
		Applied bool   `json:"applied"`
		Reason  string `json:"reason"`
		Actor   struct {
			Kind string `json:"kind"`
			ID   string `json:"id"`
		} `json:"actor"`
	} `json:"change"`
	Stage  string       `json:"stage"`
	Ticket *ticketReply `json:"ticket"`
}

// ticketReply is the JSON of a BuildTicket.
type ticketReply struct {
	ID              string   `json:"id"`
	Title           string   `json:"title"`
	Stage           string   `json:"stage"`
	FailCount       int      `json:"fail_count"`
	ContractCommits []string `json:"contract_commits"`
	TestCommands    []string `json:"test_commands"`
}

func (w *stagesWorld) call(t *testing.T, executionID, call string, body any) stageReply {
	t.Helper()
	rec := w.post(t, executionID, call, body)
	var got stageReply
	if rec.Code != http.StatusOK {
		t.Fatalf("POST %s %v: got %d %s, want 200", call, body, rec.Code, rec.Body)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("POST %s %v: the answer %s is not a StageAnswer: %v", call, body, rec.Body, err)
	}
	return got
}

func (w *stagesWorld) ticket(t *testing.T, executionID, id, event string) stageReply {
	t.Helper()
	return w.call(t, executionID, "ticket", map[string]any{"ticket": id, "event": event})
}

func (w *stagesWorld) stage(t *testing.T, executionID, stage string) stageReply {
	t.Helper()
	return w.call(t, executionID, "stage", map[string]any{"stage": stage})
}

// gotStageRow is one row of stage_changes.
type gotStageRow struct {
	ticket, event, from, to, reason, actorKind, actorID string
	applied                                             bool
}

func gotStageRows(t *testing.T, s *store, runID string) []gotStageRow {
	t.Helper()
	rows, err := s.db.Query(`SELECT ticket_id, event, from_stage, to_stage, applied, reason, actor_kind, actor_id
		FROM stage_changes WHERE run_id = ? ORDER BY seq`, runID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []gotStageRow
	for rows.Next() {
		var r gotStageRow
		if err := rows.Scan(&r.ticket, &r.event, &r.from, &r.to, &r.applied, &r.reason, &r.actorKind,
			&r.actorID); err != nil {
			t.Fatal(err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func gotTicketRows(t *testing.T, s *store, runID, ticketID string) []gotStageRow {
	t.Helper()
	var out []gotStageRow
	for _, r := range gotStageRows(t, s, runID) {
		if r.ticket == ticketID {
			out = append(out, r)
		}
	}
	return out
}

func gotRuleRows(t *testing.T, s *store, runID string) []gotStageRow {
	t.Helper()
	var out []gotStageRow
	for _, r := range gotStageRows(t, s, runID) {
		if r.actorKind == "dispatcher" {
			out = append(out, r)
		}
	}
	return out
}

func gotRunStage(t *testing.T, s *store, runID string) string {
	t.Helper()
	var stage string
	if err := s.db.QueryRow(`SELECT stage FROM runs WHERE id = ?`, runID).Scan(&stage); err != nil {
		t.Fatal(err)
	}
	return stage
}

func putRunStage(t *testing.T, s *store, runID, stage string) {
	t.Helper()
	if _, err := s.db.Exec(`UPDATE runs SET stage = ? WHERE id = ?`, stage, runID); err != nil {
		t.Fatal(err)
	}
}

var stagesTicketAt int64

// putTicket puts a Build ticket in a stage, with no call.
func putBuildTicket(t *testing.T, s *store, runID, id, stage string, failCount int) {
	t.Helper()
	stagesTicketAt++
	at := time.Now().UnixMicro() + stagesTicketAt
	if _, err := s.db.Exec(`INSERT INTO build_tickets (run_id, id, title, stage, fail_count, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`, runID, id, "Ticket "+id, stage, failCount, at, at); err != nil {
		t.Fatal(err)
	}
}

func gotTicket(t *testing.T, s *store, runID, id string) (stage string, failCount int, ok bool) {
	t.Helper()
	err := s.db.QueryRow(`SELECT stage, fail_count FROM build_tickets WHERE run_id = ? AND id = ?`, runID, id).
		Scan(&stage, &failCount)
	if err == sql.ErrNoRows {
		return "", 0, false
	}
	if err != nil {
		t.Fatal(err)
	}
	return stage, failCount, true
}

// wantTicketMove is a legal row of the ticket table.
type wantTicketMove struct {
	to   string
	fail bool
}

// wantTicketTable is the ticket table of the design note. The key is the
// stage before ("" is no ticket) and the event.
func wantTicketTable() map[[2]string]wantTicketMove {
	m := map[[2]string]wantTicketMove{
		{"", "add"}:             {to: "contract"},
		{"contract", "add"}:     {to: "contract"},
		{"contract", "red"}:     {to: "build"},
		{"fixing", "red"}:       {to: "fixing"},
		{"build", "guard"}:      {to: "verify"},
		{"fixing", "fail"}:      {to: "fixing", fail: true},
		{"verify", "verified"}:  {to: "clean_up"},
		{"clean_up", "cleaned"}: {to: "review"},
		{"review", "fix"}:       {to: "fixing"},
		{"fixing", "fixed"}:     {to: "review"},
		{"review", "done"}:      {to: "done"},
	}
	for _, s := range []string{"contract", "build", "fixing"} {
		m[[2]string{s, "contract"}] = wantTicketMove{to: s}
	}
	for _, s := range []string{"clean_up", "review", "fixing"} {
		m[[2]string{s, "guard"}] = wantTicketMove{to: s}
	}
	for _, s := range []string{"build", "verify", "clean_up"} {
		m[[2]string{s, "fail"}] = wantTicketMove{to: "build", fail: true}
	}
	for _, s := range []string{"contract", "build", "verify", "clean_up", "review", "fixing"} {
		m[[2]string{s, "drop"}] = wantTicketMove{to: "dropped"}
	}
	return m
}

func TestEachTicketEventFollowsTheTicketStageTable(t *testing.T) {
	stages := []string{"", "contract", "build", "verify", "clean_up", "review", "fixing", "done", "dropped"}
	events := []string{"add", "contract", "red", "guard", "fail", "verified", "cleaned", "fix", "fixed", "done", "drop",
		"push"}
	runOf := func(stage string) string { return "r-" + strings.ReplaceAll(cmp.Or(stage, "none"), "_", "-") }
	var runIDs []string
	for _, stage := range stages {
		runIDs = append(runIDs, runOf(stage))
	}
	w := newStagesWorld(t, runIDs...)
	s := w.d.store
	table := wantTicketTable()
	for _, stage := range stages {
		for _, event := range events {
			name := cmp.Or(stage, "no ticket") + "/" + event
			t.Run(name, func(t *testing.T) {
				runID := runOf(stage)
				id := "T-" + event
				const fails = 1
				if stage != "" {
					putBuildTicket(t, s, runID, id, stage, fails)
				}
				got := w.ticket(t, "e-"+runID, id, event)
				rows := gotTicketRows(t, s, runID, id)
				if len(rows) != 1 {
					t.Fatalf("the call appended %d rows for %s, want 1: %+v", len(rows), id, rows)
				}
				row := rows[0]
				if row.event != event || row.from != stage || row.actorKind != "agent" || row.actorID != "e-"+runID {
					t.Errorf("the row is %+v, want event %q from %q by the agent e-%s", row, event, stage, runID)
				}
				after, failCount, exists := gotTicket(t, s, runID, id)
				move, legal := table[[2]string{stage, event}]
				if legal {
					wantFails := 0
					if stage != "" {
						wantFails = fails
					}
					if move.fail {
						wantFails++
					}
					if !got.Applied || !got.Change.Applied {
						t.Errorf("the answer is not applied (%+v), want applied", got)
					}
					if !row.applied || row.to != move.to || row.reason != "" {
						t.Errorf("the row is %+v, want applied to %q with no reason", row, move.to)
					}
					if !exists || after != move.to || failCount != wantFails {
						t.Errorf("the ticket is %q with %d fails (exists %v), want %q with %d", after, failCount,
							exists, move.to, wantFails)
					}
					if got.Ticket == nil || got.Ticket.Stage != move.to || got.Ticket.FailCount != wantFails {
						t.Errorf("the answer's ticket is %+v, want %q with %d fails", got.Ticket, move.to, wantFails)
					}
					return
				}
				if got.Applied || got.Change.Applied || got.Change.Reason == "" {
					t.Errorf("the answer is %+v, want not applied with a reason", got)
				}
				if row.applied || row.to != "" || row.reason == "" {
					t.Errorf("the row is %+v, want not applied, to \"\", with a reason", row)
				}
				switch {
				case stage == "" && event != "push":
					if !strings.Contains(row.reason, id) {
						t.Errorf("the reason %q does not name the ticket %s that does not exist", row.reason, id)
					}
				case (stage == "done" || stage == "dropped") && event != "push":
					if !strings.Contains(row.reason, id) || !strings.Contains(row.reason, stage) {
						t.Errorf("the reason %q does not say that %s is %s", row.reason, id, stage)
					}
				case event == "push":
					if !strings.Contains(row.reason, "push") {
						t.Errorf("the reason %q does not name the unknown event push", row.reason)
					}
				}
				if stage == "" {
					if exists || got.Ticket != nil {
						t.Errorf("a not-applied %s made the ticket %s (%q), want no ticket", event, id, after)
					}
					return
				}
				if after != stage || failCount != fails {
					t.Errorf("the ticket is %q with %d fails, want %q with %d (kept)", after, failCount, stage, fails)
				}
			})
		}
	}
}

func TestEachRunStageCallFollowsTheRunStageTable(t *testing.T) {
	froms := []string{"", "criteria", "design", "build", "final_review", "pr"}
	asked := []string{"criteria", "design", "build", "final_review", "pr", "shipping"}
	legal := map[string][]string{
		"criteria": {"", "criteria"},
		"design":   {"", "criteria", "design"},
		"build":    {"", "criteria", "design", "build"},
	}
	runOf := func(from, to string) string {
		return strings.ReplaceAll("r-"+cmp.Or(from, "none")+"-"+to, "_", "-")
	}
	var runIDs []string
	for _, from := range froms {
		for _, to := range asked {
			runIDs = append(runIDs, runOf(from, to))
		}
	}
	w := newStagesWorld(t, runIDs...)
	s := w.d.store
	for _, from := range froms {
		for _, to := range asked {
			t.Run(cmp.Or(from, "none")+"/"+to, func(t *testing.T) {
				runID := runOf(from, to)
				putRunStage(t, s, runID, from)
				got := w.stage(t, "e-"+runID, to)
				rows := gotStageRows(t, s, runID)
				if len(rows) != 1 {
					t.Fatalf("the call appended %d rows, want 1: %+v", len(rows), rows)
				}
				row := rows[0]
				if row.ticket != "" || row.event != to || row.from != from || row.to != to ||
					row.actorKind != "agent" || row.actorID != "e-"+runID {
					t.Errorf("the row is %+v, want no ticket, event %q, from %q to %q, by the agent e-%s", row, to,
						from, to, runID)
				}
				after := gotRunStage(t, s, runID)
				if slices.Contains(legal[to], from) {
					if !got.Applied || !row.applied || row.reason != "" || after != to || got.Stage != to {
						t.Errorf("answer %+v, row %+v, Run stage %q: want applied, and the Run stage %q", got, row,
							after, to)
					}
					return
				}
				if got.Applied || row.applied || row.reason == "" || got.Change.Reason == "" {
					t.Errorf("answer %+v, row %+v: want not applied, with a reason", got, row)
				}
				if after != from || got.Stage != from {
					t.Errorf("the Run stage is %q (answer %q), want %q (kept)", after, got.Stage, from)
				}
			})
		}
	}
}

func TestRule1MovesTheRunStageToFinalReviewAtTheLastEndedTicketAndBackAtANewTicket(t *testing.T) {
	w := newStagesWorld(t, "r-1")
	s := w.d.store
	if got := w.stage(t, "e-r-1", "build"); !got.Applied || got.Stage != "build" {
		t.Fatalf("stage build: %+v", got)
	}
	w.ticket(t, "e-r-1", "T1", "add")
	w.ticket(t, "e-r-1", "T2", "add")
	if got := w.ticket(t, "e-r-1", "T1", "drop"); !got.Applied || got.Stage != "build" {
		t.Errorf("T1 drop with T2 open: %+v, want applied and the Run stage build", got)
	}
	for _, event := range []string{"red", "guard", "verified", "cleaned"} {
		if got := w.ticket(t, "e-r-1", "T2", event); !got.Applied || got.Stage != "build" {
			t.Fatalf("T2 %s: %+v, want applied and the Run stage build", event, got)
		}
	}
	if rules := gotRuleRows(t, s, "r-1"); len(rules) != 0 {
		t.Errorf("rule rows while a ticket is open: %+v, want none", rules)
	}

	got := w.ticket(t, "e-r-1", "T2", "done")
	if !got.Applied || got.Stage != "final_review" || gotRunStage(t, s, "r-1") != "final_review" {
		t.Errorf("T2 done, the last open ticket: %+v, Run stage %q, want final_review", got, gotRunStage(t, s, "r-1"))
	}
	rows := gotStageRows(t, s, "r-1")
	want := gotStageRow{event: "rule", from: "build", to: "final_review", applied: true, actorKind: "dispatcher"}
	if last := rows[len(rows)-1]; !sameRuleRow(last, want) {
		t.Errorf("the last row is %+v, want the rule row %+v after T2's done", last, want)
	}
	if prev := rows[len(rows)-2]; prev.ticket != "T2" || prev.event != "done" {
		t.Errorf("the row before the rule row is %+v, want T2's done", prev)
	}

	got = w.ticket(t, "e-r-1", "T3", "add")
	if !got.Applied || got.Stage != "build" || gotRunStage(t, s, "r-1") != "build" {
		t.Errorf("T3 add in the final review: %+v, Run stage %q, want build", got, gotRunStage(t, s, "r-1"))
	}
	rows = gotStageRows(t, s, "r-1")
	want = gotStageRow{event: "rule", from: "final_review", to: "build", applied: true, actorKind: "dispatcher"}
	if last := rows[len(rows)-1]; !sameRuleRow(last, want) {
		t.Errorf("the last row is %+v, want the rule row %+v", last, want)
	}
	if rules := gotRuleRows(t, s, "r-1"); len(rules) != 2 {
		t.Errorf("rule rows %+v, want one for each move of the Run stage (2)", rules)
	}
}

func sameRuleRow(got, want gotStageRow) bool {
	got.actorID, got.reason = "", ""
	return got == want
}

func TestRule1DoesNotMoveARunWithNoTicketOrNotInBuildOrFinalReview(t *testing.T) {
	w := newStagesWorld(t, "r-empty", "r-design", "r-none")
	s := w.d.store
	if got := w.stage(t, "e-r-empty", "build"); !got.Applied || got.Stage != "build" {
		t.Fatalf("stage build: %+v", got)
	}
	if got := w.stage(t, "e-r-empty", "build"); got.Stage != "build" || gotRunStage(t, s, "r-empty") != "build" {
		t.Errorf("a build Run with no ticket: %+v, Run stage %q, want build", got, gotRunStage(t, s, "r-empty"))
	}
	w.stage(t, "e-r-design", "design")
	w.ticket(t, "e-r-design", "T1", "add")
	if got := w.ticket(t, "e-r-design", "T1", "drop"); !got.Applied || got.Stage != "design" {
		t.Errorf("the last ticket dropped in design: %+v, want applied and the Run stage design", got)
	}
	w.ticket(t, "e-r-none", "T1", "add")
	if got := w.ticket(t, "e-r-none", "T1", "drop"); !got.Applied || got.Stage != "" {
		t.Errorf("the last ticket dropped in a Run with no Run stage: %+v, want applied and no Run stage", got)
	}
	for runID, want := range map[string]string{"r-empty": "build", "r-design": "design", "r-none": ""} {
		if got := gotRunStage(t, s, runID); got != want {
			t.Errorf("%s: the Run stage is %q, want %q", runID, got, want)
		}
		if rules := gotRuleRows(t, s, runID); len(rules) != 0 {
			t.Errorf("%s: rule rows %+v, want none", runID, rules)
		}
	}
}

func prCallBody(title, head string) map[string]any {
	body := map[string]any{"title": title}
	if head != "" {
		body["head_commit"] = head
	}
	return body
}

func (w *stagesWorld) pr(t *testing.T, executionID string, body any) {
	t.Helper()
	if rec := w.post(t, executionID, "pr", body); rec.Code != http.StatusOK {
		t.Fatalf("pr %v: %d %s, want 200", body, rec.Code, rec.Body)
	}
}

func (w *stagesWorld) prsOf(runID string) []fakeforge.PR {
	var out []fakeforge.PR
	for _, p := range w.f.PRs("example/shop") {
		if p.Source == dispatcherapi.RunBranch(runID) {
			out = append(out, p)
		}
	}
	return out
}

func TestRule2MovesTheRunStageToPRAtEachPRCall(t *testing.T) {
	w := newStagesWorld(t, "r-build", "r-none")
	s := w.d.store
	w.push(t, "r-build")
	w.push(t, "r-none")
	w.stage(t, "e-r-build", "build")
	w.pr(t, "e-r-build", prCallBody("Build it", ""))
	if got := gotRunStage(t, s, "r-build"); got != "pr" {
		t.Errorf("after pr, the Run stage is %q, want pr", got)
	}
	rows := gotStageRows(t, s, "r-build")
	want := gotStageRow{event: "pr", from: "build", to: "pr", applied: true, actorKind: "agent", actorID: "e-r-build"}
	if len(rows) != 2 || rows[1] != want {
		t.Errorf("the rows are %+v, want the stage call, then %+v", rows, want)
	}
	w.pr(t, "e-r-build", prCallBody("Build it again", ""))
	if n := len(gotStageRows(t, s, "r-build")); n != 2 || gotRunStage(t, s, "r-build") != "pr" {
		t.Errorf("a second pr: %d rows, Run stage %q; want 2 rows and pr", n, gotRunStage(t, s, "r-build"))
	}

	w.pr(t, "e-r-none", prCallBody("Fix it", ""))
	if got := gotRunStage(t, s, "r-none"); got != "" {
		t.Errorf("a pr of a Run with no Run stage gave it the Run stage %q", got)
	}
	if rows := gotStageRows(t, s, "r-none"); len(rows) != 0 {
		t.Errorf("a pr of a Run with no Run stage appended %+v", rows)
	}
}

// gotWouldRefuse is one row of would_refuse.
type gotWouldRefuse struct {
	executionID, head string
	open              []map[string]string
	noCheckPassed     bool
}

func gotWouldRefuseRows(t *testing.T, s *store, runID string) []gotWouldRefuse {
	t.Helper()
	rows, err := s.db.Query(`SELECT execution_id, head_commit, open_tickets, no_check_passed FROM would_refuse
		WHERE run_id = ? ORDER BY seq`, runID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []gotWouldRefuse
	for rows.Next() {
		var r gotWouldRefuse
		var open string
		if err := rows.Scan(&r.executionID, &r.head, &open, &r.noCheckPassed); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal([]byte(open), &r.open); err != nil {
			t.Fatalf("open_tickets %q is not JSON: %v", open, err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestAPRCallWritesAWouldRefuseRowWithTheOpenTicketsAndOpensThePR(t *testing.T) {
	w := newStagesWorld(t, "r-1")
	s := w.d.store
	head := w.push(t, "r-1")
	putBuildTicket(t, s, "r-1", "T1", "done", 0)
	putBuildTicket(t, s, "r-1", "T2", "dropped", 0)
	putBuildTicket(t, s, "r-1", "T3", "review", 1)
	putBuildTicket(t, s, "r-1", "T4", "build", 0)

	w.pr(t, "e-r-1", prCallBody("Build it", head))
	if prs := w.prsOf("r-1"); len(prs) != 1 {
		t.Errorf("the forge has the PRs %+v, want one", prs)
	}
	rows := gotWouldRefuseRows(t, s, "r-1")
	if len(rows) != 1 {
		t.Fatalf("would-refuse rows %+v, want one", rows)
	}
	want := gotWouldRefuse{executionID: "e-r-1", head: head, noCheckPassed: true,
		open: []map[string]string{{"id": "T3", "stage": "review"}, {"id": "T4", "stage": "build"}}}
	if !reflect.DeepEqual(rows[0], want) {
		t.Errorf("the row is %+v, want %+v", rows[0], want)
	}

	w.pr(t, "e-r-1", prCallBody("Build it again", head))
	if rows := gotWouldRefuseRows(t, s, "r-1"); len(rows) != 2 {
		t.Errorf("after a second pr, would-refuse rows %+v, want two", rows)
	}
}

func checkCallBody(head string, passed, clean bool) map[string]any {
	exit := 0
	if !passed {
		exit = 1
	}
	return map[string]any{"name": "", "command": "go test ./...", "exit_status": exit, "passed": passed,
		"started_at": time.Now().UTC().Format(time.RFC3339Nano), "duration_ms": 1200, "output": "ok",
		"head_commit": head, "clean": clean}
}

func (w *stagesWorld) check(t *testing.T, executionID string, body any) {
	t.Helper()
	if rec := w.post(t, executionID, "checks", body); rec.Code/100 != 2 {
		t.Fatalf("checks %v: %d %s, want 2xx", body, rec.Code, rec.Body)
	}
}

func TestNoCheckPassedIsFalseOnlyWithAPassedCleanCheckOfTheRunAtTheHeadCommit(t *testing.T) {
	const other = "0123456789abcdef0123456789abcdef01234567"
	cases := []struct {
		name          string
		check         func(head string) map[string]any // nil: no check
		noCheckPassed bool
	}{
		{"no check", nil, true},
		{"a passed clean check at the head", func(h string) map[string]any { return checkCallBody(h, true, true) }, false},
		{"a passed check that is not clean", func(h string) map[string]any { return checkCallBody(h, true, false) }, true},
		{"a passed clean check at another commit", func(string) map[string]any { return checkCallBody(other, true, true) },
			true},
		{"a failed clean check at the head", func(h string) map[string]any { return checkCallBody(h, false, true) }, true},
		{"a passed check with no stamp", func(string) map[string]any { return checkCallBody("", true, false) }, true},
	}
	var runIDs []string
	for i := range cases {
		runIDs = append(runIDs, fmt.Sprintf("r-%d", i))
	}
	runIDs = append(runIDs, "r-other")
	w := newStagesWorld(t, runIDs...)
	s := w.d.store
	for i, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			runID := runIDs[i]
			head := w.push(t, runID)
			if c.check != nil {
				w.check(t, "e-"+runID, c.check(head))
			}
			w.pr(t, "e-"+runID, prCallBody("Build it", head))
			rows := gotWouldRefuseRows(t, s, runID)
			if len(rows) != 1 || rows[0].noCheckPassed != c.noCheckPassed || rows[0].head != head {
				t.Errorf("would-refuse rows %+v, want one at %s with no_check_passed %v", rows, head, c.noCheckPassed)
			}
			if prs := w.prsOf(runID); len(prs) != 1 {
				t.Errorf("the forge has the PRs %+v, want one", prs)
			}
		})
	}
	t.Run("a passed clean check of another Run at the head", func(t *testing.T) {
		head := w.push(t, "r-other")
		w.check(t, "e-r-0", checkCallBody(head, true, true))
		w.pr(t, "e-r-other", prCallBody("Build it", head))
		rows := gotWouldRefuseRows(t, s, "r-other")
		if len(rows) != 1 || !rows[0].noCheckPassed {
			t.Errorf("would-refuse rows %+v, want one with no_check_passed true", rows)
		}
	})
}

func TestAPassedCleanCheckOfAnEarlierExecutionOfTheRunCountsAtPR(t *testing.T) {
	w := newStagesWorld(t, "r-1")
	s := w.d.store
	head := w.push(t, "r-1")
	w.check(t, "e-r-1", checkCallBody(head, true, true))
	if _, err := s.db.Exec(`UPDATE executions SET state = ? WHERE id = 'e-r-1'`,
		dispatcherapi.ExecutionEnded); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE runs SET state = ? WHERE id = 'r-1'`, dispatcherapi.StateQueued); err != nil {
		t.Fatal(err)
	}
	startStagesExecution(t, s, "r-1", "e-2", time.Now().UTC())
	w.pr(t, "e-2", prCallBody("Build it", head))
	rows := gotWouldRefuseRows(t, s, "r-1")
	if len(rows) != 1 || rows[0].executionID != "e-2" || rows[0].noCheckPassed {
		t.Errorf("would-refuse rows %+v, want one of e-2 with no_check_passed false", rows)
	}
}

func TestAPRCallWithNoHeadCommitOrARefusedBodyWritesNoWouldRefuseRow(t *testing.T) {
	w := newStagesWorld(t, "r-1")
	s := w.d.store
	head := w.push(t, "r-1")
	putBuildTicket(t, s, "r-1", "T1", "build", 0)
	if rec := w.post(t, "e-r-1", "pr", prCallBody("Build\nit", head)); rec.Code != http.StatusBadRequest {
		t.Errorf("a pr with a title of two lines: %d %s, want 400", rec.Code, rec.Body)
	}
	if rows := gotWouldRefuseRows(t, s, "r-1"); len(rows) != 0 {
		t.Errorf("a refused pr wrote the would-refuse rows %+v", rows)
	}
	w.pr(t, "e-r-1", prCallBody("Build it", ""))
	if prs := w.prsOf("r-1"); len(prs) != 1 {
		t.Errorf("the forge has the PRs %+v, want one", prs)
	}
	if rows := gotWouldRefuseRows(t, s, "r-1"); len(rows) != 0 {
		t.Errorf("a pr with no head commit wrote the would-refuse rows %+v", rows)
	}
}

func TestTheChecksCallKeepsEachCheckWithItsStamp(t *testing.T) {
	w := newStagesWorld(t, "r-1")
	s := w.d.store
	head := strings.Repeat("ab", 20)
	w.check(t, "e-r-1", map[string]any{"name": "test", "command": "go test ./...", "exit_status": 0, "passed": true,
		"started_at": time.Now().UTC().Format(time.RFC3339Nano), "duration_ms": 1200, "output": "ok",
		"head_commit": head, "clean": true})
	w.check(t, "e-r-1", map[string]any{"command": "make lint", "exit_status": 2, "passed": false,
		"started_at": time.Now().UTC().Format(time.RFC3339Nano), "duration_ms": 30})
	type checkRow struct {
		runID, executionID, name, command, head string
		exit                                    int
		passed, clean                           bool
		duration                                int64
	}
	rows, err := s.db.Query(`SELECT run_id, execution_id, name, command, head_commit, exit_status, passed, clean,
		duration_ms FROM run_checks ORDER BY seq`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []checkRow
	for rows.Next() {
		var r checkRow
		if err := rows.Scan(&r.runID, &r.executionID, &r.name, &r.command, &r.head, &r.exit, &r.passed, &r.clean,
			&r.duration); err != nil {
			t.Fatal(err)
		}
		got = append(got, r)
	}
	want := []checkRow{
		{"r-1", "e-r-1", "test", "go test ./...", head, 0, true, true, 1200},
		{"r-1", "e-r-1", "", "make lint", "", 2, false, false, 30},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("run_checks has %+v, want %+v", got, want)
	}
}

func TestTheChecksCallRefusesACheckOverTheLimitsAndRecordsNothing(t *testing.T) {
	w := newStagesWorld(t, "r-1")
	s := w.d.store
	with := func(key string, value any) map[string]any {
		body := checkCallBody(strings.Repeat("a", 40), true, true)
		body[key] = value
		return body
	}
	for name, body := range map[string]map[string]any{
		"a command over MaxCheckText":         with("command", strings.Repeat("c", dispatcherapi.MaxCheckText+1)),
		"a name over MaxCheckText":            with("name", strings.Repeat("n", dispatcherapi.MaxCheckText+1)),
		"a head commit of 39 hex digits":      with("head_commit", strings.Repeat("a", 39)),
		"a head commit of 65 hex digits":      with("head_commit", strings.Repeat("a", 65)),
		"a head commit with capitals":         with("head_commit", strings.Repeat("A", 40)),
		"a head commit that is not hex":       with("head_commit", strings.Repeat("g", 40)),
		"a head commit that is a branch name": with("head_commit", "main"),
	} {
		if rec := w.post(t, "e-r-1", "checks", body); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: %d %s, want 400", name, rec.Code, rec.Body)
		}
	}
	if n := count(t, s, `SELECT count(*) FROM run_checks`); n != 0 {
		t.Errorf("the refused checks made %d rows", n)
	}
	for name, body := range map[string]map[string]any{
		"a command of 4096 bytes":        with("command", strings.Repeat("c", 4096)),
		"no head commit":                 with("head_commit", ""),
		"a head commit of 64 hex digits": with("head_commit", strings.Repeat("0f", 32)),
	} {
		if rec := w.post(t, "e-r-1", "checks", body); rec.Code/100 != 2 {
			t.Errorf("%s: %d %s, want 2xx", name, rec.Code, rec.Body)
		}
	}
	if n := count(t, s, `SELECT count(*) FROM run_checks`); n != 3 {
		t.Errorf("the accepted checks made %d rows, want 3", n)
	}
}

func TestTheTicketCallRefusesInputOverTheLimitsAndRecordsNothing(t *testing.T) {
	w := newStagesWorld(t, "r-1")
	s := w.d.store
	commits := func(n int) []string {
		var out []string
		for i := range n {
			out = append(out, fmt.Sprintf("%07x", 0xabc0000+i))
		}
		return out
	}
	commands := func(n int) []string {
		var out []string
		for i := range n {
			out = append(out, fmt.Sprintf("go test ./p%d/", i))
		}
		return out
	}
	add := func(id string, fields map[string]any) map[string]any {
		body := map[string]any{"ticket": id, "event": "add"}
		for k, v := range fields {
			body[k] = v
		}
		return body
	}
	refused := map[string]map[string]any{
		"no ticket id":                 add("", nil),
		"an id that starts with -":     add("-T1", nil),
		"an id that starts with .":     add(".T1", nil),
		"an id with a space":           add("T 1", nil),
		"an id with a slash":           add("T1/a", nil),
		"an id that is not ASCII":      add("Tö", nil),
		"an id of 65 characters":       add("T"+strings.Repeat("a", 64), nil),
		"a title of two lines":         add("T1", map[string]any{"title": "a\nb"}),
		"a title of 201 characters":    add("T1", map[string]any{"title": strings.Repeat("é", 201)}),
		"a title that is not UTF-8":    add("T1", map[string]any{"title": "a\xffb"}),
		"a commit of 6 hex digits":     add("T1", map[string]any{"contract_commits": []string{"abcdef"}}),
		"a commit of 65 hex digits":    add("T1", map[string]any{"contract_commits": []string{strings.Repeat("a", 65)}}),
		"a commit with capitals":       add("T1", map[string]any{"contract_commits": []string{"ABCDEF0"}}),
		"a commit that is not hex":     add("T1", map[string]any{"contract_commits": []string{"abcdefg"}}),
		"21 contract commits":          add("T1", map[string]any{"contract_commits": commits(21)}),
		"a test command with a NUL":    add("T1", map[string]any{"test_commands": []string{"go test\x00 ./..."}}),
		"a test command over 4096":     add("T1", map[string]any{"test_commands": []string{strings.Repeat("x", 4097)}}),
		"a test command not UTF-8":     add("T1", map[string]any{"test_commands": []string{"go test \xff"}}),
		"21 test commands":             add("T1", map[string]any{"test_commands": commands(21)}),
		"a body that is not an object": nil,
	}
	for name, body := range refused {
		var rec *httptest.ResponseRecorder
		if body == nil {
			rec = w.post(t, "e-r-1", "ticket", `["T1", "add"]`)
		} else {
			rec = w.post(t, "e-r-1", "ticket", body)
		}
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: %d %s, want 400", name, rec.Code, rec.Body)
		}
	}
	if n := count(t, s, `SELECT count(*) FROM stage_changes`); n != 0 {
		t.Errorf("the refused calls appended %d rows", n)
	}
	if n := count(t, s, `SELECT count(*) FROM build_tickets`); n != 0 {
		t.Errorf("the refused calls made %d tickets", n)
	}

	accepted := map[string]map[string]any{
		"an id of 64 characters":    add("T"+strings.Repeat("a", 63), nil),
		"an id with . _ and -":      add("T1.a_b-c", nil),
		"a title of 200 characters": add("T2", map[string]any{"title": strings.Repeat("é", 200)}),
		"commits of 7 and 64 hex": add("T3", map[string]any{
			"contract_commits": []string{"abcdef0", strings.Repeat("0a", 32)}}),
		"a test command of 4096": add("T4", map[string]any{"test_commands": []string{strings.Repeat("x", 4096)}}),
		"20 commits and commands": add("T5", map[string]any{
			"contract_commits": commits(20), "test_commands": commands(20)}),
	}
	for name, body := range accepted {
		if got := w.call(t, "e-r-1", "ticket", body); !got.Applied {
			t.Errorf("%s: %+v, want applied", name, got)
		}
	}
	before := count(t, s, `SELECT count(*) FROM stage_changes`)
	for name, fields := range map[string]map[string]any{
		"a 21st contract commit": {"contract_commits": []string{"fedcba9"}},
		"a 21st test command":    {"test_commands": []string{"go test ./p20/"}},
	} {
		body := map[string]any{"ticket": "T5", "event": "contract"}
		for k, v := range fields {
			body[k] = v
		}
		if rec := w.post(t, "e-r-1", "ticket", body); rec.Code != http.StatusBadRequest {
			t.Errorf("%s on a ticket with 20: %d %s, want 400", name, rec.Code, rec.Body)
		}
	}
	if n := count(t, s, `SELECT count(*) FROM stage_changes`); n != before {
		t.Errorf("the refused calls appended %d rows", n-before)
	}
}

func TestAnAddIsNotAppliedWhenTheRunHas50BuildTickets(t *testing.T) {
	w := newStagesWorld(t, "r-1")
	s := w.d.store
	for i := range 50 {
		if got := w.ticket(t, "e-r-1", fmt.Sprintf("T%d", i+1), "add"); !got.Applied {
			t.Fatalf("add T%d: %+v, want applied", i+1, got)
		}
	}
	got := w.ticket(t, "e-r-1", "T51", "add")
	if got.Applied || got.Change.Reason == "" {
		t.Errorf("the 51st add: %+v, want not applied with a reason", got)
	}
	rows := gotTicketRows(t, s, "r-1", "T51")
	if len(rows) != 1 || rows[0].applied || rows[0].reason == "" {
		t.Errorf("the rows of T51 are %+v, want one not applied with a reason", rows)
	}
	if n := count(t, s, `SELECT count(*) FROM build_tickets WHERE run_id = 'r-1'`); n != 50 {
		t.Errorf("the Run has %d tickets, want 50", n)
	}
}

// stagesReply is the JSON of Stages.
type stagesReply struct {
	Stage   string        `json:"stage"`
	Tickets []ticketReply `json:"tickets"`
}

func TestTheFlagsApplyWithAnAppliedEventAndTheStagesCallGivesEachTicket(t *testing.T) {
	w := newStagesWorld(t, "r-1")
	stages := func() stagesReply {
		t.Helper()
		rec := w.post(t, "e-r-1", "stages", "{}")
		var got stagesReply
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &got) != nil {
			t.Fatalf("stages: %d %s, want 200 with Stages", rec.Code, rec.Body)
		}
		return got
	}
	w.stage(t, "e-r-1", "design")
	w.call(t, "e-r-1", "ticket", map[string]any{"ticket": "T1", "event": "add", "title": "Dispatcher",
		"contract_commits": []string{"abc1234"}, "test_commands": []string{"go test ./a/"}})
	w.call(t, "e-r-1", "ticket", map[string]any{"ticket": "T2", "event": "add", "title": "CLI"})
	got := w.call(t, "e-r-1", "ticket", map[string]any{"ticket": "T1", "event": "contract", "title": "Dispatcher API",
		"contract_commits": []string{"abc1234", "def5678"}, "test_commands": []string{"go test ./a/", "go test ./b/"}})
	want := ticketReply{ID: "T1", Title: "Dispatcher API", Stage: "contract",
		ContractCommits: []string{"abc1234", "def5678"}, TestCommands: []string{"go test ./a/", "go test ./b/"}}
	if got.Ticket == nil || !reflect.DeepEqual(*got.Ticket, want) {
		t.Errorf("the answer's ticket is %+v, want %+v", got.Ticket, want)
	}
	if got := w.call(t, "e-r-1", "ticket", map[string]any{"ticket": "T1", "event": "guard", "title": "Wrong",
		"contract_commits": []string{"9999999"}, "test_commands": []string{"false"}}); got.Applied {
		t.Errorf("guard in contract: %+v, want not applied", got)
	}
	all := stages()
	if all.Stage != "design" || len(all.Tickets) != 2 {
		t.Fatalf("stages: %+v, want the Run stage design and two tickets", all)
	}
	if !reflect.DeepEqual(all.Tickets[0], want) {
		t.Errorf("T1 is %+v, want %+v (a not-applied event changes no flag)", all.Tickets[0], want)
	}
	if t2 := all.Tickets[1]; t2.ID != "T2" || t2.Title != "CLI" || t2.Stage != "contract" {
		t.Errorf("the second ticket is %+v, want T2 CLI in contract", t2)
	}
}

func TestTheStageCallsOfADevEnvironmentAreRefused(t *testing.T) {
	w := newEnvironmentWorld(t)
	if rec := w.call(t, "/executions/e1/task", map[string]string{}); rec.Code != http.StatusOK {
		t.Fatalf("the task call: %d %s", rec.Code, rec.Body)
	}
	for call, body := range map[string]any{
		"stage":  map[string]any{"stage": "build"},
		"ticket": map[string]any{"ticket": "T1", "event": "add"},
		"stages": map[string]any{},
		"checks": checkCallBody("", true, true),
	} {
		if rec := w.call(t, "/executions/e1/"+call, body); rec.Code != http.StatusConflict {
			t.Errorf("POST /executions/e1/%s of a dev environment: %d %s, want 409", call, rec.Code, rec.Body)
		}
	}
	for _, table := range []string{"stage_changes", "build_tickets", "run_checks"} {
		if n := count(t, w.d.store, `SELECT count(*) FROM `+table); n != 0 {
			t.Errorf("the refused calls made %d rows in %s", n, table)
		}
	}
}

func TestTheBuildTicketsStepKeepsEachRunAndGivesItNoRunStage(t *testing.T) {
	db, path, _ := databaseBefore(t, "CREATE TABLE build_tickets")
	if _, err := db.Exec(`INSERT INTO runs (id, organization_id, organization_slug, project, project_id, prompt,
		state, started_by_id, started_by_name, created_at, kind, base_branch, repository, pr_id, pr_url)
		VALUES ('r-old', '7', 'example', 'shop', '42', 'Fix the cart', ?, ?, ?, 1, 'task', 'main',
		'bitbucket.org/example/shop', 12, 'https://example.com/pr/12')`, dispatcherapi.StateRunning, ana.id,
		ana.name); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO executions (id, run_id, state, dispatched_at, started_at)
		VALUES ('x-old', 'r-old', ?, 1, 1)`, dispatcherapi.ExecutionRunning); err != nil {
		t.Fatal(err)
	}
	before := gotRunColumns(t, db, "r-old")
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	key, _ := base64.StdEncoding.DecodeString(testEncryptionKey)
	s, err := openStore(path, key)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.close() })
	after := gotRunColumns(t, s.db, "r-old")
	for column, value := range before {
		if !reflect.DeepEqual(after[column], value) {
			t.Errorf("the step changed runs.%s from %v to %v", column, value, after[column])
		}
	}
	if stage, ok := after["stage"]; !ok || stage != "" {
		t.Errorf("after the step, runs.stage is %v (%v), want ''", stage, ok)
	}
	for _, table := range []string{"build_tickets", "stage_changes", "run_checks", "would_refuse"} {
		if n := count(t, s, `SELECT count(*) FROM `+table); n != 0 {
			t.Errorf("after the step, %s has %d rows, want none", table, n)
		}
	}
}

func gotRunColumns(t *testing.T, db *sql.DB, runID string) map[string]any {
	t.Helper()
	rows, err := db.Query(`SELECT * FROM runs WHERE id = ?`, runID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	columns, err := rows.Columns()
	if err != nil {
		t.Fatal(err)
	}
	if !rows.Next() {
		t.Fatalf("no Run %s", runID)
	}
	values := make([]any, len(columns))
	pointers := make([]any, len(columns))
	for i := range values {
		pointers[i] = &values[i]
	}
	if err := rows.Scan(pointers...); err != nil {
		t.Fatal(err)
	}
	out := map[string]any{}
	for i, c := range columns {
		if b, ok := values[i].([]byte); ok {
			values[i] = string(b)
		}
		out[c] = values[i]
	}
	return out
}

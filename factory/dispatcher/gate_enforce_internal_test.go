package dispatcher

import (
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/solidtrace/cli/dispatcherapi"
)

// refusedRow is the JSON of a would-refuse row with the field that says if
// the gate refused the call. A nil Refused is a row without that field.
type refusedRow struct {
	gateRow
	Refused *bool `json:"refused"`
}

func (w *stagesWorld) refusedRows(t *testing.T, runID string) []refusedRow {
	t.Helper()
	var run struct {
		WouldRefuse []refusedRow `json:"would_refuse"`
	}
	if err := json.Unmarshal(w.get(t, "/runs/"+runID), &run); err != nil {
		t.Fatal(err)
	}
	return run.WouldRefuse
}

// wantLastRow checks the newest of n rows of the Run.
func (w *stagesWorld) wantLastRow(t *testing.T, runID string, n int, refused bool, items ...string) refusedRow {
	t.Helper()
	rows := w.refusedRows(t, runID)
	if len(rows) != n {
		t.Fatalf("%s has the rows %+v, want %d", runID, rows, n)
	}
	row := rows[n-1]
	if row.Refused == nil {
		t.Fatalf("the row of %s does not say if the gate refused the call: %+v", runID, row)
	}
	if *row.Refused != refused || !slices.Equal(row.items(), items) || row.Refuses != (len(items) > 0) {
		t.Fatalf("the row of %s has refused %v, refuses %v and the items %v; want refused %v and the items %v", runID,
			*row.Refused, row.Refuses, row.items(), refused, items)
	}
	return row
}

// setPRGate saves the Project's mode as an Admin does.
func (w *stagesWorld) setPRGate(t *testing.T, mode string) {
	t.Helper()
	body := `{"repository": "bitbucket.org/example/shop", "base_branch": "main", "connection": "bitbucket", "pr_gate": "` +
		mode + `"}`
	req := httptest.NewRequest(http.MethodPut, dispatcherapi.Path+"/projects/shop/settings", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+stagesAdminToken)
	rec := httptest.NewRecorder()
	w.d.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("save the PR gate %s: %d %s, want 200", mode, rec.Code, rec.Body)
	}
}

func (w *stagesWorld) wantPRs(t *testing.T, runID string, n int) {
	t.Helper()
	if prs := w.prsOf(runID); len(prs) != n {
		t.Fatalf("the forge has the PRs %+v of %s, want %d", prs, runID, n)
	}
}

// refusedPR makes a pr call that the gate must refuse, and gives its text.
func (w *stagesWorld) refusedPR(t *testing.T, runID string, body map[string]any) string {
	t.Helper()
	rec := w.post(t, "e-"+runID, "pr", body)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("pr %v: %d %s, want 422", body, rec.Code, rec.Body)
	}
	w.wantPRs(t, runID, 0)
	return problemText(t, rec)
}

func problemText(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var problem struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &problem); err != nil {
		t.Fatalf("the answer %s is not a problem: %v", rec.Body, err)
	}
	return problem.Error
}

const gateRefusal = "the PR gate of the Project shop refused this call, so no PR opened. The branch is pushed. " +
	"Do each repair, then run the same solidtrace pr call again."

// gateCase is one missing item, alone. missing gives the pr call that
// misses it. repair does what the item's repair says, and gives the call
// again.
type gateCase struct {
	item, detail, repairText string
	missing, repair          func(t *testing.T, w *stagesWorld, runID, head string) map[string]any
}

func gateCases() []gateCase {
	facts := func(change func(head string) map[string]any) func(*testing.T, *stagesWorld, string, string) map[string]any {
		return func(t *testing.T, w *stagesWorld, runID, head string) map[string]any {
			w.check(t, "e-"+runID, checkCallBody(head, true, true))
			return gatePRBody(head, change(head))
		}
	}
	ready := func(_ *testing.T, _ *stagesWorld, _, head string) map[string]any {
		return gatePRBody(head, gateFacts(head, 1))
	}
	return []gateCase{
		{item: "no_head", detail: "head commit", repairText: "bake the agent VM image",
			missing: func(t *testing.T, w *stagesWorld, runID, head string) map[string]any {
				w.check(t, "e-"+runID, checkCallBody(head, true, true))
				return gatePRBody("", gateFacts(head, 1))
			}, repair: ready},
		{item: "no_record", detail: "no Review record", repairText: "solidtrace review record start",
			missing: facts(func(string) map[string]any { return nil }), repair: ready},
		{item: "no_review", detail: "no review run", repairText: "solidtrace:code-review",
			missing: facts(func(head string) map[string]any { return gateFacts(head, 0) }), repair: ready},
		{item: "record_commit", detail: gateOtherCommit, repairText: "--record DIR",
			missing: facts(func(string) map[string]any { return gateFacts(gateOtherCommit, 1) }), repair: ready},
		{item: "undecided", detail: "1.F1 (No cap)", repairText: "solidtrace review block",
			missing: facts(func(head string) map[string]any {
				return gateFacts(head, 1, map[string]any{"id": "1.F1", "title": "No cap"})
			}), repair: ready},
		{item: "no_check", detail: "no clean check passed", repairText: "solidtrace check COMMAND",
			missing: ready,
			repair: func(t *testing.T, w *stagesWorld, runID, head string) map[string]any {
				w.check(t, "e-"+runID, checkCallBody(head, true, true))
				return gatePRBody(head, gateFacts(head, 1))
			}},
		{item: "open_tickets", detail: "T3 (contract)", repairText: "solidtrace ticket ID EVENT",
			missing: func(t *testing.T, w *stagesWorld, runID, head string) map[string]any {
				w.check(t, "e-"+runID, checkCallBody(head, true, true))
				w.ticket(t, "e-"+runID, "T3", "add")
				return gatePRBody(head, gateFacts(head, 1))
			},
			repair: func(t *testing.T, w *stagesWorld, runID, head string) map[string]any {
				w.ticket(t, "e-"+runID, "T3", "drop")
				return gatePRBody(head, gateFacts(head, 1))
			}},
	}
}

func gateRunIDs(cases []gateCase) []string {
	var ids []string
	for _, c := range cases {
		ids = append(ids, "r-"+strings.ReplaceAll(c.item, "_", "-"))
	}
	return ids
}

func TestPRGateEnforceRefusesTheFirstPRForEachMissingItemAndOpensItAfterTheRepair(t *testing.T) {
	cases := gateCases()
	runIDs := gateRunIDs(cases)
	w := newStagesWorld(t, runIDs...)
	w.setPRGate(t, "enforce")
	for i, c := range cases {
		t.Run(c.item, func(t *testing.T) {
			runID := runIDs[i]
			head := w.push(t, runID)
			w.stage(t, "e-"+runID, "build")
			body := c.missing(t, w, runID, head)

			text := w.refusedPR(t, runID, body)

			row := w.wantLastRow(t, runID, 1, true, c.item)
			if sent, _ := body["head_commit"].(string); row.HeadCommit != sent {
				t.Errorf("the row is at %q, want %q", row.HeadCommit, sent)
			}
			lines := strings.Split(strings.TrimSpace(text), "\n")
			want := "- " + c.item + ": " + row.Missing[0].Text + ". Repair: " + row.Missing[0].Repair
			if len(lines) != 2 || lines[0] != gateRefusal || strings.TrimSuffix(lines[1], ".") != strings.TrimSuffix(want, ".") {
				t.Errorf("the refusal is\n%s\nwant\n%s\n%s", text, gateRefusal, want)
			}
			if !strings.Contains(row.Missing[0].Text, c.detail) || !strings.Contains(row.Missing[0].Repair, c.repairText) {
				t.Errorf("the item is %+v, want the detail %q and the repair %q", row.Missing[0], c.detail, c.repairText)
			}
			if got := gotRunStage(t, w.d.store, runID); got != "build" {
				t.Errorf("after the refused pr, the Run stage is %q, want build", got)
			}

			w.pr(t, "e-"+runID, c.repair(t, w, runID, head))

			w.wantPRs(t, runID, 1)
			w.wantLastRow(t, runID, 2, false)
			if got := gotRunStage(t, w.d.store, runID); got != "pr" {
				t.Errorf("after the PR opened, the Run stage is %q, want pr", got)
			}
		})
	}
}

func TestPRGateRefusalHasOneLineForEachMissingItemInOrder(t *testing.T) {
	w := newStagesWorld(t, "r-head", "r-none")
	w.setPRGate(t, "enforce")
	itemsOf := func(text string) []string {
		var items []string
		for _, line := range strings.Split(text, "\n") {
			if rest, ok := strings.CutPrefix(line, "- "); ok {
				item, _, _ := strings.Cut(rest, ":")
				items = append(items, item)
			}
		}
		return items
	}

	head := w.push(t, "r-head")
	w.ticket(t, "e-r-head", "T1", "add")
	text := w.refusedPR(t, "r-head", gatePRBody(head, gateFacts(gateOtherCommit, 0, map[string]any{"id": "1.F1", "title": "No cap"})))
	want := []string{"no_review", "record_commit", "undecided", "no_check", "open_tickets"}
	if got := itemsOf(text); !slices.Equal(got, want) {
		t.Errorf("the refusal has the items %v, want %v:\n%s", got, want, text)
	}
	w.wantLastRow(t, "r-head", 1, true, want...)

	w.push(t, "r-none")
	text = w.refusedPR(t, "r-none", gatePRBody("", nil))
	want = []string{"no_head", "no_record"}
	if got := itemsOf(text); !slices.Equal(got, want) {
		t.Errorf("with no head commit, the refusal has the items %v, want %v:\n%s", got, want, text)
	}
	w.wantLastRow(t, "r-none", 1, true, want...)
}

func TestPRGateEnforceNeverRefusesARunThatHasAPR(t *testing.T) {
	cases := gateCases()
	runIDs := gateRunIDs(cases)
	w := newStagesWorld(t, runIDs...)
	for i, c := range cases {
		t.Run(c.item, func(t *testing.T) {
			runID := runIDs[i]
			w.setPRGate(t, "record")
			head := w.push(t, runID)
			w.pr(t, "e-"+runID, gatePRBody(head, nil))
			w.wantPRs(t, runID, 1)
			w.setPRGate(t, "enforce")

			body := c.missing(t, w, runID, head)
			body["title"] = "Build it again"
			w.pr(t, "e-"+runID, body)

			if prs := w.prsOf(runID); len(prs) != 1 || prs[0].Title != "Build it again" {
				t.Errorf("the forge has the PRs %+v, want one with the new title", prs)
			}
			if c.item == "no_head" { // Only a refused call writes a row with no head commit.
				if rows := w.refusedRows(t, runID); len(rows) != 1 {
					t.Errorf("the rows are %+v, want only the one of the first call", rows)
				}
				return
			}
			w.wantLastRow(t, runID, 2, false, c.item)
		})
	}
}

func TestPRGateOneUndecidedFindingIsRefusedWithEnforceAndOpensWithRecord(t *testing.T) {
	w := newStagesWorld(t, "r-enforce", "r-record")
	call := func(runID string) map[string]any {
		head := w.push(t, runID)
		w.check(t, "e-"+runID, checkCallBody(head, true, true))
		return gatePRBody(head, gateFacts(head, 1, map[string]any{"id": "1.F1", "title": "No cap"}))
	}

	body := call("r-record") // record is the default.
	w.pr(t, "e-r-record", body)
	w.wantPRs(t, "r-record", 1)
	if row := w.wantLastRow(t, "r-record", 1, false, "undecided"); !strings.Contains(row.Missing[0].Text, "1.F1 (No cap)") {
		t.Errorf("the row does not name the finding: %+v", row)
	}

	w.setPRGate(t, "enforce")
	body = call("r-enforce")
	if text := w.refusedPR(t, "r-enforce", body); !strings.Contains(text, "1.F1 (No cap)") {
		t.Errorf("the refusal does not name the finding: %s", text)
	}
	decided := maps.Clone(body)
	decided["review"] = gateFacts(body["head_commit"].(string), 1)
	w.pr(t, "e-r-enforce", decided)
	w.wantPRs(t, "r-enforce", 1)
}

func TestPRGateARunWithNoTicketsNoReviewAndNoCheckIsRefusedWithEnforceAndOpensWithRecord(t *testing.T) {
	w := newStagesWorld(t, "r-enforce", "r-record", "r-old-wrapper")

	w.pr(t, "e-r-record", gatePRBody(w.push(t, "r-record"), nil))
	w.wantPRs(t, "r-record", 1)
	w.wantLastRow(t, "r-record", 1, false, "no_record", "no_check")

	w.push(t, "r-old-wrapper")
	w.pr(t, "e-r-old-wrapper", map[string]any{"title": "Build it", "description": "Built"})
	w.wantPRs(t, "r-old-wrapper", 1)
	if rows := w.refusedRows(t, "r-old-wrapper"); len(rows) != 0 {
		t.Errorf("with record, a call with no head commit wrote the rows %+v, want none", rows)
	}

	w.setPRGate(t, "enforce")
	w.refusedPR(t, "r-enforce", gatePRBody(w.push(t, "r-enforce"), nil))
	w.wantLastRow(t, "r-enforce", 1, true, "no_record", "no_check")
}

func TestPRGateTheModeAtTheTimeOfThePRCallApplies(t *testing.T) {
	w := newStagesWorld(t, "r-1", "r-2")
	w.setPRGate(t, "enforce")
	body := gatePRBody(w.push(t, "r-1"), nil)
	w.refusedPR(t, "r-1", body)
	w.setPRGate(t, "record")
	w.pr(t, "e-r-1", body)
	w.wantPRs(t, "r-1", 1)

	body = gatePRBody(w.push(t, "r-2"), nil)
	w.f.FailNext(http.StatusServiceUnavailable, "Bitbucket is down for maintenance")
	if rec := w.post(t, "e-r-2", "pr", body); rec.Code != http.StatusBadGateway {
		t.Fatalf("with record, a pr that the forge refuses: %d %s, want 502", rec.Code, rec.Body)
	}
	w.setPRGate(t, "enforce")
	w.refusedPR(t, "r-2", body)
}

func TestPRGateThatCannotReadItsFactsOpensNoPRWithEnforceAndOpensItWithRecord(t *testing.T) {
	w := newStagesWorld(t, "r-has-pr", "r-enforce", "r-record")
	s := w.d.store
	rename := func(from, to string) {
		t.Helper()
		if _, err := s.db.Exec(`ALTER TABLE ` + from + ` RENAME TO ` + to); err != nil {
			t.Fatal(err)
		}
	}
	ready := func(runID string) map[string]any {
		head := w.push(t, runID)
		w.check(t, "e-"+runID, checkCallBody(head, true, true))
		w.stage(t, "e-"+runID, "build")
		return gatePRBody(head, gateFacts(head, 1))
	}
	hasPR, enforce, record := ready("r-has-pr"), ready("r-enforce"), ready("r-record")
	w.pr(t, "e-r-has-pr", hasPR)

	rename("would_refuse", "would_refuse_gone")
	w.pr(t, "e-r-record", record)
	w.wantPRs(t, "r-record", 1)
	if got := gotRunStage(t, s, "r-record"); got != "pr" {
		t.Errorf("the PR opened with no row, and the Run stage is %q, want pr", got)
	}

	w.setPRGate(t, "enforce")
	rec := w.post(t, "e-r-enforce", "pr", enforce)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("a pr whose facts the gate cannot read: %d %s, want 503", rec.Code, rec.Body)
	}
	text := problemText(t, rec)
	if !strings.HasPrefix(text, "the PR gate could not read its facts (") ||
		!strings.HasSuffix(text, "), so no PR opened. Run the same solidtrace pr call again.") {
		t.Errorf("the 503 says %q", text)
	}
	w.wantPRs(t, "r-enforce", 0)
	if got := gotRunStage(t, s, "r-enforce"); got != "build" {
		t.Errorf("after the 503, the Run stage is %q, want build", got)
	}
	w.pr(t, "e-r-has-pr", hasPR)

	rename("would_refuse_gone", "would_refuse")
	w.pr(t, "e-r-enforce", enforce)
	w.wantPRs(t, "r-enforce", 1)
}

func TestPRGateTheRunStageMovesToPROnlyWhenAPRIsOpen(t *testing.T) {
	w := newStagesWorld(t, "r-1")
	s := w.d.store
	w.stage(t, "e-r-1", "build")
	body := gatePRBody(w.push(t, "r-1"), nil)
	const down = "Bitbucket is down for maintenance"
	wantStage := func(after, want string) {
		t.Helper()
		if got := gotRunStage(t, s, "r-1"); got != want {
			t.Errorf("after %s, the Run stage is %q, want %s", after, got, want)
		}
	}

	w.f.FailNext(http.StatusServiceUnavailable, down)
	if rec := w.post(t, "e-r-1", "pr", body); rec.Code != http.StatusBadGateway {
		t.Fatalf("a pr that the forge refuses: %d %s, want 502", rec.Code, rec.Body)
	}
	wantStage("a forge error", "build")
	w.wantPRs(t, "r-1", 0)

	w.pr(t, "e-r-1", body)
	wantStage("the PR opened", "pr")
	rows := gotStageRows(t, s, "r-1")
	want := gotStageRow{event: "pr", from: "build", to: "pr", applied: true, actorKind: "agent", actorID: "e-r-1"}
	if len(rows) != 2 || rows[1] != want {
		t.Errorf("the stage rows are %+v, want the stage call, then %+v", rows, want)
	}

	// The Run already has a PR, so the update does not have to succeed.
	putRunStage(t, s, "r-1", "build")
	w.f.FailNext(http.StatusServiceUnavailable, down)
	if rec := w.post(t, "e-r-1", "pr", body); rec.Code != http.StatusBadGateway {
		t.Fatalf("an update that the forge refuses: %d %s, want 502", rec.Code, rec.Body)
	}
	wantStage("a pr call of a Run with a PR", "pr")
}

func TestPRGateARefusalWithNoHeadCommitKeepsTheHeadCommitOfTheBoard(t *testing.T) {
	w := newStagesWorld(t, "r-1")
	w.setPRGate(t, "enforce")
	head := w.push(t, "r-1")
	w.check(t, "e-r-1", checkCallBody(head, true, true))

	w.refusedPR(t, "r-1", gatePRBody("", gateFacts(head, 1)))

	if _, run := w.readRun(t, "r-1"); run.HeadCommit != head {
		t.Errorf("the board's head_commit is %q, want the one of the check, %s", run.HeadCommit, head)
	}
}

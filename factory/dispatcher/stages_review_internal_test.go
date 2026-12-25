package dispatcher

import (
	"net/http"
	"testing"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
)

func TestAPRCallOfARunWithNoConnectedForgeWritesItsRowsBeforeTheForgeRefuses(t *testing.T) {
	w := newStagesWorld(t, "r-1")
	s := w.d.store
	head := w.push(t, "r-1")
	putBuildTicket(t, s, "r-1", "T1", "build", 0)
	w.stage(t, "e-r-1", "build")
	if _, err := s.db.Exec(`UPDATE factory_settings SET connection_id = NULL`); err != nil {
		t.Fatal(err)
	}
	if rec := w.post(t, "e-r-1", "pr", prCallBody("Build it", head)); rec.Code != http.StatusConflict {
		t.Fatalf("a pr of a Project with no connected forge: %d %s, want 409", rec.Code, rec.Body)
	}
	if got := gotRunStage(t, s, "r-1"); got != dispatcherapi.RunStageBuild {
		t.Errorf("after the refused pr, the Run stage is %q, want build: no PR is open", got)
	}
	rows := gotWouldRefuseRows(t, s, "r-1")
	if len(rows) != 1 || rows[0].head != head || len(rows[0].open) != 1 || !rows[0].noCheckPassed {
		t.Errorf("would-refuse rows %+v, want one at %s with the open ticket T1", rows, head)
	}
	if prs := w.prsOf("r-1"); len(prs) != 0 {
		t.Errorf("the forge has the PRs %+v, want none", prs)
	}
}

func TestRule2MovesARunInFinalReviewToPR(t *testing.T) {
	w := newStagesWorld(t, "r-1")
	s := w.d.store
	w.push(t, "r-1")
	putBuildTicket(t, s, "r-1", "T1", "done", 0)
	putRunStage(t, s, "r-1", dispatcherapi.RunStageFinalReview)
	w.pr(t, "e-r-1", prCallBody("Build it", ""))
	if got := gotRunStage(t, s, "r-1"); got != dispatcherapi.RunStagePR {
		t.Errorf("after pr, the Run stage is %q, want pr", got)
	}
	rows := gotStageRows(t, s, "r-1")
	want := gotStageRow{event: "pr", from: "final_review", to: "pr", applied: true, actorKind: "agent", actorID: "e-r-1"}
	if len(rows) != 1 || rows[0] != want {
		t.Errorf("the rows are %+v, want only %+v", rows, want)
	}
}

func TestAFirstPRWithNoTitleIsRefusedWithNoRowAndKeepsTheRunStage(t *testing.T) {
	w := newStagesWorld(t, "r-1")
	s := w.d.store
	head := w.push(t, "r-1")
	w.stage(t, "e-r-1", "build")
	before := len(gotStageRows(t, s, "r-1"))
	body := map[string]any{"description": "Build it", "head_commit": head}
	if rec := w.post(t, "e-r-1", "pr", body); rec.Code != http.StatusBadRequest {
		t.Fatalf("a first pr with no title: %d %s, want 400", rec.Code, rec.Body)
	}
	if rows := gotWouldRefuseRows(t, s, "r-1"); len(rows) != 0 {
		t.Errorf("the refused pr wrote the would-refuse rows %+v", rows)
	}
	if got := gotRunStage(t, s, "r-1"); got != dispatcherapi.RunStageBuild {
		t.Errorf("after the refused pr, the Run stage is %q, want build", got)
	}
	if n := len(gotStageRows(t, s, "r-1")); n != before {
		t.Errorf("the refused pr made %d stage rows, want none", n-before)
	}
	if prs := w.prsOf("r-1"); len(prs) != 0 {
		t.Errorf("the forge has the PRs %+v, want none", prs)
	}
}

func TestAPRCallStillOpensThePRWhenTheWouldRefuseWriteFails(t *testing.T) {
	w := newStagesWorld(t, "r-1")
	s := w.d.store
	head := w.push(t, "r-1")
	if _, err := s.db.Exec(`ALTER TABLE would_refuse RENAME TO would_refuse_gone`); err != nil {
		t.Fatal(err)
	}
	w.pr(t, "e-r-1", prCallBody("Build it", head))
	if prs := w.prsOf("r-1"); len(prs) != 1 {
		t.Errorf("the forge has the PRs %+v, want one", prs)
	}
}

func TestTheStageTicketAndChecksCallsOfAnExecutionThatIsNotRunningAreRefusedAndRecordNothing(t *testing.T) {
	w := newStagesWorld(t, "r-1")
	s := w.d.store
	startStagesRun(t, s, "r-2", time.Now().UTC())
	for executionID, state := range map[string]string{"e-r-1": dispatcherapi.ExecutionEnded,
		"e-r-2": dispatcherapi.ExecutionDispatched} {
		if _, err := s.db.Exec(`UPDATE executions SET state = ? WHERE id = ?`, state, executionID); err != nil {
			t.Fatal(err)
		}
	}
	for _, executionID := range []string{"e-r-1", "e-r-2"} {
		for call, body := range map[string]any{
			"stage":  map[string]any{"stage": "build"},
			"ticket": map[string]any{"ticket": "T1", "event": "add"},
			"checks": checkCallBody("", true, true),
		} {
			if rec := w.post(t, executionID, call, body); rec.Code != http.StatusConflict {
				t.Errorf("POST %s of %s: %d %s, want 409", call, executionID, rec.Code, rec.Body)
			}
		}
	}
	for _, table := range []string{"stage_changes", "build_tickets", "run_checks"} {
		if n := count(t, s, `SELECT count(*) FROM `+table); n != 0 {
			t.Errorf("the refused calls made %d rows in %s", n, table)
		}
	}
}

func TestRule1MovesARunInDesignWithOnlyDroppedTicketsToFinalReviewAtAStageCallToBuild(t *testing.T) {
	w := newStagesWorld(t, "r-1")
	s := w.d.store
	w.stage(t, "e-r-1", "design")
	w.ticket(t, "e-r-1", "T1", "add")
	if got := w.ticket(t, "e-r-1", "T1", "drop"); got.Stage != "design" {
		t.Fatalf("a drop in design gave the Run stage %q, want design", got.Stage)
	}
	if rows := gotRuleRows(t, s, "r-1"); len(rows) != 0 {
		t.Fatalf("a Run in design got the rule rows %+v", rows)
	}
	got := w.stage(t, "e-r-1", "build")
	if !got.Applied || got.Stage != "final_review" {
		t.Errorf("stage build: applied %v, Run stage %q; want applied and final_review", got.Applied, got.Stage)
	}
	rows := gotRuleRows(t, s, "r-1")
	want := gotStageRow{event: "rule", from: "build", to: "final_review", applied: true, actorKind: "dispatcher"}
	if len(rows) != 1 || rows[0] != want {
		t.Errorf("the rule rows are %+v, want only %+v", rows, want)
	}
}

func TestAPRCallWithAHeadCommitThatIsNotACommitIsRefusedAndRecordsNothing(t *testing.T) {
	w := newStagesWorld(t, "r-1")
	s := w.d.store
	w.push(t, "r-1")
	w.stage(t, "e-r-1", "build")
	before := len(gotStageRows(t, s, "r-1"))
	if rec := w.post(t, "e-r-1", "pr", prCallBody("Build it", "main")); rec.Code != http.StatusBadRequest {
		t.Fatalf("a pr with the head commit main: %d %s, want 400", rec.Code, rec.Body)
	}
	if rows := gotWouldRefuseRows(t, s, "r-1"); len(rows) != 0 {
		t.Errorf("the refused pr wrote the would-refuse rows %+v", rows)
	}
	if got := gotRunStage(t, s, "r-1"); got != dispatcherapi.RunStageBuild {
		t.Errorf("after the refused pr, the Run stage is %q, want build", got)
	}
	if n := len(gotStageRows(t, s, "r-1")); n != before {
		t.Errorf("the refused pr made %d stage rows, want none", n-before)
	}
	if prs := w.prsOf("r-1"); len(prs) != 0 {
		t.Errorf("the forge has the PRs %+v, want none", prs)
	}
}

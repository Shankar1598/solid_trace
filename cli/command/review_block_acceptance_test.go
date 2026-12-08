package command_test

import (
	"strings"
	"testing"
)

const (
	validDecisionBlock = `{"version": 3, "decisions": [
 {"id": "D1", "by": "agent", "about": null, "decision": "One table for all report preferences",
  "why": "the person asked for later report settings", "alternatives": ["a column on the users table"]},
 {"id": "D2", "by": "person", "about": "ACME-12 AC4", "decision": "The picker moves to ACME-13",
  "why": "it needs a design", "alternatives": [], "follow_up": true, "supersedes": "D1"}]}`
	// validAcceptanceRun has a criterion of each status.
	validAcceptanceRun = `{"version": 3, "run": 4, "skill": "acceptance", "trigger": "open-pr", "stage": "final", "step": "ACME-12",
 "base": "` + hashA + `", "head": "` + hashB + `",
 "reviewers": [{"name": "acceptance", "model": "sonnet", "effort": "high"}], "verifier": null,
 "ticket": {"tracker": "linear", "id": "ACME-12", "url": "https://linear.app/acme/issue/ACME-12", "title": "Saved columns per user",
            "project": {"name": "Reports", "url": "https://linear.app/acme/project/reports"}},
 "criteria": [
  {"id": "AC1", "text": "A save on one device shows on another device.", "status": "proved",
   "test": "test/entry_test.rb: last save wins", "live": "device A then device B: B shows", "artifacts": ["http://localhost:3000/acme/artifacts/1"]},
  {"id": "AC2", "text": "An empty list saves.", "status": "not_proved", "finding": "F5"},
  {"id": "AC3", "text": "The indexer reads it.", "status": "not_checked", "why": "no live stack for the indexer"},
  {"id": "AC4", "text": "A picker sets it.", "status": "moved", "decision": "D2"}],
 "findings": [
  {"id": "F5", "reviewer": "acceptance", "kind": "hard", "severity": "high", "category": "spec", "file": "app/x.rb", "line": 10,
   "title": "AC2 fails", "scenario": "s", "events": [{"type": "found"}, {"type": "triage", "decision": "fix"}]}],
 "confirmations": [], "dropped": []}`
)

func criterion(b map[string]any, i int) map[string]any {
	return b["criteria"].([]any)[i].(map[string]any)
}

func decision(b map[string]any, i int) map[string]any {
	return b["decisions"].([]any)[i].(map[string]any)
}

func TestReviewBlockTakesADecisionBlockAndAnAcceptanceRun(t *testing.T) {
	repo := blockRepository(t)
	for name, block := range map[string]string{"a decision block": validDecisionBlock, "an acceptance run": validAcceptanceRun} {
		code, out, stderr := runBlockCommand(t, repo, block)

		if code != 0 || stderr != "" || !strings.HasPrefix(out, "```solidtrace-findings\n{\"version\":3,") {
			t.Errorf("%s: exit %d\n%s%s", name, code, out, stderr)
		}
	}
	// An acceptance run's head and base are checked as those of any run.
	block := strings.Replace(validAcceptanceRun, hashB, "main", 1)
	if code, _, stderr := runBlockCommand(t, repo, block); code != 1 || !strings.Contains(stderr, `head: "main" is not the full hash of a commit`) {
		t.Errorf("a head of main: exit %d\n%s", code, stderr)
	}
}

func TestReviewBlockNamesEachProblemOfADecisionBlockAndAnAcceptanceRun(t *testing.T) {
	cases := []struct {
		name  string
		block string
		spoil func(b map[string]any)
		want  string
	}{
		{"a decision block of version 2", validDecisionBlock, func(b map[string]any) { b["version"] = 2 }, "version: a decision block is version 3"},
		{"no decisions", validDecisionBlock, func(b map[string]any) { b["decisions"] = []any{} }, "decisions: is empty"},
		{"a decision block with a field of a run", validDecisionBlock, func(b map[string]any) { b["findings"] = []any{} },
			`the block: the field "findings" is not known`},
		{"a decision id that is not D<n>", validDecisionBlock, func(b map[string]any) { decision(b, 0)["id"] = "PD1" },
			`decisions[0].id: "PD1" is not of the form D<n>`},
		{"a decision id twice", validDecisionBlock, func(b map[string]any) { decision(b, 1)["id"] = "D1"; decision(b, 1)["supersedes"] = nil },
			"decisions[1].id: D1 is in the block more than once"},
		{"a decision by a bot", validDecisionBlock, func(b map[string]any) { decision(b, 0)["by"] = "bot" },
			`decisions[0].by: "bot" is not one of agent, person`},
		{"a decision with no why", validDecisionBlock, func(b map[string]any) { delete(decision(b, 0), "why") }, `decisions[0]: no "why"`},
		{"an empty decision", validDecisionBlock, func(b map[string]any) { decision(b, 0)["decision"] = "" }, "decisions[0].decision: is empty"},
		{"no alternatives", validDecisionBlock, func(b map[string]any) { delete(decision(b, 0), "alternatives") }, `decisions[0]: no "alternatives"`},
		{"a follow_up that is text", validDecisionBlock, func(b map[string]any) { decision(b, 1)["follow_up"] = "yes" },
			"decisions[1].follow_up: is not true or false"},
		{"a supersedes that is not a D id", validDecisionBlock, func(b map[string]any) { decision(b, 1)["supersedes"] = "F1" },
			`decisions[1].supersedes: "F1" is not of the form D<n>`},
		{"a supersedes of itself", validDecisionBlock, func(b map[string]any) { decision(b, 1)["supersedes"] = "D2" },
			`decisions[1].supersedes: "D2" is not a decision before "D2"`},
		{"an acceptance run with no criteria field", validAcceptanceRun, func(b map[string]any) { delete(b, "criteria") }, `the block: no "criteria"`},
		{"an acceptance run with no criteria", validAcceptanceRun, func(b map[string]any) { b["criteria"] = []any{} },
			"criteria: is empty: an acceptance run gives the result of each acceptance criterion of its ticket"},
		{"a code-review block with a ticket", validRunBlock, func(b map[string]any) { b["ticket"] = map[string]any{} },
			`the block: the field "ticket" is not known`},
		{"an acceptance run of version 2", validAcceptanceRun, func(b map[string]any) { b["version"] = 2 }, "version: an acceptance run is version 3"},
		{"an acceptance run with no reviewer", validAcceptanceRun, func(b map[string]any) { b["reviewers"] = []any{} },
			"reviewers: an acceptance run has one reviewer, named acceptance"},
		{"an acceptance run with another reviewer", validAcceptanceRun, func(b map[string]any) {
			b["reviewers"].([]any)[0].(map[string]any)["name"] = "bugs-and-spec"
		}, "reviewers: an acceptance run has one reviewer, named acceptance"},
		{"an acceptance run with a verifier", validAcceptanceRun, func(b map[string]any) {
			b["verifier"] = map[string]any{"model": "opus", "effort": "high"}
		}, "verifier: is not null: an acceptance run has no verifier"},
		{"an acceptance run that is skipped", validAcceptanceRun, func(b map[string]any) { b["skipped"] = "person" },
			`the block: the field "skipped" is not known`},
		{"a ticket with no title", validAcceptanceRun, func(b map[string]any) { delete(b["ticket"].(map[string]any), "title") },
			`ticket: no "title"`},
		{"a ticket link that is http", validAcceptanceRun, func(b map[string]any) {
			b["ticket"].(map[string]any)["url"] = "http://linear.app/acme/issue/ACME-12"
		}, `ticket.url: "http://linear.app/acme/issue/ACME-12" is not an https link`},
		{"a ticket link that is a path", validAcceptanceRun, func(b map[string]any) { b["ticket"].(map[string]any)["url"] = "ACME-12" },
			`ticket.url: "ACME-12" is not an https link`},
		{"a project link that is http", validAcceptanceRun, func(b map[string]any) {
			b["ticket"].(map[string]any)["project"].(map[string]any)["url"] = "http://linear.app/acme/project/reports"
		}, `ticket.project.url: "http://linear.app/acme/project/reports" is not an https link`},
		{"a project with no link field", validAcceptanceRun, func(b map[string]any) {
			delete(b["ticket"].(map[string]any)["project"].(map[string]any), "url")
		}, `ticket.project: no "url"`},
		{"a step that is not the ticket", validAcceptanceRun, func(b map[string]any) { b["step"] = "ACME-13" },
			`step: "ACME-13" is not the ticket's id "ACME-12"`},
		{"a criterion id that is not AC<n>", validAcceptanceRun, func(b map[string]any) { criterion(b, 0)["id"] = "1" },
			`criteria[0].id: "1" is not of the form AC<n>`},
		{"a criterion id twice", validAcceptanceRun, func(b map[string]any) { criterion(b, 1)["id"] = "AC1" },
			"criteria[1].id: AC1 is in the block more than once"},
		{"an unknown status", validAcceptanceRun, func(b map[string]any) { criterion(b, 0)["status"] = "done" },
			`criteria[0].status: "done" is not one of proved, not_proved, not_checked, moved`},
		{"a proved criterion with no check", validAcceptanceRun, func(b map[string]any) {
			delete(criterion(b, 0), "test")
			delete(criterion(b, 0), "live")
		}, "criteria[0].status: is proved, with no test and no live: name the check that proved it"},
		{"a proved criterion with an empty test", validAcceptanceRun, func(b map[string]any) { criterion(b, 0)["test"] = "" },
			"criteria[0].test: is empty"},
		{"an Artifact that is not a link", validAcceptanceRun, func(b map[string]any) { criterion(b, 0)["artifacts"] = []any{"shot.png"} },
			`criteria[0].artifacts[0]: "shot.png" is not an http or https link`},
		{"a proved criterion with a finding", validAcceptanceRun, func(b map[string]any) { criterion(b, 0)["finding"] = "F5" },
			`criteria[0]: the field "finding" is not known`},
		{"a not_proved criterion with no finding", validAcceptanceRun, func(b map[string]any) { delete(criterion(b, 1), "finding") },
			`criteria[1]: no "finding"`},
		{"a not_proved criterion whose finding is not in the block", validAcceptanceRun, func(b map[string]any) { criterion(b, 1)["finding"] = "F6" },
			`criteria[1].finding: "F6" is not a finding of this block`},
		{"a not_checked criterion with no why", validAcceptanceRun, func(b map[string]any) { delete(criterion(b, 2), "why") },
			`criteria[2]: no "why"`},
		{"a moved criterion with a finding id", validAcceptanceRun, func(b map[string]any) { criterion(b, 3)["decision"] = "F5" },
			`criteria[3].decision: "F5" is not of the form D<n>`},
		{"an acceptance finding of another reviewer", validAcceptanceRun, func(b map[string]any) { blockFinding(b, 0)["reviewer"] = "bugs-and-spec" },
			`findings[0].reviewer: "bugs-and-spec" is not acceptance`},
		{"an acceptance finding that is disputed", validAcceptanceRun, func(b map[string]any) {
			blockEvent(b, 0, 1)["decision"] = "dispute"
			blockEvent(b, 0, 1)["why"] = "w"
		}, `findings[0].events[1].decision: "dispute" is not one of fix, ask`},
		{"an acceptance finding that is deferred", validAcceptanceRun, func(b map[string]any) {
			blockEvent(b, 0, 1)["decision"] = "defer"
			blockEvent(b, 0, 1)["why"] = "w"
		}, `findings[0].events[1].decision: "defer" is not one of fix, ask`},
	}
	dir := tempDir(t)
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			code, out, stderr := runBlockCommand(t, dir, spoilBlock(t, c.block, c.spoil))

			if code != 1 || out != "" {
				t.Errorf("exit %d, want 1\nstdout: %s", code, out)
			}
			if !strings.Contains(stderr, "solidtrace review block: "+c.want) {
				t.Fatalf("stderr:\n%s\nwant %q", stderr, c.want)
			}
		})
	}
}

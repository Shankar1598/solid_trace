package command_test

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// acceptanceBlock is a findings event of s1 with an acceptance run of
// ACME-12 and its findings.
func acceptanceBlock(uuid string, run int, title, criteria string, findings ...string) string {
	return fmt.Sprintf(`{"session": "s1", "uuid": %q, "kind": "findings", "findings": {"version": 3, "run": %d, "skill": "acceptance",
 "trigger": "open-pr", "stage": "final", "step": "ACME-12", "base": %q, "head": %q,
 "reviewers": [{"name": "acceptance", "model": "sonnet", "effort": "high"}], "verifier": null,
 "ticket": {"tracker": "linear", "id": "ACME-12", "url": "https://linear.app/acme/issue/ACME-12", "title": %q,
            "project": {"name": "Reports", "url": "https://linear.app/acme/project/reports"}},
 "criteria": [%s], "findings": [%s], "confirmations": [], "dropped": []}}`, uuid, run, hashA, hashB, title, criteria, strings.Join(findings, ", "))
}

func acceptanceFinding(id, decision string) string {
	why := ""
	if decision != "fix" {
		why = `, "why": "only the person can decide"`
	}
	return fmt.Sprintf(`{"id": %q, "reviewer": "acceptance", "kind": "hard", "severity": "high", "category": "spec", "file": "app/x.rb", "line": 10,
 "title": "AC2 fails", "scenario": "s", "events": [{"type": "found"}, {"type": "triage", "decision": %q%s}]}`, id, decision, why)
}

func decisionsBlock(uuid, decisions string) string {
	return fmt.Sprintf(`{"session": "s1", "uuid": %q, "kind": "findings", "findings": {"version": 3, "decisions": [%s]}}`, uuid, decisions)
}

const (
	decisionD1 = `{"id": "D1", "by": "agent", "about": null, "decision": "One table", "why": "later settings", "alternatives": ["a column"]}`
	decisionD2 = `{"id": "D2", "by": "person", "about": "ACME-12 AC4", "decision": "The picker moves to ACME-13", "why": "it needs a design",
 "alternatives": [], "follow_up": true}`
	criteriaRun1 = `{"id": "AC1", "text": "A save shows on another device.", "status": "proved", "test": "entry_test: last save wins"},
 {"id": "AC2", "text": "An empty list saves", "status": "not_proved", "finding": "F1"},
 {"id": "AC3", "text": "The indexer reads it.", "status": "not_checked", "why": "no live stack"},
 {"id": "AC4", "text": "A picker sets it.", "status": "moved", "decision": "D2"}`
	criteriaRun2 = `{"id": "AC1", "text": "A save shows on another device.", "status": "proved", "test": "entry_test: last save wins"},
 {"id": "AC2", "text": "An empty list saves.", "status": "proved", "test": "entry_test: empty list", "artifacts": ["https://console.example.com/acme/artifacts/1"]},
 {"id": "AC3", "text": "The indexer reads it.", "status": "not_checked", "why": "no live stack"},
 {"id": "AC4", "text": "A picker sets it.", "status": "moved", "decision": "D2"}`
)

// acceptanceDigest has the build's decisions, an acceptance run where AC2
// is not proved, the commit that fixes its finding, and a second run where
// AC2 is proved. D3 changes D1.
var acceptanceDigest = recDigest(
	decisionsBlock("u-d1", decisionD1+", "+decisionD2),
	acceptanceBlock("u-a1", 1, "Saved columns", criteriaRun1, acceptanceFinding("F1", "fix")),
	recCommit("u-c1", "run 1: F1"),
	decisionsBlock("u-d2", `{"id": "D3", "by": "agent", "decision": "Two tables", "why": "the person asked", "alternatives": [], "supersedes": "D1"}`),
	acceptanceBlock("u-a2", 2, "Saved columns per user", criteriaRun2),
)

func recordCriterion(t *testing.T, record map[string]any, id string) map[string]any {
	t.Helper()
	for _, c := range record["acceptance"].([]any) {
		if c := c.(map[string]any); c["id"] == id {
			return c
		}
	}
	t.Fatalf("no criterion %s in %v", id, record["acceptance"])
	return nil
}

func asJSON(t *testing.T, v any) string {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestReviewRecordKeepsTheTicketsTheAcceptanceCriteriaAndTheDecisions(t *testing.T) {
	record, _ := recordAndCheck(t, acceptanceDigest)

	if got, want := asJSON(t, record["tickets"]), `[{"id":"ACME-12","project":{"name":"Reports","url":"https://linear.app/acme/project/reports"},`+
		`"title":"Saved columns per user","tracker":"linear","url":"https://linear.app/acme/issue/ACME-12"}]`; got != want {
		t.Errorf("tickets: %s\nwant %s", got, want)
	}
	if n := len(record["acceptance"].([]any)); n != 4 {
		t.Errorf("%d criteria, want 4", n)
	}
	ac2 := recordCriterion(t, record, "AC2")
	if got, want := asJSON(t, ac2), `{"artifacts":["https://console.example.com/acme/artifacts/1"],"decision":null,`+
		`"earlier":[{"evidence":["u-a1"],"finding":"1.F1","run":1,"status":"not_proved","text":"An empty list saves"}],`+
		`"evidence":["u-a2"],"finding":null,"id":"AC2","live":null,"run":2,"status":"proved","test":"entry_test: empty list",`+
		`"text":"An empty list saves.","ticket":"ACME-12","why":null}`; got != want {
		t.Errorf("AC2: %s\nwant %s", got, want)
	}
	if f := recordFinding(t, record, "1.F1"); f["outcome"] != "fixed" {
		t.Errorf("1.F1: %v", f["outcome"])
	}
	// AC1's text did not change, so its earlier result has no text.
	if got := asJSON(t, recordCriterion(t, record, "AC1")["earlier"]); got != `[{"evidence":["u-a1"],"run":1,"status":"proved"}]` {
		t.Errorf("AC1 earlier: %s", got)
	}
	if got := recordCriterion(t, record, "AC4")["decision"]; got != "D2" {
		t.Errorf("AC4 decision: %v", got)
	}
	var steps []string
	for _, d := range record["decisions"].([]any) {
		d := d.(map[string]any)
		steps = append(steps, fmt.Sprintf("%s/%s/%s/%v/%v/%v", d["id"], d["block_id"], d["by"], d["supersedes"], d["follow_up"], d["evidence"]))
	}
	want := []string{"D1/D1/agent/<nil>/false/[u-d1]", "D2/D2/person/<nil>/true/[u-d1]", "D3/D3/agent/D1/false/[u-d2]"}
	if !reflect.DeepEqual(steps, want) {
		t.Errorf("decisions: %v\nwant %v", steps, want)
	}
}

func TestReviewCheckPassesANotProvedCriterionThatThePersonMustDecide(t *testing.T) {
	recordAndCheck(t, recDigest(
		decisionsBlock("u-d1", decisionD1+", "+decisionD2),
		acceptanceBlock("u-a1", 1, "Saved columns", criteriaRun1, acceptanceFinding("F1", "ask")),
	))
}

func TestReviewCheckAndReviewFinalRefuseACriterionOrADecisionThatTheRecordDoesNotHold(t *testing.T) {
	cases := []struct {
		name   string
		digest string
		spoil  func(record map[string]any)
		want   string
	}{
		{"a not proved criterion after its fix", recDigest(
			decisionsBlock("u-d1", decisionD1+", "+decisionD2),
			acceptanceBlock("u-a1", 1, "Saved columns", criteriaRun1, acceptanceFinding("F1", "fix")),
			recCommit("u-c1", "run 1: F1"),
		), nil, "AC2 of ACME-12 is not proved: check it again after the fix"},
		{"a not proved criterion with a fix decision and no fix", recDigest(
			decisionsBlock("u-d1", decisionD1+", "+decisionD2),
			acceptanceBlock("u-a1", 1, "Saved columns", criteriaRun1, acceptanceFinding("F1", "fix")),
		), nil, "AC2 of ACME-12 is not proved: check it again after the fix"},
		{"a not proved criterion whose finding the person ignored", recDigest(
			decisionsBlock("u-d1", decisionD1+", "+decisionD2),
			acceptanceBlock("u-a1", 1, "Saved columns", criteriaRun1, acceptanceFinding("F1", "ask")),
		), func(r map[string]any) { findingAt(r, 0)["outcome"] = "ignored_by_person" },
			"AC2 of ACME-12 is not proved, and its finding 1.F1 is not open with the decision ask"},
		{"a moved criterion whose decision is not in the record", recDigest(
			acceptanceBlock("u-a1", 1, "Saved columns", strings.Replace(criteriaRun2, `"decision": "D2"`, `"decision": "D9"`, 1)),
		), nil, "AC4 of ACME-12 is moved, and its decision is not in the record"},
		{"a supersedes of a decision that the transcript did not make", recDigest(
			decisionsBlock("u-d1", `{"id": "D2", "by": "agent", "decision": "d", "why": "w", "alternatives": [], "supersedes": "D1"}`),
		), nil, "the decision D2 of the block u-d1 supersedes D1, which is not an earlier decision of the record"},
		{"a supersedes in the record of a later decision", acceptanceDigest, func(r map[string]any) {
			r["decisions"].([]any)[0].(map[string]any)["supersedes"] = "D3"
		}, "the decision D1 supersedes D3, which is not an earlier decision of the record"},
		{"a decision of a block that the record does not have", acceptanceDigest, func(r map[string]any) {
			r["decisions"] = r["decisions"].([]any)[1:]
		}, "the decision D1 of the block u-d1 is not in the record"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			code, record, stderr := runRecord(t, "--digest", writeText(t, "digest.json", c.digest), "--notes", writeText(t, "notes.json", storyNotes))
			if code != 0 {
				t.Fatalf("review record: exit %d\n%s", code, stderr)
			}
			if c.spoil != nil {
				c.spoil(record)
			}

			code, out, _ := runCheck(t, decodeJSON(t, c.digest), record)

			if code != 1 || !slices.Contains(out.Problems, c.want) {
				t.Errorf("review check: exit %d, problems %v\nwant %q", code, out.Problems, c.want)
			}
			if strings.Contains(c.want, " of the block ") {
				return // review final has no digest
			}
			projects, _ := finalProjects(t)
			if code, _, stderr := runFinal(t, projects, asJSON(t, record)); code != 1 || !strings.Contains(stderr, c.want) {
				t.Errorf("review final: exit %d\n%s", code, stderr)
			}
		})
	}
}

// personDecisionDigest has a message of the person after the build's
// first decisions.
var personDecisionDigest = recDigest(
	decisionsBlock("u-d1", decisionD1+", "+decisionD2),
	`{"session": "s1", "uuid": "u-person", "kind": "person", "text": "Use the second design, with one row for each user."}`,
	acceptanceBlock("u-a2", 1, "Saved columns per user", criteriaRun2),
)

func personDecisionNotes(decision string) string {
	return `{"story": {"started_from": "x", "changes": ["c"], "reviews": ["r"], "after_review": [], "sessions": ["s"]},
 "decisions": [` + decision + `]}`
}

const personDecision = `{"id": "PD1", "by": "person", "about": "ACME-12", "decision": "One row for each user", "why": "the person chose the second design",
 "alternatives": ["one row for each device"], "follow_up": false, "supersedes": "D1", "source": "record", "evidence": ["u-person"]}`

func TestReviewRecordAddsTheDecisionsOfThePersonThatTheNotesFound(t *testing.T) {
	code, record, stderr := runRecord(t, "--digest", writeText(t, "digest.json", personDecisionDigest),
		"--notes", writeText(t, "notes.json", personDecisionNotes(personDecision)))
	if code != 0 {
		t.Fatalf("exit %d\n%s", code, stderr)
	}

	var ids []string
	for _, d := range record["decisions"].([]any) {
		ids = append(ids, d.(map[string]any)["id"].(string))
	}
	if !reflect.DeepEqual(ids, []string{"D1", "D2", "PD1"}) {
		t.Errorf("decisions: %v", ids)
	}
	if got, want := asJSON(t, record["decisions"].([]any)[2]), `{"about":"ACME-12","alternatives":["one row for each device"],"block_id":null,`+
		`"by":"person","decision":"One row for each user","evidence":["u-person"],"follow_up":false,"id":"PD1","session":"s1",`+
		`"source":"record","supersedes":"D1","why":"the person chose the second design"}`; got != want {
		t.Errorf("PD1: %s\nwant %s", got, want)
	}
	if code, out, _ := runCheck(t, decodeJSON(t, personDecisionDigest), record); code != 0 {
		t.Errorf("review check: exit %d %v", code, out.Problems)
	}
}

func TestReviewRecordRefusesAPersonDecisionOfTheNotesThatIsNotOne(t *testing.T) {
	spoil := func(old, new string) string { return strings.Replace(personDecision, old, new, 1) }
	cases := []struct{ name, decision, want string }{
		{"an id of a block", spoil(`"PD1"`, `"D3"`), `decisions[0]: the id "D3" is not PD<n>`},
		{"a decision of the agent", spoil(`"by": "person"`, `"by": "agent"`), `decisions[0]: by is "agent", not person`},
		{"no why", spoil(`"why": "the person chose the second design"`, `"why": ""`), "decisions[0]: a decision needs its decision and its why"},
		{"a block source", spoil(`"source": "record"`, `"source": "block"`), `decisions[0]: the source is "block", not record`},
		{"evidence that is a block", spoil(`["u-person"]`, `["u-d1"]`), `decisions[0]: the evidence "u-d1" is not a person event of the digest`},
		{"no evidence", spoil(`["u-person"]`, `[]`), "decisions[0]: a decision needs evidence"},
		{"a supersedes that is not in the record", spoil(`"D1"`, `"D7"`), `decisions[0]: supersedes "D7", which is not a decision of the record`},
		{"a field that a decision does not have", spoil(`"by":`, `"session": "s1", "by":`), `decisions[0]: json: unknown field "session"`},
		{"the same id twice", personDecision + ", " + personDecision, "decisions[1]: the id PD1 is in the record already"},
	}
	digest := writeText(t, "digest.json", personDecisionDigest)
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			code, _, stderr := runRecord(t, "--digest", digest, "--notes", writeText(t, "notes.json", personDecisionNotes(c.decision)))
			if code != 1 || !strings.Contains(stderr, "solidtrace review record: "+c.want) {
				t.Fatalf("exit %d\nstderr: %s\nwant %q", code, stderr, c.want)
			}
		})
	}
}

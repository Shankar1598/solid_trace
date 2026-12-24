package review_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/solidtrace/cli/review"
)

const factsRecord = `{"round": 1,
 "story": {"changes": ["The list shows each name."]},
 "tickets": [{"id": "ACME-12", "url": "https://t.example/12", "title": "Secrets", "project": {"name": "Reports", "url": null}}],
 "acceptance": [
  {"ticket": "ACME-12", "id": "AC1", "text": "The list shows\n each name", "status": "proved", "test": "TestTheList", "artifacts": ["https://c.example/a/1"]},
  {"ticket": "ACME-12", "id": "AC2", "text": "A Member cannot set one", "status": "not_checked", "why": "no stack"}],
 "reviews": [{"run": 1, "skill": "code-review", "step": "one"}, {"run": 2, "skill": "security-review", "step": "security", "head": "abc"},
             {"run": 3, "skill": "deep-review", "step": null}],
 "findings": [
  {"id": "1.F1", "run": 1, "found_by": {"kind": "reviewer", "name": "bugs-and-spec"}, "category": "correctness", "title": "Fixed one", "outcome": "fixed"},
  {"id": "1.F2", "run": 1, "found_by": {"kind": "reviewer", "name": "code-quality"}, "category": "correctness", "title": "Trivial one", "outcome": "ignored_trivial"},
  {"id": "2.F3", "run": 2, "found_by": {"kind": "reviewer", "name": "security"}, "category": "data-loss", "severity": "high", "title": "The mask misses a form", "outcome": "open",
   "events": [{"type": "triage", "decision": "fix"}, {"type": "triage", "decision": "ask", "why": "the person decides"}]},
  {"id": "1.F4", "run": 1, "found_by": {"kind": "reviewer", "name": "bugs-and-spec"}, "category": "spec", "title": "Not in the spec", "outcome": "deferred"},
  {"id": "1.F5", "run": 1, "found_by": {"kind": "reviewer", "name": "bugs-and-spec"}, "category": "availability", "title": "A slow start", "outcome": "deferred"},
  {"id": "3.F6", "run": 3, "found_by": {"kind": "reviewer", "name": "adversary-1"}, "category": "design", "title": "No retry", "outcome": "disputed"},
  {"id": "P1", "run": null, "found_by": {"kind": "person"}, "category": null, "title": "It is slow", "outcome": "ignored_by_person"}],
 "confirmations": [{"id": "1.C1", "reviewer": "tests", "ask": "run the flow", "given": false}, {"id": "1.C2", "reviewer": "tests", "ask": "run the tests", "given": true},
  {"id": "1.C3", "reviewer": "tests", "ask": "run the lint", "given": null}],
 "decisions": [
  {"id": "D1", "by": "agent", "about": "ACME-12", "decision": "One row", "why": "simple", "alternatives": ["two rows"]},
  {"id": "D2", "by": "person", "decision": "Two rows", "why": "asked", "alternatives": [], "supersedes": "D1", "follow_up": true}]}`

func facts(t *testing.T, limit int) string {
	t.Helper()
	var r review.Record
	if err := json.Unmarshal([]byte(factsRecord), &r); err != nil {
		t.Fatal(err)
	}
	return review.PRFacts(r, limit)
}

func TestPRFactsGivesWhatAPRBodyIsWrittenFrom(t *testing.T) {
	const want = `Tickets:
- ACME-12 https://t.example/12 (project Reports): Secrets

Acceptance criteria:
- ACME-12 AC1 proved: The list shows each name; test: TestTheList; files: https://c.example/a/1
- ACME-12 AC2 not_checked: A Member cannot set one; why: no stack

Changes:
- The list shows each name.

Findings that are open, for the person:
- 2.F3 high Security (security-review security): The mask misses a form; why: the person decides

Deferred findings:
- 1.F4 Spec (code-review one): Not in the spec
- 1.F5 Bug (code-review one): A slow start

Disputed findings:
- 3.F6 Bug (deep-review): No retry

Findings that the person ignored:
- P1 Bug (person): It is slow

Confirmations not given:
- 1.C1 (tests): run the flow
- 1.C3 (tests): run the lint; the record does not say if it was given

Head of the last security review:
- abc

Counts:
- 3 review runs, 7 findings: 1 fixed, 1 open, 2 deferred, 1 disputed, 1 ignored by the person, 1 trivial

Decisions:
- D2 (person): Two rows [follow-up]; why: asked
`
	if got := facts(t, 10_000); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestPRFactsStopsTheDecisionsAtTheLimitAndSaysHowManyAreLeft(t *testing.T) {
	got := facts(t, 100)
	if strings.Contains(got, "D2") || !strings.HasSuffix(got, "- 1 more decisions, in decisions of the record\n") {
		t.Errorf("got:\n%s", got)
	}
}

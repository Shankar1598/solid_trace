package command_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/solidtrace/cli/review"
)

const bugsText = `bugs-and-spec:1 · app/routes.go:52 · hard · high · security · rule: REVIEW.md › Limits › Cap each route
   Title: No <cap> & no back-off
   Scenario: A client sends 10,000 requests.
bugs-and-spec:2 · app/otlp.go:9 · judgement · medium · correctness · rule: none
   Title: A nil span
   Scenario: An empty batch stops the worker.
`

func TestReviewFindingsPrintsTheFileOfAReviewer(t *testing.T) {
	paths := reviewerFiles(t, bugsFile, testsFile,
		`{"reviewer": "security", "findings": [], "confirmations": [], "dropped": [], "coverage": "Two entry points."}`)
	code, out, stderr := cli(t, append([]string{"review", "findings"}, paths...)...)

	want := bugsText + `Confirm: run the Go tests of ./handler
Dropped: A nil map: no input reaches it
Coverage: Read both hunks and their callers.
tests:1 · no file · hard · low · test-gap · rule: none
   Title: No test of an empty batch
   Scenario: A nil check that is removed leaves the tests green.
Confirm: run the browser tests
Confirm: run the lint
Coverage: Walked through each new test.
security: no findings
Coverage: Two entry points.
`
	if code != 0 || stderr != "" || out != want {
		t.Fatalf("exit %d: %s\n%s\nwant:\n%s", code, stderr, out, want)
	}

	code, out, stderr = cli(t, append([]string{"review", "findings", "--bugs"}, paths...)...)
	if want := bugsText + "tests: no bugs\nsecurity: no bugs\n"; code != 0 || out != want {
		t.Fatalf("--bugs: exit %d: %s\n%s\nwant:\n%s", code, stderr, out, want)
	}
}

func TestReviewFindingsPrintsTheFindingsToFixOfASavedBlock(t *testing.T) {
	finding := func(id, category, events string) string {
		return `{"id": "` + id + `", "reviewer": "deep-review", "kind": "hard", "severity": "high", "category": "` + category + `",
 "file": "a.go", "line": null, "title": "Title of ` + id + `", "scenario": "s", "events": [{"type": "found"}, ` + events + `]}`
	}
	const (
		fix      = `{"type": "triage", "decision": "fix"}`
		trivial  = `{"type": "triage", "decision": "trivial", "why": "w"}`
		refuted  = `{"type": "verify", "verdict": "REFUTED", "pushed_back": false, "why": "v"}`
		deferred = `{"type": "triage", "decision": "defer", "why": "w"}`
	)
	save := func(findings ...string) string {
		path := filepath.Join(t.TempDir(), "block.json")
		block := blockStart + `"findings": [` + strings.Join(findings, ",") + `], "confirmations": [], "dropped": []}`
		if code, _, stderr := runBlockCommand(t, blockRepository(t), block, "--save", path); code != 0 {
			t.Fatalf("exit %d: %s", code, stderr)
		}
		return path
	}
	text := func(id, category string) string {
		return id + " · a.go · deep-review · high · " + category + "\n   Title: Title of " + id + "\n   Scenario: s\n"
	}
	var bugs, bugsText string
	for i, category := range []string{"correctness", "spec", "security", "availability", "performance", "data-loss"} {
		id := "F1" + string(rune('0'+i))
		bugs, bugsText = bugs+finding(id, category, fix)+",", bugsText+text(id, category)
	}
	mixed := save(finding("F1", "design", fix), finding("F2", "spec", trivial), finding("F3", "correctness", trivial+","+refuted+","+fix),
		finding("F4", "security", fix+","+trivial), finding("F5", "test-gap", fix), finding("F6", "other", fix))
	none := save(finding("F1", "spec", deferred))
	for _, c := range []struct {
		name string
		args []string
		want string
	}{
		{"the last decision is fix", []string{mixed}, text("F1", "design") + text("F3", "correctness") + text("F5", "test-gap") + text("F6", "other") +
			"Trailer: Review-Findings: run 3: F1, F3, F5, F6\n"},
		{"only the bugs", []string{mixed, "--bugs"}, text("F3", "correctness")},
		{"each category of a bug", []string{"--bugs", save(strings.TrimSuffix(bugs, ","))}, bugsText},
		{"no finding to fix", []string{none}, "run 3: no findings to fix\n"},
		{"no bug to fix", []string{"--bugs", save(finding("F1", "design", fix))}, "run 3: no bugs to fix\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			code, out, stderr := cli(t, append([]string{"review", "findings"}, c.args...)...)

			if code != 0 || out != c.want {
				t.Fatalf("exit %d: %s\n%s\nwant:\n%s", code, stderr, out, c.want)
			}
		})
	}
	_, out, _ := cli(t, "review", "findings", mixed)
	_, trailer, _ := strings.Cut(out, "Trailer: Review-Findings:")
	if run, ids, err := review.ParseReviewFindings(trailer); err != nil || run != 3 || strings.Join(ids, " ") != "F1 F3 F5 F6" {
		t.Errorf("the trailer %q: run %d, %v, %v", trailer, run, ids, err)
	}
}

func TestReviewFindingsNamesEachProblemOfEachFileAndPrintsNoFindings(t *testing.T) {
	spoiled := spoilBlock(t, testsFile, func(f map[string]any) {
		blockFinding(f, 0)["kind"] = "soft"
		delete(f, "coverage")
	})
	paths := reviewerFiles(t, bugsFile, spoiled, `{"run": 1, "findings": []}`, "Findings: none")
	missing := filepath.Join(t.TempDir(), "none.json")

	code, out, stderr := cli(t, append([]string{"review", "findings", missing}, paths...)...)

	if code != 1 || out != "" {
		t.Errorf("exit %d\nstdout: %s", code, out)
	}
	for _, want := range []string{
		"solidtrace review findings: open " + missing + ": no such file or directory\n",
		"solidtrace review findings: " + paths[1] + `: the file: no "coverage"` + "\n",
		"solidtrace review findings: " + paths[1] + `: findings[0].kind: "soft" is not one of hard, judgement` + "\n",
		"solidtrace review findings: " + paths[2] + `: the block: no "version"` + "\n",
		"solidtrace review findings: " + paths[3] + ": not valid JSON: ",
	} {
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr:\n%s\nwant %q", stderr, want)
		}
	}
	if code, _, _ := cli(t, "review", "findings"); code != 2 {
		t.Errorf("no file: exit %d", code)
	}
}

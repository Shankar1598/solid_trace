package command_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/solidtrace/cli/command"
)

const (
	bugsFile = `{"reviewer": "bugs-and-spec",
 "findings": [
  {"kind": "hard", "severity": "high", "category": "security", "file": "app/routes.go", "line": 52,
   "title": "No <cap> & no back-off", "scenario": "A client sends 10,000 requests.", "rule": "REVIEW.md › Limits › Cap each route"},
  {"kind": "judgement", "severity": "medium", "category": "correctness", "file": "app/otlp.go", "line": 9,
   "title": "A nil span", "scenario": "An empty batch stops the worker.", "rule": null}],
 "confirmations": [{"ask": "run the Go tests of ./handler"}],
 "dropped": [{"title": "A nil map", "why": "no input reaches it"}],
 "coverage": "Read both hunks and their callers."}`
	testsFile = `{"reviewer": "tests",
 "findings": [
  {"kind": "hard", "severity": "low", "category": "test-gap", "file": null, "line": null,
   "title": "No test of an empty batch", "scenario": "A nil check that is removed leaves the tests green."}],
 "confirmations": [{"ask": "run the browser tests"}, {"ask": "run the lint"}],
 "dropped": [],
 "coverage": "Walked through each new test."}`
	blockStart = `{"version": 3, "run": 3, "skill": "code-review", "trigger": "agent", "stage": "step", "step": "otlp-03",
 "base": "` + hashA + `", "head": "` + hashB + `",
 "reviewers": [{"name": "bugs-and-spec", "model": "opus", "effort": "high"}, {"name": "tests", "model": "sonnet", "effort": "high"}],
 "verifier": {"model": "opus", "effort": "xhigh"},`
	decisionBlock = blockStart + `
 "findings": [
  {"id": "F7", "from": "bugs-and-spec:1", "decision": "fix"},
  {"id": "F8", "from": ["bugs-and-spec:2", "tests:1"], "decision": "trivial", "why": "No client sends an empty batch.", "severity": "low"}]}`
)

func reviewerFiles(t *testing.T, contents ...string) []string {
	t.Helper()
	dir := t.TempDir()
	var paths []string
	for i, c := range contents {
		path := filepath.Join(dir, fmt.Sprintf("%d.json", i+1))
		writeFile(t, path, c)
		paths = append(paths, path)
	}
	return paths
}

func TestReviewBlockWithTheReviewersFilesPrintsTheBlockTypedByHand(t *testing.T) {
	const (
		found1 = `"reviewer": "bugs-and-spec", "kind": "hard", "severity": "high", "category": "security", "file": "app/routes.go", "line": 52,
   "title": "No <cap> & no back-off", "scenario": "A client sends 10,000 requests."`
		found2 = `"reviewer": "bugs-and-spec", "kind": "judgement", "category": "correctness", "file": "app/otlp.go", "line": 9,
   "title": "A nil span", "scenario": "An empty batch stops the worker."`
		found3 = `"reviewer": "tests", "kind": "hard", "severity": "low", "category": "test-gap", "file": null, "line": null,
   "title": "No test of an empty batch", "scenario": "A nil check that is removed leaves the tests green."`
		events = `"events": [{"type": "refound"}, {"type": "triage", "decision": "dispute", "why": "w"},
   {"type": "verify", "verdict": "CONFIRMED", "pushed_back": true, "why": "v"}, {"type": "triage", "decision": "fix", "why": "x"}]`
		typed = `{"id": "F9", "reviewer": "lead", "kind": "hard", "severity": "low", "category": "design", "file": null, "line": null,
   "title": "t", "scenario": "s", "events": [{"type": "found"}, {"type": "triage", "decision": "fix"}]}`
		rest = `
 "confirmations": [{"id": "C1", "reviewer": "bugs-and-spec", "ask": "run the Go tests of ./handler"},
  {"id": "C2", "reviewer": "tests", "ask": "run the browser tests"}, {"id": "C3", "reviewer": "tests", "ask": "run the lint"}],
 "dropped": [{"reviewer": "bugs-and-spec", "title": "A nil map", "why": "no input reaches it"}]}`
	)
	cases := []struct{ name, given, want string }{
		{"decisions, a list of sources and a field that the block gives", decisionBlock, blockStart + `
 "findings": [
  {"id": "F7", ` + found1 + `, "events": [{"type": "found"}, {"type": "triage", "decision": "fix"}]},
  {"id": "F8", ` + found2 + `, "severity": "low", "also": ["tests"],
   "events": [{"type": "found"}, {"type": "triage", "decision": "trivial", "why": "No client sends an empty batch."}]}],` + rest},
		{"events, a list of one reviewer, and a finding with no source", blockStart + `
 "findings": [
  {"id": "F2", "from": "tests:1", ` + events + `},` + typed + `,
  {"id": "F7", "from": ["bugs-and-spec:2", "bugs-and-spec:1"], "decision": "fix", "why": "y"}]}`, blockStart + `
 "findings": [
  {"id": "F2", ` + found3 + `, ` + events + `},` + typed + `,
  {"id": "F7", ` + found2 + `, "severity": "medium", "events": [{"type": "found"}, {"type": "triage", "decision": "fix", "why": "y"}]}],` + rest},
		{"confirmations and dropped that the block gives", strings.TrimSuffix(decisionBlock, "}") + `,
 "confirmations": [{"id": "C4", "reviewer": "tests", "ask": "a"}], "dropped": []}`, blockStart + `
 "findings": [
  {"id": "F7", ` + found1 + `, "events": [{"type": "found"}, {"type": "triage", "decision": "fix"}]},
  {"id": "F8", ` + found2 + `, "severity": "low", "also": ["tests"],
   "events": [{"type": "found"}, {"type": "triage", "decision": "trivial", "why": "No client sends an empty batch."}]}],
 "confirmations": [{"id": "C4", "reviewer": "tests", "ask": "a"}], "dropped": []}`},
	}
	repo := blockRepository(t)
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			code, out, stderr := runBlockCommand(t, repo, c.given, reviewerFiles(t, bugsFile, testsFile)...)

			if code != 0 || stderr != "" {
				t.Fatalf("exit %d: %s", code, stderr)
			}
			code, want, stderr := runBlockCommand(t, repo, c.want)
			if code != 0 {
				t.Fatalf("the block typed by hand: exit %d: %s", code, stderr)
			}
			if !reflect.DeepEqual(fixedBlocks(t, out), fixedBlocks(t, want)) {
				t.Fatalf("block:\n%s\nwant:\n%s", out, want)
			}
		})
	}
}

func TestReviewBlockWithTheReviewersFilesTakesAReviewWithNoFindings(t *testing.T) {
	empty := `{"reviewer": "tests", "findings": [], "confirmations": [], "dropped": [], "coverage": "All of it."}`

	code, out, stderr := runBlockCommand(t, blockRepository(t), blockStart+`"findings": []}`, reviewerFiles(t, empty)...)

	if code != 0 || !strings.Contains(out, `"confirmations":[]`) || !strings.Contains(out, `"dropped":[]`) {
		t.Fatalf("exit %d\nstdout: %s\nstderr: %s", code, out, stderr)
	}
}

func TestReviewBlockNamesEachProblemOfTheReviewersFiles(t *testing.T) {
	entry := func(i int, change func(f map[string]any)) string {
		return spoilBlock(t, decisionBlock, func(b map[string]any) { change(blockFinding(b, i)) })
	}
	inFile := func(change func(f map[string]any)) string { return spoilBlock(t, testsFile, change) }
	cases := []struct {
		name, block, tests, want string
	}{
		{"a finding with no decision", entry(1, func(f map[string]any) { f["from"] = "bugs-and-spec:2" }), testsFile,
			"tests:1 has no decision"},
		{"a source two times", entry(1, func(f map[string]any) { f["from"] = []any{"bugs-and-spec:1", "bugs-and-spec:2", "tests:1"} }), testsFile,
			"findings[1].from: bugs-and-spec:1 is in findings[0].from already"},
		{"a source two times in one list", entry(1, func(f map[string]any) { f["from"] = []any{"bugs-and-spec:2", "tests:1", "tests:1"} }), testsFile,
			"findings[1].from: tests:1 is in findings[1].from already"},
		{"an unknown reviewer", entry(0, func(f map[string]any) { f["from"] = "bugs:1" }), testsFile,
			`findings[0].from: "bugs:1" is not a finding of the files`},
		{"a number that the file does not have", entry(0, func(f map[string]any) { f["from"] = "tests:2" }), testsFile,
			`findings[0].from: "tests:2" is not a finding of the files`},
		{"a source that is a number", entry(0, func(f map[string]any) { f["from"] = 1 }), testsFile,
			`findings[0].from: 1 is not a finding of the files`},
		{"an empty list of sources", entry(0, func(f map[string]any) { f["from"] = []any{} }), testsFile, "findings[0].from: is empty"},
		{"a decision and events", entry(0, func(f map[string]any) { f["events"] = []any{map[string]any{"type": "found"}} }), testsFile,
			`findings[0]: has "events" and a "decision" or a "why": put them in the events`},
		{"a source with no decision and no events", entry(0, func(f map[string]any) { delete(f, "decision") }), testsFile, `findings[0]: no "decision"`},
		{"a trivial decision with no why", entry(1, func(f map[string]any) { delete(f, "why") }), testsFile, `findings[1].events[1]: no "why"`},
		{"a rule in the block", entry(0, func(f map[string]any) { f["rule"] = "r" }), testsFile, `findings[0]: the field "rule" is not known`},
		{"an update block", validUpdateBlock, testsFile, `the block: no "run": give the files of the reviewers only with a run block`},
		{"two files of one reviewer", decisionBlock, bugsFile, `the files: the reviewer "bugs-and-spec" has more than one file`},
		{"a file that is not JSON", decisionBlock, "### Findings", "FILE: not valid JSON"},
		{"a file with two values", decisionBlock, testsFile + "{}", "FILE: text after the JSON"},
		{"a file that is a list", decisionBlock, "[]", "FILE: the file: is not an object"},
		{"a file with no reviewer", decisionBlock, inFile(func(f map[string]any) { delete(f, "reviewer") }), `FILE: the file: no "reviewer"`},
		{"a file with no confirmations", decisionBlock, inFile(func(f map[string]any) { delete(f, "confirmations") }), `FILE: the file: no "confirmations"`},
		{"a file with no dropped", decisionBlock, inFile(func(f map[string]any) { delete(f, "dropped") }), `FILE: the file: no "dropped"`},
		{"a file with an empty coverage", decisionBlock, inFile(func(f map[string]any) { f["coverage"] = "" }), "FILE: coverage: is empty"},
		{"a finding with no scenario", decisionBlock, inFile(func(f map[string]any) { delete(blockFinding(f, 0), "scenario") }), `FILE: findings[0]: no "scenario"`},
		{"a finding with an unknown category", decisionBlock, inFile(func(f map[string]any) { blockFinding(f, 0)["category"] = "style" }),
			`FILE: findings[0].category: "style" is not one of`},
		{"a finding with a decision", decisionBlock, inFile(func(f map[string]any) { blockFinding(f, 0)["decision"] = "fix" }),
			`FILE: findings[0]: the field "decision" is not known`},
		{"a dropped finding with no why", decisionBlock, inFile(func(f map[string]any) { f["dropped"] = []any{map[string]any{"title": "t"}} }), `FILE: dropped[0]: no "why"`},
		{"a confirmation with no ask", decisionBlock, inFile(func(f map[string]any) { f["confirmations"] = []any{map[string]any{"ask": ""}} }), "FILE: confirmations[0].ask: is empty"},
	}
	repo := blockRepository(t)
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			paths := reviewerFiles(t, bugsFile, c.tests)

			code, out, stderr := runBlockCommand(t, repo, c.block, paths...)

			if want := "solidtrace review block: " + strings.Replace(c.want, "FILE", paths[1], 1); code != 1 || out != "" || !strings.Contains(stderr, want) {
				t.Fatalf("exit %d\nstdout: %s\nstderr:\n%s\nwant %q", code, out, stderr, want)
			}
		})
	}
	code, out, stderr := runBlockCommand(t, repo, decisionBlock, filepath.Join(t.TempDir(), "tests.json"))
	if code != 1 || out != "" || !strings.Contains(stderr, "tests.json: no such file") {
		t.Fatalf("a file that is not there: exit %d\nstdout: %s\nstderr: %s", code, out, stderr)
	}
}

func TestReviewBlockWithNoFileDoesNotKnowASource(t *testing.T) {
	code, _, stderr := runBlockCommand(t, blockRepository(t), decisionBlock)

	if code != 1 || !strings.Contains(stderr, `solidtrace review block: findings[0]: the field "from" is not known`) {
		t.Fatalf("exit %d: %s", code, stderr)
	}
}

func TestReviewBlockRefusesALongOutputThatStdinDoesNotGive(t *testing.T) {
	repo := blockRepository(t)
	_, head, _ := blockCommits(repo)
	long := func(block string, n int, more func(b map[string]any)) string {
		return spoilBlock(t, block, func(b map[string]any) {
			blockFinding(b, 0)["scenario"] = strings.Repeat("é", n)
			if more != nil {
				more(b)
			}
		})
	}
	size := func(block string, args ...string) int {
		code, out, stderr := runBlockCommand(t, repo, block, args...)
		if code != 0 {
			t.Fatalf("exit %d: %s", code, stderr)
		}
		return len([]rune(out))
	}
	files := reviewerFiles(t, bugsFile, testsFile)
	short := func(b map[string]any) { b["head"] = head[:8] }
	for _, c := range []struct {
		name, block string
		more        func(b map[string]any)
		args        []string
	}{
		{"with files", decisionBlock, nil, files},
		{"with a commit name", validRunBlock, short, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			fill := 25000 - size(long(c.block, 1, c.more), c.args...) + 1
			if got := size(long(c.block, fill, c.more), c.args...); got != 25000 {
				t.Fatalf("%d characters, want 25000", got)
			}
			saved := filepath.Join(t.TempDir(), "block.json")

			code, out, stderr := runBlockCommand(t, repo, long(c.block, fill+1, c.more), append([]string{"--save", saved}, c.args...)...)

			if code != 1 || out != "" || !strings.Contains(stderr, "solidtrace review block: the block: has 25001 characters, more than 25000") {
				t.Fatalf("exit %d, %d characters\nstderr: %s", code, len(out), stderr)
			}
			if _, err := os.Stat(saved); !os.IsNotExist(err) {
				t.Errorf("a refused block was saved: %v", err)
			}
		})
	}
	if got := size(long(validRunBlock, 40000, nil)); got < 40000 {
		t.Fatalf("a long block typed on stdin: %d characters", got)
	}
}

func TestReviewBlockSavesTheBlockThatItPrints(t *testing.T) {
	repo := blockRepository(t)
	saved := filepath.Join(t.TempDir(), "reviews", "T1", "run-3.json")
	files := reviewerFiles(t, bugsFile, testsFile)

	for _, args := range [][]string{append([]string{"--save", saved}, files...), append(files, "--save="+saved)} {
		writeFile(t, saved, "old")
		code, out, stderr := runBlockCommand(t, repo, decisionBlock, args...)

		if code != 0 {
			t.Fatalf("exit %d: %s", code, stderr)
		}
		data, _ := os.ReadFile(saved)
		if fenced(string(bytes.TrimSpace(data))) != out {
			t.Fatalf("saved:\n%s\nprinted:\n%s", data, out)
		}
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(saved), ".*")); len(left) != 0 {
		t.Errorf("temporary files left: %v", left)
	}

	fresh := filepath.Join(t.TempDir(), "a", "b", "block.json")
	if code, _, stderr := runBlockCommand(t, repo, validUpdateBlock, "--save", fresh); code != 0 || !json.Valid([]byte(readFile(t, fresh))) {
		t.Fatalf("a folder that is not there: exit %d: %s", code, stderr)
	}
	if code, _, _ := runBlockCommand(t, repo, `{"version": 3}`, "--save", fresh+"2"); code != 1 {
		t.Fatalf("a block that is not valid: exit %d", code)
	}
	if _, err := os.Stat(fresh + "2"); !os.IsNotExist(err) {
		t.Errorf("a refused block was saved: %v", err)
	}
	code, out, stderr := runBlockCommand(t, repo, validUpdateBlock, "--save", filepath.Join(fresh, "c.json"))
	if code != 1 || out != "" || !strings.Contains(stderr, "solidtrace review block: cannot save the block: ") {
		t.Fatalf("a path that cannot be written: exit %d\nstdout: %s\nstderr: %s", code, out, stderr)
	}
}

func TestReviewBlockAndFixedRefuseToDiscardTheirOutput(t *testing.T) {
	null, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer null.Close()
	file, err := os.Create(filepath.Join(t.TempDir(), "out"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	saved := filepath.Join(t.TempDir(), "run-3.json")

	for _, c := range []struct {
		args  []string
		dir   string
		stdin string
	}{
		{[]string{"review", "block", "--save", saved}, blockRepository(t), validUpdateBlock},
		{[]string{"review", "fixed"}, fixRepository(t), ""},
	} {
		run := func(stdout *os.File) (int, string) {
			var stderr bytes.Buffer
			code := command.Run(context.Background(), c.args,
				command.Env{Dir: c.dir, Stdin: strings.NewReader(c.stdin), Stdout: stdout, Stderr: &stderr})
			return code, stderr.String()
		}
		want := "solidtrace " + strings.Join(c.args[:2], " ") + ": the output goes to " + os.DevNull
		if code, stderr := run(null); code != 1 || !strings.HasPrefix(stderr, want) {
			t.Errorf("%v to the null device: exit %d: %s", c.args, code, stderr)
		}
		if _, err := os.Stat(saved); !os.IsNotExist(err) {
			t.Errorf("a refused block was saved: %v", err)
		}
		if _, stderr := run(file); strings.Contains(stderr, os.DevNull) {
			t.Errorf("%v to a file: %s", c.args, stderr)
		}
	}
}

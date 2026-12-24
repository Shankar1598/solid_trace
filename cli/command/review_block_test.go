package command_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/solidtrace/cli/command"
)

func runBlockCommand(t *testing.T, dir, stdin string, args ...string) (int, string, string) {
	t.Helper()
	if base, head, err := blockCommits(dir); err == nil {
		stdin = strings.NewReplacer(hashA, base, hashB, head).Replace(stdin)
	}
	var stdout, stderr bytes.Buffer
	code := command.Run(context.Background(), append([]string{"review", "block"}, args...),
		command.Env{Dir: dir, Stdin: strings.NewReader(stdin), Stdout: &stdout, Stderr: &stderr})
	return code, stdout.String(), stderr.String()
}

func blockRepository(t *testing.T) string {
	t.Helper()
	repo := tempDir(t)
	git(t, repo, "init", "-q", "-b", "main")
	for _, c := range []struct{ file, message string }{{"a.go", "base"}, {"b.go", "head"}} {
		writeFile(t, filepath.Join(repo, c.file), c.message+"\n")
		git(t, repo, "add", ".")
		git(t, repo, "commit", "-q", "-m", c.message)
	}
	git(t, repo, "checkout", "-q", "-b", "side", "HEAD~1")
	writeFile(t, filepath.Join(repo, "c.go"), "side\n")
	git(t, repo, "add", ".")
	git(t, repo, "commit", "-q", "-m", "side")
	git(t, repo, "checkout", "-q", "main")
	return repo
}

func blockCommits(dir string) (base, head string, err error) {
	out, err := exec.Command("git", "-C", dir, "rev-parse", "main~1", "main").Output()
	hashes := strings.Fields(string(out))
	if err != nil || len(hashes) != 2 {
		return "", "", fmt.Errorf("no commits: %v", err)
	}
	return hashes[0], hashes[1], nil
}

const (
	hashA         = "0123456789abcdef0123456789abcdef01234567"
	hashB         = "89abcdef0123456789abcdef0123456789abcdef"
	validRunBlock = `{"version": 3, "run": 3, "skill": "code-review", "trigger": "agent", "stage": "step", "step": "otlp-03",
 "base": "` + hashA + `", "head": "` + hashB + `",
 "reviewers": [{"name": "bugs-and-spec", "model": "opus", "effort": "xhigh"}],
 "verifier": {"model": "opus", "effort": "xhigh"},
 "findings": [
  {"id": "F7", "reviewer": "bugs-and-spec", "kind": "hard", "severity": "high", "category": "security",
   "file": "app/routes.go", "line": 52, "title": "No <cap> & no back-off", "scenario": "s",
   "events": [{"type": "found"}, {"type": "triage", "decision": "fix"}]},
  {"id": "F8", "reviewer": "bugs-and-spec", "kind": "judgement", "severity": "low", "category": "design",
   "file": null, "line": null, "title": "t", "scenario": "s", "also": ["code-quality"],
   "found_by": {"kind": "person", "name": "ann", "access": "write", "self": true, "ref": "c-1"},
   "events": [{"type": "refound"}, {"type": "triage", "decision": "trivial", "why": "w"},
              {"type": "verify", "verdict": "CONFIRMED", "pushed_back": true, "why": "w"},
              {"type": "triage", "decision": "fix", "why": "w", "tradeoffs": "t", "approved_by": "author"}]}],
 "confirmations": [{"id": "C1", "reviewer": "tests", "ask": "run the tests"}],
 "dropped": [{"reviewer": "bugs-and-spec", "title": "A nil map", "why": "no input reaches it"}]}`
	validRunBlockV2 = `{"version": 2, "run": 1, "skill": "code-review", "trigger": "agent", "stage": "step", "step": "otlp-03",
 "base": "` + hashA + `", "head": "` + hashB + `", "reviewers": [], "verifier": null, "findings": [], "confirmations": [],
 "dropped": {"bugs-and-spec": 0}}`
	validUpdateBlock = `{"version": 3, "update": 1, "findings": [
 {"id": "F12", "events": [{"type": "triage", "decision": "fix", "why": "w"},
                          {"type": "fix", "commit": "` + hashB + `", "files": ["a.go"]}]}]}`
)

func TestReviewBlockPrintsAValidBlockAsOneFencedLine(t *testing.T) {
	repo := blockRepository(t)
	base, head, _ := blockCommits(repo)
	blocks := map[string]string{
		"a run block": validRunBlock, "an update block": validUpdateBlock,
		"a run block of version 2":     validRunBlockV2,
		"an update block of version 2": strings.Replace(validUpdateBlock, `"version": 3`, `"version": 2`, 1),
	}
	for name, block := range blocks {
		t.Run(name, func(t *testing.T) {
			code, out, stderr := runBlockCommand(t, repo, block)

			if code != 0 || stderr != "" {
				t.Fatalf("exit %d: %s", code, stderr)
			}
			got := fixedBlocks(t, out)
			var want any
			json.Unmarshal([]byte(strings.NewReplacer(hashA, base, hashB, head).Replace(block)), &want)
			if !reflect.DeepEqual(got, []any{want}) {
				t.Fatalf("block:\n%s", out)
			}
		})
	}
	_, out, _ := runBlockCommand(t, repo, validRunBlock)
	if !strings.Contains(out, `"No <cap> & no back-off"`) || !strings.HasPrefix(out, "```solidtrace-findings\n{\"version\":3,\"run\":3,") {
		t.Fatalf("the block does not keep its key order and its text:\n%s", out)
	}
}

func TestReviewBlockTakesASkippedDeepReview(t *testing.T) {
	repo := blockRepository(t)
	for _, skipped := range []string{"covered by " + hashB, "person", "no code"} {
		block := `{"version": 3, "run": 1, "skill": "deep-review", "trigger": "open-pr", "stage": "final", "step": null,
		 "base": "` + hashA + `", "head": "` + hashB + `", "reviewers": [], "verifier": null, "findings": [], "confirmations": [], "dropped": [],
		 "skipped": "` + skipped + `"}`

		if code, _, stderr := runBlockCommand(t, repo, block); code != 0 {
			t.Errorf("skipped %q: exit %d: %s", skipped, code, stderr)
		}
	}
}

func TestReviewBlockReadsAtMostOneMiBOfStdin(t *testing.T) {
	pad := func(n int) string { return validUpdateBlock + strings.Repeat(" ", n-len(validUpdateBlock)) }

	repo := blockRepository(t)
	if code, _, stderr := runBlockCommand(t, repo, pad(1<<20)); code != 0 {
		t.Fatalf("1 MiB: exit %d: %s", code, stderr)
	}
	code, out, stderr := runBlockCommand(t, repo, pad(1<<20+1))
	if code != 1 || out != "" || stderr != "solidtrace review block: the block is more than 1048576 bytes\n" {
		t.Fatalf("1 MiB and 1 byte: exit %d\nstdout: %s\nstderr: %s", code, out, stderr)
	}
}

func spoilBlock(t *testing.T, block string, spoil func(b map[string]any)) string {
	t.Helper()
	b := decodeJSON(t, block)
	spoil(b)
	data, err := json.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func blockFinding(b map[string]any, i int) map[string]any {
	return b["findings"].([]any)[i].(map[string]any)
}

func blockEvent(b map[string]any, finding, event int) map[string]any {
	return blockFinding(b, finding)["events"].([]any)[event].(map[string]any)
}

func reviewerEffort(effort string) func(b map[string]any) {
	return func(b map[string]any) { b["reviewers"].([]any)[0].(map[string]any)["effort"] = effort }
}

func TestReviewBlockTakesEachEffortLevel(t *testing.T) {
	repo := blockRepository(t)
	for _, effort := range []string{"low", "medium", "high", "xhigh", "max"} {
		block := spoilBlock(t, validRunBlock, func(b map[string]any) {
			reviewerEffort(effort)(b)
			b["verifier"].(map[string]any)["effort"] = effort
		})

		if code, _, stderr := runBlockCommand(t, repo, block); code != 0 {
			t.Errorf("effort %q: exit %d: %s", effort, code, stderr)
		}
	}
}

func TestReviewBlockTakesEachReviewSkill(t *testing.T) {
	repo := blockRepository(t)
	for _, skill := range []string{"code-review", "deep-review", "update-pr", "ha-review", "security-review"} {
		block := spoilBlock(t, validRunBlock, func(b map[string]any) { b["skill"] = skill })

		if code, _, stderr := runBlockCommand(t, repo, block); code != 0 {
			t.Errorf("skill %q: exit %d: %s", skill, code, stderr)
		}
	}
}

func TestReviewBlockNamesEachProblem(t *testing.T) {
	cases := []struct {
		name  string
		block string
		spoil func(b map[string]any)
		want  string
	}{
		{"a field that is not known", validRunBlock, func(b map[string]any) { b["reviwers"] = []any{} },
			`the block: the field "reviwers" is not known`},
		{"a missing field", validRunBlock, func(b map[string]any) { delete(b, "head") }, `the block: no "head"`},
		{"version 1", validRunBlock, func(b map[string]any) { b["version"] = 1 }, "version: 1 is not 2 or 3"},
		{"run 0", validRunBlock, func(b map[string]any) { b["run"] = 0 }, "run: 0 is not an integer of 1 or more"},
		{"an unknown skill", validRunBlock, func(b map[string]any) { b["skill"] = "review" },
			`skill: "review" is not one of code-review, deep-review, update-pr, ha-review, security-review, acceptance`},
		{"an unknown trigger", validRunBlock, func(b map[string]any) { b["trigger"] = "bot" },
			`trigger: "bot" is not one of person, agent, open-pr, update-pr`},
		{"an unknown stage", validRunBlock, func(b map[string]any) { b["stage"] = "late" },
			`stage: "late" is not one of step, final, pr`},
		{"a step that is a number", validRunBlock, func(b map[string]any) { b["step"] = 3 }, "step: is not a string"},
		{"a reviewer with no effort", validRunBlock, func(b map[string]any) {
			delete(b["reviewers"].([]any)[0].(map[string]any), "effort")
		}, `reviewers[0]: no "effort"`},
		{"a reviewer effort default", validRunBlock, reviewerEffort("default"),
			`reviewers[0].effort: "default" is not one of low, medium, high, xhigh, max`},
		{"an empty reviewer effort", validRunBlock, reviewerEffort(""), `reviewers[0].effort: "" is not one of low, medium, high, xhigh, max`},
		{"a reviewer effort in capitals", validRunBlock, reviewerEffort("XHIGH"), `reviewers[0].effort: "XHIGH" is not one of low, medium, high, xhigh, max`},
		{"a reviewer effort ultra", validRunBlock, reviewerEffort("ultra"), `reviewers[0].effort: "ultra" is not one of low, medium, high, xhigh, max`},
		{"a verifier effort default", validRunBlock, func(b map[string]any) { b["verifier"].(map[string]any)["effort"] = "default" },
			`verifier.effort: "default" is not one of low, medium, high, xhigh, max`},
		{"a reviewer model gpt", validRunBlock, func(b map[string]any) { b["reviewers"].([]any)[0].(map[string]any)["model"] = "gpt" },
			`reviewers[0].model: "gpt" is not one of opus, sonnet, haiku, fable`},
		{"a verifier model gpt", validRunBlock, func(b map[string]any) { b["verifier"].(map[string]any)["model"] = "gpt" },
			`verifier.model: "gpt" is not one of opus, sonnet, haiku, fable`},
		{"a verifier with a name", validRunBlock, func(b map[string]any) { b["verifier"].(map[string]any)["name"] = "v" },
			`verifier: the field "name" is not known`},
		{"a wrong skipped", validRunBlock, func(b map[string]any) { b["skipped"] = "no time" },
			`skipped: "no time" is not "no code", "person" or "covered by <head>"`},
		{"a dropped count below 0", validRunBlockV2, func(b map[string]any) { b["dropped"] = map[string]any{"tests": -1} },
			"dropped.tests: -1 is not an integer of 0 or more"},
		{"version 3 with dropped counts", validRunBlock, func(b map[string]any) { b["dropped"] = map[string]any{"tests": 1} },
			"dropped: is not a list"},
		{"a dropped finding with no why", validRunBlock, func(b map[string]any) { delete(b["dropped"].([]any)[0].(map[string]any), "why") },
			`dropped[0]: no "why"`},
		{"a dropped finding with an empty title", validRunBlock, func(b map[string]any) { b["dropped"].([]any)[0].(map[string]any)["title"] = "" },
			"dropped[0].title: is empty"},
		{"a dropped finding with a scenario", validRunBlock, func(b map[string]any) { b["dropped"].([]any)[0].(map[string]any)["scenario"] = "s" },
			`dropped[0]: the field "scenario" is not known`},
		{"a finding id that is not F<n>", validRunBlock, func(b map[string]any) { blockFinding(b, 0)["id"] = "7" },
			`findings[0].id: "7" is not of the form F<n>`},
		{"a finding id twice", validRunBlock, func(b map[string]any) { blockFinding(b, 1)["id"] = "F7" },
			"findings[1].id: F7 is in the block more than once"},
		{"a finding field that is not known", validRunBlock, func(b map[string]any) { blockFinding(b, 0)["sevirity"] = "high" },
			`findings[0]: the field "sevirity" is not known`},
		{"an unknown kind", validRunBlock, func(b map[string]any) { blockFinding(b, 0)["kind"] = "soft" },
			`findings[0].kind: "soft" is not one of hard, judgement`},
		{"an unknown severity", validRunBlock, func(b map[string]any) { blockFinding(b, 0)["severity"] = "critical" },
			`findings[0].severity: "critical" is not one of high, medium, low`},
		{"an unknown category", validRunBlock, func(b map[string]any) { blockFinding(b, 0)["category"] = "style" },
			`findings[0].category: "style" is not one of correctness, spec, security, availability, performance, data-loss, test-gap, design, other`},
		{"a line that is text", validRunBlock, func(b map[string]any) { blockFinding(b, 0)["line"] = "52" },
			`findings[0].line: "52" is not an integer of 1 or more`},
		{"an empty title", validRunBlock, func(b map[string]any) { blockFinding(b, 0)["title"] = "" }, "findings[0].title: is empty"},
		{"an unknown found_by kind", validRunBlock, func(b map[string]any) { blockFinding(b, 1)["found_by"].(map[string]any)["kind"] = "bot" },
			`findings[1].found_by.kind: "bot" is not one of person, reviewer, test`},
		{"no events", validRunBlock, func(b map[string]any) { blockFinding(b, 0)["events"] = []any{} }, "findings[0].events: is empty"},
		{"a first event that is a triage", validRunBlock, func(b map[string]any) {
			blockFinding(b, 0)["events"] = []any{map[string]any{"type": "triage", "decision": "fix"}}
		}, `findings[0].events[0]: is "triage": the first event of a finding is found or refound`},
		{"an unknown event type", validRunBlock, func(b map[string]any) { blockEvent(b, 0, 1)["type"] = "note" },
			`findings[0].events[1].type: "note" is not one of found, refound, triage, verify, fix`},
		{"an unknown decision", validRunBlock, func(b map[string]any) { blockEvent(b, 0, 1)["decision"] = "skip" },
			`findings[0].events[1].decision: "skip" is not one of fix, dispute, trivial, defer, ask`},
		{"a trivial decision with no why", validRunBlock, func(b map[string]any) { delete(blockEvent(b, 1, 1), "why") },
			`findings[1].events[1]: no "why"`},
		{"a found event with a why", validRunBlock, func(b map[string]any) { blockEvent(b, 0, 0)["why"] = "w" },
			`findings[0].events[0]: the field "why" is not known`},
		{"an unknown verdict", validRunBlock, func(b map[string]any) { blockEvent(b, 1, 2)["verdict"] = "TRUE" },
			`findings[1].events[2].verdict: "TRUE" is not one of CONFIRMED, PLAUSIBLE, REFUTED`},
		{"a pushed_back that is text", validRunBlock, func(b map[string]any) { blockEvent(b, 1, 2)["pushed_back"] = "yes" },
			"findings[1].events[2].pushed_back: is not true or false"},
		{"an approved_by that is not author", validRunBlock, func(b map[string]any) { blockEvent(b, 1, 3)["approved_by"] = "bob" },
			`findings[1].events[3].approved_by: "bob" is not one of author`},
		{"a confirmation id that is not C<n>", validRunBlock, func(b map[string]any) {
			b["confirmations"].([]any)[0].(map[string]any)["id"] = "F1"
		}, `confirmations[0].id: "F1" is not of the form C<n>`},
		{"run and update", validRunBlock, func(b map[string]any) { b["update"] = 1 },
			"the block: has run and update: a block is a run block or an update block"},
		{"an update block with a title", validUpdateBlock, func(b map[string]any) { blockFinding(b, 0)["title"] = "t" },
			`findings[0]: the field "title" is not known`},
		{"an update block with a found event", validUpdateBlock, func(b map[string]any) {
			blockFinding(b, 0)["events"] = []any{map[string]any{"type": "found"}}
		}, `findings[0].events[0].type: "found" is not one of triage, fix`},
		{"a fix commit that is not text", validUpdateBlock, func(b map[string]any) { blockEvent(b, 0, 1)["commit"] = 7 },
			"findings[0].events[1].commit: is not a string"},
		{"a fix with no files", validUpdateBlock, func(b map[string]any) { delete(blockEvent(b, 0, 1), "files") },
			`findings[0].events[1]: no "files"`},
		{"an update block with no findings", validUpdateBlock, func(b map[string]any) { b["findings"] = []any{} },
			"findings: is empty: an update block adds events to one or more findings"},
		{"an empty file", validUpdateBlock, func(b map[string]any) { blockEvent(b, 0, 1)["files"] = []any{""} },
			"findings[0].events[1].files[0]: is empty"},
		{"a file that is a number", validUpdateBlock, func(b map[string]any) { blockEvent(b, 0, 1)["files"] = []any{1} },
			"findings[0].events[1].files[0]: is not a string"},
		{"version 2 with a dropped list", validRunBlockV2, func(b map[string]any) { b["dropped"] = []any{} }, "dropped: is not an object"},
		{"a found_by self that is text", validRunBlock, func(b map[string]any) { blockFinding(b, 1)["found_by"].(map[string]any)["self"] = "yes" },
			"findings[1].found_by.self: is not true or false"},
		{"update 0", validUpdateBlock, func(b map[string]any) { b["update"] = 0 }, "update: 0 is not an integer of 1 or more"},
	}
	dir := tempDir(t)
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			code, out, stderr := runBlockCommand(t, dir, spoilBlock(t, c.block, c.spoil))

			if code != 1 || out != "" {
				t.Errorf("exit %d, want 1\nstdout: %s", code, out)
			}
			if want := "solidtrace review block: " + c.want + "\n"; !strings.Contains(stderr, want) {
				t.Fatalf("stderr:\n%s\nwant %q", stderr, want)
			}
		})
	}
}

func TestReviewBlockGivesEachProblemOnItsOwnLine(t *testing.T) {
	block := spoilBlock(t, validRunBlock, func(b map[string]any) {
		b["skill"] = "review"
		blockFinding(b, 0)["kind"] = "soft"
	})

	code, _, stderr := runBlockCommand(t, tempDir(t), block)

	if code != 1 || strings.Count(stderr, "solidtrace review block: ") != 2 {
		t.Fatalf("exit %d\n%s", code, stderr)
	}
}

func TestReviewBlockRefusesInputThatIsNotOneObject(t *testing.T) {
	cases := map[string]struct{ stdin, want string }{
		"no input":       {"", "solidtrace review block: no JSON"},
		"not JSON":       {`{"version": 2,}`, "solidtrace review block: not valid JSON"},
		"two objects":    {validUpdateBlock + "\n" + validUpdateBlock, "solidtrace review block: text after the JSON"},
		"a list":         {"[]", "solidtrace review block: the block: is not an object"},
		"a fenced block": {"```solidtrace-findings\n" + validUpdateBlock + "\n```", "solidtrace review block: not valid JSON"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			code, out, stderr := runBlockCommand(t, tempDir(t), c.stdin)
			if code != 1 || out != "" || !strings.Contains(stderr, c.want) {
				t.Fatalf("exit %d\nstdout: %s\nstderr: %s\nwant %q", code, out, stderr, c.want)
			}
		})
	}
}

func TestReviewBlockPrintsTheFullHashOfEachCommitName(t *testing.T) {
	repo := blockRepository(t)
	base, head, _ := blockCommits(repo)
	git(t, repo, "tag", "-a", "-m", "t", "v1", head)
	run := func(base, head string) func(b map[string]any) {
		return func(b map[string]any) { b["base"], b["head"] = base, head }
	}
	fix := func(commit string) func(b map[string]any) {
		return func(b map[string]any) { blockEvent(b, 0, 1)["commit"] = commit }
	}
	covered := func(commit string) func(b map[string]any) {
		return func(b map[string]any) { b["skipped"] = "covered by " + commit }
	}
	cases := []struct {
		name  string
		block string
		given func(b map[string]any)
		want  func(b map[string]any)
	}{
		{"short hashes", validRunBlock, run(base[:7], head[:8]), run(base, head)},
		{"HEAD and a branch", validRunBlock, run("HEAD~1", "main"), run(base, head)},
		{"an annotated tag", validRunBlock, run(base, "v1"), run(base, head)},
		{"covered by a short hash", validRunBlock, covered(head[:8]), covered(head)},
		{"a fix commit HEAD", validUpdateBlock, fix("HEAD"), fix(head)},
		{"a short fix commit", validUpdateBlock, fix(head[:7]), fix(head)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			code, out, stderr := runBlockCommand(t, repo, spoilBlock(t, c.block, c.given))

			if code != 0 || stderr != "" {
				t.Fatalf("exit %d: %s", code, stderr)
			}
			_, want, _ := runBlockCommand(t, repo, spoilBlock(t, c.block, c.want))
			if got := fixedBlocks(t, out); !reflect.DeepEqual(got, fixedBlocks(t, want)) {
				t.Fatalf("block:\n%s\nwant:\n%s", out, want)
			}
			if c.block == validRunBlock && !strings.Contains(out, `"No <cap> & no back-off"`) {
				t.Fatalf("the block does not keep its text:\n%s", out)
			}
		})
	}
}

func TestReviewBlockRefusesACommitValueThatGitDoesNotResolve(t *testing.T) {
	repo := blockRepository(t)
	base, head, _ := blockCommits(repo)
	side := git(t, repo, "rev-parse", "side")
	padded := func(hash string) string { return hash[:8] + strings.Repeat("0", 32) }
	run := func(base, head string) func(b map[string]any) {
		return func(b map[string]any) { b["base"], b["head"] = base, head }
	}
	fix := func(commit string) func(b map[string]any) {
		return func(b map[string]any) { blockEvent(b, 0, 1)["commit"] = commit }
	}
	cases := []struct {
		name  string
		block string
		spoil func(b map[string]any)
		path  string
	}{
		{"a base that is a shell variable", validRunBlock, run("$B", head), "base"},
		{"a base that is a command", validRunBlock, run("$(git rev-parse main)", head), "base"},
		{"a base padded with zeros", validRunBlock, run(padded(base), head), "base"},
		{"a made-up base", validRunBlock, run("4299fe5b05c3d6b8d0f3e6b1e2f5a4c3b2a1d0e9", head), "base"},
		{"an empty head", validRunBlock, run(base, ""), "head"},
		{"a base that is not an ancestor of head", validRunBlock, run(side, head), "base"},
		{"a base with a name that is not an ancestor of head", validRunBlock, run("side", "HEAD"), "base"},
		{"a covered by that is not a commit", validRunBlock, func(b map[string]any) { b["skipped"] = "covered by HEAD~5" }, "skipped"},
		{"a fix commit padded with zeros", validUpdateBlock, fix(padded(head)), "findings[0].events[1].commit"},
		{"a fix commit that is a shell variable", validUpdateBlock, fix("$C"), "findings[0].events[1].commit"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			code, out, stderr := runBlockCommand(t, repo, spoilBlock(t, c.block, c.spoil))

			if code != 1 || out != "" || !strings.Contains(stderr, "solidtrace review block: "+c.path+": ") {
				t.Fatalf("exit %d, want 1 and a line for %s\nstdout: %s\nstderr: %s", code, c.path, out, stderr)
			}
		})
	}
}

func TestReviewBlockFailsOutsideARepository(t *testing.T) {
	code, out, stderr := runBlockCommand(t, tempDir(t), validRunBlock)

	if code != 1 || out != "" || !strings.Contains(stderr, "not a git repository") {
		t.Fatalf("exit %d\nstdout: %s\nstderr: %s", code, out, stderr)
	}
}

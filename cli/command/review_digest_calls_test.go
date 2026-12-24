package command_test

import (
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
	callRunBlock    = `{"version":2,"run":1,"skill":"code-review","findings":[{"id":"F1"}]}`
	callUpdateBlock = `{"version":2,"update":1,"findings":[{"id":"F1","events":[{"type":"fix"}]}]}`
)

func fenced(block string) string { return "```solidtrace-findings\n" + block + "\n```\n" }

func bash(id, command string) map[string]any {
	return withID(toolUse("Bash", map[string]any{"command": command}), id)
}

type step struct{ uuid, kind, writer string }

func steps(d digest) []step {
	var out []step
	for _, e := range d.Events {
		writer, _ := e["writer"].(string)
		out = append(out, step{e["uuid"].(string), e["kind"].(string), writer})
	}
	return out
}

func TestReviewDigestTakesTheBlocksThatTheReviewCommandsPrinted(t *testing.T) {
	path := transcript(t,
		userLine("u-task", "Build the parser."),
		assistantLine("a-block", bash("t-block", "solidtrace review block <<'EOF'\n"+callRunBlock+"\nEOF")),
		userLine("u-block", []map[string]any{toolResult("t-block", fenced(callRunBlock), false)}),
		assistantLine("a-text", text("The review is recorded.")),
		assistantLine("a-fail", bash("t-fail", "/home/x/bin/solidtrace review fixed")),
		userLine("u-fail", []map[string]any{toolResult("t-fail", "Exit code 1\nsolidtrace review fixed: the commit HEAD has no Review-Findings trailer", true)}),
		assistantLine("a-fixed", bash("t-fixed", "git commit -q -m x && ~/go/bin/solidtrace review fixed HEAD")),
		userLine("u-fixed", []map[string]any{toolResult("t-fixed", []map[string]any{text(fenced(callUpdateBlock))}, false)}),
		assistantLine("a-echo", bash("t-echo", "echo 'solidtrace review block'")),
		userLine("u-echo", []map[string]any{toolResult("t-echo", fenced(callRunBlock), false)}),
		assistantLine("a-pipe", bash("t-pipe", "solidtrace review fixed | head -c 40")),
		userLine("u-pipe", []map[string]any{toolResult("t-pipe", "```solidtrace-findings\n{\"version\":2", false)}),
		assistantLine("a-file", bash("t-file", "solidtrace review fixed > fixed.md 2>&1; x=$(solidtrace review fixed)")),
		userLine("u-file", []map[string]any{toolResult("t-file", "", false)}),
		assistantLine("a-none", bash("t-none", "solidtrace review fixed fc06110c; echo \"exit $?\"")),
		userLine("u-none", []map[string]any{toolResult("t-none", "exit 0", false)}),
		assistantLine("a-err", bash("t-err", "solidtrace review fixed 2>/dev/null || true")),
		userLine("u-err", []map[string]any{toolResult("t-err", fenced(callUpdateBlock), false)}),
		assistantLine("a-copy", text("Recorded:\n"+fenced(callRunBlock))),
	)

	code, stdout, stderr := runDigest(t, command.Env{}, "--file", path)

	if code != 0 {
		t.Fatalf("exit %d\n%s", code, stderr)
	}
	d := decodeDigest(t, stdout)
	want := []step{
		{"u-task", "task", ""},
		{"u-block", "findings", ""},
		{"a-text", "agent_text", ""},
		{"a-fixed", "commit", ""},
		{"u-fixed", "findings", ""},
		{"u-err", "findings", ""},
		{"a-copy", "agent_text", ""},
		{"a-copy", "findings", ""},
	}
	if got := steps(d); !reflect.DeepEqual(got, want) {
		t.Fatalf("events: %v\nwant %v\n%s", got, want, stdout)
	}
	var block any
	json.Unmarshal([]byte(callRunBlock), &block)
	if !reflect.DeepEqual(d.Events[1]["findings"], block) {
		t.Errorf("block: %v", d.Events[1]["findings"])
	}
	if _, ok := d.Events[1]["writer"]; ok {
		t.Errorf("a block of the main transcript has a writer: %v", d.Events[1])
	}
}

func subagentLine(l map[string]any, agentID, at string) map[string]any {
	l = in(l, "s-1", at)
	l["isSidechain"] = true
	if agentID != "" {
		l["agentId"] = agentID
	}
	return l
}

func writeLines(t *testing.T, path string, lines ...map[string]any) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for _, l := range lines {
		data, _ := json.Marshal(l)
		b.Write(data)
		b.WriteByte('\n')
	}
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestReviewDigestOfASessionTakesTheBlocksOfItsSubagents(t *testing.T) {
	projects := t.TempDir()
	folder := filepath.Join(projects, "-work")
	otherBlock := `{"version":2,"run":1,"skill":"code-review","findings":[{"id":"F2"}]}`
	writeLines(t, filepath.Join(folder, "s-1.jsonl"),
		in(userLine("m-task", "Build the parser in parts."), "s-1", "2026-11-03T08:00:00Z"),
		in(assistantLine("m-part", withID(toolUse("Agent", map[string]any{"description": "Part 1", "prompt": "Build and review it."}), "t-a1")), "s-1", "2026-11-03T08:01:00Z"),
		in(assistantLine("m-wait", text("I wait for part 1.")), "s-1", "2026-11-03T08:02:00Z"),
		in(userLine("m-report", []map[string]any{toolResult("t-a1", "Part 1 is built.\n"+fenced(callRunBlock), false)}), "s-1", "2026-11-03T08:06:00Z"),
		in(assistantLine("m-after", text("Both reviews are in.")), "s-1", "2026-11-03T08:07:00Z"),
	)
	writeLines(t, filepath.Join(folder, "s-1", "subagents", "agent-a1.jsonl"),
		subagentLine(userLine("x-prompt", "Build and review it."), "a1", "2026-11-03T08:01:00Z"),
		subagentLine(assistantLine("x-call", bash("t-x", "solidtrace review block <<'EOF'\n"+callRunBlock+"\nEOF")), "a1", "2026-11-03T08:03:00Z"),
		subagentLine(userLine("x-out", []map[string]any{toolResult("t-x", fenced(callRunBlock), false)}), "a1", "2026-11-03T08:03:30Z"),
		subagentLine(assistantLine("x-text", text("My block:\n"+fenced(otherBlock))), "a1", "2026-11-03T08:04:00Z"),
		subagentLine(assistantLine("x-edit", toolUse("Edit", map[string]any{"file_path": "/work/a.go"})), "a1", "2026-11-03T08:04:10Z"),
	)
	writeLines(t, filepath.Join(folder, "s-1", "subagents", "agent-b2.jsonl"),
		subagentLine(assistantLine("y-call", bash("t-y", "solidtrace review block < block.json")), "", "2026-11-03T08:04:00Z"),
		subagentLine(userLine("y-out", []map[string]any{toolResult("t-y", fenced(otherBlock), false)}), "", "2026-11-03T08:05:00Z"),
	)

	code, stdout, stderr := runDigest(t, command.Env{ClaudeProjectsDir: projects}, "--session", "s-1")

	if code != 0 {
		t.Fatalf("exit %d\n%s", code, stderr)
	}
	d := decodeDigest(t, stdout)
	want := []step{
		{"m-task", "task", ""},
		{"m-part", "delegate", ""},
		{"x-out", "findings", "a1"},
		{"y-out", "findings", "b2"},
		{"m-report", "subagent_report", ""},
		{"m-report", "findings", ""},
		{"m-after", "agent_text", ""},
	}
	if got := steps(d); !reflect.DeepEqual(got, want) {
		t.Fatalf("events: %v\nwant %v\n%s", got, want, stdout)
	}
	for i, e := range d.Events {
		if e["session"] != "s-1" || e["seq"] != float64(i) {
			t.Errorf("event %d: %v", i, e)
		}
	}

	code, stdout, _ = runDigest(t, command.Env{}, "--file", filepath.Join(folder, "s-1.jsonl"))
	if got := steps(decodeDigest(t, stdout)); code != 0 || len(got) != 5 || got[3] != (step{"m-report", "findings", ""}) {
		t.Fatalf("--file: %v", got)
	}
}

func persisted(start string) string {
	return "<persisted-output>\nOutput too large (31.2KB). Full output saved to: /home/x/tool-results/b1.txt\n\nPreview (first 2KB):\n" +
		start + "\n...\n</persisted-output>"
}

func TestReviewDigestTakesTheBlockOfAReviewBlockCallFromItsStdin(t *testing.T) {
	big := `{"version":2,"run":2,"skill":"code-review","findings":[{"id":"F1","title":"` + strings.Repeat("x", 40) + `"}]}`
	path := transcript(t,
		userLine("u-task", "Build the parser."),
		assistantLine("a-big", bash("t-big", "solidtrace review block <<'EOF'\n"+big+"\nEOF")),
		userLine("u-big", []map[string]any{toolResult("t-big", persisted("```solidtrace-findings\n"+big[:30]), false)}),
		assistantLine("a-string", bash("t-string", "FOO=1 solidtrace review block <<< '"+callUpdateBlock+"'")),
		userLine("u-string", []map[string]any{toolResult("t-string", "", false)}),
		assistantLine("a-file", bash("t-file", "solidtrace review block < block.json")),
		userLine("u-file", []map[string]any{toolResult("t-file", persisted("```solidtrace-findings\n{\"version\":2"), false)}),
		assistantLine("a-none", bash("t-none", "solidtrace review block < block.json")),
		userLine("u-none", []map[string]any{toolResult("t-none", "", false)}),
	)

	code, stdout, stderr := runDigest(t, command.Env{}, "--file", path)

	if code != 0 {
		t.Fatalf("exit %d\n%s", code, stderr)
	}
	d := decodeDigest(t, stdout)
	want := []step{{"u-task", "task", ""}, {"u-big", "findings", ""}, {"u-string", "findings", ""}, {"u-file", "findings", ""}, {"u-none", "findings", ""}}
	if got := steps(d); !reflect.DeepEqual(got, want) {
		t.Fatalf("events: %v\nwant %v\n%s", got, want, stdout)
	}
	for i, block := range map[int]string{1: big, 2: callUpdateBlock} {
		var v any
		json.Unmarshal([]byte(block), &v)
		if !reflect.DeepEqual(d.Events[i]["findings"], v) || d.Events[i]["error"] != nil {
			t.Errorf("event %d: %v", i, d.Events[i])
		}
	}
	for i, want := range map[int]string{
		3: "the solidtrace-findings block has no closing ```",
		4: "the output of the solidtrace review command has no solidtrace-findings block",
	} {
		if e := d.Events[i]; e["findings"] != nil || e["error"] != want {
			t.Errorf("event %d: %v", i, e)
		}
	}
}

func TestReviewDigestTakesTheBlockOfACallWithFilesOnlyFromItsOutput(t *testing.T) {
	const partial = `{"version":3,"run":1,"findings":[{"id":"F1","from":"tests:1","decision":"fix"}]}`
	const noFence, noBlock = "the solidtrace-findings block has no closing ```", "the output of the solidtrace review command has no solidtrace-findings block"
	heredoc := " <<'EOF'\n" + partial + "\nEOF"
	cut := persisted("```solidtrace-findings\n{\"ver")
	cases := []struct {
		name, command, output string
		block, err            string
	}{
		{"whole", "solidtrace review block tests.json" + heredoc, fenced(callRunBlock), callRunBlock, ""},
		{"cut", "solidtrace review block tests.json" + heredoc, cut, "", noFence},
		{"a file after --save", `solidtrace review block --save "$run/f.json" "$run/tests.json"` + heredoc, cut, "", noFence},
		{"a file before --save", "solidtrace review block tests.json --save=f.json" + heredoc, cut, "", noFence},
		{"a file after the heredoc", "solidtrace review block <<'EOF' tests.json\n" + partial + "\nEOF", cut, "", noFence},
		{"a file after --", "solidtrace review block -- -tests.json" + heredoc, cut, "", noFence},
		{"refused in a pipe", "solidtrace review block tests.json <<'EOF' | tail -3\n" + partial + "\nEOF", "solidtrace review block: tests:2 has no decision", "", noBlock},
		{"only --save", "solidtrace review block --save f.json <<'EOF'\n" + callRunBlock + "\nEOF", cut, callRunBlock, ""},
		{"only --save=", "solidtrace review block --save=f.json <<'EOF'\n" + callRunBlock + "\nEOF", cut, callRunBlock, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			path := transcript(t,
				userLine("u-task", "Build the parser."),
				assistantLine("a-block", bash("t-block", c.command)),
				userLine("u-block", []map[string]any{toolResult("t-block", c.output, false)}),
			)

			code, stdout, stderr := runDigest(t, command.Env{}, "--file", path)

			d := decodeDigest(t, stdout)
			if want := []step{{"u-task", "task", ""}, {"u-block", "findings", ""}}; code != 0 || !reflect.DeepEqual(steps(d), want) {
				t.Fatalf("exit %d, events: %v\n%s", code, steps(d), stderr)
			}
			var want, wantErr any
			if c.block != "" {
				json.Unmarshal([]byte(c.block), &want)
			} else {
				wantErr = c.err
			}
			if e := d.Events[1]; !reflect.DeepEqual(e["findings"], want) || e["error"] != wantErr {
				t.Fatalf("event: %v", e)
			}
		})
	}
}

func TestReviewDigestTakesOnlyTheBlockCallsOfASubagentThatDidNotFail(t *testing.T) {
	projects := t.TempDir()
	folder := filepath.Join(projects, "-work")
	big := `{"version":2,"run":1,"skill":"code-review","findings":[{"id":"F3"}]}`
	writeLines(t, filepath.Join(folder, "s-1.jsonl"),
		in(userLine("m-task", "Build the parser."), "s-1", "2026-11-03T08:00:00Z"),
	)
	writeLines(t, filepath.Join(folder, "s-1", "subagents", "agent-a1.jsonl"),
		subagentLine(assistantLine("x-cat", bash("t-cat", "cat notes.md")), "a1", "2026-11-03T08:01:00Z"),
		subagentLine(userLine("x-cat-out", []map[string]any{toolResult("t-cat", fenced(callRunBlock), false)}), "a1", "2026-11-03T08:01:10Z"),
		subagentLine(assistantLine("x-fail", bash("t-fail", "solidtrace review block <<'EOF'\n"+callRunBlock+"\nEOF")), "a1", "2026-11-03T08:02:00Z"),
		subagentLine(userLine("x-fail-out", []map[string]any{toolResult("t-fail", "Exit code 1\nsolidtrace review block: head: is empty", true)}), "a1", "2026-11-03T08:02:10Z"),
		subagentLine(assistantLine("x-big", bash("t-big", "solidtrace review block <<'EOF'\n"+big+"\nEOF")), "a1", "2026-11-03T08:03:00Z"),
		subagentLine(userLine("x-big-out", []map[string]any{toolResult("t-big", persisted("```solidtrace-findings\n{\"ver"), false)}), "a1", "2026-11-03T08:03:10Z"),
	)

	code, stdout, stderr := runDigest(t, command.Env{ClaudeProjectsDir: projects}, "--session", "s-1")

	if code != 0 {
		t.Fatalf("exit %d\n%s", code, stderr)
	}
	d := decodeDigest(t, stdout)
	if got, want := steps(d), []step{{"m-task", "task", ""}, {"x-big-out", "findings", "a1"}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("events: %v\nwant %v\n%s", got, want, stdout)
	}
	var v any
	json.Unmarshal([]byte(big), &v)
	if !reflect.DeepEqual(d.Events[1]["findings"], v) {
		t.Errorf("block: %v", d.Events[1])
	}
}

func TestReviewDigestTakesTheBlocksThatACallPrintedThenTheRestOfItsStdin(t *testing.T) {
	const (
		base = "ffc4595591ae9877df1dcd76c955e7f59838b1f1"
		head = "31f14ba89ab48f34dc5335d119d18c15ca2e3a2d"
	)
	typed := `{"version":2,"run":1,"base":"$B","head":"$(git rev-parse HEAD)"}`
	checked := `{"version":2,"run":1,"base":"` + base + `","head":"` + head + `"}`
	second := `{"version":2,"run":2,"findings":[{"id":"F2"}]}`
	unquoted := "B=$(git merge-base main HEAD); echo $B; solidtrace review block <<EOF\n" + typed + "\nEOF"
	calls := []struct {
		uuid, command, output string
		failed                bool
		want                  []string
	}{
		{"dollar", unquoted, base + "\n" + fenced(checked), false, []string{checked}},
		{"quoted", "solidtrace review block <<'EOF'\n" + callRunBlock + "\nEOF", fenced(callRunBlock), false, []string{callRunBlock}},
		{"cut", "solidtrace review block <<'EOF'\n" + callRunBlock + "\nEOF\nsolidtrace review block <<'EOF'\n" + second + "\nEOF",
			persisted(fenced(callRunBlock) + "```solidtrace-findings\n{\"ver"), false, []string{callRunBlock, second}},
		{"first-discarded", "solidtrace review block <<'EOF' >/dev/null && echo ok\n" + callRunBlock + "\nEOF\nsolidtrace review block <<'EOF'\n" + second + "\nEOF",
			"ok\n" + fenced(second), false, []string{callRunBlock, second}},
		{"first-refused", "solidtrace review block <<'EOF' >/dev/null && echo ok\n" + callRunBlock + "\nEOF\nsolidtrace review block <<'EOF'\n" + second + "\nEOF",
			"solidtrace review block: the output goes to /dev/null\n" + fenced(second), false, []string{second}},
		{"names-changed", "solidtrace review block <<'EOF'\n" + typed + "\nEOF\nsolidtrace review block <<'EOF' >b.md\n" + second + "\nEOF",
			fenced(checked), false, []string{checked, second}},
		{"fixed-failed", unquoted + "\ngit commit -q -m x && solidtrace review fixed",
			"Exit code 1\n" + base + "\n" + fenced(checked) + "solidtrace review fixed: the commit " + head + " has no Review-Findings trailer", true, []string{checked}},
		{"refused", unquoted, "Exit code 1\n" + base + "\nsolidtrace review block: base: \"$B\" is not a commit of this repository", true, nil},
	}
	projects := t.TempDir()
	folder := filepath.Join(projects, "-work")
	at := func(i int) string { return fmt.Sprintf("2026-11-03T08:%02d:00Z", 10+i) }
	mainLines := []map[string]any{in(userLine("m-task", "Build the parser."), "s-1", "2026-11-03T08:00:00Z")}
	var subagentLines []map[string]any
	for i, c := range calls {
		mainLines = append(mainLines,
			in(assistantLine("a-m-"+c.uuid, bash("t-m-"+c.uuid, c.command)), "s-1", at(i)),
			in(userLine("m-"+c.uuid, []map[string]any{toolResult("t-m-"+c.uuid, c.output, c.failed)}), "s-1", at(i)))
		subagentLines = append(subagentLines,
			subagentLine(assistantLine("a-x-"+c.uuid, bash("t-x-"+c.uuid, c.command)), "a1", at(i)),
			subagentLine(userLine("x-"+c.uuid, []map[string]any{toolResult("t-x-"+c.uuid, c.output, c.failed)}), "a1", at(i)))
	}
	writeLines(t, filepath.Join(folder, "s-1.jsonl"), mainLines...)
	writeLines(t, filepath.Join(folder, "s-1", "subagents", "agent-a1.jsonl"), subagentLines...)

	code, stdout, stderr := runDigest(t, command.Env{ClaudeProjectsDir: projects}, "--session", "s-1")

	if code != 0 {
		t.Fatalf("exit %d\n%s", code, stderr)
	}
	got := map[string][]any{}
	for _, e := range decodeDigest(t, stdout).Events {
		if e["kind"] == "findings" {
			if e["error"] != nil {
				t.Errorf("%s: %v", e["uuid"], e["error"])
			}
			got[e["uuid"].(string)] = append(got[e["uuid"].(string)], e["findings"])
		}
	}
	want := map[string][]any{}
	for _, c := range calls {
		for _, block := range c.want {
			var v any
			json.Unmarshal([]byte(block), &v)
			want["m-"+c.uuid] = append(want["m-"+c.uuid], v)
			want["x-"+c.uuid] = append(want["x-"+c.uuid], v)
		}
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("blocks: %v\nwant %v", got, want)
	}
}

func TestReviewDigestStartsTheReviewAtTheEarliestFirstBlockOfASubagent(t *testing.T) {
	projects := t.TempDir()
	folder := filepath.Join(projects, "-work")
	writeLines(t, filepath.Join(folder, "s-1.jsonl"),
		in(userLine("m-task", "Build the parser in parts."), "s-1", "2026-11-03T08:00:00Z"),
		in(assistantLine("m-before", text("I start the parts.")), "s-1", "2026-11-03T08:01:00Z"),
		in(assistantLine("m-between", text("Part 2 is in review.")), "s-1", "2026-11-03T08:04:00Z"),
		in(assistantLine("m-review", toolUse("Skill", map[string]any{"skill": "code-review"})), "s-1", "2026-11-03T08:06:00Z"),
	)
	writeLines(t, filepath.Join(folder, "s-1", "subagents", "agent-a1.jsonl"),
		subagentLine(assistantLine("x-call", bash("t-x", "solidtrace review block <<'EOF'\n"+callRunBlock+"\nEOF")), "a1", "2026-11-03T08:05:00Z"),
		subagentLine(userLine("x-out", []map[string]any{toolResult("t-x", fenced(callRunBlock), false)}), "a1", "2026-11-03T08:05:00Z"),
	)
	writeLines(t, filepath.Join(folder, "s-1", "subagents", "agent-b2.jsonl"),
		subagentLine(assistantLine("y-call", bash("t-y", "solidtrace review block <<'EOF'\n"+callUpdateBlock+"\nEOF")), "b2", "2026-11-03T08:03:00Z"),
		subagentLine(userLine("y-out", []map[string]any{toolResult("t-y", fenced(callUpdateBlock), false)}), "b2", "2026-11-03T08:03:00Z"),
	)

	code, stdout, stderr := runDigest(t, command.Env{ClaudeProjectsDir: projects}, "--session", "s-1")

	if code != 0 {
		t.Fatalf("exit %d\n%s", code, stderr)
	}
	want := []step{
		{"m-task", "task", ""},
		{"y-out", "findings", "b2"},
		{"m-between", "agent_text", ""},
		{"x-out", "findings", "a1"},
		{"m-review", "review_start", ""},
	}
	if got := steps(decodeDigest(t, stdout)); !reflect.DeepEqual(got, want) {
		t.Fatalf("events: %v\nwant %v\n%s", got, want, stdout)
	}
}

func skillLoaded(uuid, folder, at string) map[string]any {
	l := in(userLine(uuid, []map[string]any{text("Base directory for this skill: " + folder + "\n\n# A skill")}), "s-1", at)
	l["isMeta"] = true
	return l
}

func blockCall(uuid, at string) []map[string]any {
	return []map[string]any{
		in(assistantLine("a-"+uuid, bash("t-"+uuid, "solidtrace review block <<'EOF'\n"+callRunBlock+"\nEOF")), "s-1", at),
		in(userLine(uuid, []map[string]any{toolResult("t-"+uuid, fenced(callRunBlock), false)}), "s-1", at),
	}
}

func TestReviewDigestGivesEachBlockThePluginVersionOfTheLatestSkillLoadOfItsTranscript(t *testing.T) {
	projects := t.TempDir()
	folder := filepath.Join(projects, "-work")
	lines := []map[string]any{in(userLine("m-task", "Build the parser."), "s-1", "2026-11-03T08:00:00Z")}
	lines = append(lines, blockCall("m-none", "2026-11-03T08:01:00Z")...)
	lines = append(lines, skillLoaded("m-load", "/home/x/.claude/plugins/cache/solidtrace/solidtrace/0.24.3/skills/code-review", "2026-11-03T08:02:00Z"),
		skillLoaded("m-other", "/home/x/.claude/plugins/cache/cursor-plugins/pstack/0.15.46/skills/poteto-mode", "2026-11-03T08:02:10Z"))
	lines = append(lines, blockCall("m-installed", "2026-11-03T08:03:00Z")...)
	lines = append(lines, skillLoaded("m-dir", "/work/cli/plugin/skills/code-review", "2026-11-03T08:04:00Z"))
	lines = append(lines, blockCall("m-plugin-dir", "2026-11-03T08:05:00Z")...)
	writeLines(t, filepath.Join(folder, "s-1.jsonl"), lines...)
	read := func(uuid, path, at string) map[string]any {
		return subagentLine(assistantLine(uuid, toolUse("Read", map[string]any{"file_path": path})), "a1", at)
	}
	writeLines(t, filepath.Join(folder, "s-1", "subagents", "agent-a1.jsonl"),
		read("x-read", "/home/x/.claude/plugins/cache/solidtrace/solidtrace-skills/0.24.1/skills/deep-review/SKILL.md", "2026-11-03T08:05:50Z"),
		subagentLine(assistantLine("x-cat", bash("t-cat", "cat /home/x/.claude/plugins/cache/solidtrace/solidtrace-skills/0.24.2/skills/deep-review/SKILL.md")), "a1", "2026-11-03T08:06:00Z"),
		read("x-edit", "/work/cli/plugin/skills/deep-review/SKILL.md", "2026-11-03T08:06:10Z"),
		subagentLine(assistantLine("x-call", bash("t-x", "solidtrace review block <<'EOF'\n"+callRunBlock+"\nEOF")), "a1", "2026-11-03T08:07:00Z"),
		subagentLine(userLine("x-out", []map[string]any{toolResult("t-x", fenced(callRunBlock), false)}), "a1", "2026-11-03T08:07:00Z"),
	)

	code, stdout, stderr := runDigest(t, command.Env{ClaudeProjectsDir: projects}, "--session", "s-1")

	if code != 0 {
		t.Fatalf("exit %d\n%s", code, stderr)
	}
	plugins := map[string]any{}
	for _, e := range decodeDigest(t, stdout).Events {
		if e["kind"] == "findings" {
			plugins[e["uuid"].(string)] = e["plugin"]
		}
	}
	want := map[string]any{"m-none": nil, "m-installed": "0.24.3", "m-plugin-dir": nil, "x-out": "0.24.2"}
	if !reflect.DeepEqual(plugins, want) {
		t.Fatalf("plugins: %v\nwant %v\n%s", plugins, want, stdout)
	}
}

func TestReviewDigestGivesThePluginOfTheLatestSkillLoadOfItsSessions(t *testing.T) {
	projects := t.TempDir()
	folder := filepath.Join(projects, "-work")
	load := func(session, folder, at string) map[string]any {
		return in(skillLoaded("m-"+session, folder, at), session, at)
	}
	installed := "/home/x/.claude/plugins/cache/solidtrace/solidtrace/%s/skills/open-pr"
	writeLines(t, filepath.Join(folder, "s-1.jsonl"), load("s-1", fmt.Sprintf(installed, "0.24.3"), "2026-11-03T08:03:00Z"))
	writeLines(t, filepath.Join(folder, "s-2.jsonl"), load("s-2", fmt.Sprintf(installed, "0.25.0"), "2026-11-03T08:02:00Z"))
	writeLines(t, filepath.Join(folder, "s-3.jsonl"), load("s-3", fmt.Sprintf(installed, "0.25.0"), "2026-11-03T08:01:00Z"),
		in(skillLoaded("m-s-3-dir", "/work/cli/plugin/skills/open-pr", "2026-11-03T08:04:00Z"), "s-3", "2026-11-03T08:04:00Z"))

	for _, c := range []struct {
		sessions []string
		want     string
	}{
		{[]string{"s-2"}, "0.25.0"},
		{[]string{"s-1", "s-2"}, "0.24.3"},
		{[]string{"s-2", "s-1"}, "0.24.3"},
		{[]string{"s-1", "s-3"}, ""},
	} {
		var args []string
		for _, s := range c.sessions {
			args = append(args, "--session", s)
		}
		code, stdout, stderr := runDigest(t, command.Env{ClaudeProjectsDir: projects}, args...)

		if code != 0 {
			t.Fatalf("%v: exit %d\n%s", c.sessions, code, stderr)
		}
		if got := decodeDigest(t, stdout).Plugin; got != c.want {
			t.Errorf("%v: plugin %q, want %q", c.sessions, got, c.want)
		}
	}
}

func spent(l map[string]any, id string, tokens int) map[string]any {
	m := l["message"].(map[string]any)
	m["id"] = id
	m["usage"] = map[string]any{"input_tokens": tokens, "output_tokens": 2 * tokens,
		"cache_read_input_tokens": 3 * tokens, "cache_creation_input_tokens": 4 * tokens}
	return l
}

func costs(d digest) map[string]any {
	out := map[string]any{}
	for _, e := range d.Events {
		if e["kind"] == "findings" {
			out[e["uuid"].(string)] = e["cost"]
		}
	}
	return out
}

func cost(seconds, tokens int) map[string]any {
	return map[string]any{"seconds": float64(seconds), "input_tokens": float64(tokens), "output_tokens": float64(2 * tokens),
		"cache_read_tokens": float64(3 * tokens), "cache_creation_tokens": float64(4 * tokens)}
}

func TestReviewDigestGivesEachBlockTheTimeAndTheTokensOfItsSpan(t *testing.T) {
	projects := t.TempDir()
	folder := filepath.Join(projects, "-work")
	at := func(l map[string]any, time string) map[string]any { return in(l, "s-1", "2026-11-03T08:"+time+"Z") }
	writeLines(t, filepath.Join(folder, "s-1.jsonl"),
		at(userLine("m-task", "Build the parser."), "00:00"),
		at(spent(assistantLine("m-before", text("I build it.")), "msg-0", 1000), "00:30"),
		at(spent(assistantLine("m-start", toolUse("Skill", map[string]any{"skill": "code-review"})), "msg-s", 20), "01:00"),
		at(spent(assistantLine("m-1a", map[string]any{"type": "thinking", "thinking": "x"}), "msg-1", 10), "02:00"),
		at(spent(assistantLine("m-1b", text("I start the reviewer.")), "msg-1", 10), "02:01"),
		at(spent(assistantLine("m-1c", toolUse("Agent", map[string]any{"prompt": "Review it."})), "msg-1", 10), "02:02"),
		at(spent(assistantLine("m-2a", map[string]any{"type": "thinking", "thinking": "y"}), "msg-2", 1), "03:00"),
		at(spent(assistantLine("m-2b", text("I record the block.")), "msg-2", 1), "03:01"),
		at(spent(assistantLine("m-2c", bash("t-b", "solidtrace review block <<'EOF'\n"+callRunBlock+"\nEOF")), "msg-2", 1), "03:02"),
		at(userLine("m-block", []map[string]any{toolResult("t-b", fenced(callRunBlock), false)}), "04:00"),
		at(spent(assistantLine("m-3", bash("t-u", "solidtrace review fixed HEAD")), "msg-3", 7), "05:00"),
		at(userLine("m-update", []map[string]any{toolResult("t-u", fenced(callUpdateBlock), false)}), "05:30"),
	)
	subagent := func(id, first string, tokens int) {
		writeLines(t, filepath.Join(folder, "s-1", "subagents", "agent-"+id+".jsonl"),
			subagentLine(userLine(id+"-prompt", "Review it."), id, "2026-11-03T08:"+first+"Z"),
			subagentLine(spent(assistantLine(id+"-1", text("A finding.")), id+"-msg", tokens), id, "2026-11-03T08:"+first+"Z"),
			subagentLine(spent(assistantLine(id+"-2", text("Done.")), id+"-msg", tokens), id, "2026-11-03T08:"+first+"Z"),
		)
	}
	subagent("early", "00:40", 500)
	subagent("late", "02:30", 100)

	code, stdout, stderr := runDigest(t, command.Env{ClaudeProjectsDir: projects}, "--session", "s-1")

	if code != 0 {
		t.Fatalf("exit %d\n%s", code, stderr)
	}
	want := map[string]any{"m-block": cost(180, 20+10+1+100), "m-update": cost(90, 7)}
	if got := costs(decodeDigest(t, stdout)); !reflect.DeepEqual(got, want) {
		t.Fatalf("costs: %v\nwant %v", got, want)
	}
}

func TestReviewDigestStartsASpanAtTheFirstLineOrAtARunOfAnInstalledSkill(t *testing.T) {
	skills := "/home/x/.claude/plugins/cache/solidtrace/solidtrace/0.28.0/skills/"
	at := func(l map[string]any, time string) map[string]any { return in(l, "s-1", "2026-11-03T09:"+time+"Z") }
	path := transcript(t,
		at(userLine("u-task", "Build the parser."), "00:00"),
		at(spent(assistantLine("a-work", text("Built.")), "msg-1", 5), "00:10"),
		at(assistantLine("a-findings", toolUse("Read", map[string]any{"file_path": skills + "code-review/findings.md"})), "00:12"),
		skillLoaded("u-dir", "/work/cli/plugin/skills/code-review", "2026-11-03T09:00:14Z"),
		at(spent(assistantLine("a-block", bash("t-b", "solidtrace review block <<'EOF'\n"+callRunBlock+"\nEOF")), "msg-2", 3), "00:20"),
		at(userLine("u-block", []map[string]any{toolResult("t-b", fenced(callRunBlock), false)}), "00:30"),
		at(spent(assistantLine("a-other", text("Next, the deep review.")), "msg-3", 100), "00:40"),
		at(spent(assistantLine("a-cat", bash("t-cat", "cat "+skills+"deep-review/SKILL.md")), "msg-4", 2), "01:00"),
		at(spent(assistantLine("a-block2", bash("t-b2", "solidtrace review block <<'EOF'\n"+callRunBlock+"\nEOF")), "msg-5", 1), "01:10"),
		at(userLine("u-block2", []map[string]any{toolResult("t-b2", fenced(callRunBlock), false)}), "01:30"),
	)

	code, stdout, stderr := runDigest(t, command.Env{}, "--file", path)

	if code != 0 {
		t.Fatalf("exit %d\n%s", code, stderr)
	}
	want := map[string]any{"u-block": cost(30, 5+3), "u-block2": cost(30, 2+1)}
	if got := costs(decodeDigest(t, stdout)); !reflect.DeepEqual(got, want) {
		t.Fatalf("costs: %v\nwant %v", got, want)
	}
}

func TestReviewDigestStartsASpanAtABashCallThatNamesAnInstalledSkillsFolderAndASKILLmd(t *testing.T) {
	skills := "/home/u/.claude/plugins/cache/m/solidtrace/0.27.1/skills"
	for _, c := range []struct {
		name, command string
		starts        bool
	}{
		{"a cd to the folder", "cd " + skills + "; cat deep-review/SKILL.md", true},
		{"the folder in a variable", "P=" + skills + "; cat $P/deep-review/SKILL.md", true},
		{"other files of a skill", "B=" + skills + "/code-review; cat $B/models.md $B/findings.md", false},
		{"a file that is not SKILL.md", "cat " + skills + "/open-pr/record.md", false},
		{"a folder with no version", "cat cli/plugin/skills/deep-review/SKILL.md", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			at := func(l map[string]any, time string) map[string]any { return in(l, "s-1", "2026-11-03T09:"+time+"Z") }
			path := transcript(t,
				at(userLine("u-task", "Build the parser."), "00:00"),
				at(spent(assistantLine("a-block", bash("t-b", "solidtrace review block <<'EOF'\n"+callRunBlock+"\nEOF")), "msg-1", 3), "00:20"),
				at(userLine("u-block", []map[string]any{toolResult("t-b", fenced(callRunBlock), false)}), "00:30"),
				at(spent(assistantLine("a-other", text("Next, the deep review.")), "msg-2", 100), "00:40"),
				at(spent(assistantLine("a-cmd", bash("t-cmd", c.command)), "msg-3", 2), "01:00"),
				at(spent(assistantLine("a-block2", bash("t-b2", "solidtrace review block <<'EOF'\n"+callRunBlock+"\nEOF")), "msg-4", 1), "01:10"),
				at(userLine("u-block2", []map[string]any{toolResult("t-b2", fenced(callRunBlock), false)}), "01:30"),
			)

			code, stdout, stderr := runDigest(t, command.Env{}, "--file", path)

			if code != 0 {
				t.Fatalf("exit %d\n%s", code, stderr)
			}
			want := cost(60, 100+2+1)
			if c.starts {
				want = cost(30, 2+1)
			}
			if got := costs(decodeDigest(t, stdout))["u-block2"]; !reflect.DeepEqual(got, want) {
				t.Fatalf("cost: %v\nwant %v", got, want)
			}
		})
	}
}

func TestReviewDigestKeepsADecisionBlockAndDoesNotStartTheReviewAtIt(t *testing.T) {
	decisions := `{"version":3,"decisions":[{"id":"D1","by":"person","decision":"d","why":"w","alternatives":[]}]}`
	path := transcript(t,
		userLine("u-task", "Build the parser."),
		assistantLine("a-decide", bash("t-decide", "solidtrace review block <<'EOF'\n"+decisions+"\nEOF")),
		userLine("u-decide", []map[string]any{toolResult("t-decide", fenced(decisions), false)}),
		assistantLine("a-build", text("I build the parser.")),
		assistantLine("a-block", bash("t-block", "solidtrace review block <<'EOF'\n"+callRunBlock+"\nEOF")),
		userLine("u-block", []map[string]any{toolResult("t-block", fenced(callRunBlock), false)}),
		assistantLine("a-text", text("The review is recorded.")),
	)

	code, stdout, stderr := runDigest(t, command.Env{}, "--file", path)

	if code != 0 {
		t.Fatalf("exit %d\n%s", code, stderr)
	}
	want := []step{{"u-task", "task", ""}, {"u-decide", "findings", ""}, {"u-block", "findings", ""}, {"a-text", "agent_text", ""}}
	if got := steps(decodeDigest(t, stdout)); !reflect.DeepEqual(got, want) {
		t.Fatalf("events: %v\nwant %v", got, want)
	}
}

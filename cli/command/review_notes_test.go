package command_test

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/solidtrace/cli/command"
)

type agentTranscript struct {
	id, agentType string
	lines         []map[string]any
}

func jsonBlock(notes string) string { return "```json\n" + notes + "\n```" }

func handback(uuid, message, at string) map[string]any {
	return subagentLine(assistantLine(uuid, toolUse("SubagentHandback", map[string]any{"message": message})), "", at)
}

func says(uuid, message, at string) map[string]any {
	return subagentLine(assistantLine(uuid, text(message)), "", at)
}

func asked(uuid, message, at string) map[string]any {
	return subagentLine(userLine(uuid, message), "", at)
}

func runNotes(t *testing.T, agents ...agentTranscript) (int, string, string) {
	t.Helper()
	projects, project := finalProjects(t)
	folder := filepath.Join(project, finalSession, "subagents")
	for _, a := range agents {
		writeLines(t, filepath.Join(folder, "agent-"+a.id+".jsonl"), a.lines...)
		writeFile(t, filepath.Join(folder, "agent-"+a.id+".meta.json"), `{"agentType":"`+a.agentType+`","description":"d"}`)
	}
	var stdout, stderr bytes.Buffer
	code := command.Run(context.Background(), []string{"review", "notes"},
		command.Env{Stdout: &stdout, Stderr: &stderr, ClaudeProjectsDir: projects, ClaudeSessionID: finalSession})
	return code, stdout.String(), stderr.String()
}

const writer = "solidtrace:record-writer"

func TestReviewNotesPrintsTheNotesOfTheNewestRecordWriter(t *testing.T) {
	const old, wanted = `{"story": "old"}`, "{\"story\": \"a <b> & c\",\n \"events\": []}"
	oldLines := []map[string]any{asked("p", "Write the notes.", "2026-11-03T08:00:00Z"), handback("h", jsonBlock(old), "2026-11-03T08:01:00Z")}
	cases := map[string][]agentTranscript{
		"a handback": {{"a1", writer, []map[string]any{asked("p", "Write the notes.", "2026-11-03T08:00:00Z"),
			handback("h", "The notes:\n\n"+jsonBlock(wanted), "2026-11-03T08:01:00Z"),
			subagentLine(userLine("r", []map[string]any{toolResult("t", "Delivered.", false)}), "", "2026-11-03T08:01:01Z")}}},
		"a text": {{"a1", writer, []map[string]any{says("t", jsonBlock(wanted), "2026-11-03T08:01:00Z")}}},
		"a text, then a handback": {{"a1", writer, []map[string]any{says("t", jsonBlock(old), "2026-11-03T08:01:00Z"),
			handback("h", jsonBlock(wanted), "2026-11-03T08:02:00Z")}}},
		"the last of two json blocks": {{"a1", writer, []map[string]any{handback("h", jsonBlock(old)+"\nThen:\n"+jsonBlock(wanted)+"\nDone.", "2026-11-03T08:01:00Z")}}},
		"a second reply after a refusal": {{"a1", writer, append(oldLines, asked("no", "The notes were refused.", "2026-11-03T08:02:00Z"),
			handback("h2", jsonBlock(wanted), "2026-11-03T08:03:00Z"))}},
		"an API error after the reply": {{"a1", writer, []map[string]any{handback("h", jsonBlock(wanted), "2026-11-03T08:01:00Z"), func() map[string]any {
			l := says("e", "API Error: 529", "2026-11-03T08:02:00Z")
			l["message"].(map[string]any)["model"] = "<synthetic>"
			return l
		}()}}},
		"two record writers, the first id is the newest": {
			{"a1", writer, []map[string]any{handback("h", jsonBlock(wanted), "2026-11-03T09:00:00Z")}},
			{"b2", writer, oldLines}},
		"two record writers, the last id is the newest": {
			{"a1", writer, oldLines},
			{"b2", writer, []map[string]any{handback("h", jsonBlock(wanted), "2026-11-03T09:00:00Z")}}},
		"the older record writer answers again": {
			{"a1", writer, append(oldLines, asked("no", "The notes were refused.", "2026-11-03T10:00:00Z"), handback("h2", jsonBlock(wanted), "2026-11-03T10:01:00Z"))},
			{"b2", writer, []map[string]any{handback("h", jsonBlock(old), "2026-11-03T09:00:00Z")}}},
		"another subagent with a newer json block": {
			{"a1", writer, []map[string]any{handback("h", jsonBlock(wanted), "2026-11-03T08:01:00Z")}},
			{"b2", "general-purpose", []map[string]any{handback("h", jsonBlock(old), "2026-11-03T09:00:00Z")}}},
	}
	for name, agents := range cases {
		t.Run(name, func(t *testing.T) {
			code, out, stderr := runNotes(t, agents...)

			if code != 0 || stderr != "" || out != wanted+"\n" {
				t.Fatalf("exit %d\nstdout: %s\nstderr: %s", code, out, stderr)
			}
		})
	}
}

func TestReviewNotesSaysWhyItHasNoNotes(t *testing.T) {
	good := agentTranscript{"a1", writer, []map[string]any{handback("h", jsonBlock(`{"story": "old"}`), "2026-11-03T08:01:00Z")}}
	cases := []struct {
		name   string
		agents []agentTranscript
		want   string
	}{
		{"no subagent", nil, "the Agent session " + finalSession + " has no solidtrace:record-writer subagent"},
		{"only another subagent", []agentTranscript{{"b2", "general-purpose", good.lines}}, "has no solidtrace:record-writer subagent"},
		{"a reply with no json block", []agentTranscript{good, {"b2", writer, []map[string]any{handback("h", "I cannot read the digest.", "2026-11-03T09:00:00Z")}}},
			"the solidtrace:record-writer b2: the last reply has no ```json block"},
		{"a last reply with no json block", []agentTranscript{{"a1", writer, append(good.lines, says("t", "Done.", "2026-11-03T08:02:00Z"))}},
			"the solidtrace:record-writer a1: the last reply has no ```json block"},
		{"a json block with no end", []agentTranscript{{"a1", writer, []map[string]any{handback("h", jsonBlock("{}")+"\n```json\n{}", "2026-11-03T08:01:00Z")}}},
			"the last ```json block of the last reply has no closing ```"},
		{"JSON that is not valid", []agentTranscript{{"a1", writer, []map[string]any{handback("h", jsonBlock(`{"story": }`), "2026-11-03T08:01:00Z")}}},
			"the last ```json block of the last reply: not valid JSON"},
		{"a refusal with no answer", []agentTranscript{{"a1", writer, append(good.lines, asked("no", "The notes were refused.", "2026-11-03T08:02:00Z"))}},
			"the solidtrace:record-writer a1 has not replied to its last message"},
		{"a newer record writer that still works", []agentTranscript{good, {"b2", writer, []map[string]any{asked("p", "Write the notes.", "2026-11-03T09:00:00Z")}}},
			"the solidtrace:record-writer b2 has not replied to its last message"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			code, out, stderr := runNotes(t, c.agents...)

			if code != 1 || out != "" || !strings.HasPrefix(stderr, "solidtrace review notes: ") || !strings.Contains(stderr, c.want) {
				t.Fatalf("exit %d\nstdout: %s\nstderr: %s\nwant %q", code, out, stderr, c.want)
			}
		})
	}
}

func TestReviewNotesNeedsAnAgentSession(t *testing.T) {
	for _, c := range []struct {
		args []string
		code int
		want string
	}{
		{nil, 1, "no Agent session: run this from Claude Code, or give --session"},
		{[]string{"--session", "0b6c2f1e"}, 1, "no transcript of the Agent session 0b6c2f1e"},
		{[]string{"notes.json"}, 2, "give only --session ID"},
	} {
		projects, _ := finalProjects(t)
		var stderr bytes.Buffer
		code := command.Run(context.Background(), append([]string{"review", "notes"}, c.args...),
			command.Env{Stdout: &bytes.Buffer{}, Stderr: &stderr, ClaudeProjectsDir: projects})
		if code != c.code || !strings.Contains(stderr.String(), c.want) {
			t.Errorf("%v: exit %d: %s", c.args, code, stderr.String())
		}
	}
}

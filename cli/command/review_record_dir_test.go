package command_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/solidtrace/cli/command"
	"github.com/solidtrace/cli/credentials"
)

// recordFolder is the folder of a Review record, one hour after its review
// record start, with an Agent session that can have a record writer.
type recordFolder struct {
	t                      *testing.T
	dir, projects, project string
	started                time.Time
	env                    command.Env
}

func newRecordFolder(t *testing.T) recordFolder {
	t.Helper()
	projects, project := finalProjects(t)
	f := recordFolder{t: t, dir: t.TempDir(), projects: projects, project: project, started: time.Now().Add(-time.Hour)}
	f.write("digest.json", recordDigest)
	f.write("record0.json", `{"round": 3}`)
	if err := os.Chtimes(filepath.Join(f.dir, "record0.json"), f.started, f.started); err != nil {
		t.Fatal(err)
	}
	f.env = command.Env{ClaudeProjectsDir: projects, ClaudeSessionID: finalSession, ConfigDir: t.TempDir()}
	return f
}

func (f recordFolder) write(name, text string) { writeFile(f.t, filepath.Join(f.dir, name), text) }

func (f recordFolder) writer(lines ...map[string]any) {
	f.t.Helper()
	base := filepath.Join(f.project, finalSession, "subagents", "agent-w1")
	writeLines(f.t, base+".jsonl", lines...)
	writeFile(f.t, base+".meta.json", `{"agentType":"`+writer+`"}`)
}

func stamp(at time.Time) string { return at.UTC().Format(time.RFC3339Nano) }

func notesAt(at time.Time, notes string) map[string]any {
	l := handback("h-"+stamp(at), jsonBlock(notes), stamp(at))
	l["message"].(map[string]any)["model"] = "claude-sonnet-5-6"
	l["effort"] = "medium"
	return l
}

func (f recordFolder) finish(args ...string) (int, string, string) {
	f.t.Helper()
	var stdout, stderr bytes.Buffer
	env := f.env
	env.Stdout, env.Stderr = &stdout, &stderr
	code := command.Run(context.Background(), append([]string{"review", "record", "finish", f.dir}, args...), env)
	return code, stdout.String(), stderr.String()
}

func (f recordFolder) mustFinish(args ...string) string {
	f.t.Helper()
	code, stdout, stderr := f.finish(args...)
	if code != 0 {
		f.t.Fatalf("review record finish %v: exit %d\n%s%s", args, code, stdout, stderr)
	}
	return stdout
}

func (f recordFolder) record() map[string]any {
	f.t.Helper()
	data, err := os.ReadFile(filepath.Join(f.dir, "record.json"))
	if err != nil {
		f.t.Fatal(err)
	}
	var r map[string]any
	if err := json.Unmarshal(data, &r); err != nil {
		f.t.Fatal(err)
	}
	return r
}

func (f recordFolder) hasRecord() bool {
	_, err := os.Stat(filepath.Join(f.dir, "record.json"))
	return err == nil
}

func startedFrom(r map[string]any) any { return r["story"].(map[string]any)["started_from"] }

func TestReviewRecordStartWritesTheDigestAndTheRecordOfTheSessionsUsed(t *testing.T) {
	projects, project := finalProjects(t)
	block := "```solidtrace-findings\n" + `{"version":2,"run":1,"skill":"code-review","trigger":"agent","stage":"step","step":"one","base":"` + hashA +
		`","head":"` + hashB + `","reviewers":[],"verifier":null,"findings":[],"confirmations":[],"dropped":{}}` + "\n```"
	writeLines(t, filepath.Join(project, "s-one.jsonl"), userLine("u1", "Build the parser."), assistantLine("a1", text(block)))
	writeLines(t, filepath.Join(project, "s-two.jsonl"), userLine("u2", "Write the docs."))
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "sessions-used.json"), `[{"id":"s-one","why":"the current session"},{"id":"s-two","why":"made 1 commit"}]`)
	writeFile(t, filepath.Join(dir, "record.json"), "an older record")
	var stdout, stderr bytes.Buffer
	code := command.Run(context.Background(), []string{"review", "record", "start", dir, "--round", "2"},
		command.Env{Stdout: &stdout, Stderr: &stderr, ClaudeProjectsDir: projects})
	if code != 0 || !strings.HasPrefix(stdout.String(), "record: round 2, 1 review runs, 0 findings.") {
		t.Fatalf("exit %d\n%s%s", code, stdout.String(), stderr.String())
	}
	var digest struct{ Sessions []struct{ ID string } }
	var record struct {
		Round   int
		Reviews []any
	}
	for name, v := range map[string]any{"digest.json": &digest, "record0.json": &record} {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err == nil {
			err = json.Unmarshal(data, v)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(digest.Sessions) != 2 || record.Round != 2 || len(record.Reviews) != 1 {
		t.Errorf("digest %+v, record %+v: want the two sessions, round 2 and one run", digest, record)
	}
	if _, err := os.Stat(filepath.Join(dir, "record.json")); !os.IsNotExist(err) {
		t.Errorf("the record of an earlier start is still there: %v", err)
	}
}

func TestReviewRecordStartRefusesAFolderWithNoSessionItCanRead(t *testing.T) {
	for name, c := range map[string]struct {
		used, want string
		args       []string
		code       int
	}{
		"no file":            {"", "no such file", nil, 1},
		"no session":         {"[]", "has no session", nil, 1},
		"an unknown session": {`[{"id":"s-none"}]`, "no transcript of the Agent session s-none", nil, 1},
		"not JSON":           {"s-one", "sessions-used.json", nil, 1},
		"round 0":            {`[{"id":"` + finalSession + `"}]`, "--round 1 or more", []string{"--round", "0"}, 2},
	} {
		t.Run(name, func(t *testing.T) {
			projects, _ := finalProjects(t)
			dir := t.TempDir()
			if c.used != "" {
				writeFile(t, filepath.Join(dir, "sessions-used.json"), c.used)
			}
			var stdout, stderr bytes.Buffer
			code := command.Run(context.Background(), append([]string{"review", "record", "start", dir}, c.args...),
				command.Env{Stdout: &stdout, Stderr: &stderr, ClaudeProjectsDir: projects})
			if code != c.code || !strings.Contains(stderr.String(), c.want) {
				t.Errorf("exit %d, stderr %q: want exit %d with %q", code, stderr.String(), c.code, c.want)
			}
		})
	}
}

func TestReviewRecordFinishTakesTheNotesTheRoundAndTheWriter(t *testing.T) {
	f := newRecordFolder(t)
	f.writer(notesAt(f.started.Add(time.Minute), recordNotes))
	stdout := f.mustFinish()
	r := f.record()
	by, _ := r["notes_by"].(map[string]any)
	if r["round"] != 3.0 || startedFrom(r) != "Build the parser." || r["pr"] != nil || by["model"] != "sonnet" || by["effort"] != "medium" {
		t.Errorf("round %v, story %v, pr %v, notes_by %v", r["round"], r["story"], r["pr"], by)
	}
	for _, want := range []string{"record: round 3, 11 findings", "- The parser.\n", "- 1.F4 Spec (code-review parser-01): t4\n"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("finish does not print %q for the PR body:\n%s", want, stdout)
		}
	}

	f.write("body.md", "## Why\n\nA parser.\n")
	stdout = f.mustFinish()
	if strings.Count(stdout, "\n") != 1 {
		t.Errorf("finish with a body prints more than the line of the record:\n%s", stdout)
	}
	if got := f.record()["pr_body"]; got != "## Why\n\nA parser.\n" {
		t.Errorf("pr_body is %q", got)
	}
}

func TestReviewRecordFinishRefusesNotesThatItCannotUse(t *testing.T) {
	bad := strings.Replace(recordNotes, `"finding": "1.F6"`, `"finding": "9.F9"`, 1)
	for name, c := range map[string]struct {
		lines func(f recordFolder) []map[string]any
		want  string
	}{
		"a finding that is not in the record": {func(f recordFolder) []map[string]any {
			return []map[string]any{notesAt(f.started.Add(time.Minute), bad)}
		}, `"9.F9" is not in the record`},
		"a writer that has not answered": {func(f recordFolder) []map[string]any {
			return []map[string]any{notesAt(f.started.Add(time.Minute), recordNotes), asked("q", "Repair the notes.", stamp(f.started.Add(2*time.Minute)))}
		}, "has not replied to its last message"},
		"the writer of an earlier round": {func(f recordFolder) []map[string]any {
			return []map[string]any{notesAt(f.started.Add(-time.Minute), recordNotes)}
		}, "is older than the digest"},
		"no writer": {nil, "has no solidtrace:record-writer subagent"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newRecordFolder(t)
			if c.lines != nil {
				f.writer(c.lines(f)...)
			}
			code, _, stderr := f.finish()
			if code != 1 || !strings.Contains(stderr, c.want) || f.hasRecord() {
				t.Errorf("exit %d, a record: %v, stderr %q: want exit 1 with %q and no record", code, f.hasRecord(), stderr, c.want)
			}
		})
	}
}

func TestReviewRecordFinishKeepsARecordWithProblemsUntilTheWriterAnswersAgain(t *testing.T) {
	f := newRecordFolder(t)
	noStory := strings.Replace(recordNotes, `"changes": ["The parser."]`, `"changes": []`, 1)
	first := notesAt(f.started.Add(time.Minute), noStory)
	f.writer(first)
	code, stdout, _ := f.finish()
	if code != 1 || !strings.Contains(stdout, "problem: story.changes is empty") || !strings.Contains(stdout, "Counts:\n") || !f.hasRecord() {
		t.Fatalf("exit %d, a record: %v\n%s", code, f.hasRecord(), stdout)
	}
	f.write("body.md", "A parser.\n")
	f.mustFinish()

	f.writer(first, notesAt(time.Now().Add(time.Minute), recordNotes))
	f.mustFinish()
	if changes := f.record()["story"].(map[string]any)["changes"].([]any); len(changes) != 1 {
		t.Errorf("the record does not have the new notes: changes %v", changes)
	}
}

func TestReviewRecordFinishWithNoNotesStaysSoInTheNextCalls(t *testing.T) {
	f := newRecordFolder(t)
	f.writer(notesAt(f.started.Add(time.Minute), `{"events": [{"finding": "9.F9"}]}`))
	f.mustFinish("--no-notes")
	f.write("body.md", "A parser.\n")
	f.mustFinish("--pr", "none")
	if r := f.record(); r["notes_by"] != nil || r["pr"] != nil || len(r["findings"].([]any)) == 0 {
		t.Errorf("notes_by %v, pr %v, %d findings", r["notes_by"], r["pr"], len(r["findings"].([]any)))
	}
}

// The Agent session refuses such a record, and the notes cannot repair it.
func TestReviewRecordFinishWithNoNotesNamesTheProblemOfACriterionAndKeepsTheRecord(t *testing.T) {
	f := newRecordFolder(t)
	block := acceptanceBlock("u-acc", 1, "Secrets", `{"id": "AC1", "text": "It saves.", "status": "not_proved", "finding": "F1"}`,
		acceptanceFinding("F1", "ask"))
	digest := `{"sessions": [{"id": "s1", "title": "Parser"}], "reviews": 1, "events": [` + block +
		`, {"seq": 1, "session": "s1", "uuid": "u-upd", "time": "2026-11-03T08:05:00Z", "kind": "findings", "findings":
		{"version": 2, "update": 1, "findings": [{"id": "F1", "events": [{"type": "triage", "decision": "defer", "why": "later"}]}]}}]}`
	f.write("digest.json", digest)
	f.writer(notesAt(f.started.Add(time.Minute), `{"events": [{"finding": "9.F9"}]}`))
	code, stdout, stderr := f.finish("--no-notes")
	if code != 1 || !strings.Contains(stdout, "problem: ") || !strings.Contains(stdout, "AC1") {
		t.Fatalf("exit %d, want 1 with the problem of AC1\n%s%s", code, stdout, stderr)
	}
	f.write("body.md", "A parser.\n")
	f.mustFinish()
	if code, _, stderr := f.finish("--pr", "none"); code != 1 || strings.Contains(stderr, "9.F9") || !strings.Contains(stderr, "AC1") {
		t.Errorf("with --pr: exit %d, stderr %q: want the problem of AC1, not the refused notes", code, stderr)
	}
}

func TestReviewRecordFinishWithAPRWritesTheRecordToItsAgentSession(t *testing.T) {
	const pr = "https://github.com/acme/shop/pull/7"
	for name, c := range map[string]struct {
		signedIn bool
		socket   string
		want     string
	}{
		"signed in":     {true, "", "link: https://console.example.com/acme/review_records/record?key=https%3A%2F%2Fgithub.com%2Facme%2Fshop%2Fpull%2F7"},
		"not signed in": {false, "", "no link: the CLI is not signed in"},
		"in a Run":      {true, "/run/agent.sock", "no link: the Dispatcher or the agent VM image is too old to give it"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newRecordFolder(t)
			f.env.AgentSocket = c.socket
			if c.signedIn {
				if err := (credentials.Store{Dir: f.env.ConfigDir}).Save(credentials.Credentials{InstanceURL: "https://console.example.com/",
					Organization: &credentials.Organization{Name: "Acme", Slug: "acme"}}); err != nil {
					t.Fatal(err)
				}
			}
			f.writer(notesAt(f.started.Add(time.Minute), recordNotes))
			f.write("body.md", "A parser.\n")
			lines := strings.Split(strings.TrimSpace(f.mustFinish("--pr", pr)), "\n")
			if len(lines) != 2 || lines[1] != c.want {
				t.Errorf("finish prints %q, want the line of the record, then %q", lines, c.want)
			}
			kept, err := os.ReadFile(recordFile(f.project, 3, pr))
			if err != nil {
				t.Fatal(err)
			}
			var r map[string]any
			if err := json.Unmarshal(kept, &r); err != nil || r["pr"] != pr || r["pr_body"] != "A parser.\n" {
				t.Errorf("the kept record has pr %v and pr_body %q (%v)", r["pr"], r["pr_body"], err)
			}
		})
	}
}

func TestReviewRecordFinishRefusesABodyThatIsTooLongOrThatAPRDoesNotHave(t *testing.T) {
	f := newRecordFolder(t)
	f.writer(notesAt(f.started.Add(time.Minute), recordNotes))
	if code, _, stderr := f.finish("--pr", "none"); code != 1 || !strings.Contains(stderr, "body.md") {
		t.Errorf("a PR with no body.md: exit %d, %q", code, stderr)
	}
	f.write("body.md", strings.Repeat("line\n", 61))
	if code, _, stderr := f.finish(); code != 1 || !strings.Contains(stderr, "61 lines, more than the limit of 60") {
		t.Errorf("a body of 61 lines: exit %d, %q", code, stderr)
	}
}

func TestReviewRecordFinishNeedsReviewRecordStart(t *testing.T) {
	f := newRecordFolder(t)
	if err := os.Remove(filepath.Join(f.dir, "record0.json")); err != nil {
		t.Fatal(err)
	}
	if code, _, stderr := f.finish(); code != 1 || !strings.Contains(stderr, "run solidtrace review record start first") {
		t.Errorf("exit %d, %q", code, stderr)
	}
}

func TestReviewRecordLeavesOutTheConfidenceOfAConfirmation(t *testing.T) {
	notes := strings.Replace(recordNotes, `"confidence": {"1.F5": "low"}`, `"confidence": {"1.F5": "low", "1.C1": "low"}`, 1)
	code, record, stderr := runRecord(t, "--digest", writeText(t, "digest.json", recordDigest), "--notes", writeText(t, "notes.json", notes))
	if code != 0 || !strings.Contains(stderr, "1.C1 is a confirmation") {
		t.Fatalf("exit %d, stderr %q: want a warning that names 1.C1", code, stderr)
	}
	if got := recordFinding(t, record, "1.F5")["confidence"]; got != "low" {
		t.Errorf("the confidence of 1.F5 is %v", got)
	}
}

func TestTheFinalReplyOfOpenPRWritesTheRecordOfItsFolder(t *testing.T) {
	_, block, found := strings.Cut(skillStep(t, openPRSkill, "Final reply"), "```bash\n")
	block, _, _ = strings.Cut(block, "```")
	line := strings.TrimSpace(block)
	if !found || !strings.HasPrefix(line, `solidtrace review record finish "$dir" `) {
		t.Fatalf("the Final reply step has no command that finishes the record of its folder, got %q", block)
	}
	f := newRecordFolder(t)
	f.writer(notesAt(f.started.Add(time.Minute), recordNotes))
	f.write("body.md", "A parser.\n")
	const pr = "local:/tmp/pr.md"
	words := strings.Fields(strings.NewReplacer(`"$dir"`, f.dir, "<URL>", pr).Replace(line))
	var stdout, stderr bytes.Buffer
	env := f.env
	env.Stdout, env.Stderr = &stdout, &stderr
	if code := command.Run(context.Background(), words[1:], env); code != 0 {
		t.Fatalf("%q: exit %d: %s", words, code, stderr.String())
	}
	if _, err := os.Stat(recordFile(f.project, 3, pr)); err != nil {
		t.Errorf("the skill's command kept no record: %v", err)
	}
}

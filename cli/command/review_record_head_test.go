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
)

// startedRecord is the folder of a Review record that review record start made
// in the directory dir.
func startedRecord(t *testing.T, dir string) (f recordFolder, stderr string) {
	t.Helper()
	projects, project := finalProjects(t)
	f = recordFolder{t: t, dir: t.TempDir(), projects: projects, project: project, started: time.Now()}
	f.env = command.Env{Dir: dir, ClaudeProjectsDir: projects, ClaudeSessionID: finalSession, ConfigDir: t.TempDir()}
	f.write("sessions-used.json", `[{"id":"`+finalSession+`","why":"the current session"}]`)
	return f, f.start()
}

func (f recordFolder) start() string {
	f.t.Helper()
	var stdout, stderr bytes.Buffer
	env := f.env
	env.Stdout, env.Stderr = &stdout, &stderr
	if code := command.Run(context.Background(), []string{"review", "record", "start", f.dir}, env); code != 0 {
		f.t.Fatalf("review record start: exit %d\n%s%s", code, stdout.String(), stderr.String())
	}
	return stderr.String()
}

func headOf(t *testing.T, path string) (head any, ok bool) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var record map[string]any
	if err := json.Unmarshal(data, &record); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	head, ok = record["head"]
	return head, ok
}

func TestReviewRecordStartWritesTheHeadCommitOfItsDirectoryAtEachStart(t *testing.T) {
	repo := blockRepository(t)
	f, _ := startedRecord(t, repo)
	record0 := filepath.Join(f.dir, "record0.json")
	first := git(t, repo, "rev-parse", "HEAD")
	if head, _ := headOf(t, record0); head != first {
		t.Errorf("the head of record0.json is %v, want the HEAD %s", head, first)
	}

	git(t, repo, "commit", "-q", "--allow-empty", "-m", "A fix")
	f.start()

	if head, _ := headOf(t, record0); head == first || head != git(t, repo, "rev-parse", "HEAD") {
		t.Errorf("after a commit and a second start, the head of record0.json is %v, want the new HEAD", head)
	}
}

func TestReviewRecordStartOutsideAGitRepositoryWarnsAndLeavesOutTheHead(t *testing.T) {
	f, stderr := startedRecord(t, t.TempDir())

	if head, ok := headOf(t, filepath.Join(f.dir, "record0.json")); ok {
		t.Errorf("record0.json has the head %v, want none", head)
	}
	if !strings.Contains(stderr, "warning: ") {
		t.Errorf("stderr is %q, want a warning", stderr)
	}
}

func TestReviewRecordFinishKeepsTheHeadThatStartWroteAfterANewCommit(t *testing.T) {
	for name, c := range map[string]struct {
		notes string
		args  []string
	}{
		"with notes":    {notes: storyNotes},
		"with no notes": {args: []string{"--no-notes"}},
	} {
		t.Run(name, func(t *testing.T) {
			repo := blockRepository(t)
			f, _ := startedRecord(t, repo)
			started := git(t, repo, "rev-parse", "HEAD")
			git(t, repo, "commit", "-q", "--allow-empty", "-m", "A commit after the start")
			if c.notes != "" {
				f.writer(notesAt(time.Now().Add(time.Minute), c.notes))
			}

			f.finish(c.args...)

			if head, _ := headOf(t, filepath.Join(f.dir, "record.json")); head != started {
				t.Errorf("the head of record.json is %v, want %s, the HEAD of the start", head, started)
			}
			f.write("body.md", "A parser.\n")
			f.mustFinish(append(c.args, "--pr", "none")...)
			if head, _ := headOf(t, recordFile(f.project, 1, "")); head != started {
				t.Errorf("the head of the record in the Agent session is %v, want %s", head, started)
			}
		})
	}
}

func TestReviewFinalTakesARecordWithAHeadAndOneWithNone(t *testing.T) {
	withHead := strings.Replace(finalRecord, `{"version":2,`, `{"version":2,"head":"`+hashA+`",`, 1)
	for name, record := range map[string]string{"a head": withHead, "no head": finalRecord} {
		t.Run(name, func(t *testing.T) {
			projects, project := finalProjects(t)

			code, out, stderr := runFinal(t, projects, record)

			if code != 0 || stderr != "" || !strings.HasPrefix(out, "record: round 2, 3 findings, 2 fixed") {
				t.Fatalf("exit %d\nstdout: %s\nstderr: %s", code, out, stderr)
			}
			kept, err := os.ReadFile(recordFile(project, 2, "local:/tmp/pr.md"))
			if err != nil || string(kept) != record {
				t.Errorf("the kept record is %s (%v), want %s", kept, err, record)
			}
		})
	}
}

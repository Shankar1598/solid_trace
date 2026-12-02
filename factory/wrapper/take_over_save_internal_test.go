package wrapper

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
)

// The save at the end of a take-over saves nothing for a checkout that
// is as the clone made it. Else it saves, also when a checkpoint saved
// the same work: its reason tells the restore that it has all the work of
// the take-over.
func TestTheSaveAtTheEndOfATakeOverSavesAllTheWorkOfTheTakeOver(t *testing.T) {
	e, remote := savingExecution(t, map[string]string{"app.txt": "one\n"}, nil)
	ctx := context.Background()
	ref := "refs/agent-wip/" + saveRunID

	if saved, pushed, err := e.saver.takeOverEnded(ctx); err != nil || pushed || saved.parent != "" {
		t.Fatalf("the save of a clean checkout: %+v, pushed %v, %v", saved, pushed, err)
	}

	writeFiles(t, e.checkout, map[string]string{"app.txt": "two\n"})
	checkpoint, pushed, err := e.saver.checkpoint(ctx)
	if err != nil || !pushed {
		t.Fatalf("the checkpoint: pushed %v, %v", pushed, err)
	}
	saved, pushed, err := e.saver.takeOverEnded(ctx)
	if err != nil || !pushed || saved.parent != checkpoint.parent {
		t.Fatalf("the save with no change after the checkpoint: %+v, pushed %v, %v; want a save on %s", saved,
			pushed, err, checkpoint.parent)
	}
	if wip := gitRun(t, "--git-dir", remote, "rev-parse", ref); wip != saved.Commit || wip == checkpoint.Commit {
		t.Errorf("%s is %s, want the save %s, not the checkpoint %s", ref, wip, saved.Commit, checkpoint.Commit)
	}
	subject := gitRun(t, "--git-dir", remote, "log", "-1", "--format=%s", ref)
	if m := wipSubject.FindStringSubmatch(subject); m == nil || m[4] != dispatcherapi.TakeOverEnded {
		t.Errorf("the save's subject %q has not the reason %q", subject, dispatcherapi.TakeOverEnded)
	}
	if !strings.Contains(gitRun(t, "--git-dir", remote, "show", ref+":app.txt"), "two") {
		t.Errorf("the save has not the last app.txt")
	}
}

// takeOverOfEx1 is the Restore after a take-over by ana@example.com that
// was the Execution ex1.
func takeOverOfEx1() *dispatcherapi.Restore {
	return &dispatcherapi.Restore{Reason: dispatcherapi.TakeOverEnded, LostAt: time.Now(), Executions: []string{"ex1"},
		By: "ana@example.com"}
}

// restoreAfter sets up the Execution ex2 with restore, and the WIP ref of
// remote.
func restoreAfter(t *testing.T, remote string, restore *dispatcherapi.Restore) *execution {
	t.Helper()
	task := dispatcherapi.Task{RunID: saveRunID, ExecutionID: "ex2", Repository: "bitbucket.org/example/shop",
		CloneURL: remote, Branch: dispatcherapi.RunBranch(saveRunID), BaseBranch: "main", Restore: restore}
	var log bytes.Buffer
	e := setupExecution(t, testConfig(t.TempDir()), &log, task)
	e.clock, e.environ = realClock{}, os.Environ()
	if err := e.setup(context.Background(), os.Environ()); err != nil {
		t.Fatalf("setup: %v\n%s", err, log.String())
	}
	return e
}

// The first message after a take-over tells what came back: all the work
// that the person did not commit, only the work of the last checkpoint
// when the save at the end failed, or no changes when the person
// committed all the work, or all of it but the files that the save left
// out.
func TestTheFirstMessageAfterATakeOverTellsWhatCameBack(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		name string
		// work is what the person and the wrapper did in ex1.
		work      func(t *testing.T, e *execution)
		want, not []string
	}{
		{"the save at the end", func(t *testing.T, e *execution) {
			writeFiles(t, e.checkout, map[string]string{"app.txt": "two\n"})
			if _, _, err := e.saver.takeOverEnded(ctx); err != nil {
				t.Fatal(err)
			}
		}, []string{"The work that ana@example.com did not commit in the take-over is back", "not staged"},
			[]string{"Changes after the save are not back"}},
		{"only a checkpoint", func(t *testing.T, e *execution) {
			writeFiles(t, e.checkout, map[string]string{"app.txt": "two\n"})
			if _, _, err := e.saver.checkpoint(ctx); err != nil {
				t.Fatal(err)
			}
		}, []string{"at the last checkpoint", "Changes after the save are not back", "not staged"},
			[]string{"did not commit in the take-over is back"}},
		{"all committed", func(t *testing.T, e *execution) {
			commitFiles(t, e.checkout, map[string]string{"app.txt": "two\n"}, "The person's commit")
			if _, _, err := e.saver.takeOverEnded(ctx); err != nil {
				t.Fatal(err)
			}
		}, []string{"ana@example.com committed all the work of the take-over"},
			[]string{"did not commit in the take-over is back", "not staged", "Changes after the save are not back"}},
		{"all committed but a file that the save left out", func(t *testing.T, e *execution) {
			commitFiles(t, e.checkout, map[string]string{"app.txt": "two\n"}, "The person's commit")
			writeFiles(t, e.checkout, map[string]string{"big.bin": strings.Repeat("x", untrackedFileLimit+1)})
			if _, _, err := e.saver.takeOverEnded(ctx); err != nil {
				t.Fatal(err)
			}
		}, []string{"has no changes that were not committed, other than the files that it left out",
			"The save left out these files, so they are not back: big.bin"},
			[]string{"committed all the work", "not staged"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			first, remote := savingExecution(t, map[string]string{"app.txt": "one\n"}, nil)
			c.work(t, first)
			head := gitRun(t, "-C", first.checkout, "rev-parse", "HEAD")

			e := restoreAfter(t, remote, takeOverOfEx1())

			for _, text := range c.want {
				if !strings.Contains(e.lostNote, text) {
					t.Errorf("the first message does not say %q:\n%s", text, e.lostNote)
				}
			}
			for _, text := range c.not {
				if strings.Contains(e.lostNote, text) {
					t.Errorf("the first message says %q:\n%s", text, e.lostNote)
				}
			}
			if got := gitRun(t, "-C", e.checkout, "rev-parse", "HEAD"); got != head {
				t.Errorf("HEAD after the restore is %s, want the HEAD of the take-over %s", got, head)
			}
			if body, err := os.ReadFile(filepath.Join(e.checkout, "app.txt")); err != nil || string(body) != "two\n" {
				t.Errorf("app.txt after the restore: %q, %v", body, err)
			}
		})
	}
}

// After a lost machine whose save has no changes that were not committed,
// the first message says that the branch is at the HEAD of the save, and
// not that changes are in the working tree.
func TestTheFirstMessageAfterALostMachineWhoseSaveHasOnlyCommitsHasNoWorkingTreeChanges(t *testing.T) {
	first, remote := savingExecution(t, map[string]string{"app.txt": "one\n"}, nil)
	commitFiles(t, first.checkout, map[string]string{"app.txt": "two\n"}, "The agent's commit")
	if _, err := first.saver.save(context.Background(), dispatcherapi.EndPreempted); err != nil {
		t.Fatal(err)
	}
	head := gitRun(t, "-C", first.checkout, "rev-parse", "HEAD")

	e := restoreAfter(t, remote, &dispatcherapi.Restore{Reason: dispatcherapi.EndPreempted, LostAt: time.Now(),
		Executions: []string{"ex1"}})

	if want := "is at " + short(head) + ", the commit that was HEAD at the save."; !strings.Contains(e.lostNote, want) {
		t.Errorf("the first message does not say %q:\n%s", want, e.lostNote)
	}
	for _, text := range []string{"Your work is back as the factory saved it", "when the machine went"} {
		if !strings.Contains(e.lostNote, text) {
			t.Errorf("the first message does not say %q:\n%s", text, e.lostNote)
		}
	}
	if strings.Contains(e.lostNote, "not staged") {
		t.Errorf("the first message says that changes are in the working tree:\n%s", e.lostNote)
	}
	if got := gitRun(t, "-C", e.checkout, "rev-parse", "HEAD"); got != head {
		t.Errorf("HEAD after the restore is %s, want the HEAD of the save %s", got, head)
	}
	if status := gitRun(t, "-C", e.checkout, "status", "--porcelain"); status != "" {
		t.Errorf("the checkout after the restore has changes:\n%s", status)
	}
}

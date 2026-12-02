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
// that was not committed, only the work of the last checkpoint when the
// save at the end failed, or no changes. It claims no commit, and names
// the files that the save left out.
func TestTheFirstMessageAfterATakeOverTellsWhatCameBack(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		name string
		// work is what the person and the wrapper did in ex1.
		work       func(t *testing.T, e *execution)
		saveFailed bool
		want, not  []string
	}{
		{"the save at the end", func(t *testing.T, e *execution) {
			writeFiles(t, e.checkout, map[string]string{"app.txt": "two\n"})
			if _, _, err := e.saver.takeOverEnded(ctx); err != nil {
				t.Fatal(err)
			}
		}, false, []string{"The work that was not committed at the end of the take-over by ana@example.com is back", "not staged"},
			[]string{"Changes after the save are not back"}},
		{"only a checkpoint", func(t *testing.T, e *execution) {
			writeFiles(t, e.checkout, map[string]string{"app.txt": "two\n"})
			if _, _, err := e.saver.checkpoint(ctx); err != nil {
				t.Fatal(err)
			}
		}, true, []string{"The save at the end of the take-over failed, or was not made. Your work is back",
			"at the last checkpoint", "Changes after the save are not back", "not staged"},
			[]string{"was not committed at the end of the take-over"}},
		{"all committed", func(t *testing.T, e *execution) {
			commitFiles(t, e.checkout, map[string]string{"app.txt": "two\n"}, "The person's commit")
			if _, _, err := e.saver.takeOverEnded(ctx); err != nil {
				t.Fatal(err)
			}
		}, false, []string{"The save at the end of the take-over by ana@example.com", "has no changes that were not committed."},
			[]string{"was not committed at the end of the take-over", "not staged", "Changes after the save are not back"}},
		{"all committed but a file that the save left out", func(t *testing.T, e *execution) {
			commitFiles(t, e.checkout, map[string]string{"app.txt": "two\n"}, "The person's commit")
			writeFiles(t, e.checkout, map[string]string{"big.bin": strings.Repeat("x", untrackedFileLimit+1)})
			if _, _, err := e.saver.takeOverEnded(ctx); err != nil {
				t.Fatal(err)
			}
		}, false, []string{"has no changes that were not committed, other than the files that it left out",
			"The save left out these files, so they are not back: big.bin"},
			[]string{"committed all the work", "not staged"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			first, remote := savingExecution(t, map[string]string{"app.txt": "one\n"}, nil)
			c.work(t, first)
			head := gitRun(t, "-C", first.checkout, "rev-parse", "HEAD")

			restore := takeOverOfEx1()
			restore.SaveFailed = c.saveFailed
			e := restoreAfter(t, remote, restore)

			expectNote(t, e, c.want, c.not)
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

// expectNote checks that the first message has each text of want, and none
// of not.
func expectNote(t *testing.T, e *execution, want, not []string) {
	t.Helper()
	for _, text := range want {
		if !strings.Contains(e.lostNote, text) {
			t.Errorf("the first message does not say %q:\n%s", text, e.lostNote)
		}
	}
	for _, text := range not {
		if strings.Contains(e.lostNote, text) {
			t.Errorf("the first message says %q:\n%s", text, e.lostNote)
		}
	}
}

// A person who discarded a change that a checkpoint saved committed
// nothing, and the first message claims no commit.
func TestTheFirstMessageClaimsNoCommitOfAPersonWhoDiscardedTheWork(t *testing.T) {
	ctx := context.Background()
	first, remote := savingExecution(t, map[string]string{"app.txt": "one\n"}, nil)
	writeFiles(t, first.checkout, map[string]string{"app.txt": "two\n"})
	if _, pushed, err := first.saver.checkpoint(ctx); err != nil || !pushed {
		t.Fatalf("the checkpoint: pushed %v, %v", pushed, err)
	}
	gitRun(t, "-C", first.checkout, "checkout", "-q", "--", "app.txt")
	if _, pushed, err := first.saver.takeOverEnded(ctx); err != nil || !pushed {
		t.Fatalf("the save at the end: pushed %v, %v", pushed, err)
	}

	e := restoreAfter(t, remote, takeOverOfEx1())

	expectNote(t, e, []string{"has no changes that were not committed."}, []string{"committed all the work", "not staged"})
}

// A take-over whose only work is a file that the save leaves out still
// saves, so that the first message names the file. A file that .gitignore
// excludes is no work.
func TestATakeOverWithOnlyALeftOutFileSavesAndNamesIt(t *testing.T) {
	ctx := context.Background()
	first, remote := savingExecution(t, map[string]string{".gitignore": "build/\n"}, nil)
	sparseFile(t, filepath.Join(first.checkout, "build", "big.bin"), untrackedFileLimit+1)
	if saved, pushed, err := first.saver.takeOverEnded(ctx); err != nil || pushed {
		t.Fatalf("the save of an ignored file: %+v, pushed %v, %v", saved, pushed, err)
	}
	sparseFile(t, filepath.Join(first.checkout, "big.bin"), untrackedFileLimit+1)
	if _, pushed, err := first.saver.takeOverEnded(ctx); err != nil || !pushed {
		t.Fatalf("the save of a left-out file: pushed %v, %v", pushed, err)
	}

	e := restoreAfter(t, remote, takeOverOfEx1())

	expectNote(t, e, []string{"has no changes that were not committed, other than the files that it left out.",
		"The save left out these files, so they are not back: build/, big.bin."}, []string{"not staged"})
}

// The first message after an Execution whose wrapper ended with no end
// call says so, and what came back. With no save of a take-over that has a
// failed save, it says that the work is not back.
func TestTheFirstMessageTellsOfALostWrapperAndOfAFailedSave(t *testing.T) {
	ctx := context.Background()
	first, remote := savingExecution(t, map[string]string{"app.txt": "one\n"}, nil)
	failed := takeOverOfEx1()
	failed.SaveFailed = true
	expectNote(t, restoreAfter(t, remote, failed), []string{"the take-over of this Run by ana@example.com ended",
		"No saved work is back: the save at the end of the take-over failed, or was not made."}, nil)

	writeFiles(t, first.checkout, map[string]string{"app.txt": "two\n"})
	if _, _, err := first.saver.takeOverEnded(ctx); err != nil {
		t.Fatal(err)
	}
	expectNote(t, restoreAfter(t, remote, &dispatcherapi.Restore{Reason: dispatcherapi.WrapperLost, LostAt: time.Now(),
		Executions: []string{"ex0", "ex1"}}), []string{"the wrapper of this Run's last Execution ended with no end call",
		"Your work is back", "at the end of the take-over"}, []string{"the machine of"})

	// The save of an older take-over is not that of the last one.
	older := &dispatcherapi.Restore{Reason: dispatcherapi.TakeOverEnded, LostAt: time.Now(),
		Executions: []string{"ex0", "ex1"}, By: "ben@example.com"}
	expectNote(t, restoreAfter(t, remote, older), []string{"the take-over of this Run by ben@example.com ended",
		"Your work is back", "before that take-over"}, []string{"at the end of the take-over by ben@example.com"})
}

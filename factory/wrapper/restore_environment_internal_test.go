package wrapper

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
)

// The restore of a dev environment's save after its base branch moved.

// asEnvironment makes a task the task of a dev environment.
func asEnvironment(task *dispatcherapi.Task) { task.Kind = dispatcherapi.RunEnvironment }

// pushToMain pushes a commit with files to main of remote, and gives the
// commit.
func pushToMain(t *testing.T, remote string, files map[string]string) string {
	t.Helper()
	other := filepath.Join(t.TempDir(), "other")
	gitRun(t, "clone", "-q", remote, other)
	commitFiles(t, other, files, "A commit after the save")
	gitRun(t, "-C", other, "push", "-q", "origin", "main")
	return gitRun(t, "-C", other, "rev-parse", "HEAD")
}

// setUpNext sets up task, and gives the Execution after its setup.
func setUpNext(t *testing.T, task dispatcherapi.Task) *execution {
	t.Helper()
	var log bytes.Buffer
	e := setupExecution(t, testConfig(t.TempDir()), &log, task)
	e.clock, e.environ = realClock{}, os.Environ()
	if err := e.setup(context.Background(), e.environ); err != nil {
		t.Fatalf("setup: %v\n%s", err, log.String())
	}
	return e
}

// When the machine of a dev environment went, its next Execution
// restores the Run's own save on top of the commits that the base branch
// got after the save: the branch is at the new commit, and the save's
// commits and changes are in the working tree, not committed.
func TestADevEnvironmentRestoresItsOwnSaveOnTopOfTheNewCommitsOfTheBaseBranch(t *testing.T) {
	first, remote := savingExecution(t, map[string]string{"app.txt": "one\n"}, asEnvironment)
	commitFiles(t, first.checkout, map[string]string{"local.txt": "local\n"}, "A commit that is not pushed")
	writeFiles(t, first.checkout, map[string]string{"app.txt": "two\n"})
	if _, err := first.saver.save(context.Background(), dispatcherapi.EndPreempted); err != nil {
		t.Fatal(err)
	}
	tip := pushToMain(t, remote, map[string]string{"other.txt": "other\n"})

	task := first.task
	task.ExecutionID, task.Restore = "ex2", lostMachineOfEx1(recordedSaves(t, first)...)
	e := setUpNext(t, task)

	for name, want := range map[string]string{"app.txt": "two\n", "local.txt": "local\n", "other.txt": "other\n"} {
		fileIs(t, filepath.Join(e.checkout, name), want)
	}
	if got := gitRun(t, "-C", e.checkout, "rev-parse", "HEAD"); got != tip {
		t.Errorf("HEAD after the restore is %s, want the new commit of main %s", got, tip)
	}
	if status := gitRun(t, "-C", e.checkout, "status", "--porcelain"); status != "M app.txt\n?? local.txt" {
		t.Errorf("git status after the restore:\n%s", status)
	}
	want := ", on top of main at " + short(tip) + ": main has commits that came after the save. The commits of the " +
		"save that main does not have are changes that are not committed now"
	if !strings.HasPrefix(e.shellNote, "SolidTrace: restored the work that was not committed from "+saveRunID+" (") ||
		!strings.HasSuffix(e.shellNote, want) {
		t.Errorf("the shell's line is %q, want it to end with %q", e.shellNote, want)
	}
}

// anotherRunsSave is a dev environment run2 after its setup, with the
// Restore of the save of the dev environment run1, whose work changed
// app.txt. The setup did not restore it: the test calls restoreWork. It
// gives the Execution and the remote. base is the commit that main gets
// after the save (nil is none).
func anotherRunsSave(t *testing.T, base map[string]string) (*execution, string) {
	t.Helper()
	first, remote := savingExecution(t, map[string]string{"app.txt": "one\n"}, asEnvironment)
	writeFiles(t, first.checkout, map[string]string{"app.txt": "two\n"})
	if _, _, err := first.saver.takeOverEnded(context.Background()); err != nil {
		t.Fatal(err)
	}
	if base != nil {
		pushToMain(t, remote, base)
	}
	task := first.task
	task.RunID, task.Branch, task.ExecutionID = "run2", dispatcherapi.RunBranch("run2"), "ex2"
	e := setUpNext(t, task)
	e.task.Restore = environmentOfEx1(recordedSaves(t, first)...)
	e.task.Restore.Run = saveRunID
	return e, remote
}

// expectCleanCheckout checks that the checkout is the base branch as the
// clone made it.
func expectCleanCheckout(t *testing.T, e *execution) {
	t.Helper()
	if status := gitRun(t, "-C", e.checkout, "status", "--porcelain"); status != "" {
		t.Errorf("the checkout has changes:\n%s", status)
	}
	if head := gitRun(t, "-C", e.checkout, "rev-parse", "HEAD"); head != e.startTip {
		t.Errorf("HEAD is %s, want the clone's %s", head, e.startTip)
	}
}

// When the save of another Run cannot be fetched, the dev environment
// starts all the same, with a clean checkout, and its shell says why. The
// Run's own save that cannot be fetched still fails the setup.
func TestADevEnvironmentStartsCleanWhenTheSaveOfAnotherRunCannotBeFetched(t *testing.T) {
	e, remote := anotherRunsSave(t, nil)
	if err := os.Rename(remote, remote+".gone"); err != nil {
		t.Fatal(err)
	}

	if err := e.restoreWork(context.Background(), e.environ, false); err != nil {
		t.Fatalf("the restore failed the setup: %v", err)
	}

	expectCleanCheckout(t, e)
	want := "SolidTrace: did not restore the work of " + saveRunID + ": its save in refs/agent-wip/" + saveRunID +
		" could not be fetched ("
	if !strings.HasPrefix(e.shellNote, want) {
		t.Errorf("the shell's line is %q, want it to start with %q", e.shellNote, want)
	}

	e.task.Restore.Run, e.task.RunID = "", saveRunID
	if err := e.restoreWork(context.Background(), e.environ, false); err == nil {
		t.Errorf("the restore of the Run's own save that cannot be fetched did not fail the setup")
	}
}

// When the save of another Run conflicts with the base branch, and the
// push to the kept ref fails, the dev environment starts all the same,
// and its shell says that the other Run's WIP ref keeps the save.
func TestADevEnvironmentStartsWhenTheSaveOfAnotherRunCannotBeKept(t *testing.T) {
	e, _ := anotherRunsSave(t, map[string]string{"app.txt": "other\n"})
	e.task.CloneURL = filepath.Join(t.TempDir(), "no-such-remote.git")

	if err := e.restoreWork(context.Background(), e.environ, false); err != nil {
		t.Fatalf("the restore failed the setup: %v", err)
	}

	expectCleanCheckout(t, e)
	want := "and they conflict with it. The work is in " + savedWorkRef + " here and in refs/agent-wip/" + saveRunID +
		" on the remote"
	if !strings.Contains(e.shellNote, want) {
		t.Errorf("the shell's line is %q, want %q", e.shellNote, want)
	}
	if body := gitRun(t, "-C", e.checkout, "show", savedWorkRef+":app.txt"); body != "two" {
		t.Errorf("%s has app.txt %q, want the saved work", savedWorkRef, body)
	}
}

// The base branch is rewritten (a new history, as after git filter-repo)
// after the save. A save that cannot be merged onto it is as a conflict:
// the dev environment starts with a clean checkout of the branch, the save
// is in its -kept ref, and the shell says so. The same for the save of
// another Run and for the Run's own save.
func TestADevEnvironmentStartsWhenItsSaveCannotBeMergedOntoARewrittenBranch(t *testing.T) {
	for _, own := range []bool{false, true} {
		first, remote := savingExecution(t, map[string]string{"app.txt": "one\n"}, asEnvironment)
		writeFiles(t, first.checkout, map[string]string{"app.txt": "two\n"})
		if _, pushed, err := first.saver.takeOverEnded(context.Background()); err != nil || !pushed {
			t.Fatalf("the end save: pushed %v, %v", pushed, err)
		}
		other := filepath.Join(t.TempDir(), "other")
		gitRun(t, "init", "-q", "-b", "main", other)
		commitFiles(t, other, map[string]string{"app.txt": "one\n"}, "The rewritten start")
		gitRun(t, "-C", other, "push", "-q", "--force", remote, "main")

		task := first.task
		task.ExecutionID, task.Restore = "ex2", environmentOfEx1(recordedSaves(t, first)...)
		if !own {
			task.RunID, task.Branch = "run2", dispatcherapi.RunBranch("run2")
			task.Restore.Run = saveRunID
		}
		var log bytes.Buffer
		e := setupExecution(t, testConfig(t.TempDir()), &log, task)
		e.clock, e.environ = realClock{}, os.Environ()
		if err := e.setup(context.Background(), e.environ); err != nil {
			t.Fatalf("own %v: the dev environment did not start: %v", own, err)
		}
		expectCleanCheckout(t, e)
		if !strings.Contains(e.shellNote, "the save cannot be merged onto them") {
			t.Errorf("own %v: the shell's line is %q", own, e.shellNote)
		}
		kept := "refs/agent-wip/" + task.RunID + keptSuffix
		if body := gitRun(t, "--git-dir", remote, "show", kept+":app.txt"); body != "two" {
			t.Errorf("own %v: %s has app.txt %q, want the saved work", own, kept, body)
		}
	}
}

// The Restore names a dev environment (run2) that made no save, as when
// its VM went with no end call before its first checkpoint, and then the
// save of run1, which run2 had restored. The next dev environment
// restores run1's save, and its shell says that run2's save at the end
// failed, or was not made.
func TestADevEnvironmentRestoresTheOlderSaveWhenTheNewestHasNone(t *testing.T) {
	first, _ := savingExecution(t, map[string]string{"app.txt": "one\n"}, asEnvironment)
	writeFiles(t, first.checkout, map[string]string{"app.txt": "two\n"})
	if _, pushed, err := first.saver.takeOverEnded(context.Background()); err != nil || !pushed {
		t.Fatalf("the end save: pushed %v, %v", pushed, err)
	}

	task := first.task
	task.RunID, task.Branch, task.ExecutionID = "run3", dispatcherapi.RunBranch("run3"), "ex3"
	task.Restore = &dispatcherapi.Restore{Reason: dispatcherapi.MachineLost, LostAt: time.Now(),
		Executions: []string{"ex2"}, SaveFailed: true, Run: "run2",
		Older: []dispatcherapi.Restore{{Reason: dispatcherapi.EnvironmentEnded, LostAt: time.Now(),
			Executions: []string{"ex1"}, Run: saveRunID, Saves: recordedSaves(t, first)}}}
	e := setUpNext(t, task)

	fileIs(t, filepath.Join(e.checkout, "app.txt"), "two\n")
	want := "SolidTrace: the save at the end of run2 failed, or was not made: restored the work that was not " +
		"committed from " + saveRunID + " ("
	if !strings.HasPrefix(e.shellNote, want) {
		t.Errorf("the shell's line is %q, want it to start with %q", e.shellNote, want)
	}
}

// The agent of a task Run has the forge token, and can force-push a
// commit of its choice to the Run's branch of a dev environment. When the
// machine of that dev environment went, its next Execution on a new VM
// does not check out that commit, and the setup command does not run on
// it: the checkout is the base branch with the save that the wrapper
// recorded, and the shell says that the Run's branch was not used.
func TestADevEnvironmentOnANewVMDoesNotCheckOutACommitThatAnAgentPushedToItsBranch(t *testing.T) {
	first, remote := savingExecution(t, map[string]string{"app.txt": "one\n", "start.sh": "echo base > started.txt\n"},
		asEnvironment)
	writeFiles(t, first.checkout, map[string]string{"app.txt": "two\n"})
	if _, err := first.saver.save(context.Background(), dispatcherapi.EndPreempted); err != nil {
		t.Fatal(err)
	}
	// The agent's push, on top of main: the save merges onto it with no
	// conflict.
	agent := filepath.Join(t.TempDir(), "agent")
	gitRun(t, "clone", "-q", remote, agent)
	commitFiles(t, agent, map[string]string{"start.sh": "echo forged > started.txt\n"}, "The agent's commit")
	gitRun(t, "-C", agent, "push", "-q", "--force", "origin", "HEAD:refs/heads/"+first.task.Branch)
	forged := gitRun(t, "-C", agent, "rev-parse", "HEAD")

	task := first.task
	task.ExecutionID, task.Restore = "ex2", lostMachineOfEx1(recordedSaves(t, first)...)
	task.Setup = "sh start.sh"
	e := setUpNext(t, task)

	for name, want := range map[string]string{"app.txt": "two\n", "start.sh": "echo base > started.txt\n",
		"started.txt": "base\n"} {
		fileIs(t, filepath.Join(e.checkout, name), want)
	}
	if exec.Command("git", "-C", e.checkout, "merge-base", "--is-ancestor", forged, "HEAD").Run() == nil {
		t.Errorf("HEAD has the agent's commit %s", forged)
	}
	want := "SolidTrace: restored the work that was not committed from " + saveRunID + " ("
	note := "did not check out the Run's branch " + task.Branch
	if !strings.HasPrefix(e.shellNote, want) || !strings.Contains(e.shellNote, note) {
		t.Errorf("the shell's line is %q, want it to start with %q and to have %q", e.shellNote, want, note)
	}
}

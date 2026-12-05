package wrapper

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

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
	task.ExecutionID, task.Restore = "ex2", lostMachineOfEx1()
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

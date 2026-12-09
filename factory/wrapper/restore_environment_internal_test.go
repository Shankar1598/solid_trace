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

func asEnvironment(task *dispatcherapi.Task) { task.Kind = dispatcherapi.RunEnvironment }

func pushToMain(t *testing.T, remote string, files map[string]string) string {
	t.Helper()
	other := filepath.Join(t.TempDir(), "other")
	gitRun(t, "clone", "-q", remote, other)
	commitFiles(t, other, files, "A commit after the save")
	gitRun(t, "-C", other, "push", "-q", "origin", "main")
	return gitRun(t, "-C", other, "rev-parse", "HEAD")
}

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

func expectCleanCheckout(t *testing.T, e *execution) {
	t.Helper()
	if status := gitRun(t, "-C", e.checkout, "status", "--porcelain"); status != "" {
		t.Errorf("the checkout has changes:\n%s", status)
	}
	if head := gitRun(t, "-C", e.checkout, "rev-parse", "HEAD"); head != e.startTip {
		t.Errorf("HEAD is %s, want the clone's %s", head, e.startTip)
	}
}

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

func TestADevEnvironmentOnANewVMDoesNotCheckOutACommitThatAnAgentPushedToItsBranch(t *testing.T) {
	first, remote := savingExecution(t, map[string]string{"app.txt": "one\n", "start.sh": "echo base > started.txt\n"},
		asEnvironment)
	writeFiles(t, first.checkout, map[string]string{"app.txt": "two\n"})
	if _, err := first.saver.save(context.Background(), dispatcherapi.EndPreempted); err != nil {
		t.Fatal(err)
	}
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

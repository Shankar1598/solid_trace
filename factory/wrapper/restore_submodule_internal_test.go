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

// The restore of the saves of the submodules, after a lost machine, a
// take-over, and in the next dev environment.

// nextExecution is the task of the Execution ex2 that restores the work of
// first's Run, on first's remote.
func nextExecution(first *execution, restore *dispatcherapi.Restore) dispatcherapi.Task {
	task := first.task
	// The setup takes only an HTTPS git URL of the forge.
	task.ExecutionID, task.GitURL, task.Restore = "ex2", "", restore
	return task
}

// nextEnvironment is the task of the first Execution ex2 of the dev
// environment run2, that restores the save of first's Run.
func nextEnvironment(first *execution, restore *dispatcherapi.Restore) dispatcherapi.Task {
	task := nextExecution(first, restore)
	task.Kind, task.RunID, task.Branch = dispatcherapi.RunEnvironment, "run2", dispatcherapi.RunBranch("run2")
	if restore != nil {
		restore.Run = first.task.RunID
	}
	return task
}

// setUpWithSubmodules sets up an Execution of task, with first's git
// environment (submodules over file://), and gives it after its setup.
func setUpWithSubmodules(t *testing.T, first *execution, task dispatcherapi.Task) *execution {
	t.Helper()
	var log bytes.Buffer
	e := setupExecution(t, testConfig(t.TempDir()), &log, task)
	e.clock, e.environ = realClock{}, first.environ
	if err := e.setup(context.Background(), e.environ); err != nil {
		t.Fatalf("setup: %v\n%s", err, log.String())
	}
	return e
}

// bumpSubmodule commits files to lib's main, moves the gitlink of
// vendor/lib on remote's main to that commit, and gives the commit.
func bumpSubmodule(t *testing.T, remote, lib string, files map[string]string) string {
	t.Helper()
	libWork := filepath.Join(t.TempDir(), "lib")
	gitRun(t, "clone", "-q", lib, libWork)
	commitFiles(t, libWork, files, "A new lib commit")
	gitRun(t, "-C", libWork, "push", "-q", "origin", "main")
	commit := gitRun(t, "-C", libWork, "rev-parse", "HEAD")
	other := filepath.Join(t.TempDir(), "other")
	gitRun(t, "clone", "-q", remote, other)
	gitRun(t, "-C", other, "update-index", "--cacheinfo", "160000,"+commit+",vendor/lib")
	gitRun(t, "-C", other, "-c", "user.name=T", "-c", "user.email=t@example.invalid", "commit", "-q", "-m",
		"Bump the lib")
	gitRun(t, "-C", other, "push", "-q", "origin", "main")
	return commit
}

// The base branch moves its submodule to a new commit after the save of
// a dev environment that changed the submodule. The next dev environment
// merges the submodule's save onto that new commit, as the checkout's
// save: the bump stays, and the saved change is in the submodule's working
// tree. When the submodule's save conflicts with the new commit, the
// submodule stays at the new commit, and the shell says where its save is.
func TestASubmoduleSaveMergesOntoTheCommitThatTheMovedBranchHas(t *testing.T) {
	for _, c := range []struct {
		name     string
		bump     map[string]string
		conflict bool
	}{
		{"no conflict", map[string]string{"new.txt": "new\n"}, false},
		{"a conflict", map[string]string{"lib.txt": "three\n"}, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			first, remote, lib := submoduleExecution(t)
			first.task.Kind = dispatcherapi.RunEnvironment
			writeFiles(t, filepath.Join(first.checkout, "vendor", "lib"), map[string]string{"lib.txt": "two\n"})
			if _, pushed, err := first.saver.takeOverEnded(context.Background()); err != nil || !pushed {
				t.Fatalf("the end save: pushed %v, %v", pushed, err)
			}
			bumped := bumpSubmodule(t, remote, lib, c.bump)

			e := setUpWithSubmodules(t, first, nextEnvironment(first, environmentOfEx1(recordedSaves(t, first)...)))
			sub := filepath.Join(e.checkout, "vendor", "lib")
			if got := gitRun(t, "-C", sub, "rev-parse", "HEAD"); got != bumped {
				t.Errorf("the submodule is at %s, want the branch's new commit of it %s", short(got), short(bumped))
			}
			// The short status says m for changed content, and M for new commits.
			status := gitRun(t, "-C", e.checkout, "status", "--short")
			if !c.conflict {
				fileIs(t, filepath.Join(sub, "lib.txt"), "two\n")
				fileIs(t, filepath.Join(sub, "new.txt"), "new\n")
				if status != "m vendor/lib" {
					t.Errorf("the checkout's status is %q, want only changed content in vendor/lib", status)
				}
				return
			}
			fileIs(t, filepath.Join(sub, "lib.txt"), "three\n")
			if status != "" {
				t.Errorf("the checkout's status is %q, want none", status)
			}
			want := "; not the work of the submodules vendor/lib (in refs/agent-wip/" + saveRunID +
				" of its own repository): it does not merge onto the commit of each one that main has now"
			if !strings.Contains(e.shellNote, want) {
				t.Errorf("the shell's line is %q, want %q", e.shellNote, want)
			}
		})
	}
}

// lostMachineOfEx1 is the Restore after the machine of ex1 went, with the
// saves that a dev environment's wrapper recorded.
func lostMachineOfEx1(saves ...string) *dispatcherapi.Restore {
	return &dispatcherapi.Restore{Reason: dispatcherapi.EndPreempted, LostAt: time.Now(), Executions: []string{"ex1"},
		Saves: saves}
}

// environmentOfEx1 is the Restore of the save of the dev environment
// whose Execution was ex1, with the saves that its wrapper recorded.
func environmentOfEx1(saves ...string) *dispatcherapi.Restore {
	return &dispatcherapi.Restore{Reason: dispatcherapi.EnvironmentEnded, LostAt: time.Now(), Executions: []string{"ex1"},
		Saves: saves}
}

// fileIs checks the content of the file path.
func fileIs(t *testing.T, path, want string) {
	t.Helper()
	if body, err := os.ReadFile(path); err != nil || string(body) != want {
		t.Errorf("%s: %q, %v; want %q", path, body, err, want)
	}
}

// After a lost machine and after a take-over, the save of the submodule
// comes back with the save of the checkout, and the first message says so.
func TestTheSaveOfASubmoduleComesBackAfterALostMachineAndATakeOver(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		name    string
		save    func(e *execution) error
		restore func() *dispatcherapi.Restore
	}{
		{"a lost machine", func(e *execution) error {
			_, err := e.saver.save(ctx, dispatcherapi.EndPreempted)
			return err
		}, func() *dispatcherapi.Restore { return lostMachineOfEx1() }},
		{"a take-over", func(e *execution) error {
			_, _, err := e.saver.takeOverEnded(ctx)
			return err
		}, takeOverOfEx1},
	} {
		t.Run(c.name, func(t *testing.T) {
			first, _, _ := submoduleExecution(t)
			writeFiles(t, filepath.Join(first.checkout, "vendor", "lib"), map[string]string{"lib.txt": "two\n"})
			writeFiles(t, first.checkout, map[string]string{"app.txt": "app\n"})
			if err := c.save(first); err != nil {
				t.Fatal(err)
			}

			e := setUpWithSubmodules(t, first, nextExecution(first, c.restore()))

			fileIs(t, filepath.Join(e.checkout, "vendor", "lib", "lib.txt"), "two\n")
			fileIs(t, filepath.Join(e.checkout, "app.txt"), "app\n")
			expectNote(t, e, []string{"The saved changes of the submodules vendor/lib are back too, in the same way."},
				[]string{"vendor/lib are not back"})
		})
	}
}

// A save pushes a submodule only when it changed. So the submodule's ref
// can keep an older save, of work that the person discarded after it: the
// restore does not put that save back, after a lost machine or in the next
// dev environment.
func TestTheRestoreDoesNotPutBackAnOlderSaveOfASubmodule(t *testing.T) {
	for _, c := range []struct {
		name string
		kind dispatcherapi.RunKind
		task func(first *execution, saves []string) dispatcherapi.Task
		// note is what the restore told.
		note func(e *execution) string
	}{
		{"a task Run", dispatcherapi.RunTask, func(first *execution, _ []string) dispatcherapi.Task {
			return nextExecution(first, lostMachineOfEx1())
		}, func(e *execution) string { return e.lostNote }},
		{"a dev environment", dispatcherapi.RunEnvironment, func(first *execution, saves []string) dispatcherapi.Task {
			return nextEnvironment(first, environmentOfEx1(saves...))
		}, func(e *execution) string { return e.shellNote }},
	} {
		t.Run(c.name, func(t *testing.T) {
			ctx := context.Background()
			first, _, _ := submoduleExecution(t)
			first.task.Kind = c.kind
			sub := filepath.Join(first.checkout, "vendor", "lib")
			writeFiles(t, sub, map[string]string{"lib.txt": "two\n"})
			writeFiles(t, first.checkout, map[string]string{"app.txt": "one\n"})
			if _, pushed, err := first.saver.checkpoint(ctx); err != nil || !pushed {
				t.Fatalf("the checkpoint: pushed %v, %v", pushed, err)
			}
			gitRun(t, "-C", sub, "checkout", "-q", "--", "lib.txt")
			writeFiles(t, first.checkout, map[string]string{"app.txt": "two\n"})
			if _, err := first.saver.save(ctx, dispatcherapi.EndPreempted); err != nil {
				t.Fatal(err)
			}

			e := setUpWithSubmodules(t, first, c.task(first, recordedSaves(t, first)))

			fileIs(t, filepath.Join(e.checkout, "app.txt"), "two\n")
			fileIs(t, filepath.Join(e.checkout, "vendor", "lib", "lib.txt"), "one\n")
			if note := c.note(e); note == "" || strings.Contains(note, "submodules") {
				t.Errorf("the restore told %q, want the restore with no submodule", note)
			}
		})
	}
}

// The saves of a submodule in a submodule come back too.
func TestTheSavesOfNestedSubmodulesComeBack(t *testing.T) {
	first, _, _ := nestedSubmoduleExecution(t, 1)
	outer := filepath.Join(first.checkout, "vendor", "lib")
	inner := filepath.Join(outer, "vendor", "lib")
	writeFiles(t, outer, map[string]string{"lib.txt": "outer\n"})
	writeFiles(t, inner, map[string]string{"lib.txt": "inner\n"})
	if _, err := first.saver.save(context.Background(), dispatcherapi.EndPreempted); err != nil {
		t.Fatal(err)
	}

	e := setUpWithSubmodules(t, first, nextExecution(first, lostMachineOfEx1()))

	fileIs(t, filepath.Join(e.checkout, "vendor", "lib", "lib.txt"), "outer\n")
	fileIs(t, filepath.Join(e.checkout, "vendor", "lib", "vendor", "lib", "lib.txt"), "inner\n")
	expectNote(t, e, []string{"The saved changes of the submodules vendor/lib, vendor/lib/vendor/lib are back too"}, nil)
}

// When the save of a submodule cannot come back, the restore names the
// submodule: in the first message, and in the shell's line of a dev
// environment. The save of the checkout comes back all the same.
func TestTheRestoreNamesASubmoduleWhoseSaveDidNotComeBack(t *testing.T) {
	for _, c := range []struct {
		name    string
		kind    dispatcherapi.RunKind
		task    func(first *execution) dispatcherapi.Task
		restore *dispatcherapi.Restore
		note    func(e *execution) string
		want    string
	}{
		{"a task Run", dispatcherapi.RunTask, func(first *execution) dispatcherapi.Task { return nextExecution(first, nil) },
			lostMachineOfEx1(), func(e *execution) string { return e.lostNote },
			"The saved changes of the submodules vendor/lib are not back: they are in refs/agent-wip/" + saveRunID +
				" of each one's own repository."},
		{"a dev environment", dispatcherapi.RunEnvironment,
			func(first *execution) dispatcherapi.Task { return nextEnvironment(first, nil) },
			&dispatcherapi.Restore{Reason: dispatcherapi.EnvironmentEnded, LostAt: time.Now(), Executions: []string{"ex1"},
				Run: saveRunID},
			func(e *execution) string { return e.shellNote },
			"SolidTrace: restored the work that was not committed from " + saveRunID + " ("},
	} {
		t.Run(c.name, func(t *testing.T) {
			first, _, lib := submoduleExecution(t)
			first.task.Kind = c.kind
			writeFiles(t, filepath.Join(first.checkout, "vendor", "lib"), map[string]string{"lib.txt": "two\n"})
			writeFiles(t, first.checkout, map[string]string{"app.txt": "app\n"})
			if _, err := first.saver.save(context.Background(), dispatcherapi.EndPreempted); err != nil {
				t.Fatal(err)
			}
			e := setUpWithSubmodules(t, first, c.task(first))
			// The submodule's repository is gone after the clone.
			if err := os.Rename(lib, lib+".gone"); err != nil {
				t.Fatal(err)
			}

			e.task.Restore = c.restore
			e.task.Restore.Saves = recordedSaves(t, first)
			if err := e.restoreWork(context.Background(), e.environ, false); err != nil {
				t.Fatal(err)
			}

			fileIs(t, filepath.Join(e.checkout, "app.txt"), "app\n")
			fileIs(t, filepath.Join(e.checkout, "vendor", "lib", "lib.txt"), "one\n")
			note := c.note(e)
			if !strings.Contains(note, c.want) {
				t.Errorf("the restore told %q, want %q", note, c.want)
			}
			if e.environment() && !strings.HasSuffix(note, "; not the work of the submodules vendor/lib") {
				t.Errorf("the shell's line %q does not name the submodule that is not back", note)
			}
		})
	}
}

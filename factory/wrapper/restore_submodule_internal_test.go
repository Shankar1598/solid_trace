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

func nextExecution(first *execution, restore *dispatcherapi.Restore) dispatcherapi.Task {
	task := first.task
	task.ExecutionID, task.GitURL, task.Restore = "ex2", "", restore
	return task
}

func nextEnvironment(first *execution, restore *dispatcherapi.Restore) dispatcherapi.Task {
	task := nextExecution(first, restore)
	task.Kind, task.RunID, task.Branch = dispatcherapi.RunEnvironment, "run2", dispatcherapi.RunBranch("run2")
	if restore != nil {
		restore.Run = first.task.RunID
	}
	return task
}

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

func lostMachineOfEx1(saves ...string) *dispatcherapi.Restore {
	return &dispatcherapi.Restore{Reason: dispatcherapi.EndPreempted, LostAt: time.Now(), Executions: []string{"ex1"},
		Saves: saves}
}

func environmentOfEx1(saves ...string) *dispatcherapi.Restore {
	return &dispatcherapi.Restore{Reason: dispatcherapi.EnvironmentEnded, LostAt: time.Now(), Executions: []string{"ex1"},
		Saves: saves}
}

func fileIs(t *testing.T, path, want string) {
	t.Helper()
	if body, err := os.ReadFile(path); err != nil || string(body) != want {
		t.Errorf("%s: %q, %v; want %q", path, body, err, want)
	}
}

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

func TestTheRestoreDoesNotPutBackAnOlderSaveOfASubmodule(t *testing.T) {
	for _, c := range []struct {
		name string
		kind dispatcherapi.RunKind
		task func(first *execution, saves []string) dispatcherapi.Task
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

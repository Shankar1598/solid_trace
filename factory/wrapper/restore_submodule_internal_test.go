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

// lostMachineOfEx1 is the Restore after the machine of ex1 went.
func lostMachineOfEx1() *dispatcherapi.Restore {
	return &dispatcherapi.Restore{Reason: dispatcherapi.EndPreempted, LostAt: time.Now(), Executions: []string{"ex1"}}
}

// environmentOfEx1 is the Restore of the save of the dev environment
// whose Execution was ex1.
func environmentOfEx1() *dispatcherapi.Restore {
	return &dispatcherapi.Restore{Reason: dispatcherapi.EnvironmentEnded, LostAt: time.Now(), Executions: []string{"ex1"}}
}

// fileIs checks the content of the file path.
func fileIs(t *testing.T, path, want string) {
	t.Helper()
	if body, err := os.ReadFile(path); err != nil || string(body) != want {
		t.Errorf("%s: %q, %v; want %q", path, body, err, want)
	}
}

// A save pushes a submodule only when it changed. So the submodule's ref
// can keep an older save, of work that the person discarded after it: the
// restore does not put that save back, after a lost machine or in the next
// dev environment.
func TestTheRestoreDoesNotPutBackAnOlderSaveOfASubmodule(t *testing.T) {
	for _, c := range []struct {
		name string
		task func(first *execution) dispatcherapi.Task
		// note is what the restore told.
		note func(e *execution) string
	}{
		{"a task Run", func(first *execution) dispatcherapi.Task {
			return nextExecution(first, lostMachineOfEx1())
		}, func(e *execution) string { return e.lostNote }},
		{"a dev environment", func(first *execution) dispatcherapi.Task {
			return nextEnvironment(first, environmentOfEx1())
		}, func(e *execution) string { return e.shellNote }},
	} {
		t.Run(c.name, func(t *testing.T) {
			ctx := context.Background()
			first, _, _ := submoduleExecution(t)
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

			e := setUpWithSubmodules(t, first, c.task(first))

			fileIs(t, filepath.Join(e.checkout, "app.txt"), "two\n")
			fileIs(t, filepath.Join(e.checkout, "vendor", "lib", "lib.txt"), "one\n")
			if note := c.note(e); note == "" || strings.Contains(note, "submodules") {
				t.Errorf("the restore told %q, want the restore with no submodule", note)
			}
		})
	}
}

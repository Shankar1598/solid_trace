package wrapper

import (
	"context"
	"strings"
	"testing"
)

// The save at the end of a take-over pushes only work that changed since
// the last save. With no change, it names the parent of the save that the
// WIP ref holds, so that a failed push of the branch keeps that save.
func TestTheSaveAtTheEndOfATakeOverPushesOnlyWorkThatChanged(t *testing.T) {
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
	if err != nil || pushed || saved.parent != checkpoint.parent {
		t.Errorf("the save with no change after the checkpoint: %+v, pushed %v, %v; want the parent %s", saved,
			pushed, err, checkpoint.parent)
	}

	writeFiles(t, e.checkout, map[string]string{"app.txt": "three\n"})
	saved, pushed, err = e.saver.takeOverEnded(ctx)
	if err != nil || !pushed {
		t.Fatalf("the save after a change: pushed %v, %v", pushed, err)
	}
	if wip := gitRun(t, "--git-dir", remote, "rev-parse", ref); wip != saved.Commit {
		t.Errorf("%s is %s, want the save %s", ref, wip, saved.Commit)
	}
	subject := gitRun(t, "--git-dir", remote, "log", "-1", "--format=%s", ref)
	if m := wipSubject.FindStringSubmatch(subject); m == nil || m[4] != reasonTakeOverEnded {
		t.Errorf("the save's subject %q has not the reason %q", subject, reasonTakeOverEnded)
	}
	if !strings.Contains(gitRun(t, "--git-dir", remote, "show", ref+":app.txt"), "three") {
		t.Errorf("the save has not the last app.txt")
	}
}

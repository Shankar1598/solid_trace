package capture_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/solidtrace/cli/capture"
)

// A git that ends but leaves a child that keeps its output open must not
// hold Remotes past the limit of its context.
func TestRemotesStopsAtTheContextLimitWhenAChildOfGitKeepsTheOutputOpen(t *testing.T) {
	bin := t.TempDir()
	sleep, err := exec.LookPath("sleep")
	if err != nil {
		t.Skip("no sleep on PATH")
	}
	script := "#!/bin/sh\n" + sleep + " 10 &\nexec " + sleep + " 10\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, _, ok, _ := capture.Remotes(ctx, t.TempDir())
	if took := time.Since(start); took > 3*time.Second {
		t.Fatalf("Remotes took %v, want about 700ms", took)
	}
	if ok {
		t.Error("Expected no repository from a git that does not answer")
	}
}

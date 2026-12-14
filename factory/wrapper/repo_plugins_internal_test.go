package wrapper

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// fakeClaude makes a program claude that runs script in sh for each
// command, in the folder of the checkout.
func fakeClaude(t *testing.T, script string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "claude")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

// checkoutWithSettings makes a checkout whose .claude/settings.json is
// settings.
func checkoutWithSettings(t *testing.T, settings string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".claude", "settings.json"), []byte(settings), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

const gitMarketplaceSettings = `{"enabledPlugins": {"hello@team": true},
	"extraKnownMarketplaces": {"team": {"source": {"source": "git", "url": "https://git.example/team.git"}}}}`

func TestAFillAtItsTimeLimitKillsTheChildrenOfClaude(t *testing.T) {
	dir := checkoutWithSettings(t, gitMarketplaceSettings)
	claude := fakeClaude(t, `sleep 60 & echo $! >child.pid; wait`)
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()

	out := pluginsOfCheckout(ctx, claude, dir, t.TempDir(), t.TempDir())

	b, err := os.ReadFile(filepath.Join(dir, "child.pid"))
	pid, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil || pid == 0 {
		t.Fatalf("the fake claude started no child: %v", err)
	}
	if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
		syscall.Kill(pid, syscall.SIGKILL)
		t.Errorf("the child %d of claude lives after the fill's time limit (kill 0: %v)", pid, err)
	}
	if len(out.Failed) != 1 || out.Failed[0].Plugin != "hello@team" ||
		!strings.Contains(out.Failed[0].Reason, "context deadline exceeded") {
		t.Errorf("failed is %+v, want hello@team at the time limit", out.Failed)
	}
}

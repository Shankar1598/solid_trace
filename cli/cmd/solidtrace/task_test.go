package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestTwentyProcessesThatAddAtOnceGiveTwentyTasks(t *testing.T) {
	const session = "6f1c2a7e-3b4d-4e5f-8a9b-0c1d2e3f4a5b"
	config := t.TempDir()
	project := filepath.Join(config, "projects", "-repo")
	if err := os.MkdirAll(project, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, session+".jsonl"), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	task := func(args ...string) *exec.Cmd {
		cmd := exec.Command(self, append([]string{"task"}, args...)...)
		// The socket makes it a Run, so no background capture starts.
		cmd.Env = append(os.Environ(), "SOLIDTRACE_TEST_MAIN=1", "CLAUDE_CONFIG_DIR="+config, "SOLIDTRACE_CONFIG_DIR="+t.TempDir(),
			"CLAUDE_CODE_SESSION_ID="+session, "SOLIDTRACE_AGENT_SOCKET=/no.sock")
		return cmd
	}

	failed := make(chan error, 20)
	for i := range 20 {
		cmd := task("add", fmt.Sprintf("Task %d", i))
		go func() {
			out, err := cmd.CombinedOutput()
			if err != nil {
				err = fmt.Errorf("%w: %s", err, out)
			}
			failed <- err
		}()
	}
	for range 20 {
		if err := <-failed; err != nil {
			t.Error(err)
		}
	}

	out, err := task("list").Output()
	if err != nil {
		t.Fatal(err)
	}
	ids, titles := map[string]bool{}, map[string]bool{}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		id, title, _ := strings.Cut(line, " queued ")
		ids[id], titles[title] = true, true
	}
	for i := range 20 {
		if !ids[fmt.Sprintf("t%d", i+1)] || !titles[fmt.Sprintf("Task %d", i)] {
			t.Errorf("no t%d or no Task %d in\n%s", i+1, i, out)
		}
	}
	if len(ids) != 20 || len(titles) != 20 {
		t.Errorf("%d ids and %d titles, want 20 and 20", len(ids), len(titles))
	}
}

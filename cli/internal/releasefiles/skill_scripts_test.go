package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestSkillScripts(t *testing.T) {
	root := filepath.Join("..", "..", "plugin", "skills")
	scripts, err := filepath.Glob(filepath.Join(root, "*", "test", "*_test.sh"))
	if err != nil {
		t.Fatal(err)
	}
	if len(scripts) == 0 {
		t.Fatalf("%s has no */test/*_test.sh", root)
	}
	// go test uses a cached result again until a file that the test itself read changes.
	for _, pattern := range []string{filepath.Join("*", "*.sh"), filepath.Join("*", "test", "*")} {
		files, _ := filepath.Glob(filepath.Join(root, pattern))
		for _, file := range files {
			if _, err := os.ReadFile(file); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, script := range scripts {
		name, _ := filepath.Rel(root, script)
		t.Run(filepath.ToSlash(name), func(t *testing.T) {
			t.Parallel()
			if out, err := exec.Command("bash", script).CombinedOutput(); err != nil {
				t.Errorf("%s: %v\n%s", script, err, failedChecks(string(out)))
			}
		})
	}
}

// failedChecks leaves out the lines of the checks that passed.
func failedChecks(out string) string {
	var kept []string
	for line := range strings.Lines(out) {
		if !strings.HasPrefix(line, "ok    ") {
			kept = append(kept, line)
		}
	}
	return strings.Join(kept, "")
}

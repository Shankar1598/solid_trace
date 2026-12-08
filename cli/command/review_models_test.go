package command_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/solidtrace/cli/command"
)

// modelsHome is a HOME whose Claude Code transcript of the session s-1
// has assistant lines of these models, in order.
func modelsHome(t *testing.T, models ...string) string {
	t.Helper()
	home := t.TempDir()
	var lines []map[string]any
	for _, m := range models {
		l := in(assistantLine("a-"+m, text("Done.")), "s-1", "2026-12-01T08:00:00Z")
		l["message"].(map[string]any)["model"] = m
		lines = append(lines, l, in(userLine("u-"+m, "Go on."), "s-1", "2026-12-01T08:00:01Z"))
	}
	writeLines(t, filepath.Join(home, ".claude", "projects", "-work", "s-1.jsonl"), lines...)
	return home
}

// runModels runs review models in a folder of a new repository whose
// review.toml is config ("" is no file).
func runModels(t *testing.T, home, effort, config string) (int, string, string) {
	t.Helper()
	repo := tempDir(t)
	git(t, repo, "init", "-q")
	if config != "" {
		writeFile(t, filepath.Join(repo, ".solidtrace", "review.toml"), config)
	}
	dir := filepath.Join(repo, "cli")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	env := command.Env{Dir: dir, Stdout: &stdout, Stderr: &stderr, ClaudeSessionID: "s-1", ClaudeEffort: effort,
		ClaudeProjectsDir: command.ClaudeProjectsDir(func(string) string { return "" }, home)}
	code := command.Run(context.Background(), []string{"review", "models"}, env)
	return code, stdout.String(), stderr.String()
}

func lines(s ...string) string { return strings.Join(s, "\n") + "\n" }

func TestReviewModelsGivesTheDefaultsWithTheSessionsModelAndEffort(t *testing.T) {
	// A <synthetic> line is Claude Code's own: the latest model is opus.
	home := modelsHome(t, "claude-sonnet-5-5", "claude-opus-5-5", "<synthetic>")

	code, stdout, stderr := runModels(t, home, "medium", "")

	want := lines(
		"bugs-and-spec opus high",
		"tests opus medium",
		"code-quality sonnet high",
		"verifier opus medium",
		"ha-and-infrastructure opus medium",
		"security opus medium",
		"deep-review[1] opus xhigh",
		"deep-review[2] opus xhigh",
		"deep-review[3] opus xhigh",
		"record sonnet medium",
		"sessions haiku",
		"acceptance sonnet high",
	)
	if code != 0 || stdout != want || stderr != "" {
		t.Fatalf("exit %d\n%s\nwant\n%s\nstderr: %s", code, stdout, want, stderr)
	}
}

func TestReviewModelsTakesEachValidLineOfReviewToml(t *testing.T) {
	home := modelsHome(t, "claude-fable-5-2")
	config := `# The review models of this repository.
[models]
tests = "sonnet"                 # no effort: high
code-quality = "opus ultra"
verifier = 'inherit xhigh'
security = 3
deep-review = [
  "sonnet medium",  # the first adversary
  "haiku",
]
record = ["sonnet low"]
sessions = "sonnet low"
bugs = "opus"
ha-and-infrastructure = "opus

[other]
bugs-and-spec = "haiku low"
`

	code, stdout, stderr := runModels(t, home, "max", config)

	want := lines(
		"bugs-and-spec fable max",
		"tests sonnet high",
		"code-quality sonnet high",
		"verifier fable xhigh",
		"ha-and-infrastructure fable max",
		"security fable max",
		"deep-review[1] sonnet medium",
		"deep-review[2] haiku high",
		"record sonnet medium",
		"sessions sonnet low",
		"acceptance sonnet high",
	)
	if code != 0 || stdout != want {
		t.Fatalf("exit %d\n%s\nwant\n%s", code, stdout, want)
	}
	wantErr := lines(
		`solidtrace review models: .solidtrace/review.toml: line 14: cannot read "ha-and-infrastructure = \"opus"`,
		`solidtrace review models: .solidtrace/review.toml: code-quality = "opus ultra" is not valid: code-quality uses its default "sonnet high"`,
		`solidtrace review models: .solidtrace/review.toml: security = 3 is not valid: security uses its default "inherit"`,
		`solidtrace review models: .solidtrace/review.toml: record = ["sonnet low"] is not valid: record uses its default "sonnet medium"`,
		`solidtrace review models: .solidtrace/review.toml: bugs is not a role: its line has no effect`,
	)
	if stderr != wantErr {
		t.Fatalf("stderr:\n%s\nwant\n%s", stderr, wantErr)
	}
}

func TestReviewModelsGivesInheritWhenTheSessionHasNoTranscript(t *testing.T) {
	// An empty CLAUDE_EFFORT is high.
	code, stdout, stderr := runModels(t, t.TempDir(), "", "[models]\nsessions = \"inherit\"\n")

	if code != 0 || stderr != "" {
		t.Fatalf("exit %d\n%s", code, stderr)
	}
	for _, want := range []string{"bugs-and-spec inherit high\n", "tests inherit high\n", "deep-review[1] opus xhigh\n", "sessions inherit\n"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("no %q in\n%s", want, stdout)
		}
	}
}

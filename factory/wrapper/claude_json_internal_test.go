package wrapper

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestTheTakeOverPutsTheTemplateAndTheTrustInClaudeJSON(t *testing.T) {
	dir := t.TempDir()
	template := filepath.Join(dir, "claude.json")
	os.WriteFile(template, []byte(`{"hasCompletedOnboarding": true, "projects": {}}`), 0o644)
	config := filepath.Join(dir, "config")
	checkout := "/workspace/bitbucket.org/example/repo"

	t.Run("a new config directory", func(t *testing.T) {
		if err := prepareClaudeJSON(config, template, false, checkout); err != nil {
			t.Fatal(err)
		}
		got := readClaudeJSON(t, config)
		if got["hasCompletedOnboarding"] != true {
			t.Errorf("hasCompletedOnboarding is %v, want true", got["hasCompletedOnboarding"])
		}
		if trust := projectOf(t, got, checkout)["hasTrustDialogAccepted"]; trust != true {
			t.Errorf("the checkout's hasTrustDialogAccepted is %v, want true", trust)
		}
		if info, err := os.Stat(filepath.Join(config, ".claude.json")); err != nil || info.Mode().Perm() != 0o600 {
			t.Errorf("the file's mode: %v %v, want 0600", info, err)
		}
	})

	t.Run("a file that a headless Execution wrote", func(t *testing.T) {
		os.WriteFile(filepath.Join(config, ".claude.json"),
			[]byte(`{"firstStartTime": "x", "projects": {"`+checkout+`": {"allowedTools": ["Bash"]}}}`), 0o600)
		if err := prepareClaudeJSON(config, template, false, checkout); err != nil {
			t.Fatal(err)
		}
		got := readClaudeJSON(t, config)
		if got["hasCompletedOnboarding"] != true || got["firstStartTime"] != "x" {
			t.Errorf("got %v, want the template's key and the file's key", got)
		}
		project := projectOf(t, got, checkout)
		if project["hasTrustDialogAccepted"] != true || project["allowedTools"] == nil {
			t.Errorf("the checkout's entry is %v, want the trust and the entry's keys", project)
		}
	})

	t.Run("the values of a person who took over before", func(t *testing.T) {
		os.WriteFile(filepath.Join(config, ".claude.json"), []byte(`{"hasCompletedOnboarding": false,
			"projects": {"`+checkout+`": {"hasTrustDialogAccepted": false}}}`), 0o600)
		if err := prepareClaudeJSON(config, template, false, checkout); err != nil {
			t.Fatal(err)
		}
		got := readClaudeJSON(t, config)
		if got["hasCompletedOnboarding"] != true {
			t.Errorf("hasCompletedOnboarding is %v, want the template's true", got["hasCompletedOnboarding"])
		}
		if trust := projectOf(t, got, checkout)["hasTrustDialogAccepted"]; trust != true {
			t.Errorf("the checkout's hasTrustDialogAccepted is %v, want true", trust)
		}
	})

	t.Run("the theme is the person's choice: the template's theme only when the file has none", func(t *testing.T) {
		other := filepath.Join(dir, "theme")
		os.MkdirAll(other, 0o700)
		for _, c := range []struct{ file, want string }{
			{`{"theme": "light", "projects": {}}`, "light"},
			{`{"projects": {}}`, "dark"},
		} {
			os.WriteFile(filepath.Join(other, ".claude.json"), []byte(c.file), 0o600)
			if err := prepareClaudeJSON(other, "../image/files/claude.json", false, checkout); err != nil {
				t.Fatal(err)
			}
			if got := readClaudeJSON(t, other)["theme"]; got != c.want {
				t.Errorf("from %s: the theme is %v, want %s", c.file, got, c.want)
			}
		}
	})

	t.Run("no template: the trust only", func(t *testing.T) {
		other := filepath.Join(dir, "other")
		if err := prepareClaudeJSON(other, filepath.Join(dir, "missing.json"), false, checkout); err == nil {
			t.Error("no error for a missing template")
		}
		if trust := projectOf(t, readClaudeJSON(t, other), checkout)["hasTrustDialogAccepted"]; trust != true {
			t.Errorf("the checkout's hasTrustDialogAccepted is %v, want true", trust)
		}
	})
}

func TestALinkedClaudeJSONStaysALink(t *testing.T) {
	dir := t.TempDir()
	template := filepath.Join(dir, "claude.json")
	os.WriteFile(template, []byte(`{"hasCompletedOnboarding": true}`), 0o644)
	config := filepath.Join(dir, "config")
	os.MkdirAll(filepath.Join(dir, "dotfiles"), 0o700)
	os.MkdirAll(config, 0o700)
	os.WriteFile(filepath.Join(dir, "dotfiles", ".claude.json"), []byte(`{"theme": "light"}`), 0o600)
	os.Symlink("../dotfiles/.claude.json", filepath.Join(config, ".claude.json"))

	if err := prepareClaudeJSON(config, template, true, "/workspace/repo"); err != nil {
		t.Fatal(err)
	}
	if link, err := os.Readlink(filepath.Join(config, ".claude.json")); err != nil || link != "../dotfiles/.claude.json" {
		t.Errorf(".claude.json is not the person's link: %q %v", link, err)
	}
	got := readClaudeJSON(t, filepath.Join(dir, "dotfiles"))
	if got["theme"] != "light" || got["hasCompletedOnboarding"] != true {
		t.Errorf("the link's target is %v, want the person's theme and the template's key", got)
	}
}

func readClaudeJSON(t *testing.T, config string) map[string]any {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(config, ".claude.json"))
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	return got
}

func projectOf(t *testing.T, got map[string]any, checkout string) map[string]any {
	t.Helper()
	projects, _ := got["projects"].(map[string]any)
	project, _ := projects[checkout].(map[string]any)
	return project
}

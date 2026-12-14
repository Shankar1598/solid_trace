package wrapper

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

type shellHome struct {
	home, config, checkout, workDir string
	e                               *execution
}

func newShellHome(t *testing.T) shellHome {
	t.Helper()
	dir := t.TempDir()
	h := shellHome{home: filepath.Join(dir, "home"), checkout: filepath.Join(dir, "work space", "it's")}
	h.config = filepath.Join(h.home, ".claude")
	h.workDir = filepath.Join(h.checkout, "app")
	for _, d := range []string{h.home, h.workDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	h.e = &execution{cfg: config{home: h.home, claudeConfig: h.config}, checkout: h.checkout, workDir: h.workDir}
	return h
}

func (h shellHome) start(t *testing.T) {
	t.Helper()
	template := filepath.Join(t.TempDir(), "claude.json")
	os.WriteFile(template, []byte(`{"hasCompletedOnboarding": true, "projects": {}}`), 0o644)
	var stderr strings.Builder
	if code := PrepareShells([]string{h.home, h.e.shellFile(), template, h.config, h.checkout, h.workDir},
		&stderr); code != 0 {
		t.Fatalf("prepare-shells: exit %d: %s", code, stderr.String())
	}
}

// shell runs bash with args in dir, with only HOME and PATH, and gives
// what it prints.
func (h shellHome) shell(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("bash", args...)
	cmd.Dir = dir
	cmd.Env = []string{"HOME=" + h.home, "PATH=" + os.Getenv("PATH"), "TERM=dumb"}
	cmd.Stderr = io.Discard
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("bash %q: %v: %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func countLine(t *testing.T, path string) int {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Count("\n"+string(b), "\n"+shellInclude+"\n")
}

func TestAnInteractiveShellInTheHomeGoesToTheProjectsFolderAndANonInteractiveShellStays(t *testing.T) {
	h := newShellHome(t)
	h.start(t)
	show := `echo "$PWD|$CLAUDE_CONFIG_DIR"`
	for _, c := range []struct {
		name, dir, want string
		args            []string
	}{
		{"an interactive login shell (ssh, sudo -i)", h.home, h.workDir, []string{"-il", "-c", show}},
		{"an interactive shell that reads ~/.bashrc", h.home, h.workDir, []string{"-i", "-c", show}},
		{"an interactive shell in /", "/", h.workDir, []string{"-il", "-c", show}},
		{"an interactive shell in another folder", h.checkout, h.checkout, []string{"-il", "-c", show}},
		{"a non-interactive login shell", h.home, h.home, []string{"-l", "-c", show}},
	} {
		if got := h.shell(t, c.dir, c.args...); got != c.want+"|"+h.config {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want+"|"+h.config)
		}
	}
	if got := h.shell(t, h.home, "-c", "pwd"); got != h.home {
		t.Errorf("bash -c pwd: got %q, want the home %s", got, h.home)
	}
}

func TestTheStartsWriteTheIncludeLineOneTime(t *testing.T) {
	h := newShellHome(t)
	h.start(t)
	h.start(t)
	for _, name := range []string{".bashrc", ".profile"} {
		if n := countLine(t, filepath.Join(h.home, name)); n != 1 {
			t.Errorf("~/%s has the include line %d times, want 1", name, n)
		}
	}
}

func TestAPersonsBashProfileGetsTheIncludeLineThroughItsLinkAndTheirProfileDoesNot(t *testing.T) {
	h := newShellHome(t)
	dotfiles := filepath.Join(h.home, "dotfiles")
	os.Mkdir(dotfiles, 0o755)
	os.WriteFile(filepath.Join(dotfiles, "bash_profile"), []byte("export MINE=1"), 0o644)
	os.Symlink("dotfiles/bash_profile", filepath.Join(h.home, ".bash_profile"))
	os.WriteFile(filepath.Join(h.home, ".profile"), []byte("export PROFILE=1\n"), 0o644)

	h.start(t)

	b, _ := os.ReadFile(filepath.Join(dotfiles, "bash_profile"))
	if string(b) != "export MINE=1\n"+shellInclude+"\n" {
		t.Errorf("the linked ~/.bash_profile is %q, want the person's line and the include line", b)
	}
	if link, err := os.Readlink(filepath.Join(h.home, ".bash_profile")); err != nil || link != "dotfiles/bash_profile" {
		t.Errorf("~/.bash_profile is not the person's link: %q %v", link, err)
	}
	if b, _ := os.ReadFile(filepath.Join(h.home, ".profile")); string(b) != "export PROFILE=1\n" {
		t.Errorf("~/.profile is %q, want it as the person left it", b)
	}
	if got := h.shell(t, h.home, "-il", "-c", `echo "$MINE $PWD"`); got != "1 "+h.workDir {
		t.Errorf("an interactive login shell: got %q, want the person's variable and the Project's folder", got)
	}
}

func TestTheStartKeepsThePersonsClaudeJSONValues(t *testing.T) {
	h := newShellHome(t)
	os.MkdirAll(h.config, 0o700)
	os.WriteFile(filepath.Join(h.config, ".claude.json"), []byte(`{"hasCompletedOnboarding": false, "theme": "light",
		"projects": {"`+h.checkout+`": {"hasTrustDialogAccepted": false, "allowedTools": ["Bash"]}}}`), 0o600)

	h.start(t)

	got := readClaudeJSON(t, h.config)
	if got["hasCompletedOnboarding"] != false || got["theme"] != "light" {
		t.Errorf("got %v, want the person's onboarding and theme", got)
	}
	if project := projectOf(t, got, h.checkout); project["hasTrustDialogAccepted"] != false ||
		project["allowedTools"] == nil {
		t.Errorf("the checkout's entry is %v, want the person's values", project)
	}
	if trust := projectOf(t, got, h.workDir)["hasTrustDialogAccepted"]; trust != true {
		t.Errorf("the Project's folder's hasTrustDialogAccepted is %v, want true", trust)
	}
}

func TestTheFirstStartAcceptsTheFirstStartScreens(t *testing.T) {
	h := newShellHome(t)
	h.start(t)
	got := readClaudeJSON(t, h.config)
	if got["hasCompletedOnboarding"] != true {
		t.Errorf("hasCompletedOnboarding is %v, want true", got["hasCompletedOnboarding"])
	}
	for _, dir := range []string{h.checkout, h.workDir} {
		if trust := projectOf(t, got, dir)["hasTrustDialogAccepted"]; trust != true {
			t.Errorf("the hasTrustDialogAccepted of %s is %v, want true", dir, trust)
		}
	}
}

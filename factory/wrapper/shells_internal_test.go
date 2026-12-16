package wrapper

import (
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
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
	h.e = &execution{cfg: config{dir: filepath.Join(dir, "wrapper dir"), home: h.home, claudeConfig: h.config},
		checkout: h.checkout, workDir: h.workDir}
	return h
}

func (h shellHome) start(t *testing.T) {
	t.Helper()
	var stderr strings.Builder
	if code := PrepareShells([]string{h.home, h.e.shellFile(), h.config, h.e.cfg.tokenFile(), h.checkout},
		&stderr); code != 0 {
		t.Fatalf("prepare-shells: exit %d: %s", code, stderr.String())
	}
}

const shellMark = "shell-test:"

func (h shellHome) shell(t *testing.T, dir, show string, flags ...string) string {
	t.Helper()
	cmd := exec.Command("bash", append(flags, "-c", `echo "`+shellMark+show+`"`)...)
	cmd.Dir = dir
	cmd.Env = []string{"HOME=" + h.home, "PATH=" + os.Getenv("PATH"), "TERM=dumb"}
	cmd.Stderr = io.Discard
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("bash %q: %v: %s", flags, err, out)
	}
	for _, line := range strings.Split(string(out), "\n") {
		if value, ok := strings.CutPrefix(line, shellMark); ok {
			return value
		}
	}
	t.Fatalf("bash %q printed no line with %q: %s", flags, shellMark, out)
	return ""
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
	for _, c := range []struct {
		name, dir, want, flags string
	}{
		{"an interactive login shell (ssh, sudo -i)", h.home, h.workDir, "-il"},
		{"an interactive shell that reads ~/.bashrc", h.home, h.workDir, "-i"},
		{"an interactive shell in /", "/", h.workDir, "-il"},
		{"an interactive shell in another folder", h.checkout, h.checkout, "-il"},
		{"a non-interactive login shell", h.home, h.home, "-l"},
	} {
		if got := h.shell(t, c.dir, "$PWD|$CLAUDE_CONFIG_DIR", c.flags); got != c.want+"|"+h.config {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want+"|"+h.config)
		}
	}
	if got := h.shell(t, h.home, "$PWD"); got != h.home {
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

func TestASecondStartReplacesTheShellFile(t *testing.T) {
	h := newShellHome(t)
	h.start(t)
	h.e.workDir = h.checkout
	h.start(t)
	if b, err := os.ReadFile(filepath.Join(h.home, shellFileName)); err != nil || string(b) != h.e.shellFile() {
		t.Errorf("~/%s is %q (%v), want the content of the second start", shellFileName, b, err)
	}
	if parts, _ := filepath.Glob(filepath.Join(h.home, shellFileName+".part*")); len(parts) != 0 {
		t.Errorf("the starts left %v in the home", parts)
	}
}

func TestAPersonsBashProfileGetsTheIncludeLineAtItsStartThroughItsLinkAndTheirProfileDoesNot(t *testing.T) {
	h := newShellHome(t)
	dotfiles := filepath.Join(h.home, "dotfiles")
	os.Mkdir(dotfiles, 0o755)
	mine := "export MINE=1\nreturn\n"
	os.WriteFile(filepath.Join(dotfiles, "bash_profile"), []byte(mine), 0o640)
	os.Symlink("dotfiles/bash_profile", filepath.Join(h.home, ".bash_profile"))
	os.WriteFile(filepath.Join(h.home, ".profile"), []byte("export PROFILE=1\n"), 0o644)

	h.start(t)

	b, _ := os.ReadFile(filepath.Join(dotfiles, "bash_profile"))
	if string(b) != shellInclude+"\n"+mine {
		t.Errorf("the linked ~/.bash_profile is %q, want the include line, then the person's lines", b)
	}
	if info, err := os.Stat(filepath.Join(dotfiles, "bash_profile")); err != nil || info.Mode().Perm() != 0o640 {
		t.Errorf("the linked ~/.bash_profile's mode: %v %v, want the person's 0640", info, err)
	}
	if link, err := os.Readlink(filepath.Join(h.home, ".bash_profile")); err != nil || link != "dotfiles/bash_profile" {
		t.Errorf("~/.bash_profile is not the person's link: %q %v", link, err)
	}
	if b, _ := os.ReadFile(filepath.Join(h.home, ".profile")); string(b) != "export PROFILE=1\n" {
		t.Errorf("~/.profile is %q, want it as the person left it", b)
	}
	if got := h.shell(t, h.home, "$MINE $PWD", "-il"); got != "1 "+h.workDir {
		t.Errorf("an interactive login shell: got %q, want the person's variable and the Project's folder, "+
			"also with a return in the person's file", got)
	}
}

func TestTheStartPutsNoFirstStartKeysInClaudeJSONAndKeepsThePersons(t *testing.T) {
	h := newShellHome(t)
	h.start(t)
	got, err := loadJSONObject(filepath.Join(h.config, ".claude.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"hasCompletedOnboarding", "theme"} {
		if _, has := got[key]; has {
			t.Errorf("the first start put %s in .claude.json: %v; claude must show its first-start screens", key, got)
		}
	}
	projects, _ := got["projects"].(map[string]any)
	for dir, project := range projects {
		if trust, has := project.(map[string]any)["hasTrustDialogAccepted"]; has {
			t.Errorf("the first start trusts %s: %v", dir, trust)
		}
	}

	os.WriteFile(filepath.Join(h.config, ".claude.json"), []byte(`{"hasCompletedOnboarding": true, "theme": "light",
		"projects": {"`+h.checkout+`": {"hasTrustDialogAccepted": true}}}`), 0o600)
	h.start(t)
	got = readClaudeJSON(t, h.config)
	if got["hasCompletedOnboarding"] != true || got["theme"] != "light" ||
		projectOf(t, got, h.checkout)["hasTrustDialogAccepted"] != true {
		t.Errorf("got %v, want the person's onboarding, theme and trust from the data disk", got)
	}
}

func readSettings(t *testing.T, config string) map[string]any {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(config, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	return got
}

func TestTheStartPutsAutoModeAndFullScreenInTheSettingsOnlyWhenThePersonHasNoValue(t *testing.T) {
	h := newShellHome(t)
	h.start(t)
	got := readSettings(t, h.config)
	want := map[string]any{"tui": "fullscreen", "permissions": map[string]any{"defaultMode": "auto"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("the settings after the first start are %v, want %v", got, want)
	}

	os.WriteFile(filepath.Join(h.config, "settings.json"), []byte(`{"tui": "default", "model": "opus",
		"permissions": {"defaultMode": "plan", "allow": ["Bash(ls)"]}}`), 0o600)
	h.start(t)
	got = readSettings(t, h.config)
	want = map[string]any{"tui": "default", "model": "opus",
		"permissions": map[string]any{"defaultMode": "plan", "allow": []any{"Bash(ls)"}}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("the settings after a start are %v, want the person's values %v", got, want)
	}

	os.WriteFile(filepath.Join(h.config, "settings.json"), []byte(`{"permissions": {"allow": []}}`), 0o600)
	h.start(t)
	got = readSettings(t, h.config)
	want = map[string]any{"tui": "fullscreen", "permissions": map[string]any{"defaultMode": "auto", "allow": []any{}}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("the settings after a start are %v, want the missing defaults and the person's keys %v", got, want)
	}
}

func TestAShellFindsTheNativeClaudeOfTheHomeFirst(t *testing.T) {
	h := newShellHome(t)
	h.start(t)
	bin := filepath.Join(h.home, ".local", "bin")
	for _, flags := range []string{"-il", "-i", "-l"} {
		if got := h.shell(t, h.home, "$PATH", flags); !strings.HasPrefix(got, bin+":") ||
			strings.Count(got, bin) != 1 {
			t.Errorf("bash %s has PATH %q, want %s one time, first", flags, got, bin)
		}
	}
}

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
)

const fakeClaude = `#!/bin/sh
echo "claude $*" >>"$STATE/calls"
m="$STATE/marketplace"
p="$STATE/plugin"
case "$*" in
"plugin marketplace list --json")
  [ ! -f "$STATE/cursor-plugins" ] || printf '[{"name": "cursor-plugins", "repo": "cursor/plugins"}]\n'
  if [ -f "$m" ]; then
    ref="$(cat "$m")"
    printf '[\n  {\n    "name": "solidtrace",\n    "source": "github",\n    "repo": "Shankar1598/solid_trace",\n'
    [ -z "$ref" ] || printf '    "ref": "%s",\n' "$ref"
    printf '    "installLocation": "/home/a/.claude/plugins/marketplaces/solidtrace"\n  }\n]\n'
  else
    echo "[]"
  fi ;;
"plugin marketplace remove solidtrace") rm -f "$m" "$p" ;;
"plugin marketplace add cursor/plugins")
  [ ! -f "$STATE/pstack-fails" ] || exit 1
  touch "$STATE/cursor-plugins" ;;
"plugin install pstack@cursor-plugins --scope user")
  [ -f "$STATE/cursor-plugins" ] || exit 1
  touch "$STATE/pstack" ;;
"plugin marketplace add "*)
  ref=""
  case "$4" in *"#"*) ref="${4#*#}" ;; esac
  n="$(cat "$STATE/fails-$ref" 2>/dev/null || echo 0)"
  if [ "$n" -gt 0 ]; then
    echo $((n - 1)) >"$STATE/fails-$ref"
    echo "Failed to clone the marketplace" >&2
    exit 1
  fi
  printf '%s' "$ref" >"$m" ;;
"plugin list")
  [ ! -f "$p" ] || echo "  solidtrace@solidtrace"
  [ ! -f "$STATE/pstack" ] || echo "  pstack@cursor-plugins" ;;
"plugin install solidtrace@solidtrace" | "plugin update solidtrace@solidtrace")
  [ -f "$m" ] || exit 1
  [ ! -f "$STATE/install-fails-$(cat "$m")" ] || exit 1
  cp "$m" "$p" ;;
esac
`

type setupWorld struct {
	t     *testing.T
	state string
	home  string
	tools string
	bin   string
	env   []string
}

func newSetupWorld(t *testing.T, oldRef string, installed bool) *setupWorld {
	t.Helper()
	root := t.TempDir()
	w := &setupWorld{t: t, state: filepath.Join(root, "state"), home: filepath.Join(root, "home"), tools: filepath.Join(root, "tools"),
		bin: filepath.Join(root, "bin")}
	tools, bin := w.tools, w.bin
	for _, dir := range []string{w.state, tools, bin, filepath.Join(root, "home")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for path, body := range map[string]string{
		filepath.Join(tools, "claude"): fakeClaude,
		filepath.Join(tools, "curl"): "#!/bin/sh\ncase \"$*\" in " +
			"*astral.sh*) echo 'mkdir -p \"$HOME/.local/bin\" && printf \"#!/bin/sh\\n\" >\"$HOME/.local/bin/uv\" && chmod +x \"$HOME/.local/bin/uv\"' ;; " +
			"*install.sh*) [ ! -f \"$STATE/no-release\" ] || exit 22; echo 'exit 0' ;; esac\n",
		filepath.Join(tools, "brew"):  "#!/bin/sh\necho \"brew $*\" >>\"$STATE/calls\"\nprintf '#!/bin/sh\\n' >\"$(dirname \"$0\")/$2\"\nchmod +x \"$(dirname \"$0\")/$2\"\n",
		filepath.Join(tools, "sleep"): "#!/bin/sh\necho \"sleep $*\" >>\"$STATE/calls\"\n",
		filepath.Join(bin, "solidtrace"): "#!/bin/sh\ncase \"$1\" in version) echo " + oldRef + " ;; " +
			"capture) echo '  ✓ Sign-in  signed in' ;; esac\n",
	} {
		if err := os.WriteFile(path, []byte(body), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if installed {
		w.write("marketplace", oldRef)
		w.write("plugin", oldRef)
	}
	w.env = []string{
		"PATH=" + tools + string(os.PathListSeparator) + os.Getenv("PATH"),
		"HOME=" + filepath.Join(root, "home"),
		"STATE=" + w.state,
		"SOLIDTRACE_VERSION=v0.28.0",
		"SOLIDTRACE_INSTALL_DIR=" + bin,
		"BITBUCKET_TOKEN=x",
	}
	return w
}

func (w *setupWorld) claudeOffPath(want string, others ...string) {
	w.t.Helper()
	if _, err := os.Stat("/usr/bin/claude"); err == nil {
		w.t.Skip("/usr/bin has a claude")
	}
	if err := os.Remove(filepath.Join(w.tools, "claude")); err != nil {
		w.t.Fatal(err)
	}
	for _, p := range append(others, want) {
		body := "#!/bin/sh\necho \"claude of " + p + " $*\" >>\"$STATE/calls\"\nexit 1\n"
		if p == want {
			body = fakeClaude
		}
		path := filepath.Join(w.home, p)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			w.t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o700); err != nil {
			w.t.Fatal(err)
		}
	}
	w.env[0] = "PATH=" + w.tools + ":/usr/bin:/bin"
}

func (w *setupWorld) write(name, text string) {
	w.t.Helper()
	if err := os.WriteFile(filepath.Join(w.state, name), []byte(text), 0o600); err != nil {
		w.t.Fatal(err)
	}
}

func (w *setupWorld) read(name string) (string, bool) {
	data, err := os.ReadFile(filepath.Join(w.state, name))
	return string(data), err == nil
}

func (w *setupWorld) setup() (string, error) {
	w.t.Helper()
	cmd := exec.Command("sh", filepath.Join("..", "..", "setup-claude-code.sh"))
	cmd.Env = w.env
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func (w *setupWorld) calls(prefix string) int {
	data, _ := w.read("calls")
	n := 0
	for _, line := range strings.Split(data, "\n") {
		if strings.HasPrefix(line, prefix) {
			n++
		}
	}
	return n
}

func TestSetupAddsTheOldMarketplaceAgainWhenItCannotAddTheNewOne(t *testing.T) {
	for _, c := range []struct{ name, oldRef, from string }{
		{"at a tag", "v0.27.0", "Shankar1598/solid_trace#v0.27.0"},
		{"with no ref", "", "Shankar1598/solid_trace"},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newSetupWorld(t, c.oldRef, true)
			w.write("fails-v0.28.0", "99")

			out, err := w.setup()
			if err == nil {
				t.Fatalf("setup passed:\n%s", out)
			}
			want := "setup: could not add the solidtrace marketplace at v0.28.0. The marketplace and the solidtrace plugin are again from " + c.from + "."
			if !strings.Contains(out, want) {
				t.Errorf("the output does not have %q:\n%s", want, out)
			}
			if got := w.calls("claude plugin marketplace add Shankar1598/solid_trace#v0.28.0 "); got != 3 {
				t.Errorf("%d adds at v0.28.0, want 3", got)
			}
			if got := w.calls("sleep 5"); got != 2 {
				t.Errorf("%d waits, want 2", got)
			}
			for _, name := range []string{"marketplace", "plugin"} {
				if got, ok := w.read(name); !ok || got != c.oldRef {
					t.Errorf("%s: %q (there: %v), want %q", name, got, ok, c.oldRef)
				}
			}
		})
	}
}

func TestSetupSaysThatThePluginIsNotInstalledWhenTheOldMarketplaceFailsToo(t *testing.T) {
	w := newSetupWorld(t, "v0.27.0", true)
	w.write("fails-v0.28.0", "99")
	w.write("fails-v0.27.0", "99")

	out, err := w.setup()
	if err == nil {
		t.Fatalf("setup passed:\n%s", out)
	}
	if want := "The solidtrace plugin is not installed. Run this script again."; !strings.Contains(out, want) {
		t.Errorf("the output does not have %q:\n%s", want, out)
	}
}

func TestSetupAddsTheMarketplaceAtTheSecondTry(t *testing.T) {
	w := newSetupWorld(t, "v0.27.0", true)
	w.write("fails-v0.28.0", "1")

	if out, err := w.setup(); err != nil {
		t.Fatalf("setup: %v\n%s", err, out)
	}
	for _, name := range []string{"marketplace", "plugin"} {
		if got, _ := w.read(name); got != "v0.28.0" {
			t.Errorf("%s: %q, want v0.28.0", name, got)
		}
	}
}

func TestSetupWithNoMarketplaceFailsWhenItCannotAddIt(t *testing.T) {
	w := newSetupWorld(t, "", false)
	w.write("fails-v0.28.0", "99")

	out, err := w.setup()
	if err == nil {
		t.Fatalf("setup passed:\n%s", out)
	}
	if want := "setup: could not add the solidtrace marketplace at v0.28.0. Run this script again."; !strings.Contains(out, want) {
		t.Errorf("the output does not have %q:\n%s", want, out)
	}
	if _, ok := w.read("marketplace"); ok {
		t.Error("a marketplace is there")
	}
}

func TestSetupAddsTheOldMarketplaceAgainWhenThePluginInstallFails(t *testing.T) {
	w := newSetupWorld(t, "v0.27.0", true)
	w.write("install-fails-v0.28.0", "")

	out, err := w.setup()
	if err == nil {
		t.Fatalf("setup passed:\n%s", out)
	}
	want := "setup: could not install solidtrace@solidtrace at v0.28.0. The marketplace and the solidtrace plugin are again from Shankar1598/solid_trace#v0.27.0."
	if !strings.Contains(out, want) {
		t.Errorf("the output does not have %q:\n%s", want, out)
	}
	for _, name := range []string{"marketplace", "plugin"} {
		if got, _ := w.read(name); got != "v0.27.0" {
			t.Errorf("%s: %q, want v0.27.0", name, got)
		}
	}
}

func TestSetupChangesNothingWhenTheReleaseIsNotPublished(t *testing.T) {
	w := newSetupWorld(t, "v0.27.0", true)
	w.write("no-release", "")

	out, err := w.setup()
	if err == nil {
		t.Fatalf("setup passed:\n%s", out)
	}
	if want := "v0.28.0 has no published install.sh yet"; !strings.Contains(out, want) {
		t.Errorf("the output does not have %q:\n%s", want, out)
	}
	if got := w.calls("claude plugin marketplace remove"); got != 0 {
		t.Errorf("%d removes, want 0", got)
	}
	for _, name := range []string{"marketplace", "plugin"} {
		if got, _ := w.read(name); got != "v0.27.0" {
			t.Errorf("%s: %q, want v0.27.0", name, got)
		}
	}
}

func TestSetupInstallsPstackForThisUser(t *testing.T) {
	w := newSetupWorld(t, "v0.27.0", true)

	out, err := w.setup()
	if err != nil {
		t.Fatalf("setup: %v\n%s", err, out)
	}
	if _, ok := w.read("pstack"); !ok {
		t.Errorf("pstack is not installed:\n%s", out)
	}
	if !strings.Contains(out, "  - pstack: installed\n") || strings.Contains(out, "Still to do") {
		t.Errorf("the summary does not say that pstack is installed:\n%s", out)
	}

	before := w.calls("claude plugin marketplace add cursor/plugins") + w.calls("claude plugin install pstack")
	out, err = w.setup()
	if err != nil {
		t.Fatalf("setup again: %v\n%s", err, out)
	}
	if after := w.calls("claude plugin marketplace add cursor/plugins") + w.calls("claude plugin install pstack"); after != before {
		t.Errorf("the second run added or installed pstack again (%d calls, then %d)", before, after)
	}
	if !strings.Contains(out, "  - pstack: installed already\n") {
		t.Errorf("the summary of the second run:\n%s", out)
	}
}

func TestSetupGoesOnWhenThePstackInstallFails(t *testing.T) {
	w := newSetupWorld(t, "v0.27.0", true)
	w.write("pstack-fails", "")

	out, err := w.setup()
	if err != nil {
		t.Fatalf("setup failed with pstack: %v\n%s", err, out)
	}
	if got, _ := w.read("plugin"); got != "v0.28.0" {
		t.Errorf("plugin: %q, want v0.28.0", got)
	}
	if want := "  - pstack: the install failed. To try again, run: claude plugin marketplace add cursor/plugins; claude plugin install pstack@cursor-plugins --scope user\n"; !strings.Contains(out, want) {
		t.Errorf("the output does not have %q:\n%s", want, out)
	}
}

func TestSetupWithNoTerminalNamesTheBitbucketCommandInTheSummary(t *testing.T) {
	w := newSetupWorld(t, "v0.27.0", true)
	w.env = slices.DeleteFunc(w.env, func(v string) bool { return strings.HasPrefix(v, "BITBUCKET_TOKEN=") })

	out, err := w.setup()
	if err != nil {
		t.Fatalf("setup: %v\n%s", err, out)
	}
	if want := "  - On bitbucket.org, open-pr and update-pr need a Bitbucket API token. Run in a terminal: "; !strings.Contains(out, want) ||
		!strings.Contains(out, "/solidtrace bitbucket login.") {
		t.Errorf("the summary does not name the Bitbucket command:\n%s", out)
	}
	if strings.Contains(out, "[y/N]") {
		t.Errorf("the script asked a question with no terminal:\n%s", out)
	}
}

func TestSetupUsesTheNewestClaudeOfAnEditorWhenClaudeIsNotOnPATH(t *testing.T) {
	w := newSetupWorld(t, "v0.27.0", true)
	newest := ".cursor-server/extensions/anthropic.claude-code-10.0.1-linux-x64/resources/native-binary/claude"
	w.claudeOffPath(newest,
		".vscode/extensions/anthropic.claude-code-9.9.9-linux-x64/resources/native-binary/claude",
		".vscode/extensions/anthropic.claude-code-10.0.0-linux-x64/resources/native-binary/claude")

	out, err := w.setup()
	if err != nil {
		t.Fatalf("setup: %v\n%s", err, out)
	}
	if want := "==> Using " + filepath.Join(w.home, newest) + ": claude is not on PATH"; !strings.Contains(out, want) {
		t.Errorf("the output does not have %q:\n%s", want, out)
	}
	if got := w.calls("claude of "); got != 0 {
		t.Errorf("%d calls to an older claude", got)
	}
	if got, _ := w.read("plugin"); got != "v0.28.0" {
		t.Errorf("plugin: %q, want v0.28.0", got)
	}
}

func TestSetupPrefersTheClaudeOfLocalBinToTheClaudeOfAnEditor(t *testing.T) {
	w := newSetupWorld(t, "v0.27.0", true)
	w.claudeOffPath(".local/bin/claude",
		".vscode/extensions/anthropic.claude-code-9.9.9-linux-x64/resources/native-binary/claude")

	if out, err := w.setup(); err != nil {
		t.Fatalf("setup: %v\n%s", err, out)
	}
	if got := w.calls("claude of "); got != 0 {
		t.Errorf("%d calls to the claude of the editor", got)
	}
}

func TestSetupWithNoClaudeSaysWhereItLooked(t *testing.T) {
	w := newSetupWorld(t, "v0.27.0", true)
	w.claudeOffPath(".vscode/extensions/not-claude/claude")

	out, err := w.setup()
	if err == nil {
		t.Fatalf("setup passed:\n%s", out)
	}
	want := "setup: claude is necessary. It is not on PATH, in ~/.local/bin or ~/.claude/local, or in the extensions of VS Code, Cursor or Windsurf"
	if !strings.Contains(out, want) {
		t.Errorf("the output does not have %q:\n%s", want, out)
	}
}

func videoWorld(t *testing.T) *setupWorld {
	t.Helper()
	for _, tool := range []string{"uv", "ffmpeg", "node"} {
		for _, dir := range []string{"/usr/bin", "/bin"} {
			if _, err := os.Stat(filepath.Join(dir, tool)); err == nil {
				t.Skipf("%s has a %s", dir, tool)
			}
		}
	}
	w := newSetupWorld(t, "v0.27.0", true)
	w.env[0] = "PATH=" + w.tools + ":/usr/bin:/bin"
	return w
}

func TestSetupInstallsTheVideoTools(t *testing.T) {
	w := videoWorld(t)

	out, err := w.setup()
	if err != nil {
		t.Fatalf("setup: %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(w.home, ".local", "bin", "uv")); err != nil {
		t.Errorf("uv is not in ~/.local/bin: %v\n%s", err, out)
	}
	for _, tool := range []string{"ffmpeg", "node"} {
		if got := w.calls("brew install " + tool); got != 1 {
			t.Errorf("%d installs of %s, want 1", got, tool)
		}
	}
	if !strings.Contains(out, "  - Tools for the videos of same-page (uv, ffmpeg, Node): installed\n") {
		t.Errorf("the summary does not say that the video tools are installed:\n%s", out)
	}

	if out, err = w.setup(); err != nil {
		t.Fatalf("setup again: %v\n%s", err, out)
	}
	if got := w.calls("brew install"); got != 2 {
		t.Errorf("%d brew installs after two runs, want 2", got)
	}
}

func TestSetupNamesTheVideoToolsThatItCannotInstall(t *testing.T) {
	w := videoWorld(t)
	if err := os.Remove(filepath.Join(w.tools, "brew")); err != nil {
		t.Fatal(err)
	}

	out, err := w.setup()
	if err != nil {
		t.Fatalf("setup: %v\n%s", err, out)
	}
	if !strings.Contains(out, "  - The videos of same-page need: ffmpeg node. Install them with your package manager.") {
		t.Errorf("the summary does not name ffmpeg and node:\n%s", out)
	}
}

func TestSetupSignsInWithTheConsoleURLAndGivesAnIngestURLOnlyWhenSet(t *testing.T) {
	const console, ingest = "https://solidtrace.example.com", "https://solidtrace.example.com:4443"
	// With no display on Linux, the script signs in with a code (--device).
	device := "--device "
	if runtime.GOOS == "darwin" {
		device = ""
	}
	for name, tc := range map[string]struct {
		env  []string
		want string
	}{
		"Console URL only, no display": {[]string{"SOLIDTRACE_CONSOLE_URL=" + console}, device + console},
		"Console URL only, a display":  {[]string{"SOLIDTRACE_CONSOLE_URL=" + console, "DISPLAY=:0"}, console},
		"an older Console's command, no display": {[]string{"SOLIDTRACE_CONSOLE_URL=" + console,
			"SOLIDTRACE_INGEST_URL=" + ingest}, device + "--ingest-url " + ingest + " " + console},
		"an older Console's command, a display": {[]string{"SOLIDTRACE_CONSOLE_URL=" + console,
			"SOLIDTRACE_INGEST_URL=" + ingest, "DISPLAY=:0"}, "--ingest-url " + ingest + " " + console},
	} {
		t.Run(name, func(t *testing.T) {
			w := newSetupWorld(t, "v0.28.0", true)
			notSignedIn := "#!/bin/sh\ncase \"$1\" in version) echo v0.28.0 ;; login) echo \"solidtrace $*\" >>\"$STATE/calls\" ;; esac\n"
			if err := os.WriteFile(filepath.Join(w.bin, "solidtrace"), []byte(notSignedIn), 0o700); err != nil {
				t.Fatal(err)
			}
			w.env = append(w.env, tc.env...)

			if out, err := w.setup(); err != nil {
				t.Fatalf("setup: %v\n%s", err, out)
			}
			calls, _ := w.read("calls")
			var logins []string
			for _, line := range strings.Split(calls, "\n") {
				if args, ok := strings.CutPrefix(line, "solidtrace login "); ok {
					logins = append(logins, args)
				}
			}
			if !slices.Equal(logins, []string{tc.want}) {
				t.Errorf("logins = %q, want [solidtrace login %s]", logins, tc.want)
			}
		})
	}
}

package wrapper

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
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

// cacheClaude is a fake claude that keeps each command in calls, installs
// a plugin as a folder in p, and lists the installed plugins.
const cacheClaude = `mkdir -p "$CLAUDE_CONFIG_DIR" && echo "$*" >>"$CLAUDE_CONFIG_DIR/calls"
case "$2" in
install) mkdir -p "$CLAUDE_CONFIG_DIR/p/$3" && echo "$3" >>"$CLAUDE_CONFIG_DIR/installed" ;;
list) printf '['; sort -u "$CLAUDE_CONFIG_DIR/installed" | sed 's|.*|{"id":"&","installPath":"'"$CLAUDE_CONFIG_DIR"'/p/&"}|' |
  paste -sd, -; echo ']' ;;
esac`

// gitSettings enables the plugins ids, of the git marketplace team.
func gitSettings(t *testing.T, ids ...string) string {
	t.Helper()
	enabled := map[string]bool{}
	for _, id := range ids {
		enabled[id] = true
	}
	b, err := json.Marshal(map[string]any{"enabledPlugins": enabled, "extraKnownMarketplaces": map[string]any{
		"team": map[string]any{"source": map[string]string{"source": "git", "url": "https://git.example/team.git"}}}})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// fillCalls gives the claude commands of the fills of the cache's one
// entry.
func fillCalls(t *testing.T, cache string) []string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(cacheEntry(t, cache), "config", "calls"))
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(b)), "\n")
}

func cacheEntry(t *testing.T, cache string) string {
	t.Helper()
	entries, _ := filepath.Glob(filepath.Join(cache, "claude-plugins", "*"))
	if len(entries) != 1 {
		t.Fatalf("the cache has the entries %v, want one", entries)
	}
	return entries[0]
}

func loaded(out repoPluginsOutput) []string {
	var ids []string
	for _, p := range out.Plugins {
		ids = append(ids, p.ID)
	}
	return ids
}

func TestARunKeepsItsCachedPluginWhenAnotherFillHoldsTheLockPastItsWait(t *testing.T) {
	cache, claude := t.TempDir(), fakeClaude(t, cacheClaude)
	first := pluginsOfCheckout(context.Background(), claude, checkoutWithSettings(t, gitSettings(t, "hello@team")),
		cache, t.TempDir())
	if got := loaded(first); !slices.Equal(got, []string{"hello@team"}) {
		t.Fatalf("the first fill loads %v (failed %+v), want hello@team", got, first.Failed)
	}
	lock, err := os.OpenFile(filepath.Join(cacheEntry(t, cache), "lock"), os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()

	out := pluginsOfCheckout(ctx, claude, checkoutWithSettings(t, gitSettings(t, "hello@team", "other@team")),
		cache, t.TempDir())

	if got := loaded(out); !slices.Equal(got, []string{"hello@team"}) || out.Plugins[0].Dir != first.Plugins[0].Dir {
		t.Errorf("while another fill holds the lock, the Run loads %+v, want the cached %+v", out.Plugins, first.Plugins)
	}
	want := []dispatcherapi.PluginFailure{{Plugin: "other@team",
		Reason: "another Execution fills the plugin cache, and it did not end in time"}}
	if !slices.Equal(out.Failed, want) {
		t.Errorf("failed is %+v, want %+v", out.Failed, want)
	}
}

func TestARecordWhoseFolderIsGoneFillsAgain(t *testing.T) {
	cache, claude := t.TempDir(), fakeClaude(t, cacheClaude)
	dir := checkoutWithSettings(t, gitSettings(t, "hello@team"))
	first := pluginsOfCheckout(context.Background(), claude, dir, cache, t.TempDir())
	if len(first.Plugins) != 1 {
		t.Fatalf("the first fill loads %+v (failed %+v), want hello@team", first.Plugins, first.Failed)
	}
	if err := os.RemoveAll(first.Plugins[0].Dir); err != nil {
		t.Fatal(err)
	}

	out := pluginsOfCheckout(context.Background(), claude, dir, cache, t.TempDir())

	if len(out.Plugins) != 1 || !exists(out.Plugins[0].Dir) || len(out.Failed) != 0 {
		t.Errorf("after its folder is gone, the Run loads %+v (failed %+v), want hello@team in a folder again",
			out.Plugins, out.Failed)
	}
	installs := slices.DeleteFunc(fillCalls(t, cache), func(c string) bool { return c != "plugin install hello@team" })
	if len(installs) != 2 {
		t.Errorf("the fills installed hello@team %d times, want 2", len(installs))
	}
}

func TestABuiltinMarketplaceInstallsWithNoMarketplaceAdd(t *testing.T) {
	cache := t.TempDir()
	dir := checkoutWithSettings(t, `{"enabledPlugins": {"figma@anthropic-plugin-directory": true}}`)

	out := pluginsOfCheckout(context.Background(), fakeClaude(t, cacheClaude), dir, cache, t.TempDir())

	if got := loaded(out); !slices.Equal(got, []string{"figma@anthropic-plugin-directory"}) {
		t.Errorf("the Run loads %v (failed %+v), want figma@anthropic-plugin-directory", got, out.Failed)
	}
	want := []string{"plugin install figma@anthropic-plugin-directory", "plugin list --json"}
	if got := fillCalls(t, cache); !slices.Equal(got, want) {
		t.Errorf("the fill ran %q, want %q", got, want)
	}
}

func TestSettingsThatAreNotJSONFailAllThePluginsWithTheReason(t *testing.T) {
	dir := checkoutWithSettings(t, `{"enabledPlugins": {`)

	out := pluginsOfCheckout(context.Background(), fakeClaude(t, cacheClaude), dir, t.TempDir(), t.TempDir())

	if len(out.Plugins) != 0 || len(out.Failed) != 1 || out.Failed[0].Plugin != dispatcherapi.AllPlugins ||
		out.Failed[0].Reason != "read .claude/settings.json: unexpected end of JSON input" {
		t.Errorf("the output is %+v, want one failure of all the plugins with the JSON error", out)
	}
}

func TestTheAddArgumentOfEachMarketplaceSource(t *testing.T) {
	const dir = "/work/shop"
	for _, c := range []struct {
		name    string
		source  marketplaceSource
		want    string
		wantErr string
	}{
		{"claude-plugins-official, with no entry", implicitMarketplaces["claude-plugins-official"],
			"anthropics/claude-plugins-official", ""},
		{"the builtin Directory: no marketplace add", implicitMarketplaces["anthropic-plugin-directory"], "", ""},
		{"github", marketplaceSource{Source: "github", Repo: "team/mkt"}, "team/mkt", ""},
		{"github with a ref", marketplaceSource{Source: "github", Repo: "team/mkt", Ref: "v2"}, "team/mkt#v2", ""},
		{"git with a ref", marketplaceSource{Source: "git", URL: "https://git.example/mkt.git", Ref: "main"},
			"https://git.example/mkt.git#main", ""},
		{"url: a ref does not apply", marketplaceSource{Source: "url", URL: "https://x.example/m.json", Ref: "main"},
			"https://x.example/m.json", ""},
		{"a relative directory", marketplaceSource{Source: "directory", Path: "./mkt"}, "/work/shop/mkt", ""},
		{"an absolute directory", marketplaceSource{Source: "directory", Path: "/srv/mkt"}, "/srv/mkt", ""},
		{"a relative file", marketplaceSource{Source: "file", Path: "m/marketplace.json"},
			"/work/shop/m/marketplace.json", ""},
		{"a directory whose name starts with -", marketplaceSource{Source: "directory", Path: "-mkt"},
			"/work/shop/-mkt", ""},
		{"a github repo that is a flag", marketplaceSource{Source: "github", Repo: "--scope=user"}, "",
			"the github source of the marketplace has no usable repo, url or path"},
		{"a git url that is a flag", marketplaceSource{Source: "git", URL: "-x"}, "",
			"the git source of the marketplace has no usable repo, url or path"},
		{"a directory with no path", marketplaceSource{Source: "directory"}, "",
			"the directory source of the marketplace has no usable repo, url or path"},
		{"an unknown source", marketplaceSource{Source: "npm"}, "",
			`the wrapper adds no marketplace of the source "npm", only github, git, url, directory and file`},
	} {
		got, err := c.source.addArg(dir)
		var gotErr string
		if err != nil {
			gotErr = err.Error()
		}
		if got != c.want || gotErr != c.wantErr {
			t.Errorf("%s: addArg gives %q, %q; want %q, %q", c.name, got, gotErr, c.want, c.wantErr)
		}
	}
}

// testdata/claude-plugin-list.json is the output of claude plugin list
// --json of Claude Code 2.1.325, after the install of a plugin of a github
// marketplace and of a directory marketplace.
func TestTheFolderOfEachPluginOfTheRealClaudePluginList(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("testdata", "claude-plugin-list.json"))
	if err != nil {
		t.Fatal(err)
	}

	folders, err := parsePluginList(b)

	want := map[string]string{
		"frontend-design@claude-plugins-official": "/tmp/fill/plugins/cache/claude-plugins-official/frontend-design/1.1.1",
		"hello@local-mkt":                         "/work/repo/mkt/plugins/hello",
	}
	if err != nil || !maps.Equal(folders, want) {
		t.Errorf("the folders are %v (%v), want %v: the installPath of a github plugin, the readFromFolder of a "+
			"directory plugin", folders, err, want)
	}
}

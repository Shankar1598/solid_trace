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

func fakeClaude(t *testing.T, script string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "claude")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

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
	claude := fakeClaude(t, `case "$2" in list) echo '[]' ;; *) sleep 60 & echo $! >child.pid; wait ;; esac`)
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

const cacheClaude = `mkdir -p "$CLAUDE_CONFIG_DIR" && echo "$*" >>"$CLAUDE_CONFIG_DIR/calls"
case "$2" in
install) mkdir -p "$CLAUDE_CONFIG_DIR/p/$3" && echo "$3" >>"$CLAUDE_CONFIG_DIR/installed" ;;
list) printf '['; sort -u "$CLAUDE_CONFIG_DIR/installed" | sed 's|.*|{"id":"&","installPath":"'"$CLAUDE_CONFIG_DIR"'/p/&"}|' |
  paste -sd, -; echo ']' ;;
esac`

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

const listInstalledScript = `list) printf '['; sort -u "$CLAUDE_CONFIG_DIR/installed" |
  sed 's|.*|{"id":"&","installPath":"'"$CLAUDE_CONFIG_DIR"'/p/&"}|' | paste -sd, -; echo ']' ;;`

const fastAndHangingMarketplaces = `{"enabledPlugins": {"a@fast": true, "z@slow": true},
	"extraKnownMarketplaces": {
		"fast": {"source": {"source": "git", "url": "https://fast.example/m.git"}},
		"slow": {"source": {"source": "git", "url": "https://slow.example/m.git"}}}}`

const hangingMarketplaceClaude = `mkdir -p "$CLAUDE_CONFIG_DIR" && echo "$*" >>"$CLAUDE_CONFIG_DIR/calls"
case "$*" in
"plugin marketplace add https://slow.example/m.git") exec sleep 60 ;;
esac
case "$2" in
install) mkdir -p "$CLAUDE_CONFIG_DIR/p/$3" && echo "$3" >>"$CLAUDE_CONFIG_DIR/installed" ;;
` + listInstalledScript + `
esac`

func TestAMarketplaceThatHangsFailsOnlyItsPluginAndIsNotFilledAgainForAWhile(t *testing.T) {
	cache, claude := t.TempDir(), fakeClaude(t, hangingMarketplaceClaude)
	dir := checkoutWithSettings(t, fastAndHangingMarketplaces)
	var firstCalls []string
	for run, reason := range []string{"context deadline exceeded", "The wrapper installs it again from"} {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		out := pluginsOfCheckout(ctx, claude, dir, cache, t.TempDir())
		cancel()
		if got := loaded(out); !slices.Equal(got, []string{"a@fast"}) {
			t.Errorf("Run %d loads %v, want [a@fast]: it installed, and only z@slow hung", run+1, got)
		}
		if len(out.Failed) != 1 || out.Failed[0].Plugin != "z@slow" || !strings.Contains(out.Failed[0].Reason, reason) {
			t.Errorf("Run %d: failed is %+v, want z@slow with %q", run+1, out.Failed, reason)
		}
		if run == 0 {
			firstCalls = fillCalls(t, cache)
		}
	}
	if got := fillCalls(t, cache); !slices.Equal(got, firstCalls) {
		t.Errorf("the second Run filled again (%q after %q): a hanging marketplace adds its wait to each Execution",
			got, firstCalls)
	}
}

func TestAPluginWhoseInstallFailedInstallsAgainAfterTheRetryTime(t *testing.T) {
	cache := t.TempDir()
	claude := fakeClaude(t, `mkdir -p "$CLAUDE_CONFIG_DIR" && echo "$*" >>"$CLAUDE_CONFIG_DIR/calls"
case "$2" in
install) echo "Plugin not found" >&2; exit 1 ;;
list) echo '[]' ;;
esac`)
	dir := checkoutWithSettings(t, gitSettings(t, "gone@team"))
	installs := func() int {
		return len(slices.DeleteFunc(fillCalls(t, cache), func(c string) bool { return c != "plugin install gone@team" }))
	}
	for run := 1; run <= 2; run++ {
		if out := pluginsOfCheckout(context.Background(), claude, dir, cache, t.TempDir()); len(out.Failed) != 1 {
			t.Fatalf("Run %d: failed is %+v, want gone@team", run, out.Failed)
		}
	}
	if n := installs(); n != 1 {
		t.Errorf("two Runs in the retry time installed gone@team %d times, want 1", n)
	}
	entry := cacheEntry(t, cache)
	record := readPluginRecord(entry)
	record.Failed["gone@team"] = pluginFailure{At: time.Now().Add(-pluginRetryAfter), Reason: "an old failure"}
	b, _ := json.Marshal(record)
	if err := os.WriteFile(filepath.Join(entry, "plugins.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}

	pluginsOfCheckout(context.Background(), claude, dir, cache, t.TempDir())

	if n := installs(); n != 2 {
		t.Errorf("a Run after the retry time installed gone@team %d times in all, want 2", n)
	}
}

// staleCloneClaude keeps a marketplace as Claude Code 2.1.325 does: the first
// add copies the marketplace, a second add does not change the copy, and
// update copies it again.
const staleCloneClaude = `mkdir -p "$CLAUDE_CONFIG_DIR/plugins" && echo "$*" >>"$CLAUDE_CONFIG_DIR/calls"
known="$CLAUDE_CONFIG_DIR/plugins/known_marketplaces.json" clone="$CLAUDE_CONFIG_DIR/clone"
case "$2 $3" in
"marketplace add") [ -e "$known" ] || { echo '{"team": {}}' >"$known" && cp "$MARKETPLACE" "$clone"; } ;;
"marketplace update") cp "$MARKETPLACE" "$clone" ;;
esac
case "$2" in
install) grep -qx "${3%@*}" "$clone" || { echo "Plugin ${3%@*} not found in marketplace team" >&2; exit 1; }
  mkdir -p "$CLAUDE_CONFIG_DIR/p/$3" && echo "$3" >>"$CLAUDE_CONFIG_DIR/installed" ;;
` + listInstalledScript + `
esac`

func TestAPluginThatTheMarketplaceAddedLaterInstallsFromTheCache(t *testing.T) {
	cache, claude := t.TempDir(), fakeClaude(t, staleCloneClaude)
	marketplace := filepath.Join(t.TempDir(), "plugins")
	t.Setenv("MARKETPLACE", marketplace)
	if err := os.WriteFile(marketplace, []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if out := pluginsOfCheckout(context.Background(), claude, checkoutWithSettings(t, gitSettings(t, "one@team")), cache,
		t.TempDir()); !slices.Equal(loaded(out), []string{"one@team"}) {
		t.Fatalf("the first fill loads %v (failed %+v), want one@team", loaded(out), out.Failed)
	}
	if err := os.WriteFile(marketplace, []byte("one\ntwo\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	out := pluginsOfCheckout(context.Background(), claude, checkoutWithSettings(t, gitSettings(t, "one@team", "two@team")),
		cache, t.TempDir())

	if got := loaded(out); !slices.Equal(got, []string{"one@team", "two@team"}) {
		t.Errorf("after the marketplace added two, the Run loads %v (failed %+v), want one@team and two@team", got,
			out.Failed)
	}
}

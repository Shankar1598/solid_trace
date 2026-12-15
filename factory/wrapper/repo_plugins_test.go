package wrapper_test

import (
	"bytes"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
	"github.com/solidtrace/factory/internal/factorytest"
	"github.com/solidtrace/factory/internal/fakeharness"
	"github.com/solidtrace/factory/wrapper"
)

func pluginSettings(t *testing.T, dir string, enabled map[string]bool) string {
	t.Helper()
	b, err := json.Marshal(map[string]any{"enabledPlugins": enabled, "extraKnownMarketplaces": map[string]any{
		"team-mkt": map[string]any{"source": map[string]string{"source": "directory", "path": dir}}}})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func teamMarketplace(t *testing.T, env *factorytest.Env) string {
	t.Helper()
	dir := env.Runner.SharedDir("team-mkt")
	if err := fakeharness.WriteMarketplace(dir, "team-mkt", "PLUGIN-OK", "hello", "other", "off"); err != nil {
		t.Fatal(err)
	}
	return dir
}

func runWithArgs(t *testing.T, env *factorytest.Env, ana *factorytest.Person) ([]string, []map[string]any) {
	t.Helper()
	args := filepath.Join(t.TempDir(), "args")
	env.Runner.Agent(takeTask, shell(`tr '\0' '\n' </proc/$PPID/cmdline >`+args),
		reportStep("--outcome", "done", "--summary", "Done"), reply, result, waitForEnd)
	id := start(t, env, ana, "Fix the cart")
	waitFor(t, env, ana, id, dispatcherapi.StateDone)
	b, err := os.ReadFile(args)
	if err != nil {
		t.Fatalf("the agent kept no arguments of the harness: %v", err)
	}
	return strings.Split(strings.TrimSpace(string(b)), "\n"), endedEvents(t, env, id)
}

func pluginDirs(args []string) []string {
	var dirs []string
	for i, a := range args {
		if a == "--plugin-dir" && i+1 < len(args) {
			dirs = append(dirs, args[i+1])
		}
	}
	return dirs
}

func cachePluginCalls(t *testing.T, env *factorytest.Env) []string {
	t.Helper()
	files, _ := filepath.Glob(filepath.Join(env.Runner.Cache(), "claude-plugins", "*", "config", "plugins",
		fakeharness.PluginCalls))
	var calls []string
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		calls = append(calls, strings.Split(strings.TrimSpace(string(b)), "\n")...)
	}
	return calls
}

func TestATaskRunLoadsTheEnabledPluginsOfItsRepositoryAndASecondRunUsesTheCache(t *testing.T) {
	env, ana := newEnv(t)
	mkt := teamMarketplace(t, env)
	env.Forge.Push("example/shop", "main", map[string]string{".claude/settings.json": pluginSettings(t, mkt,
		map[string]bool{"hello@team-mkt": true, "other@team-mkt": true, "off@team-mkt": false,
			"solidtrace@solidtrace": true})}, "Enable the plugins")

	args, events := runWithArgs(t, env, ana)
	image := filepath.Join(env.Runner.PluginMarketplace(), "cli", "plugin")
	want := []string{filepath.Join(mkt, "plugins", "hello"), filepath.Join(mkt, "plugins", "other"), image}
	if got := pluginDirs(args); !slices.Equal(got, want) {
		t.Errorf("the harness got --plugin-dir %v, want %v (one for each enabled plugin, and the image's solidtrace)",
			got, want)
	}
	checkFields(t, eventOf(t, events, "plugins"), map[string]any{
		"plugins.loaded": "hello@team-mkt, other@team-mkt, solidtrace@solidtrace", "plugins.failed": nil})
	fill := []string{"marketplace add " + mkt, "install hello@team-mkt", "install other@team-mkt", "list --json"}
	if got := cachePluginCalls(t, env); !slices.Equal(got, fill) {
		t.Errorf("the fill ran claude plugin %q, want %q", got, fill)
	}

	args, _ = runWithArgs(t, env, ana)
	if got := pluginDirs(args); !slices.Equal(got, want) {
		t.Errorf("the second harness got --plugin-dir %v, want %v", got, want)
	}
	if got := cachePluginCalls(t, env); !slices.Equal(got, fill) {
		t.Errorf("after a second Run, the fills ran claude plugin %q, want only the first fill %q", got, fill)
	}
}

func TestAPluginThatFailsDoesNotFailTheRunAndItsEventSaysWhy(t *testing.T) {
	env, ana := newEnv(t)
	mkt := teamMarketplace(t, env)
	env.Forge.Push("example/shop", "main", map[string]string{".claude/settings.json": pluginSettings(t, mkt,
		map[string]bool{"hello@team-mkt": true, "nope@team-mkt": true, "x@unknown-mkt": true, "bad": true})},
		"Enable the plugins")

	args, events := runWithArgs(t, env, ana)
	if got, want := pluginDirs(args), []string{filepath.Join(mkt, "plugins", "hello")}; !slices.Equal(got, want) {
		t.Errorf("the harness got --plugin-dir %v, want only %v", got, want)
	}
	ev := eventOf(t, events, "plugins")
	checkFields(t, ev, map[string]any{"plugins.loaded": "hello@team-mkt"})
	failed, _ := ev["plugins.failed"].(string)
	for _, want := range []string{
		"bad: it is not a plugin id of the form name@marketplace",
		`nope@team-mkt: claude plugin install nope@team-mkt: exit status 1: Error: Plugin "nope" not found in marketplace "team-mkt"`,
		"x@unknown-mkt: the marketplace unknown-mkt is not in extraKnownMarketplaces",
	} {
		if !strings.Contains(failed, want) {
			t.Errorf("plugins.failed is %q, want it to have %q", failed, want)
		}
	}
}

func TestARunWithNoEnabledPluginsGetsNoPluginDirAndNoPluginsEvent(t *testing.T) {
	env, ana := newEnv(t)
	args, events := runWithArgs(t, env, ana)
	if got := pluginDirs(args); len(got) != 0 {
		t.Errorf("the harness got --plugin-dir %v, want none", got)
	}
	if slices.Contains(kinds(events), "plugins") {
		t.Errorf("a Run with no .claude/settings.json has a plugins event: %v", kinds(events))
	}
}

func TestExecutionsThatMissTheCacheAtOneTimeFillItOneTime(t *testing.T) {
	env, _ := newEnv(t)
	mkt := teamMarketplace(t, env)
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	settings := pluginSettings(t, mkt, map[string]bool{"hello@team-mkt": true, "other@team-mkt": true})
	if err := os.WriteFile(filepath.Join(dir, ".claude", "settings.json"), []byte(settings), 0o644); err != nil {
		t.Fatal(err)
	}
	cache := t.TempDir()
	const fills = 4
	outs := make([]bytes.Buffer, fills)
	var wg sync.WaitGroup
	for i := range fills {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var stderr bytes.Buffer
			if code := wrapper.RepoPlugins([]string{env.Runner.Harness(), dir, cache, env.Runner.PluginMarketplace()},
				&outs[i], &stderr); code != 0 {
				t.Errorf("repo-plugins exit %d: %s", code, stderr.String())
			}
		}()
	}
	wg.Wait()
	for i := range outs {
		var got struct {
			Plugins []struct{ ID string }
			Failed  []dispatcherapi.PluginFailure
		}
		if err := json.Unmarshal(outs[i].Bytes(), &got); err != nil || len(got.Plugins) != 2 || len(got.Failed) != 0 {
			t.Errorf("Execution %d got %s (%v), want the two plugins", i, outs[i].String(), err)
		}
	}
	files, _ := filepath.Glob(filepath.Join(cache, "claude-plugins", "*", "config", "plugins", fakeharness.PluginCalls))
	if len(files) != 1 {
		t.Fatalf("the cache has %d entries, want 1: %v", len(files), files)
	}
	b, _ := os.ReadFile(files[0])
	if n := strings.Count(string(b), "install "); n != 2 {
		t.Errorf("%d Executions at one time ran %d installs, want 2 (one fill):\n%s", fills, n, b)
	}
}

func TestTheFillOfThePluginCacheHasTheRunsAccountToken(t *testing.T) {
	env, ana := newEnv(t)
	mkt := teamMarketplace(t, env)
	env.Forge.Push("example/shop", "main", map[string]string{".claude/settings.json": pluginSettings(t, mkt,
		map[string]bool{"hello@team-mkt": true})}, "Enable the plugin")

	runWithArgs(t, env, ana)

	files, _ := filepath.Glob(filepath.Join(env.Runner.Cache(), "claude-plugins", "*", "config", "plugins",
		fakeharness.PluginTokens))
	if len(files) != 1 {
		t.Fatalf("the cache has the token records %v, want one", files)
	}
	b, _ := os.ReadFile(files[0])
	if got, want := strings.Fields(string(b)), []string{"set", "set", "set"}; !slices.Equal(got, want) {
		t.Errorf("the account token in the fill's claude plugin commands is %q, want %q (add, install, list)", got, want)
	}
}

func TestAFailureOfAllThePluginsGivesAPluginsEventWithOnlyItsReason(t *testing.T) {
	env, ana := newEnv(t)
	env.Forge.Push("example/shop", "main", map[string]string{".claude/settings.json": `{"enabledPlugins": {`},
		"Settings that are not JSON")

	args, events := runWithArgs(t, env, ana)
	if got := pluginDirs(args); len(got) != 0 {
		t.Errorf("the harness got --plugin-dir %v, want none", got)
	}
	checkFields(t, eventOf(t, events, "plugins"), map[string]any{"plugins.loaded": "",
		"plugins.failed": "read .claude/settings.json: unexpected end of JSON input"})

	env.Runner.FailRepoPlugins()
	args, events = runWithArgs(t, env, ana)
	if got := pluginDirs(args); len(got) != 0 {
		t.Errorf("with a repo-plugins command that fails, the harness got --plugin-dir %v, want none", got)
	}
	ev := eventOf(t, events, "plugins")
	failed, _ := ev["plugins.failed"].(string)
	if !strings.HasPrefix(failed, "find the repository's plugins: ") ||
		!strings.HasSuffix(failed, "exit status 1: the test makes repo-plugins fail") {
		t.Errorf("plugins.failed is %q, want the reason of the repo-plugins command", failed)
	}
	executions := env.Runner.Dispatched()
	output := env.Runner.Fake.Output(executions[len(executions)-1])
	if !strings.Contains(output, "wrapper: warning: no plugin of the repository loads: find the repository's plugins: ") {
		t.Errorf("the wrapper's log has no warning that no plugin loads:\n%s", output)
	}
}

func TestATakeOversClaudeGetsThePluginDirsOfTheRepository(t *testing.T) {
	env, ana := newEnv(t)
	mkt := teamMarketplace(t, env)
	env.Forge.Push("example/shop", "main", map[string]string{".claude/settings.json": pluginSettings(t, mkt,
		map[string]bool{"hello@team-mkt": true})}, "Enable the plugin")
	id := inToolCallRun(t, env, ana)

	takeOverCLI(t, env, ana, id)
	_, terminal := takeOverTerminal(t, env, ana, id)

	plugins, _ := screenInit(t, env.Runner.TakeOver.Screen(terminal))["plugins"].([]any)
	want := map[string]any{"name": "hello", "path": filepath.Join(mkt, "plugins", "hello"), "source": "hello@inline"}
	if len(plugins) != 1 || !maps.Equal(plugins[0].(map[string]any), want) {
		t.Errorf("the take-over's claude has the plugins %v, want only %v", plugins, want)
	}
	leave(t, env, terminal)
	waitFor(t, env, ana, id, dispatcherapi.StateWaitingOnPerson)
}

func TestAPluginOfAGitMarketplaceLoadsFromItsCopyInTheCache(t *testing.T) {
	env, ana := newEnv(t)
	mkt := teamMarketplace(t, env)
	b, _ := json.Marshal(map[string]any{"enabledPlugins": map[string]bool{"hello@team-mkt": true},
		"extraKnownMarketplaces": map[string]any{"team-mkt": map[string]any{
			"source": map[string]string{"source": "git", "url": "file://" + mkt, "ref": "main"}}}})
	env.Forge.Push("example/shop", "main", map[string]string{".claude/settings.json": string(b)}, "Enable the plugin")

	args, events := runWithArgs(t, env, ana)

	dirs := pluginDirs(args)
	if len(dirs) != 1 || !strings.HasPrefix(dirs[0], filepath.Join(env.Runner.Cache(), "claude-plugins")+"/") ||
		!strings.HasSuffix(dirs[0], "/plugins/cache/team-mkt/hello/1.0.0") {
		t.Fatalf("the harness got --plugin-dir %v, want the copy of hello in the plugin cache", dirs)
	}
	if _, err := os.Stat(filepath.Join(dirs[0], "skills", "greet", "SKILL.md")); err != nil {
		t.Errorf("the copy in the cache has no skill: %v", err)
	}
	checkFields(t, eventOf(t, events, "plugins"), map[string]any{"plugins.loaded": "hello@team-mkt", "plugins.failed": nil})
	fill := []string{"marketplace add file://" + mkt + "#main", "install hello@team-mkt", "list --json"}
	if got := cachePluginCalls(t, env); !slices.Equal(got, fill) {
		t.Errorf("the fill ran claude plugin %q, want %q", got, fill)
	}
}

func TestTheAgentGetsThePluginDirsOfItsHarnessSoThatASkillFindsAnotherPlugin(t *testing.T) {
	env, ana := newEnv(t)
	mkt := teamMarketplace(t, env)
	env.Forge.Push("example/shop", "main", map[string]string{".claude/settings.json": pluginSettings(t, mkt,
		map[string]bool{"hello@team-mkt": true, "solidtrace@solidtrace": true})}, "Enable the plugins")
	dirs := filepath.Join(t.TempDir(), "dirs")
	env.Runner.Agent(takeTask, shell(`printf %s "$`+wrapper.EnvPluginDirs+`" >`+dirs), reportStep("--outcome", "done",
		"--summary", "Done"), reply, result, waitForEnd)
	waitFor(t, env, ana, start(t, env, ana, "Fix the cart"), dispatcherapi.StateDone)
	b, err := os.ReadFile(dirs)
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(mkt, "plugins", "hello") + ":" + filepath.Join(env.Runner.PluginMarketplace(), "cli", "plugin")
	if string(b) != want {
		t.Errorf("the agent got %s=%q, want the --plugin-dir folders %q", wrapper.EnvPluginDirs, b, want)
	}
}

func TestATakeOverHarnessAlsoGetsThePluginDirs(t *testing.T) {
	env, ana := newEnv(t)
	mkt := teamMarketplace(t, env)
	env.Forge.Push("example/shop", "main", map[string]string{".claude/settings.json": pluginSettings(t, mkt,
		map[string]bool{"hello@team-mkt": true})}, "Enable the plugins")
	got := ana.CLI("start", "--dispatcher", env.URL(), "--project", "shop", "--interactive", "Fix the cart total")
	if m := startedInATerminalLine.FindStringSubmatch(got.Stdout); got.Code != 0 || m == nil {
		t.Fatalf("solidtrace start --interactive: exit %d\n%s%s", got.Code, got.Stdout, got.Stderr)
	}
	terminal, err := env.Runner.TakeOver.WaitForTerminal(1, 30*time.Second)
	if err == nil {
		_, err = env.Runner.TakeOver.WaitForScreen(terminal, "Done.", 30*time.Second)
	}
	if err != nil {
		t.Fatalf("the agent did not answer the prompt: %v", err)
	}
	typeLine(t, env, terminal, "!echo dirs=$"+wrapper.EnvPluginDirs+".", "dirs="+filepath.Join(mkt, "plugins", "hello")+".")
	leave(t, env, terminal)
}

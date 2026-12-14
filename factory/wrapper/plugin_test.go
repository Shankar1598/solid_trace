package wrapper_test

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/solidtrace/cli/dispatcherapi"
	"github.com/solidtrace/factory/internal/factorytest"
	"github.com/solidtrace/factory/internal/fakeharness"
)

// pluginCalls types a line that shows the claude plugin commands of the
// starts so far, and the plugin's recorded version.
func pluginCalls(t *testing.T, env *factorytest.Env, terminal, done string) string {
	t.Helper()
	screen := typeLine(t, env, terminal, `cat "$HOME/.claude/plugins/`+fakeharness.PluginCalls+`" `+
		`"$HOME/.claude/plugins/installed_plugins.json"; echo; echo `+done+`-$((1+1))`, done+"-2")
	start := strings.LastIndex(screen, "marketplace add")
	end := strings.LastIndex(screen, done+"-2")
	if start < 0 || end < start {
		t.Fatalf("no claude plugin command on the screen:\n%s", screen)
	}
	return screen[start:end]
}

func TestADevEnvironmentInstallsTheImagesPluginOneTimeAndAgainForANewVersion(t *testing.T) {
	env, ana := dataDiskEnv(t, "")
	add := "marketplace add " + env.Runner.PluginMarketplace() + "\n"
	first, terminal := startEnvironment(t, env, ana)
	if got := pluginCalls(t, env, terminal, "first"); !strings.HasPrefix(got, add+"install solidtrace@solidtrace\n{") ||
		!strings.Contains(got, `"version":"`+factorytest.PluginVersion+`"`) {
		t.Errorf("the first start's plugin commands and record are %q, want an install of %s", got,
			factorytest.PluginVersion)
	}
	disk := stopAndFreeDisk(t, env, ana, first)

	second, terminal := startNthEnvironment(t, env, ana, 2)
	expectDisk(t, ana, second, disk, true)
	if got := pluginCalls(t, env, terminal, "second"); !strings.HasPrefix(got, add+"install solidtrace@solidtrace\n{") {
		t.Errorf("the plugin commands after the second start are %q, want only the first start's install", got)
	}
	disk = stopAndFreeDisk(t, env, ana, second)

	if err := fakeharness.WritePluginMarketplace(env.Runner.PluginMarketplace(), "0.0.1-test"); err != nil {
		t.Fatal(err)
	}
	third, terminal := startNthEnvironment(t, env, ana, 3)
	expectDisk(t, ana, third, disk, true)
	if got := pluginCalls(t, env, terminal, "third"); !strings.HasPrefix(got, add+"update solidtrace@solidtrace\n{") ||
		!strings.Contains(got, `"version":"0.0.1-test"`) {
		t.Errorf("the plugin commands and record after a new image version are %q, want an update to 0.0.1-test", got)
	}
}

func TestADevEnvironmentWhoseImageHasNoPluginGivesTheShellWithANote(t *testing.T) {
	env, ana := dataDiskEnv(t, "")
	if err := os.RemoveAll(env.Runner.PluginMarketplace()); err != nil {
		t.Fatal(err)
	}
	id, terminal := startEnvironment(t, env, ana)
	note := regexp.MustCompile(`(?m)^SolidTrace: the wrapper could not install the solidtrace plugin for claude \(.*` +
		`the image has no plugin version in .*\)\. To install it: claude plugin marketplace add \S+ && ` +
		`claude plugin install solidtrace@solidtrace$`)
	if got := shellNote(t, env, terminal); !note.MatchString(got) {
		t.Errorf("the shell's note is %q, want the note of the plugin that the wrapper could not install", got)
	}
	typeLine(t, env, terminal, `echo read-$((1+2))`, "read-3")
	if run := getRun(t, ana, id); run.State != dispatcherapi.StateTakenOver {
		t.Errorf("the dev environment is %s (%q), want the shell", run.State, run.Reason)
	}
}

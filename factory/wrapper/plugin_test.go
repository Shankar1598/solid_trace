package wrapper_test

import (
	"os"
	"path/filepath"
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

// pluginNote is the shell's note of a plugin that the wrapper could not
// install, with the error and the command that the note gives.
func pluginNote(cause, step string) *regexp.Regexp {
	return regexp.MustCompile(`(?m)^SolidTrace: the wrapper could not install the solidtrace plugin for claude \(.*` + cause +
		`.*\)\. To ` + step + ` it: claude plugin marketplace add \S+ && claude plugin ` + step +
		` solidtrace@solidtrace$`)
}

func TestADevEnvironmentWhosePluginInstallFailsGivesTheShellWithANote(t *testing.T) {
	for _, tc := range []struct {
		name, cause string
		image       func(marketplace string) error
	}{
		{"no plugin in the image", "the image has no plugin version in ", os.RemoveAll},
		{"a claude plugin command fails", "claude plugin marketplace add .*the test makes marketplace add .* fail",
			func(marketplace string) error {
				return os.WriteFile(filepath.Join(marketplace, fakeharness.PluginAddFails), nil, 0o644)
			}},
		{"a claude plugin install that records nothing", `claude plugin install recorded solidtrace@solidtrace at ` +
			`version "", want "` + regexp.QuoteMeta(factorytest.PluginVersion) + `"`,
			func(marketplace string) error {
				return os.WriteFile(filepath.Join(marketplace, fakeharness.PluginRecordsNothing), nil, 0o644)
			}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env, ana := environmentEnv(t, "")
			if err := tc.image(env.Runner.PluginMarketplace()); err != nil {
				t.Fatal(err)
			}
			id, terminal := startEnvironment(t, env, ana)
			if got := shellNote(t, env, terminal); !pluginNote(tc.cause, "install").MatchString(got) {
				t.Errorf("the shell's note is %q, want the note of the plugin that the wrapper could not install", got)
			}
			typeLine(t, env, terminal, `echo read-$((1+2))`, "read-3")
			if run := getRun(t, ana, id); run.State != dispatcherapi.StateTakenOver {
				t.Errorf("the dev environment is %s (%q), want the shell", run.State, run.Reason)
			}
		})
	}
}

func TestADevEnvironmentWhosePluginUpdateFailsGivesTheUpdateCommand(t *testing.T) {
	env, ana := dataDiskEnv(t, "")
	first, _ := startEnvironment(t, env, ana)
	disk := stopAndFreeDisk(t, env, ana, first)

	marketplace := env.Runner.PluginMarketplace()
	if err := fakeharness.WritePluginMarketplace(marketplace, "0.0.1-test"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(marketplace, fakeharness.PluginAddFails), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	second, terminal := startNthEnvironment(t, env, ana, 2)
	expectDisk(t, ana, second, disk, true)
	if got := shellNote(t, env, terminal); !pluginNote("the test makes marketplace add", "update").MatchString(got) {
		t.Errorf("the shell's note is %q, want the note with the update of the plugin of %s", got,
			factorytest.PluginVersion)
	}
}

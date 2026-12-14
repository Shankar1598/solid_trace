package fakeharness

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/solidtrace/factory/wrapper"
)

// PluginCalls is the file in CLAUDE_CONFIG_DIR/plugins where the fake
// adds one line for each claude plugin command, with its arguments.
const PluginCalls = "fake-plugin-calls"

// PluginTokens is the file in CLAUDE_CONFIG_DIR/plugins where the fake adds
// one line for each claude plugin command: "set" when the command has the
// account token (CLAUDE_CODE_OAUTH_TOKEN), else "unset". It never keeps
// the token.
const PluginTokens = "fake-plugin-tokens"

// PluginAddFails and PluginRecordsNothing are files that a test puts in a
// marketplace folder. With PluginAddFails, marketplace add of the folder
// fails. With PluginRecordsNothing, install and update of a plugin of the
// folder exit 0 and record nothing.
const (
	PluginAddFails       = "fake-add-fails"
	PluginRecordsNothing = "fake-records-nothing"
)

// WritePluginMarketplace makes a marketplace folder, as factory/image/build
// lays it out, with the solidtrace plugin at version.
func WritePluginMarketplace(dir, version string) error {
	if err := os.MkdirAll(filepath.Join(dir, filepath.Dir(wrapper.PluginManifest)), 0o755); err != nil {
		return err
	}
	b, _ := json.Marshal(map[string]string{"name": "solidtrace", "version": version})
	return os.WriteFile(filepath.Join(dir, wrapper.PluginManifest), b, 0o644)
}

// plugin does the claude plugin commands of the wrapper's plugin install,
// in CLAUDE_CONFIG_DIR/plugins: marketplace add DIR, and install or update
// of a plugin, which records the version of DIR's plugin.
func plugin(args []string, stdout, stderr io.Writer, getenv func(string) string) int {
	token := "unset"
	if getenv(wrapper.EnvAccountToken) != "" {
		token = "set"
	}
	if err := pluginCommand(args, filepath.Join(getenv("CLAUDE_CONFIG_DIR"), "plugins"), token, stdout); err != nil {
		fmt.Fprintln(stderr, "Error:", err)
		return 1
	}
	return 0
}

func pluginCommand(args []string, dir, token string, stdout io.Writer) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if err := appendLine(filepath.Join(dir, PluginCalls), strings.Join(args, " ")); err != nil {
		return err
	}
	if err := appendLine(filepath.Join(dir, PluginTokens), token); err != nil {
		return err
	}
	marketplace := filepath.Join(dir, "fake-marketplace")
	switch {
	case len(args) == 3 && args[0] == "marketplace" && args[1] == "add":
		// A file:// URL is a git marketplace whose clone is that folder.
		folder, git := strings.CutPrefix(args[2], "file://")
		if git {
			folder, _, _ = strings.Cut(folder, "#")
		}
		if exists(filepath.Join(folder, PluginAddFails)) {
			return fmt.Errorf("the test makes marketplace add of %s fail", args[2])
		}
		if exists(filepath.Join(folder, marketplaceFile)) {
			return addMarketplace(dir, folder, git)
		}
		return os.WriteFile(marketplace, []byte(args[2]), 0o644)
	case len(args) == 2 && args[0] == "install" && strings.Contains(args[1], "@") && args[1] != "solidtrace@solidtrace":
		return installPlugin(dir, args[1])
	case len(args) == 2 && args[0] == "list" && args[1] == "--json":
		return listPlugins(dir, stdout)
	case len(args) == 2 && (args[0] == "install" || args[0] == "update"):
		from, err := os.ReadFile(marketplace)
		if err != nil || exists(filepath.Join(string(from), PluginRecordsNothing)) {
			return err
		}
		var manifest struct {
			Version string `json:"version"`
		}
		b, err := os.ReadFile(filepath.Join(string(from), wrapper.PluginManifest))
		if err == nil {
			err = json.Unmarshal(b, &manifest)
		}
		if err != nil {
			return err
		}
		b, _ = json.Marshal(map[string]any{"version": 2, "plugins": map[string]any{
			args[1]: []map[string]string{{"scope": "user", "version": manifest.Version}}}})
		return os.WriteFile(filepath.Join(dir, "installed_plugins.json"), b, 0o644)
	}
	return fmt.Errorf("the fake has no claude plugin %s", strings.Join(args, " "))
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func appendLine(path, line string) error {
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(f, line)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

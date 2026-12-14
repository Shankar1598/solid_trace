package fakeharness

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// PluginCalls is the file in CLAUDE_CONFIG_DIR/plugins where the fake
// adds one line for each claude plugin command, with its arguments.
const PluginCalls = "fake-plugin-calls"

const pluginManifest = "cli/plugin/.claude-plugin/plugin.json"

// WritePluginMarketplace makes a marketplace folder, as factory/image/build
// lays it out, with the solidtrace plugin at version.
func WritePluginMarketplace(dir, version string) error {
	if err := os.MkdirAll(filepath.Join(dir, filepath.Dir(pluginManifest)), 0o755); err != nil {
		return err
	}
	b, _ := json.Marshal(map[string]string{"name": "solidtrace", "version": version})
	return os.WriteFile(filepath.Join(dir, pluginManifest), b, 0o644)
}

// plugin does the claude plugin commands of the wrapper's plugin install,
// in CLAUDE_CONFIG_DIR/plugins: marketplace add DIR, and install or update
// of a plugin, which records the version of DIR's plugin.
func plugin(args []string, stderr io.Writer, getenv func(string) string) int {
	dir := filepath.Join(getenv("CLAUDE_CONFIG_DIR"), "plugins")
	err := os.MkdirAll(dir, 0o755)
	if err == nil {
		err = appendLine(filepath.Join(dir, PluginCalls), strings.Join(args, " "))
	}
	marketplace := filepath.Join(dir, "fake-marketplace")
	switch {
	case err != nil:
	case len(args) == 3 && args[0] == "marketplace" && args[1] == "add":
		err = os.WriteFile(marketplace, []byte(args[2]), 0o644)
	case len(args) == 2 && (args[0] == "install" || args[0] == "update"):
		var from []byte
		var manifest struct {
			Version string `json:"version"`
		}
		if from, err = os.ReadFile(marketplace); err == nil {
			var b []byte
			if b, err = os.ReadFile(filepath.Join(string(from), pluginManifest)); err == nil {
				err = json.Unmarshal(b, &manifest)
			}
		}
		if err == nil {
			b, _ := json.Marshal(map[string]any{"version": 2, "plugins": map[string]any{
				args[1]: []map[string]string{{"scope": "user", "version": manifest.Version}}}})
			err = os.WriteFile(filepath.Join(dir, "installed_plugins.json"), b, 0o644)
		}
	default:
		err = fmt.Errorf("the fake has no claude plugin %s", strings.Join(args, " "))
	}
	if err != nil {
		fmt.Fprintln(stderr, "Error:", err)
		return 1
	}
	return 0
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

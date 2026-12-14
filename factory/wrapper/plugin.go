package wrapper

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const InstallPluginCommand = "install-plugin"

const pluginID = "solidtrace@solidtrace"

const PluginManifest = "cli/plugin/.claude-plugin/plugin.json"

const defaultPluginMarketplace = "/opt/solidtrace/marketplace"

const pluginWait = time.Minute

func (e *execution) installPlugin(ctx context.Context, environ []string) {
	ctx, cancel := context.WithTimeout(ctx, pluginWait)
	defer cancel()
	program, err := ownProgram()
	if err == nil {
		err = e.runAsRunUser(ctx, environ, program, InstallPluginCommand, e.cfg.harness, e.cfg.pluginMarketplace,
			e.cfg.claudeConfig)
	}
	if err != nil {
		fmt.Fprintf(e.log, "wrapper: warning: install the solidtrace plugin: %v\n", err)
		step := "install"
		if _, installed := installedPluginVersion(e.cfg.claudeConfig); installed {
			step = "update"
		}
		e.addShellNote("the wrapper could not install the solidtrace plugin for claude (" + err.Error() + "). " +
			"To " + step + " it: claude plugin marketplace add " + e.cfg.pluginMarketplace + " && claude plugin " +
			step + " " + pluginID)
	}
}

func InstallPlugin(args []string, stderr io.Writer) int {
	if len(args) != 3 {
		fmt.Fprintln(stderr, "wrapper install-plugin: give CLAUDE MARKETPLACE CONFIG")
		return 2
	}
	if err := installOrUpdatePlugin(args[0], args[1], args[2]); err != nil {
		fmt.Fprintln(stderr, "wrapper install-plugin:", err)
		return 1
	}
	return 0
}

func installOrUpdatePlugin(claude, marketplace, config string) error {
	var manifest struct {
		Version string `json:"version"`
	}
	b, err := os.ReadFile(filepath.Join(marketplace, PluginManifest))
	if err == nil {
		err = json.Unmarshal(b, &manifest)
	}
	if err != nil || manifest.Version == "" {
		return fmt.Errorf("the image has no plugin version in %s: %v", filepath.Join(marketplace, PluginManifest), err)
	}
	have, installed := installedPluginVersion(config)
	if installed && have == manifest.Version {
		return nil
	}
	step := "install"
	if installed {
		step = "update"
	}
	for _, args := range [][]string{{"plugin", "marketplace", "add", marketplace}, {"plugin", step, pluginID}} {
		cmd := exec.Command(claude, args...)
		cmd.Env = append(os.Environ(), "CLAUDE_CONFIG_DIR="+config)
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("claude %s: %v: %s", strings.Join(args, " "), err, lastLines(string(out), 3))
		}
	}
	if have, _ := installedPluginVersion(config); have != manifest.Version {
		return fmt.Errorf("claude plugin %s recorded %s at version %q, want %q", step, pluginID, have, manifest.Version)
	}
	return nil
}

func installedPluginVersion(config string) (string, bool) {
	var installed struct {
		Plugins map[string][]struct {
			Scope   string `json:"scope"`
			Version string `json:"version"`
		} `json:"plugins"`
	}
	b, err := os.ReadFile(filepath.Join(config, "plugins", "installed_plugins.json"))
	if err != nil || json.Unmarshal(b, &installed) != nil {
		return "", false
	}
	for _, p := range installed.Plugins[pluginID] {
		if p.Scope == "user" {
			return p.Version, true
		}
	}
	return "", false
}

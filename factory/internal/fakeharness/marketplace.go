package fakeharness

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// marketplaceFile is the file of a marketplace folder, as Claude Code
// reads it: its name and its plugins, each with a source folder in it.
const marketplaceFile = ".claude-plugin/marketplace.json"

// The fake keeps its marketplaces and plugins in these files of
// CLAUDE_CONFIG_DIR/plugins, not in Claude Code's own files.
const (
	fakeMarketplaces = "fake-marketplaces.json"
	fakeInstalled    = "fake-installed.json"
)

// listedPlugin is a plugin as claude plugin list --json gives it. Only a
// plugin of a directory marketplace has readFromFolder.
type listedPlugin struct {
	ID             string `json:"id"`
	Version        string `json:"version"`
	InstallPath    string `json:"installPath"`
	ReadFromFolder string `json:"readFromFolder,omitempty"`
}

// knownMarketplace is a marketplace that the fake added: its folder, and
// whether it is a git marketplace (a clone of the folder) or the folder
// itself.
type knownMarketplace struct {
	Folder string `json:"folder"`
	Git    bool   `json:"git"`
}

func readJSON(path string, v any) error {
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err == nil {
		err = json.Unmarshal(b, v)
	}
	return err
}

func writeJSON(path string, v any) error {
	b, _ := json.Marshal(v)
	return os.WriteFile(path, b, 0o644)
}

// WriteMarketplace makes a marketplace folder named name with one plugin
// of each name in plugins. Each plugin has the skill greet, whose
// SKILL.md says the plugin's name and the word in word.
func WriteMarketplace(dir, name, word string, plugins ...string) error {
	var entries []map[string]string
	for _, p := range plugins {
		folder := filepath.Join(dir, "plugins", p)
		if err := os.MkdirAll(filepath.Join(folder, "skills", "greet"), 0o755); err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Join(folder, ".claude-plugin"), 0o755); err != nil {
			return err
		}
		if err := writeJSON(filepath.Join(folder, ".claude-plugin", "plugin.json"),
			map[string]string{"name": p, "version": "1.0.0"}); err != nil {
			return err
		}
		skill := "---\nname: greet\ndescription: Greet with a word.\n---\nSay " + p + " " + word + ".\n"
		if err := os.WriteFile(filepath.Join(folder, "skills", "greet", "SKILL.md"), []byte(skill), 0o644); err != nil {
			return err
		}
		entries = append(entries, map[string]string{"name": p, "source": "./plugins/" + p})
	}
	if err := os.MkdirAll(filepath.Join(dir, ".claude-plugin"), 0o755); err != nil {
		return err
	}
	return writeJSON(filepath.Join(dir, marketplaceFile), map[string]any{"name": name, "plugins": entries})
}

func addMarketplace(dir, source string, git bool) error {
	source, err := filepath.Abs(source)
	if err != nil {
		return err
	}
	var m struct {
		Name string `json:"name"`
	}
	if err := readJSON(filepath.Join(source, marketplaceFile), &m); err != nil || m.Name == "" {
		return fmt.Errorf("%s has no marketplace name: %v", source, err)
	}
	known := map[string]knownMarketplace{}
	if err := readJSON(filepath.Join(dir, fakeMarketplaces), &known); err != nil {
		return err
	}
	known[m.Name] = knownMarketplace{Folder: source, Git: git}
	return writeJSON(filepath.Join(dir, fakeMarketplaces), known)
}

// installPlugin copies the plugin's folder to the cache, as Claude Code
// does, and records it. A plugin of a directory marketplace also gives
// that folder as readFromFolder; a plugin of a git marketplace does not.
func installPlugin(dir, id string) error {
	name, marketplace, _ := strings.Cut(id, "@")
	known := map[string]knownMarketplace{}
	if err := readJSON(filepath.Join(dir, fakeMarketplaces), &known); err != nil {
		return err
	}
	added, ok := known[marketplace]
	if !ok {
		return fmt.Errorf("Marketplace %q not found", marketplace)
	}
	source := added.Folder
	var m struct {
		Plugins []struct{ Name, Source string } `json:"plugins"`
	}
	if err := readJSON(filepath.Join(source, marketplaceFile), &m); err != nil {
		return err
	}
	for _, p := range m.Plugins {
		if p.Name != name {
			continue
		}
		folder := filepath.Join(source, p.Source)
		var manifest struct {
			Version string `json:"version"`
		}
		if err := readJSON(filepath.Join(folder, ".claude-plugin", "plugin.json"), &manifest); err != nil {
			return err
		}
		installPath := filepath.Join(dir, "cache", marketplace, name, manifest.Version)
		if err := os.RemoveAll(installPath); err != nil {
			return err
		}
		if err := os.CopyFS(installPath, os.DirFS(folder)); err != nil {
			return err
		}
		installed := map[string]listedPlugin{}
		if err := readJSON(filepath.Join(dir, fakeInstalled), &installed); err != nil {
			return err
		}
		listed := listedPlugin{ID: id, Version: manifest.Version, InstallPath: installPath}
		if !added.Git {
			listed.ReadFromFolder = folder
		}
		installed[id] = listed
		return writeJSON(filepath.Join(dir, fakeInstalled), installed)
	}
	return fmt.Errorf("Plugin %q not found in marketplace %q", name, marketplace)
}

func listPlugins(dir string, stdout io.Writer) error {
	installed := map[string]listedPlugin{}
	if err := readJSON(filepath.Join(dir, fakeInstalled), &installed); err != nil {
		return err
	}
	list := []listedPlugin{}
	for _, p := range installed {
		list = append(list, p)
	}
	return json.NewEncoder(stdout).Encode(list)
}

// inlinePlugins gives the plugins and the skills of the init event for
// the --plugin-dir folders, as Claude Code names them: <name>@inline, and
// <plugin>:<skill>.
func inlinePlugins(dirs []string) (plugins, skills []any) {
	for _, dir := range dirs {
		name := pluginName(dir)
		plugins = append(plugins, map[string]any{"name": name, "path": dir, "source": name + "@inline"})
		entries, _ := os.ReadDir(filepath.Join(dir, "skills"))
		for _, e := range entries {
			skills = append(skills, name+":"+e.Name())
		}
	}
	return plugins, skills
}

func pluginName(dir string) string {
	var manifest struct {
		Name string `json:"name"`
	}
	if readJSON(filepath.Join(dir, ".claude-plugin", "plugin.json"), &manifest) != nil || manifest.Name == "" {
		return filepath.Base(dir)
	}
	return manifest.Name
}

// skill plays a skill step {"fake": "skill", "name": "<plugin>:<skill>"}:
// the agent says the text of the skill's SKILL.md from a --plugin-dir
// folder, or that it has no such skill.
func (h *harness) skill(line map[string]any) {
	name, _ := line["name"].(string)
	text := "Unknown skill: " + name
	plugin, skill, _ := strings.Cut(name, ":")
	for _, dir := range h.flags.pluginDirs {
		if pluginName(dir) != plugin {
			continue
		}
		if b, err := os.ReadFile(filepath.Join(dir, "skills", skill, "SKILL.md")); err == nil {
			text = string(b)
		}
	}
	h.event(map[string]any{"type": "assistant", "session_id": "", "uuid": "", "parent_tool_use_id": nil,
		"message": map[string]any{"id": "msg_01Skill", "type": "message", "role": "assistant",
			"model": "claude-haiku-5-5", "stop_reason": "end_turn",
			"content": []any{map[string]any{"type": "text", "text": text}}}})
}

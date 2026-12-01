package review

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strings"
)

// skillLoad starts the user text that Claude Code adds to a transcript when
// a skill loads. The skill's folder follows it on the same line.
const skillLoad = "Base directory for this skill: "

var (
	// installedSkills matches the skills folder of an installed solidtrace
	// plugin (solidtrace, or the old name solidtrace-skills) in a text, and
	// gives the plugin's version: …/plugins/cache/<marketplace>/<plugin>/<version>/skills.
	installedSkills = regexp.MustCompile(`/plugins/cache/[^/\s"]+/(?:solidtrace|solidtrace-skills)/([^/\s"]+)/skills\b`)
	// loadedSkill matches the folder of a solidtrace skill that loads: an
	// installed plugin's, with its version, or one in this repository's
	// plugin folder, cli/plugin, that --plugin-dir loads with no version.
	loadedSkill = regexp.MustCompile(`(?:/plugins/cache/[^/]+/(?:solidtrace|solidtrace-skills)/([^/]+)|/cli/plugin)/skills/[^/]+$`)
)

// pluginVersion follows, in one transcript, the version of the solidtrace
// plugin of the latest skill load, or of the latest tool call that names a
// file of an installed plugin's skill: a subagent reads the skill's files,
// and an agent can cat them, with no load.
type pluginVersion struct {
	version string
}

func (p *pluginVersion) see(l line) {
	switch {
	case l.Type == "user" && bytes.Contains(l.Message, []byte(skillLoad)):
		var m message
		_ = json.Unmarshal(l.Message, &m)
		text, _ := contentText(m.Content)
		path, ok := strings.CutPrefix(text, skillLoad)
		if !ok {
			return
		}
		path, _, _ = strings.Cut(path, "\n")
		if v := loadedSkill.FindStringSubmatch(strings.TrimSpace(path)); v != nil {
			p.version = v[1]
		}
	case l.Type == "assistant" && bytes.Contains(l.Message, []byte("/skills")):
		var m message
		_ = json.Unmarshal(l.Message, &m)
		for _, bl := range blocksOf(m.Content) {
			if all := installedSkills.FindAllSubmatch(bl.Input, -1); bl.Type == "tool_use" && len(all) > 0 {
				p.version = string(all[len(all)-1][1])
			}
		}
	}
}

// mark gives each findings entry of entries the version.
func (p *pluginVersion) mark(entries []Entry) {
	for i := range entries {
		if entries[i].Kind == KindFindings {
			entries[i].Plugin = p.version
		}
	}
}

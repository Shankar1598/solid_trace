package review

import (
	"bytes"
	"encoding/json"
	"math"
	"regexp"
	"strings"
	"time"
)

// skillLoad starts the user text that Claude Code adds to a transcript when
// a skill loads. The skill's folder follows it on the same line.
const skillLoad = "Base directory for this skill: "

var (
	// installedSkills matches the skills folder of an installed solidtrace
	// plugin (solidtrace, or the old name solidtrace-skills) in a text, and
	// gives the plugin's version: …/plugins/cache/<marketplace>/<plugin>/<version>/skills.
	installedSkills = regexp.MustCompile(`/plugins/cache/[^/\s"]+/(?:solidtrace|solidtrace-skills)/([^/\s"]+)/skills\b`)
	// installedSkillFile matches the SKILL.md file of an installed solidtrace
	// plugin's skill in a text.
	installedSkillFile = regexp.MustCompile(`/plugins/cache/[^/\s"]+/(?:solidtrace|solidtrace-skills)/[^/\s"]+/skills/[^/\s"]+/SKILL\.md`)
	// loadedSkill matches the folder of a solidtrace skill that loads: an
	// installed plugin's, with its version, or one in this repository's
	// plugin folder, cli/plugin, that --plugin-dir loads with no version.
	loadedSkill = regexp.MustCompile(`(?:/plugins/cache/[^/]+/(?:solidtrace|solidtrace-skills)/([^/]+)|/cli/plugin)/skills/[^/]+$`)
)

// Cost is the time and the tokens of a run's span: from the latest review
// start, installed solidtrace skill load or run, or block before the run's
// block, else from the first line, to the block.
type Cost struct {
	Seconds             int64 `json:"seconds"`
	InputTokens         int64 `json:"input_tokens"`
	OutputTokens        int64 `json:"output_tokens"`
	CacheReadTokens     int64 `json:"cache_read_tokens"`
	CacheCreationTokens int64 `json:"cache_creation_tokens"`
}

// usage is the tokens of an assistant message. Each line of one message
// repeats the same usage.
type usage struct {
	Input         int64 `json:"input_tokens"`
	Output        int64 `json:"output_tokens"`
	CacheRead     int64 `json:"cache_read_input_tokens"`
	CacheCreation int64 `json:"cache_creation_input_tokens"`
}

// spentLine is an assistant line: its time, and its message's id and
// usage.
type spentLine struct {
	at    time.Time
	id    string
	usage usage
}

// transcriptSpend is the time of the first line of a transcript, and its
// assistant lines.
type transcriptSpend struct {
	first time.Time
	lines []spentLine
}

// blockContext follows, in one transcript, what each findings block takes
// from the lines before it: the version of the solidtrace plugin of the
// latest skill load, or of the latest tool call that names a file of an
// installed plugin's skill (a subagent reads the skill's files, and an
// agent can cat them, with no load); and the start of the block's span.
type blockContext struct {
	version string
	// versionAt is the time of the line that gave version.
	versionAt time.Time
	// start is the time of the span's start, and now of the latest line.
	start, now time.Time
	spend      transcriptSpend
}

// clock reads the time of each line.
func (c *blockContext) clock(l line) {
	t, err := time.Parse(time.RFC3339Nano, l.Timestamp)
	if err != nil {
		return
	}
	if c.spend.first.IsZero() {
		c.spend.first, c.start = t, t
	}
	c.now = t
}

// count keeps the assistant message m of the latest line.
func (c *blockContext) count(m message) {
	if m.ID != "" && !c.now.IsZero() {
		c.spend.lines = append(c.spend.lines, spentLine{c.now, m.ID, m.Usage})
	}
}

// see reads a skill load, or a tool call that names a file of an installed
// plugin's skill. A load of an installed plugin's skill, and a Read or a
// Bash call that names the SKILL.md of one, start a span.
func (c *blockContext) see(l line) {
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
			c.version, c.versionAt = v[1], c.now
			if v[1] != "" {
				c.startSpan()
			}
		}
	case l.Type == "assistant" && bytes.Contains(l.Message, []byte("/skills")):
		var m message
		_ = json.Unmarshal(l.Message, &m)
		for _, bl := range blocksOf(m.Content) {
			if bl.Type != "tool_use" {
				continue
			}
			if all := installedSkills.FindAllSubmatch(bl.Input, -1); len(all) > 0 {
				c.version, c.versionAt = string(all[len(all)-1][1]), c.now
			}
			// A Bash call can give the folder and the file apart, as in
			// cd <skills>; cat deep-review/SKILL.md.
			if bl.Name == "Read" && installedSkillFile.Match(bl.Input) ||
				bl.Name == "Bash" && installedSkills.Match(bl.Input) && bytes.Contains(bl.Input, []byte("SKILL.md")) {
				c.startSpan()
			}
		}
	}
}

// startSpan starts a new span at the latest line.
func (c *blockContext) startSpan() { c.start = c.now }

// mark gives each findings entry of entries the version and the start of
// its span. Each block starts the next span.
func (c *blockContext) mark(entries []Entry) {
	for i := range entries {
		if entries[i].Kind == KindFindings {
			entries[i].Plugin, entries[i].Cost, entries[i].spanStart = c.version, &Cost{}, c.start
			c.startSpan()
		}
	}
}

// setCosts gives each findings entry of events, from the transcript of
// own, the cost of its span: the seconds from its start to the entry, and
// the tokens of the assistant lines of own in the span, and of all the
// assistant lines of each subagent whose transcript starts in the span.
// Each message counts once.
func setCosts(events []Entry, own transcriptSpend, subagents []transcriptSpend) {
	times := eventTimes(events)
	for i, e := range events {
		if e.Cost == nil {
			continue
		}
		start, end := e.spanStart, times[i]
		in := func(t time.Time) bool { return !t.Before(start) && !t.After(end) }
		counted := map[string]bool{}
		add := func(l spentLine) {
			if counted[l.id] {
				return
			}
			counted[l.id] = true
			u := l.usage
			e.Cost.InputTokens += u.Input
			e.Cost.OutputTokens += u.Output
			e.Cost.CacheReadTokens += u.CacheRead
			e.Cost.CacheCreationTokens += u.CacheCreation
		}
		for _, l := range own.lines {
			if in(l.at) {
				add(l)
			}
		}
		for _, s := range subagents {
			if !s.first.IsZero() && in(s.first) {
				for _, l := range s.lines {
					add(l)
				}
			}
		}
		e.Cost.Seconds = int64(math.Round(end.Sub(start).Seconds()))
	}
}

package review

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type Change struct {
	Branch   string
	Subjects []string
	Files    []string
	Roots    []string
}

type Session struct {
	ID      string    `json:"id"`
	Title   string    `json:"title"`
	First   time.Time `json:"first,omitzero"`
	Last    time.Time `json:"last,omitzero"`
	Current bool      `json:"current"`
	Strong  bool      `json:"strong"`
	Links   Links     `json:"links"`
}

type Links struct {
	Commits     int `json:"commits"`
	BranchLines int `json:"branch_lines"`
	Files       int `json:"files"`
}

func (l Links) Any() bool { return l.Commits > 0 || l.BranchLines > 0 || l.Files > 0 }

type SessionList struct {
	Branch   string    `json:"branch"`
	Base     string    `json:"base"`
	Commits  int       `json:"commits"`
	Files    int       `json:"files"`
	Sessions []Session `json:"sessions"`
}

func Link(id, main string, subagents []string, c Change) (s Session, inRepo bool, err error) {
	k := linker{
		c:        c,
		subjects: make([]string, len(c.Subjects)),
		files:    map[string]bool{},
		made:     map[int]bool{},
		changed:  map[string]bool{},
		paths:    paths{tops: topLevels{}},
	}
	for i, subject := range c.Subjects {
		k.subjects[i] = collapse(subject)
	}
	for _, f := range c.Files {
		k.files[f] = true
	}
	for i, path := range append([]string{main}, subagents...) {
		if err := k.read(path, i == 0); err != nil {
			return Session{}, false, err
		}
	}
	s = Session{
		ID:    id,
		Title: k.titles.title(),
		First: k.first,
		Last:  k.last,
		Links: Links{Commits: len(k.made), BranchLines: k.branchLines, Files: len(k.changed)},
	}
	s.Strong = s.Links.Commits > 0
	return s, k.inRepo || s.Strong || s.Links.BranchLines > 0, nil
}

type linker struct {
	c           Change
	subjects    []string
	files       map[string]bool
	made        map[int]bool
	changed     map[string]bool
	branchLines int
	inRepo      bool
	first, last time.Time
	titles      titles
	paths       paths
}

func (k *linker) read(path string, isMain bool) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	k.paths.start = ""
	return eachLine(f, func(l line) {
		if isMain {
			k.titles.add(l)
		}
		k.add(l)
	})
}

func (k *linker) add(l line) {
	if t, err := time.Parse(time.RFC3339Nano, l.Timestamp); err == nil {
		if k.first.IsZero() || t.Before(k.first) {
			k.first = t
		}
		if t.After(k.last) {
			k.last = t
		}
	}
	k.paths.see(l.Cwd)
	if !k.inRepo && l.Cwd != "" && inside(l.Cwd, k.c.Roots) {
		k.inRepo = true
	}
	if k.c.Branch != "" && l.GitBranch == k.c.Branch {
		k.branchLines++
	}
	if l.Type != "assistant" {
		return
	}
	var m message
	if json.Unmarshal(l.Message, &m) != nil {
		return
	}
	for _, bl := range blocksOf(m.Content) {
		if bl.Type != "tool_use" {
			continue
		}
		var input struct {
			Command      string `json:"command"`
			FilePath     string `json:"file_path"`
			NotebookPath string `json:"notebook_path"`
		}
		_ = json.Unmarshal(bl.Input, &input)
		if bl.Name == "Bash" {
			for _, message := range commitMessages(input.Command) {
				made := subject(message)
				for i, s := range k.subjects {
					if s != "" && s == made {
						k.made[i] = true
					}
				}
			}
		}
		if field, ok := editTools[bl.Name]; ok {
			path := input.FilePath
			if field == "notebook_path" {
				path = input.NotebookPath
			}
			if rel := k.paths.relative(l.Cwd, path); k.files[rel] {
				k.changed[rel] = true
			}
		}
	}
}

func inside(dir string, roots []string) bool {
	dir = filepath.Clean(dir)
	for _, root := range roots {
		if dir == root || strings.HasPrefix(dir, root+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

func collapse(s string) string { return strings.Join(strings.Fields(s), " ") }

const maxTitle = 80

type titles struct {
	custom, ai, first string
}

func (t *titles) add(l line) {
	switch {
	case l.Type == "custom-title" && l.CustomTitle != "":
		t.custom = l.CustomTitle
	case l.Type == "ai-title" && l.AITitle != "":
		t.ai = l.AITitle
	case t.first == "" && l.Type == "user" && !l.IsSidechain:
		if text, ok := personText(l); ok && !strings.Contains(text, "<command-name>") {
			t.first = cut(strings.TrimSpace(text), maxTitle)
		}
	}
}

func (t titles) title() string {
	switch {
	case t.custom != "":
		return t.custom
	case t.ai != "":
		return t.ai
	}
	return t.first
}

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

var (
	headingLine   = regexp.MustCompile(`^## [0-9]+\. (.+?)\s*$`)
	markdownLink  = regexp.MustCompile(`\]\(([^)\s]+)\)`)
	skillDirPath  = regexp.MustCompile("\\$\\{CLAUDE_SKILL_DIR\\}([^\\s`\"'()<>]*)")
	stepReference = regexp.MustCompile("`([^`]*)SKILL\\.md` › ")
	codeSpan      = regexp.MustCompile("`[^`]*`")
	skillFileSpan = regexp.MustCompile("`(?:[^`]*/)?([a-z0-9-]+)/SKILL\\.md`")
	quoted        = regexp.MustCompile(`"([^"]+)"`)
	tomlTable     = regexp.MustCompile(`^\[\[?[A-Za-z0-9_.-]+\]\]?$`)
	tomlKey       = regexp.MustCompile(`^[A-Za-z0-9_-]+(\.[A-Za-z0-9_-]+)*\s*=(.*)$`)
	tomlScalar    = regexp.MustCompile(`^(true|false|[+-]?[0-9][0-9_]*(\.[0-9_]+)?([eE][+-]?[0-9]+)?)`)
)

func skillProblems(roots ...string) ([]string, error) {
	var problems []string
	for _, root := range roots {
		if _, err := os.Stat(root); os.IsNotExist(err) {
			continue
		}
		headings, err := skillHeadings(root)
		if err != nil {
			return nil, err
		}
		err = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".md") {
				return err
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			rel, _ := filepath.Rel(root, path)
			skill, _, _ := strings.Cut(filepath.ToSlash(rel), "/")
			for _, p := range fileProblems(path, skill, string(data), headings) {
				problems = append(problems, path+": "+p)
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return problems, nil
}

func skillHeadings(root string) (map[string][]string, error) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	headings := map[string][]string{}
	for _, e := range entries {
		data, err := os.ReadFile(filepath.Join(root, e.Name(), "SKILL.md"))
		if !e.IsDir() || os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		headings[e.Name()] = []string{}
		for _, l := range strings.Split(string(data), "\n") {
			if m := headingLine.FindStringSubmatch(l); m != nil {
				headings[e.Name()] = append(headings[e.Name()], m[1])
			}
		}
	}
	return headings, nil
}

func fileProblems(path, skill, text string, headings map[string][]string) []string {
	var problems []string
	add := func(n int, format string, args ...any) {
		problems = append(problems, fmt.Sprintf("line %d: ", n)+fmt.Sprintf(format, args...))
	}
	dir := filepath.Dir(path)
	lines := strings.Split(text, "\n")
	if filepath.Base(path) == "SKILL.md" {
		for _, p := range frontmatterProblems(lines, skill) {
			add(1, "%s", p)
		}
	}
	for i, l := range lines {
		n := i + 1
		bare := codeSpan.ReplaceAllString(l, "")
		if strings.ContainsRune(l, '—') {
			add(n, "has an em dash (U+2014)")
		}
		for _, m := range markdownLink.FindAllStringSubmatch(bare, -1) {
			target, _, _ := strings.Cut(m[1], "#")
			if target == "" || strings.Contains(target, "://") || strings.HasPrefix(target, "mailto:") {
				continue
			}
			if _, err := os.Stat(filepath.Join(dir, target)); err != nil {
				add(n, "the link %s does not resolve", m[1])
			}
		}
		for _, m := range skillDirPath.FindAllStringSubmatch(l, -1) {
			target := strings.TrimRight(m[1], ".,")
			if _, err := os.Stat(filepath.Join(dir, target)); err != nil {
				add(n, "${CLAUDE_SKILL_DIR}%s does not resolve", target)
			}
		}
		for _, loc := range stepReference.FindAllStringSubmatchIndex(l, -1) {
			named := skill
			if folder := strings.TrimSuffix(l[loc[2]:loc[3]], "/"); folder != "" {
				named = filepath.Base(folder)
			}
			after := l[loc[1]:]
			if !slices.ContainsFunc(headings[named], func(h string) bool { return strings.HasPrefix(after, h) }) {
				add(n, "%s/SKILL.md has no step heading that starts %q", named, cutText(after, 40))
			}
		}
		var named []string
		for _, m := range skillFileSpan.FindAllStringSubmatch(l, -1) {
			named = append(named, m[1])
		}
		if len(named) > 0 {
			for _, m := range quoted.FindAllStringSubmatch(bare, -1) {
				if !slices.ContainsFunc(named, func(s string) bool { return slices.Contains(headings[s], m[1]) }) {
					add(n, "%q is not a step heading of %s", m[1], strings.Join(named, " or "))
				}
			}
		}
	}
	for _, b := range codeBlocks(lines) {
		if b.end < 0 {
			add(b.start, "the ```%s block has no closing ```", b.lang)
			continue
		}
		body := strings.Join(lines[b.start:b.end], "\n")
		var v any
		switch b.lang {
		case "json":
			if err := json.Unmarshal([]byte(strings.ReplaceAll(body, `"..."`, `"x"`)), &v); err != nil {
				add(b.start, "the ```json block is not valid JSON: %v", err)
			}
		case "solidtrace-findings":
			if err := json.Unmarshal([]byte(body), &v); err != nil {
				add(b.start, "the ```solidtrace-findings block is not valid JSON: %v", err)
			}
		case "toml":
			for j, tl := range lines[b.start:b.end] {
				if !tomlLine(tl) {
					add(b.start+j+1, "the ```toml line %q is not a table, a key = value or a comment", tl)
				}
			}
		}
	}
	return problems
}

func frontmatterProblems(lines []string, skill string) []string {
	if len(lines) == 0 || lines[0] != "---" {
		return []string{"SKILL.md has no frontmatter"}
	}
	fields := map[string]string{}
	closed := false
	for _, l := range lines[1:] {
		if l == "---" {
			closed = true
			break
		}
		if key, value, ok := strings.Cut(l, ":"); ok {
			fields[strings.TrimSpace(key)] = strings.Trim(strings.TrimSpace(value), `"'`)
		}
	}
	var problems []string
	if !closed {
		problems = append(problems, "the frontmatter has no closing ---")
	}
	if fields["name"] != skill {
		problems = append(problems, fmt.Sprintf("the frontmatter name is %q, not the folder name %q", fields["name"], skill))
	}
	if fields["description"] == "" {
		problems = append(problems, "the frontmatter has no description")
	}
	return problems
}

type codeBlock struct {
	lang       string
	start, end int
}

func codeBlocks(lines []string) []codeBlock {
	var blocks []codeBlock
	for i := 0; i < len(lines); i++ {
		lang, ok := strings.CutPrefix(strings.TrimSpace(lines[i]), "```")
		if !ok || (lang != "json" && lang != "solidtrace-findings" && lang != "toml") {
			continue
		}
		b := codeBlock{lang: lang, start: i + 1, end: -1}
		for j := i + 1; j < len(lines); j++ {
			if strings.TrimSpace(lines[j]) == "```" {
				b.end, i = j, j
				break
			}
		}
		blocks = append(blocks, b)
		if b.end < 0 {
			break
		}
	}
	return blocks
}

func tomlLine(l string) bool {
	l = strings.TrimSpace(l)
	if l == "" || strings.HasPrefix(l, "#") || tomlTable.MatchString(l) {
		return true
	}
	m := tomlKey.FindStringSubmatch(l)
	if m == nil {
		return false
	}
	rest, ok := tomlValue(m[2])
	rest = strings.TrimSpace(rest)
	return ok && (rest == "" || strings.HasPrefix(rest, "#"))
}

func tomlValue(s string) (string, bool) {
	s = strings.TrimLeft(s, " \t")
	switch {
	case strings.HasPrefix(s, `"`):
		for i := 1; i < len(s); i++ {
			switch s[i] {
			case '\\':
				i++
			case '"':
				return s[i+1:], true
			}
		}
		return "", false
	case strings.HasPrefix(s, "'"):
		i := strings.IndexByte(s[1:], '\'')
		if i < 0 {
			return "", false
		}
		return s[i+2:], true
	case strings.HasPrefix(s, "["):
		s = strings.TrimLeft(s[1:], " \t")
		for !strings.HasPrefix(s, "]") {
			var ok bool
			if s, ok = tomlValue(s); !ok {
				return "", false
			}
			s = strings.TrimLeft(s, " \t")
			if after, comma := strings.CutPrefix(s, ","); comma {
				s = strings.TrimLeft(after, " \t")
			} else if !strings.HasPrefix(s, "]") {
				return "", false
			}
		}
		return s[1:], true
	}
	m := tomlScalar.FindString(s)
	return s[len(m):], m != ""
}

func cutText(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

const pstackLookup = "`solidtrace-pstack`"

func TestEachSkillFindsPstackWithThePluginsLookup(t *testing.T) {
	var using []string
	err := filepath.WalkDir(filepath.Join(pluginDir, "skills"), func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".md") {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		text := string(data)
		if strings.Contains(text, "plugins/cache") {
			t.Errorf("%s looks for a plugin in the plugin cache: use %s", path, pstackLookup)
		}
		if strings.Contains(text, pstackLookup) {
			rel, _ := filepath.Rel(filepath.Join(pluginDir, "skills"), path)
			using = append(using, filepath.ToSlash(rel))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"autobuild-feature/SKILL.md", "autobuild-feature-beta/SKILL.md", "explain-pr/SKILL.md", "open-pr/SKILL.md", "open-pr/pr-body.md", "same-page/video.md",
		"tutorial/SKILL.md", "understand/SKILL.md"}
	if !slices.Equal(using, want) {
		t.Errorf("the skills that use the lookup are %v, want %v", using, want)
	}
}

func TestTheSkillFilesHaveTheirNamesAndNoBrokenLinkReferenceOrBlock(t *testing.T) {
	problems, err := skillProblems(filepath.Join(pluginDir, "skills"))
	if err != nil {
		t.Fatal(err)
	}
	if len(problems) > 0 {
		t.Fatalf("the skill files have %d problems:\n%s", len(problems), strings.Join(problems, "\n"))
	}
}

// After a compaction, Claude Code keeps the first 20,000 characters of a skill: its folder, its text with the values
// in place, and the arguments, which come last when the text has no $ARGUMENTS. A long build goes through a compaction,
// and so does its open-pr, so their steps must fit, with some room for the arguments.
func TestTheSkillsOfALongBuildFitInWhatACompactionKeeps(t *testing.T) {
	const kept, roomForArguments = 20_000, 1_500
	for _, skill := range []string{"autobuild-feature-beta", "open-pr"} {
		data, err := os.ReadFile(filepath.Join(pluginDir, "skills", skill, "SKILL.md"))
		if err != nil {
			t.Fatal(err)
		}
		_, body, _ := strings.Cut(strings.TrimPrefix(string(data), "---\n"), "\n---\n")
		if strings.Contains(body, "$ARGUMENTS") {
			t.Errorf("%s/SKILL.md has $ARGUMENTS: a long prompt there pushes the steps out", skill)
		}
		folder := "/home/a-long-user-name/.claude/plugins/cache/solidtrace/solidtrace/0.100.0/skills/" + skill
		text := "Base directory for this skill: " + folder + "\n\n" + strings.ReplaceAll(body, "${CLAUDE_SKILL_DIR}", folder)
		if n := len([]rune(text)); n > kept-roomForArguments {
			t.Errorf("%s/SKILL.md has %d characters with its paths, more than %d: move a part to another file", skill, n, kept-roomForArguments)
		}
	}
}

func TestTheSkillCheckNamesTheFileAndTheProblemOfEachBreak(t *testing.T) {
	cases := []struct {
		name, file, text, want string
	}{
		{"a broken link", "code-review/SKILL.md", "See [the list](missing.md).",
			"the link missing.md does not resolve"},
		{"a broken skill folder path", "open-pr/SKILL.md", "Read `${CLAUDE_SKILL_DIR}/../code-review/missing.md`.",
			"${CLAUDE_SKILL_DIR}/../code-review/missing.md does not resolve"},
		{"a step reference with no heading", "update-pr/SKILL.md", "Fix as `code-review/SKILL.md` › Fix it all says.",
			`code-review/SKILL.md has no step heading that starts "Fix it all says."`},
		{"a reference to a skill that is not there", "update-pr/SKILL.md", "As `other/SKILL.md` › Report says.",
			`other/SKILL.md has no step heading that starts "Report says."`},
		{"a quoted step that is not a heading", "update-pr/SKILL.md", "Follow `open-pr/SKILL.md`: \"Find the PR fast\".",
			`"Find the PR fast" is not a step heading of open-pr`},
		{"a json block that does not parse", "open-pr/record.md", "```json\n{\"a\": }\n```",
			"the ```json block is not valid JSON"},
		{"a findings block that does not parse", "code-review/findings.md", "```solidtrace-findings\n{\"version\": 2,}\n```",
			"the ```solidtrace-findings block is not valid JSON"},
		{"a toml block that does not parse", "code-review/models.md", "```toml\n[models]\ntests = opus\n```",
			"the ```toml line \"tests = opus\" is not a table, a key = value or a comment"},
		{"an em dash", "deep-review/SKILL.md", "A fault — a big one.", "has an em dash (U+2014)"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "skills")
			if err := os.CopyFS(root, os.DirFS(filepath.Join(pluginDir, "skills"))); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(root, filepath.FromSlash(c.file))
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, append(data, []byte("\n"+c.text+"\n")...), 0o644); err != nil {
				t.Fatal(err)
			}

			problems, err := skillProblems(root)

			if err != nil {
				t.Fatal(err)
			}
			if len(problems) != 1 || !strings.HasPrefix(problems[0], path+": line ") || !strings.Contains(problems[0], c.want) {
				t.Fatalf("problems:\n%s\nwant one problem of %s with %q", strings.Join(problems, "\n"), path, c.want)
			}
		})
	}
}

func TestTheSkillCheckDoesNotResolveALinkInACodeSpan(t *testing.T) {
	root := filepath.Join(t.TempDir(), "skills")
	if err := os.CopyFS(root, os.DirFS(filepath.Join(pluginDir, "skills"))); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "open-pr", "SKILL.md")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(data, []byte("\nWrite `[Video: <caption>](<link>)`, then see [the list](missing.md).\n")...), 0o644); err != nil {
		t.Fatal(err)
	}

	problems, err := skillProblems(root)

	if err != nil {
		t.Fatal(err)
	}
	if len(problems) != 1 || !strings.Contains(problems[0], "the link missing.md does not resolve") {
		t.Fatalf("problems:\n%s\nwant only the problem of missing.md", strings.Join(problems, "\n"))
	}
}

func TestTheSkillCheckNamesASkillWhoseNameIsNotItsFolder(t *testing.T) {
	root := filepath.Join(t.TempDir(), "skills")
	if err := os.CopyFS(root, os.DirFS(filepath.Join(pluginDir, "skills"))); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(root, "deep-review"), filepath.Join(root, "deeper-review")); err != nil {
		t.Fatal(err)
	}

	problems, err := skillProblems(root)

	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(root, "deeper-review", "SKILL.md") + `: line 1: the frontmatter name is "deep-review", not the folder name "deeper-review"`
	if !slices.Contains(problems, want) {
		t.Fatalf("problems:\n%s\nwant %s", strings.Join(problems, "\n"), want)
	}
}

func TestThePstackLookupIsAnExecutableOfThePluginsBinFolder(t *testing.T) {
	info, err := os.Stat(filepath.Join(pluginDir, "bin", "solidtrace-pstack"))
	if err != nil || info.Mode()&0o111 == 0 {
		t.Errorf("bin/solidtrace-pstack is not an executable file (%v): the skills run it by its name", err)
	}
}

func TestThePstackLookupTakesTheHarnessPluginDirsFirstThenTheNewestInTheCache(t *testing.T) {
	dir := t.TempDir()
	plugin := func(parts ...string) string {
		p := filepath.Join(append([]string{dir}, parts...)...)
		if err := os.MkdirAll(filepath.Join(p, "skills"), 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}
	runPstack := plugin("run", "cache", "cursor-plugins", "pstack", "0.15.51")
	marketplacePstack := plugin("mkt", "plugins", "pstack")
	helloPlugin := plugin("mkt", "plugins", "hello")
	noSkills := filepath.Join(dir, "partial", "pstack")
	if err := os.MkdirAll(noSkills, 0o755); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(dir, "config")
	plugin("config", "plugins", "cache", "m", "pstack", "0.9.0")
	newest := plugin("config", "plugins", "cache", "m", "pstack", "0.10.0")
	home := filepath.Join(dir, "home")
	homePstack := plugin("home", ".claude", "plugins", "cache", "m", "pstack", "1.0.0")
	for _, c := range []struct{ name, dirs, config, want string }{
		{"a Run's pstack in the list", helloPlugin + ":" + runPstack + "/", config, runPstack},
		{"a directory marketplace's pstack in the list", helloPlugin + ":" + marketplacePstack, config, marketplacePstack},
		{"a pstack folder with no skills: the newest in the cache", noSkills, config, newest},
		{"no pstack in the list: the newest in the cache", helloPlugin, config, newest},
		{"no list: the newest in the cache", "", config, newest},
		{"no CLAUDE_CONFIG_DIR: the cache in the home folder", "", "", homePstack},
		{"no pstack", helloPlugin, filepath.Join(dir, "none"), ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			cmd := exec.Command(filepath.Join(pluginDir, "bin", "solidtrace-pstack"))
			cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home, "SOLIDTRACE_PLUGIN_DIRS=" + c.dirs}
			if c.config != "" {
				cmd.Env = append(cmd.Env, "CLAUDE_CONFIG_DIR="+c.config)
			}
			out, err := cmd.Output()
			if err != nil || strings.TrimSpace(string(out)) != c.want {
				t.Errorf("the lookup gives %q (%v), want %q", out, err, c.want)
			}
		})
	}
}

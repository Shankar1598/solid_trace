package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func openPRFile(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(pluginDir, "skills", "open-pr", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// sectionOf is the text below the heading that ends with title, to the next heading.
func sectionOf(text, title string) string {
	var section []string
	found := false
	for _, l := range strings.Split(text, "\n") {
		if strings.HasPrefix(l, "#") {
			if found {
				break
			}
			found = strings.HasSuffix(strings.TrimSpace(l), title)
			continue
		}
		if found {
			section = append(section, l)
		}
	}
	return strings.Join(section, "\n")
}

func TestThePRCallsOfARunGiveTheReviewRecord(t *testing.T) {
	platforms := openPRFile(t, "platforms.md")
	for _, title := range []string{"Open a PR", "Change the PR body"} {
		var run string
		for _, l := range strings.Split(sectionOf(platforms, title), "\n") {
			if strings.HasPrefix(l, "- **Run**") {
				run = l
			}
		}
		for _, want := range []string{"`solidtrace pr ", `--title "<title>"`, `--description "$(cat "$dir/body.md")"`, `--record "$dir"`} {
			if !strings.Contains(run, want) {
				t.Errorf("platforms.md, %s: the Run line has no %s: %q", title, want, run)
			}
		}
	}
}

func TestOpenPRSaysWhatToDoWhenThePRGateRefuses(t *testing.T) {
	const title = "When the PR gate refuses"
	part := sectionOf(openPRFile(t, "platforms.md"), title)
	if part == "" {
		t.Fatalf("platforms.md has no part %q", title)
	}
	for what, want := range map[string]string{
		"the start of a refusal":                "the PR gate",
		"the steps that make the record again":  "steps 4 and 5",
		"the push of a new commit":              "push",
		"the report after the second refusal":   "solidtrace report --outcome needs-a-person",
		"the question of that report":           "question",
		"the error of a CLI without the record": "flag provided but not defined: -record",
	} {
		if !strings.Contains(part, want) {
			t.Errorf("the part %q does not have %s: %q", title, what, want)
		}
	}
	if !strings.Contains(sectionOf(openPRFile(t, "SKILL.md"), "7. Open the PR"), title) {
		t.Errorf("step 7 of open-pr/SKILL.md does not name the part %q", title)
	}
}

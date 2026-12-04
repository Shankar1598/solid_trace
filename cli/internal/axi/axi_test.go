package axi_test

import (
	"strings"
	"testing"

	"github.com/solidtrace/cli/internal/axi"
)

func TestFieldQuotesAValueThatTOONWouldNotReadBackAsTheSameString(t *testing.T) {
	for value, want := range map[string]string{
		"github.com/acme/shop":      "github.com/acme/shop",
		"Write the home view":       "Write the home view",
		"t1":                        "t1",
		"in_progress":               "in_progress",
		"Fix <b>the parse test</b>": "Fix <b>the parse test</b>",
		"":                          `""`,
		" lead":                     `" lead"`,
		"trail\t":                   `"trail\t"`,
		"true":                      `"true"`,
		"null":                      `"null"`,
		"42":                        `"42"`,
		"-3.5e2":                    `"-3.5e2"`,
		"007":                       `"007"`,
		"+1":                        `"+1"`,
		"+3.14":                     `"+3.14"`,
		"+1e5":                      `"+1e5"`,
		"https://example.com":       `"https://example.com"`,
		"41 uploaded, 0 failed":     `"41 uploaded, 0 failed"`,
		`say "hi"`:                  `"say \"hi\""`,
		`C:\path`:                   `"C:\\path"`,
		"[draft]":                   `"[draft]"`,
		"-flag":                     `"-flag"`,
		"#1":                        `"#1"`,
		"two\nlines\r":              `"two\nlines\r"`,
		"bell\a":                    `"bell\u0007"`,
	} {
		var b strings.Builder
		axi.Field(&b, "k", value)
		if got := b.String(); got != "k: "+want+"\n" {
			t.Errorf("Field(%q) = %q, want %q", value, got, "k: "+want+"\n")
		}
	}
}

func TestTableWritesTheCountTheFieldsOneTimeAndAQuotedCellPerValue(t *testing.T) {
	var b strings.Builder
	axi.Table(&b, "tasks", []string{"id", "state", "title"}, [][]string{
		{"t2", "in_progress", "Write the home view"},
		{"t3", "queued", "Add help lines, then docs"},
	})
	want := "tasks[2]{id,state,title}:\n  t2,in_progress,Write the home view\n  t3,queued,\"Add help lines, then docs\"\n"
	if b.String() != want {
		t.Errorf("got\n%s\nwant\n%s", b.String(), want)
	}
}

func TestTableWithNoRowsIsAnEmptyArray(t *testing.T) {
	var b strings.Builder
	axi.Table(&b, "tasks", []string{"id"}, nil)
	if b.String() != "tasks[0]:\n" {
		t.Errorf("got %q", b.String())
	}
}

func TestLinesWritesTheCountAndEachLineAsItIs(t *testing.T) {
	var b strings.Builder
	axi.Lines(&b, "commands", "login [--device]  Sign in, then capture", "version  Print the version")
	want := "commands[2]:\n  login [--device]  Sign in, then capture\n  version  Print the version\n"
	if b.String() != want {
		t.Errorf("got %q", b.String())
	}
}

func TestHelpWritesEachLineAndNothingForNoLines(t *testing.T) {
	var b strings.Builder
	axi.Help(&b)
	axi.Help(&b, "Run `solidtrace runs get <id>` to show one Run", "Run `solidtrace --help`")
	want := "help[2]:\n  Run `solidtrace runs get <id>` to show one Run\n  Run `solidtrace --help`\n"
	if b.String() != want {
		t.Errorf("got %q", b.String())
	}
}

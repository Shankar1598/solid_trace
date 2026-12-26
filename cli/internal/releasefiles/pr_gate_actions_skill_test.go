package main

import (
	"strings"
	"testing"
)

func TestOpenPRSaysEachActionAfterARefusalOfThePRGate(t *testing.T) {
	part := sectionOf(openPRFile(t, "platforms.md"), "When the PR gate refuses")
	for what, want := range map[string]string{
		"the call after the repairs":     "run the same call",
		"when to ask a person":           "refused a second time",
		"the call of a CLI with no flag": "without `--record`",
	} {
		if !strings.Contains(part, want) {
			t.Errorf("the part does not have %s (%q): %q", what, want, part)
		}
	}
}

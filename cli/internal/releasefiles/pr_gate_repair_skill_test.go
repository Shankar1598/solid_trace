package main

import (
	"regexp"
	"strings"
	"testing"
)

func TestOpenPRSaysToWriteTheBodyAgainAfterARepair(t *testing.T) {
	part := sectionOf(openPRFile(t, "platforms.md"), "When the PR gate refuses")
	if !regexp.MustCompile(`(?i)\bsteps?\b[^.\n]*\b6\b`).MatchString(part) {
		t.Errorf("the part does not name step 6, the body, so the PR opens with the body from before the repair: %q", part)
	}
}

func TestOpenPRSaysToWriteTheRecordBeforeTheNeedsAPersonReport(t *testing.T) {
	part := sectionOf(openPRFile(t, "platforms.md"), "When the PR gate refuses")
	finish := strings.Index(part, `solidtrace review record finish "$dir" --pr none`)
	report := strings.Index(part, "solidtrace report --outcome needs-a-person")
	if finish < 0 || report < 0 || finish > report {
		t.Errorf("the part does not write the Review record before the needs-a-person report, which ends the Execution: %q", part)
	}
}

func TestOpenPRSaysWhereARunOfSeveralRepositoriesStartsTheRecord(t *testing.T) {
	for _, l := range strings.Split(openPRFile(t, "repositories.md"), "\n") {
		if strings.Contains(l, "record start") && strings.Contains(l, "Run") {
			return
		}
	}
	t.Error("repositories.md does not say in which repository a Run runs `record start`, whose commit the PR gate compares")
}

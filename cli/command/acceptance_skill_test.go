package command_test

import (
	"os"
	"strings"
	"testing"
)

// The PR body of open-pr shows the tickets, a block for each acceptance
// criterion and the build's decisions as a table, and its Acceptance step
// gives the checker its own file.
func TestTheOpenPRSkillWritesTheTicketsTheCriteriaAndTheDecisions(t *testing.T) {
	data, err := os.ReadFile(openPRSkill)
	if err != nil {
		t.Fatal(err)
	}
	skill := string(data)
	for _, want := range []string{
		"`Tickets: [ACME-12](<url>) (project [Reports](<url>))`",
		"`### AC1: <text>`",
		"    | ID | By | Decision | Why | Notes |\n    |---|---|---|---|---|\n",
		"**Decided during the build:**",
		"as **Acceptance**",
		"Read `${CLAUDE_SKILL_DIR}/acceptance.md`, and follow it.",
		"the `acceptance` line of `solidtrace review models`",
	} {
		if !strings.Contains(skill, want) {
			t.Errorf("open-pr/SKILL.md does not have %q", want)
		}
	}
	if i, j := strings.Index(skill, "**Check these before you merge:**"), strings.Index(skill, "  - **Decided during the build:**"); i < 0 || j < i {
		t.Errorf("Decided during the build does not come after Check these before you merge")
	}
}

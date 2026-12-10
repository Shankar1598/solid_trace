package command_test

import (
	"os"
	"strings"
	"testing"
)

func TestTheOpenPRSkillWritesTheTicketsTheCriteriaAndThePstackSections(t *testing.T) {
	data, err := os.ReadFile(openPRSkill)
	if err != nil {
		t.Fatal(err)
	}
	skill := string(data)
	for _, want := range []string{
		"`Tickets: [ACME-12](<url>) (project [Reports](<url>))`",
		"     | Claim | Test | Failed without the fix | Live | Files |\n",
		"`acceptance` is **Acceptance**",
		"Read `${CLAUDE_SKILL_DIR}/acceptance.md`, and follow it.",
		"the `acceptance` line of `solidtrace review models`",
	} {
		if !strings.Contains(skill, want) {
			t.Errorf("open-pr/SKILL.md does not have %q", want)
		}
	}
	at := -1
	for _, section := range []string{"Why", "What changed", "Scope", "Tradeoffs", "Blast Radius", "Verification"} {
		i := strings.Index(skill, "- **`## "+section+"`**")
		if i <= at {
			t.Errorf("open-pr/SKILL.md does not have the section %s after the one before it", section)
		}
		at = i
	}
}

package review

import (
	"os"
	"strings"
	"testing"
)

// Each example block of findings.md is a block that review block takes,
// so that an agent that copies one gets no refusal.
func TestTheExampleBlocksOfFindingsMdPassCheckBlock(t *testing.T) {
	data, err := os.ReadFile("../plugin/skills/code-review/findings.md")
	if err != nil {
		t.Fatal(err)
	}
	examples := strings.Split(string(data), "solidtrace review block <<'EOF'\n")[1:]
	if len(examples) != 4 {
		t.Fatalf("%d example blocks, want 4: a run, an update, a decision block and an acceptance run", len(examples))
	}
	for i, e := range examples {
		body, _, _ := strings.Cut(e, "\nEOF\n")
		if _, problems := CheckBlock([]byte(body)); len(problems) > 0 {
			t.Errorf("example %d: %v\n%s", i+1, problems, body)
		}
	}
}

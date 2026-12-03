package agenttask_test

import (
	"os"
	"strings"
	"testing"

	"github.com/solidtrace/cli/agenttask"
)

// docs/agent-sessions.md quotes the instruction that the agents get.
func TestTheDocsQuoteTheInstruction(t *testing.T) {
	docs, err := os.ReadFile("../../docs/agent-sessions.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(strings.TrimSuffix(agenttask.Instruction, "\n"), "\n") {
		if !strings.Contains(string(docs), line+"\n") {
			t.Errorf("docs/agent-sessions.md does not have the line %q", line)
		}
	}
}

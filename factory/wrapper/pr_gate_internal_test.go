package wrapper

import (
	"net/http"
	"testing"

	"github.com/solidtrace/cli/dispatcherapi"
)

// A call that the PR gate refuses must not go through the ladder for an
// older Dispatcher: without its new fields, it would hide what is missing.
func TestPRGateAnswersReachTheAgentWithTheirTextAndTheCallGoesOnce(t *testing.T) {
	for name, c := range map[string]struct {
		status int
		text   string
	}{
		"the gate refuses the call": {http.StatusUnprocessableEntity,
			"the PR gate of the Project shop refused this call, so no PR opened. The branch is pushed. " +
				"Do each repair, then run the same solidtrace pr call again.\n" +
				"- undecided: findings are not decided: 1.F1 (No cap). Repair: decide each one with solidtrace review block\n" +
				"- no_check: no clean check passed. Repair: run solidtrace check COMMAND with a clean work tree"},
		"the gate cannot read its facts": {http.StatusServiceUnavailable,
			"the PR gate could not read its facts (the database is locked), so no PR opened. " +
				"Run the same solidtrace pr call again."},
	} {
		t.Run(name, func(t *testing.T) {
			e, d := executionWithScript(t, &fakeBoundary{emptyAfter: 1}, func(string, []byte) (int, any) {
				return c.status, dispatcherapi.Problem{Error: c.text}
			})
			tip := prCheckout(t, e)

			status, body := onSocket(t, e)("/pr", prReviewBody)

			if status != c.status || problemOf(body) != c.text {
				t.Errorf("the agent got %d %s, want %d with the text %q", status, body, c.status, c.text)
			}
			calls := prCalls(t, d)
			if len(calls) != 1 || calls[0]["head_commit"] != tip || calls[0]["review"] == nil {
				t.Errorf("the Dispatcher got the pr calls %v, want one with its head commit and its review facts", calls)
			}
			if pushed := gitRun(t, "-C", e.task.CloneURL, "rev-parse", "refs/heads/"+e.task.Branch); pushed != tip {
				t.Errorf("the forge has %s on the Run's branch, want the pushed tip %s", pushed, tip)
			}
		})
	}
}

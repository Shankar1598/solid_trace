package wrapper_test

import (
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
	"github.com/solidtrace/factory/internal/factorytest"
)

var (
	startedInATerminalLine = regexp.MustCompile(`(?m)^Run (\S+) is queued to start in a terminal\.$`)
	startsInATerminalLine  = regexp.MustCompile(`(?m)^Run (\S+) is taken over\. Its Agent session starts in a terminal ` +
		`on (\S+)\.\nAttach with:\n  (.+)$`)
)

// An interactive start runs no headless agent: the Run's first Execution
// is the person's take-over, and its Agent session starts in the terminal
// with the prompt as its first message.
func TestAnInteractiveStartRunsTheFirstExecutionInATerminalWithThePromptAsTheFirstMessage(t *testing.T) {
	env, ana := newEnv(t)

	got := ana.CLI("start", "--dispatcher", env.URL(), "--project", "shop", "--interactive", "Fix the cart total")
	m := startedInATerminalLine.FindStringSubmatch(got.Stdout)
	if got.Code != 0 || m == nil {
		t.Fatalf("solidtrace start --interactive: exit %d\n%s%s", got.Code, got.Stdout, got.Stderr)
	}
	id := m[1]
	if link := env.SolidTrace.URL() + "/example/runs/" + id; !strings.Contains(got.Stdout, link) {
		t.Errorf("the output has no link %s:\n%s", link, got.Stdout)
	}
	taken := startsInATerminalLine.FindStringSubmatch(got.Stdout)
	if taken == nil || taken[1] != id {
		t.Fatalf("the output has no take-over and attach command:\n%s", got.Stdout)
	}

	run := getRun(t, ana, id)
	if run.State != dispatcherapi.StateTakenOver || run.Reason != "taken over by ana@example.com" || len(run.Executions) != 1 {
		t.Fatalf("the Run is %s (%s) with %d Executions, want taken over by Ana in one Execution", run.State, run.Reason,
			len(run.Executions))
	}
	first := run.Executions[0]
	if first.Form != dispatcherapi.FormInteractive || first.TakenOverBy == nil || first.TakenOverBy.Name != "ana@example.com" ||
		first.VM != taken[2] || first.Attach != taken[3] || first.VM != factorytest.VM(first.ID) {
		t.Errorf("the first Execution %+v is not Ana's take-over on the machine and with the attach command printed:\n%s",
			first, got.Stdout)
	}
	if kinds := eventsOf(env, id, "take_over"); len(kinds) != 1 || kinds[0]["run.started_interactive"] != true {
		t.Errorf("want one take-over event of the interactive start: %v", kinds)
	}

	terminal, err := env.Runner.TakeOver.WaitForTerminal(1, 30*time.Second)
	if err == nil {
		_, err = env.Runner.TakeOver.WaitForScreen(terminal, `"subtype":"init"`, 30*time.Second)
	}
	if err != nil {
		t.Fatalf("%v\nwrapper output:\n%s", err, env.Runner.Fake.Output(first.ID))
	}
	if init := screenInit(t, env.Runner.TakeOver.Screen(terminal)); init["resumed"] != false ||
		init["session_id"] != sessionOf(t, env, id) {
		t.Errorf("the Agent session is %v (resumed %v), want %v started", init["session_id"], init["resumed"],
			sessionOf(t, env, id))
	}
	if _, err := env.Runner.TakeOver.WaitForScreen(terminal, "Done.", 30*time.Second); err != nil {
		t.Errorf("the agent did not answer the prompt: %v", err)
	}
	leave(t, env, terminal)
	if run := waitFor(t, env, ana, id, dispatcherapi.StateWaitingOnPerson); run.Reason != dispatcherapi.ReasonTakeOverNoReport {
		t.Errorf("after the take-over the Run waits on a person with %q", run.Reason)
	}
	transcript := env.SolidTrace.Stored(sessionOf(t, env, id), sessionOf(t, env, id)+".jsonl")
	if !strings.Contains(string(transcript), `"content":"Fix the cart total"`) {
		t.Errorf("the transcript has no prompt:\n%s", transcript)
	}
}

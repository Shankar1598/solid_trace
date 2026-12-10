package wrapper_test

import (
	"strings"
	"testing"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
	"github.com/solidtrace/factory/internal/factorytest"
)

const leftMessage = "ana@example.com left the take-over: continue the task, and report when it is done."

func setStatus(t *testing.T, env *factorytest.Env, terminal, state string) {
	t.Helper()
	if err := env.Runner.TakeOver.SetStatus(terminal, state, env.Clock.Now()); err != nil {
		t.Fatal(err)
	}
	checked(t, env, terminal)
}

func checked(t *testing.T, env *factorytest.Env, terminal string) {
	t.Helper()
	n := env.Runner.TakeOver.Reads(terminal)
	waitUntil(t, "a whole check of the terminal by the wrapper", func() bool {
		return env.Runner.TakeOver.Reads(terminal) >= n+2 || env.Runner.TakeOver.Finished(terminal)
	})
}

func stillTakenOver(t *testing.T, env *factorytest.Env, ana *factorytest.Person, id, terminal, after string) {
	t.Helper()
	checked(t, env, terminal)
	if run := getRun(t, ana, id); run.State != dispatcherapi.StateTakenOver || env.Runner.TakeOver.Finished(terminal) {
		t.Fatalf("after %s the Run is %s (%s): the take-over ended", after, run.State, run.Reason)
	}
}

func idleEnd(t *testing.T, env *factorytest.Env, ana *factorytest.Person, id, terminal, limit string) {
	t.Helper()
	run := waitFor(t, env, ana, id, dispatcherapi.StateDone)
	if len(run.Executions) != 2 || run.Executions[1].Form != dispatcherapi.FormHeadless {
		t.Fatalf("want the take-over, then one headless Execution: %+v", run.Executions)
	}
	want := dispatcherapi.EndHandedBack + ": the take-over was idle for " + limit + " (the idle limit)"
	if got := run.Executions[0].EndReason; got != want {
		t.Errorf("the take-over ended with %q, want %q", got, want)
	}
	if !env.Runner.TakeOver.Finished(terminal) {
		t.Error("the take-over's harness still runs after the idle limit")
	}
	if !transcriptHas(t, env, leftMessage) {
		t.Errorf("the headless Execution's first message does not say %q", leftMessage)
	}
}

func TestATakeOverIdleForTheIdleLimitEndsAsAHandBackAndAHeadlessExecutionContinuesWithTheWorkAndOpensThePR(t *testing.T) {
	env, ana := newEnv(t)
	env.Forge.Push("example/shop", "main", map[string]string{factoryFile(""): "[limits]\nidle = \"5m\""},
		"A short idle limit")
	c := continueFromTerminalToPR(t, env, ana, "echo mine >person.txt", leftMessage,
		func(id, terminal string) {
			setStatus(t, env, terminal, "idle")
			env.Clock.Advance(5*time.Minute - time.Second)
			stillTakenOver(t, env, ana, id, terminal, "4m59s")
			env.Clock.Advance(time.Second)
		})

	want := dispatcherapi.EndHandedBack + ": the take-over was idle for 5m0s (the idle limit)"
	if got := c.run.Executions[0].EndReason; got != want {
		t.Errorf("the take-over ended with %q, want %q", got, want)
	}
	if ev := waitForEvent(t, env, c.id, "hand_back"); ev["actor.kind"] != "dispatcher" ||
		ev["execution.id"] != c.run.Executions[0].ID {
		t.Errorf("the hand_back event: %v", ev)
	}
	prs := env.Forge.PRs("example/shop")
	env.Forge.SetState("example/shop", prs[0].ID, "MERGED")
	env.Clock.Advance(5 * time.Minute)
	env.CheckClosedRuns()
	closed := closedEvent(t, env, c.id, dispatcherapi.StateDone, "merged", "pr_merged")
	expectInterventions(t, closed, 0, map[string]int{})
}

func TestATakeOverThatWorksForLongerThanTheIdleLimitDoesNotEnd(t *testing.T) {
	env, ana := newEnv(t)
	id, terminal := startInTerminal(t, env, ana, "Done.")
	setStatus(t, env, terminal, "working")
	env.Clock.Advance(45 * time.Minute)
	stillTakenOver(t, env, ana, id, terminal, "45 minutes of work")

	env.Runner.Agent(takeTask, initLine(t), done("Continued."), reply, result, waitForEnd)
	setStatus(t, env, terminal, "blocked")
	env.Clock.Advance(29 * time.Minute)
	stillTakenOver(t, env, ana, id, terminal, "29 idle minutes")
	env.Clock.Advance(time.Minute)
	idleEnd(t, env, ana, id, terminal, "30m0s")
}

func TestATurnBetweenTwoReadsOfTheStatusMovesTheStartOfTheIdleTime(t *testing.T) {
	env, ana := newEnv(t)
	id, terminal := startInTerminal(t, env, ana, "Done.")
	setStatus(t, env, terminal, "idle")
	env.Clock.Advance(20 * time.Minute)
	checked(t, env, terminal)
	setStatus(t, env, terminal, "idle")
	env.Clock.Advance(20 * time.Minute)
	stillTakenOver(t, env, ana, id, terminal, "20 minutes after the turn")

	env.Runner.Agent(takeTask, initLine(t), done("Continued."), reply, result, waitForEnd)
	env.Clock.Advance(10 * time.Minute)
	idleEnd(t, env, ana, id, terminal, "30m0s")
}

func TestWithNoStatusATakeOverIsIdleWhenItsTranscriptHasNoNewLineForTheIdleLimit(t *testing.T) {
	env, ana := newEnv(t)
	id, terminal := startInTerminal(t, env, ana, "Done.")
	env.Clock.Advance(20 * time.Minute)
	if err := env.Runner.TakeOver.Type(terminal, "Why does the cart fail?"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the answer", func() bool { return strings.Count(env.Runner.TakeOver.Screen(terminal), "Done.") == 2 })
	checked(t, env, terminal)
	env.Clock.Advance(20 * time.Minute)
	stillTakenOver(t, env, ana, id, terminal, "20 minutes after a new line")

	env.Runner.Agent(takeTask, initLine(t), done("Continued."), reply, result, waitForEnd)
	env.Clock.Advance(10 * time.Minute)
	idleEnd(t, env, ana, id, terminal, "30m0s")
}

func TestATakeOverWithAReportEndsAtTheIdleLimitWithTheReportsOutcome(t *testing.T) {
	env, ana := newEnv(t)
	id, terminal := startInTerminal(t, env, ana, "Done.")
	typeLine(t, env, terminal, `!solidtrace report --outcome done --summary "Fixed by hand." && echo reported`, "reported")
	setStatus(t, env, terminal, "idle")
	env.Clock.Advance(30 * time.Minute)

	run := waitFor(t, env, ana, id, dispatcherapi.StateDone)
	if run.Summary != "Fixed by hand." || len(run.Executions) != 1 {
		t.Errorf("the Run has the summary %q and %d Executions, want the report's summary and the take-over only",
			run.Summary, len(run.Executions))
	}
	want := dispatcherapi.EndTimeout + ": the take-over was idle for 30m0s (the idle limit)"
	if got := run.Executions[0].EndReason; got != want {
		t.Errorf("the take-over ended with %q, want %q", got, want)
	}
	if !env.Runner.TakeOver.Finished(terminal) {
		t.Error("the take-over's harness still runs after the idle limit")
	}
}

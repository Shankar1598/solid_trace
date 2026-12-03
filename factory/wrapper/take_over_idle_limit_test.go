package wrapper_test

import (
	"strings"
	"testing"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
	"github.com/solidtrace/factory/internal/factorytest"
)

// The idle limit of a take-over (T4): a take-over with no work in its
// terminal for the factory file's idle limit ends as a hand-back with the
// message that the person left, and a headless Execution continues.

const leftMessage = "ana@example.com left the take-over: continue the task, and report when it is done."

// setStatus sets the status of the terminal's program, as Claude Code
// reports it to hc, changed now. The wrapper reads it before the clock
// moves.
func setStatus(t *testing.T, env *factorytest.Env, terminal, state string) {
	t.Helper()
	if err := env.Runner.TakeOver.SetStatus(terminal, state, env.Clock.Now()); err != nil {
		t.Fatal(err)
	}
	checked(t, env, terminal)
}

// checked waits until the wrapper did one whole check of the terminal
// after now, or the terminal's program ended. The check is the read of hc
// get, of the clock and of the transcript. A second new read of hc get
// starts after the first check ended, so the first check saw the clock
// before the test moves it. A fixed wait is too short when the wrapper is
// slow, as with -race: the clock then moves before the wrapper starts to
// count the idle time, and the take-over never gets idle.
func checked(t *testing.T, env *factorytest.Env, terminal string) {
	t.Helper()
	n := env.Runner.TakeOver.Reads(terminal)
	waitUntil(t, "a whole check of the terminal by the wrapper", func() bool {
		return env.Runner.TakeOver.Reads(terminal) >= n+2 || env.Runner.TakeOver.Finished(terminal)
	})
}

// stillTakenOver checks that the take-over did not end.
func stillTakenOver(t *testing.T, env *factorytest.Env, ana *factorytest.Person, id, terminal, after string) {
	t.Helper()
	checked(t, env, terminal)
	if run := getRun(t, ana, id); run.State != dispatcherapi.StateTakenOver || env.Runner.TakeOver.Finished(terminal) {
		t.Fatalf("after %s the Run is %s (%s): the take-over ended", after, run.State, run.Reason)
	}
}

// idleEnd checks that the take-over ended as a hand-back at the idle
// limit, and that a headless Execution continued with the message that
// Ana left.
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

// The take-over is idle for the factory file's idle limit: Claude Code's
// status is not working. The take-over ends as a hand-back: the save of
// the work that Ana did not commit, the push and the end call follow, and
// a headless Execution resumes the Agent session with the work and the
// message that Ana left, and opens the PR. The message is no
// intervention.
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

// A long tool call keeps Claude Code's status working: the take-over is
// not idle, also after more than the idle limit. When the status changes
// to idle, the idle limit counts from that change.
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

// A turn that starts and ends between two reads of hc leaves the status
// idle, with a new status_ms: the idle limit counts from that change.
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

// With no status from hc, a new line of the transcript is the work: the
// take-over is idle when its transcript has no new line for the idle
// limit.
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

// A take-over that has a report, which the person left at its prompt, ends
// at the idle limit with the outcome of the report. No headless Execution
// continues it.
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

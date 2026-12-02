package wrapper_test

import (
	"path/filepath"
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
		first.TakenOverBy.ID != ana.Answer.Sub || first.VM != taken[2] || first.Attach != taken[3] ||
		first.VM != factorytest.VM(first.ID) {
		t.Errorf("the first Execution %+v is not Ana's (%s) take-over on the machine and with the attach command "+
			"printed:\n%s", first, ana.Answer.Sub, got.Stdout)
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

// After an interactive start, the Run goes on as after a take-over. The
// push at the end of the take-over is the first push of the Run's branch.
// A message continues the Run: a headless Execution resumes the Agent
// session of the terminal, with the work that the person did not commit,
// and opens the PR. The take-over of the start is not an intervention.
func TestAfterAnInteractiveStartAHeadlessExecutionResumesTheSessionWithTheWorkAndOpensThePR(t *testing.T) {
	env, ana := newEnv(t)
	got := ana.CLI("start", "--dispatcher", env.URL(), "--project", "shop", "--interactive", "Fix the cart total")
	m := startedInATerminalLine.FindStringSubmatch(got.Stdout)
	if got.Code != 0 || m == nil {
		t.Fatalf("solidtrace start --interactive: exit %d\n%s%s", got.Code, got.Stdout, got.Stderr)
	}
	id := m[1]
	if _, ok := env.Forge.Ref("example/shop", "refs/heads/agent/"+id); ok {
		t.Fatalf("the Run's branch is on the forge before the take-over ended")
	}
	terminal, err := env.Runner.TakeOver.WaitForTerminal(1, 30*time.Second)
	if err == nil {
		_, err = env.Runner.TakeOver.WaitForScreen(terminal, `"subtype":"init"`, 30*time.Second)
	}
	if err != nil {
		t.Fatal(err)
	}
	session := sessionOf(t, env, id)
	typeLine(t, env, terminal, "!"+personCommits+" && echo typed", "typed")
	look, seen := lookStep(t, env, "person.txt")
	out := env.Runner.SharedDir("pr-" + filepath.Base(t.TempDir()))
	env.Runner.Agent(takeTask, initLine(t), look, shell("git add person.txt && git commit -q -m 'Add person.txt'"),
		recorded(out, "pr", `solidtrace pr --title "Fix the cart total"`), done("Opened the PR."), reply, result,
		waitForEnd)

	leave(t, env, terminal)
	waitFor(t, env, ana, id, dispatcherapi.StateWaitingOnPerson)
	if got, _ := env.Forge.File("example/shop", "agent/"+id, "cart.txt"); got != "fixed\n" {
		t.Errorf("cart.txt on the Run's branch after the take-over: %q, want the person's commit", got)
	}
	sendContinued(t, env, ana, id, "Open the PR")

	run := waitFor(t, env, ana, id, dispatcherapi.StateDone)
	if len(run.Executions) != 2 || run.Executions[1].Form != dispatcherapi.FormHeadless {
		t.Fatalf("want the take-over, then one headless Execution: %+v", run.Executions)
	}
	// The resume downloads the Agent session that the terminal uploaded.
	if n := env.SolidTrace.Downloads(); n != 1 {
		t.Errorf("%d downloads of the Agent session, want 1: the headless Execution did not resume it", n)
	}
	if started := eventsOf(env, id, "execution_started"); len(started) != 2 || started[1]["agent.session_id"] != session {
		t.Errorf("the headless Execution is not in the Agent session %s of the terminal: %v", session, started)
	}
	if status, file := seen("status"), seen("file-person.txt"); status != "?? person.txt\n" || file != "mine\n" {
		t.Errorf("the headless Execution's checkout: status %q, person.txt %q; want person.txt back, not committed",
			status, file)
	}
	if log := seen("log"); !strings.Contains(log, "Fix the cart") || strings.Contains(log, "WIP") {
		t.Errorf("the branch's history in the headless Execution:\n%s", log)
	}
	if !transcriptHas(t, env, "The work that ana@example.com did not commit in the take-over is back") {
		t.Error("the first message of the headless Execution does not say that the take-over's work is back")
	}
	prs := env.Forge.PRs("example/shop")
	if len(prs) != 1 || prs[0].Source != "agent/"+id || run.PRURL != prs[0].Link {
		t.Fatalf("want the Run's PR from agent/%s, got %+v (Run's PR %q)\npr: %s", id, prs, run.PRURL,
			readRecorded(t, out, "pr"))
	}
	for name, want := range map[string]string{"cart.txt": "fixed\n", "person.txt": "mine\n"} {
		if got, _ := env.Forge.File("example/shop", "agent/"+id, name); got != want {
			t.Errorf("%s on the PR's branch: %q, want %q", name, got, want)
		}
	}

	env.Forge.SetState("example/shop", prs[0].ID, "MERGED")
	env.Clock.Advance(5 * time.Minute)
	env.CheckClosedRuns()
	closed := closedEvent(t, env, id, dispatcherapi.StateDone, "merged", "pr_merged")
	expectInterventions(t, closed, 1, map[string]int{"message": 1, "continue": 1})
}

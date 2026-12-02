package wrapper_test

import (
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
)

var handedBackLine = regexp.MustCompile(`(?m)^Run (\S+) is handed back\. The take-over ends`)

// The hand-back, through the CLI, the Dispatcher and the wrappers: the
// person starts a Run in a terminal, changes a file with no commit, and
// hands the Run back with a message. The hand-back command ends the
// take-over with the save, and a headless Execution resumes the same
// Agent session with the message and the change, and opens the PR.
func TestAHandBackEndsTheTakeOverAndAHeadlessExecutionContinuesWithTheWorkAndOpensThePR(t *testing.T) {
	env, ana := newEnv(t)
	got := ana.CLI("start", "--dispatcher", env.URL(), "--project", "shop", "--interactive", "Fix the cart total")
	m := startedInATerminalLine.FindStringSubmatch(got.Stdout)
	if got.Code != 0 || m == nil {
		t.Fatalf("solidtrace start --interactive: exit %d\n%s%s", got.Code, got.Stdout, got.Stderr)
	}
	id := m[1]
	terminal, err := env.Runner.TakeOver.WaitForTerminal(1, 30*time.Second)
	if err == nil {
		_, err = env.Runner.TakeOver.WaitForScreen(terminal, `"subtype":"init"`, 30*time.Second)
	}
	if err != nil {
		t.Fatal(err)
	}
	session := sessionOf(t, env, id)
	typeLine(t, env, terminal, "!echo mine >person.txt && echo typed", "typed")
	look, seen := lookStep(t, env, "person.txt")
	out := env.Runner.SharedDir("pr-" + filepath.Base(t.TempDir()))
	env.Runner.Agent(takeTask, initLine(t), look, shell("git add person.txt && git commit -q -m 'Add person.txt'"),
		recorded(out, "pr", `solidtrace pr --title "Fix the cart total"`), done("Opened the PR."), reply, result,
		waitForEnd)

	got = ana.CLI("hand-back", "--dispatcher", env.URL(), id, "Open the PR")
	if m := handedBackLine.FindStringSubmatch(got.Stdout); got.Code != 0 || m == nil || m[1] != id {
		t.Fatalf("solidtrace hand-back: exit %d\n%s%s", got.Code, got.Stdout, got.Stderr)
	}

	run := waitFor(t, env, ana, id, dispatcherapi.StateDone)
	if len(run.Executions) != 2 || run.Executions[1].Form != dispatcherapi.FormHeadless {
		t.Fatalf("want the take-over, then one headless Execution: %+v", run.Executions)
	}
	if e := run.Executions[0]; e.EndReason != dispatcherapi.EndHandedBack {
		t.Errorf("the take-over ended with %q, want handed back", e.EndReason)
	}
	if !env.Runner.TakeOver.Finished(terminal) {
		t.Error("the take-over's harness still runs after the hand-back")
	}
	if ev := waitForEvent(t, env, id, "hand_back"); ev["actor.name"] != "ana@example.com" ||
		ev["execution.id"] != run.Executions[0].ID {
		t.Errorf("the hand_back event: %v", ev)
	}
	if started := eventsOf(env, id, "execution_started"); len(started) != 2 || started[1]["agent.session_id"] != session {
		t.Errorf("the headless Execution is not in the Agent session %s of the terminal: %v", session, started)
	}
	if status, file := seen("status"), seen("file-person.txt"); status != "?? person.txt\n" || file != "mine\n" {
		t.Errorf("the headless Execution's checkout: status %q, person.txt %q; want person.txt back, not committed",
			status, file)
	}
	for _, text := range []string{"Open the PR", "The work that ana@example.com did not commit in the take-over is back"} {
		if !transcriptHas(t, env, text) {
			t.Errorf("the headless Execution's first message does not say %q", text)
		}
	}
	prs := env.Forge.PRs("example/shop")
	if len(prs) != 1 || prs[0].Source != "agent/"+id || run.PRURL != prs[0].Link {
		t.Fatalf("want the Run's PR from agent/%s, got %+v (Run's PR %q)\npr: %s", id, prs, run.PRURL,
			readRecorded(t, out, "pr"))
	}
	if got, _ := env.Forge.File("example/shop", "agent/"+id, "person.txt"); got != "mine\n" {
		t.Errorf("person.txt on the PR's branch: %q, want the person's change", got)
	}
	if strings.Contains(seen("log"), "WIP") {
		t.Errorf("a WIP commit is in the branch's history:\n%s", seen("log"))
	}
}

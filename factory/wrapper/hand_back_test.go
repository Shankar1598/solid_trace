package wrapper_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
	"github.com/solidtrace/factory/internal/factorytest"
)

var handedBackLine = regexp.MustCompile(`(?m)^Run (\S+) is handed back\. The take-over ends`)

// continuedRun is a Run that a person started in a terminal, and that a
// headless Execution continued to its PR after the take-over ended.
type continuedRun struct {
	env      *factorytest.Env
	ana      *factorytest.Person
	id       string
	terminal string
	run      dispatcherapi.Run
	// seen is the headless agent's look at its checkout (lookStep).
	seen func(name string) string
}

// startInteractive starts a Run in a terminal for Ana, and gives its id.
func startInteractive(t *testing.T, env *factorytest.Env, ana *factorytest.Person) string {
	t.Helper()
	got := ana.CLI("start", "--dispatcher", env.URL(), "--project", "shop", "--interactive", "Fix the cart total")
	m := startedInATerminalLine.FindStringSubmatch(got.Stdout)
	if got.Code != 0 || m == nil {
		t.Fatalf("solidtrace start --interactive: exit %d\n%s%s", got.Code, got.Stdout, got.Stderr)
	}
	return m[1]
}

// startInTerminal starts a Run in a terminal for Ana, and gives the Run's
// id and the terminal, when the harness's screen shows screen.
func startInTerminal(t *testing.T, env *factorytest.Env, ana *factorytest.Person, screen string) (id, terminal string) {
	t.Helper()
	id = startInteractive(t, env, ana)
	terminal, err := env.Runner.TakeOver.WaitForTerminal(1, 30*time.Second)
	if err == nil {
		_, err = env.Runner.TakeOver.WaitForScreen(terminal, screen, 30*time.Second)
	}
	if err != nil {
		t.Fatal(err)
	}
	return id, terminal
}

// continueFromTerminalToPR starts a Run in a terminal, where the person
// types typed. typed makes person.txt, and does not commit it. end ends
// the take-over, and gives the message to the agent. The headless
// Execution after it commits person.txt and opens the PR. The function
// checks that the headless Execution resumes the Agent session of the
// terminal with person.txt back and not committed, and with the message.
// It also checks that the Run is done with its PR, from its branch, with
// person.txt.
func continueFromTerminalToPR(t *testing.T, env *factorytest.Env, ana *factorytest.Person, typed, message string,
	end func(env *factorytest.Env, ana *factorytest.Person, id, terminal string)) continuedRun {
	t.Helper()
	id, terminal := startInTerminal(t, env, ana, `"subtype":"init"`)
	if _, ok := env.Forge.Ref("example/shop", "refs/heads/agent/"+id); ok {
		t.Fatalf("the Run's branch is on the forge before the take-over ended")
	}
	session := sessionOf(t, env, id)
	typeLine(t, env, terminal, "!"+typed+" && echo typed", "typed")
	look, seen := lookStep(t, env, "person.txt")
	out := env.Runner.SharedDir("pr-" + filepath.Base(t.TempDir()))
	env.Runner.Agent(takeTask, initLine(t), look, shell("git add person.txt && git commit -q -m 'Add person.txt'"),
		recorded(out, "pr", `solidtrace pr --title "Fix the cart total"`), done("Opened the PR."), reply, result,
		waitForEnd)

	end(env, ana, id, terminal)

	run := waitFor(t, env, ana, id, dispatcherapi.StateDone)
	if len(run.Executions) != 2 || run.Executions[1].Form != dispatcherapi.FormHeadless {
		t.Fatalf("want the take-over, then one headless Execution: %+v", run.Executions)
	}
	if started := eventsOf(env, id, "execution_started"); len(started) != 2 || started[1]["agent.session_id"] != session {
		t.Errorf("the headless Execution is not in the Agent session %s of the terminal: %v", session, started)
	}
	if status, file := seen("status"), seen("file-person.txt"); status != "?? person.txt\n" || file != "mine\n" {
		t.Errorf("the headless Execution's checkout: status %q, person.txt %q; want person.txt back, not committed",
			status, file)
	}
	if strings.Contains(seen("log"), "WIP") {
		t.Errorf("a WIP commit is in the branch's history:\n%s", seen("log"))
	}
	for _, text := range []string{message, "The work that ana@example.com did not commit in the take-over is back"} {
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
	return continuedRun{env: env, ana: ana, id: id, terminal: terminal, run: run, seen: seen}
}

// handBack hands the Run back with message through the CLI.
func handBack(t *testing.T, env *factorytest.Env, ana *factorytest.Person, id, message string) {
	t.Helper()
	got := ana.CLI("hand-back", "--dispatcher", env.URL(), id, message)
	if m := handedBackLine.FindStringSubmatch(got.Stdout); got.Code != 0 || m == nil || m[1] != id {
		t.Fatalf("solidtrace hand-back: exit %d\n%s%s", got.Code, got.Stdout, got.Stderr)
	}
}

// The hand-back, through the CLI, the Dispatcher and the wrappers: the
// person starts a Run in a terminal, changes a file with no commit, and
// hands the Run back with a message. The hand-back command ends the
// take-over with the save, and a headless Execution resumes the same
// Agent session with the message and the change, and opens the PR.
func TestAHandBackEndsTheTakeOverAndAHeadlessExecutionContinuesWithTheWorkAndOpensThePR(t *testing.T) {
	env, ana := newEnv(t)
	c := continueFromTerminalToPR(t, env, ana, "echo mine >person.txt", "Open the PR",
		func(env *factorytest.Env, ana *factorytest.Person, id, _ string) {
			handBack(t, env, ana, id, "Open the PR")
		})

	if e := c.run.Executions[0]; e.EndReason != dispatcherapi.EndHandedBack {
		t.Errorf("the take-over ended with %q, want handed back", e.EndReason)
	}
	if !c.env.Runner.TakeOver.Finished(c.terminal) {
		t.Error("the take-over's harness still runs after the hand-back")
	}
	if ev := waitForEvent(t, c.env, c.id, "hand_back"); ev["actor.name"] != "ana@example.com" ||
		ev["execution.id"] != c.run.Executions[0].ID {
		t.Errorf("the hand_back event: %v", ev)
	}
}

// A hand-back that comes while the take-over's setup runs waits for the
// terminal. An end of the setup would save nothing, so the work that the
// checkout has would go with the machine. The terminal starts, then the
// hand-back ends the take-over, and a headless Execution continues.
func TestAHandBackDuringTheTakeOversSetupWaitsForTheTerminal(t *testing.T) {
	env, ana := newEnv(t)
	dir := env.Runner.SharedDir("setup-" + filepath.Base(t.TempDir()))
	waiting, release := filepath.Join(dir, "waiting"), filepath.Join(dir, "release")
	env.Forge.Push("example/shop", "main", map[string]string{factoryFile(""): `setup = "touch ` + waiting +
		` && while [ ! -e ` + release + ` ]; do sleep 0.1; done"`}, "A setup command that waits")
	id := startInteractive(t, env, ana)
	waitUntil(t, "the setup command", func() bool {
		_, err := os.Stat(waiting)
		return err == nil
	})
	env.Runner.Agent(takeTask, initLine(t), done("Continued."), reply, result, waitForEnd)

	handBack(t, env, ana, id, "Go on")
	if err := os.WriteFile(release, nil, 0o644); err != nil {
		t.Fatal(err)
	}

	terminal, err := env.Runner.TakeOver.WaitForTerminal(1, 30*time.Second)
	if err != nil {
		t.Fatalf("the take-over's terminal did not start after its setup: %v", err)
	}
	run := waitFor(t, env, ana, id, dispatcherapi.StateDone)
	if len(run.Executions) != 2 || run.Executions[0].EndReason != dispatcherapi.EndHandedBack ||
		run.Executions[1].Form != dispatcherapi.FormHeadless {
		t.Fatalf("want the take-over that ended handed back, then one headless Execution: %+v", run.Executions)
	}
	if !env.Runner.TakeOver.Finished(terminal) {
		t.Error("the take-over's harness still runs after the hand-back")
	}
}

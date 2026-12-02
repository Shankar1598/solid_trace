package wrapper_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
	"github.com/solidtrace/factory/internal/factorytest"
)

// The save at the end of a take-over and its restore in the Run's next
// Execution, through the Dispatcher, the wrappers and the fake Forge.

// takeOverWith takes a running Run over as ana, and runs command in the
// take-over's terminal as the person.
func takeOverWith(t *testing.T, env *factorytest.Env, ana *factorytest.Person, command string) (id, terminal string) {
	t.Helper()
	id = inToolCallRun(t, env, ana)
	takeOverCLI(t, env, ana, id)
	_, terminal = takeOverTerminal(t, env, ana, id)
	typeLine(t, env, terminal, "!"+command+" && echo typed", "typed")
	return id, terminal
}

func TestTheWorkThatAPersonDidNotCommitInATakeOverIsBackInTheNextExecution(t *testing.T) {
	env, ana := newEnv(t)
	id, terminal := takeOverWith(t, env, ana,
		"echo changed >>README.md && echo mine >person.txt && head -c 6000000 /dev/zero >big.bin")
	look, seen := lookStep(t, env, "README.md", "person.txt")
	env.Runner.Agent(takeTask, initLine(t), look, done("Added the test."), reply, result, waitForEnd)
	send(t, env, ana, id, "Add a test for the cart")

	leave(t, env, terminal)

	waitFor(t, env, ana, id, dispatcherapi.StateDone)
	if got, want := seen("status"), " M README.md\n?? person.txt\n"; got != want {
		t.Errorf("the status of the next Execution:\n%s\nwant:\n%s", got, want)
	}
	for name, want := range map[string]string{"README.md": "# example/shop\nchanged\n", "person.txt": "mine\n"} {
		if got := seen("file-" + name); got != want {
			t.Errorf("%s in the next Execution: %q, want %q", name, got, want)
		}
	}
	if log := seen("log"); strings.Contains(log, "WIP") {
		t.Errorf("a WIP commit is in the branch's history:\n%s", log)
	}
	for _, text := range []string{"the take-over of this Run by ana@example.com ended",
		"The work that ana@example.com did not commit in the take-over is back", "big.bin", goneWords} {
		if !transcriptHas(t, env, text) {
			t.Errorf("the first message of the next Execution does not say %q", text)
		}
	}
	if transcriptHas(t, env, "machine of this Run's last Execution") {
		t.Error("the first message after a take-over says that a machine went")
	}
}

// A take-over that changed nothing makes no save, and the next Execution
// gets no note.
func TestATakeOverWithNoChangeSavesNothing(t *testing.T) {
	env, ana := newEnv(t)
	id, terminal := takeOverWith(t, env, ana, "true")
	look, seen := lookStep(t, env)
	env.Runner.Agent(takeTask, initLine(t), look, done("Added the test."), reply, result, waitForEnd)
	send(t, env, ana, id, "Add a test for the cart")

	leave(t, env, terminal)

	waitFor(t, env, ana, id, dispatcherapi.StateDone)
	if status := seen("status"); status != "" {
		t.Errorf("the status of the next Execution:\n%s", status)
	}
	if wip, ok := env.Forge.Ref("example/shop", "refs/agent-wip/"+id); ok {
		t.Errorf("a take-over with no change saved %s", wip)
	}
	for _, text := range []string{"take-over of this Run", "No saved work is back"} {
		if transcriptHas(t, env, text) {
			t.Errorf("the first message of the next Execution says %q", text)
		}
	}
}

// A person's push to the Run's branch after the take-over's save wins:
// the next Execution starts from the branch, and the first message says
// where the saved work is.
func TestAPersonsPushAfterTheTakeOversSaveWinsOverTheSavedWork(t *testing.T) {
	env, ana := newEnv(t)
	id, terminal := takeOverWith(t, env, ana, "echo mine >person.txt")
	look, seen := lookStep(t, env, "person.txt", "other.txt")
	env.Runner.Agent(takeTask, initLine(t), look, done("Added the test."), reply, result, waitForEnd)
	env.Runner.HoldMachines()
	send(t, env, ana, id, "Add a test for the cart")

	leave(t, env, terminal)
	ref := "refs/agent-wip/" + id
	wip := wipRefOf(t, env, ref, "")
	waitForRestart(t, env, ana, id)
	pushed := env.Forge.Push("example/shop", "agent/"+id, map[string]string{"other.txt": "theirs\n"}, "A person's fix")
	env.Runner.GiveMachines()

	waitFor(t, env, ana, id, dispatcherapi.StateDone)
	if head := strings.TrimSpace(seen("head")); head != pushed {
		t.Errorf("HEAD of the next Execution is %s, want the person's push %s", head, pushed)
	}
	if status, file := seen("status"), seen("file-person.txt"); status != "" || file != "" {
		t.Errorf("the saved work went into the checkout over the person's push: status %q, person.txt %q", status, file)
	}
	if got, _ := env.Forge.Ref("example/shop", ref+"-kept"); got != wip {
		t.Errorf("%s-kept on the Forge is %q, want the save %s", ref, got, wip)
	}
	for _, text := range []string{"take-over of this Run", "a person pushed", wip} {
		if !transcriptHas(t, env, text) {
			t.Errorf("the first message does not say %q", text)
		}
	}
}

// The Execution after a take-over loses its machine before it saves: the
// Execution after it restores the take-over's save, the newest save.
func TestALostMachineAfterATakeOverRestoresTheTakeOversSave(t *testing.T) {
	env, ana := newEnv(t)
	id, terminal := takeOverWith(t, env, ana, "echo mine >person.txt")
	env.Runner.Agent(takeTask, initLine(t), waitForever(t, env))
	look, seen := lookStep(t, env, "person.txt")
	env.Runner.Agent(takeTask, initLine(t), look, done("Added the test."), reply, result, waitForEnd)
	send(t, env, ana, id, "Add a test for the cart")
	leave(t, env, terminal)

	if err := env.Runner.Fake.LoseMachine(runningExecution(t, ana, id, 3)); err != nil {
		t.Fatal(err)
	}

	waitFor(t, env, ana, id, dispatcherapi.StateDone)
	if got := seen("file-person.txt"); got != "mine\n" {
		t.Errorf("person.txt after the lost machine: %q", got)
	}
	for _, text := range []string{"was lost with no notice", "at the end of the take-over"} {
		if !transcriptHas(t, env, text) {
			t.Errorf("the first message after the lost machine does not say %q", text)
		}
	}
}

// A take-over of a Run that waits on a person after a take-over starts on
// a new machine with the first take-over's save, and saves its own work at
// its end.
func TestASecondTakeOverGetsTheFirstTakeOversSaveAndSavesItsOwnWork(t *testing.T) {
	env, ana := newEnv(t)
	id, first := takeOverWith(t, env, ana, "echo mine >person.txt")
	leave(t, env, first)
	waitFor(t, env, ana, id, dispatcherapi.StateWaitingOnPerson)

	takeOverIdleCLI(t, env, ana, id)
	takeOverRuns(t, env, ana, id)
	second, err := env.Runner.TakeOver.WaitForTerminal(2, 30*time.Second)
	if err == nil {
		_, err = env.Runner.TakeOver.WaitForScreen(second, `"subtype":"init"`, 30*time.Second)
	}
	if err != nil {
		t.Fatal(err)
	}
	screen := typeLine(t, env, second, "!cat person.txt && echo more >>person.txt && echo typed", "typed")
	if !strings.Contains(screen, "mine") {
		t.Errorf("the second take-over's checkout has no person.txt of the first:\n%s", screen)
	}
	look, seen := lookStep(t, env, "person.txt")
	env.Runner.Agent(takeTask, initLine(t), look, done("Added the test."), reply, result, waitForEnd)
	send(t, env, ana, id, "Add a test for the cart")

	leave(t, env, second)

	waitFor(t, env, ana, id, dispatcherapi.StateDone)
	if got := seen("file-person.txt"); got != "mine\nmore\n" {
		t.Errorf("person.txt after the second take-over: %q", got)
	}
}

// personCommits is the person's commit of cart.txt in the take-over's
// terminal, and a change after it that the person does not commit.
const personCommits = "echo fixed >cart.txt && git add cart.txt && git commit -q -m 'Fix the cart' && echo mine >person.txt"

// A push to the Run's branch during a take-over makes the push of the
// person's commit at its end fail. The WIP ref keeps the save at the end,
// which has the commit: the push does not replace it with the branch's
// tip. The next Execution finds the save, and the other push wins.
func TestAFailedPushAtTheEndOfATakeOverKeepsTheSave(t *testing.T) {
	env, ana := newEnv(t)
	id, terminal := takeOverWith(t, env, ana, personCommits)
	theirs := env.Forge.Push("example/shop", "agent/"+id, map[string]string{"other.txt": "theirs\n"}, "A person's fix")
	look, seen := lookStep(t, env, "person.txt", "other.txt")
	env.Runner.Agent(takeTask, initLine(t), look, done("Added the test."), reply, result, waitForEnd)
	env.Runner.HoldMachines()
	send(t, env, ana, id, "Add a test for the cart")

	leave(t, env, terminal)
	run := waitForRestart(t, env, ana, id)
	ref := "refs/agent-wip/" + id
	wip, _ := env.Forge.Ref("example/shop", ref)
	if reason := wipReason(t, env, wip, id, run.Executions[1].ID); reason != dispatcherapi.TakeOverEnded {
		t.Errorf("%s has the reason %q, want the save at the end of the take-over", ref, reason)
	}
	for name, want := range map[string]string{"cart.txt": "fixed\n", "person.txt": "mine\n"} {
		if got, _ := env.Forge.File("example/shop", wip, name); got != want {
			t.Errorf("%s in the save: %q, want %q", name, got, want)
		}
	}
	if got := run.Executions[1].EndReason; !strings.Contains(got, "its commits are in the work-in-progress save") {
		t.Errorf("the take-over ended with %q, want the failed push", got)
	}
	env.Runner.GiveMachines()

	waitFor(t, env, ana, id, dispatcherapi.StateDone)
	if head := strings.TrimSpace(seen("head")); head != theirs {
		t.Errorf("HEAD of the next Execution is %s, want the other push %s", head, theirs)
	}
	if got, _ := env.Forge.Ref("example/shop", ref+"-kept"); got != wip {
		t.Errorf("%s-kept on the Forge is %q, want the save %s", ref, got, wip)
	}
	for _, text := range []string{"a person pushed", wip} {
		if !transcriptHas(t, env, text) {
			t.Errorf("the first message does not say %q", text)
		}
	}
}

// A forge that refuses the save at the end of a take-over: the end call
// says so, and the push of the person's commit still goes.
func TestAFailedSaveAtTheEndOfATakeOverIsInTheEndAndThePushStillGoes(t *testing.T) {
	env, ana := newEnv(t)
	id, terminal := takeOverWith(t, env, ana, personCommits)
	env.Forge.RefuseRefsOutsideBranches("example/shop")

	leave(t, env, terminal)

	run := waitFor(t, env, ana, id, dispatcherapi.StateWaitingOnPerson)
	if got := run.Executions[1].EndReason; !strings.Contains(got, "the save of the take-over's work that was not committed failed") {
		t.Errorf("the take-over ended with %q, want the failed save", got)
	}
	if got, _ := env.Forge.File("example/shop", "agent/"+id, "cart.txt"); got != "fixed\n" {
		t.Errorf("cart.txt on the Run's branch: %q, want the person's commit", got)
	}
}

// A take-over that ends before its terminal starts saves nothing: the WIP
// ref keeps the save that its setup restored, and the end call has no
// failed save.
func TestATakeOverThatEndsInItsSetupSavesNothing(t *testing.T) {
	env, ana := newEnv(t)
	id, first := takeOverWith(t, env, ana, "echo mine >person.txt")
	leave(t, env, first)
	waitFor(t, env, ana, id, dispatcherapi.StateWaitingOnPerson)
	ref := "refs/agent-wip/" + id
	wip, _ := env.Forge.Ref("example/shop", ref)
	// The setup command of the second take-over waits until the stop.
	waiting := filepath.Join(env.Runner.SharedDir("setup-"+filepath.Base(t.TempDir())), "waiting")
	env.Forge.Push("example/shop", "main", map[string]string{factoryFile(""): `setup = "touch ` + waiting + ` && sleep 300"`},
		"A setup command")

	takeOverIdleCLI(t, env, ana, id)
	waitUntil(t, "the setup command", func() bool {
		_, err := os.Stat(waiting)
		return err == nil
	})
	if got := ana.CLI("stop", "--dispatcher", env.URL(), id); got.Code != 0 {
		t.Fatalf("solidtrace stop: exit %d: %s", got.Code, got.Stderr)
	}

	run := waitFor(t, env, ana, id, dispatcherapi.StateStopped)
	if got := run.Executions[2].EndReason; got != dispatcherapi.EndStopped {
		t.Errorf("the second take-over ended with %q, want %q", got, dispatcherapi.EndStopped)
	}
	if got, _ := env.Forge.Ref("example/shop", ref); got != wip {
		t.Errorf("%s is %s, want the first take-over's save %s", ref, got, wip)
	}
}

// A take-over whose setup made no checkout saves nothing, and the end
// call has no failed save.
func TestATakeOverWithNoCheckoutSavesNothing(t *testing.T) {
	env, ana := newEnv(t)
	env.Runner.Agent(takeTask, initLine(t), done("Fixed."), reply, result, waitForEnd)
	id := start(t, env, ana, "Fix the cart")
	waitFor(t, env, ana, id, dispatcherapi.StateDone)
	env.Forge.RefuseGit("example/shop")

	takeOverIdleCLI(t, env, ana, id)

	run := waitFor(t, env, ana, id, dispatcherapi.StateWaitingOnPerson)
	got := run.Executions[1].EndReason
	if !strings.HasPrefix(got, dispatcherapi.EndSetupFailed) || strings.Contains(got, "save") {
		t.Errorf("the take-over ended with %q, want a failed setup and no failed save", got)
	}
}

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
		"The work that was not committed at the end of the take-over by ana@example.com is back", "big.bin", goneWords} {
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
// says so, and the push of the person's commit still goes. The first
// message of the next Execution says that the work is not back.
func TestAFailedSaveAtTheEndOfATakeOverIsInTheEndAndInTheFirstMessageAndThePushStillGoes(t *testing.T) {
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
	look, seen := lookStep(t, env, "cart.txt", "person.txt")
	env.Runner.Agent(takeTask, initLine(t), look, done("Added the test."), reply, result, waitForEnd)
	sendContinued(t, env, ana, id, "Add a test for the cart")
	waitFor(t, env, ana, id, dispatcherapi.StateDone)
	if got := seen("file-cart.txt"); got != "fixed\n" {
		t.Errorf("cart.txt in the next Execution: %q, want the person's commit", got)
	}
	if !transcriptHas(t, env, "No saved work is back: the save at the end of the take-over failed") {
		t.Errorf("person.txt is %q, and the first message does not say that it is not back", seen("file-person.txt"))
	}
}

// setupThatWaitsOnce pushes a factory file whose setup command waits at
// its first run only. It gives a wait until that run waits.
func setupThatWaitsOnce(t *testing.T, env *factorytest.Env) (waits func()) {
	t.Helper()
	waiting := filepath.Join(env.Runner.SharedDir("setup-"+filepath.Base(t.TempDir())), "waiting")
	env.Forge.Push("example/shop", "main", map[string]string{
		factoryFile(""): `setup = "test -e ` + waiting + ` || { touch ` + waiting + ` && sleep 300; }"`,
	}, "A setup command")
	return func() {
		t.Helper()
		waitUntil(t, "the setup command", func() bool {
			_, err := os.Stat(waiting)
			return err == nil
		})
	}
}

// stopInTheSetup stops the Run while the setup command of its Execution n
// waits, and checks that the Execution ended so.
func stopInTheSetup(t *testing.T, env *factorytest.Env, ana *factorytest.Person, id string, n int) {
	t.Helper()
	if got := ana.CLI("stop", "--dispatcher", env.URL(), id); got.Code != 0 {
		t.Fatalf("solidtrace stop: exit %d: %s", got.Code, got.Stderr)
	}
	waitUntil(t, "the end of the stopped Execution", func() bool {
		executions := getRun(t, ana, id).Executions
		return len(executions) == n && executions[n-1].State == dispatcherapi.ExecutionEnded
	})
	if got := getRun(t, ana, id).Executions[n-1].EndReason; got != dispatcherapi.EndStopped {
		t.Errorf("the Execution that was stopped in its setup ended with %q, want %q", got, dispatcherapi.EndStopped)
	}
}

// expectThePersonsFileBack sends a message to the stopped Run, and checks
// that its next Execution has the work of the take-over.
func expectThePersonsFileBack(t *testing.T, env *factorytest.Env, ana *factorytest.Person, id string) {
	t.Helper()
	look, seen := lookStep(t, env, "person.txt")
	env.Runner.Agent(takeTask, initLine(t), look, done("Added the test."), reply, result, waitForEnd)
	sendContinued(t, env, ana, id, "Add a test for the cart")
	waitFor(t, env, ana, id, dispatcherapi.StateDone)
	if got := seen("file-person.txt"); got != "mine\n" {
		t.Errorf("person.txt in the next Execution: %q, want the work of the take-over", got)
	}
}

// A take-over that ends before its terminal starts saves nothing: the WIP
// ref keeps the save that its setup restored, and the end call has no
// failed save. The next Execution restores that save.
func TestATakeOverThatEndsInItsSetupSavesNothingAndTheNextExecutionRestoresTheSaveBefore(t *testing.T) {
	env, ana := newEnv(t)
	id, first := takeOverWith(t, env, ana, "echo mine >person.txt")
	leave(t, env, first)
	waitFor(t, env, ana, id, dispatcherapi.StateWaitingOnPerson)
	ref := "refs/agent-wip/" + id
	wip, _ := env.Forge.Ref("example/shop", ref)
	setupWaits := setupThatWaitsOnce(t, env)

	takeOverIdleCLI(t, env, ana, id)
	setupWaits()
	stopInTheSetup(t, env, ana, id, 3)

	if got, _ := env.Forge.Ref("example/shop", ref); got != wip {
		t.Errorf("%s is %s, want the first take-over's save %s", ref, got, wip)
	}
	expectThePersonsFileBack(t, env, ana, id)
}

// A headless Execution that is stopped in its setup did no work: the
// Execution after it restores the save of the take-over before.
func TestAStopInTheSetupAfterAHandBackKeepsTheWorkOfTheTakeOver(t *testing.T) {
	env, ana := newEnv(t)
	id, _ := takeOverWith(t, env, ana, "echo mine >person.txt")
	setupWaits := setupThatWaitsOnce(t, env)

	handBack(t, env, ana, id, "Go on")
	setupWaits()
	stopInTheSetup(t, env, ana, id, 3)

	expectThePersonsFileBack(t, env, ana, id)
}

// A take-over of a headless Execution in its setup gets the save of the
// take-over before, and saves the work of both at its end.
func TestATakeOverInTheSetupAfterAHandBackGetsTheWorkOfTheTakeOverBefore(t *testing.T) {
	env, ana := newEnv(t)
	id, _ := takeOverWith(t, env, ana, "echo mine >person.txt")
	setupWaits := setupThatWaitsOnce(t, env)

	handBack(t, env, ana, id, "Go on")
	setupWaits()
	takeOverCLI(t, env, ana, id)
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
	leave(t, env, second)
	waitUntil(t, "the end of the second take-over", func() bool {
		executions := getRun(t, ana, id).Executions
		return len(executions) >= 4 && executions[3].State == dispatcherapi.ExecutionEnded
	})
	wip, _ := env.Forge.Ref("example/shop", "refs/agent-wip/"+id)
	if got, _ := env.Forge.File("example/shop", wip, "person.txt"); got != "mine\nmore\n" {
		t.Errorf("person.txt in the second take-over's save: %q", got)
	}
}

// A take-over of a running Run whose terminal does not start saves the
// headless agent's work in the kept checkout, and the next Execution
// restores it.
func TestTheWorkOfTheAgentIsBackAfterATakeOverWhoseTerminalDoesNotStart(t *testing.T) {
	env, ana := newEnv(t)
	step, stepped := agentShell(t, env, "echo agent >agent.txt")
	env.Runner.Agent(takeTask, initLine(t), step, inToolCall, interrupted, thenEOF)
	id := start(t, env, ana, "Fix the cart")
	stepped()
	dir := env.Runner.TakeOver.Dir()
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o777) })

	takeOverCLI(t, env, ana, id)
	run := waitFor(t, env, ana, id, dispatcherapi.StateWaitingOnPerson)

	if got := run.Executions[1].EndReason; !strings.HasPrefix(got, dispatcherapi.EndSetupFailed) {
		t.Fatalf("the take-over ended with %q, want a failed setup", got)
	}
	look, seen := lookStep(t, env, "agent.txt")
	env.Runner.Agent(takeTask, initLine(t), look, done("Added the test."), reply, result, waitForEnd)
	sendContinued(t, env, ana, id, "Add a test for the cart")
	waitFor(t, env, ana, id, dispatcherapi.StateDone)
	if got := seen("file-agent.txt"); got != "agent\n" {
		t.Errorf("agent.txt in the next Execution: %q, want the headless agent's work", got)
	}
}

// With no push of a person after the save, the work comes back also when
// the remote branch has commits that HEAD at the save does not have: the
// person amended a pushed commit, or left HEAD on another branch. The
// first message names the remote branch to merge.
func TestTheWorkIsBackWhenTheRemoteBranchHasOnlyOtherCommitsOfTheTakeOver(t *testing.T) {
	const commit = "echo fixed >cart.txt && git add cart.txt && git commit -q -m 'Fix the cart' && "
	for name, command := range map[string]string{
		"an amended commit that was pushed": commit + "git push -q && git commit -q --amend -m 'Fix the cart total' && " +
			"echo mine >person.txt",
		"HEAD on another branch": commit + "git checkout -q -b try origin/main && echo mine >person.txt",
	} {
		t.Run(name, func(t *testing.T) {
			env, ana := newEnv(t)
			id, terminal := takeOverWith(t, env, ana, command)
			look, seen := lookStep(t, env, "person.txt")
			env.Runner.Agent(takeTask, initLine(t), look, done("Added the test."), reply, result, waitForEnd)
			send(t, env, ana, id, "Add a test for the cart")

			leave(t, env, terminal)

			waitFor(t, env, ana, id, dispatcherapi.StateDone)
			if status, file := seen("status"), seen("file-person.txt"); status != "?? person.txt\n" || file != "mine\n" {
				t.Errorf("the next Execution's checkout: status %q, person.txt %q; want person.txt back", status, file)
			}
			if got, _ := env.Forge.File("example/shop", "agent/"+id, "cart.txt"); got != "fixed\n" {
				t.Errorf("cart.txt on the Run's branch: %q, want the pushed commit", got)
			}
			if transcriptHas(t, env, "a person pushed") ||
				!transcriptHas(t, env, "Merge origin/agent/"+id+" before you open the PR") {
				t.Errorf("the first message says that a person pushed, or does not name the branch to merge")
			}
		})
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

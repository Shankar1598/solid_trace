package wrapper_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
	"github.com/solidtrace/factory/internal/factorytest"
)

func TestADevEnvironmentKeepsItsCheckoutOnAVMThatCameBack(t *testing.T) {
	env, ana := environmentEnv(t, "[environment]\n"+`setup = "echo run >> \"$HOME/setups.txt\""`+"\n")
	id, terminal := startEnvironment(t, env, ana)
	first := getRun(t, ana, id).Executions[0].ID
	typeLine(t, env, terminal, `echo changed > app.txt && echo data > "$HOME/data.txt" && echo done-1`, "done-1")

	if err := env.Runner.Fake.LoseMachine(first); err != nil {
		t.Fatal(err)
	}
	second, err := env.Runner.TakeOver.WaitForTerminal(2, 30*time.Second)
	if err != nil {
		t.Fatalf("no new shell after the VM came back: %v\n%s", err, env.Logs())
	}
	run := getRun(t, ana, id)
	if len(run.Executions) != 2 || run.State != dispatcherapi.StateTakenOver {
		t.Fatalf("the dev environment is %s with %d Executions, want taken over with 2", run.State,
			len(run.Executions))
	}
	next := run.Executions[1].ID
	checkout := filepath.Join(env.Runner.Workspace(next), "bitbucket.org", "example", "shop")
	if b, err := os.ReadFile(filepath.Join(checkout, "app.txt")); err != nil || string(b) != "changed\n" {
		t.Errorf("the checkout on the VM that came back has app.txt %q (%v), want the change", b, err)
	}
	home := env.Runner.Home(next)
	if b, err := os.ReadFile(filepath.Join(home, "data.txt")); err != nil || string(b) != "data\n" {
		t.Errorf("the home on the VM that came back has data.txt %q (%v), want the data", b, err)
	}
	if b, err := os.ReadFile(filepath.Join(home, "setups.txt")); err != nil || string(b) != "run\nrun\n" {
		t.Errorf("the setup command ran %q (%v), want twice", b, err)
	}
	if out := env.Runner.Fake.Output(next); !strings.Contains(out, "the VM came back: the wrapper keeps the checkout") {
		t.Errorf("the wrapper on the VM that came back did not keep the checkout:\n%s", out)
	}
	var argv []string
	b, _ := os.ReadFile(filepath.Join(env.Runner.TakeOver.Dir(), second, "argv"))
	if json.Unmarshal(b, &argv) != nil || !strings.Contains(strings.Join(argv, " "),
		"SolidTrace: this VM was lost (machine lost at ") {
		t.Errorf("the new shell runs %q, want the line that says that the VM came back", argv)
	}
	typeLine(t, env, second, "cat app.txt && echo done-2", "done-2")
}

func TestACheckoutThatIsNotCompleteIsNotKept(t *testing.T) {
	env, ana := environmentEnv(t, "[environment]\n")
	id, terminal := startEnvironment(t, env, ana)
	first := getRun(t, ana, id).Executions[0].ID
	typeLine(t, env, terminal, `echo changed > app.txt && git config --local --unset factory.run && echo done-1`,
		"done-1")
	if err := env.Runner.Fake.LoseMachine(first); err != nil {
		t.Fatal(err)
	}
	if _, err := env.Runner.TakeOver.WaitForTerminal(2, 30*time.Second); err != nil {
		t.Fatalf("no new shell after the VM came back: %v\n%s", err, env.Logs())
	}
	next := getRun(t, ana, id).Executions[1].ID
	if out := env.Runner.Fake.Output(next); !strings.Contains(out, "has no mark of a Run: the wrapper moved it to") {
		t.Errorf("the wrapper kept a checkout that is not complete:\n%s", out)
	}
	checkout := filepath.Join(env.Runner.Workspace(next), "bitbucket.org", "example", "shop")
	if _, err := os.Stat(filepath.Join(checkout, "app.txt")); !os.IsNotExist(err) {
		t.Errorf("the new clone has app.txt (%v): the change was not saved, so it does not come back", err)
	}
}

func expectSaved(t *testing.T, env *factorytest.Env, id string) {
	t.Helper()
	ref := "refs/agent-wip/" + id
	if got, ok := env.Forge.File("example/shop", ref, "app.txt"); !ok || got != "changed\n" {
		t.Errorf("the dev environment ended, and its VM goes, but %s has app.txt %q (%v): the person's work on "+
			"the kept checkout is lost", ref, got, ok)
	}
}

func TestAKeptCheckoutWhoseSetupFailsGetsTheShellAndItsStopSavesTheWork(t *testing.T) {
	env, ana := environmentEnv(t, "[environment]\n"+
		`setup = "if [ -e \"$HOME/once\" ]; then echo the-stack-did-not-start; exit 5; fi; touch \"$HOME/once\""`+"\n")
	id, terminal := startEnvironment(t, env, ana)
	first := getRun(t, ana, id).Executions[0].ID
	typeLine(t, env, terminal, `echo changed > app.txt && echo done-1`, "done-1")

	if err := env.Runner.Fake.LoseMachine(first); err != nil {
		t.Fatal(err)
	}
	second, err := env.Runner.TakeOver.WaitForTerminal(2, 30*time.Second)
	if err != nil {
		t.Fatalf("no shell after the setup command failed on the VM that came back: %v\n%s", err, env.Logs())
	}
	var argv []string
	b, _ := os.ReadFile(filepath.Join(env.Runner.TakeOver.Dir(), second, "argv"))
	if json.Unmarshal(b, &argv) != nil || len(argv) < 5 ||
		!strings.HasPrefix(argv[4], "SolidTrace: the setup command failed (exit status 5). Its output is in ") ||
		!strings.Contains(argv[4], "\nSolidTrace: this VM was lost (") {
		t.Errorf("the shell runs %q, want the failure of the setup first, then that the VM came back", argv)
	}
	typeLine(t, env, second, "cat app.txt && echo done-2", "done-2")
	stopEnvironment(t, env, ana, id)
	expectSaved(t, env, id)
}

func TestTheWorkOnAKeptCheckoutIsSavedAtAStopDuringTheSetup(t *testing.T) {
	env, ana := environmentEnv(t, "[environment]\n"+
		`setup = "if [ -e \"$HOME/once\" ]; then touch \"$HOME/second\"; sleep 20; fi; touch \"$HOME/once\""`+"\n")
	id, terminal := startEnvironment(t, env, ana)
	first := getRun(t, ana, id).Executions[0].ID
	typeLine(t, env, terminal, `echo changed > app.txt && echo done-1`, "done-1")
	if err := env.Runner.Fake.LoseMachine(first); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		run := getRun(t, ana, id)
		if len(run.Executions) == 2 && strings.Contains(env.Runner.Fake.Output(run.Executions[1].ID),
			"wrapper: the setup command:") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no second Execution in its setup\n%s", env.Logs())
		}
	}
	stopEnvironment(t, env, ana, id)
	expectSaved(t, env, id)
}

package wrapper_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
)

// A dev environment whose VM came back after it was lost (a Spot VM with
// a stateful boot disk: the same name, the same disk) keeps the checkout
// and the run user's home that are on the disk: no clone and no restore.
// The setup command runs again, and the new shell says that the VM came
// back.
func TestADevEnvironmentKeepsItsCheckoutOnAVMThatCameBack(t *testing.T) {
	env, ana := environmentEnv(t, "[environment]\n"+`setup = "echo run >> \"$HOME/setups.txt\""`+"\n")
	id, terminal := startEnvironment(t, env, ana)
	first := getRun(t, ana, id).Executions[0].ID
	// The person changes the checkout with no commit, and writes data in
	// the home.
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

// A checkout on the disk that the wrapper did not mark complete (the VM
// went during the clone or the restore) is not kept: the setup deletes
// it, clones again, and restores the Run's save.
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
	if out := env.Runner.Fake.Output(next); !strings.Contains(out, "the disk has no complete checkout of the Run") {
		t.Errorf("the wrapper kept a checkout that is not complete:\n%s", out)
	}
	checkout := filepath.Join(env.Runner.Workspace(next), "bitbucket.org", "example", "shop")
	if _, err := os.Stat(filepath.Join(checkout, "app.txt")); !os.IsNotExist(err) {
		t.Errorf("the new clone has app.txt (%v): the change was not saved, so it does not come back", err)
	}
}

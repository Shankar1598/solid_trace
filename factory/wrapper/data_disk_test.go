package wrapper_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
	"github.com/solidtrace/factory/internal/factorytest"
)

func dataDiskEnv(t *testing.T, factoryFile string) (*factorytest.Env, *factorytest.Person) {
	t.Helper()
	env, ana := environmentEnv(t, factoryFile, func(e *factorytest.Env) {
		e.Config.EnvironmentCreate = e.Runner.DataDiskCreate()
	})
	env.Forge.Push("example/shop", "main", map[string]string{".gitignore": "local.log\n", "app.rb": "old\n"},
		"Files of the shop")
	return env, ana
}

// stopAndFreeDisk stops a dev environment and waits until the delete of its
// VM frees its data disk, so that the next dev environment of the key gets
// the disk.
func stopAndFreeDisk(t *testing.T, env *factorytest.Env, p *factorytest.Person, id string) dispatcherapi.DataDisk {
	t.Helper()
	stopEnvironment(t, env, p, id)
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if disk := getRun(t, p, id).DataDisk; disk != nil && disk.DeletesAt != nil {
			return *disk
		}
		if time.Now().After(deadline) {
			t.Fatalf("the data disk of %s is not free after its stop\n%s", id, env.Logs())
		}
	}
}

func expectDisk(t *testing.T, p *factorytest.Person, id string, want dispatcherapi.DataDisk, reused bool) {
	t.Helper()
	got := getRun(t, p, id).DataDisk
	if got == nil || (got.Name == want.Name) != reused || got.New == reused {
		t.Fatalf("the dev environment %s has the data disk %+v; the disk before is %s, reused %v", id, got,
			want.Name, reused)
	}
}

func TestTheNextDevEnvironmentOfTheBranchKeepsTheCheckoutAndTheHomeOnItsDataDisk(t *testing.T) {
	env, ana := dataDiskEnv(t, "[environment]\n"+`setup = "echo run >> \"$HOME/setups.txt\""`+"\n")
	first, terminal := startEnvironment(t, env, ana)
	typeLine(t, env, terminal, `git checkout -q -b my-work && echo new > app.rb && echo ignored > local.log && `+
		`echo home > "$HOME/notes.txt" && echo done-$((1+1))`, "done-2")
	disk := stopAndFreeDisk(t, env, ana, first)
	if err := os.RemoveAll(env.Runner.Cache()); err != nil {
		t.Fatal(err)
	}

	second, terminal := startNthEnvironment(t, env, ana, 2)
	expectDisk(t, ana, second, disk, true)
	if info, err := os.Stat(env.Runner.Cache()); err != nil || !info.IsDir() {
		t.Errorf("the new VM has no cache folder for XDG_CACHE_HOME: %v", err)
	}
	if line, want := shellLine(t, env, terminal), "SolidTrace: your checkout, home and Docker data from "+first+
		" are on this VM as you left them."; line != want {
		t.Errorf("the shell's line is %q, want %q", line, want)
	}
	typeLine(t, env, terminal, `git branch --show-current; cat app.rb local.log "$HOME/notes.txt" "$HOME/setups.txt"; `+
		`git config --local factory.run; git status --porcelain; echo read-$((1+2))`, "read-3")
	want := "my-work\nnew\nignored\nhome\nrun\nrun\n" + second + "\n M app.rb\nread-3"
	if screen := env.Runner.TakeOver.Screen(terminal); !strings.Contains(screen, want) {
		t.Errorf("the checkout and the home are not as the person left them, want %q:\n%s", want, screen)
	}
	execution := getRun(t, ana, second).Executions[0].ID
	if out := env.Runner.Fake.Output(execution); !strings.Contains(out, "the data disk has the checkout") ||
		!strings.Contains(out, "with no clone and no restore") {
		t.Errorf("the wrapper did not keep the checkout of %s:\n%s", first, out)
	}
	disk = stopAndFreeDisk(t, env, ana, second)
	if got, ok := env.Forge.File("example/shop", "refs/agent-wip/"+second, "app.rb"); !ok || got != "new\n" {
		t.Errorf("the save of the kept checkout in refs/agent-wip/%s has app.rb %q (%v), want the change", second, got,
			ok)
	}

	third, terminal := startNthEnvironment(t, env, ana, 3, "--fresh")
	expectDisk(t, ana, third, disk, false)
	expectLoginShellAlone(t, env, terminal)
	typeLine(t, env, terminal, `cat app.rb; test -e local.log || test -e "$HOME/notes.txt" || echo fresh-$((1+3))`,
		"fresh-4")
	if screen := env.Runner.TakeOver.Screen(terminal); !strings.Contains(screen, "old\nfresh-4") {
		t.Errorf("the fresh dev environment has the earlier work:\n%s", screen)
	}
}

func TestACheckoutOfAnEarlierRunThatIsNotCompleteIsClonedAgainWithTheLastSave(t *testing.T) {
	env, ana := dataDiskEnv(t, "")
	first, terminal := startEnvironment(t, env, ana)
	typeLine(t, env, terminal, `echo new > app.rb && echo home > "$HOME/notes.txt" && `+
		`git config --local --unset factory.run && echo done-$((1+1))`, "done-2")
	disk := stopAndFreeDisk(t, env, ana, first)

	second, terminal := startNthEnvironment(t, env, ana, 2)
	expectDisk(t, ana, second, disk, true)
	note := "SolidTrace: restored the work that was not committed from " + first + " ("
	if line := shellLine(t, env, terminal); !strings.HasPrefix(line, note) {
		t.Errorf("the shell's line is %q, want the restore of the last save", line)
	}
	typeLine(t, env, terminal, `cat app.rb; test -e "$HOME/notes.txt" || echo read-$((1+2))`, "read-3")
	if screen := env.Runner.TakeOver.Screen(terminal); !strings.Contains(screen, "new\nread-3") {
		t.Errorf("want the restored change in a new clone and a new home:\n%s", screen)
	}
	execution := getRun(t, ana, second).Executions[0].ID
	if out := env.Runner.Fake.Output(execution); !strings.Contains(out, "the disk has no complete checkout") {
		t.Errorf("the wrapper kept a checkout that is not complete:\n%s", out)
	}
}

func TestAPreemptionSavesAKeptCheckoutOfAnEarlierRunWithNoPushOfTheRunsBranch(t *testing.T) {
	env, ana := dataDiskEnv(t, "")
	first, terminal := startEnvironment(t, env, ana)
	typeLine(t, env, terminal, `echo new > app.rb && echo done-$((1+1))`, "done-2")
	stopAndFreeDisk(t, env, ana, first)
	second, _ := startNthEnvironment(t, env, ana, 2)

	env.Runner.Preempt(getRun(t, ana, second).Executions[0].ID)
	preemption := awaitEvent(t, env, second, "preemption")
	problems := fmt.Sprint(preemption["preemption.problems"])
	if commit, _ := preemption["preemption.wip_commit"].(string); commit == "" || strings.Contains(problems, "push") {
		t.Errorf("the preemption of a kept checkout: WIP commit %q, problems %s", commit, problems)
	}
	if got, ok := env.Forge.File("example/shop", "refs/agent-wip/"+second, "app.rb"); !ok || got != "new\n" {
		t.Errorf("refs/agent-wip/%s has app.rb %q (%v), want the change", second, got, ok)
	}
}

// shellNote is the whole note that the shell prints before the login shell.
func shellNote(t *testing.T, env *factorytest.Env, terminal string) string {
	t.Helper()
	var argv []string
	b, _ := os.ReadFile(filepath.Join(env.Runner.TakeOver.Dir(), terminal, "argv"))
	if json.Unmarshal(b, &argv) != nil || len(argv) < 5 || argv[0] != "/bin/sh" {
		return ""
	}
	return argv[4]
}

func TestAKeptCheckoutThatTheWrapperCannotUseWellStillGetsTheShell(t *testing.T) {
	factoryFile := "[environment]\n" + `setup = "echo run >> \"$HOME/setups.txt\""` + "\n"
	env, ana := dataDiskEnv(t, factoryFile)
	saveSettings(t, env, "app", "")
	env.Forge.Push("example/shop", "main", map[string]string{"app/.solidtrace/factory.toml": factoryFile},
		"The app folder")
	first, terminal := startEnvironment(t, env, ana)
	typeLine(t, env, terminal, `cd .. && git checkout -q -b no-app && git rm -rq app && git commit -qm 'No app' && `+
		`touch .git/config.lock && echo done-$((1+1))`, "done-2")
	disk := stopAndFreeDisk(t, env, ana, first)

	second, terminal := startNthEnvironment(t, env, ana, 2)
	expectDisk(t, ana, second, disk, true)
	want := "SolidTrace: your checkout, home and Docker data from " + first + " are on this VM as you left them.\n" +
		"SolidTrace: the checkout has no folder app, the Project's folder (for example, the branch that you checked " +
		"out does not have it), so the shell starts in the checkout's root, and the setup command did not run."
	if note := shellNote(t, env, terminal); note != want {
		t.Errorf("the shell's note is %q, want %q", note, want)
	}
	typeLine(t, env, terminal, `basename "$PWD"; git branch --show-current; cat "$HOME/setups.txt"; echo read-$((1+2))`,
		"read-3")
	if screen := env.Runner.TakeOver.Screen(terminal); !strings.Contains(screen, "shop\nno-app\nrun\nread-3") {
		t.Errorf("want the shell in the root of the kept checkout, with no second setup:\n%s", screen)
	}
	execution := getRun(t, ana, second).Executions[0].ID
	if out := env.Runner.Fake.Output(execution); !strings.Contains(out, "wrapper: warning: mark the checkout of the Run") ||
		!strings.Contains(out, "the checkout keeps the mark of the Run "+first) {
		t.Errorf("the wrapper does not warn that the mark of the kept checkout failed:\n%s", out)
	}
}

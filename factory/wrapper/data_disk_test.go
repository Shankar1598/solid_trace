package wrapper_test

import (
	"cmp"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
	"github.com/solidtrace/factory/internal/factorytest"
	"github.com/solidtrace/factory/wrapper"
)

func dataDiskEnv(t *testing.T, factoryFile string, options ...factorytest.Option) (*factorytest.Env,
	*factorytest.Person) {
	t.Helper()
	env, ana := environmentEnv(t, factoryFile, append([]factorytest.Option{func(e *factorytest.Env) {
		e.Config.EnvironmentCreate = e.Runner.DataDiskCreate()
	}}, options...)...)
	env.Forge.Push("example/shop", "main", map[string]string{".gitignore": "local.log\n", "app.rb": "old\n"},
		"Files of the shop")
	return env, ana
}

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
	typeLine(t, env, terminal, `git config user.name; git checkout -q -b my-work && echo new > app.rb && `+
		`echo ignored > local.log && echo home > "$HOME/notes.txt" && `+
		`printf '[alias]\n\tst = status\n[user]\n\tname = Ana Person\n' > "$HOME/.gitconfig" && echo done-$((1+1))`,
		"done-2")
	if screen := env.Runner.TakeOver.Screen(terminal); !strings.Contains(screen, "Ana\ndone-2") {
		t.Errorf("git does not use the factory's name in commits, Ana, when the person set none:\n%s", screen)
	}
	disk := stopAndFreeDisk(t, env, ana, first)
	if err := os.RemoveAll(env.Runner.Cache()); err != nil {
		t.Fatal(err)
	}
	env.Forge.Push("example/shop", "main", map[string]string{"other.txt": "other\n"}, "A commit after the stop")
	tip, _ := env.Forge.Ref("example/shop", "refs/heads/main")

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
		`git config --local factory.run; git status --porcelain; git config alias.st; git config user.name; `+
		`git config --global --no-includes --get-all include.path | wc -l; git ls-remote -q origin >/dev/null && `+
		`echo read-$((1+2))`, "read-3")
	want := "my-work\nnew\nignored\nhome\nrun\nrun\n" + second + "\n M app.rb\nstatus\nAna Person\n1\nread-3"
	if screen := env.Runner.TakeOver.Screen(terminal); !strings.Contains(screen, want) {
		t.Errorf("the checkout and the home are not as the person left them, want %q:\n%s", want, screen)
	}
	typeLine(t, env, terminal, `git cat-file -e `+tip+` 2>/dev/null || test -e other.txt || echo no-pull-$((1+3))`,
		"no-pull-4")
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

func expectClaudeToken(t *testing.T, env *factorytest.Env, p *factorytest.Person, id, terminal, want string, n int) {
	t.Helper()
	execution := getRun(t, p, id).Executions[0].ID
	path := filepath.Join(filepath.Dir(env.Runner.Socket(execution)), "secrets", "claude-token")
	b, err := os.ReadFile(path)
	if want == "" {
		if !os.IsNotExist(err) {
			t.Errorf("the dev environment %s has a Claude token file: %v", id, err)
		}
	} else if info, statErr := os.Stat(path); err != nil || statErr != nil || string(b) != want ||
		info.Mode().Perm() != 0o440 {
		t.Errorf("the Claude token file of %s: %v %v, the token is the person's: %v, want mode 0440", id, err, statErr,
			string(b) == want)
	}
	done := fmt.Sprintf("token-%d", n)
	screen := typeLine(t, env, terminal, `bash -lic 'echo "${CLAUDE_CODE_OAUTH_TOKEN:-none}"' 2>/dev/null; `+
		fmt.Sprintf("echo token-$((%d+1))", n-1), done)
	if got := cmp.Or(want, "none") + "\n" + done; !strings.Contains(screen, got) {
		t.Errorf("a login shell of %s does not have CLAUDE_CODE_OAUTH_TOKEN %q:\n%s", id, want, screen)
	}
	expectCoreLikeTheShell(t, env, terminal, wrapper.EnvAccountToken, want)
}

// expectCoreLikeTheShell checks that a program that Herdr starts in a new
// terminal with no folder (hc run claude) gets the folder of the shell, and
// the value of name ("" for none) that the shell file gives.
func expectCoreLikeTheShell(t *testing.T, env *factorytest.Env, terminal, name, want string) {
	t.Helper()
	coreEnv, _ := env.Runner.TakeOver.Core()
	got := "none"
	for _, kv := range coreEnv {
		if value, ok := strings.CutPrefix(kv, name+"="); ok {
			got = value
		}
	}
	if got != cmp.Or(want, "none") {
		t.Errorf("the hc core has %s %q, want %q", name, got, cmp.Or(want, "none"))
	}
	shellDir, err := os.ReadFile(filepath.Join(env.Runner.TakeOver.Dir(), terminal, "cwd"))
	if dir := env.Runner.TakeOver.CoreDir(); err != nil || dir != string(shellDir) {
		t.Errorf("the hc core runs in %q, want the shell's folder %q (%v)", dir, shellDir, err)
	}
}

func TestADevEnvironmentsShellsGetTheStartersClaudeTokenAlsoOnAKeptDataDisk(t *testing.T) {
	env, ana := dataDiskEnv(t, "")
	ana.SetClaudeToken("sk-ant-oat01-first")
	first, terminal := startEnvironment(t, env, ana)
	expectClaudeToken(t, env, ana, first, terminal, "sk-ant-oat01-first", 1)
	disk := stopAndFreeDisk(t, env, ana, first)

	ana.SetClaudeToken("sk-ant-oat01-second")
	second, terminal := startNthEnvironment(t, env, ana, 2)
	expectDisk(t, ana, second, disk, true)
	expectClaudeToken(t, env, ana, second, terminal, "sk-ant-oat01-second", 2)
	ana.SetClaudeToken("")
	expectClaudeToken(t, env, ana, second, terminal, "sk-ant-oat01-second", 3)
	disk = stopAndFreeDisk(t, env, ana, second)

	ana.SetClaudeToken("sk-ant-oat01-third")
	third, terminal := startNthEnvironment(t, env, ana, 3)
	expectDisk(t, ana, third, disk, true)
	expectClaudeToken(t, env, ana, third, terminal, "sk-ant-oat01-third", 4)
	if output := env.Runner.Fake.Output(getRun(t, ana, second).Executions[0].ID); strings.Contains(output, "sk-ant-oat01") {
		t.Errorf("the wrapper's log holds Ana's Claude token:\n%s", output)
	}
}

func TestACheckoutWithNoMarkOfARunIsMovedAsideAndTheHomeStays(t *testing.T) {
	for name, unmark := range map[string]string{
		"no mark":                     "git config --local --unset factory.run",
		"a mark that is not a Run id": "git config --local factory.run ../not-a-run",
	} {
		t.Run(name, func(t *testing.T) {
			env, ana := dataDiskEnv(t, "")
			first, terminal := startEnvironment(t, env, ana)
			typeLine(t, env, terminal, `echo new > app.rb && echo home > "$HOME/notes.txt" && `+unmark+
				` && echo done-$((1+1))`, "done-2")
			disk := stopAndFreeDisk(t, env, ana, first)

			second, terminal := startNthEnvironment(t, env, ana, 2)
			expectDisk(t, ana, second, disk, true)
			note := shellNote(t, env, terminal)
			moved, _, _ := strings.Cut(strings.TrimPrefix(note, "SolidTrace: the checkout on this disk had no mark of "+
				"a Run (for example, you cloned it again by hand), so it is now in "), ", and this checkout is a new clone.")
			if filepath.Dir(moved) != filepath.Dir(env.Runner.Workspace(getRun(t, ana, second).Executions[0].ID)+
				"/bitbucket.org/example/shop") || !strings.HasPrefix(filepath.Base(moved), "shop.unmarked-") {
				t.Fatalf("the shell's note is %q, want where the checkout went", note)
			}
			if !strings.Contains(note, "\nSolidTrace: restored the work that was not committed from "+first+" (") {
				t.Errorf("the shell's note %q does not tell the restore of the last save", note)
			}
			typeLine(t, env, terminal, `cat app.rb "$HOME/notes.txt" `+moved+`/app.rb; git config --local factory.run; `+
				`echo read-$((1+2))`, "read-3")
			want := "new\nhome\nnew\n" + second + "\nread-3"
			if screen := env.Runner.TakeOver.Screen(terminal); !strings.Contains(screen, want) {
				t.Errorf("want the restored change in a new clone, the home, and the moved checkout, %q:\n%s", want,
					screen)
			}
		})
	}
}

func TestWhenTheCloneAfterTheMoveFailsTheRunsReasonSaysWhereTheCheckoutWent(t *testing.T) {
	env, ana := dataDiskEnv(t, "")
	first, terminal := startEnvironment(t, env, ana)
	typeLine(t, env, terminal, `echo ignored > local.log && git config --local --unset factory.run && echo done-$((1+1))`,
		"done-2")
	disk := stopAndFreeDisk(t, env, ana, first)

	env.Forge.RefuseGit("example/shop")
	got := ana.CLI("env", "start", "--dispatcher", env.URL(), "--project", "shop", "--region", "local")
	m := regexp.MustCompile(`(?m)^Dev environment (\S+) is queued`).FindStringSubmatch(got.Stdout)
	if m == nil {
		t.Fatalf("env start: exit %d\n%s%s", got.Code, got.Stdout, got.Stderr)
	}
	second := m[1]
	run := waitFor(t, env, ana, second, dispatcherapi.StateStopped)
	expectDisk(t, ana, second, disk, true)
	moved := regexp.MustCompile(`no mark of a Run, so it is now in (\S+/shop\.unmarked-\d{8}T\d{6}Z)$`).
		FindStringSubmatch(run.Reason)
	if moved == nil {
		t.Fatalf("the failed Run's reason %q does not say where the checkout went", run.Reason)
	}
	env.Forge.AcceptGit("example/shop")
	deadline := time.Now().Add(30 * time.Second)
	for ; getRun(t, ana, second).DataDisk.DeletesAt == nil; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("the data disk of %s is not free after its end", second)
		}
	}

	_, terminal = startNthEnvironment(t, env, ana, 2)
	typeLine(t, env, terminal, `cat `+moved[1]+`/local.log && echo read-$((1+2))`, "ignored\nread-3")
}

func TestTheFilesThatThePersonKeepsInFactoryMemoryStayInTheKeptHome(t *testing.T) {
	env, ana := dataDiskEnv(t, "")
	first, terminal := startEnvironment(t, env, ana)
	typeLine(t, env, terminal, `mkdir -p "$HOME/factory-memory/drafts" && echo mine > "$HOME/factory-memory/my-notes.md" && `+
		`echo plan > "$HOME/factory-memory/drafts/plan.md" && echo done-$((1+1))`, "done-2")
	disk := stopAndFreeDisk(t, env, ana, first)

	second, terminal := startNthEnvironment(t, env, ana, 2)
	expectDisk(t, ana, second, disk, true)
	screen := typeLine(t, env, terminal, `cat "$HOME/factory-memory/my-notes.md" "$HOME/factory-memory/drafts/plan.md"; `+
		`echo read-$((1+2))`, "read-3")
	if !strings.Contains(screen, "mine\nplan\nread-3") {
		t.Errorf("the files that the person left in ~/factory-memory are gone from the kept home:\n%s", screen)
	}
}

func TestTheEndOfADevEnvironmentStopsTheDevStacksContainersWithTimeToWriteTheirData(t *testing.T) {
	for name, end := range map[string]func(*testing.T, *factorytest.Env, *factorytest.Person, string){
		"a stop": func(t *testing.T, env *factorytest.Env, ana *factorytest.Person, id string) {
			stopAndFreeDisk(t, env, ana, id)
			step := awaitEvent(t, env, id, "execution_ended")["execution.container_step"]
			if want := "stopped 1 containers (SIGTERM, then SIGKILL after 5s)"; step != want {
				t.Errorf("the end event's container step is %v, want %q", step, want)
			}
		},
		"a preemption": func(t *testing.T, env *factorytest.Env, ana *factorytest.Person, id string) {
			env.Runner.Preempt(getRun(t, ana, id).Executions[0].ID)
			awaitEvent(t, env, id, "preemption")
		},
	} {
		t.Run(name, func(t *testing.T) {
			env, ana := dataDiskEnv(t, "")
			id, terminal := startEnvironment(t, env, ana)
			typeLine(t, env, terminal, `docker run -d redis:8 >/dev/null && echo done-$((1+1))`, "done-2")
			running := env.Runner.Docker.Running()

			end(t, env, ana, id)

			if killed := env.Runner.Docker.Killed(); len(killed) != 0 {
				t.Errorf("the end sent docker kill (SIGKILL) to the dev stack's containers %v", killed)
			}
			stopped := env.Runner.Docker.Stopped()
			if len(running) != 1 || len(stopped) != 1 || stopped[running[0]] != "5" {
				t.Errorf("the end stopped %v, want docker stop --time 5 of the container %v", stopped, running)
			}
		})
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
	typeLine(t, env, terminal, `sleep 0.2; echo still-$((2+2))`, "still-4")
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

func TestANewVMOfTheSameRunKeepsTheCheckoutAndTheHomeOfTheDataDisk(t *testing.T) {
	env, ana := dataDiskEnv(t, "[environment]\n"+`setup = "echo run >> \"$HOME/setups.txt\""`+"\n",
		func(e *factorytest.Env) { e.Config.EnvironmentReturnWait = time.Minute })
	id, terminal := startEnvironment(t, env, ana)
	first := getRun(t, ana, id).Executions[0]
	typeLine(t, env, terminal, `echo new > app.rb && echo home > "$HOME/notes.txt" && echo done-$((1+1))`, "done-2")

	env.Runner.HoldMachines()
	if err := env.Runner.Fake.LoseMachine(first.ID); err != nil {
		t.Fatal(err)
	}
	waitForRun := func(what string, ok func(dispatcherapi.Run) bool) dispatcherapi.Run {
		t.Helper()
		for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			if run := getRun(t, ana, id); ok(run) {
				return run
			}
			if time.Now().After(deadline) {
				t.Fatalf("no %s after 30 s\n%s", what, env.Logs())
			}
		}
	}
	waitForRun("Execution that waits for the lost VM", func(r dispatcherapi.Run) bool { return len(r.Executions) == 2 })
	env.Clock.Advance(2 * time.Minute)
	run := waitForRun("Execution on a new VM", func(r dispatcherapi.Run) bool {
		return len(r.Executions) == 3 && len(env.Runner.Waiting()) == 2
	})
	env.Runner.GiveMachines()
	terminal, err := env.Runner.TakeOver.WaitForTerminal(2, 30*time.Second)
	if err != nil {
		t.Fatalf("no shell on the new VM: %v\n%s", err, env.Logs())
	}
	next := getRun(t, ana, id).Executions[2]
	if next.ID != run.Executions[2].ID || next.VM == first.VM {
		t.Errorf("the third Execution %s is on the VM %s, want a new VM, not %s", next.ID, next.VM, first.VM)
	}
	want := "SolidTrace: the VM of this dev environment was lost (machine lost at "
	wantEnd := ") and did not come back. This new VM has its data disk: your checkout, your home and the Docker " +
		"data are as they were, but what you changed outside them on the old VM is gone, and the setup command " +
		"ran again."
	if line := shellLine(t, env, terminal); !strings.HasPrefix(line, want) || !strings.HasSuffix(line, wantEnd) {
		t.Errorf("the shell's line is %q, want the line of a new VM", line)
	}
	typeLine(t, env, terminal, `cat app.rb "$HOME/notes.txt" "$HOME/setups.txt"; echo read-$((1+2))`, "read-3")
	if screen := env.Runner.TakeOver.Screen(terminal); !strings.Contains(screen, "new\nhome\nrun\nrun\nread-3") {
		t.Errorf("the new VM does not have the checkout and the home of the lost VM:\n%s", screen)
	}
	if out := env.Runner.Fake.Output(next.ID); !strings.Contains(out,
		"a new VM has the data disk of the lost VM: the wrapper keeps the checkout") {
		t.Errorf("the wrapper on the new VM did not keep the checkout:\n%s", out)
	}
}

func TestAKeptHomeWithALinkedClaudeFolderGivesTheShellWithANoteAndTheWrapperDoesNotFollowTheLink(t *testing.T) {
	env, ana := dataDiskEnv(t, "")
	first, terminal := startEnvironment(t, env, ana)
	typeLine(t, env, terminal, `mkdir -p "$HOME/dotfiles/claude" && echo '{}' > "$HOME/dotfiles/claude/settings.json" && `+
		`mv "$HOME/.claude" "$HOME/old-claude" && ln -s dotfiles/claude "$HOME/.claude" && echo work > app.rb && `+
		`echo done-$((1+1))`, "done-2")
	disk := stopAndFreeDisk(t, env, ana, first)

	second, terminal := startNthEnvironment(t, env, ana, 2)
	expectDisk(t, ana, second, disk, true)
	note := regexp.MustCompile(`(?m)^SolidTrace: the wrapper could not make the project directory: /\S+/\.claude is ` +
		`not a directory\. The wrapper does not follow a link in your home, so this dev environment sends no Agent ` +
		`session to SolidTrace\. To repair it, make that path a folder \(you can link the files in it\), then start ` +
		`a new dev environment\.$`)
	if got := shellNote(t, env, terminal); !note.MatchString(got) {
		t.Errorf("the shell's note is %q, want the note of the linked ~/.claude", got)
	}
	screen := typeLine(t, env, terminal, `readlink "$HOME/.claude"; ls -A "$HOME/dotfiles/claude"; cat app.rb; `+
		`echo read-$((1+2))`, "read-3")
	if !strings.Contains(screen, "dotfiles/claude\n.claude.json\nplugins\nsettings.json\nwork\nread-3") {
		t.Errorf("the home and the checkout are not as the person left them:\n%s", screen)
	}
	if run := getRun(t, ana, second); run.State != dispatcherapi.StateTakenOver {
		t.Errorf("the dev environment is %s (%q), want the shell", run.State, run.Reason)
	}
}

func TestAStartThatCannotPrepareTheShellsGivesTheShellWithANote(t *testing.T) {
	env, ana := dataDiskEnv(t, "")
	first, terminal := startEnvironment(t, env, ana)
	typeLine(t, env, terminal, `rm "$HOME/.bashrc" && mkdir "$HOME/.bashrc" && echo done-$((1+1))`, "done-2")
	stopAndFreeDisk(t, env, ana, first)

	second, terminal := startNthEnvironment(t, env, ana, 2)
	note := regexp.MustCompile(`(?m)^SolidTrace: the wrapper could not prepare your shells \(.*read \S+/\.bashrc: ` +
		`is a directory\)\. A new shell can start in your home, and claude can show its first-start screens\.$`)
	if got := shellNote(t, env, terminal); !note.MatchString(got) {
		t.Errorf("the shell's note is %q, want the note of the shells that the wrapper could not prepare", got)
	}
	typeLine(t, env, terminal, `echo read-$((1+2))`, "read-3")
	if run := getRun(t, ana, second); run.State != dispatcherapi.StateTakenOver {
		t.Errorf("the dev environment is %s (%q), want the shell", run.State, run.Reason)
	}
}

func TestADevEnvironmentDoesNotStartOnTheBootDiskOfAVMWhoseDataDiskIsNotMounted(t *testing.T) {
	env, ana := dataDiskEnv(t, "")
	env.Runner.NoDataDiskMount()
	got := ana.CLI("env", "start", "--dispatcher", env.URL(), "--project", "shop", "--region", "local")
	m := regexp.MustCompile(`(?m)^Dev environment (\S+) is queued`).FindStringSubmatch(got.Stdout)
	if got.Code == 0 || m == nil {
		t.Fatalf("solidtrace env start: exit %d, want a failure\n%s%s", got.Code, got.Stdout, got.Stderr)
	}
	run := getRun(t, ana, m[1])
	want := regexp.MustCompile(`^the setup failed: the VM has no data disk: /\S+/workspace is not a mount point\. ` +
		`The dev environment does not start on the boot disk, because the stop deletes that disk\. The image of the ` +
		`dev pool's instance template must have the unit factory-data-disk\.service\. The VM's serial console shows ` +
		`the output of the unit$`)
	if run.State != dispatcherapi.StateStopped || !want.MatchString(run.Reason) {
		t.Errorf("the dev environment is %s (%q), want stopped with the reason of a VM with no data disk", run.State,
			run.Reason)
	}
	if entries, _ := os.ReadDir(env.Runner.Workspace(run.Executions[0].ID)); len(entries) != 0 {
		t.Errorf("the wrapper wrote %v in the workspace on the boot disk", entries)
	}
}

func TestTheSaveOfADevEnvironmentLeavesOutWhatThePersonsGlobalGitIgnoreHides(t *testing.T) {
	env, ana := dataDiskEnv(t, "")
	id, terminal := startEnvironment(t, env, ana)
	typeLine(t, env, terminal, `mkdir -p "$HOME/.config/git" && echo .env > "$HOME/.config/git/ignore" && `+
		`echo SECRET=1 > .env && echo new > app.rb && git status --porcelain && echo done-$((1+1))`, "done-2")
	if screen := env.Runner.TakeOver.Screen(terminal); !strings.Contains(screen, " M app.rb\ndone-2") {
		t.Fatalf("git in the shell does not hide .env:\n%s", screen)
	}
	stopAndFreeDisk(t, env, ana, id)
	if got, ok := env.Forge.File("example/shop", "refs/agent-wip/"+id, ".env"); ok {
		t.Errorf("the save pushed .env (%q), which the person's git ignores", got)
	}
	if got, ok := env.Forge.File("example/shop", "refs/agent-wip/"+id, "app.rb"); !ok || got != "new\n" {
		t.Errorf("the save has app.rb %q (%v), want the change", got, ok)
	}
}

func TestThePersonsCredentialHelperInAKeptHomeDoesNotGetTheForgeTokenAndStillWorksForAnotherHost(t *testing.T) {
	env, ana := dataDiskEnv(t, "")
	first, terminal := startEnvironment(t, env, ana)
	typeLine(t, env, terminal, `printf '[credential]\n\thelper = store\n' >> "$HOME/.gitconfig" && echo done-$((1+1))`,
		"done-2")
	disk := stopAndFreeDisk(t, env, ana, first)

	second, terminal := startNthEnvironment(t, env, ana, 2)
	expectDisk(t, ana, second, disk, true)
	screen := typeLine(t, env, terminal, `git fetch -q origin && echo fetched && `+
		`printf 'protocol=https\nhost=other.example\nusername=me\npassword=mine\n\n' | git credential approve; `+
		`cat "$HOME/.git-credentials"; echo read-$((1+2))`, "read-3")
	if !strings.Contains(screen, "fetched\nhttps://me:mine@other.example\nread-3") {
		t.Errorf("want a fetch with the forge's token, and only the other host in ~/.git-credentials:\n%s", screen)
	}
	if strings.Contains(screen, ana.ForgeToken()) {
		t.Errorf("the person's Bitbucket token is in ~/.git-credentials on the data disk:\n%s", screen)
	}
}

func TestALinkedGitconfigInAKeptHomeKeepsThePersonsSettingsAndTheForgeToken(t *testing.T) {
	env, ana := dataDiskEnv(t, "")
	first, terminal := startEnvironment(t, env, ana)
	typeLine(t, env, terminal, `mkdir -p "$HOME/dotfiles" && `+
		`printf '[user]\n\tname = Ana Person\n[alias]\n\tst = status\n' > "$HOME/dotfiles/gitconfig" && `+
		`ln -sfn dotfiles/gitconfig "$HOME/.gitconfig" && echo done-$((1+1))`, "done-2")
	stopAndFreeDisk(t, env, ana, first)

	_, terminal = startNthEnvironment(t, env, ana, 2)
	screen := typeLine(t, env, terminal, `readlink "$HOME/.gitconfig"; git config user.name; git config alias.st; `+
		`git ls-remote -q origin >/dev/null && echo read-$((1+2))`, "read-3")
	if !strings.Contains(screen, "dotfiles/gitconfig\nAna Person\nstatus\nread-3") {
		t.Errorf("the linked ~/.gitconfig lost the person's settings or the forge's token:\n%s", screen)
	}
}

package wrapper_test

import (
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
	"github.com/solidtrace/factory/dispatcher"
	"github.com/solidtrace/factory/internal/factorytest"
)

// Dev environments: a Run of the kind environment, whose Execution is the
// run user's login shell in an hc terminal, with no harness.

// environmentEnv is an environment with the environment kind dev-local,
// whose VM commands do nothing, and the Project shop with the factory
// file.
func environmentEnv(t *testing.T, factoryFile string) (*factorytest.Env, *factorytest.Person) {
	t.Helper()
	env := factorytest.New(t, factorytest.Executions, func(e *factorytest.Env) {
		e.Config.MachineKinds = append(slices.Clone(factorytest.MachineKinds),
			dispatcher.MachineKind{Name: "dev-local", MemoryMB: 1024, Purpose: dispatcher.PurposeEnvironment, Max: 2})
		e.Config.EnvironmentCreate, e.Config.EnvironmentDelete = "true", "true"
	})
	env.Project("shop")
	env.Forge.Push("example/shop", "main", map[string]string{".solidtrace/factory.toml": factoryFile}, "The factory file")
	return env, env.Member("Ana")
}

var readyLine = regexp.MustCompile(`(?m)^Dev environment (\S+) is ready on (\S+)\.\nAttach with:\n  (.+)$`)

// startEnvironment runs 'solidtrace env start' in the region local, and
// gives the Run id, after the shell is ready, and the shell's terminal.
func startEnvironment(t *testing.T, env *factorytest.Env, p *factorytest.Person) (id, terminal string) {
	t.Helper()
	got := p.CLI("env", "start", "--dispatcher", env.URL(), "--project", "shop", "--region", "local")
	m := readyLine.FindStringSubmatch(got.Stdout)
	if got.Code != 0 || m == nil {
		t.Fatalf("solidtrace env start: exit %d\n%s%s\n%s", got.Code, got.Stdout, got.Stderr, env.Logs())
	}
	if !strings.HasSuffix(m[3], " sudo -u "+env.Runner.RunUser().Username+" hc connect") ||
		!strings.Contains(got.Stdout, "Run `solidtrace stop "+m[1]+"` to end it") {
		t.Errorf("solidtrace env start:\n%s", got.Stdout)
	}
	terminal, err := env.Runner.TakeOver.WaitForTerminal(1, 30*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	return m[1], terminal
}

// eventsWait waits until the Run has n events of kind, and gives them.
func eventsWait(t *testing.T, env *factorytest.Env, id, kind string, n int) []map[string]any {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		var got []map[string]any
		for _, ev := range env.RunEvents(id) {
			if ev["event.kind"] == kind {
				got = append(got, ev)
			}
		}
		if len(got) >= n || time.Now().After(deadline) {
			return got
		}
	}
}

func TestADevEnvironmentIsALoginShellAndItsStopSavesTheWorkOfItsSubmodule(t *testing.T) {
	env, ana := environmentEnv(t, "setup = \"exit 1\"\n[environment]\n"+
		`setup = "echo started > \"$HOME/setup.txt\"; (sleep 30; echo late) &"`+"\n")
	env.Forge.AddRepo("example/lib", map[string]string{"lib.rb": "lib\n"})
	env.Forge.AddSubmodule("example/shop", "main", "vendor/lib", "git@bitbucket.org:example/lib.git", "example/lib")

	id, terminal := startEnvironment(t, env, ana)
	run := getRun(t, ana, id)
	execution := run.Executions[0].ID
	// The environment setup command ran, not the task Run's, and its
	// background work did not hold the start.
	if b, err := os.ReadFile(filepath.Join(env.Runner.Home(execution), "setup.txt")); err != nil ||
		string(b) != "started\n" {
		t.Errorf("the setup command wrote %q, %v", b, err)
	}
	var argv []string
	b, _ := os.ReadFile(filepath.Join(env.Runner.TakeOver.Dir(), terminal, "argv"))
	if err := json.Unmarshal(b, &argv); err != nil || len(argv) != 2 || !filepath.IsAbs(argv[0]) || argv[1] != "-l" {
		t.Errorf("the terminal runs %q, want the run user's login shell with -l", argv)
	}
	steps := eventsWait(t, env, id, "start_step", 3)
	var names []string
	for _, ev := range steps {
		names = append(names, ev["step.name"].(string))
		if _, ok := ev["step.seconds"].(float64); !ok || ev["execution.id"] != execution {
			t.Errorf("the start step %v", ev)
		}
	}
	if !slices.Equal(names, []string{dispatcherapi.StepCloned, dispatcherapi.StepSetup, dispatcherapi.StepReady}) {
		t.Errorf("the start steps are %v", names)
	}
	list := ana.CLI("env", "list")
	if list.Code != 0 || !strings.Contains(list.Stdout, "environments[1]{id,kind,branch,state,attach}:\n  "+id+
		",dev-local,\"\",taken_over,docker exec -i -u engineer "+run.Executions[0].VM) {
		t.Errorf("solidtrace env list: exit %d\n%s%s", list.Code, list.Stdout, list.Stderr)
	}

	// The person works in the shell, with no commit.
	typeLine(t, env, terminal, "echo hello-$((40+2))", "hello-42")
	typeLine(t, env, terminal, "echo changed > vendor/lib/lib.rb && echo top > app.txt && echo done-1", "done-1")

	if got := ana.CLI("stop", "--dispatcher", env.URL(), id); got.Code != 0 {
		t.Fatalf("solidtrace stop: exit %d\n%s", got.Code, got.Stderr)
	}
	run = waitFor(t, env, ana, id, dispatcherapi.StateStopped)
	if e := run.Executions[0]; e.EndReason != dispatcherapi.EndStopped {
		t.Errorf("the Execution ended with %q, want stopped", e.EndReason)
	}
	ref := "refs/agent-wip/" + id
	if got, ok := env.Forge.File("example/lib", ref, "lib.rb"); !ok || got != "changed\n" {
		t.Errorf("the submodule's WIP ref has lib.rb %q (%v), want the change", got, ok)
	}
	if got, ok := env.Forge.File("example/shop", ref, "app.txt"); !ok || got != "top\n" {
		t.Errorf("the WIP ref has app.txt %q (%v), want the change", got, ok)
	}
	if _, ok := env.Forge.Ref("example/shop", "refs/heads/"+dispatcherapi.RunBranch(id)); ok {
		t.Error("the end pushed the Run's branch: a dev environment pushes only its WIP save")
	}
	output := env.Runner.Fake.Output(execution)
	for _, refused := range []string{"dev environment:", "account token"} {
		if strings.Contains(output, refused) {
			t.Errorf("the wrapper made a call that a dev environment refuses (%q):\n%s", refused, output)
		}
	}
	if list := ana.CLI("env", "list"); !strings.Contains(list.Stdout, "environments[0]:") {
		t.Errorf("solidtrace env list after the stop:\n%s", list.Stdout)
	}
}

// A person who leaves the shell gets a new one: only a stop or a limit
// ends a dev environment.
func TestADevEnvironmentStartsANewShellWhenThePersonLeavesIt(t *testing.T) {
	env, ana := environmentEnv(t, "")
	id, terminal := startEnvironment(t, env, ana)
	typeLine(t, env, terminal, "exit 3", "")
	next, err := env.Runner.TakeOver.WaitForTerminal(2, 30*time.Second)
	if err != nil {
		t.Fatalf("%v\n%s", err, env.Runner.Fake.Output(getRun(t, ana, id).Executions[0].ID))
	}
	typeLine(t, env, next, "echo still-here", "still-here")
	if run := getRun(t, ana, id); run.State != dispatcherapi.StateTakenOver || len(run.Executions) != 1 {
		t.Errorf("the dev environment is %s with %d Executions", run.State, len(run.Executions))
	}
}

// utmpLogin is a utmp record of a login session of the process pid on
// the terminal line.
func utmpLogin(pid int, line string) []byte {
	r := make([]byte, 384)
	binary.NativeEndian.PutUint16(r[0:2], 7)
	binary.NativeEndian.PutUint32(r[4:8], uint32(pid))
	copy(r[8:40], line)
	return r
}

// With no hc connect and no login session for its idle limit, a dev
// environment ends: first a warning to its shell and to each login
// session, then the end, with the WIP save. A login session keeps it.
func TestADevEnvironmentWithNoOneOnItsMachineEndsAtItsIdleLimitAfterAWarning(t *testing.T) {
	env, ana := environmentEnv(t, "[environment]\nidle = \"15m\"\n")
	id, terminal := startEnvironment(t, env, ana)
	execution := getRun(t, ana, id).Executions[0].ID
	root := env.Runner.MachineRoot()
	mkfile := func(path, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// The shell's stdin is the terminal pts/8, and Ana is logged in on
	// pts/7 with this test's process.
	pid, _ := os.ReadFile(filepath.Join(env.Runner.TakeOver.Dir(), terminal, "pid"))
	if err := os.MkdirAll(filepath.Join(root, "proc", strings.TrimSpace(string(pid)), "fd"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/dev/pts/8", filepath.Join(root, "proc", strings.TrimSpace(string(pid)), "fd", "0")); err != nil {
		t.Fatal(err)
	}
	mkfile(filepath.Join(root, "dev", "pts", "8"), "")
	mkfile(filepath.Join(root, "dev", "pts", "7"), "")
	mkfile(filepath.Join(root, "proc", strconv.Itoa(os.Getpid()), "cmdline"), "sshd\x00")
	mkfile(filepath.Join(root, "run", "utmp"), string(utmpLogin(os.Getpid(), "pts/7")))

	// Logged in for longer than the idle limit: the dev environment stays.
	env.Clock.Advance(20 * time.Minute)
	time.Sleep(300 * time.Millisecond)
	if run := getRun(t, ana, id); run.State != dispatcherapi.StateTakenOver {
		t.Fatalf("with a login session, the dev environment is %s (%s)", run.State, run.Reason)
	}
	// Ana logs out: after 5 minutes (10 minutes before the end), the
	// warning goes to the shell.
	if err := os.Remove(filepath.Join(root, "run", "utmp")); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	env.Clock.Advance(6 * time.Minute)
	const warning = "*** SolidTrace: This dev environment ends in 9m: no one was attached or logged in for 6m"
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		b, _ := os.ReadFile(filepath.Join(root, "dev", "pts", "8"))
		if strings.Contains(string(b), warning) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the shell's terminal shows %q, want the warning\n%s", b, env.Runner.Fake.Output(execution))
		}
	}
	if b, _ := os.ReadFile(filepath.Join(root, "dev", "pts", "7")); len(b) != 0 {
		t.Errorf("the ended login session got %q", b)
	}
	typeLine(t, env, terminal, "echo work > app.txt && echo done-2", "done-2")
	env.Clock.Advance(10 * time.Minute)
	run := waitFor(t, env, ana, id, dispatcherapi.StateStopped)
	const why = "timeout: the dev environment was idle for 15m (the idle limit): no hc connect and no login session"
	if !strings.Contains(run.Reason, why) || !strings.Contains(run.Executions[0].EndReason, why) {
		t.Errorf("the dev environment ended with %q (%q), want %q", run.Reason, run.Executions[0].EndReason, why)
	}
	if got, ok := env.Forge.File("example/shop", "refs/agent-wip/"+id, "app.txt"); !ok || got != "work\n" {
		t.Errorf("the WIP ref has app.txt %q (%v), want the work", got, ok)
	}
}

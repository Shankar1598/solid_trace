package wrapper_test

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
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
	"github.com/solidtrace/factory/internal/fakeforge"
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
		e.Config.EnvironmentCreate, e.Config.EnvironmentDelete, e.Config.EnvironmentDiskDelete = "true", "true", "true"
	})
	env.Project("shop")
	env.Forge.Push("example/shop", "main", map[string]string{".solidtrace/factory.toml": factoryFile}, "The factory file")
	ana := env.Member("Ana")
	ana.SetForgeToken()
	return env, ana
}

var readyLine = regexp.MustCompile(`(?m)^Dev environment (\S+) is ready on (\S+)\.\nAttach with:\n  (.+)$`)

// startEnvironment runs 'solidtrace env start' in the region local, and
// gives the Run id, after the shell is ready, and the shell's terminal.
func startEnvironment(t *testing.T, env *factorytest.Env, p *factorytest.Person) (id, terminal string) {
	t.Helper()
	return startNthEnvironment(t, env, p, 1)
}

// startNthEnvironment is startEnvironment for the nth terminal of the
// fake hc, with more arguments of 'solidtrace env start'.
func startNthEnvironment(t *testing.T, env *factorytest.Env, p *factorytest.Person, n int,
	args ...string) (id, terminal string) {
	t.Helper()
	got := p.CLI(append([]string{"env", "start", "--dispatcher", env.URL(), "--project", "shop", "--region", "local"},
		args...)...)
	m := readyLine.FindStringSubmatch(got.Stdout)
	if got.Code != 0 || m == nil {
		t.Fatalf("solidtrace env start: exit %d\n%s%s\n%s", got.Code, got.Stdout, got.Stderr, env.Logs())
	}
	if !strings.HasSuffix(m[3], " sudo -u "+env.Runner.RunUser().Username+" hc connect") ||
		!strings.Contains(got.Stdout, "Run `solidtrace stop "+m[1]+"` to end it") {
		t.Errorf("solidtrace env start:\n%s", got.Stdout)
	}
	terminal, err := env.Runner.TakeOver.WaitForTerminal(n, 30*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	return m[1], terminal
}

// userShell is the login shell of the user name, as getent passwd gives
// it.
func userShell(t *testing.T, name string) string {
	t.Helper()
	out, err := exec.Command("getent", "passwd", name).Output()
	fields := strings.Split(strings.TrimSpace(string(out)), ":")
	if err != nil || len(fields) != 7 || fields[6] == "" {
		t.Skipf("getent passwd %s: %v: %q", name, err, out)
	}
	return fields[6]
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
	if shell := userShell(t, env.Runner.RunUser().Username); json.Unmarshal(b, &argv) != nil ||
		!slices.Equal(argv, []string{shell, "-l"}) {
		t.Errorf("the terminal runs %q, want the run user's login shell %s with -l", argv, shell)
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
		",dev-local,main,taken_over,docker exec -i -u engineer "+run.Executions[0].VM) {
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
	if commit, ok := env.Forge.Ref("example/shop", ref); !ok {
		t.Error("the WIP ref is not on the forge")
	} else if reason := wipReason(t, env, commit, id, execution); reason != "dev environment ended" {
		t.Errorf("the save's reason is %q, want dev environment ended", reason)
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
	// After the end call, the wrapper deletes the secrets, and keeps the
	// checkout and the home on the VM's disk: the delete of the VM keeps
	// the disk for the person's next dev environment.
	secrets := filepath.Join(filepath.Dir(env.Runner.Socket(execution)), "secrets")
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if _, err := os.Stat(secrets); os.IsNotExist(err) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the secrets are there 10 s after the end")
		}
	}
	checkout := filepath.Join(env.Runner.Workspace(execution), "bitbucket.org", "example", "shop")
	if b, err := os.ReadFile(filepath.Join(checkout, "app.txt")); err != nil || string(b) != "top\n" {
		t.Errorf("the checkout after the end has app.txt %q (%v), want the change", b, err)
	}
	if _, err := os.Stat(filepath.Join(env.Runner.Home(execution), "setup.txt")); err != nil {
		t.Errorf("the home after the end: %v", err)
	}
}

// pushersSince are the people who pushed to the fake Forge after the
// first n pushes.
func pushersSince(env *factorytest.Env, n int) []string {
	var users []string
	for _, p := range env.Forge.Pushes()[n:] {
		users = append(users, p.User)
	}
	return users
}

// A dev environment clones, commits and saves as the person who started
// it, with their own token, and with their name and email as Console has
// them at the start, not at the token's set. A task Run of the same
// person pushes with the connection's token, as the factory.
func TestOnlyADevEnvironmentWorksWithThePersonsTokenAndIdentity(t *testing.T) {
	env, ana := environmentEnv(t, "")
	saveSettings(t, env, "", "")
	env.Runner.Agent(commitAndReport("work.txt")...)
	task := start(t, env, ana, "Do the work")
	waitFor(t, env, ana, task, dispatcherapi.StateDone)
	pushed := env.Forge.Pushes()
	if len(pushed) == 0 || slices.ContainsFunc(pushed, func(p fakeforge.Push) bool { return p.User != fakeforge.FactoryAuthor }) {
		t.Errorf("the task Run's pushes are by %v, want only the factory's token", pushersSince(env, 0))
	}
	tip, _ := env.Forge.Ref("example/shop", "refs/heads/"+dispatcherapi.RunBranch(task))
	if got := strings.TrimSpace(env.Forge.Git("example/shop", "log", "-1", "--format=%an <%ae>", tip)); got !=
		"SolidTrace Factory <factory@solidtrace.invalid>" {
		t.Errorf("the task Run's commit is by %q, want the factory", got)
	}

	// Ana changes her name and email in Console after she set her token.
	ana.Rename("Ana Lima", "ana.lima@example.com")
	env.Clock.Advance(time.Minute)
	id, terminal := startEnvironment(t, env, ana)
	typeLine(t, env, terminal, "echo mine > app.txt && git add app.txt && git commit -q -m Mine && "+
		"git log -1 --format=by-%an-%ae && echo more > more.txt", "by-Ana Lima-ana.lima@example.com")
	if got := ana.CLI("stop", "--dispatcher", env.URL(), id); got.Code != 0 {
		t.Fatalf("solidtrace stop: exit %d\n%s", got.Code, got.Stderr)
	}
	waitFor(t, env, ana, id, dispatcherapi.StateStopped)
	wip, ok := env.Forge.Ref("example/shop", "refs/agent-wip/"+id)
	if !ok {
		t.Fatalf("the dev environment's WIP save is not on the forge\n%s", env.Runner.Fake.Output(getRun(t, ana, id).Executions[0].ID))
	}
	if got := strings.TrimSpace(env.Forge.Git("example/shop", "log", "-2", "--format=%an <%ae>", wip)); got !=
		"Ana Lima <ana.lima@example.com>\nAna Lima <ana.lima@example.com>" {
		t.Errorf("the WIP save and the person's commit are by %q, want Ana", got)
	}
	if users := pushersSince(env, len(pushed)); len(users) == 0 ||
		slices.ContainsFunc(users, func(u string) bool { return u != "ana@example.com" }) {
		t.Errorf("the dev environment's pushes are by %v, want only Ana's token", users)
	}
	output := env.Runner.Fake.Output(getRun(t, ana, id).Executions[0].ID)
	if strings.Contains(output, ana.ForgeToken()) {
		t.Errorf("the wrapper's log holds Ana's token:\n%s", output)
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

// A shell that exits 3 times in a row at once cannot start: the dev
// environment ends.
func TestADevEnvironmentEndsWhenItsShellExitsThreeTimesInARowAtOnce(t *testing.T) {
	env, ana := environmentEnv(t, "")
	id, terminal := startEnvironment(t, env, ana)
	for n := 2; n <= 3; n++ {
		typeLine(t, env, terminal, "exit 3", "")
		var err error
		if terminal, err = env.Runner.TakeOver.WaitForTerminal(n, 30*time.Second); err != nil {
			t.Fatal(err)
		}
	}
	typeLine(t, env, terminal, "exit 3", "")
	run := waitFor(t, env, ana, id, dispatcherapi.StateStopped)
	why := regexp.MustCompile(`^the setup failed: the login shell /\S+ exited 3 times in a row in less than 10s$`)
	if e := run.Executions[0]; !why.MatchString(e.EndReason) || run.Reason != e.EndReason {
		t.Errorf("the dev environment ended with %q (%q), want %q", e.EndReason, run.Reason, why)
	}
}

// A setup command that fails ends the dev environment: the end says why,
// with the end of the command's output, and 'solidtrace env start' says
// that the dev environment is not ready.
func TestADevEnvironmentWhoseSetupCommandFailsEndsWithItsOutput(t *testing.T) {
	env, ana := environmentEnv(t, "[environment]\n"+`setup = "echo the-stack-did-not-start; exit 7"`+"\n")
	got := ana.CLI("env", "start", "--dispatcher", env.URL(), "--project", "shop", "--region", "local")
	const output = "the-stack-did-not-start"
	if got.Code != 1 || !strings.Contains(got.Stderr, "solidtrace env start: the dev environment is stopped (") ||
		!strings.Contains(got.Stderr, output) {
		t.Errorf("solidtrace env start: exit %d\n%s%s", got.Code, got.Stdout, got.Stderr)
	}
	m := regexp.MustCompile(`Dev environment (\S+) is queued`).FindStringSubmatch(got.Stdout)
	if m == nil {
		t.Fatalf("solidtrace env start printed no Run:\n%s", got.Stdout)
	}
	run := waitFor(t, env, ana, m[1], dispatcherapi.StateStopped)
	e := run.Executions[0]
	const why = "the setup failed: the setup command (echo the-stack-did-not-start; exit 7) failed: exit status 7: " +
		output
	if e.EndReason != why || run.Reason != why {
		t.Errorf("the dev environment ended with %q (%q), want %q", e.EndReason, run.Reason, why)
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

// machineFile writes body to the file path of the fake machine root.
func machineFile(t *testing.T, root, path, body string) string {
	t.Helper()
	path = filepath.Join(root, path)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// shellOnPTS8 makes pts/8 (tty_nr 136:8) the controlling terminal of the
// shell of the terminal on the fake machine, and gives the file that the
// shell's terminal shows.
func shellOnPTS8(t *testing.T, env *factorytest.Env, terminal string) string {
	t.Helper()
	b, _ := os.ReadFile(filepath.Join(env.Runner.TakeOver.Dir(), terminal, "pid"))
	pid := strings.TrimSpace(string(b))
	root := env.Runner.MachineRoot()
	machineFile(t, root, filepath.Join("proc", pid, "stat"), pid+" (bash) S 1 "+pid+" "+pid+" 34824 "+pid+" 0\n")
	return machineFile(t, root, "dev/pts/8", "")
}

// logInOnPTS7 logs Ana in on pts/7 of the fake machine, with this test's
// process as the session's process, and gives the file that pts/7 shows.
func logInOnPTS7(t *testing.T, env *factorytest.Env) string {
	t.Helper()
	root := env.Runner.MachineRoot()
	machineFile(t, root, filepath.Join("proc", strconv.Itoa(os.Getpid()), "cmdline"), "sshd\x00")
	machineFile(t, root, "run/utmp", string(utmpLogin(os.Getpid(), "pts/7")))
	return machineFile(t, root, "dev/pts/7", "")
}

// The lines of the wrapper's log when the scan of the machine changes.
const (
	noOneLine    = "wrapper: no one is on the machine; the idle time counts"
	pts7Line     = "wrapper: on the machine: 0 hc connect, the login sessions [pts/7]"
	scanFailLine = "wrapper: read who is on the machine; no idle time counts until it works"
)

// waitForScan waits until the wrapper's log of the Execution has line n
// times. Each scan of the machine that saw a change logs a line, so a
// test knows that the wrapper saw the machine at the clock's time.
func waitForScan(t *testing.T, env *factorytest.Env, execution, line string, n int) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		output := env.Runner.Fake.Output(execution)
		if strings.Count(output, line) >= n {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the wrapper's log has %q fewer than %d times:\n%s", line, n, output)
		}
	}
}

// waitForWarning waits until the terminal file shows the warning.
func waitForWarning(t *testing.T, env *factorytest.Env, execution, file, warning string) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		b, _ := os.ReadFile(file)
		if strings.Contains(string(b), warning) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the terminal shows %q, want %q\n%s", b, warning, env.Runner.Fake.Output(execution))
		}
	}
}

// With no hc connect and no login session for its idle limit, a dev
// environment ends: first a warning to its shell and to each login
// session, then the end, with the WIP save. A login session keeps it.
func TestADevEnvironmentWithNoOneOnItsMachineEndsAtItsIdleLimitAfterAWarning(t *testing.T) {
	env, ana := environmentEnv(t, "[environment]\nidle = \"15m\"\n")
	id, terminal := startEnvironment(t, env, ana)
	execution := getRun(t, ana, id).Executions[0].ID
	root := env.Runner.MachineRoot()
	// The first scan after the shell is ready saw no one: the next scan is
	// after the clock moves.
	waitForScan(t, env, execution, noOneLine, 1)
	shell := shellOnPTS8(t, env, terminal)
	login := logInOnPTS7(t, env)

	// Logged in for longer than the idle limit: the dev environment stays.
	env.Clock.Advance(20 * time.Minute)
	waitForScan(t, env, execution, pts7Line, 1)
	if run := getRun(t, ana, id); run.State != dispatcherapi.StateTakenOver {
		t.Fatalf("with a login session, the dev environment is %s (%s)", run.State, run.Reason)
	}
	// Ana logs out: after 6 minutes (less than 10 minutes before the end),
	// the warning goes to the shell.
	if err := os.Remove(filepath.Join(root, "run", "utmp")); err != nil {
		t.Fatal(err)
	}
	env.Clock.Advance(6 * time.Minute)
	waitForWarning(t, env, execution, shell,
		"*** SolidTrace: This dev environment ends in 9m: no one was attached or logged in for 6m")
	if b, _ := os.ReadFile(login); len(b) != 0 {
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

// While the scan of the machine fails, no idle time counts: the idle
// time counts from the last scan that failed.
func TestNoIdleTimeCountsWhileTheScanOfTheMachineFails(t *testing.T) {
	env, ana := environmentEnv(t, "[environment]\nidle = \"15m\"\n")
	id, terminal := startEnvironment(t, env, ana)
	execution := getRun(t, ana, id).Executions[0].ID
	waitForScan(t, env, execution, noOneLine, 1)
	shell := shellOnPTS8(t, env, terminal)

	// With no proc/, the scan fails.
	proc := filepath.Join(env.Runner.MachineRoot(), "proc")
	if err := os.Rename(proc, proc+".off"); err != nil {
		t.Fatal(err)
	}
	env.Clock.Advance(20 * time.Minute)
	waitForScan(t, env, execution, scanFailLine, 1)
	if err := os.Rename(proc+".off", proc); err != nil {
		t.Fatal(err)
	}
	env.Clock.Advance(6 * time.Minute)
	waitForWarning(t, env, execution, shell,
		"*** SolidTrace: This dev environment ends in 9m: no one was attached or logged in for 6m")
	if run := getRun(t, ana, id); run.State != dispatcherapi.StateTakenOver {
		t.Errorf("the dev environment is %s (%s)", run.State, run.Reason)
	}
}

// Before the shell is ready (the clone and the setup command), no idle
// time counts: the idle time counts from the first check after the shell
// is ready.
func TestNoIdleTimeCountsBeforeTheShellIsReady(t *testing.T) {
	dir := t.TempDir()
	// As root, the run user writes here.
	if err := os.Chmod(dir, 0o777); err != nil {
		t.Fatal(err)
	}
	started, release := filepath.Join(dir, "started"), filepath.Join(dir, "go")
	env, ana := environmentEnv(t, "[environment]\nidle = \"15m\"\n"+
		`setup = "touch `+started+`; while [ ! -e `+release+` ]; do sleep 0.05; done"`+"\n")
	a := ana.API("POST", "/api/v1/runs", map[string]any{"project": "shop", "kind": "environment",
		"machine_kind": "dev-local"})
	var run dispatcherapi.Run
	a.JSON(t, &run)
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if _, err := os.Stat(started); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the setup command did not start: %d %s\n%s", a.Status, a.Body, env.Logs())
		}
	}
	// A slow setup command: 20 minutes, more than the idle limit.
	env.Clock.Advance(20 * time.Minute)
	if err := os.WriteFile(release, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	terminal, err := env.Runner.TakeOver.WaitForTerminal(1, 30*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	execution := getRun(t, ana, run.ID).Executions[0].ID
	waitForScan(t, env, execution, noOneLine, 1)
	shell := shellOnPTS8(t, env, terminal)
	env.Clock.Advance(6 * time.Minute)
	waitForWarning(t, env, execution, shell,
		"*** SolidTrace: This dev environment ends in 9m: no one was attached or logged in for 6m")
}

// The wrapper scans the machine each 15 seconds of its clock, not at
// each check of the limits (each 20 ms in a test): a scan reads the
// command line of each process.
func TestTheWrapperScansTheMachineEach15Seconds(t *testing.T) {
	env, ana := environmentEnv(t, "")
	id, _ := startEnvironment(t, env, ana)
	execution := getRun(t, ana, id).Executions[0].ID
	waitForScan(t, env, execution, noOneLine, 1)
	logInOnPTS7(t, env)
	time.Sleep(300 * time.Millisecond)
	env.Clock.Advance(14 * time.Second)
	time.Sleep(300 * time.Millisecond)
	if output := env.Runner.Fake.Output(execution); strings.Contains(output, pts7Line) {
		t.Errorf("the wrapper scanned the machine before 15 seconds passed:\n%s", output)
	}
	env.Clock.Advance(time.Second)
	waitForScan(t, env, execution, pts7Line, 1)
}

// The warning before the total limit goes to each login session too.
func TestTheTotalLimitWarningGoesToEachLoginSession(t *testing.T) {
	env, ana := environmentEnv(t, "[environment]\ntotal = \"30m\"\n")
	id, _ := startEnvironment(t, env, ana)
	execution := getRun(t, ana, id).Executions[0].ID
	waitForScan(t, env, execution, noOneLine, 1)
	login := logInOnPTS7(t, env)
	env.Clock.Advance(21 * time.Minute)
	waitForWarning(t, env, execution, login,
		"*** SolidTrace: This dev environment ends in 9m, at its total limit of 30m.")
}

// stopEnvironment stops the dev environment id, and waits until it is
// stopped.
func stopEnvironment(t *testing.T, env *factorytest.Env, p *factorytest.Person, id string) {
	t.Helper()
	if got := p.CLI("stop", "--dispatcher", env.URL(), id); got.Code != 0 {
		t.Fatalf("solidtrace stop: exit %d\n%s", got.Code, got.Stderr)
	}
	waitFor(t, env, p, id, dispatcherapi.StateStopped)
}

// workAndStop starts the first dev environment of the Project shop, which
// has the submodule vendor/lib, changes a file of the checkout and a file
// of the submodule with no commit, and stops it. It gives the Run id.
func workAndStop(t *testing.T) (*factorytest.Env, *factorytest.Person, string) {
	t.Helper()
	env, ana := environmentEnv(t, "")
	env.Forge.AddRepo("example/lib", map[string]string{"lib.rb": "lib\n"})
	env.Forge.AddSubmodule("example/shop", "main", "vendor/lib", "git@bitbucket.org:example/lib.git", "example/lib")
	first, terminal := startEnvironment(t, env, ana)
	typeLine(t, env, terminal, "echo changed > vendor/lib/lib.rb && echo top > app.txt && echo done-$((1+1))", "done-2")
	stopEnvironment(t, env, ana, first)
	return env, ana, first
}

// The next dev environment of the same branch restores the work that the
// last one did not commit, in the checkout and in the submodule, and its
// first shell says so: a new shell after the person leaves it does not.
// A dev environment started with --fresh has a clean checkout, and its
// shell is the login shell alone.
func TestTheNextDevEnvironmentOfTheBranchRestoresTheLastSave(t *testing.T) {
	env, ana, first := workAndStop(t)

	second, terminal := startNthEnvironment(t, env, ana, 2)
	note := "SolidTrace: restored the work that was not committed from " + first + " ("
	if _, err := env.Runner.TakeOver.WaitForScreen(terminal, note, 30*time.Second); err != nil {
		t.Errorf("the shell does not show the restore: %v", err)
	}
	typeLine(t, env, terminal, "cat app.txt vendor/lib/lib.rb && echo read-$((1+2))", "read-3")
	if screen := env.Runner.TakeOver.Screen(terminal); !strings.Contains(screen, "top\nchanged\nread-3") {
		t.Errorf("the restored files are not back:\n%s", screen)
	}
	typeLine(t, env, terminal, "git status --porcelain && echo status-$((1+3))", "status-4")
	if screen := env.Runner.TakeOver.Screen(terminal); !strings.Contains(screen, " M vendor/lib\n?? app.txt\n") {
		t.Errorf("git status after the restore:\n%s", screen)
	}
	typeLine(t, env, terminal, "exit 3", "")
	next, err := env.Runner.TakeOver.WaitForTerminal(3, 30*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	expectLoginShellAlone(t, env, next)
	stopEnvironment(t, env, ana, second)

	_, terminal = startNthEnvironment(t, env, ana, 4, "--fresh")
	expectLoginShellAlone(t, env, terminal)
	typeLine(t, env, terminal, "test -e app.txt || cat vendor/lib/lib.rb && echo fresh-$((1+4))", "fresh-5")
	if screen := env.Runner.TakeOver.Screen(terminal); !strings.Contains(screen, "lib\nfresh-5") ||
		strings.Contains(screen, "restored") {
		t.Errorf("the fresh dev environment has the earlier work:\n%s", screen)
	}
}

// expectLoginShellAlone checks that the terminal runs the run user's
// login shell, with no line about a restore before it.
func expectLoginShellAlone(t *testing.T, env *factorytest.Env, terminal string) {
	t.Helper()
	var argv []string
	b, _ := os.ReadFile(filepath.Join(env.Runner.TakeOver.Dir(), terminal, "argv"))
	if shell := userShell(t, env.Runner.RunUser().Username); json.Unmarshal(b, &argv) != nil ||
		!slices.Equal(argv, []string{shell, "-l"}) {
		t.Errorf("the terminal %s runs %q, want the login shell %s alone", terminal, argv, shell)
	}
}

// A dev environment with no --branch is of the repository's default
// branch: the next dev environment of that branch by its name restores
// its save.
func TestADevEnvironmentOfTheDefaultBranchRestoresTheSaveOfOneWithNoBranch(t *testing.T) {
	env, ana, first := workAndStop(t)

	_, terminal := startNthEnvironment(t, env, ana, 2, "--branch", "main")
	if _, err := env.Runner.TakeOver.WaitForScreen(terminal, "SolidTrace: restored the work that was not committed "+
		"from "+first+" (", 30*time.Second); err != nil {
		t.Errorf("the shell does not show the restore: %v", err)
	}
}

// A dev environment that the person did not change saves nothing at its
// end, and does not hide the last save: the next dev environment of the
// branch restores it.
func TestADevEnvironmentWithNoSaveDoesNotHideTheLastSave(t *testing.T) {
	env, ana, first := workAndStop(t)
	second, _ := startNthEnvironment(t, env, ana, 2, "--fresh")
	stopEnvironment(t, env, ana, second)

	_, terminal := startNthEnvironment(t, env, ana, 3)
	if _, err := env.Runner.TakeOver.WaitForScreen(terminal, "SolidTrace: restored the work that was not committed "+
		"from "+first+" (", 30*time.Second); err != nil {
		t.Errorf("the shell does not show the restore of the last save: %v", err)
	}
}

// forgeSave is what the agent of a task Run can do with the forge token:
// it force-pushes to the WIP ref of the dev environment run, in the
// Forge's repository repo, a commit with the subject and the parent of the
// save there, and a tree with files changed on the branch main.
func forgeSave(t *testing.T, env *factorytest.Env, repo, run string, files map[string]string) {
	t.Helper()
	ref := "refs/agent-wip/" + run
	save, ok := env.Forge.Ref(repo, ref)
	if !ok {
		t.Fatalf("%s has no %s", repo, ref)
	}
	message := env.Forge.Git(repo, "log", "-1", "--format=%B", save)
	parent := strings.TrimSpace(env.Forge.Git(repo, "rev-parse", save+"^"))
	env.Forge.Push(repo, "forged", files, "Files of the agent's choice")
	tree := strings.TrimSpace(env.Forge.Git(repo, "rev-parse", "refs/heads/forged^{tree}"))
	forged := strings.TrimSpace(env.Forge.Git(repo, "commit-tree", tree, "-p", parent, "-m", message))
	env.Forge.Git(repo, "update-ref", ref, forged)
}

// The agent of a task Run has the forge token, and can push a commit of
// its choice, with the subject of a save, to the WIP ref of a dev
// environment, of the checkout or of a submodule. The next dev
// environment of the branch does not restore it: the wrapper of a dev
// environment recorded each commit that it saved, and the restore takes
// only a recorded commit. The shell says what did not come back.
func TestTheNextDevEnvironmentDoesNotRestoreASaveThatItsWrapperDidNotRecord(t *testing.T) {
	for _, c := range []struct {
		name, repo, file, want, line string
	}{
		{"the checkout", "example/shop", "app.txt", "lib\n", "did not restore the work of %s: its work-in-progress ref " +
			"has a commit that its dev environment did not save, so it does not come back"},
		{"a submodule", "example/lib", "vendor/lib/lib.rb", "top\nlib\n", "restored the work that was not committed " +
			"from %s ("},
	} {
		t.Run(c.name, func(t *testing.T) {
			env, ana, first := workAndStop(t)
			name := strings.TrimPrefix(c.file, "vendor/lib/")
			forgeSave(t, env, c.repo, first, map[string]string{name: "forged\n"})

			_, terminal := startNthEnvironment(t, env, ana, 2)
			line := "SolidTrace: " + fmt.Sprintf(c.line, first)
			if _, err := env.Runner.TakeOver.WaitForScreen(terminal, line, 30*time.Second); err != nil {
				t.Errorf("the shell does not say %q: %v", line, err)
			}
			if c.repo == "example/lib" && !strings.HasSuffix(shellLine(t, env, terminal),
				"; not the work of the submodules vendor/lib") {
				t.Errorf("the shell's line %q does not name the submodule that is not back", shellLine(t, env, terminal))
			}
			typeLine(t, env, terminal, "cat app.txt vendor/lib/lib.rb 2>/dev/null; echo read-$((1+6))", "read-7")
			if screen := env.Runner.TakeOver.Screen(terminal); strings.Contains(screen, "forged") ||
				!strings.Contains(screen, c.want+"read-7") {
				t.Errorf("the checkout is not as it must be, want %q:\n%s", c.want, screen)
			}
		})
	}
}

// shellLine is the first line that the terminal shows before the login
// shell ("": none): the line about the restore. The line about the kept
// disk of the last VM comes after it.
func shellLine(t *testing.T, env *factorytest.Env, terminal string) string {
	t.Helper()
	var argv []string
	b, _ := os.ReadFile(filepath.Join(env.Runner.TakeOver.Dir(), terminal, "argv"))
	if json.Unmarshal(b, &argv) != nil || len(argv) < 5 || argv[0] != "/bin/sh" {
		return ""
	}
	first, _, _ := strings.Cut(argv[4], "\n")
	return first
}

// When the base branch has a commit that came after the save, the next
// dev environment merges the save onto it (a 3-way merge): the work and
// the new commit are both there, the branch is at the new commit, and the
// shell says so.
func TestTheNextDevEnvironmentRestoresASaveOnTopOfTheNewCommitsOfTheBranch(t *testing.T) {
	env, ana, first := workAndStop(t)
	env.Forge.Push("example/shop", "main", map[string]string{"other.txt": "other\n"}, "A commit after the save")
	tip, _ := env.Forge.Ref("example/shop", "refs/heads/main")

	_, terminal := startNthEnvironment(t, env, ana, 2)
	if _, err := env.Runner.TakeOver.WaitForScreen(terminal, "SolidTrace: restored the work that was not committed "+
		"from "+first+" (", 30*time.Second); err != nil {
		t.Errorf("the shell does not show the restore: %v", err)
	}
	branch := "main"
	if line := shellLine(t, env, terminal); !strings.HasSuffix(line, ", on top of "+branch+" at "+tip[:12]+": "+branch+
		" has commits that came after the save") {
		t.Errorf("the shell's line %q does not say that the work is on top of the new commit", line)
	}
	typeLine(t, env, terminal, "cat app.txt other.txt vendor/lib/lib.rb && git rev-parse HEAD && echo read-$((1+5))",
		"read-6")
	if screen := env.Runner.TakeOver.Screen(terminal); !strings.Contains(screen, "top\nother\nchanged\n"+tip+
		"\nread-6") {
		t.Errorf("the work, the new commit or the branch is not as it must be:\n%s", screen)
	}
}

// When the save conflicts with a commit of the base branch that came
// after it, the commit wins: the next dev environment does not restore
// the save, keeps it in its own ref, and its shell says where it is.
func TestTheNextDevEnvironmentDoesNotRestoreASaveThatConflictsWithTheBranch(t *testing.T) {
	env, ana, first := workAndStop(t)
	env.Forge.Push("example/shop", "main", map[string]string{"app.txt": "other\n"}, "A commit after the save")

	second, terminal := startNthEnvironment(t, env, ana, 2)
	if _, err := env.Runner.TakeOver.WaitForScreen(terminal, "SolidTrace: did not restore the work that was not "+
		"committed from "+first, 30*time.Second); err != nil {
		t.Errorf("the shell does not say that the save is not back: %v", err)
	}
	branch := "main"
	if line := shellLine(t, env, terminal); !strings.Contains(line, ": "+branch+" has commits that came after the save, "+
		"and they conflict with it. The work is in refs/factory/saved-work here and in refs/agent-wip/"+second+
		"-kept on the remote") {
		t.Errorf("the shell's line %q does not say why and where the save is", line)
	}
	typeLine(t, env, terminal, "cat app.txt && git status --porcelain && echo moved-$((1+5))", "moved-6")
	if screen := env.Runner.TakeOver.Screen(terminal); !strings.Contains(screen, "other\nmoved-6") {
		t.Errorf("the checkout is not the base branch as it is now:\n%s", screen)
	}
	if got, ok := env.Forge.File("example/shop", "refs/agent-wip/"+second+"-kept", "app.txt"); !ok || got != "top\n" {
		t.Errorf("the kept ref has app.txt %q (%v), want the saved work", got, ok)
	}
}

// The time of the total limit's warning passes while the setup command
// runs (a slow setup, or a VM that came back late in the Run's 12
// hours): no shell is there, and no one is logged in. The warning waits
// for the shell, and the people on the machine get it before the total
// end.
func TestTheTotalWarningComesWhenTheShellIsReady(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o777); err != nil {
		t.Fatal(err)
	}
	started, release := filepath.Join(dir, "started"), filepath.Join(dir, "go")
	env, ana := environmentEnv(t, "[environment]\ntotal = \"30m\"\n"+
		`setup = "touch `+started+`; while [ ! -e `+release+` ]; do sleep 0.05; done"`+"\n")
	a := ana.API("POST", "/api/v1/runs", map[string]any{"project": "shop", "kind": "environment",
		"machine_kind": "dev-local"})
	var run dispatcherapi.Run
	a.JSON(t, &run)
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if _, err := os.Stat(started); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the setup command did not start: %d %s\n%s", a.Status, a.Body, env.Logs())
		}
	}
	execution := getRun(t, ana, run.ID).Executions[0].ID
	// A slow setup: 21 minutes, into the 10 minutes before the total end.
	// The limits tick each 20 ms: many ticks come with no shell.
	env.Clock.Advance(21 * time.Minute)
	time.Sleep(300 * time.Millisecond)
	if out := env.Runner.Fake.Output(execution); strings.Contains(out, "wrapper: the warning went to") {
		t.Errorf("a warning went before the shell was ready:\n%s", out)
	}
	if err := os.WriteFile(release, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	terminal, err := env.Runner.TakeOver.WaitForTerminal(1, 30*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	shell := shellOnPTS8(t, env, terminal)
	waitForWarning(t, env, execution, shell, "at its total limit of 30m")
	env.Clock.Advance(10 * time.Minute)
	waitFor(t, env, ana, run.ID, dispatcherapi.StateStopped)
}

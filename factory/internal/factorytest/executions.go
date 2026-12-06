package factorytest

import (
	"cmp"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io/fs"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/solidtrace/cli/agentsocket"
	"github.com/solidtrace/cli/command"
	"github.com/solidtrace/factory/dispatcher"
	"github.com/solidtrace/factory/internal/fakedocker"
	"github.com/solidtrace/factory/internal/fakeharness"
	"github.com/solidtrace/factory/internal/fakehc"
	"github.com/solidtrace/factory/internal/fakemetadata"
	"github.com/solidtrace/factory/internal/fakerunner"
	"github.com/solidtrace/factory/internal/killboundary"
	"github.com/solidtrace/factory/wrapper"
)

// The program names of the test binary. Executions starts the test binary
// under these names (symbolic links): as the wrapper, as the harness
// (Claude Code), and as the solidtrace CLI that the agent runs.
const (
	wrapperName    = "factory-wrapper"
	harnessName    = "claude"
	solidtraceName = "solidtrace"
	dockerName     = "docker"
	hcName         = "hc"
)

// MainIfAsked runs the test binary as the wrapper, the harness or the
// solidtrace CLI when its program name asks for it, and exits. Call it
// first in the TestMain of a package that uses Executions.
func MainIfAsked() {
	switch filepath.Base(os.Args[0]) {
	case wrapperName:
		if len(os.Args) > 1 && os.Args[1] == wrapper.StopHookCommand {
			os.Exit(wrapper.StopHook(os.Stdin, os.Stdout, os.Stderr, os.Getenv))
		}
		if len(os.Args) > 1 && os.Args[1] == wrapper.HarnessEnvCommand {
			os.Exit(wrapper.HarnessEnv(os.Args[2:], os.Environ(), os.Stderr))
		}
		os.Exit(wrapper.Main(context.Background(), os.Getenv, os.Environ(), os.Stderr))
	case harnessName:
		os.Exit(fakeharness.Main(os.Args[1:], os.Stdin, os.Stdout, os.Stderr, os.Getenv))
	case dockerName:
		os.Exit(fakedocker.Main(os.Args[1:], os.Getenv, os.Stdout, os.Stderr))
	case hcName:
		os.Exit(fakehc.Main(os.Args[1:], os.Getenv, os.Stdout, os.Stderr))
	case solidtraceName:
		home, _ := os.UserHomeDir()
		os.Exit(command.Run(context.Background(), os.Args[1:], command.Env{
			Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr,
			ConfigDir:         filepath.Join(os.TempDir(), "solidtrace-agent-config"),
			HTTP:              &http.Client{Timeout: 30 * time.Second},
			Now:               time.Now,
			Version:           "0.0.0-test",
			AgentSocket:       os.Getenv(agentsocket.Env),
			ClaudeSessionID:   os.Getenv(command.ClaudeSessionEnv),
			ClaudeProjectsDir: command.ClaudeProjectsDir(os.Getenv, home),
		}))
	}
}

// Option changes the environment that New makes.
type Option func(*Env)

// Executions gives the Dispatcher the fake Runner (each Execution is a
// local wrapper process, with the scripted harness), a fake Runner
// identity (a JWKS and the JWTs it signs), and the fake Forge, which holds
// each Project's repository. The test binary's TestMain must call
// MainIfAsked.
//
// The wrapper starts each harness in its kill boundary, a child cgroup.
// So the tests need a cgroup v2 that they can write to: root, or a
// delegated cgroup (such as a systemd-run --user --scope with
// Delegate=yes). Where there is none, the test skips with the reason, or
// fails when killboundary.EnvRequired is set.
func Executions(e *Env) {
	e.t.Helper()
	if err := killboundary.Check(); err != nil {
		if os.Getenv(killboundary.EnvRequired) != "" {
			e.t.Fatalf("the wrapper's kill boundary is not available, and %s is set: %v", killboundary.EnvRequired, err)
		}
		e.t.Skipf("the wrapper's kill boundary is not available here, so this test skips (run it as root or in a delegated cgroup v2): %v", err)
	}
	runUser, err := testRunUser()
	if err != nil {
		if os.Getenv(killboundary.EnvRequired) != "" {
			e.t.Fatalf("%v, and %s is set", err, killboundary.EnvRequired)
		}
		e.t.Skipf("%v, so this test skips", err)
	}
	r, err := newRunner(e, runUser)
	if err != nil {
		e.t.Fatalf("start the fake Runner: %v", err)
	}
	e.Runner = r
	// The operator command needs the database that the Dispatcher makes
	// at its first start.
	e.afterStart = append(e.afterStart, func() { e.AddAccount(DefaultAccount, DefaultAccountToken) })
	// The wrappers' limits read the environment's clock.
	e.Clock.mu.Lock()
	e.Clock.machines, e.Clock.beforeMove = r.clockFile(), r.renewIdentities
	writeClock(e.Clock.machines, e.Clock.now)
	e.Clock.mu.Unlock()
}

// WithRunner gives the Dispatcher runner in place of the fake Runner,
// such as the Nomad Runner on the local factory stack. As with
// Executions, Project gives each Project a repository on the fake Forge
// and a connection.
func WithRunner(runner dispatcher.Runner) Option {
	return func(e *Env) {
		e.runner = runner
		// Each Execution needs a free account in the pool.
		e.afterStart = append(e.afterStart, func() { e.AddAccount(DefaultAccount, DefaultAccountToken) })
	}
}

// EnvRunUser names the run user of the wrappers when the tests run as root,
// as the wrapper runs on an agent machine (the local factory stack runs
// them so, with the run user agent). As another user, the tests run the
// wrappers with that user as the run user, and no user changes.
const EnvRunUser = "FACTORYTEST_RUN_USER"

// testRunUser is the run user of the wrappers.
func testRunUser() (*user.User, error) {
	if os.Geteuid() != 0 {
		return user.Current()
	}
	name := os.Getenv(EnvRunUser)
	if name == "" {
		return nil, fmt.Errorf("the tests run as root and %s names no run user", EnvRunUser)
	}
	return user.Lookup(name)
}

// DefaultAccount is the subscription account that the Executions option
// adds to the pool, with the token DefaultAccountToken. A test that needs
// other accounts adds them, or removes this one.
const (
	DefaultAccount      = "pool-1"
	DefaultAccountToken = "sk-ant-oat01-factorytest-pool-1"
)

// Runner is the fake Runner as the Dispatcher sees it: it starts each
// Execution's wrapper with the fakerunner, and signs each wrapper's
// workload identity JWT with its own key.
type Runner struct {
	env *Env
	// Fake is the fakerunner, to lose a machine or read a wrapper's output.
	Fake *fakerunner.Runner
	// Docker is the fake Docker of the agent and of the wrapper's end.
	Docker *fakedocker.Docker
	// TakeOver is the fake hc of the take-over: the test is the person at
	// its terminals.
	TakeOver *fakehc.HC
	// Metadata is the Machine notice of each Execution's machine.
	Metadata *fakemetadata.Server
	dir      string
	bin      string
	key      *rsa.PrivateKey
	jwks     *httptest.Server

	mu         sync.Mutex
	scripts    []string
	executions []string
	// kinds are the machine kinds that the Dispatcher asked for, by
	// Execution.
	kinds map[string]string
	// nodes are the nodes that the Dispatcher asked for, by Execution: the
	// VM of a dev environment.
	nodes    map[string]string
	harness  string
	runUser  *user.User
	broken   bool
	noDocker bool
	// uploadEvery is the wrappers' upload interval (0: UploadEvery).
	uploadEvery time.Duration
	pathFirst   string
	before      func(execution string)
	// held is true while the Runner has no machine (HoldMachines), and
	// waiting are the wrappers that wait for one.
	held    bool
	waiting []fakerunner.Execution
	// keepSessions gives each Execution the same Claude Code directory.
	keepSessions bool
	// realHC is the real hc of the agent machine, in place of the fake
	// (UseRealHC).
	realHC string
	// inAllocation are the Executions that a wrapper started with no
	// dispatch (a take-over), for the clean-up of their cgroups.
	inAllocation []string
}

// InAllocation tells the Runner of an Execution that a wrapper started in
// the allocation of another one (a take-over): the test's clean-up kills
// and removes its cgroup too, as a lost machine takes it with it.
func (r *Runner) InAllocation(execution string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !slices.Contains(r.inAllocation, execution) {
		r.inAllocation = append(r.inAllocation, execution)
	}
}

// EnvRealHC names the real hc of the agent machine, for the cases that
// use it (UseRealHC): the local factory stack sets it.
const EnvRealHC = "FACTORYTEST_HC"

// UseRealHC makes the next wrappers use the real hc that EnvRealHC names,
// with the run user's own home as WRAPPER_HOME, as on an agent machine:
// then a person's 'sudo -u <run user> hc connect' reaches the wrapper's
// core. With no EnvRealHC, or not as root, the test skips. Only the local
// factory stack runs it: the dev box's hc core holds a person's
// terminals.
func (r *Runner) UseRealHC() string {
	r.env.t.Helper()
	program := os.Getenv(EnvRealHC)
	if program == "" || os.Geteuid() != 0 {
		r.env.t.Skip("the real hc runs only as root on an agent machine, with " + EnvRealHC)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.realHC = program
	return program
}

// HCProgram is the fake hc program, for a core that the test starts
// itself (fakehc.HC.StartCore).
func (r *Runner) HCProgram() string { return filepath.Join(r.bin, hcName) }

func (r *Runner) hc() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.realHC != "" {
		return r.realHC
	}
	return filepath.Join(r.bin, hcName)
}

// KeepAgentSessions gives the next Executions one Claude Code directory
// that stays after each Execution. A later Execution does not need it to
// resume the Run's Agent session: the wrapper restores the Agent session
// directory from the recorder's download on each machine. A test uses it
// only to look at what the harness left in the directory.
func (r *Runner) KeepAgentSessions() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.keepSessions = true
}

// BeforeDispatch makes the Runner call f with the id of the next
// Execution that it starts, before it starts the Execution's wrapper: the
// Execution is dispatched and has no task call yet.
func (r *Runner) BeforeDispatch(f func(execution string)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.before = f
}

// PathFirst puts dir first in the PATH of the next Executions' wrappers,
// before the test binary's programs: a test puts a program there that
// records how the wrapper runs it, such as git.
func (r *Runner) PathFirst(dir string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.pathFirst = dir
}

// BreakWrapper makes the next Execution's wrapper start with no Dispatcher
// URL setting, so that it exits with code 2 before its end call.
func (r *Runner) BreakWrapper() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.broken = true
}

// HoldClock stops the agent machines' clock at its time: the wrappers'
// limits do not pass when the environment's clock moves, as when a
// wrapper's timers fail. The Dispatcher's clock still moves.
func (r *Runner) HoldClock() {
	r.env.Clock.mu.Lock()
	defer r.env.Clock.mu.Unlock()
	r.env.Clock.held = true
}

// clockFile is the file of the agent machines' clock.
func (r *Runner) clockFile() string { return filepath.Join(r.dir, "clock") }

// renewIdentities renews the workload identity JWT of each Execution
// before the environment's clock moves to next: each new JWT is valid
// from now until 1 hour after next, so no call of a wrapper finds its JWT
// not valid while the clock moves.
func (r *Runner) renewIdentities(next time.Time) {
	for _, execution := range r.Dispatched() {
		claims := r.Claims(Workload(execution))
		claims["exp"] = next.Add(time.Hour).Unix()
		r.writeIdentity(execution, r.Sign(claims))
	}
}

// MachineRoot is the fake machine of the wrappers' idle rule of a dev
// environment (wrapper.EnvMachineRoot): its proc/, run/utmp and dev/pts/
// are empty, until a test puts a person there.
func (r *Runner) MachineRoot() string { return filepath.Join(r.dir, "machine") }

// Wrapper is the wrapper program.
func (r *Runner) Wrapper() string { return filepath.Join(r.bin, wrapperName) }

// NoDocker gives the next Executions' wrappers no docker program, as on a
// machine with no Docker.
func (r *Runner) NoDocker() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.noDocker = true
}

// UploadsEvery makes d the upload interval of the next Executions'
// wrappers. A test that must see what only the last upload pass sends
// gives a d that no Execution reaches.
func (r *Runner) UploadsEvery(d time.Duration) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.uploadEvery = d
}

// Harness is the scripted harness program (Claude Code's place).
func (r *Runner) Harness() string { return filepath.Join(r.bin, harnessName) }

// UseHarness makes program the harness of the next Executions ("" is the
// scripted harness again). A test uses it for a harness that changes the
// command line before it starts Harness.
func (r *Runner) UseHarness(program string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.harness = program
}

// keyID is the kid of the fake Runner's key.
const keyID = "fake-runner-key"

func newRunner(e *Env, runUser *user.User) (*Runner, error) {
	// A short directory: a Unix socket path has at most 107 bytes.
	dir, err := os.MkdirTemp("", "factorytest-")
	if err != nil {
		return nil, err
	}
	e.t.Cleanup(func() { os.RemoveAll(dir) })
	self, err := os.Executable()
	if err != nil {
		return nil, err
	}
	r := &Runner{env: e, dir: dir, bin: filepath.Join(dir, "bin"), runUser: runUser}
	if err := os.MkdirAll(r.bin, 0o755); err != nil {
		return nil, err
	}
	// As root, the run user reaches the programs, the scripts and the
	// Executions' directories, and cannot change them.
	if err := os.Chmod(dir, 0o711); err != nil {
		return nil, err
	}
	for _, name := range []string{wrapperName, harnessName, solidtraceName, dockerName, hcName} {
		if err := os.Symlink(self, filepath.Join(r.bin, name)); err != nil {
			return nil, err
		}
	}
	// Never the dev box's real mount: the fake writes its arguments to
	// Mounts. For a mount of the kept disk, it copies the folder of the
	// kept disk (PreviousDisk) to the target, as a bind shows it there. A
	// tmpfs mount (the secrets) changes nothing.
	if err := os.MkdirAll(r.PreviousDisk(), 0o755); err != nil {
		return nil, err
	}
	mount := "#!/bin/sh\nprintf '%s\\n' \"$*\" >>'" + r.Mounts() + "'\n" +
		"[ \"$1 $2\" != '-t tmpfs' ] || exit 0\n" +
		"for target; do :; done\n" +
		"cp -R '" + r.PreviousDisk() + "/.' \"$target\"\n"
	if err := os.WriteFile(filepath.Join(r.bin, "mount"), []byte(mount), 0o755); err != nil {
		return nil, err
	}
	if r.key, err = rsa.GenerateKey(rand.Reader, 2048); err != nil {
		return nil, err
	}
	r.jwks = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"keys": []any{map[string]string{
			"kty": "RSA", "kid": keyID, "alg": "RS256", "use": "sig",
			"n": base64.RawURLEncoding.EncodeToString(r.key.N.Bytes()),
			"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(r.key.E)).Bytes()),
		}}})
	}))
	e.t.Cleanup(r.jwks.Close)
	r.Fake, err = fakerunner.New(fakerunner.Options{
		Command:     []string{filepath.Join(r.bin, wrapperName)},
		Dir:         filepath.Join(dir, "executions"),
		KillTimeout: 3 * time.Second,
	})
	if err != nil {
		return nil, err
	}
	if r.Docker, err = fakedocker.New(filepath.Join(dir, "docker")); err != nil {
		return nil, err
	}
	if r.TakeOver, err = fakehc.New(filepath.Join(dir, "hc")); err != nil {
		return nil, err
	}
	// Never the dev box's /proc and utmp: a person's hc connect there is
	// not on the fake machine.
	for _, d := range []string{"proc", "dev/pts", "run"} {
		if err := os.MkdirAll(filepath.Join(r.MachineRoot(), d), 0o755); err != nil {
			return nil, err
		}
	}
	r.Metadata = fakemetadata.New()
	e.t.Cleanup(r.Metadata.Close)
	if err := r.forRunUser(filepath.Join(dir, "docker"), filepath.Join(dir, "agent-config")); err != nil {
		return nil, err
	}
	// After the fakerunner's Close (cleanups run last first): a lost
	// machine's wrapper leaves its child cgroup, which a real lost machine
	// takes with it.
	e.t.Cleanup(r.removeCgroups)
	e.t.Cleanup(r.Fake.Close)
	return r, nil
}

// Agent queues the script of the harness of the next Execution that the
// Runner starts: lines of a fakeharness stream. An Execution with no
// queued script plays the recorded stream turn-with-tool-call.
func (r *Runner) Agent(lines ...string) {
	r.env.t.Helper()
	f, err := os.CreateTemp(r.dir, "agent-*.jsonl")
	if err == nil {
		_, err = f.WriteString(strings.Join(lines, "\n") + "\n")
		f.Close()
	}
	if err == nil {
		// The harness runs as the run user.
		err = os.Chmod(f.Name(), 0o644)
	}
	if err != nil {
		r.env.t.Fatal(err)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.scripts = append(r.scripts, f.Name())
}

// VM is the machine name of the fake Runner's wrapper of an Execution:
// each dispatched Execution is on its own machine.
func VM(execution string) string { return "agent-vm-" + execution }

// TakeOverAttach is the Take-over setting of the fake Runner's wrappers.
const TakeOverAttach = "docker exec -i -u engineer {vm} sudo -u {run_user} hc connect"

// Workload is the subject of the fake JWT of an Execution.
func Workload(execution string) string { return "fake-runner:" + execution }

// Dispatch starts the Execution's wrapper with a workload identity JWT.
func (r *Runner) Dispatch(ctx context.Context, x dispatcher.RunnerExecution) (string, error) {
	r.mu.Lock()
	before := r.before
	r.before = nil
	r.mu.Unlock()
	if before != nil {
		before(x.Execution)
	}
	workload := Workload(x.Execution)
	// The JWT is written when the wrapper starts (startWrapper), at the
	// clock of that time, as Nomad gives one to an allocation that starts.
	identity := filepath.Join(r.dir, "identity-"+x.Execution+".jwt")
	harness := "FAKE_HARNESS_STREAM=turn-with-tool-call"
	r.mu.Lock()
	if len(r.scripts) > 0 {
		harness = "FAKE_HARNESS_SCRIPT=" + r.scripts[0]
		r.scripts = r.scripts[1:]
	}
	r.executions = append(r.executions, x.Execution)
	if r.kinds == nil {
		r.kinds = map[string]string{}
	}
	r.kinds[x.Execution] = x.MachineKind
	if r.nodes == nil {
		r.nodes = map[string]string{}
	}
	r.nodes[x.Execution] = x.Node
	program := r.harness
	path := r.bin + string(os.PathListSeparator) + os.Getenv("PATH")
	if r.pathFirst != "" {
		path = r.pathFirst + string(os.PathListSeparator) + path
	}
	broken := r.broken
	r.broken = false
	docker := filepath.Join(r.bin, dockerName)
	claudeConfig := ""
	if r.keepSessions {
		claudeConfig = filepath.Join(r.dir, "claude")
	}
	if r.noDocker {
		docker = filepath.Join(r.dir, "no-docker", dockerName)
	}
	uploadEvery := cmp.Or(r.uploadEvery, UploadEvery)
	r.mu.Unlock()
	if program == "" {
		program = r.Harness()
	}
	env := []string{
		wrapper.EnvDispatcherURL + "=" + r.env.URL(),
		wrapper.EnvExecution + "=" + x.Execution,
		// Not the working directory, which the run user cannot reach (the
		// fake Runner's task directory), as on an agent machine.
		wrapper.EnvDir + "=" + r.ExecutionDir(x.Execution),
		wrapper.EnvIdentityFile + "=" + identity,
		wrapper.EnvHarness + "=" + program,
		wrapper.EnvRunUser + "=" + r.runUser.Username,
		// Never the dev box's real Docker: the end kills each container.
		wrapper.EnvDocker + "=" + docker,
		fakedocker.EnvDir + "=" + r.Docker.Dir(),
		// Never the dev box's real hc: its core holds a person's
		// terminals.
		wrapper.EnvHC + "=" + r.hc(),
		fakehc.EnvDir + "=" + r.TakeOver.Dir(),
		wrapper.EnvMachineRoot + "=" + r.MachineRoot(),
		wrapper.EnvMount + "=" + filepath.Join(r.bin, "mount"),
		wrapper.EnvPreviousDisk + "=" + r.PreviousDisk(),
		wrapper.EnvVM + "=" + VM(x.Execution),
		wrapper.EnvTakeOverAttach + "=" + TakeOverAttach,
		// Each Execution is on its own machine: its own workspace and run
		// user's home. The Executions for one node (the VM of a dev
		// environment) are on its disk: a VM that came back. The caches
		// are of the Runner, as on a VM that keeps them across
		// Executions.
		wrapper.EnvWorkspace + "=" + r.Workspace(x.Execution),
		wrapper.EnvHome + "=" + r.Home(x.Execution),
		wrapper.EnvCache + "=" + r.Cache(),
		harness,
		"PATH=" + path,
		// The agent's solidtrace has no sign-in of a person.
		"SOLIDTRACE_CONFIG_DIR=" + filepath.Join(r.dir, "agent-config"),
		wrapper.EnvUploadEvery + "=" + uploadEvery.String(),
		// Each Execution is on a machine of its own, with GCE's Machine
		// notice.
		wrapper.EnvMachineNotice + "=gce",
		wrapper.EnvMetadataURL + "=" + r.Metadata.URL(x.Execution),
		// The wrapper gives the harness its own Claude Code directories.
		"CLAUDE_CONFIG_DIR=" + claudeConfig, "CLAUDE_CODE_PROJECT_DIR_NAME=",
	}
	// The wrappers' limits read the environment's clock, unless it is the
	// wall clock.
	if !r.env.Clock.real {
		env = append(env, wrapper.EnvClockFile+"="+r.clockFile())
	}
	if r.env.Proxy != nil {
		env = append(env, "HTTP_PROXY="+r.env.Proxy.URL(), "NO_PROXY=", "no_proxy=")
	}
	if broken {
		env = env[1:]
	}
	r.mu.Lock()
	if r.held {
		r.waiting = append(r.waiting, fakerunner.Execution{ID: x.Execution, Env: env})
		r.mu.Unlock()
		return workload, nil
	}
	r.mu.Unlock()
	return workload, r.startWrapper(ctx, fakerunner.Execution{ID: x.Execution, Env: env})
}

// startWrapper writes the Execution's workload identity JWT, at the
// environment's clock, and starts its wrapper. A wrapper that waited for
// a machine (HoldMachines) while the clock moved gets a JWT that is valid
// now, not one of its dispatch.
func (r *Runner) startWrapper(ctx context.Context, x fakerunner.Execution) error {
	path := filepath.Join(r.dir, "identity-"+x.ID+".jwt")
	if err := os.WriteFile(path, []byte(r.Identity(Workload(x.ID))), 0o600); err != nil {
		return err
	}
	return r.Fake.Dispatch(ctx, x)
}

// HoldMachines makes the Runner have no machine for the next
// Executions, as when the group cannot get Spot capacity: each dispatch
// gives its workload, and the wrapper starts only at GiveMachines.
func (r *Runner) HoldMachines() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.held = true
}

// GiveMachines starts the wrapper of each Execution that waits for a
// machine, and of each later one.
func (r *Runner) GiveMachines() {
	r.env.t.Helper()
	r.mu.Lock()
	waiting := r.waiting
	r.held, r.waiting = false, nil
	r.mu.Unlock()
	for _, x := range waiting {
		if err := r.startWrapper(context.Background(), x); err != nil {
			r.env.t.Fatal(err)
		}
	}
}

// Waiting are the Executions that wait for a machine (HoldMachines).
func (r *Runner) Waiting() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var ids []string
	for _, x := range r.waiting {
		ids = append(ids, x.ID)
	}
	return ids
}

// Preempt says on the Machine notice of the Execution's machine that the
// machine will be taken back.
func (r *Runner) Preempt(execution string) { r.Metadata.Preempt(execution) }

// Signal sends sig to the Execution's wrapper, as the machine's shutdown
// does.
func (r *Runner) Signal(execution string, sig os.Signal) {
	r.env.t.Helper()
	if err := r.Fake.Signal(execution, sig); err != nil {
		r.env.t.Fatal(err)
	}
}

// RunUser is the run user of the wrappers (see EnvRunUser).
func (r *Runner) RunUser() *user.User { return r.runUser }

// forRunUser gives each directory under each of dirs (made when it is not
// there) to the run user, when the tests run as root: the agent's fake
// Docker and solidtrace CLI write there.
func (r *Runner) forRunUser(dirs ...string) error {
	if os.Geteuid() != 0 {
		return nil
	}
	uid, _ := strconv.Atoi(r.runUser.Uid)
	gid, _ := strconv.Atoi(r.runUser.Gid)
	for _, dir := range dirs {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil || !d.IsDir() {
				return err
			}
			return os.Chown(path, uid, gid)
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// SharedDir makes the directory name under the Runner's directory, which
// the run user can write (as root, a test's own t.TempDir is root's
// only), and gives its path.
func (r *Runner) SharedDir(name string) string {
	r.env.t.Helper()
	dir := filepath.Join(r.dir, "shared", name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		r.env.t.Fatal(err)
	}
	if err := r.forRunUser(filepath.Join(r.dir, "shared"), dir); err != nil {
		r.env.t.Fatal(err)
	}
	return dir
}

// RenewIdentity writes a new workload identity JWT for the Execution, at
// the environment's clock, to the file that its wrapper reads, as the
// Runner does before the old JWT expires.
func (r *Runner) RenewIdentity(execution string) {
	r.env.t.Helper()
	r.writeIdentity(execution, r.Identity(Workload(execution)))
}

func (r *Runner) writeIdentity(execution, jwt string) {
	r.env.t.Helper()
	path := filepath.Join(r.dir, "identity-"+execution+".jwt")
	if err := os.WriteFile(path+".new", []byte(jwt), 0o600); err != nil {
		r.env.t.Fatal(err)
	}
	if err := os.Rename(path+".new", path); err != nil {
		r.env.t.Fatal(err)
	}
}

// Events gives the fakerunner's events as the Dispatcher reads them.
func (r *Runner) Events(ctx context.Context, from int) ([]dispatcher.RunnerEvent, error) {
	evs, err := r.Fake.Events(ctx, from)
	out := make([]dispatcher.RunnerEvent, len(evs))
	for i, ev := range evs {
		out[i] = dispatcher.RunnerEvent{Execution: ev.Execution, State: string(ev.State), Ended: ev.State.Ended(),
			Lost: ev.State == fakerunner.Lost, ExitCode: ev.ExitCode}
	}
	return out, err
}

// Workload gives the workload of a checked JWT: its subject, which is
// Workload of the Execution, for a workload that the Runner started.
func (r *Runner) Workload(_ context.Context, identity dispatcher.Identity) (string, error) {
	execution, ok := strings.CutPrefix(identity.Subject, Workload(""))
	if !ok {
		return "", dispatcher.ErrUnknownWorkload
	}
	if _, known := r.Fake.State(execution); !known {
		return "", dispatcher.ErrUnknownWorkload
	}
	return identity.Subject, nil
}

// Stop stops the Execution's wrapper, as Nomad stops a task.
func (r *Runner) Stop(ctx context.Context, workload string) error {
	execution, ok := strings.CutPrefix(workload, Workload(""))
	if !ok {
		return fmt.Errorf("factorytest: no workload %q", workload)
	}
	return r.Fake.Stop(ctx, execution)
}

// JWKSURL is the fake Runner's key set.
func (r *Runner) JWKSURL() string { return r.jwks.URL }

// Dispatched are the ids of the Executions that the Runner started, in
// order.
func (r *Runner) Dispatched() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string{}, r.executions...)
}

// MachineKind is the machine kind that the Dispatcher asked for when it
// dispatched the Execution ("" is the operator's default kind).
func (r *Runner) MachineKind(execution string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.kinds[execution]
}

// machine is the name of an Execution's machine: its node, else its own.
func (r *Runner) machine(execution string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return cmp.Or(r.nodes[execution], execution)
}

// Workspace is the folder of an Execution's checkouts (WRAPPER_WORKSPACE).
func (r *Runner) Workspace(execution string) string {
	return filepath.Join(r.dir, "machines", r.machine(execution), "workspace")
}

// Home is the run user's home of an Execution (WRAPPER_HOME).
func (r *Runner) Home(execution string) string {
	r.mu.Lock()
	real := r.realHC != ""
	r.mu.Unlock()
	if real {
		return r.runUser.HomeDir
	}
	return filepath.Join(r.dir, "machines", r.machine(execution), "home")
}

// PreviousDisk is the kept disk that each machine has (WRAPPER_PREVIOUS_DISK):
// a folder, which the fake mount copies to ~/previous.
func (r *Runner) PreviousDisk() string { return filepath.Join(r.dir, "previous-disk") }

// Mounts is the file of the fake mount's arguments, one line for each
// mount.
func (r *Runner) Mounts() string { return filepath.Join(r.dir, "mounts") }

// ExecutionDir is the wrapper's directory of the Execution execution
// (WRAPPER_DIR), with its secrets directory.
func (r *Runner) ExecutionDir(execution string) string {
	return filepath.Join(r.dir, "executions", execution)
}

// Cache is the caches folder of each Execution (WRAPPER_CACHE).
func (r *Runner) Cache() string { return filepath.Join(r.dir, "cache") }

// UploadEvery is how often each wrapper uploads during an Execution.
const UploadEvery = 100 * time.Millisecond

// ProjectDir is the Claude Code project directory of an Execution: the
// one folder in <home>/.claude/projects ("" when there is not one). The
// usual end deletes the home; the preemption handler keeps it.
func (r *Runner) ProjectDir(execution string) string {
	dirs, _ := filepath.Glob(filepath.Join(r.Home(execution), ".claude", "projects", "*"))
	if len(dirs) != 1 {
		return ""
	}
	return dirs[0]
}

// Socket is the path of the agent's socket of an Execution.
func (r *Runner) Socket(execution string) string {
	return filepath.Join(r.dir, "executions", execution, "agent.sock")
}

// Claims are the claims of a valid workload identity JWT for workload,
// at the environment's clock.
func (r *Runner) Claims(workload string) map[string]any {
	now := r.env.Clock.Now()
	return map[string]any{"sub": workload, "aud": []string{dispatcher.IdentityAudience},
		"iat": now.Unix(), "nbf": now.Unix(), "exp": now.Add(time.Hour).Unix(),
		"nomad_job_id": "factory-execution/dispatch-" + workload}
}

// Identity is a valid workload identity JWT for workload.
func (r *Runner) Identity(workload string) string { return r.Sign(r.Claims(workload)) }

// Sign signs claims with the fake Runner's key.
func (r *Runner) Sign(claims map[string]any) string { return sign(r.key, "RS256", claims) }

// SignWithAlg signs claims with the fake Runner's key (RS256), with alg in
// the JWT's header: the signature is correct, and only the alg is wrong.
func (r *Runner) SignWithAlg(alg string, claims map[string]any) string {
	return sign(r.key, alg, claims)
}

// Forged signs claims with a key that is not the fake Runner's, with the
// Runner's key id.
func (r *Runner) Forged(claims map[string]any) string {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		r.env.t.Fatal(err)
	}
	return sign(key, "RS256", claims)
}

func sign(key *rsa.PrivateKey, alg string, claims map[string]any) string {
	header, _ := json.Marshal(map[string]string{"alg": alg, "typ": "JWT", "kid": keyID})
	body, _ := json.Marshal(claims)
	signed := base64.RawURLEncoding.EncodeToString(header) + "." + base64.RawURLEncoding.EncodeToString(body)
	digest := sha256.Sum256([]byte(signed))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	if err != nil {
		panic(err)
	}
	return signed + "." + base64.RawURLEncoding.EncodeToString(sig)
}

// ForgeConnection is the name of the forge connection that Project names
// when the environment has Executions.
const ForgeConnection = "forge"

// removeCgroups kills and removes the child cgroup that an Execution's
// wrapper left.
func (r *Runner) removeCgroups() {
	r.mu.Lock()
	extra := slices.Clone(r.inAllocation)
	r.mu.Unlock()
	for _, execution := range append(r.Dispatched(), extra...) {
		b, err := killboundary.Reopen(wrapper.CgroupName(execution))
		if err != nil {
			continue
		}
		b.Kill()
		if err := b.Remove(5 * time.Second); err != nil {
			r.env.t.Errorf("factorytest: %v", err)
		}
	}
}

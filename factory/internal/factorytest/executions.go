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

const (
	wrapperName    = "factory-wrapper"
	harnessName    = "claude"
	solidtraceName = "solidtrace"
	dockerName     = "docker"
	hcName         = "hc"
)

func MainIfAsked() {
	switch filepath.Base(os.Args[0]) {
	case wrapperName:
		if len(os.Args) > 1 && os.Args[1] == wrapper.StopHookCommand {
			os.Exit(wrapper.StopHook(os.Stdin, os.Stdout, os.Stderr, os.Getenv))
		}
		if len(os.Args) > 1 && os.Args[1] == wrapper.SubagentHookCommand {
			wrapper.SubagentHook(os.Stdin, os.Getenv)
			os.Exit(0)
		}
		if len(os.Args) > 1 && os.Args[1] == wrapper.HarnessEnvCommand {
			os.Exit(wrapper.HarnessEnv(os.Args[2:], os.Environ(), os.Stderr))
		}
		if len(os.Args) > 1 && os.Args[1] == wrapper.PrepareShellsCommand {
			os.Exit(wrapper.PrepareShells(os.Args[2:], os.Stderr))
		}
		if len(os.Args) > 1 && os.Args[1] == wrapper.MCPHeadersCommand {
			os.Exit(wrapper.MCPHeaders(os.Args[2:], os.Stdout, os.Stderr))
		}
		if len(os.Args) > 1 && os.Args[1] == wrapper.InstallPluginCommand {
			os.Exit(wrapper.InstallPlugin(os.Args[2:], os.Stderr))
		}
		if len(os.Args) > 1 && os.Args[1] == wrapper.RepoPluginsCommand {
			if _, err := os.Stat(filepath.Join(filepath.Dir(os.Args[0]), repoPluginsFails)); err == nil {
				fmt.Fprintln(os.Stderr, "the test makes repo-plugins fail")
				os.Exit(1)
			}
			os.Exit(wrapper.RepoPlugins(os.Args[2:], os.Stdout, os.Stderr))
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
			OrganizationURL:   os.Getenv(agentsocket.OrganizationURLEnv),
			ClaudeSessionID:   os.Getenv(command.ClaudeSessionEnv),
			ClaudeProjectsDir: command.ClaudeProjectsDir(os.Getenv, home),
		}))
	}
}

type Option func(*Env)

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
	e.afterStart = append(e.afterStart, func() { e.AddAccount(DefaultAccount, DefaultAccountToken) })
	e.Clock.mu.Lock()
	e.Clock.machines, e.Clock.beforeMove = r.clockFile(), r.renewIdentities
	writeClock(e.Clock.machines, e.Clock.now)
	e.Clock.mu.Unlock()
}

func WithRunner(runner dispatcher.Runner) Option {
	return func(e *Env) {
		e.runner = runner
		e.afterStart = append(e.afterStart, func() { e.AddAccount(DefaultAccount, DefaultAccountToken) })
	}
}

const EnvRunUser = "FACTORYTEST_RUN_USER"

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

const (
	DefaultAccount      = "pool-1"
	DefaultAccountToken = "sk-ant-oat01-factorytest-pool-1"
)

type Runner struct {
	env      *Env
	Fake     *fakerunner.Runner
	Docker   *fakedocker.Docker
	TakeOver *fakehc.HC
	Metadata *fakemetadata.Server
	dir      string
	bin      string
	key      *rsa.PrivateKey
	jwks     *httptest.Server

	mu           sync.Mutex
	scripts      []string
	executions   []string
	kinds        map[string]string
	nodes        map[string]string
	harness      string
	vector       string
	runUser      *user.User
	broken       bool
	docker       dockerProgram
	uploadEvery  time.Duration
	pathFirst    string
	before       func(execution string)
	held         bool
	waiting      []fakerunner.Execution
	keepSessions bool
	realHC       string
	inAllocation []string
	notMounted   bool
}

// NoDataDiskMount gives the wrappers of the next Executions a VM whose
// workspace and home are not mount points, as on a dev VM whose data disk
// is not mounted. Else the machine's mountinfo lists them, as a dev VM's
// data disk does.
func (r *Runner) NoDataDiskMount() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.notMounted = true
}

func (r *Runner) mount(dirs ...string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.notMounted {
		dirs = nil
	}
	path := filepath.Join(r.MachineRoot(), "proc", "self", "mountinfo")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o644)
	if err != nil {
		return err
	}
	for _, dir := range dirs {
		if _, err := fmt.Fprintf(f, "1 1 0:1 / %s rw - ext4 /dev/data rw\n", dir); err != nil {
			f.Close()
			return err
		}
	}
	return f.Close()
}

func (r *Runner) InAllocation(execution string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !slices.Contains(r.inAllocation, execution) {
		r.inAllocation = append(r.inAllocation, execution)
	}
}

const EnvRealHC = "FACTORYTEST_HC"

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

func (r *Runner) HCProgram() string { return filepath.Join(r.bin, hcName) }

func (r *Runner) hc() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.realHC != "" {
		return r.realHC
	}
	return filepath.Join(r.bin, hcName)
}

func (r *Runner) KeepAgentSessions() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.keepSessions = true
}

func (r *Runner) BeforeDispatch(f func(execution string)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.before = f
}

func (r *Runner) PathFirst(dir string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.pathFirst = dir
}

func (r *Runner) BreakWrapper() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.broken = true
}

func (r *Runner) HoldClock() {
	r.env.Clock.mu.Lock()
	defer r.env.Clock.mu.Unlock()
	r.env.Clock.held = true
}

func (r *Runner) clockFile() string { return filepath.Join(r.dir, "clock") }

func (r *Runner) claudeTemplate() string { return filepath.Join(r.dir, "claude.json") }

func (r *Runner) PluginMarketplace() string { return filepath.Join(r.dir, "marketplace") }

const PluginVersion = "0.0.0-test"

func (r *Runner) renewIdentities(next time.Time) {
	for _, execution := range r.Dispatched() {
		claims := r.Claims(Workload(execution))
		claims["exp"] = next.Add(time.Hour).Unix()
		r.writeIdentity(execution, r.Sign(claims))
	}
}

func (r *Runner) MachineRoot() string { return filepath.Join(r.dir, "machine") }

func (r *Runner) Wrapper() string { return filepath.Join(r.bin, wrapperName) }

// dockerProgram is the WRAPPER_DOCKER of the next Executions' wrappers.
// The last call of MissingDocker or EmptyDocker sets it.
type dockerProgram int

const (
	fakeDockerProgram    dockerProgram = iota // the Runner's fake Docker
	missingDockerProgram                      // a path with no program at it
	emptyDockerProgram                        // an empty WRAPPER_DOCKER
)

// MissingDocker gives the wrappers of the next Executions a Docker path
// with no program at it: their end says that there is no Docker.
func (r *Runner) MissingDocker() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.docker = missingDockerProgram
}

// EmptyDocker gives the wrappers of the next Executions an empty
// WRAPPER_DOCKER: their end skips the container step, and their Vector
// reads no containers. A real Vector with a Docker program reads the
// containers of the Docker on the machine that runs the tests.
func (r *Runner) EmptyDocker() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.docker = emptyDockerProgram
}

func (r *Runner) UploadsEvery(d time.Duration) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.uploadEvery = d
}

func (r *Runner) Harness() string { return filepath.Join(r.bin, harnessName) }

const repoPluginsFails = "repo-plugins-fails"

// FailClaudeInstall makes the fake harness's native install fail.
func (r *Runner) FailClaudeInstall() {
	r.env.t.Helper()
	if err := os.WriteFile(filepath.Join(r.bin, fakeharness.InstallFails), nil, 0o644); err != nil {
		r.env.t.Fatal(err)
	}
}

func (r *Runner) FailRepoPlugins() {
	r.env.t.Helper()
	if err := os.WriteFile(filepath.Join(r.bin, repoPluginsFails), nil, 0o644); err != nil {
		r.env.t.Fatal(err)
	}
}

func (r *Runner) UseHarness(program string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.harness = program
}

// UseVector gives the wrappers of the next Executions the Vector program
// (WRAPPER_VECTOR). With none, they start no Vector.
func (r *Runner) UseVector(program string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.vector = program
}

const keyID = "fake-runner-key"

func newRunner(e *Env, runUser *user.User) (*Runner, error) {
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
	if err := os.Chmod(dir, 0o711); err != nil {
		return nil, err
	}
	for _, name := range []string{wrapperName, harnessName, solidtraceName, dockerName, hcName} {
		if err := os.Symlink(self, filepath.Join(r.bin, name)); err != nil {
			return nil, err
		}
	}
	if err := os.WriteFile(filepath.Join(r.bin, "mount"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		return nil, err
	}
	if err := os.WriteFile(r.claudeTemplate(), []byte(`{"hasCompletedOnboarding": true, "projects": {}}`),
		0o644); err != nil {
		return nil, err
	}
	if err := fakeharness.WritePluginMarketplace(r.PluginMarketplace(), PluginVersion); err != nil {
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
	e.t.Cleanup(r.removeCgroups)
	e.t.Cleanup(r.Fake.Close)
	return r, nil
}

func (r *Runner) Agent(lines ...string) {
	r.env.t.Helper()
	f, err := os.CreateTemp(r.dir, "agent-*.jsonl")
	if err == nil {
		_, err = f.WriteString(strings.Join(lines, "\n") + "\n")
		f.Close()
	}
	if err == nil {
		err = os.Chmod(f.Name(), 0o644)
	}
	if err != nil {
		r.env.t.Fatal(err)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.scripts = append(r.scripts, f.Name())
}

// VM and Zone are the fake Runner's names of the machine of an Execution
// and of its zone.
func VM(execution string) string { return "agent-vm-" + execution }

const Zone = "us-central1-a"

const VMSSH = "ssh -J bastion {vm}"

func Workload(execution string) string { return "fake-runner:" + execution }

func (r *Runner) Dispatch(ctx context.Context, x dispatcher.RunnerExecution) (string, error) {
	r.mu.Lock()
	before := r.before
	r.before = nil
	r.mu.Unlock()
	if before != nil {
		before(x.Execution)
	}
	workload := Workload(x.Execution)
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
	switch r.docker {
	case missingDockerProgram:
		docker = filepath.Join(r.dir, "no-docker", dockerName)
	case emptyDockerProgram:
		docker = ""
	}
	claudeConfig := ""
	if r.keepSessions {
		claudeConfig = filepath.Join(r.dir, "claude")
	}
	uploadEvery := cmp.Or(r.uploadEvery, UploadEvery)
	vector := r.vector
	r.mu.Unlock()
	if program == "" {
		program = r.Harness()
	}
	env := []string{
		wrapper.EnvDispatcherURL + "=" + r.env.URL(),
		wrapper.EnvExecution + "=" + x.Execution,
		wrapper.EnvDir + "=" + r.ExecutionDir(x.Execution),
		wrapper.EnvIdentityFile + "=" + identity,
		wrapper.EnvHarness + "=" + program,
		wrapper.EnvRunUser + "=" + r.runUser.Username,
		wrapper.EnvDocker + "=" + docker,
		wrapper.EnvVector + "=" + vector,
		fakedocker.EnvDir + "=" + r.Docker.Dir(),
		wrapper.EnvHC + "=" + r.hc(),
		fakehc.EnvDir + "=" + r.TakeOver.Dir(),
		wrapper.EnvMachineRoot + "=" + r.MachineRoot(),
		wrapper.EnvMount + "=" + filepath.Join(r.bin, "mount"),
		wrapper.EnvWorkspace + "=" + r.Workspace(x.Execution),
		wrapper.EnvHome + "=" + r.Home(x.Execution),
		wrapper.EnvCache + "=" + r.Cache(),
		wrapper.EnvClaudeTemplate + "=" + r.claudeTemplate(),
		wrapper.EnvPluginMarketplace + "=" + r.PluginMarketplace(),
		harness,
		"PATH=" + path,
		"SOLIDTRACE_CONFIG_DIR=" + filepath.Join(r.dir, "agent-config"),
		wrapper.EnvUploadEvery + "=" + uploadEvery.String(),
		wrapper.EnvMachineNotice + "=gce",
		wrapper.EnvMetadataURL + "=" + r.Metadata.URL(x.Execution),
		"CLAUDE_CONFIG_DIR=" + claudeConfig, "CLAUDE_CODE_PROJECT_DIR_NAME=",
	}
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

func (r *Runner) startWrapper(ctx context.Context, x fakerunner.Execution) error {
	if err := r.awaitNode(x.ID); err != nil {
		return err
	}
	for i, kv := range x.Env {
		switch {
		case strings.HasPrefix(kv, wrapper.EnvWorkspace+"="):
			x.Env[i] = wrapper.EnvWorkspace + "=" + r.Workspace(x.ID)
		case strings.HasPrefix(kv, wrapper.EnvHome+"="):
			x.Env[i] = wrapper.EnvHome + "=" + r.Home(x.ID)
		}
	}
	if err := r.mount(r.Workspace(x.ID), r.Home(x.ID)); err != nil {
		return err
	}
	path := filepath.Join(r.dir, "identity-"+x.ID+".jwt")
	if err := os.WriteFile(path, []byte(r.Identity(Workload(x.ID))), 0o600); err != nil {
		return err
	}
	return r.Fake.Dispatch(ctx, x)
}

func (r *Runner) HoldMachines() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.held = true
}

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

func (r *Runner) Waiting() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var ids []string
	for _, x := range r.waiting {
		ids = append(ids, x.ID)
	}
	return ids
}

func (r *Runner) Preempt(execution string) { r.Metadata.Preempt(execution) }

func (r *Runner) Signal(execution string, sig os.Signal) {
	r.env.t.Helper()
	if err := r.Fake.Signal(execution, sig); err != nil {
		r.env.t.Fatal(err)
	}
}

func (r *Runner) RunUser() *user.User { return r.runUser }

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

func (r *Runner) Events(ctx context.Context, from int) ([]dispatcher.RunnerEvent, error) {
	evs, err := r.Fake.Events(ctx, from)
	out := make([]dispatcher.RunnerEvent, len(evs))
	for i, ev := range evs {
		out[i] = dispatcher.RunnerEvent{Execution: ev.Execution, State: string(ev.State), Ended: ev.State.Ended(),
			Lost: ev.State == fakerunner.Lost, ExitCode: ev.ExitCode}
	}
	return out, err
}

func (r *Runner) Workload(_ context.Context, identity dispatcher.Identity) (dispatcher.Workload, error) {
	execution, ok := strings.CutPrefix(identity.Subject, Workload(""))
	if !ok {
		return dispatcher.Workload{}, dispatcher.ErrUnknownWorkload
	}
	if _, known := r.Fake.State(execution); !known {
		return dispatcher.Workload{}, dispatcher.ErrUnknownWorkload
	}
	r.mu.Lock()
	vm := cmp.Or(r.nodes[execution], VM(execution))
	r.mu.Unlock()
	return dispatcher.Workload{Name: identity.Subject, VM: vm, Zone: Zone}, nil
}

func (r *Runner) Stop(ctx context.Context, workload string) error {
	execution, ok := strings.CutPrefix(workload, Workload(""))
	if !ok {
		return fmt.Errorf("factorytest: no workload %q", workload)
	}
	return r.Fake.Stop(ctx, execution)
}

// Machines gives a machine for each Execution whose wrapper runs.
func (r *Runner) Machines(context.Context) ([]dispatcher.RunnerMachine, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var machines []dispatcher.RunnerMachine
	for _, id := range r.executions {
		if state, ok := r.Fake.State(id); ok && !state.Ended() {
			machines = append(machines, dispatcher.RunnerMachine{VM: cmp.Or(r.nodes[id], VM(id)), MachineKind: r.kinds[id],
				Status: dispatcher.RunnerMachineReady})
		}
	}
	return machines, nil
}

func (r *Runner) JWKSURL() string { return r.jwks.URL }

func (r *Runner) Dispatched() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string{}, r.executions...)
}

func (r *Runner) MachineKind(execution string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.kinds[execution]
}

func (r *Runner) machine(execution string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	node := cmp.Or(r.nodes[execution], execution)
	if disk := r.nodeDisk(node); disk != "" {
		return "data-disk-" + disk
	}
	return node
}

func (r *Runner) nodeDisk(node string) string {
	disk, _ := os.ReadFile(filepath.Join(r.dataDisks(), node))
	return strings.TrimSpace(string(disk))
}

func (r *Runner) awaitNode(execution string) error {
	r.mu.Lock()
	node := r.nodes[execution]
	r.mu.Unlock()
	if node == "" || r.env.Config.EnvironmentCreate != r.DataDiskCreate() {
		return nil
	}
	for deadline := time.Now().Add(30 * time.Second); r.nodeDisk(node) == ""; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			return fmt.Errorf("factorytest: the VM %s of %s has no data disk after 30s", node, execution)
		}
	}
	return nil
}

func (r *Runner) dataDisks() string { return filepath.Join(r.dir, "data-disks") }

func (r *Runner) DataDiskCreate() string {
	dir := "'" + r.dataDisks() + "'"
	return "mkdir -p " + dir + " && echo {data_disk} > " + dir + "/{vm}"
}

func (r *Runner) Workspace(execution string) string {
	return filepath.Join(r.dir, "machines", r.machine(execution), "workspace")
}

func (r *Runner) Home(execution string) string {
	r.mu.Lock()
	real := r.realHC != ""
	r.mu.Unlock()
	if real {
		return r.runUser.HomeDir
	}
	return filepath.Join(r.dir, "machines", r.machine(execution), "home")
}

func (r *Runner) ExecutionDir(execution string) string {
	return filepath.Join(r.dir, "executions", execution)
}

func (r *Runner) Cache() string { return filepath.Join(r.dir, "cache") }

const UploadEvery = 100 * time.Millisecond

func (r *Runner) ProjectDir(execution string) string {
	dirs, _ := filepath.Glob(filepath.Join(r.Home(execution), ".claude", "projects", "*"))
	if len(dirs) != 1 {
		return ""
	}
	return dirs[0]
}

func (r *Runner) Socket(execution string) string {
	return filepath.Join(r.dir, "executions", execution, "agent.sock")
}

func (r *Runner) Claims(workload string) map[string]any {
	now := r.env.Clock.Now()
	return map[string]any{"sub": workload, "aud": []string{dispatcher.IdentityAudience},
		"iat": now.Unix(), "nbf": now.Unix(), "exp": now.Add(time.Hour).Unix(),
		"nomad_job_id": "factory-execution/dispatch-" + workload}
}

func (r *Runner) Identity(workload string) string { return r.Sign(r.Claims(workload)) }

func (r *Runner) Sign(claims map[string]any) string { return sign(r.key, "RS256", claims) }

func (r *Runner) SignWithAlg(alg string, claims map[string]any) string {
	return sign(r.key, alg, claims)
}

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

const (
	ForgeConnection  = "forge"
	GitHubConnection = "github"
)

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

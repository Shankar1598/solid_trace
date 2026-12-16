package wrapper

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
)

const HarnessEnvCommand = "harness-env"

const hcWait = 30 * time.Second

const hcFailures = 3

func (e *execution) setupTakeOver(ctx context.Context, environ []string) error {
	repository, err := checkRepository(e.task.Repository)
	if err != nil {
		return err
	}
	folder, err := checkFolder(e.task.Folder)
	if err != nil {
		return err
	}
	checkout := e.cfg.checkout(repository)
	info, err := os.Lstat(filepath.Join(checkout, ".git"))
	if e.kept == nil || e.kept.projectDir == nil || err != nil || !info.IsDir() {
		if e.kept != nil && e.kept.projectDir != nil {
			e.kept.projectDir.Close()
		}
		return e.setup(ctx, environ)
	}
	if err := e.renewSecrets(ctx, environ); err != nil {
		return err
	}
	if err := e.writeMCP(); err != nil {
		return err
	}
	e.uploads.adopt(e.kept.projectDir)
	if err := e.memory.restore(ctx); err != nil {
		return err
	}
	e.checkout = checkout
	tip, _, err := e.git(ctx, environ, checkout, "rev-parse", "HEAD")
	if err != nil {
		return fmt.Errorf("find the tip of the Run's branch: %w", err)
	}
	e.startTip = strings.TrimSpace(tip)
	if e.kept.remoteTip != nil {
		e.remoteTip.Store(e.kept.remoteTip)
	}
	e.workDir = filepath.Join(checkout, folder)
	if info, err := os.Stat(e.workDir); err != nil || !info.IsDir() {
		return fmt.Errorf("the checkout has no folder %s, the Project's folder", folder)
	}
	// The kept checkout has the files of the Execution before. That
	// Execution sent their lines.
	e.startLogs(environ, true)
	return nil
}

func (e *execution) renewSecrets(ctx context.Context, environ []string) error {
	secrets := e.cfg.secrets()
	if strings.ContainsAny(secrets, "'\n") {
		return fmt.Errorf("the secrets directory %q has a quote or a new line", secrets)
	}
	if err := e.deleteSecrets(); err != nil {
		return fmt.Errorf("delete the secrets of the Execution before: %w", err)
	}
	if err := e.makeSecrets(); err != nil {
		return err
	}
	return e.writeGitConfig(ctx, environ, secrets)
}

func (e *execution) interactiveArgs() []string {
	args := []string{"--permission-mode", "bypassPermissions", "--settings", e.cfg.harnessSettings()}
	if e.hasMCP() {
		args = append(args, "--mcp-config", e.cfg.mcpConfig())
	}
	args = append(append(args, e.pluginArgs()...), e.runArgs()...)
	if _, err := e.uploads.root().Stat(e.task.SessionID + ".jsonl"); err == nil {
		return append(args, "--resume", e.task.SessionID)
	}
	args = append(args, "--session-id", e.task.SessionID)
	if e.task.Prompt != "" {
		// One argument: with a prompt of 64 KiB, it is below Linux's limit
		// of 128 KiB for an argument.
		args = append(args, "--", e.task.Prompt)
	}
	return args
}

func (e *execution) runInteractive(environ []string) dispatcherapi.ExecutionEnd {
	failed := func(err error) dispatcherapi.ExecutionEnd {
		return dispatcherapi.ExecutionEnd{Reason: dispatcherapi.EndSetupFailed, Error: "start the take-over: " + err.Error()}
	}
	program, err := ownProgram()
	if err != nil {
		return failed(fmt.Errorf("find the wrapper's program: %w", err))
	}
	if err := e.startCore(environ); err != nil {
		return failed(err)
	}
	harnessEnv := append(append(append(coreEnv(e.gitEnv(environ, e.cfg.socket())), e.uploads.claudeEnv(e.cfg)...),
		e.mcpEnv()...), append(e.pluginEnv(), EnvAccountToken+"="+e.task.AccountToken, envNoAutoUpdater,
		EnvSubprocessScrub+"=0")...)
	envFile := filepath.Join(e.cfg.secrets(), "harness-env")
	if err := writeSecret(envFile, []byte(strings.Join(harnessEnv, "\x00")), 0o440, e.runUser.share); err != nil {
		return failed(err)
	}
	if err := e.writeSettings(nil); err != nil {
		return failed(err)
	}
	e.mu.Lock()
	if e.ending {
		e.mu.Unlock()
		end, _ := e.endedEarly()
		return end
	}
	e.mu.Unlock()
	argv := append([]string{program, HarnessEnvCommand, envFile, e.cfg.claudeTemplate, "--", e.cfg.harness}, e.interactiveArgs()...)
	address, err := e.startTerminal(dispatcherapi.TerminalTakeOver, e.terminalDir(), argv...)
	if err != nil {
		return failed(err)
	}
	e.mu.Lock()
	e.restoring.Store(false)
	e.stopTerminal = func() {
		if out, err := e.hc("kill", address); err != nil {
			fmt.Fprintf(e.log, "wrapper: hc kill %s: %v: %s\n", address, err, lastLines(out, 5))
		}
	}
	ending := e.ending
	if ending {
		e.kill = time.AfterFunc(endWait, e.killAll)
	}
	stop := e.stopTerminal
	endAsHandBack := e.handBackDue && !ending
	e.mu.Unlock()
	ready, stopReady := context.WithCancel(e.marked)
	defer stopReady()
	switch {
	case ending:
		go stop()
	case endAsHandBack:
		e.beginEnd(dispatcherapi.EndHandedBack, "", true)
	default:
		go e.reportReady(ready)
	}
	return e.terminalEnded(e.waitForTerminal(address), dispatcherapi.EndSessionEnded, "")
}

// terminalDir is the folder of a new terminal: the Project's folder, else
// the checkout's root, else the home. The person can delete the Project's
// folder, for example with a checkout of a branch that does not have it.
func (e *execution) terminalDir() string {
	for _, dir := range []string{e.workDir, e.checkout} {
		if info, err := os.Stat(dir); dir != "" && err == nil && info.IsDir() {
			return dir
		}
	}
	return e.cfg.home
}

func (e *execution) startTerminal(name, dir string, argv ...string) (string, error) {
	out, err := e.hc(append([]string{"run", "--bg", "--json", "--no-notify", "--name", name, "--cwd", dir, "--"},
		argv...)...)
	if err != nil {
		return "", fmt.Errorf("hc run: %v: %s", err, lastLines(out, 5))
	}
	var started struct{ Address string }
	if err := decodeJSON(out, &started); err != nil || started.Address == "" {
		return "", fmt.Errorf("hc run gave no terminal: %s", lastLines(out, 5))
	}
	if err := e.checkCore(); err != nil {
		e.hc("kill", started.Address)
		return "", err
	}
	return started.Address, nil
}

func (e *execution) readTerminal(address string) (hcTerminal, error) {
	out, err := e.hc("get", "--json", address)
	var t hcTerminal
	if err == nil {
		err = decodeJSON(out, &t)
	}
	if err != nil {
		return t, fmt.Errorf("%v: %s", err, lastLines(out, 5))
	}
	return t, nil
}

func (e *execution) terminalEnded(code *int, reason, why string) dispatcherapi.ExecutionEnd {
	if code == nil {
		unknown := -1
		code = &unknown
	}
	e.killAll()
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.kill != nil {
		e.kill.Stop()
	}
	if !e.ending {
		e.ending, e.endReason, e.endError = true, reason, why
	}
	return dispatcherapi.ExecutionEnd{Reason: e.endReason, Error: e.endError, ExitCode: code}
}

// startCore starts the hc core as the run user in the Execution's cgroup,
// with the run user's names and home, and no secret. It is the wrapper's
// child, so it has no SUDO_ variable (a core that 'sudo hc attach' or
// 'sudo hc connect' starts has them, and takes the person's user from
// them).
//
// The core and its holders must be in the Execution's cgroup before a
// terminal starts. A core that was there before (a person's early hc
// attach or hc connect started it, or systemd did) runs its terminals
// outside the cgroup, and the end would not kill the terminal's program.
// checkCore kills such a core, and the next start is the wrapper's own:
// the early connection drops, and the person attaches again. Only a core
// that starts again outside each time fails the start.
//
// A terminal that a person starts in Herdr with no folder (hc run claude)
// gets the folder and the environment of the core, not of a login shell.
// So the core of a dev environment starts in the shell's folder, with the
// sign-in token file that the shell file gives. A take-over's core has none.
func (e *execution) startCore(environ []string) error {
	e.coreEnv, e.coreDir = coreEnv(e.gitEnv(environ, "")), "/"
	if e.environment() {
		e.coreDir = e.terminalDir()
		if e.task.DevEnvironmentToken != nil {
			e.coreEnv = append(e.coreEnv, dispatcherapi.EnvTokenFile+"="+e.cfg.tokenFile())
		}
	}
	for try := 1; ; try++ {
		if out, err := e.hc("server", "start"); err != nil {
			fmt.Fprintf(e.log, "wrapper: hc server start: %v: %s\n", err, lastLines(out, 5))
		}
		err := e.checkCore()
		if err == nil {
			return nil
		}
		if try == coreTries || !errors.Is(err, errCoreOutside) {
			return err
		}
		fmt.Fprintf(e.log, "wrapper: %v; the wrapper starts its own core\n", err)
	}
}

func (e *execution) saveTakeOver() (parent string, err error) {
	if e.checkout == "" || e.restoring.Load() {
		return "", nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), checkpointWait)
	defer cancel()
	saved, pushed, err := e.saver.takeOverEnded(ctx)
	if err != nil {
		return "", fmt.Errorf("the save of the take-over's work that was not committed failed: %w", err)
	}
	if pushed {
		fmt.Fprintf(e.log, "wrapper: the end of the take-over saved the work in %s (%d files left out)\n", saved.Commit,
			len(saved.Skipped))
	}
	return saved.parent, nil
}

func (e *execution) handBack(why string) {
	e.mu.Lock()
	started := e.stopTerminal != nil
	e.handBackDue = !started
	e.mu.Unlock()
	if started {
		e.beginEnd(dispatcherapi.EndHandedBack, why, true)
	}
}

func idleWhy(limit time.Duration) string {
	return fmt.Sprintf("the take-over was idle for %s (the idle limit)", limit)
}

// hcTerminal is what the wrapper reads of hc get --json. Status is the
// program's own status (null when it said none), and StatusMS is when its
// state last changed, in ms since the epoch.
type hcTerminal struct {
	State    string `json:"state"`
	ExitCode *int   `json:"exit_code"`
	Status   *struct {
		State string `json:"state"`
	} `json:"status"`
	StatusMS *int64 `json:"status_ms"`
	PID      *int   `json:"pid"`
}

func (e *execution) idleSince(t hcTerminal, last, now time.Time, size int64) (time.Time, int64) {
	switch {
	case t.Status != nil && t.Status.State == "working":
		return now, size
	case t.Status != nil:
		if t.StatusMS != nil {
			if changed := time.UnixMilli(*t.StatusMS); changed.After(last) {
				return changed, size
			}
		}
		return last, size
	}
	if n := e.transcriptSize(); n != size {
		return now, n
	}
	return last, size
}

func (e *execution) transcriptSize() int64 {
	if root := e.uploads.root(); root != nil {
		if info, err := root.Stat(e.task.SessionID + ".jsonl"); err == nil {
			return info.Size()
		}
	}
	return -1
}

func (e *execution) endIdle(limit time.Duration) error {
	ctx, cancel := context.WithTimeout(context.Background(), hcWait)
	defer cancel()
	a, err := e.client.call(ctx, "idle", struct{}{})
	switch {
	case err != nil:
		return err
	case a.status/100 == 2:
	case a.status == http.StatusConflict:
		fmt.Fprintln(e.log, "wrapper: the take-over is idle:", a.err("idle"))
		e.beginEnd(dispatcherapi.EndTimeout, idleWhy(limit), true)
	default:
		return a.err("idle")
	}
	return nil
}

func (e *execution) waitForTerminal(address string) *int {
	tick := time.NewTicker(e.cfg.limitEvery)
	defer tick.Stop()
	limit, last, size := e.task.Limits.Idle(), e.cfg.clock(), e.transcriptSize()
	idleDone, idleFailing := false, false
	for failures := 0; ; <-tick.C {
		if e.killed.Load() {
			return nil
		}
		t, err := e.readTerminal(address)
		if err != nil {
			if failures++; failures >= hcFailures {
				fmt.Fprintf(e.log, "wrapper: the take-over's terminal %s is gone: %v\n", address, err)
				return nil
			}
			continue
		}
		failures = 0
		if t.State == "finished" {
			return t.ExitCode
		}
		now := e.cfg.clock()
		last, size = e.idleSince(t, last, now, size)
		if !idleDone && now.Sub(last) >= limit {
			err := e.endIdle(limit)
			if err != nil && !idleFailing {
				fmt.Fprintln(e.log, "wrapper: the idle call failed; the wrapper tries again:", err)
			}
			idleDone, idleFailing = err == nil, err != nil
		}
	}
}

func (e *execution) hc(args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), hcWait)
	defer cancel()
	cmd := exec.CommandContext(ctx, e.cfg.hc, args...)
	// Not e.workDir: the person can delete the Project's folder in the
	// terminal, and then each hc call fails, and the terminal seems gone.
	// "hc run" gets the terminal's folder with --cwd. The core starts in
	// coreDir.
	cmd.Dir = "/"
	cmd.Env = e.coreEnv
	e.runUser.start(cmd)
	var out bytes.Buffer
	if len(args) > 1 && args[0] == "server" && args[1] == "start" {
		cmd.Dir = e.coreDir
		cmd.Stdout, cmd.Stderr = nil, nil
	} else {
		cmd.Stdout, cmd.Stderr = &out, &out
	}
	cmd.WaitDelay = time.Second
	if err := e.boundary.Start(cmd); err != nil {
		return "", err
	}
	err := cmd.Wait()
	if ctx.Err() != nil {
		err = fmt.Errorf("no answer in %s", hcWait)
	}
	return out.String(), err
}

// coreEnv is env with no SUDO_ name and no HC_ name: the wrapper's own
// start can be through sudo, and hc takes SUDO_USER as the user of its
// core; an HC_ name (HC_SESSION, HC_SOCKET) chooses another core.
func coreEnv(env []string) []string {
	var out []string
	for _, kv := range env {
		if !strings.HasPrefix(kv, "SUDO_") && !strings.HasPrefix(kv, "HC_") {
			out = append(out, kv)
		}
	}
	return out
}

func decodeJSON(out string, v any) error {
	i := strings.IndexByte(out, '{')
	if i < 0 {
		return errors.New("no JSON object")
	}
	return json.NewDecoder(strings.NewReader(out[i:])).Decode(v)
}

func (e *execution) checkCore() error {
	out, err := e.hc("server", "status", "--json")
	var status struct {
		PID     int `json:"pid"`
		Holders []struct {
			PID int `json:"pid"`
		} `json:"holders"`
	}
	if err == nil {
		err = decodeJSON(out, &status)
	}
	if err != nil || status.PID <= 0 {
		return fmt.Errorf("hc server status: %v: %s", err, lastLines(out, 5))
	}
	pids := []int{status.PID}
	for _, h := range status.Holders {
		if h.PID > 0 {
			pids = append(pids, h.PID)
		}
	}
	var outside []int
	for _, pid := range pids {
		if in, err := e.boundary.Holds(pid); err != nil {
			return fmt.Errorf("find the hc core in the Execution's cgroup: %w", err)
		} else if !in && runs(pid) {
			outside = append(outside, pid)
		}
	}
	if len(outside) == 0 {
		return nil
	}
	var killed []int
	for _, pid := range outside {
		var st syscall.Stat_t
		if syscall.Stat(fmt.Sprintf("/proc/%d", pid), &st) == nil && int(st.Uid) == e.runUser.uid &&
			syscall.Kill(pid, syscall.SIGKILL) == nil {
			killed = append(killed, pid)
		}
	}
	for deadline := time.Now().Add(hcWait); time.Now().Before(deadline) && slices.ContainsFunc(killed, runs); {
		time.Sleep(10 * time.Millisecond)
	}
	return fmt.Errorf("%w (processes %v): a core started before the wrapper's, "+
		"such as by an early hc attach or hc connect, or by systemd; try the take-over again", errCoreOutside, outside)
}

var errCoreOutside = errors.New("the hc core is not in the Execution's cgroup")

const coreTries = 3

// runs tells if the process pid runs: a killed process that its parent
// did not wait for yet has no command line.
func runs(pid int) bool {
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
	return err == nil && len(b) > 0
}

func HarnessEnv(args []string, environ []string, stderr io.Writer) int {
	if len(args) < 4 || args[2] != "--" {
		fmt.Fprintln(stderr, "wrapper harness-env: give FILE TEMPLATE -- PROGRAM [ARGS...]")
		return 2
	}
	template := args[1]
	b, err := os.ReadFile(args[0])
	if err != nil {
		fmt.Fprintln(stderr, "wrapper harness-env:", err)
		return 1
	}
	env := map[string]string{}
	var order []string
	add := func(kv string) {
		name, _, ok := strings.Cut(kv, "=")
		if !ok || name == "" {
			return
		}
		if _, seen := env[name]; !seen {
			order = append(order, name)
		}
		env[name] = kv
	}
	for _, kv := range environ {
		add(kv)
	}
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(make([]byte, 1<<20), 16<<20)
	sc.Split(func(data []byte, atEOF bool) (int, []byte, error) {
		if i := bytes.IndexByte(data, 0); i >= 0 {
			return i + 1, data[:i], nil
		}
		if atEOF && len(data) > 0 {
			return len(data), data, nil
		}
		return 0, nil, nil
	})
	for sc.Scan() {
		add(sc.Text())
	}
	list := make([]string, 0, len(order))
	for _, name := range order {
		list = append(list, env[name])
	}
	if config, ok := env["CLAUDE_CONFIG_DIR"]; ok {
		if cwd, err := os.Getwd(); err != nil {
			fmt.Fprintln(stderr, "wrapper harness-env:", err)
		} else if err := prepareClaudeJSON(strings.TrimPrefix(config, "CLAUDE_CONFIG_DIR="), template, cwd); err != nil {
			// Claude Code then shows its first-run dialogs; the person
			// can still answer them.
			fmt.Fprintln(stderr, "wrapper harness-env: .claude.json:", err)
		}
	}
	if path, ok := env["PATH"]; ok {
		os.Setenv("PATH", strings.TrimPrefix(path, "PATH="))
	}
	program, err := exec.LookPath(args[3])
	if err != nil {
		fmt.Fprintln(stderr, "wrapper harness-env:", err)
		return 127
	}
	err = syscall.Exec(program, args[3:], list)
	fmt.Fprintln(stderr, "wrapper harness-env:", err)
	return 126
}

// prepareClaudeJSON puts the keys of the image's template (the onboarding
// done) and projects[dir].hasTrustDialogAccepted of each dir in
// <config>/.claude.json, and keeps the other keys that the Executions
// before wrote there. With them, the interactive Claude Code of a
// take-over opens at its prompt, with no first-run dialog. The theme is
// the person's choice: the template's theme goes in only when the file has
// none. A dev environment does not use it: its person sees the first-start
// screens one time for each data disk.
func prepareClaudeJSON(config, template string, dirs ...string) error {
	path := filepath.Join(config, ".claude.json")
	got, err := loadJSONObject(path)
	if err != nil {
		return err
	}
	var templateErr error
	if b, err := os.ReadFile(template); err != nil {
		templateErr = fmt.Errorf("the template: %w", err)
	} else {
		var keys map[string]any
		if err := json.Unmarshal(b, &keys); err != nil {
			templateErr = fmt.Errorf("the template %s: %w", template, err)
		}
		for name, value := range keys {
			if _, has := got[name]; name == "projects" || name == "theme" && has {
				continue
			}
			got[name] = value
		}
	}
	projects, _ := got["projects"].(map[string]any)
	if projects == nil {
		projects = map[string]any{}
	}
	for _, dir := range dirs {
		project, _ := projects[dir].(map[string]any)
		if project == nil {
			project = map[string]any{}
		}
		project["hasTrustDialogAccepted"] = true
		projects[dir] = project
	}
	got["projects"] = projects
	b, err := json.MarshalIndent(got, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(config, 0o700); err != nil {
		return err
	}
	if err := replaceFile(path, b, 0o600); err != nil {
		return err
	}
	return templateErr
}

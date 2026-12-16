package wrapper

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
)

func (e *execution) environment() bool { return e.task.Kind == dispatcherapi.RunEnvironment }

const shellName = dispatcherapi.TerminalShell

const (
	quickExit  = 10 * time.Second
	quickExits = 3
)

const stepTries = 3

func (e *execution) workEnvironment(ctx context.Context, environ []string) dispatcherapi.ExecutionEnd {
	setupFailed := func(err error) dispatcherapi.ExecutionEnd {
		if end, ok := e.endedEarly(); ok {
			return end
		}
		return dispatcherapi.ExecutionEnd{Reason: dispatcherapi.EndSetupFailed, Error: err.Error()}
	}
	if err := e.checkDataDisk(); err != nil {
		return setupFailed(err)
	}
	kept, runSetup, err := e.keepCheckout(ctx, environ)
	if err == nil && !kept {
		runSetup = true
		if err = e.checkoutRun(ctx, environ); err == nil {
			err = e.markCheckout(ctx, environ)
		}
	}
	if err != nil {
		if e.movedAside != "" {
			err = fmt.Errorf("%w; the checkout on the data disk had no mark of a Run, so it is now in %s", err,
				e.movedAside)
		}
		return setupFailed(err)
	}
	e.reportStep(dispatcherapi.StepCloned)
	if e.task.Setup != "" && runSetup {
		if err := e.runSetupCommand(ctx, environ); err != nil {
			if end, ok := e.endedEarly(); ok {
				return end
			}
			e.setupFailedNote(err)
		}
	}
	e.prepareShells(ctx, environ)
	e.installClaude(ctx, environ)
	if e.task.SignInError != "" {
		e.addShellNote(e.task.SignInError + ". So the CLI and the solidtrace MCP server of claude are not signed in " +
			"as you here. To try again, stop this dev environment (solidtrace stop " + e.task.RunID + ") and start it " +
			"again with solidtrace env start: the stop saves your work, and the new start restores it.")
	}
	e.installPlugin(ctx, environ)
	e.reportStep(dispatcherapi.StepSetup)
	e.setupDone = true
	checkpointing, stopCheckpoints := context.WithCancel(e.marked)
	defer stopCheckpoints()
	go e.checkpoints(checkpointing, e.cfg.clock())
	return e.runShell(environ)
}

// checkDataDisk refuses a dev environment whose workspace or home is not a
// mount point. On a dev VM, the unit factory-data-disk.service mounts the
// data disk there; on the local stack, they are Docker volumes. Else the
// work would go to the boot disk, which the delete of the VM deletes.
func (e *execution) checkDataDisk() error {
	mounted, err := mountPoints(e.cfg.machine.path("proc/self/mountinfo"))
	if err != nil {
		return fmt.Errorf("read the mounts of the VM: %w", err)
	}
	for _, dir := range []string{e.cfg.workspace, e.cfg.home} {
		if !mounted[dir] {
			return fmt.Errorf("the VM has no data disk: %s is not a mount point. The dev environment does not start "+
				"on the boot disk, because the stop deletes that disk. The image of the dev pool's instance template "+
				"must have the unit factory-data-disk.service. The VM's serial console shows the output of the unit", dir)
		}
	}
	return nil
}

const checkoutRunKey = "factory.run"

func (e *execution) markCheckout(ctx context.Context, environ []string) error {
	if _, _, err := e.git(ctx, environ, e.checkout, "config", "--local", checkoutRunKey, e.task.RunID); err != nil {
		return fmt.Errorf("mark the checkout of the Run: %w", err)
	}
	return nil
}

func (e *execution) keepCheckout(ctx context.Context, environ []string) (kept, runSetup bool, err error) {
	repository, err := checkRepository(e.task.Repository)
	if err != nil {
		return false, false, err
	}
	folder, err := checkFolder(e.task.Folder)
	if err != nil {
		return false, false, err
	}
	checkout := e.cfg.checkout(repository)
	markedRun := e.checkoutMark(ctx, environ, checkout)
	if markedRun == "" {
		return false, false, nil
	}
	e.restoring.Store(false)
	e.checkout = checkout
	if err := e.renewSecrets(ctx, environ); err != nil {
		return false, false, err
	}
	if err := e.makeRunUserDirs(); err != nil {
		return false, false, err
	}
	if err := e.prepareHome(ctx); err != nil {
		return false, false, err
	}
	if err := e.markCheckout(ctx, environ); err != nil {
		fmt.Fprintf(e.log, "wrapper: warning: %v: the checkout keeps the mark of the Run %s\n", err, markedRun)
	}
	if tip, _, err := e.git(ctx, environ, checkout, "rev-parse", "HEAD"); err != nil {
		fmt.Fprintf(e.log, "wrapper: warning: find the HEAD of the checkout: %v\n", err)
	} else {
		e.remoteTip.Store(strings.TrimSpace(tip))
	}
	e.workDir, runSetup = filepath.Join(checkout, folder), true
	if info, err := os.Stat(e.workDir); err != nil || !info.IsDir() {
		e.workDir, runSetup = checkout, false
	}
	if markedRun == e.task.RunID {
		lost := e.task.LostMachine
		e.addShellNote(cameBackNote(lost, runSetup && e.task.Setup != ""))
		went := "the VM came back"
		if lost != nil && lost.NewVM {
			went = "a new VM has the data disk of the lost VM"
		}
		fmt.Fprintf(e.log, "wrapper: %s: the wrapper keeps the checkout %s and the home of the Run %s\n", went,
			checkout, markedRun)
	} else {
		e.addShellNote(earlierRunNote(markedRun))
		fmt.Fprintf(e.log, "wrapper: the data disk has the checkout %s and the home of the Run %s: the wrapper keeps "+
			"them, with no clone and no restore\n", checkout, markedRun)
	}
	if !runSetup {
		e.addShellNote(noFolderNote(folder, e.task.Setup != ""))
		fmt.Fprintf(e.log, "wrapper: the kept checkout has no folder %s, the Project's folder: the shell starts in %s, "+
			"with no setup command\n", folder, checkout)
	}
	return true, runSetup, nil
}

// prepareHome makes the harness's project directory in the home and, for a
// task Run, restores the Factory memory. The kept home of a dev environment
// is the person's: a part that the wrapper cannot prepare, such as ~/.claude
// as a link, which root does not follow, gives a note in the shell and does
// not end the dev environment. A dev environment has no harness to read the
// Factory memory, so the wrapper does not restore it: the restore replaces
// ~/factory-memory, which in a kept home has the person's files.
func (e *execution) prepareHome(ctx context.Context) error {
	if err := e.uploads.prepare(e.runUser); err != nil {
		err = fmt.Errorf("make the project directory: %w", err)
		if !e.environment() {
			return err
		}
		fmt.Fprintf(e.log, "wrapper: %v: the shell starts, with no upload of Agent sessions\n", err)
		e.addShellNote("the wrapper could not " + err.Error() + ". The wrapper does not follow a link in your " +
			"home, so this dev environment sends no Agent session to SolidTrace. To repair it, make that path a " +
			"folder (you can link the files in it), then start a new dev environment.")
	}
	if e.environment() {
		return nil
	}
	return e.memory.restore(ctx)
}

func (e *execution) checkoutMark(ctx context.Context, environ []string, checkout string) string {
	if info, err := os.Lstat(filepath.Join(checkout, ".git")); err != nil || !info.IsDir() {
		return ""
	}
	run, _, err := e.git(ctx, environ, checkout, "config", "--local", "--get", checkoutRunKey)
	if run = strings.TrimSpace(run); err != nil || !plainRunID.MatchString(run) {
		return ""
	}
	return run
}

func cameBackNote(l *dispatcherapi.LostMachine, setupRan bool) string {
	why := ""
	if l != nil && l.Reason != "" {
		why = fmt.Sprintf(" (%s at %s)", l.Reason, l.At.UTC().Format("15:04 MST"))
	}
	note := "this VM was lost" + why + " and came back with its disk: your checkout, your home and the Docker " +
		"volumes are as they were"
	if l != nil && l.NewVM {
		note = "the VM of this dev environment was lost" + why + " and did not come back. This new VM has its data " +
			"disk: your checkout, your home and the Docker data are as they were, but what you changed outside " +
			"them on the old VM is gone"
	}
	if setupRan {
		note += ", and the setup command ran again"
	}
	return note + "."
}

func earlierRunNote(markedRun string) string {
	return fmt.Sprintf("your checkout, home and Docker data from %s are on this VM as you left them.", markedRun)
}

func noFolderNote(folder string, setup bool) string {
	note := "the checkout has no folder " + folder + ", the Project's folder (for example, the branch that you " +
		"checked out does not have it), so the shell starts in the checkout's root"
	if setup {
		note += ", and the setup command did not run"
	}
	return note + "."
}

func (e *execution) setupFailedNote(err error) {
	fmt.Fprintf(e.log, "wrapper: %v: the shell starts, with a note\n", err)
	note := "SolidTrace: the setup command failed: " + err.Error() + "."
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		note = fmt.Sprintf("SolidTrace: the setup command failed (%v). Its output is in %s.", exit,
			e.cfg.environmentSetupLog())
	}
	e.shellNote = strings.TrimSuffix(note+"\n"+e.shellNote, "\n")
}

func (e *execution) addShellNote(line string) {
	if e.shellNote != "" {
		e.shellNote += "\n"
	}
	e.shellNote += "SolidTrace: " + line
}

func (e *execution) reportStep(name string) {
	ctx, cancel := context.WithTimeout(context.Background(), hcWait)
	defer cancel()
	e.sendStep(ctx, name, stepTries)
}

// reportReady reports StepReady until the Dispatcher records it or ctx
// ends, also over a restart of the Dispatcher: a person's CLI waits for
// the ready time before it attaches. The Dispatcher keeps the first ready
// time of an Execution.
func (e *execution) reportReady(ctx context.Context) {
	e.sendStep(ctx, dispatcherapi.StepReady, 0)
}

const stepWaitMax = 30 * time.Second

// sendStep makes the step call until the Dispatcher answers with no
// server error, for at most tries calls (0: no limit) while ctx lasts. The
// wait between the calls doubles, from pollRetry to stepWaitMax.
func (e *execution) sendStep(ctx context.Context, name string, tries int) {
	body := dispatcherapi.StartStep{Step: name, At: e.cfg.clock().UTC()}
	wait := pollRetry
	for try := 1; ; try++ {
		a, err := e.client.call(ctx, "step", body)
		if err == nil && a.status/100 != 5 {
			if err := a.err("step"); err != nil {
				fmt.Fprintln(e.log, "wrapper:", err)
			}
			return
		}
		if err == nil {
			err = a.err("step")
		}
		if try == tries || ctx.Err() != nil {
			fmt.Fprintf(e.log, "wrapper: the step call of %q failed: %v\n", name, err)
			return
		}
		if try == 1 && tries == 0 {
			fmt.Fprintf(e.log, "wrapper: the step call of %q failed: %v (the wrapper tries again until the "+
				"Dispatcher records it)\n", name, err)
		}
		select {
		case <-ctx.Done():
			fmt.Fprintf(e.log, "wrapper: the step call of %q failed: %v\n", name, err)
			return
		case <-time.After(wait):
		}
		wait = min(2*wait, stepWaitMax)
	}
}

func (e *execution) runShell(environ []string) dispatcherapi.ExecutionEnd {
	failed := func(err error) dispatcherapi.ExecutionEnd {
		return dispatcherapi.ExecutionEnd{Reason: dispatcherapi.EndSetupFailed, Error: "start the shell: " + err.Error()}
	}
	if err := e.startCore(environ); err != nil {
		return failed(err)
	}
	shell := loginShell(e.runUser.name)
	if err := e.startShell(shell); err != nil {
		return failed(err)
	}
	e.mu.Lock()
	e.restoring.Store(false)
	e.stopTerminal = func() {
		if out, err := e.hc("kill", e.shellAddress()); err != nil {
			fmt.Fprintf(e.log, "wrapper: hc kill %s: %v: %s\n", e.shellAddress(), err, lastLines(out, 5))
		}
	}
	ending, stop := e.ending, e.stopTerminal
	if ending {
		e.kill = time.AfterFunc(endWait, e.killAll)
	}
	e.mu.Unlock()
	ready, stopReady := context.WithCancel(e.marked)
	defer stopReady()
	if ending {
		go stop()
	} else {
		go e.reportReady(ready)
	}
	return e.terminalEnded(e.waitForShell(shell), dispatcherapi.EndHarnessExited, "the shell's terminal is gone")
}

func (e *execution) startShell(shell string) error {
	dir := e.terminalDir()
	if dir != e.workDir {
		e.addShellNote(e.workDir + " is not there, so the shell starts in " + dir + ".")
	}
	argv := []string{shell, "-l"}
	if e.shellNote != "" {
		argv = []string{"/bin/sh", "-c", `printf '%s\n' "$1"; exec "$2" -l`, "sh", e.shellNote, shell}
		e.shellNote = ""
	}
	address, err := e.startTerminal(shellName, dir, argv...)
	if err != nil {
		return err
	}
	e.shell.Store(address)
	return nil
}

func (e *execution) shellAddress() string {
	address, _ := e.shell.Load().(string)
	return address
}

func (e *execution) waitForShell(shell string) *int {
	tick := time.NewTicker(e.cfg.limitEvery)
	defer tick.Stop()
	started, quick := e.cfg.clock(), 0
	for failures := 0; ; <-tick.C {
		if e.killed.Load() {
			return nil
		}
		address := e.shellAddress()
		t, err := e.readTerminal(address)
		if err != nil {
			if failures++; failures >= hcFailures {
				fmt.Fprintf(e.log, "wrapper: the shell's terminal %s is gone: %v\n", address, err)
				return nil
			}
			continue
		}
		failures = 0
		if t.State != "finished" {
			continue
		}
		if _, ending := e.endedEarly(); ending {
			return t.ExitCode
		}
		if e.cfg.clock().Sub(started) < quickExit {
			quick++
		} else {
			quick = 0
		}
		if quick >= quickExits {
			e.startEnd(dispatcherapi.EndSetupFailed, fmt.Sprintf("the login shell %s exited %d times in a row in less "+
				"than %s", shell, quick, quickExit))
			return t.ExitCode
		}
		fmt.Fprintf(e.log, "wrapper: the shell %s ended; the wrapper starts a new shell\n", address)
		e.hc("rm", address)
		if err := e.startShell(shell); err != nil {
			e.startEnd(dispatcherapi.EndHarnessExited, "the person left the shell, and a new shell did not start: "+
				err.Error())
			return t.ExitCode
		}
		started = e.cfg.clock()
	}
}

func loginShell(name string) string {
	b, err := os.ReadFile("/etc/passwd")
	if err != nil {
		return "/bin/sh"
	}
	for _, line := range strings.Split(string(b), "\n") {
		fields := strings.Split(line, ":")
		if len(fields) == 7 && fields[0] == name && strings.HasPrefix(fields[6], "/") {
			return fields[6]
		}
	}
	return "/bin/sh"
}

func (e *execution) watchEnvironment(ctx context.Context, start time.Time) {
	limits := environmentLimits{idle: e.task.Limits.Idle(), total: e.task.Limits.Total(), warning: environmentWarning}
	clock := newEnvironmentClock(start, e.task.Limits.Used())
	tick := time.NewTicker(e.cfg.limitEvery)
	defer tick.Stop()
	var (
		seen    presence
		scanErr error
		scanned time.Time
		ready   bool
		said    string
	)
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		now := e.cfg.clock()
		wasReady := ready
		ready = e.shellAddress() != ""
		if ready && (now.Sub(scanned) >= presenceEvery || now.Before(scanned)) {
			seen, scanErr = e.cfg.machine.people()
			scanned = now
		}
		var line string
		switch {
		case !ready:
			line = "the shell is not ready; no idle time counts"
		case scanErr != nil:
			line = "read who is on the machine; no idle time counts until it works"
		case seen.attached == 0 && len(seen.logins) == 0:
			line = "no one is on the machine; the idle time counts"
		default:
			line = fmt.Sprintf("on the machine: %d hc attach or connect, the login sessions %v", seen.attached, seen.logins)
		}
		if line != said {
			said = line
			if ready && scanErr != nil {
				line += ": " + scanErr.Error()
			}
			fmt.Fprintln(e.log, "wrapper:", line)
		}
		p := seen
		p.idleSuspended = !wasReady || !ready || scanErr != nil
		p.noShell = !ready
		var step environmentStep
		clock, step = clock.next(p, now, limits)
		if step.warning != "" {
			e.warnPeople(step.warning, seen.logins)
		}
		if step.end != "" {
			e.beginEnd(dispatcherapi.EndTimeout, step.end, false)
			return
		}
	}
}

func (e *execution) warnPeople(text string, logins []string) {
	ttys := logins
	if address := e.shellAddress(); address != "" {
		if t, err := e.readTerminal(address); err == nil && t.PID != nil {
			if tty, ok := e.cfg.machine.ttyOf(*t.PID); ok {
				ttys = append([]string{tty}, ttys...)
			}
		}
	}
	line := "\r\n*** SolidTrace: " + text + " ***\r\n"
	n := 0
	for _, tty := range ttys {
		if err := e.cfg.machine.write(tty, line); err != nil {
			fmt.Fprintf(e.log, "wrapper: write the warning to %s: %v\n", tty, err)
			continue
		}
		n++
	}
	fmt.Fprintf(e.log, "wrapper: the warning went to %d terminals: %s\n", n, text)
}

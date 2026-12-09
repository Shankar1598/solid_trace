package wrapper

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
)

// The Execution of a dev environment (dispatcherapi.RunEnvironment). The
// wrapper clones the Run's branch with its submodules, runs the factory
// file's environment setup command (it starts the background work, such
// as the dev stack, and returns), and starts the run user's login shell
// in an hc terminal. A person attaches with the attach command of a
// take-over. There is no harness, no agent's socket, no upload, no
// account and no MCP token.
//
// The end of the Execution is a stop, the idle limit, the total limit
// (environment_idle.go), or a lost machine. It is the end of a take-over
// with no push of the Run's branch: the WIP save with the submodules, the
// container kill, and the end call, which says why. When the person
// leaves the shell, a new shell starts: the exit of a shell does not end
// the dev environment. Only a stop or a limit ends it.
//
// A lost machine ends the Execution, not the dev environment. A dev VM is
// a Spot VM with a stateful boot disk: after Google takes it back, it
// comes back with the same name and the same disk, and the Dispatcher
// gives the dev environment's next Execution to it. Then the wrapper
// keeps the checkout, the run user's home and the Docker volumes
// (keepCheckout): no clone and no restore. The setup command runs again,
// and starts the stack on the old data. A VM that does not come back is
// replaced: the next Execution, on a new VM, restores the last save, and
// the stack's data of the old VM is lost.

// environment tells if the Execution is a dev environment's.
func (e *execution) environment() bool { return e.task.Kind == dispatcherapi.RunEnvironment }

// shellName is the name of the hc terminal of a dev environment's shell.
const shellName = "shell"

// quickExit is the time in which a shell that exits counts as one that
// cannot start, and quickExits how many such shells in a row end the
// dev environment.
const (
	quickExit  = 10 * time.Second
	quickExits = 3
)

// stepTries is how many times the wrapper sends a step call that got no
// answer, or a server error.
const stepTries = 3

// workEnvironment sets up a dev environment's Execution and runs its
// shell, and gives the end call's body. It records the time of each start
// step.
func (e *execution) workEnvironment(ctx context.Context, environ []string) dispatcherapi.ExecutionEnd {
	setupFailed := func(err error) dispatcherapi.ExecutionEnd {
		// A stop or a limit during the setup stops the clone.
		if end, ok := e.endedEarly(); ok {
			return end
		}
		return dispatcherapi.ExecutionEnd{Reason: dispatcherapi.EndSetupFailed, Error: err.Error()}
	}
	kept, err := e.keepCheckout(ctx, environ)
	if err == nil && !kept {
		if err = e.checkoutRun(ctx, environ); err == nil {
			err = e.markCheckout(ctx, environ)
		}
	}
	if err != nil {
		return setupFailed(err)
	}
	e.mountPreviousDisk()
	e.reportStep(dispatcherapi.StepCloned)
	if e.task.Setup != "" {
		if err := e.runSetupCommand(ctx, environ); err != nil {
			return setupFailed(err)
		}
	}
	e.reportStep(dispatcherapi.StepSetup)
	e.setupDone = true
	// The checkpoint saves the person's work while the shell runs: a
	// machine can go with no notice.
	checkpointing, stopCheckpoints := context.WithCancel(e.marked)
	defer stopCheckpoints()
	go e.checkpoints(checkpointing, e.cfg.clock())
	return e.runShell(environ)
}

// checkoutRunKey is the key in the checkout's git configuration that
// names the dev environment's Run. The wrapper sets it when the checkout
// is complete: after the clone and the restore.
const checkoutRunKey = "factory.run"

// markCheckout marks the checkout of a dev environment complete
// (checkoutRunKey).
func (e *execution) markCheckout(ctx context.Context, environ []string) error {
	if _, _, err := e.git(ctx, environ, e.checkout, "config", "--local", checkoutRunKey, e.task.RunID); err != nil {
		return fmt.Errorf("mark the checkout of the Run: %w", err)
	}
	return nil
}

// keepCheckout keeps the complete checkout of the Run (markCheckout) and
// the run user's home that an earlier Execution of the same dev
// environment left on this VM's disk. It is false when the disk has no
// complete checkout of the Run (hasCompleteCheckout): then checkoutRun
// deletes what is there, clones, and restores the save. Else root writes
// the new secret files and the git configuration (renewSecrets) before
// the run user's next process, as setupTakeOver does, and the first shell
// says that the VM came back.
//
// The checkout can have commits after the last save, so no commit counts
// as the start of the branch (startTip): the save at the end is never
// skipped as untouched.
func (e *execution) keepCheckout(ctx context.Context, environ []string) (bool, error) {
	repository, err := checkRepository(e.task.Repository)
	if err != nil {
		return false, err
	}
	folder, err := checkFolder(e.task.Folder)
	if err != nil {
		return false, err
	}
	checkout := e.cfg.checkout(repository)
	if !e.hasCompleteCheckout(ctx, environ, checkout) {
		return false, nil
	}
	// The complete checkout has the person's own work, newer than the WIP
	// ref's save, and the VM is deleted at the end: a save before the shell
	// (the save at the end of a setup that failed, or of a stop) keeps it.
	e.restoring.Store(false)
	e.checkout = checkout
	if err := e.renewSecrets(); err != nil {
		return false, err
	}
	if err := e.uploads.prepare(e.runUser); err != nil {
		return false, fmt.Errorf("make the project directory: %w", err)
	}
	if err := e.memory.restore(ctx); err != nil {
		return false, err
	}
	tip, _, err := e.git(ctx, environ, checkout, "rev-parse", "HEAD")
	if err != nil {
		return false, fmt.Errorf("find the HEAD of the checkout: %w", err)
	}
	e.remoteTip.Store(strings.TrimSpace(tip))
	e.workDir = filepath.Join(checkout, folder)
	if info, err := os.Stat(e.workDir); err != nil || !info.IsDir() {
		return false, fmt.Errorf("the checkout has no folder %s, the Project's folder", folder)
	}
	e.addShellNote(cameBackNote(e.task.LostMachine))
	fmt.Fprintf(e.log, "wrapper: the VM came back: the wrapper keeps the checkout %s and the home of the Run %s\n",
		checkout, e.task.RunID)
	return true, nil
}

// hasCompleteCheckout tells if checkout is a complete checkout of the Run
// (markCheckout) that an earlier Execution left on this VM's disk. Its git
// runs as the run user, reads only the checkout's configuration, and
// exits before keepCheckout writes the secrets.
func (e *execution) hasCompleteCheckout(ctx context.Context, environ []string, checkout string) bool {
	if info, err := os.Lstat(filepath.Join(checkout, ".git")); err != nil || !info.IsDir() {
		return false
	}
	run, _, err := e.git(ctx, environ, checkout, "config", "--local", "--get", checkoutRunKey)
	if err != nil || strings.TrimSpace(run) != e.task.RunID {
		fmt.Fprintf(e.log, "wrapper: the disk has no complete checkout of the Run %s: the setup clones again\n",
			e.task.RunID)
		return false
	}
	return true
}

// cameBackNote is the line of the first shell on a VM that came back. l
// is the Run's last lost machine: why and when the VM went (nil: not
// known, as from an older Dispatcher).
func cameBackNote(l *dispatcherapi.LostMachine) string {
	went := "this VM was lost"
	if l != nil && l.Reason != "" {
		went = fmt.Sprintf("this VM was lost (%s at %s)", l.Reason, l.At.UTC().Format("15:04 MST"))
	}
	return went + " and came back with its disk: your checkout, your home and the Docker volumes are as they were, " +
		"and the setup command ran again."
}

// addShellNote adds line to the lines that the first shell of the dev
// environment shows. Each line starts with "SolidTrace: ".
func (e *execution) addShellNote(line string) {
	if e.shellNote != "" {
		e.shellNote += "\n"
	}
	e.shellNote += "SolidTrace: " + line
}

// reportStep tells the Dispatcher that the start step name ended now. The
// Dispatcher records it as a run event. A step call that fails does not
// stop the start.
func (e *execution) reportStep(name string) {
	body := dispatcherapi.StartStep{Step: name, At: e.cfg.clock().UTC()}
	ctx, cancel := context.WithTimeout(context.Background(), hcWait)
	defer cancel()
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
		if try == stepTries || ctx.Err() != nil {
			fmt.Fprintf(e.log, "wrapper: the step call of %q failed: %v\n", name, err)
			return
		}
		time.Sleep(pollRetry)
	}
}

// runShell starts the hc core as the run user in the Execution's cgroup,
// and the run user's login shell in an hc terminal of it, in the
// Project's folder. It waits until the end started, and gives the end
// call's body.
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
	// The start of the end ends the shell; the kill after endWait ends
	// what is left, the core and the setup's background work too.
	e.mu.Lock()
	// The person works now: a save replaces the save that the WIP ref has.
	e.restoring.Store(false)
	e.stopTerminal = func() {
		if out, err := e.hc("kill", e.shellAddress()); err != nil {
			fmt.Fprintf(e.log, "wrapper: hc kill %s: %v: %s\n", e.shellAddress(), err, lastLines(out, 5))
		}
	}
	ending, stop := e.ending, e.stopTerminal
	if ending {
		// The end started before the shell: it ends now.
		e.kill = time.AfterFunc(endWait, e.killAll)
	}
	e.mu.Unlock()
	if ending {
		go stop()
	} else {
		e.reportStep(dispatcherapi.StepReady)
	}
	return e.terminalEnded(e.waitForShell(shell), dispatcherapi.EndHarnessExited, "the shell's terminal is gone")
}

// startShell starts the login shell in a new hc terminal, and keeps its
// address (shellAddress). The first shell shows the shellNote first.
func (e *execution) startShell(shell string) error {
	argv := []string{shell, "-l"}
	if e.shellNote != "" {
		argv = []string{"/bin/sh", "-c", `printf '%s\n' "$1"; exec "$2" -l`, "sh", e.shellNote, shell}
		e.shellNote = ""
	}
	address, err := e.startTerminal(shellName, argv...)
	if err != nil {
		return err
	}
	e.shell.Store(address)
	return nil
}

// shellAddress is the hc terminal of the dev environment's shell ("": it
// did not start).
func (e *execution) shellAddress() string {
	address, _ := e.shell.Load().(string)
	return address
}

// waitForShell waits until the end started and the shell ended, and
// gives the shell's exit code (nil when the core is gone, as after the
// end's kill). When the person leaves the shell before the end, a new
// shell starts. A shell that cannot start (quickExits in a row that exit
// in quickExit) ends the Execution.
func (e *execution) waitForShell(shell string) *int {
	tick := time.NewTicker(e.cfg.limitEvery)
	defer tick.Stop()
	started, quick := e.cfg.clock(), 0
	for failures := 0; ; <-tick.C {
		// After the cgroup kill, no program of the terminal is left.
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

// loginShell is the login shell of the user name in /etc/passwd, or
// /bin/sh when it names none.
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

// watchEnvironment ends a dev environment at its limits, which count on
// cfg.clock: the total limit from start (the task call) less the time
// that the Run's earlier Executions used (Limits.UsedSeconds), and the
// idle limit from the last time that a person was on the machine, or that
// no idle time counted (environmentClock). No idle time counts until the
// tick after the shell is ready, and while the scan fails. The limits
// count each limitEvery; the scan of the machine is each presenceEvery,
// and between two scans the last scan holds. Each change of what the
// scan saw goes to the log. Before each end, it warns the people on the
// machine. It replaces watchLimits.
func (e *execution) watchEnvironment(ctx context.Context, start time.Time) {
	limits := environmentLimits{idle: e.task.Limits.Idle(), total: e.task.Limits.Total(), warning: environmentWarning}
	clock := newEnvironmentClock(start, e.task.Limits.Used())
	tick := time.NewTicker(e.cfg.limitEvery)
	defer tick.Stop()
	var (
		seen    presence
		scanErr error
		// scanned is the clock's time of the last scan.
		scanned time.Time
		// ready is true when the shell was ready at the last tick.
		ready bool
		// said is the last line about the people on the machine in the
		// log.
		said string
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
		case seen.connects == 0 && len(seen.logins) == 0:
			line = "no one is on the machine; the idle time counts"
		default:
			line = fmt.Sprintf("on the machine: %d hc connect, the login sessions %v", seen.connects, seen.logins)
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

// warnPeople writes the warning text to the shell's terminal and to the
// terminal of each login session (logins), as wall does.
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

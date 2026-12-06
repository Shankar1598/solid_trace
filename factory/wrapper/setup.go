package wrapper

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"syscall"
)

// runSetupCommand runs the factory file's setup command with sh -c in
// the agent's working directory as the run user, after the checkout and
// before the harness. It runs in the Execution's kill boundary, so a process that it
// leaves goes at the end. A stop or a limit (ctx) kills its process
// group. A failure gives the exit status and the end of the output.
func (e *execution) runSetupCommand(ctx context.Context, environ []string) error {
	cmd := exec.CommandContext(ctx, "sh", "-c", e.task.Setup)
	cmd.Dir = e.workDir
	cmd.Env = e.gitEnv(environ, "")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	e.runUser.start(cmd)
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	// A process that the command leaves can hold the output open.
	cmd.WaitDelay = gitWait
	var out bytes.Buffer
	cmd.Stdout = io.MultiWriter(&out, e.log)
	// A dev environment's setup command starts its background work and
	// returns. That work keeps its output: a file, not a pipe that closes
	// when the command returns.
	var log *os.File
	if e.environment() {
		var err error
		if log, err = os.OpenFile(e.cfg.environmentSetupLog(), os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644); err != nil {
			return fmt.Errorf("make the setup command's log: %w", err)
		}
		defer log.Close()
		cmd.Stdout = log
	}
	cmd.Stderr = cmd.Stdout
	fmt.Fprintf(e.log, "wrapper: the setup command: %s\n", e.task.Setup)
	err := e.boundary.Start(cmd)
	if err == nil {
		err = cmd.Wait()
	}
	if log != nil {
		if b, rerr := os.ReadFile(log.Name()); rerr == nil {
			out.Write(b)
			fmt.Fprintln(e.log, lastLines(string(b), 20))
		}
	}
	if err != nil {
		text := fmt.Sprintf("the setup command (%s) failed: %v", e.task.Setup, err)
		if tail := strings.TrimSpace(lastLines(out.String(), 20)); tail != "" {
			text += ": " + tail
		}
		return errors.New(text)
	}
	return nil
}

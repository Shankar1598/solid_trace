package main

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"unsafe"

	"golang.org/x/term"

	"github.com/solidtrace/cli/command"
)

func attachRunner(stdin, stdout *os.File) func(string) (int, error) {
	if isTerminal(stdin) && isTerminal(stdout) {
		return runAttach
	}
	return nil
}

// rawTerminal is nil when stdin or stdout is not a terminal, as for
// attachRunner.
func rawTerminal(stdin, stdout *os.File) func() (io.ReadWriteCloser, error) {
	if !isTerminal(stdin) || !isTerminal(stdout) {
		return nil
	}
	return func() (io.ReadWriteCloser, error) {
		state, err := term.MakeRaw(int(stdin.Fd()))
		if err != nil {
			return nil, err
		}
		return &rawMode{in: stdin, out: stdout, state: state}, nil
	}
}

type rawMode struct {
	in, out *os.File
	state   *term.State
}

func (r *rawMode) Read(p []byte) (int, error)  { return r.in.Read(p) }
func (r *rawMode) Write(p []byte) (int, error) { return r.out.Write(p) }
func (r *rawMode) Close() error                { return term.Restore(int(r.in.Fd()), r.state) }

// terminalSize gives 80 by 24 for a terminal that does not give its size.
func terminalSize(f *os.File) func() command.TerminalSize {
	if !isTerminal(f) {
		return nil
	}
	fd := f.Fd()
	return func() command.TerminalSize {
		var size struct{ rows, columns, x, y uint16 }
		_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, fd, uintptr(syscall.TIOCGWINSZ),
			uintptr(unsafe.Pointer(&size)))
		if errno != 0 || size.columns == 0 || size.rows == 0 {
			return command.TerminalSize{Columns: 80, Rows: 24}
		}
		return command.TerminalSize{Columns: int(size.columns), Rows: int(size.rows)}
	}
}

// isTerminal is false for /dev/null, which is a character device too.
func isTerminal(f *os.File) bool {
	info, err := f.Stat()
	if err != nil || info.Mode()&os.ModeCharDevice == 0 {
		return false
	}
	null, err := os.Stat(os.DevNull)
	return err == nil && !os.SameFile(info, null)
}

// runAttach catches Ctrl-C, because the terminal sends it to the CLI and to
// the command. A command that a signal ends gives 128 plus the signal, as a
// shell does.
func runAttach(command string) (int, error) {
	interrupts := make(chan os.Signal, 1)
	signal.Notify(interrupts, os.Interrupt)
	defer signal.Stop(interrupts)
	cmd := exec.Command("/bin/sh", "-c", command)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	err := cmd.Run()
	if exit, ok := errors.AsType[*exec.ExitError](err); ok {
		if status, ok := exit.Sys().(syscall.WaitStatus); ok && status.Signaled() {
			return 128 + int(status.Signal()), nil
		}
		return exit.ExitCode(), nil
	}
	return 0, err
}

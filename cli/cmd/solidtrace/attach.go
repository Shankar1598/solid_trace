package main

import (
	"errors"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
)

// attachRunner is runAttach when stdin and stdout are a terminal, else nil:
// then the CLI prints the attach command, for an agent's shell or a
// script.
func attachRunner(stdin, stdout *os.File) func(string) (int, error) {
	if isTerminal(stdin) && isTerminal(stdout) {
		return runAttach
	}
	return nil
}

// isTerminal is true when f is a character device that is not the null
// device. A pipe, a file and /dev/null are not terminals.
func isTerminal(f *os.File) bool {
	info, err := f.Stat()
	if err != nil || info.Mode()&os.ModeCharDevice == 0 {
		return false
	}
	null, err := os.Stat(os.DevNull)
	return err == nil && !os.SameFile(info, null)
}

// runAttach runs command with sh -c, the person's terminal and the CLI's
// environment. Ctrl-C goes to the command, and does not stop the CLI. A
// command that a signal ends gives 128 plus the signal, as a shell does.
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

package main

import (
	"bufio"
	"context"
	"os"
	"os/exec"
	"strings"

	"github.com/solidtrace/cli/command"
)

type tty struct {
	file   *os.File
	reader *bufio.Reader
}

// openTerminal opens /dev/tty. A process with no controlling terminal (a
// ! command in Claude Code, a hook, the background capture) gets an error.
func openTerminal() (command.Terminal, error) {
	f, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return nil, err
	}
	return &tty{file: f, reader: bufio.NewReader(f)}, nil
}

func (t *tty) Write(p []byte) (int, error) { return t.file.Write(p) }

func (t *tty) Close() error { return t.file.Close() }

func (t *tty) ReadLine(ctx context.Context, hidden bool) (string, error) {
	if hidden {
		saved, err := t.stty("-g")
		if err != nil {
			return "", err
		}
		if _, err := t.stty("-echo"); err != nil {
			return "", err
		}
		defer func() {
			_, _ = t.stty(strings.TrimSpace(saved))
			_, _ = t.file.WriteString("\n")
		}()
	}
	type result struct {
		line string
		err  error
	}
	read := make(chan result, 1)
	go func() {
		line, err := t.reader.ReadString('\n')
		read <- result{strings.TrimRight(line, "\r\n"), err}
	}()
	select {
	case r := <-read:
		return r.line, r.err
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

func (t *tty) stty(arg string) (string, error) {
	cmd := exec.Command("stty", arg)
	cmd.Stdin = t.file
	out, err := cmd.Output()
	return string(out), err
}

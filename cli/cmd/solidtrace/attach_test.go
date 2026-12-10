package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRunAttachGivesTheExitCodeOfTheCommand(t *testing.T) {
	t.Setenv("SOLIDTRACE_ATTACH_TEST", "yes")
	for command, want := range map[string]int{
		"exit 0":                               0,
		"exit 3":                               3,
		`test "$SOLIDTRACE_ATTACH_TEST" = yes`: 0,
		"kill -TERM $$":                        143,
		// A Ctrl-C in the terminal goes to the CLI too: the CLI goes on.
		"kill -INT $PPID; exit 7": 7,
	} {
		code, err := runAttach(command)
		if err != nil || code != want {
			t.Errorf("%s: exit %d, error %v; want %d", command, code, err, want)
		}
	}
}

func TestTheCLIRunsNoAttachCommandWithAPipeAFileOrTheNullDevice(t *testing.T) {
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	defer writer.Close()
	file, err := os.Create(filepath.Join(t.TempDir(), "out"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	null, err := os.OpenFile(os.DevNull, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer null.Close()
	for name, f := range map[string]*os.File{"a pipe": reader, "a file": file, os.DevNull: null} {
		if attachRunner(f, f) != nil {
			t.Errorf("%s counts as a terminal", name)
		}
	}
}

func TestTerminalWidthIsNilForAPipeOrTheNullDevice(t *testing.T) {
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	defer writer.Close()
	null, err := os.OpenFile(os.DevNull, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer null.Close()
	for name, f := range map[string]*os.File{"a pipe": writer, os.DevNull: null} {
		if terminalWidth(f) != nil {
			t.Errorf("%s gives a terminal width: the status block would write cursor codes to it", name)
		}
	}
}

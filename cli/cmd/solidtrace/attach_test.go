package main

import "testing"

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

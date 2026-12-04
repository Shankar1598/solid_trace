package command_test

import (
	"bytes"
	"context"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/solidtrace/cli/command"
)

// cli runs solidtrace with args on a machine with no sign-in.
func cli(t *testing.T, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errOut bytes.Buffer
	env := command.Env{Stdout: &out, Stderr: &errOut, ConfigDir: t.TempDir(), ClaudeProjectsDir: t.TempDir(),
		Version: "v1.2.3", Now: time.Now}
	code = command.Run(context.Background(), args, env)
	return code, out.String(), errOut.String()
}

func TestHelpGivesOneLineForEachCommandAndTheNextSteps(t *testing.T) {
	for _, args := range [][]string{{"--help"}, {"-h"}, {"help"}, {"help", "help"}, {"help", "-h"}, {"help", "--help"}} {
		code, out, stderr := cli(t, args...)
		if code != 0 || stderr != "" {
			t.Fatalf("%v: exit %d, stderr %q", args, code, stderr)
		}
		for _, want := range []string{"\ncommands[25]:\n", "\n  runs list|get  List the Runs, or show one\n",
			"\n  version  Print the version of this solidtrace\n",
			"\nhelp[2]:\n  Run `solidtrace <command> --help` for the arguments of one command\n"} {
			if !strings.Contains(out, want) {
				t.Errorf("%v: no %q in\n%s", args, want, out)
			}
		}
		if len(out) > 3000 {
			t.Errorf("%v: the index has %d characters; it must be short", args, len(out))
		}
	}
}

// Each command in the index has its help, which starts with its forms.
func TestEachCommandOfTheIndexHasItsHelp(t *testing.T) {
	_, index, _ := cli(t, "--help")
	_, lines, _ := strings.Cut(index, "commands[25]:\n")
	lines, _, _ = strings.Cut(lines, "help[")
	var names []string
	for _, line := range strings.Split(strings.TrimSpace(lines), "\n") {
		names = append(names, strings.Fields(line)[0])
	}
	if len(names) != 25 {
		t.Fatalf("%d commands in the index:\n%s", len(names), index)
	}
	for _, name := range names {
		code, out, stderr := cli(t, "help", name)
		if code != 0 || stderr != "" || !strings.HasPrefix(out, "solidtrace "+name) {
			t.Errorf("help %s: exit %d\nstdout: %s\nstderr: %s", name, code, out, stderr)
		}
	}
}

func TestAVerbWithHelpBeforeTwoDashesGivesItsHelp(t *testing.T) {
	_, want, _ := cli(t, "help", "runs")
	if !strings.HasPrefix(want, "solidtrace runs list [--dispatcher URL]\n    List the Runs of your Organization, newest first.\n") ||
		strings.Contains(want, "solidtrace start") {
		t.Fatalf("help runs:\n%s", want)
	}
	for _, args := range [][]string{{"runs", "--help"}, {"runs", "-h"}, {"runs", "list", "-h"},
		{"runs", "get", "--dispatcher", "https://d.example.com", "--help"}} {
		code, out, stderr := cli(t, args...)
		if code != 0 || out != want || stderr != "" {
			t.Errorf("%v: exit %d\nstdout: %s\nstderr: %s", args, code, out, stderr)
		}
	}
}

func TestHelpAfterTwoDashesIsAnArgument(t *testing.T) {
	code, out, stderr := cli(t, "message", "r1", "--", "-h")
	if code != 1 || out != "" || !strings.Contains(stderr, "no Dispatcher URL") {
		t.Errorf("exit %d\nstdout: %s\nstderr: %s", code, out, stderr)
	}
}

// The arguments of check are a command, so only a first -h asks for help.
func TestHelpOfCheckIsOnlyAFirstHelpFlag(t *testing.T) {
	if code, out, _ := cli(t, "check", "-h"); code != 0 || !strings.HasPrefix(out, "solidtrace check [COMMAND...]\n") {
		t.Errorf("check -h: exit %d\n%s", code, out)
	}
	if code, out, stderr := cli(t, "check", "du", "-h"); code != 1 || out != "" || stderr == "" {
		t.Errorf("check du -h: exit %d\nstdout: %s\nstderr: %s", code, out, stderr)
	}
}

// The hook command reads its input on stdin; its help must not wait for it.
func TestCaptureHelpDoesNotReadStdin(t *testing.T) {
	stdin, writer := io.Pipe()
	defer writer.Close()
	var out, errOut bytes.Buffer
	done := make(chan int, 1)
	go func() {
		done <- command.Run(context.Background(), []string{"capture", "-h"},
			command.Env{Stdin: stdin, Stdout: &out, Stderr: &errOut, ConfigDir: t.TempDir()})
	}()
	select {
	case code := <-done:
		if code != 0 || !strings.Contains(out.String(), "\nsolidtrace capture --detach\n") || errOut.Len() != 0 {
			t.Errorf("exit %d\nstdout: %s\nstderr: %s", code, out.String(), errOut.String())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("capture -h waits on stdin")
	}
}

func TestAnUnknownCommandPointsToTheHelp(t *testing.T) {
	for _, args := range [][]string{{"lgoin"}, {"help", "lgoin"}} {
		code, out, stderr := cli(t, args...)
		if code != 2 || out != "" || stderr != "solidtrace: unknown command \"lgoin\"\nhelp[1]:\n  Run `solidtrace --help`\n" {
			t.Errorf("%v: exit %d\nstdout: %s\nstderr: %s", args, code, out, stderr)
		}
	}
}

func TestFlagAndUsageErrorsStayOnStderrWithExit2(t *testing.T) {
	for args, want := range map[string]string{
		"runs":              "solidtrace runs: give list, or get RUN_ID\n",
		"runs list --nope":  "flag provided but not defined: -nope",
		"task add two more": "solidtrace task add: give one title in quotes",
	} {
		code, out, stderr := cli(t, strings.Fields(args)...)
		hint := "\nhelp[1]:\n  Run `solidtrace " + strings.Fields(args)[0] + " --help`\n"
		if code != 2 || out != "" || !strings.Contains(stderr, want) || !strings.HasSuffix(stderr, hint) {
			t.Errorf("%s: exit %d\nstdout: %s\nstderr: %s", args, code, out, stderr)
		}
	}
}

func TestVersion(t *testing.T) {
	for _, arg := range []string{"version", "--version"} {
		if code, out, _ := cli(t, arg); code != 0 || out != "solidtrace v1.2.3\n" {
			t.Errorf("%s: exit %d, %q", arg, code, out)
		}
	}
	_, want, _ := cli(t, "version", "--help")
	if code, out, stderr := cli(t, "help", "--version"); code != 0 || out != want || stderr != "" {
		t.Errorf("help --version: exit %d\nstdout: %s\nstderr: %s", code, out, stderr)
	}
}

// A wrong call prints the help of its verb on stderr, after the error
// line when there is one, with exit 2.
func TestAWrongCallPrintsTheHelpOfItsVerb(t *testing.T) {
	for _, c := range []struct {
		verb  string
		args  []string
		first string
	}{
		{"auto-update", []string{"auto-update"}, ""},
		{"auto-update", []string{"auto-update", "maybe"}, ""},
		{"bitbucket", []string{"bitbucket", "logout"}, ""},
		{"schedules", []string{"schedules", "bogus"}, ""},
		{"schedules", []string{"schedules", "get"}, ""},
		{"capture", []string{"capture", "status", "--bogus"}, "solidtrace capture status: unknown argument \"--bogus\"\n"},
		{"review", []string{"review", "final", "--bogus"}, "flag provided but not defined: -bogus\n"},
		{"version", []string{"version", "extra"}, ""},
		{"version", []string{"--version", "extra"}, ""},
	} {
		_, help, _ := cli(t, c.verb, "--help")
		code, out, stderr := cli(t, c.args...)
		if code != 2 || out != "" || stderr != c.first+help {
			t.Errorf("%v: exit %d\nstdout: %s\nstderr: %s\nwant stderr: %s", c.args, code, out, stderr, c.first+help)
		}
	}
}

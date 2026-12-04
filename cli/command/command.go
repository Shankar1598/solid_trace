// Package command is the solidtrace command line: it reads the arguments
// and runs one verb. Env holds everything that it reads from the machine,
// so tests run it against fakes.
package command

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"slices"
	"time"

	"github.com/solidtrace/cli/credentials"
	"github.com/solidtrace/cli/internal/axi"
	"github.com/solidtrace/cli/signin"
)

// Env is the machine that the command runs on.
type Env struct {
	// Stdin is the hook input of `capture`, and the token of
	// `connections set`.
	Stdin io.Reader
	// Dir is the current directory, in which `start` finds the Project
	// ("" is the process's own).
	Dir    string
	Stdout io.Writer
	Stderr io.Writer
	// ConfigDir holds the credentials file.
	ConfigDir string
	HTTP      *http.Client
	// OpenBrowser opens a URL in the person's browser. Nil means that the
	// machine has no browser, so `login` uses the device flow.
	OpenBrowser func(url string) error
	// LinearAuthorizeURL is Linear's approval page for `connections add
	// linear` ("" is LinearAuthorizeURL; the tests set a fake).
	LinearAuthorizeURL string
	Now                func() time.Time
	Sleep              func(ctx context.Context, d time.Duration) error
	// Version is the CLI's version.
	Version string
	// ClaudeProjectsDir is where Claude Code keeps the transcripts, for
	// `capture status`.
	ClaudeProjectsDir string
	// Detach starts `solidtrace capture` in the background with input on
	// its stdin, and does not wait for it. The hook of the plugin
	// (`capture --detach`) uses it.
	Detach func(input []byte) error
	// AgentSocket is the path of the agent's socket inside a Run (""
	// outside one), for `report`.
	AgentSocket string
	// ClaudeEffort is CLAUDE_EFFORT, which Claude Code sets in the
	// environment of its Bash tool: the effort of the agent that runs the
	// shell, for `review models`.
	ClaudeEffort string
	// ClaudeSessionID is ClaudeSessionEnv, which Claude Code sets in
	// the environment of its Bash tool: the Agent session of `evidence
	// add`.
	ClaudeSessionID string
	// StartClaude starts Claude Code (claude) with args in dir, in place
	// of this process, for `resume`. Nil means that the machine cannot.
	StartClaude func(dir string, args []string) error
	// Update installs the release tag on this machine (the setup script:
	// the CLI, the marketplace and the plugin), with its output on log,
	// for auto-update. Nil means that the machine cannot.
	Update func(ctx context.Context, tag string, log io.Writer) error
	// OpenTerminal opens the person's terminal, for `bitbucket login`. Nil,
	// or an error, means that the process has no terminal.
	OpenTerminal func() (Terminal, error)
}

// verb is one command of solidtrace, such as runs.
type verb struct {
	name string
	// synopsis is the verb's line in the index: its form, two spaces, and
	// what it does.
	synopsis string
	// help is what `solidtrace VERB --help` prints: each form of the verb,
	// with what it does.
	help string
	// command is true when the verb's arguments are a command to run, such
	// as `check du -h`: only a first -h or --help asks for help.
	command bool
	run     func(ctx context.Context, args []string, env Env) int
}

// Run runs the command of args and returns its exit code. With no args it
// shows the home view, and -h or --help before -- shows the verb's help. A
// call that the verb cannot run (exit 2) ends with the help of the verb on
// stderr, or with a line that tells how to get it.
func Run(ctx context.Context, args []string, env Env) int {
	if len(args) == 0 {
		writeHomeView(ctx, env)
		return 0
	}
	name := args[0]
	switch name {
	case "help", "-h", "--help":
		topic := "help"
		if name == "help" && len(args) > 1 {
			topic = args[1]
		}
		switch topic {
		case "help", "-h", "--help":
			writeIndex(env.Stdout)
			return 0
		case "--version":
			topic = "version"
		}
		v, ok := findVerb(topic)
		if !ok {
			return unknownCommand(env, topic)
		}
		fmt.Fprint(env.Stdout, v.help)
		return 0
	case "--version":
		name = "version"
	}
	v, ok := findVerb(name)
	if !ok {
		return unknownCommand(env, name)
	}
	helpArgs := args[1:]
	if v.command {
		helpArgs = helpArgs[:min(1, len(helpArgs))]
	}
	if asksForHelp(helpArgs) {
		fmt.Fprint(env.Stdout, v.help)
		return 0
	}
	stderr := &verbStderr{Writer: env.Stderr}
	env.Stderr = stderr
	code := v.run(ctx, args[1:], env)
	if code == 2 && !stderr.helpWritten {
		axi.Help(stderr, "Run `solidtrace "+v.name+" --help`")
	}
	return code
}

// verbStderr is the stderr of a verb. It knows whether wrongCall wrote the
// help of the verb on it.
type verbStderr struct {
	io.Writer
	helpWritten bool
}

func findVerb(name string) (verb, bool) {
	i := slices.IndexFunc(verbs, func(v verb) bool { return v.name == name })
	if i < 0 {
		return verb{}, false
	}
	return verbs[i], true
}

// asksForHelp is true when -h or --help comes before "--".
func asksForHelp(args []string) bool {
	for _, a := range args {
		switch a {
		case "--":
			return false
		case "-h", "--help", "-help":
			return true
		}
	}
	return false
}

// wrongCall writes the help of the verb name on stderr, for a call that the
// verb cannot run, and gives exit 2.
func wrongCall(env Env, name string) int {
	v, _ := findVerb(name)
	fmt.Fprint(env.Stderr, v.help)
	if stderr, ok := env.Stderr.(*verbStderr); ok {
		stderr.helpWritten = true
	}
	return 2
}

func unknownCommand(env Env, name string) int {
	fmt.Fprintf(env.Stderr, "solidtrace: unknown command %q\n", name)
	axi.Help(env.Stderr, "Run `solidtrace --help`")
	return 2
}

// writeIndex writes one line for each verb, and the next steps.
func writeIndex(w io.Writer) {
	fmt.Fprintln(w, "solidtrace: the SolidTrace agent CLI. Usage: solidtrace <command> [arguments]")
	synopses := make([]string, len(verbs))
	for i, v := range verbs {
		synopses[i] = v.synopsis
	}
	axi.Lines(w, "commands", synopses...)
	axi.Help(w, "Run `solidtrace <command> --help` for the arguments of one command",
		"Run `solidtrace` to see the state of this machine")
}

func captureCommand(ctx context.Context, args []string, env Env) int {
	if len(args) > 0 && args[0] == "status" {
		return captureStatus(ctx, args[1:], env)
	}
	if len(args) > 0 && args[0] == "--detach" {
		return detachHook(ctx, env)
	}
	return captureHook(ctx, env)
}

func printVersion(_ context.Context, args []string, env Env) int {
	if len(args) > 0 {
		return wrongCall(env, "version")
	}
	fmt.Fprintf(env.Stdout, "solidtrace %s\n", env.Version)
	return 0
}

func (env Env) store() credentials.Store {
	return credentials.Store{Dir: env.ConfigDir}
}

func (env Env) signinClient() *signin.Client {
	return &signin.Client{HTTP: env.HTTP, UserAgent: "solidtrace/" + env.Version, Now: env.Now, Sleep: env.Sleep}
}

// Source is the sign-in's token source on env.
func (env Env) Source() *signin.Source {
	return &signin.Source{Store: env.store(), Client: env.signinClient()}
}

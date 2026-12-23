package command

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/solidtrace/cli/credentials"
	"github.com/solidtrace/cli/internal/axi"
	"github.com/solidtrace/cli/signin"
)

type Env struct {
	Stdin io.Reader
	// Dir is the current directory, in which `start` finds the Project
	// ("" is the process's own).
	Dir       string
	Stdout    io.Writer
	Stderr    io.Writer
	ConfigDir string
	// Org is the slug of the sign-in that the command uses, from --org or
	// SOLIDTRACE_ORG. "" is the default sign-in.
	Org  string
	HTTP *http.Client
	// OpenBrowser opens a URL in the person's browser. Nil means that the
	// machine has no browser, so `login` uses the device flow.
	OpenBrowser        func(url string) error
	LinearAuthorizeURL string
	Now                func() time.Time
	Sleep              func(ctx context.Context, d time.Duration) error
	Version            string
	ClaudeProjectsDir  string
	// Detach starts `solidtrace capture` in the background with input on
	// its stdin, and does not wait for it.
	Detach func(input []byte) error
	// AgentSocket is the path of the agent's socket inside a Run (""
	// outside one), for `report`.
	AgentSocket string
	// OrganizationURL is the page of the Run's Organization in Console inside
	// a Run ("": the wrapper does not give it). Only a Run uses it.
	OrganizationURL string
	TokenFile       string
	// ClaudeEffort is CLAUDE_EFFORT, which Claude Code sets in the
	// environment of its Bash tool: the effort of the agent that runs the
	// shell, for `review models`.
	ClaudeEffort string
	// ClaudeSessionID is ClaudeSessionEnv, which Claude Code sets in
	// the environment of its Bash tool: the Agent session of `artifact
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
	// RunAttach runs the attach command of a take-over or of a dev
	// environment with sh -c, the person's terminal and the CLI's
	// environment, and gives its exit code. Nil means that stdin or stdout
	// is not a terminal, so the CLI prints the command.
	RunAttach   func(command string) (exitCode int, err error)
	RawTerminal func() (io.ReadWriteCloser, error)
	// StdoutSize gives the size of stdout's terminal, for the status block
	// of a start. Nil means that stdout is not a terminal.
	StdoutSize func() TerminalSize
}

// TerminalSize is the size of a terminal, in characters.
type TerminalSize struct{ Columns, Rows int }

type verb struct {
	name     string
	synopsis string
	help     string
	command  bool
	run      func(ctx context.Context, args []string, env Env) int
}

func Run(ctx context.Context, args []string, env Env) int {
	args, org, ok := takeOrg(args)
	if !ok {
		fmt.Fprintln(env.Stderr, "solidtrace: give an Organization slug after --org")
		return 2
	}
	env.Org = cmp.Or(org, env.Org)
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

type verbStderr struct {
	io.Writer
	helpWritten bool
}

// wordsBeforeText gives, for each verb that ends with free text or a
// command, the number of words that come before that text and are not
// flags: the RUN_ID of message.
var wordsBeforeText = map[string]int{"check": 0, "start": 0, "message": 1, "interrupt": 1, "hand-back": 1}

// takeOrg takes --org SLUG out of args, up to a "--", and up to the free
// text or the command of a verb in wordsBeforeText.
func takeOrg(args []string) ([]string, string, bool) {
	var rest []string
	org, before := "", -1
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--" || before == 0 && !strings.HasPrefix(a, "-"):
			return append(rest, args[i:]...), org, true
		case a == "--org":
			if i+1 == len(args) || args[i+1] == "" {
				return nil, "", false
			}
			i++
			org = args[i]
		case strings.HasPrefix(a, "--org="):
			if org = strings.TrimPrefix(a, "--org="); org == "" {
				return nil, "", false
			}
		default:
			if before > 0 && !strings.HasPrefix(a, "-") {
				before--
			}
			if n, ok := wordsBeforeText[a]; ok && len(rest) == 0 {
				before = n
			}
			rest = append(rest, a)
		}
	}
	return rest, org, true
}

// isOrgFlag tells if a word is --org or --org=SLUG.
func isOrgFlag(a string) bool {
	return a == "--org" || strings.HasPrefix(a, "--org=")
}

func findVerb(name string) (verb, bool) {
	i := slices.IndexFunc(verbs, func(v verb) bool { return v.name == name })
	if i < 0 {
		return verb{}, false
	}
	return verbs[i], true
}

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

func writeIndex(w io.Writer) {
	fmt.Fprintln(w, "solidtrace: the SolidTrace agent CLI. Usage: solidtrace <command> [arguments]")
	synopses := make([]string, len(verbs))
	for i, v := range verbs {
		synopses[i] = v.synopsis
	}
	axi.Lines(w, "commands", synopses...)
	axi.Help(w, "Run `solidtrace <command> --help` for the arguments of one command",
		"Run `solidtrace` to see the state of this machine",
		"Give `--org SLUG`, or set SOLIDTRACE_ORG, to use the sign-in of one Organization (see `solidtrace login --help`)")
}

func captureCommand(ctx context.Context, args []string, env Env) int {
	env.Org = ""
	if len(args) > 0 && args[0] == "status" {
		return captureStatus(ctx, args[1:], env)
	}
	if env.AgentSocket != "" {
		return 0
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
	return credentials.Store{Dir: env.ConfigDir, Org: env.Org}
}

func (env Env) signinClient() *signin.Client {
	return &signin.Client{HTTP: env.HTTP, UserAgent: "solidtrace/" + env.Version, Now: env.Now, Sleep: env.Sleep}
}

func (env Env) Source() *signin.Source {
	return &signin.Source{Store: env.store(), Client: env.signinClient(), TokenFile: env.TokenFile}
}

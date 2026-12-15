package command

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"strings"

	"github.com/solidtrace/cli/dispatcherapi"
	"github.com/solidtrace/cli/internal/axi"
)

type terminalState int

const (
	terminalNone terminalState = iota
	terminalWaiting
	terminalNoCommand
	terminalOlderDispatcher
	terminalReady
)

func terminalOf(run dispatcherapi.Run) (dispatcherapi.Execution, terminalState) {
	if run.State == dispatcherapi.StateQueued {
		return dispatcherapi.Execution{}, terminalWaiting
	}
	if run.State != dispatcherapi.StateTakenOver {
		return dispatcherapi.Execution{}, terminalNone
	}
	if len(run.Executions) == 0 {
		return dispatcherapi.Execution{}, terminalWaiting
	}
	e := run.Executions[len(run.Executions)-1]
	switch {
	case e.State != dispatcherapi.ExecutionRunning:
		return e, terminalWaiting
	case e.Attach == "":
		return e, terminalNoCommand
	case e.Terminal == "":
		return e, terminalOlderDispatcher
	case e.ReadyAt == nil:
		return e, terminalWaiting
	}
	return e, terminalReady
}

type terminalWords struct {
	terminal       string
	runNoun        string
	notLiveMessage string
	afterLeaving   string
	leftHelp       []string
	goesOn         string
	ended          string
	endHint        string
	// reads is how many times the CLI reads the Run after the attach
	// command exits, one second apart, until it sees how the terminal
	// ended.
	reads int
}

func wordsOf(run dispatcherapi.Run) terminalWords {
	attachAgain := "Run `solidtrace attach " + run.ID + "` to attach again"
	if run.Kind == dispatcherapi.RunEnvironment {
		stop := "Run `solidtrace stop " + run.ID + "` to end it"
		return terminalWords{terminal: "shell", runNoun: "dev environment",
			notLiveMessage: fmt.Sprintf("the dev environment is %s (%s)", run.State, run.Reason),
			afterLeaving:   "You left the shell. The dev environment goes on.",
			leftHelp:       []string{attachAgain, stop},
			goesOn:         "The dev environment goes on.",
			ended:          "The dev environment ended.",
			endHint:        stop,
			reads:          1}
	}
	handBack := "Run `solidtrace hand-back " + run.ID + " \"message\"` to give the Run back to the agent"
	return terminalWords{terminal: "terminal", runNoun: "Run",
		notLiveMessage: fmt.Sprintf("the Run is %s, not taken over (%s)", run.State, run.Reason),
		afterLeaving: "The terminal closed. If you left it (Ctrl-\\), the take-over goes on. If you exited the " +
			"Agent session, the take-over ends.",
		leftHelp: []string{attachAgain + ", if you left the terminal",
			"Run `solidtrace runs get " + run.ID + "` to see if the take-over ended", handBack},
		goesOn:  "The take-over goes on.",
		ended:   "The take-over ended.",
		endHint: handBack,
		reads:   4}
}

func (w terminalWords) waitLine() string {
	return fmt.Sprintf("Waiting until the %s is ready (Ctrl-C stops the wait, not the %s).", w.terminal, w.runNoun)
}

func noAttachFlag(flags *flag.FlagSet) *bool {
	return flags.Bool("no-attach", false, "print the command that attaches you, and do not run it")
}

func attaches(env Env, noAttach bool) bool {
	return env.RunAttach != nil && !noAttach
}

func waitForTerminal(ctx context.Context, env Env, client *dispatcherapi.Client, run dispatcherapi.Run,
	verb string) (dispatcherapi.Run, dispatcherapi.Execution, bool) {
	run, err := waitForStart(ctx, env, client, run, wordsOf(run).waitLine(), func(run dispatcherapi.Run) bool {
		_, state := terminalOf(run)
		return state != terminalWaiting
	})
	words := wordsOf(run)
	if err != nil {
		if !errors.Is(err, context.Canceled) {
			fmt.Fprintf(env.Stderr, "solidtrace %s: %v\n", verb, err)
		}
		fmt.Fprintf(env.Stderr, "solidtrace %s: the wait stopped, and the %s goes on.\n%s\n", verb, words.runNoun, run.URL)
		return run, dispatcherapi.Execution{}, false
	}
	e, state := terminalOf(run)
	switch state {
	case terminalNone:
		fmt.Fprintf(env.Stderr, "solidtrace %s: %s\n", verb, words.notLiveMessage)
		return run, e, false
	case terminalNoCommand:
		printNoCommand(env, verb, words)
		return run, e, false
	}
	return run, e, true
}

func printNoCommand(env Env, verb string, words terminalWords) {
	fmt.Fprintf(env.Stderr, "solidtrace %s: the Dispatcher has no attach command for the %s. The agent image is "+
		"older than the Dispatcher (the operator must bake the agent image again), or the %s started before the "+
		"Dispatcher's upgrade.\n", verb, words.terminal, words.runNoun)
}

func printOlderDispatcher(w io.Writer, e dispatcherapi.Execution) {
	fmt.Fprintf(w, "The Dispatcher is older than this CLI. This CLI runs only an attach command from a "+
		"Dispatcher of its release, so it does not run this one:\n  %s\n", e.Attach)
}

// runsAttachFrom tells if the CLI runs an attach command that it got from
// the Dispatcher at dispatcherURL: only over https, on the person's own
// computer, or over the tailnet with no proxy. Over plain http on another
// network or through a proxy, a person who can change the traffic chooses
// the command.
func runsAttachFrom(dispatcherURL string, proxy func(*http.Request) (*url.URL, error)) bool {
	u, err := url.Parse(dispatcherURL)
	if err != nil {
		return false
	}
	if u.Scheme == "https" {
		return true
	}
	if proxy != nil {
		if p, err := proxy(&http.Request{URL: u}); err != nil || p != nil {
			return false
		}
	}
	host := strings.ToLower(u.Hostname())
	if host == "localhost" || strings.HasSuffix(host, ".ts.net") {
		return true
	}
	ip, err := netip.ParseAddr(host)
	return err == nil && (ip.IsLoopback() || tailnet.Contains(ip.Unmap()))
}

var tailnet = netip.MustParsePrefix("100.64.0.0/10")

// proxyOf gives the proxy function of the client's transport, or nil when
// the transport is not an *http.Transport.
func proxyOf(client *http.Client) func(*http.Request) (*url.URL, error) {
	transport := http.DefaultTransport
	if client.Transport != nil {
		transport = client.Transport
	}
	if t, ok := transport.(*http.Transport); ok {
		return t.Proxy
	}
	return nil
}

func printPlainHTTP(w io.Writer, name string, commands ...string) {
	noun := "command"
	if len(commands) > 1 {
		noun = "commands"
	}
	fmt.Fprintf(w, "The Dispatcher is reached over plain http on another network or through a proxy, so this CLI "+
		"does not run a command that it got that way. Use an https Dispatcher URL (--dispatcher), or the tailnet "+
		"with no proxy (NO_PROXY). The %s %s:\n", name, noun)
	printCommands(w, commands)
}

func attachTerminal(ctx context.Context, env Env, client *dispatcherapi.Client, run dispatcherapi.Run,
	verb string) int {
	run, e, ok := waitForTerminal(ctx, env, client, run, verb)
	if !ok {
		return 1
	}
	if e.Terminal == "" {
		printOlderDispatcher(env.Stdout, e)
		return 0
	}
	return attachReady(ctx, env, client, run, e, verb)
}

func attachReady(ctx context.Context, env Env, client *dispatcherapi.Client, run dispatcherapi.Run,
	e dispatcherapi.Execution, verb string) int {
	code, ran := runFromDispatcher(env, client, verb, "attach", "Attaching", e.Attach)
	if !ran || code != 0 {
		return code
	}
	printAfterAttach(ctx, env, client, run, e)
	return 0
}

func runFromDispatcher(env Env, client *dispatcherapi.Client, verb, name, doing, command string) (code int, ran bool) {
	if !runsAttachFrom(client.URL, proxyOf(client.HTTP)) {
		printPlainHTTP(env.Stdout, name, command)
		return 0, false
	}
	fmt.Fprintf(env.Stdout, "%s: %s\n", doing, command)
	code, err := env.RunAttach(command)
	if err != nil {
		fmt.Fprintf(env.Stderr, "solidtrace %s: %v\n", verb, err)
		return 1, false
	}
	if code != 0 {
		fmt.Fprintf(env.Stderr, "The %s command ended with exit code %d.\n  %s\n", name, code, command)
	}
	return code, true
}

// printAfterAttach says how the terminal ended. When the person exits the
// Agent session of a take-over, its Execution ends some seconds later, so
// the CLI reads the Run again for a few seconds before it says that the
// take-over goes on.
func printAfterAttach(ctx context.Context, env Env, client *dispatcherapi.Client, run dispatcherapi.Run,
	attached dispatcherapi.Execution) {
	words := wordsOf(run)
	var now dispatcherapi.Run
	changed := false
	for read := 0; read < words.reads && !changed; read++ {
		if read > 0 && env.Sleep(ctx, takeOverPoll) != nil {
			break
		}
		got, err := client.Get(ctx, run.ID)
		if err != nil {
			continue
		}
		e, _ := terminalOf(got)
		now, changed = got, e.ID != attached.ID || e.State != dispatcherapi.ExecutionRunning
	}
	switch {
	case !changed:
		fmt.Fprintf(env.Stdout, "\n%s\n", words.afterLeaving)
		axi.Help(env.Stdout, words.leftHelp...)
	case now.State == dispatcherapi.StateQueued || now.State == dispatcherapi.StateTakenOver:
		fmt.Fprintf(env.Stdout, "\n%s Run %s is %s (%s).\n%s\n", words.goesOn, now.ID, now.State, now.Reason, now.URL)
		axi.Help(env.Stdout, "Run `solidtrace attach "+run.ID+"` to attach again", words.endHint)
	default:
		fmt.Fprintf(env.Stdout, "\n%s Run %s is %s (%s).\n%s\n", words.ended, now.ID, now.State, now.Reason, now.URL)
	}
}

func attach(ctx context.Context, args []string, env Env) int {
	flags := flag.NewFlagSet("attach", flag.ContinueOnError)
	flags.SetOutput(env.Stderr)
	dispatcherURL := dispatcherFlag(flags)
	noAttach := noAttachFlag(flags)
	positional, ok := parseInterspersed(flags, args)
	if !ok {
		return 2
	}
	if len(positional) > 1 {
		fmt.Fprintln(env.Stderr, "solidtrace attach: give one RUN_ID")
		return 2
	}
	client, setupErr := env.dispatcher(ctx, *dispatcherURL)
	if env.setupStops(setupErr, *dispatcherURL, positional) {
		fmt.Fprintf(env.Stderr, "solidtrace attach: %v\n", setupErr)
		return 1
	}
	id, picked, code := runIDOf(ctx, env, client, positional, attachPick)
	if !picked {
		return code
	}
	run, client, err := onRun(ctx, env, client, setupErr, *dispatcherURL, id,
		func(c *dispatcherapi.Client) (dispatcherapi.Run, error) { return c.Get(ctx, id) })
	if err != nil {
		fmt.Fprintf(env.Stderr, "solidtrace attach: %v\n", err)
		return 1
	}
	if attaches(env, *noAttach) {
		return attachTerminal(ctx, env, client, run, "attach")
	}
	return printAttachCommand(env, run)
}

func printAttachCommand(env Env, run dispatcherapi.Run) int {
	words := wordsOf(run)
	e, state := terminalOf(run)
	switch {
	case state == terminalNone:
		fmt.Fprintf(env.Stderr, "solidtrace attach: %s\n", words.notLiveMessage)
		return 1
	case state == terminalNoCommand:
		printNoCommand(env, "attach", words)
		return 1
	case e.State != dispatcherapi.ExecutionRunning:
		fmt.Fprintf(env.Stdout, "The attach command of %s %s is not known yet: its Execution does not run yet.\n%s\n",
			words.runNoun, run.ID, run.URL)
		axi.Help(env.Stdout, "Run `solidtrace attach "+run.ID+"` again when the Execution runs")
		return 0
	case state == terminalOlderDispatcher:
		printOlderDispatcher(env.Stdout, e)
		return 0
	case state == terminalWaiting:
		fmt.Fprintf(env.Stdout, "The %s is not ready yet.\n", words.terminal)
	default:
		fmt.Fprintf(env.Stdout, "The %s is ready.\n", words.terminal)
	}
	fmt.Fprintf(env.Stdout, "Attach with:\n  %s\n", e.Attach)
	axi.Help(env.Stdout, words.endHint)
	return 0
}

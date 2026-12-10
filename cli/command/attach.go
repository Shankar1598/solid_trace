package command

import (
	"context"
	"errors"
	"flag"
	"fmt"

	"github.com/solidtrace/cli/dispatcherapi"
	"github.com/solidtrace/cli/internal/axi"
)

// terminal is the state of the terminal that a person attaches to: the
// Agent session of a take-over, or the shell of a dev environment.
type terminal int

const (
	// terminalNone: the Run has no take-over or dev environment that runs.
	terminalNone terminal = iota
	// terminalWaiting: the Run is queued, or its terminal is not ready.
	terminalWaiting
	// terminalNoCommand: the Execution runs, but the Dispatcher has no
	// attach command for it, because its wrapper is from an older agent
	// image.
	terminalNoCommand
	terminalReady
)

// terminalOf is the state of the Run's terminal, and the last Execution,
// which has the terminal.
func terminalOf(run dispatcherapi.Run) (dispatcherapi.Execution, terminal) {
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
	case e.ReadyAt == nil:
		return e, terminalWaiting
	}
	return e, terminalReady
}

// terminalWords are the words for the terminal of a Run's kind.
type terminalWords struct {
	// terminal is the name of the terminal: "terminal" or "shell".
	terminal string
	// subject is what goes on when the person stops a wait.
	subject string
	// notLiveMessage says why the Run has no terminal that runs.
	notLiveMessage string
	// afterLeaving is the message when the person left the terminal, and
	// the Execution still runs.
	afterLeaving string
	// ended starts the message when the Execution ended while the person
	// was attached.
	ended string
	// endHint is the help line that tells how to end the take-over or the
	// dev environment.
	endHint string
}

func wordsOf(run dispatcherapi.Run) terminalWords {
	if run.Kind == dispatcherapi.RunEnvironment {
		return terminalWords{terminal: "shell", subject: "dev environment",
			notLiveMessage: fmt.Sprintf("the dev environment is %s (%s)", run.State, run.Reason),
			afterLeaving:   "You left the shell. The dev environment goes on.",
			ended:          "The dev environment ended.",
			endHint:        "Run `solidtrace stop " + run.ID + "` to end it"}
	}
	return terminalWords{terminal: "terminal", subject: "Run",
		notLiveMessage: fmt.Sprintf("the Run is %s, not taken over (%s)", run.State, run.Reason),
		afterLeaving:   "You left the terminal. The take-over goes on.",
		ended:          "The take-over ended.",
		endHint:        "Run `solidtrace hand-back " + run.ID + " \"message\"` to give the Run back to the agent"}
}

// waitLine is the notice that the CLI waits until the terminal is ready.
func (w terminalWords) waitLine() string {
	return fmt.Sprintf("Waiting until the %s is ready (Ctrl-C stops the wait, not the %s).", w.terminal, w.subject)
}

// noAttachFlag declares --no-attach on flags.
func noAttachFlag(flags *flag.FlagSet) *bool {
	return flags.Bool("no-attach", false, "print the command that attaches you, and do not run it")
}

// attaches is true when the CLI runs the attach command: stdin and stdout
// are a terminal, and the person did not give --no-attach.
func attaches(env Env, noAttach bool) bool {
	return env.RunAttach != nil && !noAttach
}

// waitForTerminal waits until the Run's terminal is ready. When it cannot
// be ready, it prints why and gives false.
func waitForTerminal(ctx context.Context, env Env, client *dispatcherapi.Client, run dispatcherapi.Run,
	verb string) (dispatcherapi.Run, dispatcherapi.Execution, bool) {
	if _, state := terminalOf(run); state == terminalWaiting {
		fmt.Fprintln(env.Stdout, wordsOf(run).waitLine())
	}
	run, err := pollRun(ctx, env, client, run, func(run dispatcherapi.Run) bool {
		_, state := terminalOf(run)
		return state != terminalWaiting
	})
	words := wordsOf(run)
	if err != nil {
		if !errors.Is(err, context.Canceled) {
			fmt.Fprintf(env.Stderr, "solidtrace %s: %v\n", verb, err)
		}
		fmt.Fprintf(env.Stderr, "solidtrace %s: the wait stopped, and the %s goes on.\n%s\n", verb, words.subject, run.URL)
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
	fmt.Fprintf(env.Stderr, "solidtrace %s: the Dispatcher has no attach command for the %s, because the "+
		"agent image is older than the Dispatcher. The operator must bake the agent image again.\n",
		verb, words.terminal)
}

// attachTerminal waits until the Run's terminal is ready, and then runs
// its attach command with the person's terminal.
func attachTerminal(ctx context.Context, env Env, client *dispatcherapi.Client, run dispatcherapi.Run,
	verb string) int {
	run, e, ok := waitForTerminal(ctx, env, client, run, verb)
	if !ok {
		return 1
	}
	fmt.Fprintf(env.Stdout, "Attaching: %s\n", e.Attach)
	code, err := env.RunAttach(e.Attach)
	if err != nil {
		fmt.Fprintf(env.Stderr, "solidtrace %s: %v\n", verb, err)
		return 1
	}
	if code != 0 {
		fmt.Fprintf(env.Stderr, "The attach command ended with exit code %d.\n  %s\n", code, e.Attach)
		return code
	}
	printAfterAttach(ctx, env, client, run, e)
	return 0
}

// printAfterAttach reads the Run again, and says if the Execution goes on
// (the person left the terminal) or ended (the person exited the Agent
// session or the shell). When the read fails, it says that it goes on.
func printAfterAttach(ctx context.Context, env Env, client *dispatcherapi.Client, run dispatcherapi.Run,
	attached dispatcherapi.Execution) {
	words := wordsOf(run)
	now, err := client.Get(ctx, run.ID)
	if err == nil {
		if e, _ := terminalOf(now); e.ID != attached.ID || e.State != dispatcherapi.ExecutionRunning {
			fmt.Fprintf(env.Stdout, "\n%s Run %s is %s (%s).\n%s\n", words.ended, now.ID, now.State, now.Reason, now.URL)
			return
		}
	}
	fmt.Fprintf(env.Stdout, "\n%s\n", words.afterLeaving)
	axi.Help(env.Stdout, "Run `solidtrace attach "+run.ID+"` to attach again", words.endHint)
}

func attach(ctx context.Context, args []string, env Env) int {
	flags := flag.NewFlagSet("attach", flag.ContinueOnError)
	flags.SetOutput(env.Stderr)
	dispatcherURL := flags.String("dispatcher", "", "the Dispatcher's URL (kept for the next commands)")
	noAttach := noAttachFlag(flags)
	positional, ok := parseInterspersed(flags, args)
	if !ok {
		return 2
	}
	if len(positional) != 1 {
		fmt.Fprintln(env.Stderr, "solidtrace attach: give one RUN_ID")
		return 2
	}
	client, err := env.dispatcher(*dispatcherURL)
	if err != nil {
		fmt.Fprintf(env.Stderr, "solidtrace attach: %v\n", err)
		return 1
	}
	run, err := client.Get(ctx, positional[0])
	if err != nil {
		fmt.Fprintf(env.Stderr, "solidtrace attach: %v\n", err)
		return 1
	}
	if attaches(env, *noAttach) {
		return attachTerminal(ctx, env, client, run, "attach")
	}
	return printAttachCommand(env, run)
}

// printAttachCommand prints the attach command of the Run's terminal at
// once, with no wait.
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
			words.subject, run.ID, run.URL)
		axi.Help(env.Stdout, "Run `solidtrace attach "+run.ID+"` again when the Execution runs")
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

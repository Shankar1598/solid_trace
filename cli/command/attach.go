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
	terminal string
	goesOn   string
	notLive  string
	left     string
	end      string
}

func wordsOf(run dispatcherapi.Run) terminalWords {
	if run.Kind == dispatcherapi.RunEnvironment {
		return terminalWords{terminal: "shell", goesOn: "dev environment",
			notLive: fmt.Sprintf("the dev environment is %s (%s)", run.State, run.Reason),
			left:    "You left the shell. The dev environment goes on.",
			end:     "Run `solidtrace stop " + run.ID + "` to end it"}
	}
	return terminalWords{terminal: "terminal", goesOn: "Run",
		notLive: fmt.Sprintf("the Run is %s, not taken over (%s)", run.State, run.Reason),
		left:    "You left the terminal. The take-over goes on.",
		end:     "Run `solidtrace hand-back " + run.ID + " \"message\"` to give the Run back to the agent"}
}

// attachTerminal waits until the Run's terminal is ready, and then runs
// its attach command with the person's terminal. With printOnly, or when
// the CLI has no terminal, it prints the command and runs nothing.
func attachTerminal(ctx context.Context, env Env, client *dispatcherapi.Client, run dispatcherapi.Run,
	verb string, printOnly bool) int {
	reason := run.Reason
	run, err := pollRun(ctx, env, client, run, func(run dispatcherapi.Run) bool {
		if run.State == dispatcherapi.StateQueued && run.Reason != reason {
			reason = run.Reason
			fmt.Fprintf(env.Stdout, "The Run is queued (%s).\n", reason)
		}
		_, state := terminalOf(run)
		return state != terminalWaiting
	})
	words := wordsOf(run)
	if err != nil {
		if !errors.Is(err, context.Canceled) {
			fmt.Fprintf(env.Stderr, "solidtrace %s: %v\n", verb, err)
		}
		fmt.Fprintf(env.Stderr, "solidtrace %s: the wait stopped, and the %s goes on.\n%s\n", verb, words.goesOn, run.URL)
		return 1
	}
	e, state := terminalOf(run)
	switch state {
	case terminalNone:
		fmt.Fprintf(env.Stderr, "solidtrace %s: %s\n", verb, words.notLive)
		return 1
	case terminalNoCommand:
		fmt.Fprintf(env.Stderr, "solidtrace %s: the Dispatcher has no attach command for the %s, because the "+
			"agent image is older than the Dispatcher. The operator must bake the agent image again.\n",
			verb, words.terminal)
		return 1
	}
	if printOnly || env.RunAttach == nil {
		fmt.Fprintf(env.Stdout, "The %s is ready.\nAttach with:\n  %s\n", words.terminal, e.Attach)
		axi.Help(env.Stdout, words.end)
		return 0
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
	fmt.Fprintf(env.Stdout, "\n%s\n", words.left)
	axi.Help(env.Stdout, "Run `solidtrace attach "+run.ID+"` to attach again", words.end)
	return 0
}

func attach(ctx context.Context, args []string, env Env) int {
	flags := flag.NewFlagSet("attach", flag.ContinueOnError)
	flags.SetOutput(env.Stderr)
	dispatcherURL := flags.String("dispatcher", "", "the Dispatcher's URL (kept for the next commands)")
	noAttach := flags.Bool("no-attach", false, "print the command that attaches you, and do not run it")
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
	if _, state := terminalOf(run); state == terminalWaiting {
		words := wordsOf(run)
		fmt.Fprintf(env.Stdout, "Waiting until the %s is ready (Ctrl-C stops the wait, not the %s).\n",
			words.terminal, words.goesOn)
	}
	return attachTerminal(ctx, env, client, run, "attach", *noAttach)
}

package command

import (
	"context"
	"errors"
	"flag"
	"fmt"

	"github.com/solidtrace/cli/dispatcherapi"
	"github.com/solidtrace/cli/internal/axi"
)

type terminalState int

const (
	terminalNone terminalState = iota
	terminalWaiting
	terminalNoCommand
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
	ended          string
	endHint        string
}

func wordsOf(run dispatcherapi.Run) terminalWords {
	if run.Kind == dispatcherapi.RunEnvironment {
		return terminalWords{terminal: "shell", runNoun: "dev environment",
			notLiveMessage: fmt.Sprintf("the dev environment is %s (%s)", run.State, run.Reason),
			afterLeaving:   "You left the shell. The dev environment goes on.",
			ended:          "The dev environment ended.",
			endHint:        "Run `solidtrace stop " + run.ID + "` to end it"}
	}
	return terminalWords{terminal: "terminal", runNoun: "Run",
		notLiveMessage: fmt.Sprintf("the Run is %s, not taken over (%s)", run.State, run.Reason),
		afterLeaving:   "You left the terminal. The take-over goes on.",
		ended:          "The take-over ended.",
		endHint:        "Run `solidtrace hand-back " + run.ID + " \"message\"` to give the Run back to the agent"}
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
	fmt.Fprintf(env.Stderr, "solidtrace %s: the Dispatcher has no attach command for the %s, because the "+
		"agent image is older than the Dispatcher. The operator must bake the agent image again.\n",
		verb, words.terminal)
}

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
	case state == terminalWaiting:
		fmt.Fprintf(env.Stdout, "The %s is not ready yet.\n", words.terminal)
	default:
		fmt.Fprintf(env.Stdout, "The %s is ready.\n", words.terminal)
	}
	fmt.Fprintf(env.Stdout, "Attach with:\n  %s\n", e.Attach)
	axi.Help(env.Stdout, words.endHint)
	return 0
}

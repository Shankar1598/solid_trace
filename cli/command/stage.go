package command

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"strings"

	"github.com/solidtrace/cli/agentsocket"
	"github.com/solidtrace/cli/dispatcherapi"
)

// stage, ticket and status never stop the factory: when they cannot record
// or read, they print one note line and exit 0. Only wrong arguments exit 2.

func stage(ctx context.Context, args []string, env Env) int {
	flags := flag.NewFlagSet("stage", flag.ContinueOnError)
	flags.SetOutput(env.Stderr)
	positional, ok := parseInterspersed(flags, args)
	if !ok {
		return 2
	}
	if len(positional) != 1 {
		return wrongCall(env, "stage")
	}
	answer, err := agentsocket.Stage(ctx, env.AgentSocket, dispatcherapi.StageEvent{Stage: positional[0]})
	if err != nil {
		return note(env, "stage", "nothing recorded", "record", err)
	}
	printMove(env, "Run stage", answer)
	return 0
}

func ticket(ctx context.Context, args []string, env Env) int {
	flags := flag.NewFlagSet("ticket", flag.ContinueOnError)
	flags.SetOutput(env.Stderr)
	title := flags.String("title", "", "the ticket's title (one line)")
	var contracts, tests listFlag
	flags.Var(&contracts, "contract", "a commit of the ticket's contract tests (repeat the flag)")
	flags.Var(&tests, "test", "a command that runs the ticket's tests (repeat the flag)")
	positional, ok := parseInterspersed(flags, args)
	if !ok {
		return 2
	}
	if len(positional) != 2 {
		return wrongCall(env, "ticket")
	}
	event := dispatcherapi.TicketEvent{Ticket: positional[0], Event: positional[1], Title: strings.TrimSpace(*title),
		ContractCommits: contracts, TestCommands: tests}
	answer, err := agentsocket.Ticket(ctx, env.AgentSocket, event)
	if err != nil {
		return note(env, "ticket", "nothing recorded", "record", err)
	}
	printMove(env, event.Ticket, answer)
	return 0
}

func status(ctx context.Context, args []string, env Env) int {
	flags := flag.NewFlagSet("status", flag.ContinueOnError)
	flags.SetOutput(env.Stderr)
	positional, ok := parseInterspersed(flags, args)
	if !ok {
		return 2
	}
	if len(positional) != 0 {
		return wrongCall(env, "status")
	}
	stages, err := agentsocket.Status(ctx, env.AgentSocket)
	if err != nil {
		return note(env, "status", "nothing to show", "read", err)
	}
	if stages.Stage == "" && len(stages.Tickets) == 0 {
		fmt.Fprintln(env.Stdout, "This Run has no Run stage and no Build tickets.")
		return 0
	}
	fmt.Fprintf(env.Stdout, "Run stage: %s\n", stageName(stages.Stage))
	idWidth, stageWidth := 0, 0
	for _, t := range stages.Tickets {
		idWidth, stageWidth = max(idWidth, len(t.ID)), max(stageWidth, len(t.Stage))
	}
	for _, t := range stages.Tickets {
		line := fmt.Sprintf("%-*s  %-*s  %s", idWidth, t.ID, stageWidth, t.Stage, t.Title)
		if t.FailCount > 0 {
			line += fmt.Sprintf(" (fails %d)", t.FailCount)
		}
		fmt.Fprintln(env.Stdout, line)
	}
	return 0
}

// printMove prints what a stage or a ticket call did: the move of the
// stage, or the reason that the Dispatcher did not apply it.
func printMove(env Env, what string, answer dispatcherapi.StageAnswer) {
	if !answer.Applied {
		reason := answer.Change.Reason
		if reason == "" {
			reason = "the Dispatcher gave no reason"
		}
		fmt.Fprintf(env.Stdout, "not applied: %s\n", oneLine(reason))
		return
	}
	fmt.Fprintf(env.Stdout, "%s: %s -> %s\n", what, stageName(answer.Change.From), stageName(answer.Change.To))
}

func stageName(stage string) string {
	if stage == "" {
		return "none"
	}
	return stage
}

// note prints the one note line of a call that could not go through, and
// gives the exit code 0: no call of the factory's record stops the agent.
func note(env Env, verb, outcome, doing string, err error) int {
	var refused agentsocket.Error
	switch {
	case errors.Is(err, agentsocket.ErrNotInARun):
		fmt.Fprintf(env.Stderr, "solidtrace %s: not in a Run: %s\n", verb, outcome)
	case errors.As(err, &refused) && refused.Status == http.StatusNotFound:
		fmt.Fprintf(env.Stderr, "solidtrace %s: this factory does not know the call (an older wrapper or Dispatcher): %s\n",
			verb, outcome)
	default:
		fmt.Fprintf(env.Stderr, "solidtrace %s: could not %s: %s\n", verb, doing, oneLine(err.Error()))
	}
	return 0
}

// listFlag is a string flag that the command line repeats.
type listFlag []string

func (l *listFlag) String() string { return strings.Join(*l, ", ") }

func (l *listFlag) Set(v string) error {
	*l = append(*l, v)
	return nil
}

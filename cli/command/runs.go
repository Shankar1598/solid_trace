package command

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"
	"unicode"

	"github.com/solidtrace/cli/dispatcherapi"
	"github.com/solidtrace/cli/internal/axi"
)

// dispatcherFile keeps the Dispatcher URL that --dispatcher last gave.
const dispatcherFile = "dispatcher.json"

// takeOverPoll is the time between two reads of a Run that an
// interactive start waits on.
const takeOverPoll = time.Second

// noAnswerReads is how many reads, one after the other, can get no
// answer before a wait on a Run stops: the wait of the interactive start,
// and 'solidtrace wait'.
const noAnswerReads = 30

// start makes a queued Run with a Project and a prompt. With
// --interactive, the Run starts in the person's take-over: the command
// waits until its Execution runs, and prints the command that attaches
// the person.
func start(ctx context.Context, args []string, env Env) int {
	flags := flag.NewFlagSet("start", flag.ContinueOnError)
	flags.SetOutput(env.Stderr)
	project := flags.String("project", "", "the Project whose Factory settings the Run uses")
	branch := flags.String("branch", "", "the base branch of the Run (default: the Project's default base branch, else the repository's default branch)")
	interactive := flags.Bool("interactive", false, "start the Run in a terminal that you attach to, with no headless agent first")
	dispatcherURL := flags.String("dispatcher", "", "the Dispatcher's URL (kept for the next commands)")
	prompt, ok := parseInterspersed(flags, args)
	if !ok {
		return 2
	}
	text := strings.TrimSpace(strings.Join(prompt, " "))
	if text == "" {
		fmt.Fprintln(env.Stderr, "solidtrace start: give a prompt, and --project PROJECT outside the Project's folder")
		return 2
	}
	client, err := env.dispatcher(*dispatcherURL)
	if err != nil {
		fmt.Fprintf(env.Stderr, "solidtrace start: %v\n", err)
		return 1
	}
	if *project == "" {
		found, err := findProject(ctx, client, env.Dir)
		if err != nil {
			fmt.Fprintf(env.Stderr, "solidtrace start: %v\n", err)
			return 1
		}
		*project = found.Project
		fmt.Fprintf(env.Stdout, "Project %s, from its Factory settings for %s.\n", found.Project,
			strings.TrimSuffix(found.Repository+"/"+found.Folder, "/"))
	}
	run, err := client.Start(ctx, dispatcherapi.StartRun{Project: *project, Prompt: text, Branch: *branch,
		Interactive: *interactive})
	if err != nil {
		fmt.Fprintf(env.Stderr, "solidtrace start: %v\n", err)
		return 1
	}
	if !*interactive {
		fmt.Fprintf(env.Stdout, "Run %s is queued.\n%s\n", run.ID, run.URL)
		axi.Help(env.Stdout, waitHelp(run.ID), "Run `solidtrace runs get "+run.ID+"` to show the Run")
		return 0
	}
	fmt.Fprintf(env.Stdout, "Run %s is queued to start in a terminal.\n%s\n", run.ID, run.URL)
	fmt.Fprintln(env.Stdout, "Waiting until its Execution runs (Ctrl-C stops the wait, not the Run).")
	run, err = waitUntilStarted(ctx, env, client, run)
	if err != nil {
		if !errors.Is(err, context.Canceled) {
			fmt.Fprintf(env.Stderr, "solidtrace start: %v\n", err)
		}
		fmt.Fprintf(env.Stderr, "solidtrace start: the wait stopped, and the Run goes on.\n%s\n", run.URL)
		return 1
	}
	if run.State != dispatcherapi.StateTakenOver {
		fmt.Fprintf(env.Stderr, "solidtrace start: the Run is %s, not taken over (%s)\n", run.State, run.Reason)
		return 1
	}
	printTakenOver(env.Stdout, run, "starts")
	fmt.Fprintln(env.Stdout, "The terminal is ready when the Execution's setup ends: the clone and the setup command.")
	return 0
}

// waitUntilStarted reads the queued Run every takeOverPoll until it is not
// queued, and gives it. It prints each new reason of the queued Run.
func waitUntilStarted(ctx context.Context, env Env, client *dispatcherapi.Client,
	run dispatcherapi.Run) (dispatcherapi.Run, error) {
	reason := run.Reason
	return pollRun(ctx, env, client, run, func(run dispatcherapi.Run) bool {
		if run.State == dispatcherapi.StateQueued && run.Reason != reason {
			reason = run.Reason
			fmt.Fprintf(env.Stdout, "The Run is queued (%s).\n", reason)
		}
		return run.State != dispatcherapi.StateQueued
	})
}

// pollRun reads the Run every takeOverPoll until done is true for it, and
// gives it. done gets the Run first, then each Run that a read gives. A
// read with no answer does not end the wait, up to noAnswerReads of them
// one after the other.
func pollRun(ctx context.Context, env Env, client *dispatcherapi.Client, run dispatcherapi.Run,
	done func(dispatcherapi.Run) bool) (dispatcherapi.Run, error) {
	for !done(run) {
		if err := env.Sleep(ctx, takeOverPoll); err != nil {
			return run, err
		}
		read, err := readThroughNoAnswer(ctx, env, takeOverPoll, func() (dispatcherapi.Run, error) {
			return client.Get(ctx, run.ID)
		})
		if err != nil {
			return run, err
		}
		run = read
	}
	return run, nil
}

// readThroughNoAnswer calls read, and calls it again after a pause while
// it gets no answer (noAnswer), as during a restart of the Dispatcher, up
// to noAnswerReads calls in a row.
func readThroughNoAnswer[T any](ctx context.Context, env Env, pause time.Duration, read func() (T, error)) (T, error) {
	for n := 1; ; n++ {
		v, err := read()
		if err == nil || ctx.Err() != nil || !noAnswer(err) || n == noAnswerReads {
			return v, err
		}
		if err := env.Sleep(ctx, pause); err != nil {
			return v, err
		}
	}
}

// noAnswer is true when a call got no answer from the Dispatcher, or a
// server error, as during a restart of the Dispatcher.
func noAnswer(err error) bool {
	if answer, ok := errors.AsType[*dispatcherapi.Error](err); ok {
		return answer.Status/100 == 5
	}
	_, network := errors.AsType[net.Error](err)
	return network || errors.Is(err, io.ErrUnexpectedEOF)
}

// stop stops a Run.
func stop(ctx context.Context, args []string, env Env) int {
	flags := flag.NewFlagSet("stop", flag.ContinueOnError)
	flags.SetOutput(env.Stderr)
	dispatcherURL := flags.String("dispatcher", "", "the Dispatcher's URL (kept for the next commands)")
	positional, ok := parseInterspersed(flags, args)
	if !ok {
		return 2
	}
	if len(positional) != 1 {
		fmt.Fprintln(env.Stderr, "solidtrace stop: give one RUN_ID")
		return 2
	}
	client, err := env.dispatcher(*dispatcherURL)
	if err != nil {
		fmt.Fprintf(env.Stderr, "solidtrace stop: %v\n", err)
		return 1
	}
	run, err := client.Stop(ctx, positional[0])
	if err != nil {
		fmt.Fprintf(env.Stderr, "solidtrace stop: %v\n", err)
		return 1
	}
	fmt.Fprintf(env.Stdout, "Run %s is stopped.\n%s\n", run.ID, run.URL)
	return 0
}

// switchAccount moves a Run that waits on an account limit to another
// free account.
func switchAccount(ctx context.Context, args []string, env Env) int {
	flags := flag.NewFlagSet("switch-account", flag.ContinueOnError)
	flags.SetOutput(env.Stderr)
	dispatcherURL := flags.String("dispatcher", "", "the Dispatcher's URL (kept for the next commands)")
	positional, ok := parseInterspersed(flags, args)
	if !ok {
		return 2
	}
	if len(positional) != 1 {
		fmt.Fprintln(env.Stderr, "solidtrace switch-account: give one RUN_ID")
		return 2
	}
	client, err := env.dispatcher(*dispatcherURL)
	if err != nil {
		fmt.Fprintf(env.Stderr, "solidtrace switch-account: %v\n", err)
		return 1
	}
	switched, err := client.SwitchAccount(ctx, positional[0])
	if err != nil {
		fmt.Fprintf(env.Stderr, "solidtrace switch-account: %v\n", err)
		return 1
	}
	fmt.Fprintf(env.Stdout, "Run %s is queued on the account %s (it waited for %s): a new Execution continues its "+
		"Agent session.\n%s\n", switched.RunID, switched.New, switched.Old, switched.URL)
	return 0
}

// takeOver takes over a Run. For a running Run it prints the machine and
// the command that attaches the person. A Run with no live Execution is
// queued: its Run page shows them when the take-over Execution runs.
func takeOver(ctx context.Context, args []string, env Env) int {
	flags := flag.NewFlagSet("take-over", flag.ContinueOnError)
	flags.SetOutput(env.Stderr)
	dispatcherURL := flags.String("dispatcher", "", "the Dispatcher's URL (kept for the next commands)")
	positional, ok := parseInterspersed(flags, args)
	if !ok {
		return 2
	}
	if len(positional) != 1 {
		fmt.Fprintln(env.Stderr, "solidtrace take-over: give one RUN_ID")
		return 2
	}
	client, err := env.dispatcher(*dispatcherURL)
	if err != nil {
		fmt.Fprintf(env.Stderr, "solidtrace take-over: %v\n", err)
		return 1
	}
	run, err := client.TakeOver(ctx, positional[0])
	if err != nil {
		fmt.Fprintf(env.Stderr, "solidtrace take-over: %v\n", err)
		return 1
	}
	if run.State == dispatcherapi.StateQueued {
		fmt.Fprintf(env.Stdout, "Run %s is queued for the take-over: a new Execution continues its Agent session in a "+
			"terminal.\n", run.ID)
		fmt.Fprintf(env.Stdout, "When the take-over Execution runs, the Run page shows its machine and the command "+
			"that attaches you.\n%s\n", run.URL)
		return 0
	}
	printTakenOver(env.Stdout, run, "continues")
	fmt.Fprintf(env.Stdout, "The terminal is ready when the Run page shows the take-over Execution as running.\n%s\n", run.URL)
	return 0
}

// handBack hands a taken-over Run back to the agent, with a message or
// none.
func handBack(ctx context.Context, args []string, env Env) int {
	flags := flag.NewFlagSet("hand-back", flag.ContinueOnError)
	flags.SetOutput(env.Stderr)
	dispatcherURL := flags.String("dispatcher", "", "the Dispatcher's URL (kept for the next commands)")
	positional, ok := parseInterspersed(flags, args)
	if !ok {
		return 2
	}
	if len(positional) == 0 {
		fmt.Fprintln(env.Stderr, "solidtrace hand-back: give a RUN_ID, and a message if you have one")
		return 2
	}
	text := strings.TrimSpace(strings.Join(positional[1:], " "))
	client, err := env.dispatcher(*dispatcherURL)
	if err != nil {
		fmt.Fprintf(env.Stderr, "solidtrace hand-back: %v\n", err)
		return 1
	}
	run, err := client.HandBack(ctx, positional[0], text)
	if err != nil {
		fmt.Fprintf(env.Stderr, "solidtrace hand-back: %v\n", err)
		return 1
	}
	fmt.Fprintf(env.Stdout, "Run %s is handed back. The take-over ends, and a new Execution continues its Agent "+
		"session with the message.\n%s\n", run.ID, run.URL)
	return 0
}

// printTakenOver prints the machine of a taken-over Run's take-over
// Execution (its last Execution), where its Agent session starts or
// continues, and the command that attaches the person there.
func printTakenOver(w io.Writer, run dispatcherapi.Run, session string) {
	var e dispatcherapi.Execution
	if n := len(run.Executions); n > 0 {
		e = run.Executions[n-1]
	}
	fmt.Fprintf(w, "Run %s is taken over. Its Agent session %s in a terminal on %s.\n", run.ID, session, e.VM)
	fmt.Fprintf(w, "Attach with:\n  %s\n", e.Attach)
}

// message sends a message to a Run.
func message(ctx context.Context, args []string, env Env) int {
	flags := flag.NewFlagSet("message", flag.ContinueOnError)
	flags.SetOutput(env.Stderr)
	dispatcherURL := flags.String("dispatcher", "", "the Dispatcher's URL (kept for the next commands)")
	positional, ok := parseInterspersed(flags, args)
	if !ok {
		return 2
	}
	var text string
	if len(positional) > 1 {
		text = strings.TrimSpace(strings.Join(positional[1:], " "))
	}
	if text == "" {
		fmt.Fprintln(env.Stderr, "solidtrace message: give a RUN_ID and the message")
		return 2
	}
	client, err := env.dispatcher(*dispatcherURL)
	if err != nil {
		fmt.Fprintf(env.Stderr, "solidtrace message: %v\n", err)
		return 1
	}
	accepted, err := client.Message(ctx, positional[0], text)
	if err != nil {
		fmt.Fprintf(env.Stderr, "solidtrace message: %v\n", err)
		return 1
	}
	fmt.Fprintf(env.Stdout, "Message %s is accepted for Run %s.\n", accepted.ID, accepted.RunID)
	if accepted.Continued {
		fmt.Fprintln(env.Stdout, "The Run is queued: a new Execution continues its Agent session with the message.")
	}
	return 0
}

// interrupt interrupts the agent of a running Run, with a message or
// none.
func interrupt(ctx context.Context, args []string, env Env) int {
	flags := flag.NewFlagSet("interrupt", flag.ContinueOnError)
	flags.SetOutput(env.Stderr)
	dispatcherURL := flags.String("dispatcher", "", "the Dispatcher's URL (kept for the next commands)")
	positional, ok := parseInterspersed(flags, args)
	if !ok {
		return 2
	}
	if len(positional) == 0 {
		fmt.Fprintln(env.Stderr, "solidtrace interrupt: give a RUN_ID, and a message if you have one")
		return 2
	}
	text := strings.TrimSpace(strings.Join(positional[1:], " "))
	client, err := env.dispatcher(*dispatcherURL)
	if err != nil {
		fmt.Fprintf(env.Stderr, "solidtrace interrupt: %v\n", err)
		return 1
	}
	accepted, err := client.Interrupt(ctx, positional[0], text)
	if err != nil {
		fmt.Fprintf(env.Stderr, "solidtrace interrupt: %v\n", err)
		return 1
	}
	if accepted.MessageID != "" {
		fmt.Fprintf(env.Stdout, "Run %s is interrupted. Its agent gets message %s when its turn stops.\n",
			accepted.RunID, accepted.MessageID)
		return 0
	}
	fmt.Fprintf(env.Stdout, "Run %s is interrupted. Its Execution ends, and the Run waits on a person.\n", accepted.RunID)
	return 0
}

// waitPoll is the time between two reads of the Runs that 'solidtrace
// wait' waits on.
const waitPoll = 15 * time.Second

// runIDShape is the shape of a Run id: the Dispatcher makes 16 lower-case
// letters and digits, and the forge accepts at most 64.
var runIDShape = regexp.MustCompile(`^[a-z0-9]{1,64}$`)

// wait reads the given Runs every waitPoll, the first time at once, until
// one or more of them waits on a person, is done, failed, stopped or
// closed, and prints those Runs. It looks at the state, not at a change,
// so a Run that already waits ends the wait at the first read.
func wait(ctx context.Context, args []string, env Env) int {
	flags := flag.NewFlagSet("wait", flag.ContinueOnError)
	flags.SetOutput(env.Stderr)
	dispatcherURL := flags.String("dispatcher", "", "the Dispatcher's URL (kept for the next commands)")
	ids, ok := parseInterspersed(flags, args)
	if !ok {
		return 2
	}
	if len(ids) == 0 {
		fmt.Fprintln(env.Stderr, "solidtrace wait: give one or more RUN_IDs")
		return 2
	}
	var unique []string
	for _, id := range ids {
		if !runIDShape.MatchString(id) {
			fmt.Fprintf(env.Stderr, "solidtrace wait: %q is not a Run id: give the id that runs list shows\n", id)
			return 1
		}
		if !slices.Contains(unique, id) {
			unique = append(unique, id)
		}
	}
	client, err := env.dispatcher(*dispatcherURL)
	if err != nil {
		fmt.Fprintf(env.Stderr, "solidtrace wait: %v\n", err)
		return 1
	}
	stop := func(err error) int {
		if errors.Is(err, context.Canceled) {
			fmt.Fprintln(env.Stderr, "solidtrace wait: the wait stopped, and the Runs go on.")
		} else {
			fmt.Fprintf(env.Stderr, "solidtrace wait: %v\n", err)
		}
		return 1
	}
	for {
		read, readErr := readThroughNoAnswer(ctx, env, waitPoll, func() ([]dispatcherapi.Run, error) {
			got := make([]dispatcherapi.Run, 0, len(unique))
			for _, id := range unique {
				run, err := client.Get(ctx, id)
				if err != nil {
					return nil, err
				}
				got = append(got, run)
			}
			return got, nil
		})
		if readErr != nil {
			return stop(readErr)
		}
		ended := slices.DeleteFunc(read, func(r dispatcherapi.Run) bool { return !endsTheWait(r) })
		for i, run := range ended {
			if i > 0 {
				fmt.Fprintln(env.Stdout)
			}
			printEndedRun(env.Stdout, run)
		}
		if len(ended) > 0 {
			return 0
		}
		if sleepErr := env.Sleep(ctx, waitPoll); sleepErr != nil {
			return stop(sleepErr)
		}
	}
}

// endsTheWait is true for a Run that waits on a person, is done, failed,
// stopped or closed.
func endsTheWait(r dispatcherapi.Run) bool {
	switch r.State {
	case dispatcherapi.StateWaitingOnPerson, dispatcherapi.StateDone, dispatcherapi.StateFailed,
		dispatcherapi.StateStopped:
		return true
	}
	return r.ClosedAt != nil
}

// labelWidth is the width of the label column of printEndedRun.
const labelWidth = 10

// printEndedRun prints a Run that ended the wait. The reason, the question
// and the summary are agent text: each line after the first is indented
// under the first, so that a line of the text cannot look like a label.
func printEndedRun(out io.Writer, r dispatcherapi.Run) {
	indent := "\n" + strings.Repeat(" ", labelWidth)
	field := func(label, text string) {
		if text != "" {
			fmt.Fprintf(out, "%-*s%s\n", labelWidth, label, strings.ReplaceAll(plainText(text), "\n", indent))
		}
	}
	field("Run:", r.ID)
	field("State:", r.State)
	if r.ClosedAt != nil {
		field("Closed:", r.ClosedAt.UTC().Format(timeFormat))
	}
	field("Reason:", r.Reason)
	field("Question:", r.Question)
	field("Summary:", r.Summary)
	field("Link:", r.URL)
}

// plainText is s with each character that a terminal does not print,
// other than a new line, written as its Go escape, such as \x1b.
func plainText(s string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(s) {
		if r == '\n' || unicode.IsPrint(r) {
			b.WriteRune(r)
			continue
		}
		q := strconv.QuoteRune(r)
		b.WriteString(q[1 : len(q)-1])
	}
	return b.String()
}

// runs is 'runs list' and 'runs get <id>'.
func runs(ctx context.Context, args []string, env Env) int {
	if len(args) == 0 || (args[0] != "list" && args[0] != "get") {
		fmt.Fprintln(env.Stderr, "solidtrace runs: give list, or get RUN_ID")
		return 2
	}
	verb := args[0]
	flags := flag.NewFlagSet("runs "+verb, flag.ContinueOnError)
	flags.SetOutput(env.Stderr)
	dispatcherURL := flags.String("dispatcher", "", "the Dispatcher's URL (kept for the next commands)")
	positional, ok := parseInterspersed(flags, args[1:])
	if !ok {
		return 2
	}
	if (verb == "get") != (len(positional) == 1) || len(positional) > 1 {
		fmt.Fprintln(env.Stderr, "solidtrace runs: give list, or get RUN_ID")
		return 2
	}
	client, err := env.dispatcher(*dispatcherURL)
	if err != nil {
		fmt.Fprintf(env.Stderr, "solidtrace runs %s: %v\n", verb, err)
		return 1
	}
	if verb == "get" {
		run, err := client.Get(ctx, positional[0])
		if err != nil {
			fmt.Fprintf(env.Stderr, "solidtrace runs get: %v\n", err)
			return 1
		}
		printRun(env.Stdout, run)
		if help := runHelp(run); len(help) > 0 {
			fmt.Fprintln(env.Stdout)
			axi.Help(env.Stdout, help...)
		}
		return 0
	}
	list, err := client.List(ctx)
	if err != nil {
		fmt.Fprintf(env.Stderr, "solidtrace runs list: %v\n", err)
		return 1
	}
	if len(list) == 0 {
		fmt.Fprintln(env.Stdout, "No Runs.")
		axi.Help(env.Stdout, "Run `solidtrace start <prompt>` to start a Run")
		return 0
	}
	rows := make([][]string, len(list))
	for i, r := range list {
		rows[i] = []string{r.ID, r.State, r.Project, r.CreatedAt.UTC().Format(timeFormat), firstLine(r.Prompt, 60)}
	}
	axi.Table(env.Stdout, "runs", []string{"id", "state", "project", "started", "prompt"}, rows)
	axi.Help(env.Stdout, "Run `solidtrace runs get <id>` to show one Run, with its whole prompt")
	return 0
}

// runHelp is the next steps for a Run in its state.
func runHelp(r dispatcherapi.Run) []string {
	if r.ClosedAt != nil {
		return nil
	}
	if r.Kind == dispatcherapi.RunEnvironment {
		return environmentHelp(r)
	}
	switch r.State {
	case dispatcherapi.StateWaitingOnPerson:
		return []string{"Run `solidtrace message " + r.ID + " <answer>` to answer the Run and continue it"}
	case dispatcherapi.StateWaitingOnAccountLimit:
		return []string{"Run `solidtrace switch-account " + r.ID + "` to move the Run to a free account"}
	case dispatcherapi.StateQueued:
		return []string{waitHelp(r.ID)}
	case dispatcherapi.StateRunning:
		return []string{waitHelp(r.ID), "Run `solidtrace message " + r.ID + " <message>` to send the agent a message"}
	case dispatcherapi.StateTakenOver:
		return []string{"Run `solidtrace hand-back " + r.ID + " [<message>]` to give the Run back to the agent"}
	case dispatcherapi.StateDone, dispatcherapi.StateFailed, dispatcherapi.StateStopped:
		return []string{"Run `solidtrace message " + r.ID + " <message>` to continue the Run"}
	}
	return nil
}

// environmentHelp is the next steps for a dev environment: it takes no
// message, hand-back or take-over, and it is never continued after it
// ended.
func environmentHelp(r dispatcherapi.Run) []string {
	switch r.State {
	case dispatcherapi.StateDone, dispatcherapi.StateFailed, dispatcherapi.StateStopped:
		return []string{"Run `solidtrace env start --region <region>` to start a new dev environment"}
	}
	return []string{"Run `solidtrace env list` to get the command that attaches to its shell",
		"Run `solidtrace stop " + r.ID + "` to end the dev environment"}
}

// waitHelp is the next step that waits on the Run id.
func waitHelp(id string) string {
	return "Run `solidtrace wait " + id + "` in the background to wait until the Run needs a person or ends"
}

func printRun(out io.Writer, r dispatcherapi.Run) {
	tw := tabwriter.NewWriter(out, 0, 0, 1, ' ', 0)
	fmt.Fprintf(tw, "Run:\t%s\n", r.ID)
	fmt.Fprintf(tw, "State:\t%s\n", r.State)
	if r.Reason != "" {
		fmt.Fprintf(tw, "Reason:\t%s\n", r.Reason)
	}
	fmt.Fprintf(tw, "Project:\t%s\n", r.Project)
	if r.Title != "" {
		fmt.Fprintf(tw, "Title:\t%s\n", r.Title)
	}
	switch {
	case r.StartedBy.Kind == dispatcherapi.ActorSchedule && r.ScheduledBy != nil:
		fmt.Fprintf(tw, "Started:\t%s by the schedule %s (%s) of %s\n", r.CreatedAt.UTC().Format(timeFormat),
			r.StartedBy.Name, r.StartedBy.ID, r.ScheduledBy.Name)
	case r.StartedBy.Kind == dispatcherapi.ActorSender:
		fmt.Fprintf(tw, "Started:\t%s by the sender %s\n", r.CreatedAt.UTC().Format(timeFormat), r.StartedBy.Name)
	default:
		fmt.Fprintf(tw, "Started:\t%s by %s\n", r.CreatedAt.UTC().Format(timeFormat), r.StartedBy.Name)
	}
	fmt.Fprintf(tw, "Executions:\t%d\n", len(r.Executions))
	if r.PRURL != "" {
		fmt.Fprintf(tw, "PR:\t%s\n", r.PRURL)
	}
	if len(r.Flags) > 0 {
		fmt.Fprintf(tw, "Flags:\t%s\n", strings.Join(r.Flags, ", "))
	}
	if r.PROutcome != "" {
		fmt.Fprintf(tw, "PR outcome:\t%s\n", r.PROutcome)
	}
	if r.ClosedAt != nil {
		fmt.Fprintf(tw, "Closed:\t%s\n", r.ClosedAt.UTC().Format(timeFormat))
	}
	fmt.Fprintf(tw, "Link:\t%s\n", r.URL)
	if r.Link != "" {
		fmt.Fprintf(tw, "Trigger link:\t%s\n", r.Link)
	}
	tw.Flush()
	if len(r.Attributes) > 0 {
		fmt.Fprintln(out, "\nAttributes:")
		for _, name := range slices.Sorted(maps.Keys(r.Attributes)) {
			fmt.Fprintf(out, "  %s: %s\n", name, r.Attributes[name])
		}
	}
	fmt.Fprintf(out, "\nPrompt:\n%s\n", r.Prompt)
	if r.Question != "" {
		fmt.Fprintf(out, "\nQuestion:\n%s\n", r.Question)
	}
	if r.Summary != "" {
		fmt.Fprintf(out, "\nSummary:\n%s\n", r.Summary)
	}
}

// firstLine is the first line of s, cut to at most n characters.
func firstLine(s string, n int) string {
	line, _, more := strings.Cut(strings.TrimSpace(s), "\n")
	runes := []rune(line)
	if len(runes) > n {
		return string(runes[:n-1]) + "…"
	}
	if more {
		return line + " …"
	}
	return line
}

// parseInterspersed parses flags that come before, between or after the
// positional arguments. After "--", each argument is positional, also one
// that starts with "-".
func parseInterspersed(flags *flag.FlagSet, args []string) ([]string, bool) {
	var positional []string
	for {
		if err := flags.Parse(args); err != nil {
			return nil, false
		}
		rest := flags.Args()
		if parsed := len(args) - len(rest); parsed > 0 && args[parsed-1] == "--" {
			return append(positional, rest...), true
		}
		args = rest
		if len(args) == 0 {
			return positional, true
		}
		positional = append(positional, args[0])
		args = args[1:]
	}
}

// dispatcher is the client of the Dispatcher at given, or else at the URL
// that an earlier --dispatcher kept. A given URL is kept for later.
func (env Env) dispatcher(given string) (*dispatcherapi.Client, error) {
	var kept keptDispatcher
	if given != "" {
		u, err := url.Parse(given)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return nil, fmt.Errorf("--dispatcher must be an http:// or https:// URL, not %q", given)
		}
		kept.URL = strings.TrimRight(given, "/")
		data, _ := json.Marshal(kept)
		if err := os.MkdirAll(env.ConfigDir, 0o700); err != nil {
			return nil, err
		}
		if err := os.WriteFile(filepath.Join(env.ConfigDir, dispatcherFile), append(data, '\n'), 0o600); err != nil {
			return nil, fmt.Errorf("keep the Dispatcher URL: %w", err)
		}
	} else {
		var err error
		if kept.URL, err = keptDispatcherURL(env.ConfigDir); err != nil {
			return nil, err
		}
	}
	if _, err := env.Source().Credentials(); err != nil {
		return nil, err
	}
	return &dispatcherapi.Client{URL: kept.URL, HTTP: env.HTTP, Tokens: env.Source(), Version: env.Version}, nil
}

type keptDispatcher struct {
	URL string `json:"url"`
}

// keptDispatcherURL is the Dispatcher URL that an earlier --dispatcher kept.
func keptDispatcherURL(configDir string) (string, error) {
	path := filepath.Join(configDir, dispatcherFile)
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", errors.New("no Dispatcher URL: give --dispatcher URL one time (your operator gives the URL)")
	}
	if err != nil {
		return "", err
	}
	var kept keptDispatcher
	if err := json.Unmarshal(data, &kept); err != nil || kept.URL == "" {
		return "", fmt.Errorf("%s is not a kept Dispatcher URL: give --dispatcher URL", path)
	}
	return kept.URL, nil
}

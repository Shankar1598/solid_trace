package command

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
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

	"github.com/solidtrace/cli/agentapi"
	"github.com/solidtrace/cli/capture"
	"github.com/solidtrace/cli/credentials"
	"github.com/solidtrace/cli/dispatcherapi"
	"github.com/solidtrace/cli/internal/axi"
)

const takeOverPoll = time.Second

const noAnswerReads = 30

func start(ctx context.Context, args []string, env Env) int {
	flags := flag.NewFlagSet("start", flag.ContinueOnError)
	flags.SetOutput(env.Stderr)
	project := flags.String("project", "", "the Project whose Factory settings the Run uses")
	branch := flags.String("branch", "", "the base branch of the Run (default: the Project's default base branch, else the repository's default branch)")
	interactive := flags.Bool("interactive", false, "start the Run in a terminal that you attach to, with no headless agent first")
	model := flags.String("model", "", "the model of each Execution of the Run, such as sonnet (default: the factory file's)")
	effort := flags.String("effort", "", "the effort of each Execution of the Run, such as high (default: the factory file's)")
	noAttach := noAttachFlag(flags)
	dispatcherURL := dispatcherFlag(flags)
	prompt, ok := parseInterspersed(flags, args)
	if !ok {
		return 2
	}
	text := strings.TrimSpace(strings.Join(prompt, " "))
	if text == "" {
		fmt.Fprintln(env.Stderr, "solidtrace start: give a prompt, and --project PROJECT outside the Project's folder")
		return 2
	}
	*model, *effort = strings.TrimSpace(*model), strings.TrimSpace(*effort)
	if problem := dispatcherapi.ModelProblem(*model); *model != "" && problem != "" {
		fmt.Fprintf(env.Stderr, "solidtrace start: %s\n", problem)
		return 2
	}
	if problem := dispatcherapi.EffortProblem(*effort); *effort != "" && problem != "" {
		fmt.Fprintf(env.Stderr, "solidtrace start: %s\n", problem)
		return 2
	}
	client, err := env.dispatcher(ctx, *dispatcherURL)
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
		Interactive: *interactive, Model: *model, Effort: *effort})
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
	if attaches(env, *noAttach) {
		return attachTerminal(ctx, env, client, run, "start")
	}
	run, err = waitForStart(ctx, env, client, run, "Waiting until its Execution runs (Ctrl-C stops the wait, not the Run).",
		func(run dispatcherapi.Run) bool { return run.State != dispatcherapi.StateQueued })
	if err != nil {
		if !errors.Is(err, context.Canceled) {
			fmt.Fprintf(env.Stderr, "solidtrace start: %v\n", err)
		}
		fmt.Fprintf(env.Stderr, "solidtrace start: the wait stopped, and the Run goes on.\n%s\n", run.URL)
		return 1
	}
	if run.State != dispatcherapi.StateTakenOver {
		fmt.Fprintf(env.Stderr, "solidtrace start: %s\n", wordsOf(run).notLiveMessage)
		return 1
	}
	printTakenOver(env.Stdout, run, "starts", true)
	fmt.Fprintln(env.Stdout, "The terminal is ready when the Execution's setup ends: the clone and the setup command.")
	axi.Help(env.Stdout, "Run `solidtrace attach "+run.ID+"` in a terminal: it waits until the terminal is ready, "+
		"and attaches you")
	return 0
}

func readThroughNoAnswer[T any](ctx context.Context, env Env, pause time.Duration, failed func(read int),
	read func() (T, error)) (T, error) {
	for n := 1; ; n++ {
		v, err := read()
		if err == nil || ctx.Err() != nil || !noAnswer(err) || n == noAnswerReads {
			return v, err
		}
		if failed != nil {
			failed(n)
		}
		if err := env.Sleep(ctx, pause); err != nil {
			return v, err
		}
	}
}

func noAnswer(err error) bool {
	if search, ok := errors.AsType[*searchError](err); ok {
		return !slices.ContainsFunc(search.failures, func(f error) bool { return !noAnswer(f) })
	}
	if answer, ok := errors.AsType[*dispatcherapi.Error](err); ok {
		return answer.Status/100 == 5
	}
	_, network := errors.AsType[net.Error](err)
	return network || errors.Is(err, io.ErrUnexpectedEOF)
}

func stop(ctx context.Context, args []string, env Env) int {
	flags := flag.NewFlagSet("stop", flag.ContinueOnError)
	flags.SetOutput(env.Stderr)
	dispatcherURL := dispatcherFlag(flags)
	positional, ok := parseInterspersed(flags, args)
	if !ok {
		return 2
	}
	if len(positional) > 1 {
		fmt.Fprintln(env.Stderr, "solidtrace stop: give one RUN_ID")
		return 2
	}
	client, setupErr := env.dispatcher(ctx, *dispatcherURL)
	if env.setupStops(setupErr, *dispatcherURL, positional) {
		fmt.Fprintf(env.Stderr, "solidtrace stop: %v\n", setupErr)
		return 1
	}
	id, picked, code := runIDOf(ctx, env, client, positional, stopPick)
	if !picked {
		return code
	}
	run, _, err := onRun(ctx, env, client, setupErr, *dispatcherURL, id,
		func(c *dispatcherapi.Client) (dispatcherapi.Run, error) { return c.Stop(ctx, id) })
	if err != nil {
		fmt.Fprintf(env.Stderr, "solidtrace stop: %v\n", err)
		return 1
	}
	fmt.Fprintf(env.Stdout, "Run %s is stopped.\n%s\n", run.ID, run.URL)
	return 0
}

func switchAccount(ctx context.Context, args []string, env Env) int {
	flags := flag.NewFlagSet("switch-account", flag.ContinueOnError)
	flags.SetOutput(env.Stderr)
	dispatcherURL := dispatcherFlag(flags)
	positional, ok := parseInterspersed(flags, args)
	if !ok {
		return 2
	}
	if len(positional) > 1 {
		fmt.Fprintln(env.Stderr, "solidtrace switch-account: give one RUN_ID")
		return 2
	}
	client, setupErr := env.dispatcher(ctx, *dispatcherURL)
	if env.setupStops(setupErr, *dispatcherURL, positional) {
		fmt.Fprintf(env.Stderr, "solidtrace switch-account: %v\n", setupErr)
		return 1
	}
	id, picked, code := runIDOf(ctx, env, client, positional, switchAccountPick)
	if !picked {
		return code
	}
	switched, _, err := onRun(ctx, env, client, setupErr, *dispatcherURL, id,
		func(c *dispatcherapi.Client) (dispatcherapi.AccountSwitched, error) { return c.SwitchAccount(ctx, id) })
	if err != nil {
		fmt.Fprintf(env.Stderr, "solidtrace switch-account: %v\n", err)
		return 1
	}
	fmt.Fprintf(env.Stdout, "Run %s is queued on the account %s (it waited for %s): a new Execution continues its "+
		"Agent session.\n%s\n", switched.RunID, switched.New, switched.Old, switched.URL)
	return 0
}

func takeOver(ctx context.Context, args []string, env Env) int {
	flags := flag.NewFlagSet("take-over", flag.ContinueOnError)
	flags.SetOutput(env.Stderr)
	dispatcherURL := dispatcherFlag(flags)
	noAttach := noAttachFlag(flags)
	positional, ok := parseInterspersed(flags, args)
	if !ok {
		return 2
	}
	if len(positional) > 1 {
		fmt.Fprintln(env.Stderr, "solidtrace take-over: give one RUN_ID")
		return 2
	}
	client, setupErr := env.dispatcher(ctx, *dispatcherURL)
	if env.setupStops(setupErr, *dispatcherURL, positional) {
		fmt.Fprintf(env.Stderr, "solidtrace take-over: %v\n", setupErr)
		return 1
	}
	id, picked, code := runIDOf(ctx, env, client, positional, takeOverPick)
	if !picked {
		return code
	}
	run, client, err := onRun(ctx, env, client, setupErr, *dispatcherURL, id,
		func(c *dispatcherapi.Client) (dispatcherapi.Run, error) { return c.TakeOver(ctx, id) })
	if err != nil {
		fmt.Fprintf(env.Stderr, "solidtrace take-over: %v\n", err)
		return 1
	}
	attached := attaches(env, *noAttach)
	if run.State == dispatcherapi.StateQueued {
		fmt.Fprintf(env.Stdout, "Run %s is queued for the take-over: a new Execution continues its Agent session in a "+
			"terminal.\n", run.ID)
	} else {
		printTakenOver(env.Stdout, run, "continues", !attached)
	}
	if attached {
		return attachTerminal(ctx, env, client, run, "take-over")
	}
	fmt.Fprintln(env.Stdout, run.URL)
	axi.Help(env.Stdout, "Run `solidtrace attach "+run.ID+"` in a terminal: it waits until the terminal is ready, "+
		"and attaches you", wordsOf(run).endHint)
	return 0
}

func handBack(ctx context.Context, args []string, env Env) int {
	flags := flag.NewFlagSet("hand-back", flag.ContinueOnError)
	flags.SetOutput(env.Stderr)
	dispatcherURL := dispatcherFlag(flags)
	positional, ok := parseInterspersed(flags, args)
	if !ok {
		return 2
	}
	client, setupErr := env.dispatcher(ctx, *dispatcherURL)
	if env.setupStops(setupErr, *dispatcherURL, positional) {
		fmt.Fprintf(env.Stderr, "solidtrace hand-back: %v\n", setupErr)
		return 1
	}
	id, picked, code := runIDOf(ctx, env, client, positional, handBackPick)
	if !picked {
		return code
	}
	var text string
	if len(positional) > 1 {
		text = strings.TrimSpace(strings.Join(positional[1:], " "))
	}
	run, _, err := onRun(ctx, env, client, setupErr, *dispatcherURL, id,
		func(c *dispatcherapi.Client) (dispatcherapi.Run, error) { return c.HandBack(ctx, id, text) })
	if err != nil {
		fmt.Fprintf(env.Stderr, "solidtrace hand-back: %v\n", err)
		return 1
	}
	fmt.Fprintf(env.Stdout, "Run %s is handed back. The take-over ends, and a new Execution continues its Agent "+
		"session with the message.\n%s\n", run.ID, run.URL)
	return 0
}

func printTakenOver(w io.Writer, run dispatcherapi.Run, session string, withAttach bool) {
	var e dispatcherapi.Execution
	if n := len(run.Executions); n > 0 {
		e = run.Executions[n-1]
	}
	fmt.Fprintf(w, "Run %s is taken over. Its Agent session %s in a terminal on %s.\n", run.ID, session, e.VM)
	switch {
	case !withAttach || e.Attach == "":
	case e.Terminal == "":
		printOlderDispatcher(w, e)
	default:
		fmt.Fprintf(w, "Attach with:\n  %s\n", e.Attach)
	}
}

func message(ctx context.Context, args []string, env Env) int {
	flags := flag.NewFlagSet("message", flag.ContinueOnError)
	flags.SetOutput(env.Stderr)
	dispatcherURL := dispatcherFlag(flags)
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
	client, setupErr := env.dispatcher(ctx, *dispatcherURL)
	if env.setupStops(setupErr, *dispatcherURL, positional) {
		fmt.Fprintf(env.Stderr, "solidtrace message: %v\n", setupErr)
		return 1
	}
	accepted, _, err := onRun(ctx, env, client, setupErr, *dispatcherURL, positional[0],
		func(c *dispatcherapi.Client) (dispatcherapi.MessageAccepted, error) {
			return c.Message(ctx, positional[0], text)
		})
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

func interrupt(ctx context.Context, args []string, env Env) int {
	flags := flag.NewFlagSet("interrupt", flag.ContinueOnError)
	flags.SetOutput(env.Stderr)
	dispatcherURL := dispatcherFlag(flags)
	positional, ok := parseInterspersed(flags, args)
	if !ok {
		return 2
	}
	client, setupErr := env.dispatcher(ctx, *dispatcherURL)
	if env.setupStops(setupErr, *dispatcherURL, positional) {
		fmt.Fprintf(env.Stderr, "solidtrace interrupt: %v\n", setupErr)
		return 1
	}
	id, picked, code := runIDOf(ctx, env, client, positional, interruptPick)
	if !picked {
		return code
	}
	var text string
	if len(positional) > 1 {
		text = strings.TrimSpace(strings.Join(positional[1:], " "))
	}
	accepted, _, err := onRun(ctx, env, client, setupErr, *dispatcherURL, id,
		func(c *dispatcherapi.Client) (dispatcherapi.InterruptAccepted, error) {
			return c.Interrupt(ctx, id, text)
		})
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

const waitPoll = 15 * time.Second

var runIDShape = regexp.MustCompile(`^[a-z0-9]{1,64}$`)

func wait(ctx context.Context, args []string, env Env) int {
	flags := flag.NewFlagSet("wait", flag.ContinueOnError)
	flags.SetOutput(env.Stderr)
	dispatcherURL := dispatcherFlag(flags)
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
	client, setupErr := env.dispatcher(ctx, *dispatcherURL)
	if env.setupStops(setupErr, *dispatcherURL, ids) {
		fmt.Fprintf(env.Stderr, "solidtrace wait: %v\n", setupErr)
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
	clients := map[string]*dispatcherapi.Client{}
	for {
		read, readErr := readThroughNoAnswer(ctx, env, waitPoll, nil, func() ([]dispatcherapi.Run, error) {
			got := make([]dispatcherapi.Run, 0, len(unique))
			for _, id := range unique {
				c, cErr := client, setupErr
				if found := clients[id]; found != nil {
					c, cErr = found, nil
				}
				run, found, err := onRun(ctx, env, c, cErr, *dispatcherURL, id,
					func(c *dispatcherapi.Client) (dispatcherapi.Run, error) { return c.Get(ctx, id) })
				if err != nil {
					return nil, err
				}
				clients[id] = found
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

func endsTheWait(r dispatcherapi.Run) bool {
	switch r.State {
	case dispatcherapi.StateWaitingOnPerson, dispatcherapi.StateDone, dispatcherapi.StateFailed,
		dispatcherapi.StateStopped:
		return true
	}
	return r.ClosedAt != nil
}

const labelWidth = 10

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

func runs(ctx context.Context, args []string, env Env) int {
	if len(args) == 0 || (args[0] != "list" && args[0] != "get") {
		fmt.Fprintln(env.Stderr, "solidtrace runs: give list, or get RUN_ID")
		return 2
	}
	verb := args[0]
	flags := flag.NewFlagSet("runs "+verb, flag.ContinueOnError)
	flags.SetOutput(env.Stderr)
	dispatcherURL := dispatcherFlag(flags)
	positional, ok := parseInterspersed(flags, args[1:])
	if !ok {
		return 2
	}
	if (verb == "get") != (len(positional) == 1) || len(positional) > 1 {
		fmt.Fprintln(env.Stderr, "solidtrace runs: give list, or get RUN_ID")
		return 2
	}
	client, setupErr := env.dispatcher(ctx, *dispatcherURL)
	if env.setupStops(setupErr, *dispatcherURL, positional) {
		fmt.Fprintf(env.Stderr, "solidtrace runs %s: %v\n", verb, setupErr)
		return 1
	}
	if verb == "get" {
		run, _, err := onRun(ctx, env, client, setupErr, *dispatcherURL, positional[0],
			func(c *dispatcherapi.Client) (dispatcherapi.Run, error) { return c.Get(ctx, positional[0]) })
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

func environmentHelp(r dispatcherapi.Run) []string {
	switch r.State {
	case dispatcherapi.StateDone, dispatcherapi.StateFailed, dispatcherapi.StateStopped:
		return []string{"Run `solidtrace env start --region <region>` to start a new dev environment"}
	}
	return []string{"Run `solidtrace env list` to get the command that attaches to its shell",
		"Run `solidtrace stop " + r.ID + "` to end the dev environment"}
}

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

// parseInterspersed parses the flags that come before, between and after
// the positional words. Once a positional word is read, an --org word is
// one more positional word: takeOrg left it in the text of the verb.
func parseInterspersed(flags *flag.FlagSet, args []string) ([]string, bool) {
	var positional []string
	for {
		if len(positional) > 0 && len(args) > 0 && isOrgFlag(args[0]) {
			positional = append(positional, args[0])
			args = args[1:]
			continue
		}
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

func dispatcherFlag(flags *flag.FlagSet) *string {
	return flags.String("dispatcher", "", "the Dispatcher's URL for this command only, in place of the Organization's Dispatcher URL")
}

// legacyDispatcherFile is where an older CLI kept the last --dispatcher URL.
const legacyDispatcherFile = "dispatcher.json"

// dispatcher gives the client of the Dispatcher at given (--dispatcher), or
// else at the Organization's Dispatcher URL, which EventStore gives.
func (env Env) dispatcher(ctx context.Context, given string) (*dispatcherapi.Client, error) {
	_ = os.Remove(filepath.Join(env.ConfigDir, legacyDispatcherFile))
	if given != "" && !httpURL(given) {
		return nil, fmt.Errorf("--dispatcher must be an http:// or https:// URL, not %q", given)
	}
	source := env.Source()
	creds, err := source.Credentials()
	if err != nil {
		return nil, err
	}
	dispatcherURL := given
	if dispatcherURL == "" {
		api := &agentapi.Client{IngestURL: creds.IngestURL, HTTP: env.HTTP, Tokens: source, Version: env.Version}
		list, err := api.CapturedRepositories(ctx)
		if err != nil {
			return nil, fmt.Errorf("get the Organization's Dispatcher URL: %w%s", err, lastDispatcherURL(env, creds))
		}
		switch org := list.Organization; {
		case org.DispatcherURL == nil:
			return nil, errors.New("the SolidTrace server is older than this CLI and does not give the " +
				"Organization's Dispatcher URL. Give --dispatcher URL on each command until the server is upgraded")
		case *org.DispatcherURL == "":
			return nil, fmt.Errorf("the Organization %s has no Dispatcher URL. An Instance admin sets it in Console, "+
				"in Settings → Instance. Until then, give --dispatcher URL on each command", org.Slug)
		case !httpURL(*org.DispatcherURL):
			return nil, fmt.Errorf("the Organization's Dispatcher URL %q is not an http:// or https:// URL. "+
				"An Instance admin changes it in Console, in Settings → Instance", *org.DispatcherURL)
		default:
			dispatcherURL = *org.DispatcherURL
		}
	}
	return &dispatcherapi.Client{URL: strings.TrimRight(dispatcherURL, "/"), HTTP: env.HTTP, Tokens: source,
		Version: env.Version}, nil
}

// onRun does do on the Run id with client, the Dispatcher client of the
// default sign-in, or else setupErr is why the CLI could not make client.
// With no --org and no --dispatcher, onRun then looks for the Run in each
// other signed-in Organization, in slug order. It reads the Run (a GET)
// from each other Dispatcher, and does do only on the first that has it, so
// that a message goes to no other Organization. It goes on past an
// Organization that it cannot ask, and gives the client of the Dispatcher
// that has the Run.
func onRun[T any](ctx context.Context, env Env, client *dispatcherapi.Client, setupErr error, given, id string,
	do func(*dispatcherapi.Client) (T, error)) (T, *dispatcherapi.Client, error) {
	var v T
	err := setupErr
	if err == nil {
		if v, err = do(client); !noRun(err) {
			return v, client, err
		}
	}
	if !env.searches(given) {
		return v, client, err
	}
	file, readErr := env.store().Read()
	if readErr != nil {
		return v, nil, readErr
	}
	first := defaultName(env, file)
	var asked []string
	var failed []error
	if setupErr == nil {
		asked = append(asked, first)
	} else {
		failed = append(failed, fmt.Errorf("It could not ask %s: %w", first, setupErr))
	}
	for _, slug := range file.Others() {
		if slug == first {
			continue
		}
		other := env
		other.Org = slug
		c, err := other.dispatcher(ctx, "")
		if err == nil {
			if _, err = c.Get(ctx, id); err == nil {
				if v, err = do(c); err != nil {
					err = fmt.Errorf("the Organization %s has Run %s: %w", slug, id, err)
				}
				return v, c, err
			}
			if noRun(err) {
				asked = append(asked, slug)
				continue
			}
		}
		failed = append(failed, fmt.Errorf("It could not ask %s: %w", slug, err))
	}
	if len(failed) == 0 {
		return v, nil, fmt.Errorf("Run %s is not in an Organization that this machine is signed in to. The CLI asked "+
			"these Organizations: %s. Run 'solidtrace login <Console URL>' to sign in to one more Organization",
			id, strings.Join(asked, ", "))
	}
	text := []string{"the CLI did not find Run " + id}
	if len(asked) > 0 {
		text = append(text, "It asked these Organizations: "+strings.Join(asked, ", "))
	}
	for _, f := range failed {
		text = append(text, f.Error())
	}
	text = append(text, "Give --org SLUG to ask the Dispatcher of one Organization only, or "+
		"run 'solidtrace login <Console URL>' to sign in to one more Organization")
	return v, nil, &searchError{text: strings.Join(text, ". "), failures: failed}
}

// searchError is the error of onRun when it did not find the Run and could
// not ask one or more Organizations. wait reads it again when each failure
// is one of no answer.
type searchError struct {
	text     string
	failures []error
}

func (e *searchError) Error() string { return e.text }

// searches tells if a verb on one Run looks for the Run in each signed-in
// Organization: it does with no --org and no --dispatcher.
func (env Env) searches(given string) bool {
	return given == "" && env.Org == ""
}

// setupStops tells if err, the failure to make the default sign-in's
// Dispatcher client, stops a verb on the Run of positional. It does not
// when onRun can look for the Run in another signed-in Organization.
func (env Env) setupStops(err error, given string, positional []string) bool {
	if err == nil {
		return false
	}
	if len(positional) == 0 || !env.searches(given) {
		return true
	}
	file, readErr := env.store().Read()
	return readErr != nil || len(file.Others()) == 0
}

// defaultName names the sign-in of the default Dispatcher client: the
// Organization of the sign-in, or of the dev environment's token.
func defaultName(env Env, file credentials.File) string {
	if c, err := env.Source().Credentials(); err == nil && c.Fixed {
		return cmp.Or(c.Organization.Slug, "this environment's token")
	}
	return cmp.Or(file.Default, "the default sign-in, which has no Organization")
}

// noRun tells if err is a Dispatcher's answer that its Organization has no
// such Run.
func noRun(err error) bool {
	answer, ok := errors.AsType[*dispatcherapi.Error](err)
	return ok && answer.Status == http.StatusNotFound && strings.HasPrefix(answer.Message, "no Run ")
}

// lastDispatcherURL names the Dispatcher URL that the capture kept, so that
// the person can give it with --dispatcher while EventStore does not answer.
// For a sign-in other than the default, it also gives --org, so that the
// token of the default sign-in does not go to that Dispatcher.
func lastDispatcherURL(env Env, creds credentials.Credentials) string {
	if creds.Organization == nil {
		return ""
	}
	list, ok := capture.ReadCachedList(env.ConfigDir, signinName(creds.InstanceURL, creds.IngestURL, creds.Organization.Slug))
	if !ok || list.DispatcherURL == "" {
		return ""
	}
	flags := "--dispatcher " + list.DispatcherURL
	if env.Org != "" {
		flags = "--org " + env.Org + " " + flags
	}
	return ". The last Dispatcher URL of the Organization was " + list.DispatcherURL + ": give " + flags +
		" to use it for one command"
}

func httpURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

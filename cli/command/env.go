package command

import (
	"context"
	"flag"
	"fmt"
	"strings"

	"github.com/solidtrace/cli/dispatcherapi"
	"github.com/solidtrace/cli/internal/axi"
)

func envCommand(ctx context.Context, args []string, env Env) int {
	if len(args) > 0 {
		switch args[0] {
		case "start":
			return envStart(ctx, args[1:], env)
		case "list":
			return envList(ctx, args[1:], env)
		}
	}
	fmt.Fprintln(env.Stderr, "solidtrace env: give start --region REGION, or list")
	return 2
}

func envStart(ctx context.Context, args []string, env Env) int {
	flags := flag.NewFlagSet("env start", flag.ContinueOnError)
	flags.SetOutput(env.Stderr)
	project := flags.String("project", "", "the Project whose repository the dev environment clones")
	region := flags.String("region", "", "the environment machine kind, or its region, such as us-east1")
	branch := flags.String("branch", "", "the branch that the dev environment's branch starts from (default: the Project's default base branch, else the repository's default branch)")
	fresh := flags.Bool("fresh", false, "start with a clean checkout: do not restore the work that your last dev "+
		"environment of the same Project and branch did not commit")
	noAttach := noAttachFlag(flags)
	dispatcherURL := flags.String("dispatcher", "", "the Dispatcher's URL (kept for the next commands)")
	positional, ok := parseInterspersed(flags, args)
	if !ok {
		return 2
	}
	if len(positional) > 0 || strings.TrimSpace(*region) == "" {
		fmt.Fprintln(env.Stderr, "solidtrace env start: give --region REGION, and --project PROJECT outside the Project's folder")
		return 2
	}
	client, err := env.dispatcher(*dispatcherURL)
	if err != nil {
		fmt.Fprintf(env.Stderr, "solidtrace env start: %v\n", err)
		return 1
	}
	if *project == "" {
		found, err := findProject(ctx, client, env.Dir)
		if err != nil {
			fmt.Fprintf(env.Stderr, "solidtrace env start: %v\n", err)
			return 1
		}
		*project = found.Project
		fmt.Fprintf(env.Stdout, "Project %s, from its Factory settings for %s.\n", found.Project,
			strings.TrimSuffix(found.Repository+"/"+found.Folder, "/"))
	}
	run, err := client.Start(ctx, dispatcherapi.StartRun{Project: *project, Branch: *branch,
		Kind: dispatcherapi.RunEnvironment, MachineKind: strings.TrimSpace(*region), Fresh: *fresh})
	if err != nil {
		fmt.Fprintf(env.Stderr, "solidtrace env start: %v\n", err)
		return 1
	}
	fmt.Fprintf(env.Stdout, "Dev environment %s is queued on %s.\n%s\n", run.ID, run.MachineKind, run.URL)
	if attaches(env, *noAttach) {
		return attachTerminal(ctx, env, client, run, "env start")
	}
	run, e, ok := waitForTerminal(ctx, env, client, run, "env start")
	if !ok {
		return 1
	}
	if e.Terminal == "" {
		printOlderDispatcher(env.Stdout, e)
		return 0
	}
	fmt.Fprintf(env.Stdout, "Dev environment %s is ready on %s.\nAttach with:\n  %s\n", run.ID, e.VM, e.Attach)
	axi.Help(env.Stdout, "Run `solidtrace stop "+run.ID+"` to end it: the work that you did not commit is saved, "+
		"and the database state is lost", "Run `solidtrace env list` to list your dev environments")
	return 0
}

func envList(ctx context.Context, args []string, env Env) int {
	flags := flag.NewFlagSet("env list", flag.ContinueOnError)
	flags.SetOutput(env.Stderr)
	dispatcherURL := flags.String("dispatcher", "", "the Dispatcher's URL (kept for the next commands)")
	positional, ok := parseInterspersed(flags, args)
	if !ok {
		return 2
	}
	if len(positional) > 0 {
		fmt.Fprintln(env.Stderr, "solidtrace env list: give no argument")
		return 2
	}
	client, err := env.dispatcher(*dispatcherURL)
	if err != nil {
		fmt.Fprintf(env.Stderr, "solidtrace env list: %v\n", err)
		return 1
	}
	list, err := client.Environments(ctx)
	if err != nil {
		fmt.Fprintf(env.Stderr, "solidtrace env list: %v\n", err)
		return 1
	}
	rows := make([][]string, len(list))
	for i, r := range list {
		ready := "no"
		if _, state := terminalOf(r); state == terminalReady {
			ready = "yes"
		}
		rows[i] = []string{r.ID, r.MachineKind, r.BaseBranch, r.State, ready}
	}
	axi.Table(env.Stdout, "environments", []string{"id", "kind", "branch", "state", "ready"}, rows)
	if len(list) == 0 {
		axi.Help(env.Stdout, "Run `solidtrace env start --region <region>` to start a dev environment", keptDisksHelp)
		return 0
	}
	axi.Help(env.Stdout, "Run `solidtrace attach <id>` to attach to a dev environment's shell",
		"Run `solidtrace stop <id>` to end a dev environment", keptDisksHelp)
	return 0
}

const keptDisksHelp = "The disk of an ended dev environment's VM is kept (7 days by default): the Run's page in " +
	"Console and the MCP tool get_run show it, and the next dev environment of the same branch mounts the newest " +
	"one at ~/previous"

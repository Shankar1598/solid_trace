package command

import (
	"context"
	"flag"
	"fmt"
	"os/exec"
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
		case "shell":
			return envShell(ctx, args[1:], env)
		case "herdr":
			return envHerdr(ctx, args[1:], env)
		}
	}
	fmt.Fprintln(env.Stderr, "solidtrace env: give start --region REGION, list, shell RUN_ID or herdr RUN_ID")
	return 2
}

func envStart(ctx context.Context, args []string, env Env) int {
	flags := flag.NewFlagSet("env start", flag.ContinueOnError)
	flags.SetOutput(env.Stderr)
	project := flags.String("project", "", "the Project whose repository the dev environment clones")
	region := flags.String("region", "", "the environment machine kind, or its region, such as us-east1")
	branch := flags.String("branch", "", "the branch that the dev environment's branch starts from (default: the Project's default base branch, else the repository's default branch)")
	fresh := flags.Bool("fresh", false, "start on a new empty data disk, with a clean checkout and no saved work "+
		"restored: your last data disk of the same Project, branch and region stays until its delete time")
	noAttach := noAttachFlag(flags)
	dispatcherURL := dispatcherFlag(flags)
	positional, ok := parseInterspersed(flags, args)
	if !ok {
		return 2
	}
	if len(positional) > 0 || strings.TrimSpace(*region) == "" {
		fmt.Fprintln(env.Stderr, "solidtrace env start: give --region REGION, and --project PROJECT outside the Project's folder")
		return 2
	}
	client, err := env.dispatcher(ctx, *dispatcherURL)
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
	run, e, ok := waitForTerminal(ctx, env, client, run, "env start")
	if !ok {
		return 1
	}
	if e.Terminal == "" {
		printOlderDispatcher(env.Stdout, e)
		return 0
	}
	startInHerdr(ctx, env, client, run.ID, e)
	if attaches(env, *noAttach) {
		return attachReady(ctx, env, client, run, e, "env start")
	}
	fmt.Fprintf(env.Stdout, "Dev environment %s is ready on %s.\nAttach with:\n  %s\n", run.ID, e.VM, e.Attach)
	axi.Help(env.Stdout, "Run `solidtrace stop "+run.ID+"` to end it: the work that you did not commit is saved, "+
		"and the checkout, the home and the Docker data stay on its data disk", "Run `solidtrace env list` to list your "+
		"dev environments")
	return 0
}

// startInHerdr does the steps of env herdr for env start, when hc is on
// PATH. The dev environment runs also when a step fails, so env start does
// not fail for it.
func startInHerdr(ctx context.Context, env Env, client *dispatcherapi.Client, runID string, e dispatcherapi.Execution) {
	m, ok := herdrMachineOf(e)
	if !ok {
		return
	}
	if !runsAttachFrom(client.URL, proxyOf(client.HTTP)) {
		printPlainHTTP(env.Stdout, "Herdr", m.commands()...)
		return
	}
	hc, err := exec.LookPath("hc")
	if err != nil {
		fmt.Fprintf(env.Stdout, "hc (Herdr) is not on PATH. When it is, run `solidtrace env herdr %s` to add the dev "+
			"environment to Herdr and start claude in it.\n", runID)
		return
	}
	if err := addToHerdr(ctx, env, client, hc, runID, m); err != nil {
		fmt.Fprintf(env.Stderr, "solidtrace env start: %v\nThe dev environment runs, but it is not in Herdr, or claude "+
			"did not start in it. Run `solidtrace env herdr %s` to try again, or run:\n", err, runID)
		printCommands(env.Stderr, m.commands())
	}
}

func envList(ctx context.Context, args []string, env Env) int {
	flags := flag.NewFlagSet("env list", flag.ContinueOnError)
	flags.SetOutput(env.Stderr)
	dispatcherURL := dispatcherFlag(flags)
	positional, ok := parseInterspersed(flags, args)
	if !ok {
		return 2
	}
	if len(positional) > 0 {
		fmt.Fprintln(env.Stderr, "solidtrace env list: give no argument")
		return 2
	}
	client, err := env.dispatcher(ctx, *dispatcherURL)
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
		disk := ""
		if r.DataDisk != nil {
			disk = r.DataDisk.Name
		}
		rows[i] = []string{r.ID, r.MachineKind, r.BaseBranch, r.State, ready, disk}
	}
	axi.Table(env.Stdout, "environments", []string{"id", "kind", "branch", "state", "ready", "data_disk"}, rows)
	if len(list) == 0 {
		axi.Help(env.Stdout, "Run `solidtrace env start --region <region>` to start a dev environment", dataDiskHelp)
		return 0
	}
	axi.Help(env.Stdout, "Run `solidtrace attach <id>` to attach to a dev environment's shell",
		"Run `solidtrace env shell <id>` to open one more shell, or `solidtrace env herdr <id>` to add it to Herdr",
		"Run `solidtrace stop <id>` to end a dev environment", dataDiskHelp)
	return 0
}

const dataDiskHelp = "The checkout, the home and the Docker data stay on the data disk after the end: the next dev " +
	"environment of the same Project, branch and region gets it. A data disk that no dev environment uses is " +
	"deleted after 30 days (by default). The Run's page in Console and the MCP tool get_run show its delete time"

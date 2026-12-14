package command

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
	"github.com/solidtrace/cli/internal/axi"
)

// env shell and env herdr run, on the person's computer, the commands that
// the Dispatcher makes from its VM-ssh setting. They have no MCP tool: an
// agent gets the same commands from get_run.

func envShell(ctx context.Context, args []string, env Env) int {
	flags := flag.NewFlagSet("env shell", flag.ContinueOnError)
	flags.SetOutput(env.Stderr)
	root := flags.Bool("root", false, "open a root shell (sudo -i): it needs the role roles/compute.osAdminLogin on the VM")
	dispatcherURL := flags.String("dispatcher", "", "the Dispatcher's URL (kept for the next commands)")
	positional, ok := parseInterspersed(flags, args)
	if !ok {
		return 2
	}
	client, run, code := readEnvironment(ctx, env, "env shell", *dispatcherURL, positional)
	if client == nil {
		return code
	}
	if env.RunAttach == nil {
		return printShellCommand(env, run, *root)
	}
	run, e, ok := waitForTerminal(ctx, env, client, run, "env shell")
	if !ok {
		return 1
	}
	name, command := shellOf(e, *root)
	if command == "" {
		printNoShellCommand(env, run, name)
		return 1
	}
	exit, ran := runFromDispatcher(env, client, "env shell", name, "Opening the "+name, command)
	if !ran || exit == 0 {
		return exit
	}
	// The exit code of a shell that opened is the code of its last
	// command, so only the person knows if sudo refused it.
	if *root {
		fmt.Fprintln(env.Stderr, "If the root shell did not open and sudo said that a password is required: a "+
			"root shell needs the role roles/compute.osAdminLogin on the dev environment's VM. Ask the operator.")
	} else {
		fmt.Fprintln(env.Stderr, "If the shell did not open and sudo said that a password is required: the agent "+
			"image is older than the Dispatcher, and the operator must bake it again.")
	}
	return exit
}

// shellOf gives the name and the command of the shell or the root shell.
func shellOf(e dispatcherapi.Execution, root bool) (name, command string) {
	if root {
		return "root shell", e.RootShell
	}
	return "shell", e.Shell
}

// printShellCommand prints the command at once, as printAttachCommand does,
// when the CLI cannot run it.
func printShellCommand(env Env, run dispatcherapi.Run, root bool) int {
	words := wordsOf(run)
	e, state := terminalOf(run)
	name, command := shellOf(e, root)
	switch {
	case state == terminalNone:
		fmt.Fprintf(env.Stderr, "solidtrace env shell: %s\n", words.notLiveMessage)
		return 1
	case state == terminalNoCommand:
		printNoCommand(env, "env shell", words)
		return 1
	case e.State != dispatcherapi.ExecutionRunning:
		again := "solidtrace env shell " + run.ID
		if root {
			again = "solidtrace env shell --root " + run.ID
		}
		fmt.Fprintf(env.Stdout, "The %s command of dev environment %s is not known yet: its Execution does not run "+
			"yet.\n%s\n", name, run.ID, run.URL)
		axi.Help(env.Stdout, "Run `"+again+"` again when the Execution runs")
		return 0
	case command == "":
		printNoShellCommand(env, run, name)
		return 1
	case state == terminalWaiting:
		fmt.Fprintln(env.Stdout, "The shell is not ready yet.")
	default:
		fmt.Fprintln(env.Stdout, "The shell is ready.")
	}
	fmt.Fprintf(env.Stdout, "Open the %s with:\n  %s\n", name, command)
	return 0
}

func printNoShellCommand(env Env, run dispatcherapi.Run, name string) {
	fmt.Fprintf(env.Stderr, "solidtrace env shell: the Dispatcher is older than this CLI and gives no %s command. "+
		"Run `solidtrace attach %s` to attach to the dev environment's shell.\n", name, run.ID)
}

func envHerdr(ctx context.Context, args []string, env Env) int {
	flags := flag.NewFlagSet("env herdr", flag.ContinueOnError)
	flags.SetOutput(env.Stderr)
	remove := flags.Bool("remove", false, "remove the dev environment's Herdr machine")
	dispatcherURL := flags.String("dispatcher", "", "the Dispatcher's URL (kept for the next commands)")
	positional, ok := parseInterspersed(flags, args)
	if !ok {
		return 2
	}
	client, run, code := readEnvironment(ctx, env, "env herdr", *dispatcherURL, positional)
	if client == nil {
		return code
	}
	name := herdrMachine(run.ID)
	hc, lookErr := exec.LookPath("hc")
	if *remove {
		if lookErr != nil {
			fmt.Fprintf(env.Stdout, "hc (Herdr) is not on PATH. Remove the machine with:\n  hc machine rm %s\n", name)
			return 0
		}
		return removeHerdrMachine(ctx, env, hc, name)
	}
	run, e, ok := waitForTerminal(ctx, env, client, run, "env herdr")
	if !ok {
		return 1
	}
	if e.HerdrVia == "" {
		fmt.Fprintln(env.Stderr, "solidtrace env herdr: the Dispatcher is older than this CLI and gives no Herdr command.")
		return 1
	}
	add := "hc machine add --name " + name + " --via " + shellQuote(e.HerdrVia)
	if !runsAttachFrom(client.URL, proxyOf(client.HTTP)) {
		printPlainHTTP(env.Stdout, "Herdr", add)
		return 0
	}
	if lookErr != nil {
		fmt.Fprintf(env.Stdout, "hc (Herdr) is not on PATH. Add the dev environment with:\n  %s\n", add)
		return 0
	}
	machines, err := herdrMachines(ctx, hc)
	if err != nil {
		fmt.Fprintf(env.Stderr, "solidtrace env herdr: %v\n", err)
		return 1
	}
	for _, m := range machines {
		id, ok := runOfHerdrMachine(m)
		if !ok || m == name {
			continue
		}
		other, err := client.Get(ctx, id)
		if err != nil || !runEnded(other.State) {
			continue
		}
		if _, err := runHC(ctx, hc, "machine", "rm", m); err != nil {
			fmt.Fprintf(env.Stderr, "solidtrace env herdr: %v\n", err)
			return 1
		}
		fmt.Fprintf(env.Stdout, "Removed the Herdr machine %s: its dev environment is %s.\n", m, other.State)
	}
	// A new VM of the same Run needs the via of its own name.
	if slices.Contains(machines, name) {
		if _, err := runHC(ctx, hc, "machine", "rm", name); err != nil {
			fmt.Fprintf(env.Stderr, "solidtrace env herdr: %v\n", err)
			return 1
		}
	}
	if _, err := runHC(ctx, hc, "machine", "add", "--name", name, "--via", e.HerdrVia); err != nil {
		fmt.Fprintf(env.Stderr, "solidtrace env herdr: %v\n  %s\n", err, add)
		return 1
	}
	fmt.Fprintf(env.Stdout, "Added the Herdr machine %s for dev environment %s on %s.\n", name, run.ID, e.VM)
	axi.Help(env.Stdout, "Run `hc machine rm "+name+"` to remove it")
	return 0
}

// herdrMachinePrefix starts the name of a dev environment's Herdr machine:
// Herdr takes 1 to 32 of a-z, 0-9, '-', '_' and '.', and a Run id is 16 of
// a-z and 2-7.
const herdrMachinePrefix = "env-"

func herdrMachine(runID string) string { return herdrMachinePrefix + runID }

// runOfHerdrMachine gives the Run id of a dev environment's Herdr machine.
func runOfHerdrMachine(machine string) (string, bool) {
	return strings.CutPrefix(machine, herdrMachinePrefix)
}

func runEnded(state string) bool {
	switch state {
	case dispatcherapi.StateDone, dispatcherapi.StateFailed, dispatcherapi.StateStopped:
		return true
	}
	return false
}

func removeHerdrMachine(ctx context.Context, env Env, hc, name string) int {
	machines, err := herdrMachines(ctx, hc)
	if err != nil {
		fmt.Fprintf(env.Stderr, "solidtrace env herdr: %v\n", err)
		return 1
	}
	if !slices.Contains(machines, name) {
		fmt.Fprintf(env.Stdout, "Herdr has no machine %s.\n", name)
		return 0
	}
	if _, err := runHC(ctx, hc, "machine", "rm", name); err != nil {
		fmt.Fprintf(env.Stderr, "solidtrace env herdr: %v\n", err)
		return 1
	}
	fmt.Fprintf(env.Stdout, "Removed the Herdr machine %s.\n", name)
	return 0
}

func herdrMachines(ctx context.Context, hc string) ([]string, error) {
	out, err := runHC(ctx, hc, "machine", "ls", "--json")
	if err != nil {
		return nil, err
	}
	var list struct {
		Machines []struct {
			Name string `json:"name"`
		} `json:"machines"`
	}
	if err := json.Unmarshal(out, &list); err != nil {
		return nil, fmt.Errorf("hc machine ls --json gave no list of machines: %w", err)
	}
	names := make([]string, len(list.Machines))
	for i, m := range list.Machines {
		names[i] = m.Name
	}
	return names, nil
}

// hcTimeout bounds each hc call. hc machine add reaches the VM: over IAP,
// the first gcloud compute ssh of a person can also push a new key to OS
// Login.
const hcTimeout = 2 * time.Minute

// runHC runs hc with no input, so that it asks nothing, for at most
// hcTimeout.
func runHC(ctx context.Context, hc string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, hcTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, hc, args...)
	// A process that hc starts can keep its output open after hc ends.
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	call := "hc " + strings.Join(args[:min(len(args), 2)], " ")
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return nil, fmt.Errorf("%s: no answer in %s", call, hcTimeout)
	}
	if exit, ok := errors.AsType[*exec.ExitError](err); ok {
		return nil, fmt.Errorf("%s: %v: %s", call, err, strings.TrimSpace(string(exit.Stderr)))
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", call, err)
	}
	return out, nil
}

// readEnvironment gives a nil client and the exit code when the command
// cannot go on.
func readEnvironment(ctx context.Context, env Env, verb, dispatcherURL string,
	positional []string) (*dispatcherapi.Client, dispatcherapi.Run, int) {
	if len(positional) > 1 {
		fmt.Fprintf(env.Stderr, "solidtrace %s: give one RUN_ID\n", verb)
		return nil, dispatcherapi.Run{}, 2
	}
	client, err := env.dispatcher(dispatcherURL)
	if err != nil {
		fmt.Fprintf(env.Stderr, "solidtrace %s: %v\n", verb, err)
		return nil, dispatcherapi.Run{}, 1
	}
	id, picked, code := runIDOf(ctx, env, client, positional, environmentPick(verb))
	if !picked {
		return nil, dispatcherapi.Run{}, code
	}
	run, err := client.Get(ctx, id)
	if err != nil {
		fmt.Fprintf(env.Stderr, "solidtrace %s: %v\n", verb, err)
		return nil, dispatcherapi.Run{}, 1
	}
	if run.Kind != dispatcherapi.RunEnvironment {
		fmt.Fprintf(env.Stderr, "solidtrace %s: Run %s is not a dev environment. Run `solidtrace attach %s` to "+
			"attach to a take-over.\n", verb, run.ID, run.ID)
		return nil, dispatcherapi.Run{}, 1
	}
	return client, run, 0
}

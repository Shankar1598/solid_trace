package command

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
	"github.com/solidtrace/cli/internal/axi"
)

func envShell(ctx context.Context, args []string, env Env) int {
	flags := flag.NewFlagSet("env shell", flag.ContinueOnError)
	flags.SetOutput(env.Stderr)
	root := flags.Bool("root", false, "open a root shell (sudo -i): it needs the role roles/compute.osAdminLogin on the VM")
	dispatcherURL := dispatcherFlag(flags)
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

func shellOf(e dispatcherapi.Execution, root bool) (name, command string) {
	if root {
		return "root shell", e.RootShell
	}
	return "shell", e.Shell
}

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
	remove := flags.Bool("remove", false, "remove the dev environment's Herdr machines")
	dispatcherURL := dispatcherFlag(flags)
	positional, ok := parseInterspersed(flags, args)
	if !ok {
		return 2
	}
	client, run, code := readEnvironment(ctx, env, "env herdr", *dispatcherURL, positional)
	if client == nil {
		return code
	}
	if *remove {
		return removeHerdrMachines(ctx, env, run)
	}
	run, e, ok := waitForTerminal(ctx, env, client, run, "env herdr")
	if !ok {
		return 1
	}
	m, ok := herdrMachineOf(e)
	if !ok {
		fmt.Fprintln(env.Stderr, "solidtrace env herdr: the Dispatcher is older than this CLI and gives no Herdr command.")
		return 1
	}
	if !runsAttachFrom(client.URL, proxyOf(client.HTTP)) {
		printPlainHTTP(env.Stdout, "Herdr", m.commands()...)
		return 0
	}
	hc, err := exec.LookPath("hc")
	if err != nil {
		fmt.Fprintln(env.Stdout, "hc (Herdr) is not on PATH. Add the dev environment, and start claude in it, with:")
		printCommands(env.Stdout, m.commands())
		return 0
	}
	if err := addToHerdr(ctx, env, client, hc, run.ID, m); err != nil {
		fmt.Fprintf(env.Stderr, "solidtrace env herdr: %v\nThe commands:\n", err)
		printCommands(env.Stderr, m.commands())
		return 1
	}
	axi.Help(env.Stdout, "Run `hc machine rm "+m.name+"` to remove it")
	return 0
}

// herdrMachine is a dev environment's VM as a machine of Herdr. Its name is
// the VM's name, so the cleanup reads the Run from it (runOfHerdrMachine).
type herdrMachine struct {
	name, via string
}

func herdrMachineOf(e dispatcherapi.Execution) (herdrMachine, bool) {
	if e.VM == "" || e.HerdrVia == "" {
		return herdrMachine{}, false
	}
	return herdrMachine{name: e.VM, via: withGcloudPath(e.HerdrVia)}, true
}

// withGcloudPath puts the folder of gcloud on this computer's PATH in front
// of the PATH of via. Herdr runs a via as an sh line with the PATH of its
// core, and the core that the Herdr app starts can have a PATH with no
// gcloud.
func withGcloudPath(via string) string {
	gcloud, err := exec.LookPath("gcloud")
	if err != nil {
		return via
	}
	return "PATH=" + shellQuote(filepath.Dir(gcloud)) + `:"$PATH" ` + via
}

// startClaude are the arguments of hc that start claude in a new terminal
// of the machine. hc starts it in the home of the run user, and bash -lic
// reads the run user's profile, which goes to the checkout and sets the
// tokens.
func (m herdrMachine) startClaude() []string {
	return []string{"run", "--on", m.name, "--name", claudeTerminal, "--bg", "bash", "-lic", "claude"}
}

// claudeTerminal is the name of the Herdr terminal that runs claude in the
// machine.
const claudeTerminal = "claude"

// claudeAddress is the address of the claude terminal of m in Herdr.
func (m herdrMachine) claudeAddress() string { return m.name + "/" + claudeTerminal }

// commands are the hc commands that add m and start claude in it, for the
// person to run.
func (m herdrMachine) commands() []string {
	return []string{"hc machine add --name " + m.name + " --via " + shellQuote(m.via),
		"hc " + strings.Join(m.startClaude(), " ")}
}

func printCommands(w io.Writer, commands []string) {
	for _, c := range commands {
		fmt.Fprintf(w, "  %s\n", c)
	}
}

// addToHerdr adds m, the machine of dev environment runID, to Herdr on this
// computer, and starts claude in it. First it removes the machines that no
// dev environment needs (removable), and m itself when Herdr has it, because
// a new VM of the dev environment needs a new via. It prints a line for each
// step. When claude already runs in m, it says so: a second run gives the
// same end.
func addToHerdr(ctx context.Context, env Env, client *dispatcherapi.Client, hc, runID string, m herdrMachine) error {
	machines, err := herdrMachineNames(ctx, hc)
	if err != nil {
		return err
	}
	for _, other := range machines {
		why, ok := removable(ctx, client, runID, m.name, other)
		if !ok {
			continue
		}
		if _, err := runHC(ctx, hc, "machine", "rm", other); err != nil {
			return err
		}
		fmt.Fprintf(env.Stdout, "Removed the Herdr machine %s: %s.\n", other, why)
	}
	if slices.Contains(machines, m.name) {
		if _, err := runHC(ctx, hc, "machine", "rm", m.name); err != nil {
			return err
		}
	}
	if _, err := runHC(ctx, hc, "machine", "add", "--name", m.name, "--via", m.via); err != nil {
		return err
	}
	fmt.Fprintf(env.Stdout, "Added the Herdr machine %s for dev environment %s.\n", m.name, runID)
	_, err = runHC(ctx, hc, m.startClaude()...)
	if failed, ok := errors.AsType[*hcError](err); ok && failed.kind == "name_taken" {
		fmt.Fprintf(env.Stdout, "claude already runs in the Herdr machine %s (terminal %s).\n", m.name, m.claudeAddress())
		return nil
	}
	if err != nil {
		return err
	}
	fmt.Fprintf(env.Stdout, "Started claude in the checkout, in the Herdr machine %s (terminal %s).\n", m.name,
		m.claudeAddress())
	return nil
}

// removable tells why the Herdr machine other can go when the CLI adds the
// machine keep of dev environment runID: it is another machine of runID (a
// VM that a new VM replaced, or the name of an older CLI), or the Dispatcher
// gives its Run as ended. All other machines stay: a machine that is not a
// dev environment's, and one whose Run the CLI cannot read. A 404 does not
// mean that the Run ended: it can be a Run of another Organization, of
// another Dispatcher, or a machine that a person named env-*.
func removable(ctx context.Context, client *dispatcherapi.Client, runID, keep, other string) (string, bool) {
	id, ok := runOfHerdrMachine(other)
	switch {
	case !ok || other == keep:
		return "", false
	case id == runID:
		return "dev environment " + runID + " now has the machine " + keep, true
	}
	run, err := client.Get(ctx, id)
	if err != nil || !runEnded(run.State) {
		return "", false
	}
	return "its dev environment is " + run.State, true
}

// runOfHerdrMachine gives the Run id in the name of a dev environment's
// Herdr machine, which is the name of its VM: env-<run id> or env-<name
// part>-<run id>, with -<n> at the end for a VM that replaced a lost one.
// The name part has no -.
func runOfHerdrMachine(machine string) (string, bool) {
	rest, ok := strings.CutPrefix(machine, "env-")
	if !ok {
		return "", false
	}
	parts := strings.Split(rest, "-")
	if n := len(parts); n > 1 && parts[n-1] != "" && strings.Trim(parts[n-1], "0123456789") == "" {
		parts = parts[:n-1]
	}
	id := parts[len(parts)-1]
	return id, id != ""
}

func runEnded(state string) bool {
	switch state {
	case dispatcherapi.StateDone, dispatcherapi.StateFailed, dispatcherapi.StateStopped:
		return true
	}
	return false
}

// removeHerdrMachines removes each Herdr machine of the dev environment run.
func removeHerdrMachines(ctx context.Context, env Env, run dispatcherapi.Run) int {
	hc, err := exec.LookPath("hc")
	if err != nil {
		vm := ""
		if n := len(run.Executions); n > 0 {
			vm = run.Executions[n-1].VM
		}
		if vm == "" {
			fmt.Fprintf(env.Stdout, "Dev environment %s has no VM, so Herdr has no machine of it.\n", run.ID)
			return 0
		}
		fmt.Fprintf(env.Stdout, "hc (Herdr) is not on PATH. Remove the machine with:\n  hc machine rm %s\n", vm)
		return 0
	}
	machines, err := herdrMachineNames(ctx, hc)
	if err != nil {
		fmt.Fprintf(env.Stderr, "solidtrace env herdr: %v\n", err)
		return 1
	}
	removed := false
	for _, m := range machines {
		if id, ok := runOfHerdrMachine(m); !ok || id != run.ID {
			continue
		}
		if _, err := runHC(ctx, hc, "machine", "rm", m); err != nil {
			fmt.Fprintf(env.Stderr, "solidtrace env herdr: %v\n", err)
			return 1
		}
		fmt.Fprintf(env.Stdout, "Removed the Herdr machine %s.\n", m)
		removed = true
	}
	if !removed {
		fmt.Fprintf(env.Stdout, "Herdr has no machine of dev environment %s.\n", run.ID)
	}
	return 0
}

func herdrMachineNames(ctx context.Context, hc string) ([]string, error) {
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

func runHC(ctx context.Context, hc string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, hcTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, hc, args...)
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	words := args
	if i := slices.IndexFunc(args, func(a string) bool { return strings.HasPrefix(a, "-") }); i >= 0 {
		words = args[:i]
	}
	call := "hc " + strings.Join(words[:min(len(words), 2)], " ")
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return nil, fmt.Errorf("%s: no answer in %s", call, hcTimeout)
	}
	if exit, ok := errors.AsType[*exec.ExitError](err); ok {
		return nil, newHCError(call, exit, out)
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", call, err)
	}
	return out, nil
}

// hcError is a call of hc that exited with an error. hc gives the error as
// JSON, {"error":{"kind":...,"message":...,"hint":...}}: hc 0.1.21 on
// stderr, and the CLI also reads it on stdout.
type hcError struct {
	call string
	exit error
	kind string
	text string
}

func newHCError(call string, exit *exec.ExitError, stdout []byte) *hcError {
	e := &hcError{call: call, exit: exit, text: strings.TrimSpace(string(exit.Stderr))}
	if e.text == "" {
		e.text = strings.TrimSpace(string(stdout))
	}
	for _, out := range [][]byte{exit.Stderr, stdout} {
		var answer struct {
			Error struct{ Kind, Message, Hint string } `json:"error"`
		}
		if json.Unmarshal(out, &answer) != nil || answer.Error.Kind == "" {
			continue
		}
		e.kind, e.text = answer.Error.Kind, answer.Error.Message
		if answer.Error.Hint != "" {
			e.text += " (" + answer.Error.Hint + ")"
		}
		break
	}
	return e
}

func (e *hcError) Error() string { return fmt.Sprintf("%s: %v: %s", e.call, e.exit, e.text) }

func readEnvironment(ctx context.Context, env Env, verb, dispatcherURL string,
	positional []string) (*dispatcherapi.Client, dispatcherapi.Run, int) {
	if len(positional) > 1 {
		fmt.Fprintf(env.Stderr, "solidtrace %s: give one RUN_ID\n", verb)
		return nil, dispatcherapi.Run{}, 2
	}
	client, err := env.dispatcher(ctx, dispatcherURL)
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

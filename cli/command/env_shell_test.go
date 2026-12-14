package command_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/solidtrace/cli/dispatcherapi"
)

const (
	envShellCommand = "ssh env-vm-x1 -t sudo -n -iu agent"
	envRootCommand  = "ssh env-vm-x1 -t sudo -n -i"
	envHerdrVia     = "ssh env-vm-x1 -T sudo -n -u agent -H hc connect #"
)

func environment(ready bool) dispatcherapi.Run {
	run := shell(dispatcherapi.ExecutionRunning, ready)
	e := &run.Executions[0]
	e.VM, e.Shell, e.RootShell, e.HerdrVia = "env-vm-x1", envShellCommand, envRootCommand, envHerdrVia
	return run
}

func TestEnvShellOpensALoginShellOfTheRunUserWhenTheShellIsReady(t *testing.T) {
	f := fakeRun{reads: []dispatcherapi.Run{environment(false), environment(true)}}
	got := f.run(t, exitCode(0), "env", "shell", "r1")

	if got.code != 0 || len(got.ran) != 1 || got.ran[0] != envShellCommand || got.readsBefore[0] != 2 {
		t.Fatalf("exit %d, ran %q after %v reads; want the shell command once, after the second read\nstderr:\n%s",
			got.code, got.ran, got.readsBefore, got.stderr)
	}
	if !strings.HasSuffix(got.stdout, "Opening the shell: "+envShellCommand+"\n") {
		t.Errorf("stdout:\n%s", got.stdout)
	}
}

func TestEnvShellRootThatSudoRefusesNamesTheRole(t *testing.T) {
	got := fakeRun{reads: []dispatcherapi.Run{environment(true)}}.run(t, exitCode(1), "env", "shell", "--root", "r1")

	if got.code != 1 || len(got.ran) != 1 || got.ran[0] != envRootCommand {
		t.Fatalf("exit %d, ran %q; want exit 1 and the root command", got.code, got.ran)
	}
	if !strings.Contains(got.stderr, "roles/compute.osAdminLogin") || !strings.Contains(got.stderr, envRootCommand) {
		t.Errorf("stderr does not name the role and the command:\n%s", got.stderr)
	}
}

func TestEnvShellThatSudoRefusesSaysThatTheImageIsOlderIfTheShellDidNotOpen(t *testing.T) {
	got := fakeRun{reads: []dispatcherapi.Run{environment(true)}}.run(t, exitCode(1), "env", "shell", "r1")

	if got.code != 1 || len(got.ran) != 1 || got.ran[0] != envShellCommand {
		t.Fatalf("exit %d, ran %q; want exit 1 and the shell command", got.code, got.ran)
	}
	want := "The shell command ended with exit code 1.\n  " + envShellCommand + "\nIf the shell did not open and sudo " +
		"said that a password is required: the agent image is older than the Dispatcher, and the operator must bake " +
		"it again.\n"
	if got.stderr != want {
		t.Errorf("stderr:\n%s\nwant:\n%s", got.stderr, want)
	}
}

func TestEnvShellWithNoTerminalPrintsTheCommandAtOnce(t *testing.T) {
	for _, c := range []struct {
		ready bool
		want  string
	}{
		{true, "The shell is ready.\nOpen the shell with:\n  " + envShellCommand + "\n"},
		{false, "The shell is not ready yet.\nOpen the shell with:\n  " + envShellCommand + "\n"},
	} {
		got := fakeRun{reads: []dispatcherapi.Run{environment(c.ready), environment(true)}}.run(t, nil, "env", "shell", "r1")
		if got.code != 0 || got.stdout != c.want || got.reads != 1 {
			t.Errorf("ready %v: exit %d after %d reads, stdout:\n%s\nwant one read and:\n%s", c.ready, got.code,
				got.reads, got.stdout, c.want)
		}
	}

	queued := dispatcherapi.Run{State: dispatcherapi.StateQueued, Kind: dispatcherapi.RunEnvironment}
	got := fakeRun{reads: []dispatcherapi.Run{queued}}.run(t, nil, "env", "shell", "--root", "r1")
	if got.code != 0 || got.reads != 1 || !strings.HasPrefix(got.stdout, "The root shell command of dev environment r1 "+
		"is not known yet") || !strings.Contains(got.stdout, "solidtrace env shell --root r1` again") {
		t.Errorf("queued: exit %d after %d reads, stdout:\n%s", got.code, got.reads, got.stdout)
	}
}

func TestEnvShellOverPlainHTTPToAnotherNetworkPrintsTheCommandAndDoesNotRunIt(t *testing.T) {
	f := fakeRun{reads: []dispatcherapi.Run{environment(true)}, dispatcherURL: "http://203.0.113.5:7600"}
	got := f.run(t, exitCode(0), "env", "shell", "r1")

	if got.code != 0 || len(got.ran) != 0 || !strings.Contains(got.stdout, "The shell command:\n  "+envShellCommand) {
		t.Errorf("exit %d, ran %q, stdout:\n%s", got.code, got.ran, got.stdout)
	}
}

func TestEnvShellAndEnvHerdrRefuseARunThatIsNotADevEnvironment(t *testing.T) {
	for _, verb := range []string{"shell", "herdr"} {
		got := fakeRun{reads: []dispatcherapi.Run{takenOver(takeOverExecution(dispatcherapi.ExecutionRunning, true))}}.
			run(t, exitCode(0), "env", verb, "r1")
		if got.code != 1 || len(got.ran) != 0 || !strings.Contains(got.stderr, "Run r1 is not a dev environment") {
			t.Errorf("env %s: exit %d, ran %q, stderr %q", verb, got.code, got.ran, got.stderr)
		}
	}
}

func TestEnvShellOnAnOlderDispatcherSaysSoAndRunsNothing(t *testing.T) {
	got := fakeRun{reads: []dispatcherapi.Run{shell(dispatcherapi.ExecutionRunning, true)}}.run(t, exitCode(0), "env", "shell", "r1")

	if got.code != 1 || len(got.ran) != 0 || !strings.Contains(got.stderr, "the Dispatcher is older than this CLI") {
		t.Errorf("exit %d, ran %q, stderr %q", got.code, got.ran, got.stderr)
	}
}

// fakeHC puts a fake hc on PATH, with a throwaway HOME, that lists the
// machines and logs each call. It never touches the computer's own Herdr.
func fakeHC(t *testing.T, machines ...string) (log func() []string) {
	t.Helper()
	dir := t.TempDir()
	list := `{"machines":[`
	for i, m := range machines {
		if i > 0 {
			list += ","
		}
		list += `{"name":"` + m + `","target":"x","via":true}`
	}
	list += `]}`
	if err := os.WriteFile(filepath.Join(dir, "machines.json"), []byte(list), 0o600); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\nfor a in \"$@\"; do printf '%s|' \"$a\"; done >>\"$FAKE_HC_DIR/calls\"\necho >>\"$FAKE_HC_DIR/calls\"\n" +
		"[ \"$1 $2\" != \"machine ls\" ] || cat \"$FAKE_HC_DIR/machines.json\"\n"
	if err := os.WriteFile(filepath.Join(dir, "hc"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_HC_DIR", dir)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return func() []string {
		data, _ := os.ReadFile(filepath.Join(dir, "calls"))
		return strings.Fields(strings.ReplaceAll(strings.TrimSpace(string(data)), " ", "_"))
	}
}

func TestEnvHerdrAddsTheMachineAfterItRemovesTheSameNameAndTheMachinesOfEndedDevEnvironments(t *testing.T) {
	calls := fakeHC(t, "laptop", "env-r1", "env-oldrun", "env-liverun", "env-donerun", "env-failedrun", "env-unknown",
		"env-sickrun")
	// Before the shell is ready, the Execution has another via: env herdr
	// adds the machine only after it waits for the shell.
	early := environment(false)
	early.Executions[0].HerdrVia = "ssh early-vm -T sudo -n -u agent -H hc connect #"
	f := fakeRun{reads: []dispatcherapi.Run{early, environment(true)},
		others: map[string]dispatcherapi.Run{
			"oldrun":    {State: dispatcherapi.StateStopped, Kind: dispatcherapi.RunEnvironment},
			"liverun":   {State: dispatcherapi.StateTakenOver, Kind: dispatcherapi.RunEnvironment},
			"donerun":   {State: dispatcherapi.StateDone, Kind: dispatcherapi.RunEnvironment},
			"failedrun": {State: dispatcherapi.StateFailed, Kind: dispatcherapi.RunEnvironment},
		},
		unavailable: map[string]bool{"sickrun": true}}
	got := f.run(t, exitCode(0), "env", "herdr", "r1")

	via := strings.ReplaceAll(envHerdrVia, " ", "_")
	want := []string{"machine|ls|--json|", "machine|rm|env-oldrun|", "machine|rm|env-donerun|",
		"machine|rm|env-failedrun|", "machine|rm|env-r1|", "machine|add|--name|env-r1|--via|" + via + "|"}
	if got.code != 0 || strings.Join(calls(), "\n") != strings.Join(want, "\n") || got.reads != 2 {
		t.Fatalf("exit %d after %d reads of r1, hc calls:\n%s\nwant 2 reads and:\n%s\nstderr:\n%s", got.code,
			got.reads, strings.Join(calls(), "\n"), strings.Join(want, "\n"), got.stderr)
	}
	for _, line := range []string{"Removed the Herdr machine env-oldrun: its dev environment is stopped.\n",
		"Removed the Herdr machine env-donerun: its dev environment is done.\n",
		"Removed the Herdr machine env-failedrun: its dev environment is failed.\n",
		"Added the Herdr machine env-r1 for dev environment r1 on env-vm-x1.\n", "Run `hc machine rm env-r1` to remove it"} {
		if !strings.Contains(got.stdout, line) {
			t.Errorf("stdout has no %q:\n%s", line, got.stdout)
		}
	}
	if len(got.ran) != 0 {
		t.Errorf("env herdr ran the attach command %q", got.ran)
	}
}

func TestEnvHerdrWithNoHcPrintsTheAddCommand(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	got := fakeRun{reads: []dispatcherapi.Run{environment(true)}}.run(t, exitCode(0), "env", "herdr", "r1")

	want := "hc (Herdr) is not on PATH. Add the dev environment with:\n  hc machine add --name env-r1 --via '" + envHerdrVia + "'\n"
	if got.code != 0 || !strings.HasSuffix(got.stdout, want) {
		t.Errorf("exit %d, stdout:\n%s\nwant the end:\n%s\nstderr:\n%s", got.code, got.stdout, want, got.stderr)
	}
}

func TestEnvHerdrRemoveRemovesOnlyTheMachineOfTheRun(t *testing.T) {
	calls := fakeHC(t, "env-r1", "env-other")
	got := fakeRun{reads: []dispatcherapi.Run{environment(true)}}.run(t, exitCode(0), "env", "herdr", "--remove", "r1")

	want := "machine|ls|--json|\nmachine|rm|env-r1|"
	if got.code != 0 || strings.Join(calls(), "\n") != want || got.stdout != "Removed the Herdr machine env-r1.\n" {
		t.Errorf("exit %d, hc calls:\n%s\nstdout %q", got.code, strings.Join(calls(), "\n"), got.stdout)
	}

	calls = fakeHC(t)
	got = fakeRun{reads: []dispatcherapi.Run{environment(true)}}.run(t, exitCode(0), "env", "herdr", "--remove", "r1")
	if got.code != 0 || got.stdout != "Herdr has no machine env-r1.\n" || len(calls()) != 1 {
		t.Errorf("with no machine: exit %d, stdout %q, hc calls %q", got.code, got.stdout, calls())
	}
}

func TestEnvHerdrOverPlainHTTPToAnotherNetworkPrintsTheAddCommandAndRunsNoHc(t *testing.T) {
	calls := fakeHC(t, "env-r1")
	f := fakeRun{reads: []dispatcherapi.Run{environment(true)}, dispatcherURL: "http://203.0.113.5:7600"}
	got := f.run(t, exitCode(0), "env", "herdr", "r1")

	want := "The Herdr command:\n  hc machine add --name env-r1 --via '" + envHerdrVia + "'\n"
	if got.code != 0 || len(calls()) != 0 || !strings.HasSuffix(got.stdout, want) {
		t.Errorf("exit %d, hc calls %q, stdout:\n%s\nwant the end:\n%s", got.code, calls(), got.stdout, want)
	}
}

func TestEnvHerdrOnAnOlderDispatcherSaysSoAndRunsNoHc(t *testing.T) {
	calls := fakeHC(t)
	got := fakeRun{reads: []dispatcherapi.Run{shell(dispatcherapi.ExecutionRunning, true)}}.run(t, exitCode(0), "env", "herdr", "r1")

	if got.code != 1 || len(calls()) != 0 || !strings.Contains(got.stderr, "the Dispatcher is older than this CLI and gives no Herdr command") {
		t.Errorf("exit %d, hc calls %q, stderr %q", got.code, calls(), got.stderr)
	}
}

func TestEnvHerdrRemoveWithNoHcPrintsTheRemoveCommand(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	got := fakeRun{reads: []dispatcherapi.Run{environment(true)}}.run(t, exitCode(0), "env", "herdr", "--remove", "r1")

	if want := "hc (Herdr) is not on PATH. Remove the machine with:\n  hc machine rm env-r1\n"; got.code != 0 || got.stdout != want {
		t.Errorf("exit %d, stdout:\n%s\nwant:\n%s", got.code, got.stdout, want)
	}
}

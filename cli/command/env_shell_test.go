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
	e.VM, e.Shell, e.RootShell, e.HerdrVia = "env-alice-r1", envShellCommand, envRootCommand, envHerdrVia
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

// fakeHerdr is a fake hc (Herdr) that answers as hc 0.1.21 does, and logs
// each call.
type fakeHerdr struct{ dir string }

// fakeHC puts a fake hc on PATH, with these machines in Herdr. PATH has only
// its folder, so the CLI finds no gcloud and not the real hc.
func fakeHC(t *testing.T, machines ...string) fakeHerdr {
	t.Helper()
	dir := t.TempDir()
	list := make([]string, len(machines))
	for i, m := range machines {
		list[i] = `{"name":"` + m + `","target":"x","via":true}`
	}
	script := `#!/bin/sh
for a in "$@"; do printf '%s\n' "$a"; done >>"$FAKE_HC_DIR/calls"
echo >>"$FAKE_HC_DIR/calls"
call=$1
[ "$1" != machine ] || call="machine $2"
if [ -e "$FAKE_HC_DIR/fail $call" ]; then
  { IFS= read -r stream; IFS= read -r answer; } <"$FAKE_HC_DIR/fail $call"
  if [ "$stream" = stdout ]; then printf '%s\n' "$answer"; else printf '%s\n' "$answer" >&2; fi
  exit 1
fi
case $call in
"machine ls") printf '%s\n' '{"machines":[` + strings.Join(list, ",") + `]}' ;;
"machine add") printf '{"name":"%s","target":"x","via":true}\n' "$4" ;;
"machine rm") printf '{"removed":"%s"}\n' "$3" ;;
run) printf '{"address":"%s/t1","name":"claude","state":"live","turn":0}\n' "$3" ;;
*) printf '{"error":{"kind":"usage","message":"the fake hc has no %s"}}\n' "$call" >&2; exit 2 ;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "hc"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_HC_DIR", dir)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("PATH", dir)
	return fakeHerdr{dir}
}

func (h fakeHerdr) calls() []string {
	data, _ := os.ReadFile(filepath.Join(h.dir, "calls"))
	if len(data) == 0 {
		return nil
	}
	calls := strings.Split(strings.TrimSuffix(string(data), "\n\n"), "\n\n")
	for i, c := range calls {
		calls[i] = strings.ReplaceAll(c, "\n", "|")
	}
	return calls
}

func (h fakeHerdr) fails(t *testing.T, call, kind, stream string) {
	t.Helper()
	h.failsWithText(t, call, stream, `{"error":{"hint":"a hint","kind":"`+kind+`","message":"the `+kind+` message"}}`)
}

// failsWithText makes hc exit with 1 at call, with the line text on stream
// (stdout or stderr).
func (h fakeHerdr) failsWithText(t *testing.T, call, stream, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(h.dir, "fail "+call), []byte(stream+"\n"+text+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func joined(calls []string) string { return strings.Join(calls, "\n") }

func TestEnvHerdrRemovesTheMachinesThatNoDevEnvironmentNeedsAndAddsTheVMAsAMachine(t *testing.T) {
	h := fakeHC(t, "laptop", "envoy", "env-", "env-alice-r1-2", "env-alice-r1", "env-r1", "env-bob-oldrun",
		"env-liverun", "env-carol-donerun-3", "env-failedrun", "env-unknown", "env-staging", "env-sickrun")
	early := environment(false)
	early.Executions[0].HerdrVia = "ssh early-vm -T sudo -n -u agent -H hc connect #"
	ready := environment(true)
	ready.Executions[0].VM = "env-alice-r1-2"
	f := fakeRun{reads: []dispatcherapi.Run{early, ready},
		others: map[string]dispatcherapi.Run{
			"oldrun":    {State: dispatcherapi.StateStopped, Kind: dispatcherapi.RunEnvironment},
			"liverun":   {State: dispatcherapi.StateTakenOver, Kind: dispatcherapi.RunEnvironment},
			"donerun":   {State: dispatcherapi.StateDone, Kind: dispatcherapi.RunEnvironment},
			"failedrun": {State: dispatcherapi.StateFailed, Kind: dispatcherapi.RunEnvironment},
		},
		unavailable: map[string]bool{"sickrun": true}}
	got := f.run(t, exitCode(0), "env", "herdr", "r1")

	want := []string{"machine|ls|--json", "machine|rm|env-alice-r1", "machine|rm|env-r1", "machine|rm|env-bob-oldrun",
		"machine|rm|env-carol-donerun-3", "machine|rm|env-failedrun", "machine|rm|env-alice-r1-2", "machine|add|--name|env-alice-r1-2|--via|" + envHerdrVia,
		"run|--on|env-alice-r1-2|--name|claude|--no-parent|--bg|bash|-lic|claude"}
	if got.code != 0 || joined(h.calls()) != joined(want) || got.reads != 2 {
		t.Fatalf("exit %d after %d reads of r1, hc calls:\n%s\nwant 2 reads and:\n%s\nstderr:\n%s", got.code,
			got.reads, joined(h.calls()), joined(want), got.stderr)
	}
	for _, line := range []string{
		"Removed the Herdr machine env-alice-r1: dev environment r1 now has the machine env-alice-r1-2.\n",
		"Removed the Herdr machine env-r1: dev environment r1 now has the machine env-alice-r1-2.\n",
		"Removed the Herdr machine env-bob-oldrun: its dev environment is stopped.\n",
		"Removed the Herdr machine env-carol-donerun-3: its dev environment is done.\n",
		"Removed the Herdr machine env-failedrun: its dev environment is failed.\n",
		"Added the Herdr machine env-alice-r1-2 for dev environment r1.\n",
		"Started claude in the checkout, in the Herdr machine env-alice-r1-2 (terminal env-alice-r1-2/claude).\n",
		"Run `hc machine rm env-alice-r1-2` to remove it"} {
		if !strings.Contains(got.stdout, line) {
			t.Errorf("stdout has no %q:\n%s", line, got.stdout)
		}
	}
	for _, kept := range []string{"env-liverun", "env-unknown", "env-staging", "env-sickrun"} {
		if strings.Contains(got.stdout, kept) {
			t.Errorf("stdout names the machine %s, which stays:\n%s", kept, got.stdout)
		}
	}
	if len(got.ran) != 0 {
		t.Errorf("env herdr ran the attach command %q", got.ran)
	}
}

func TestEnvHerdrAddsTheMachineAlsoWhenTheCleanupCannotRemoveAMachine(t *testing.T) {
	h := fakeHC(t, "env-bob-oldrun")
	h.fails(t, "machine rm", "io", "stderr")
	f := fakeRun{reads: []dispatcherapi.Run{environment(true)},
		others: map[string]dispatcherapi.Run{"oldrun": {State: dispatcherapi.StateStopped, Kind: dispatcherapi.RunEnvironment}}}
	got := f.run(t, exitCode(0), "env", "herdr", "r1")

	want := []string{"machine|ls|--json", "machine|rm|env-bob-oldrun", "machine|add|--name|env-alice-r1|--via|" + envHerdrVia,
		"run|--on|env-alice-r1|--name|claude|--no-parent|--bg|bash|-lic|claude"}
	if got.code != 0 || joined(h.calls()) != joined(want) {
		t.Fatalf("exit %d, hc calls:\n%s\nwant:\n%s\nstderr:\n%s", got.code, joined(h.calls()), joined(want), got.stderr)
	}
	if !strings.Contains(got.stderr, "Did not remove the Herdr machine env-bob-oldrun (its dev environment is stopped): ") ||
		!strings.Contains(got.stderr, "the io message") {
		t.Errorf("stderr:\n%s", got.stderr)
	}
}

func TestEnvHerdrWithNoHcPrintsTheAddCommand(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	got := fakeRun{reads: []dispatcherapi.Run{environment(true)}}.run(t, exitCode(0), "env", "herdr", "r1")

	want := "hc (Herdr) is not on PATH. Add the dev environment, and start claude in it, with:\n" +
		"  hc machine add --name env-alice-r1 --via '" + envHerdrVia + "'\n" +
		"  hc run --on env-alice-r1 --name claude --no-parent --bg bash -lic claude\n"
	if got.code != 0 || !strings.HasSuffix(got.stdout, want) {
		t.Errorf("exit %d, stdout:\n%s\nwant the end:\n%s\nstderr:\n%s", got.code, got.stdout, want, got.stderr)
	}
}

func fakeGcloud(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "google cloud", "bin")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "gcloud"), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return dir
}

func TestEnvHerdrPutsTheFolderOfGcloudInFrontOfThePathOfTheVia(t *testing.T) {
	h := fakeHC(t)
	gcloud := fakeGcloud(t)
	got := fakeRun{reads: []dispatcherapi.Run{environment(true)}}.run(t, exitCode(0), "env", "herdr", "r1")

	via := "PATH='" + gcloud + `':"$PATH" ` + envHerdrVia
	want := []string{"machine|ls|--json", "machine|add|--name|env-alice-r1|--via|" + via,
		"run|--on|env-alice-r1|--name|claude|--no-parent|--bg|bash|-lic|claude"}
	if got.code != 0 || joined(h.calls()) != joined(want) {
		t.Errorf("exit %d, hc calls:\n%s\nwant:\n%s\nstderr:\n%s", got.code, joined(h.calls()), joined(want), got.stderr)
	}

	t.Setenv("PATH", gcloud)
	got = fakeRun{reads: []dispatcherapi.Run{environment(true)}}.run(t, exitCode(0), "env", "herdr", "r1")
	add := "  hc machine add --name env-alice-r1 --via 'PATH='\\''" + gcloud + `'\'':"$PATH" ` + envHerdrVia + "'\n"
	if got.code != 0 || !strings.Contains(got.stdout, add) {
		t.Errorf("with no hc: exit %d, stdout:\n%s\nwant the line:\n%s", got.code, got.stdout, add)
	}
}

func TestEnvHerdrSaysThatClaudeAlreadyRunsWhenHcSaysThatTheNameIsTaken(t *testing.T) {
	for _, stream := range []string{"stderr", "stdout"} {
		h := fakeHC(t, "env-alice-r1")
		h.fails(t, "run", "name_taken", stream)
		got := fakeRun{reads: []dispatcherapi.Run{environment(true)}}.run(t, exitCode(0), "env", "herdr", "r1")

		want := "Added the Herdr machine env-alice-r1 for dev environment r1.\n" +
			"claude already runs in the Herdr machine env-alice-r1 (terminal env-alice-r1/claude).\n"
		if got.code != 0 || !strings.Contains(got.stdout, want) || got.stderr != "" || len(h.calls()) != 4 {
			t.Errorf("name_taken on %s: exit %d, hc calls %q, stdout:\n%s\nwant:\n%s\nstderr:\n%s", stream, got.code,
				h.calls(), got.stdout, want, got.stderr)
		}
	}
}

func TestEnvHerdrThatHcRefusesGivesHcsErrorAndTheCommands(t *testing.T) {
	h := fakeHC(t)
	h.fails(t, "run", "machine_unknown", "stderr")
	got := fakeRun{reads: []dispatcherapi.Run{environment(true)}}.run(t, exitCode(0), "env", "herdr", "r1")

	want := "solidtrace env herdr: hc run: exit status 1: the machine_unknown message (a hint)\nThe commands:\n" +
		"  hc machine add --name env-alice-r1 --via '" + envHerdrVia + "'\n" +
		"  hc run --on env-alice-r1 --name claude --no-parent --bg bash -lic claude\n"
	if got.code != 1 || got.stderr != want {
		t.Errorf("exit %d, stderr:\n%s\nwant exit 1 and:\n%s", got.code, got.stderr, want)
	}
}

func TestEnvHerdrThatHcRefusesWithPlainTextGivesThatText(t *testing.T) {
	for _, stream := range []string{"stderr", "stdout"} {
		h := fakeHC(t)
		h.failsWithText(t, "machine add", stream, "herdr-core is not running")
		got := fakeRun{reads: []dispatcherapi.Run{environment(true)}}.run(t, exitCode(0), "env", "herdr", "r1")

		want := "solidtrace env herdr: hc machine add: exit status 1: herdr-core is not running\nThe commands:\n"
		if got.code != 1 || !strings.HasPrefix(got.stderr, want) {
			t.Errorf("text on %s: exit %d, stderr:\n%s\nwant exit 1 and the start:\n%s", stream, got.code, got.stderr, want)
		}
	}
}

func TestEnvHerdrRemoveRemovesOnlyTheMachinesOfTheRun(t *testing.T) {
	h := fakeHC(t, "env-alice-r1", "env-other", "env-r1", "laptop", "env-alice-r1-2")
	got := fakeRun{reads: []dispatcherapi.Run{environment(true)}}.run(t, exitCode(0), "env", "herdr", "--remove", "r1")

	want := []string{"machine|ls|--json", "machine|rm|env-alice-r1", "machine|rm|env-r1", "machine|rm|env-alice-r1-2"}
	if got.code != 0 || joined(h.calls()) != joined(want) || got.stdout != "Removed the Herdr machine env-alice-r1.\n"+
		"Removed the Herdr machine env-r1.\nRemoved the Herdr machine env-alice-r1-2.\n" {
		t.Errorf("exit %d, hc calls:\n%s\nwant:\n%s\nstdout %q", got.code, joined(h.calls()), joined(want), got.stdout)
	}

	h = fakeHC(t, "env-other")
	got = fakeRun{reads: []dispatcherapi.Run{environment(true)}}.run(t, exitCode(0), "env", "herdr", "--remove", "r1")
	if got.code != 0 || got.stdout != "Herdr has no machine of dev environment r1.\n" || len(h.calls()) != 1 {
		t.Errorf("with no machine of r1: exit %d, stdout %q, hc calls %q", got.code, got.stdout, h.calls())
	}
}

func TestEnvHerdrOverPlainHTTPToAnotherNetworkPrintsTheAddCommandAndRunsNoHc(t *testing.T) {
	h := fakeHC(t, "env-alice-r1")
	f := fakeRun{reads: []dispatcherapi.Run{environment(true)}, dispatcherURL: "http://203.0.113.5:7600"}
	got := f.run(t, exitCode(0), "env", "herdr", "r1")

	want := "The Herdr commands:\n  hc machine add --name env-alice-r1 --via '" + envHerdrVia + "'\n" +
		"  hc run --on env-alice-r1 --name claude --no-parent --bg bash -lic claude\n"
	if got.code != 0 || len(h.calls()) != 0 || !strings.HasSuffix(got.stdout, want) {
		t.Errorf("exit %d, hc calls %q, stdout:\n%s\nwant the end:\n%s", got.code, h.calls(), got.stdout, want)
	}
}

func TestEnvHerdrOnAnOlderDispatcherSaysSoAndRunsNoHc(t *testing.T) {
	h := fakeHC(t)
	got := fakeRun{reads: []dispatcherapi.Run{shell(dispatcherapi.ExecutionRunning, true)}}.run(t, exitCode(0), "env", "herdr", "r1")

	if got.code != 1 || len(h.calls()) != 0 || !strings.Contains(got.stderr, "the Dispatcher is older than this CLI and gives no Herdr command") {
		t.Errorf("exit %d, hc calls %q, stderr %q", got.code, h.calls(), got.stderr)
	}
}

func TestEnvHerdrRemoveWithNoHcPrintsTheRemoveCommandOfTheVM(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	got := fakeRun{reads: []dispatcherapi.Run{environment(true)}}.run(t, exitCode(0), "env", "herdr", "--remove", "r1")

	if want := "hc (Herdr) is not on PATH. Remove the machine with:\n  hc machine rm env-alice-r1\n"; got.code != 0 || got.stdout != want {
		t.Errorf("exit %d, stdout:\n%s\nwant:\n%s", got.code, got.stdout, want)
	}

	queued := dispatcherapi.Run{State: dispatcherapi.StateQueued, Kind: dispatcherapi.RunEnvironment}
	got = fakeRun{reads: []dispatcherapi.Run{queued}}.run(t, exitCode(0), "env", "herdr", "--remove", "r1")
	if want := "Dev environment r1 has no VM, so Herdr has no machine of it.\n"; got.code != 0 || got.stdout != want {
		t.Errorf("with no VM: exit %d, stdout:\n%s\nwant:\n%s", got.code, got.stdout, want)
	}
}

func startEnvironment(t *testing.T, f fakeRun, noAttach bool) attachResult {
	t.Helper()
	f.posted = dispatcherapi.Run{State: dispatcherapi.StateQueued, Kind: dispatcherapi.RunEnvironment,
		MachineKind: "env-asia-south1"}
	f.reads = []dispatcherapi.Run{environment(false), environment(true)}
	args := []string{"env", "start", "--project", "shop", "--region", "asia-south1"}
	if noAttach {
		args = append(args, "--no-attach")
	}
	return f.run(t, exitCode(0), args...)
}

func lastLine(noAttach bool) string {
	if noAttach {
		return "Dev environment r1 is ready on env-alice-r1.\n"
	}
	return "Attaching: ssh -t env-vm-x1 sudo -u agent hc attach shell\n"
}

func TestEnvStartAddsTheVMToHerdrAndStartsClaudeBeforeItAttaches(t *testing.T) {
	for _, noAttach := range []bool{false, true} {
		h := fakeHC(t, "laptop", "env-bob-oldrun")
		got := startEnvironment(t, fakeRun{others: map[string]dispatcherapi.Run{
			"oldrun": {State: dispatcherapi.StateStopped, Kind: dispatcherapi.RunEnvironment}}}, noAttach)

		want := []string{"machine|ls|--json", "machine|rm|env-bob-oldrun",
			"machine|add|--name|env-alice-r1|--via|" + envHerdrVia,
			"run|--on|env-alice-r1|--name|claude|--no-parent|--bg|bash|-lic|claude"}
		// One wait: the shell is ready at the second read, before the
		// attach, or with --no-attach at the last read.
		waited := got.reads == 2 && len(got.ran) == 0
		if !noAttach {
			waited = len(got.ran) == 1 && got.readsBefore[0] == 2
		}
		if got.code != 0 || joined(h.calls()) != joined(want) || !waited {
			t.Fatalf("--no-attach %v: exit %d after %d reads, ran %q after %v reads, hc calls:\n%s\nwant:\n%s\n"+
				"stderr:\n%s", noAttach, got.code, got.reads, got.ran, got.readsBefore, joined(h.calls()), joined(want),
				got.stderr)
		}
		steps := "Removed the Herdr machine env-bob-oldrun: its dev environment is stopped.\n" +
			"Added the Herdr machine env-alice-r1 for dev environment r1.\n" +
			"Started claude in the checkout, in the Herdr machine env-alice-r1 (terminal env-alice-r1/claude).\n" +
			lastLine(noAttach)
		if !strings.Contains(got.stdout, steps) {
			t.Errorf("--no-attach %v: stdout:\n%s\nwant the Herdr steps, then the last line:\n%s", noAttach, got.stdout, steps)
		}
	}
}

func TestEnvStartOverPlainHTTPToAnotherNetworkPrintsTheHerdrCommandsAndRunsNoHc(t *testing.T) {
	for _, noAttach := range []bool{false, true} {
		h := fakeHC(t, "env-bob-oldrun")
		got := startEnvironment(t, fakeRun{dispatcherURL: "http://203.0.113.5:7600"}, noAttach)

		want := "The Herdr commands:\n  hc machine add --name env-alice-r1 --via '" + envHerdrVia + "'\n" +
			"  hc run --on env-alice-r1 --name claude --no-parent --bg bash -lic claude\n"
		if got.code != 0 || len(h.calls()) != 0 || len(got.ran) != 0 || !strings.Contains(got.stdout, want) {
			t.Errorf("--no-attach %v: exit %d, hc calls %q, ran %q, stdout:\n%s\nwant exit 0, no hc call, and:\n%s\n"+
				"stderr:\n%s", noAttach, got.code, h.calls(), got.ran, got.stdout, want, got.stderr)
		}
	}
}

func TestEnvStartWithNoHcSaysHowToAddItToHerdrLater(t *testing.T) {
	for _, noAttach := range []bool{false, true} {
		t.Setenv("PATH", t.TempDir())
		got := startEnvironment(t, fakeRun{}, noAttach)

		want := "hc (Herdr) is not on PATH. When it is, run `solidtrace env herdr r1` to add the dev environment to " +
			"Herdr and start claude in it.\n" + lastLine(noAttach)
		if got.code != 0 || got.stderr != "" || !strings.Contains(got.stdout, want) {
			t.Errorf("--no-attach %v: exit %d, stdout:\n%s\nwant exit 0 and:\n%s\nstderr:\n%s", noAttach, got.code,
				got.stdout, want, got.stderr)
		}
	}
}

func TestEnvStartWhenHerdrFailsSaysThatTheDevEnvironmentRunsAndExitsAsWithoutHerdr(t *testing.T) {
	for _, noAttach := range []bool{false, true} {
		h := fakeHC(t)
		h.fails(t, "machine add", "already_added", "stderr")
		got := startEnvironment(t, fakeRun{}, noAttach)

		want := "solidtrace env start: hc machine add: exit status 1: the already_added message (a hint)\n" +
			"The dev environment runs, but it is not in Herdr, or claude did not start in it. Run `solidtrace env " +
			"herdr r1` to try again, or run:\n  hc machine add --name env-alice-r1 --via '" + envHerdrVia + "'\n" +
			"  hc run --on env-alice-r1 --name claude --no-parent --bg bash -lic claude\n"
		if got.code != 0 || got.stderr != want || !strings.Contains(got.stdout, lastLine(noAttach)) || len(h.calls()) != 2 {
			t.Errorf("--no-attach %v: exit %d, hc calls %q, stdout:\n%s\nstderr:\n%s\nwant exit 0, the last line, and "+
				"the stderr:\n%s", noAttach, got.code, h.calls(), got.stdout, got.stderr, want)
		}
	}
}

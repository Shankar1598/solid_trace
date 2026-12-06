package wrapper_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
	"github.com/solidtrace/factory/dispatcher"
	"github.com/solidtrace/factory/internal/factorytest"
)

// The next dev environment of the same branch gets the kept disk of the
// last one: the Dispatcher's create gives the VM that disk, the wrapper
// mounts it read only at ~/previous, and the first shell says whose files
// are there and until when. Neither dev environment names a branch: the
// create of the second VM keeps the default branch first, as the disk is
// of the same base branch.
func TestTheNextDevEnvironmentMountsTheDiskOfTheLastOne(t *testing.T) {
	creates := filepath.Join(t.TempDir(), "creates")
	env := factorytest.New(t, factorytest.Executions, func(e *factorytest.Env) {
		e.Config.MachineKinds = append(slices.Clone(factorytest.MachineKinds),
			dispatcher.MachineKind{Name: "dev-local", MemoryMB: 1024, Purpose: dispatcher.PurposeEnvironment, Max: 2})
		e.Config.EnvironmentCreate = "echo {vm} {previous_disk} >>" + creates
		e.Config.EnvironmentDelete, e.Config.EnvironmentDiskDelete = "true", "true"
	})
	env.Project("shop")
	env.Forge.Push("example/shop", "main", map[string]string{".solidtrace/factory.toml": ""}, "The factory file")
	ana := env.Member("Ana")
	ana.SetForgeToken()
	// The fake mount shows this folder at ~/previous.
	notes := filepath.Join(env.Runner.PreviousDisk(), "home", "agent", "notes.txt")
	if err := os.MkdirAll(filepath.Dir(notes), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(notes, []byte("kept\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	first, _ := startEnvironment(t, env, ana)
	stopEnvironment(t, env, ana, first)

	// The wrapper starts after the create, as on a VM.
	env.Runner.HoldMachines()
	started := make(chan factorytest.Result, 1)
	go func() {
		started <- ana.CLI("env", "start", "--dispatcher", env.URL(), "--project", "shop", "--region", "local")
	}()
	want := "env-" + first
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		b, _ := os.ReadFile(creates)
		lines := strings.Split(strings.TrimSpace(string(b)), "\n")
		if len(lines) == 2 && strings.HasSuffix(lines[1], " "+want) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the creates are %q, want a second one with the disk %s\n%s", b, want, env.Logs())
		}
	}
	env.Runner.GiveMachines()
	got := <-started
	m := readyLine.FindStringSubmatch(got.Stdout)
	if got.Code != 0 || m == nil {
		t.Fatalf("solidtrace env start: exit %d\n%s%s", got.Code, got.Stdout, got.Stderr)
	}
	terminal, err := env.Runner.TakeOver.WaitForTerminal(2, 30*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	note := "SolidTrace: the files of " + first + "'s VM (kept until "
	if _, err := env.Runner.TakeOver.WaitForScreen(terminal, note, 30*time.Second); err != nil {
		t.Errorf("the shell does not say where the files of the last VM are: %v", err)
	}
	typeLine(t, env, terminal, "cat ~/previous/home/agent/notes.txt && echo read-$((1+1))", "kept\nread-2")
	run := getRun(t, ana, m[1])
	// The secrets of each Execution are on a tmpfs mount, so that the kept
	// disk has no token.
	secrets := func(run string) string {
		return "-t tmpfs -o mode=0700,size=16m,nosuid,nodev,noexec tmpfs " +
			filepath.Join(env.Runner.ExecutionDir(getRun(t, ana, run).Executions[0].ID), "secrets")
	}
	mounts, _ := os.ReadFile(env.Runner.Mounts())
	wantMounts := strings.Join([]string{secrets(first), secrets(m[1]), "--rbind -o ro,nosuid,nodev,noexec " +
		env.Runner.PreviousDisk() + " " + filepath.Join(env.Runner.Home(run.Executions[0].ID), "previous")}, "\n")
	if strings.TrimSpace(string(mounts)) != wantMounts {
		t.Errorf("the mounts are\n%s\nwant\n%s", mounts, wantMounts)
	}
	stopEnvironment(t, env, ana, m[1])
	if run := getRun(t, ana, m[1]); run.State != dispatcherapi.StateStopped {
		t.Errorf("the second dev environment is %s", run.State)
	}
}

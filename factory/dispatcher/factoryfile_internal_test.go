package dispatcher

import (
	"os"
	"strings"
	"testing"

	"github.com/solidtrace/cli/dispatcherapi"
)

// The reference configuration's example is a valid factory file.
func TestTheExampleFactoryFileIsValid(t *testing.T) {
	body, err := os.ReadFile("../reference/factory.toml")
	if err != nil {
		t.Fatal(err)
	}
	d := &Dispatcher{config: Config{MachineKinds: []MachineKind{{Name: "standard", MemoryMB: 12288}}}}
	f, problem := d.parseFactoryFile(body)
	if problem != "" {
		t.Fatalf("the example: %s", problem)
	}
	if f.MachineKind != "standard" || f.Setup == "" || len(f.Checks) != 2 || len(f.AllowedHosts) != 2 ||
		f.Limits.IdleSeconds != 45*60 || f.Limits.TotalSeconds != 12*3600 || len(f.SaveExclude) != 2 ||
		f.Environment.Setup != "bin/dev-start" || f.Environment.Limits.IdleSeconds != 3600 ||
		f.Environment.Limits.TotalSeconds != 12*3600 {
		t.Errorf("the example gives %+v", f)
	}
}

// [environment] gives a dev environment's Execution its own setup command
// and limits, with the defaults 1 hour and 12 hours. A task Run's
// Execution keeps setup and [limits].
func TestTheEnvironmentTableGivesADevEnvironmentItsSetupAndLimits(t *testing.T) {
	d := &Dispatcher{}
	f, problem := d.parseFactoryFile([]byte("setup = \"bin/setup\"\n[limits]\nidle = \"45m\"\n" +
		"[environment]\nsetup = \" bin/dev-start \"\ntotal = \"2h\"\n"))
	if problem != "" {
		t.Fatal(problem)
	}
	setup, limits := f.executionOf(dispatcherapi.RunEnvironment)
	if setup != "bin/dev-start" || limits.IdleSeconds != 3600 || limits.TotalSeconds != 2*3600 {
		t.Errorf("a dev environment gets %q and %+v, want bin/dev-start, 1h idle and 2h total", setup, limits)
	}
	setup, limits = f.executionOf(dispatcherapi.RunTask)
	if setup != "bin/setup" || limits.IdleSeconds != 45*60 || limits.TotalSeconds != 8*3600 {
		t.Errorf("a task Run gets %q and %+v, want bin/setup, 45m idle and 8h total", setup, limits)
	}
	// With no [environment], a dev environment runs no setup command, with
	// the default limits: never the task Run's setup command.
	f, _ = d.parseFactoryFile([]byte("setup = \"bin/setup\"\n"))
	if setup, limits := f.executionOf(dispatcherapi.RunEnvironment); setup != "" || limits.IdleSeconds != 3600 ||
		limits.TotalSeconds != 12*3600 {
		t.Errorf("with no [environment], a dev environment gets %q and %+v", setup, limits)
	}
	for body, want := range map[string]string{
		"[environment]\nsetup = \"  \"\n":    "environment.setup is empty",
		"[environment]\nidle = \"30s\"\n":    "environment.idle must be a duration of 1 minute or more",
		"[environment]\ntotal = \"soon\"\n":  "environment.total must be a duration of 1 minute or more",
		"[environment]\nmachine = \"big\"\n": "unknown key environment.machine",
	} {
		if _, problem := d.parseFactoryFile([]byte(body)); !strings.Contains(problem, want) {
			t.Errorf("%q: the problem is %q, want %q", body, problem, want)
		}
	}
}

// A task Run never goes to an environment kind: a factory file that names
// one is not valid, and the reason names the agent kinds.
func TestAFactoryFileThatNamesAnEnvironmentKindIsNotValid(t *testing.T) {
	d := &Dispatcher{config: Config{MachineKinds: []MachineKind{{Name: "standard", MemoryMB: 12288},
		{Name: "dev-us-east1", MemoryMB: 30000, Purpose: PurposeEnvironment, Max: 15}}}}
	_, problem := d.parseFactoryFile([]byte(`machine_kind = "dev-us-east1"`))
	want := `machine_kind "dev-us-east1" is an environment kind, for dev environments only; ` +
		`the kinds for a task Run are standard`
	if problem != want {
		t.Errorf("the problem is %q, want %q", problem, want)
	}
	if _, problem := d.parseFactoryFile([]byte(`machine_kind = "standard"`)); problem != "" {
		t.Errorf("an agent kind: %q", problem)
	}
}

// limits.idle and limits.total take 1 minute or more, in whole seconds.
func TestTheLimitsOfAFactoryFileAreOneMinuteOrMoreInWholeSeconds(t *testing.T) {
	d := &Dispatcher{}
	for _, c := range []struct {
		value   string
		seconds int64
	}{{"1m", 60}, {"60s", 60}, {"90s", 90}, {"59s", 0}, {"90500ms", 0}, {"0s", 0}, {"-5m", 0}, {"soon", 0}} {
		for _, name := range []string{"idle", "total"} {
			f, problem := d.parseFactoryFile([]byte("[limits]\n" + name + " = \"" + c.value + "\"\n"))
			got := f.Limits.IdleSeconds
			if name == "total" {
				got = f.Limits.TotalSeconds
			}
			if c.seconds == 0 {
				if problem == "" || !strings.Contains(problem, "limits."+name) {
					t.Errorf("%s = %q: the problem is %q, want a refusal that names limits.%s", name, c.value, problem, name)
				}
				continue
			}
			if problem != "" || got != c.seconds {
				t.Errorf("%s = %q: %d seconds, problem %q, want %d seconds", name, c.value, got, problem, c.seconds)
			}
		}
	}
}

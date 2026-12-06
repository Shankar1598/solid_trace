package dispatcher_test

import (
	"strings"
	"testing"

	"github.com/solidtrace/factory/dispatcher"
)

func nomadEnv(changes map[string]string) func(string) string {
	env := map[string]string{
		dispatcher.EnvSolidTraceURL:   "https://console.example.com",
		dispatcher.EnvSolidTraceToken: "stk_x",
		dispatcher.EnvDatabase:        "/var/lib/dispatcher/d.sqlite3",
		dispatcher.EnvEncryptionKey:   "AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8=",
		dispatcher.EnvNomadAddress:    "http://127.0.0.1:4646",
		dispatcher.EnvMachineKinds:    "standard=12288, large=28672",
		dispatcher.EnvWrapperURL:      "http://10.100.0.3:7600",
		// Necessary only with an environment kind.
		dispatcher.EnvEnvironmentCreate:     "environment-vm create {vm} {kind}",
		dispatcher.EnvEnvironmentDelete:     "environment-vm delete {vm} {kind}",
		dispatcher.EnvEnvironmentDiskDelete: "environment-vm delete-disk {disk} {kind}",
	}
	for k, v := range changes {
		env[k] = v
	}
	return func(k string) string { return env[k] }
}

func TestTheMachineKindsAreNodePoolsAndTheFirstIsTheDefault(t *testing.T) {
	c, err := dispatcher.LoadConfig("", nomadEnv(nil))
	if err != nil {
		t.Fatal(err)
	}
	if k, ok := c.MachineKind(""); !ok || k != (dispatcher.MachineKind{Name: "standard", MemoryMB: 12288}) {
		t.Errorf("the default kind is %+v %v, want standard with 12288 MB", k, ok)
	}
	if k, ok := c.MachineKind("large"); !ok || k.MemoryMB != 28672 {
		t.Errorf("the kind large is %+v %v", k, ok)
	}
	if _, ok := c.MachineKind("huge"); ok {
		t.Error("a kind that the operator did not define was found")
	}
	if c.WrapperCommand != dispatcher.DefaultWrapperCommand {
		t.Errorf("the wrapper command is %q", c.WrapperCommand)
	}

	if c.TakeOverAttach != "" {
		t.Errorf("with no Take-over setting it is %q", c.TakeOverAttach)
	}
	const attach = "docker exec -i -u engineer factory-local-{vm} sudo -u {run_user} hc connect"
	if c, err := dispatcher.LoadConfig("", nomadEnv(map[string]string{dispatcher.EnvTakeOverAttach: attach})); err != nil ||
		c.TakeOverAttach != attach {
		t.Errorf("the Take-over setting is %q (%v), want %q", c.TakeOverAttach, err, attach)
	}

	c, err = dispatcher.LoadConfig("", nomadEnv(map[string]string{dispatcher.EnvDefaultMachineKind: "large"}))
	if k, _ := c.MachineKind(""); err != nil || k.Name != "large" {
		t.Errorf("with the default kind large: %+v %v", k, err)
	}
}

// An environment kind has its purpose and its maximum. With no default
// kind set, the default is the first agent kind, also when an environment
// kind comes first.
func TestAnEnvironmentKindHasItsPurposeAndMaximumAndIsNeverTheDefault(t *testing.T) {
	c, err := dispatcher.LoadConfig("", nomadEnv(map[string]string{
		dispatcher.EnvMachineKinds: "dev-us-east1=30000:environment:15, standard=12288, dev-us-west1 = 28000 : environment : 3"}))
	if err != nil {
		t.Fatal(err)
	}
	want := []dispatcher.MachineKind{
		{Name: "dev-us-east1", MemoryMB: 30000, Purpose: dispatcher.PurposeEnvironment, Max: 15},
		{Name: "standard", MemoryMB: 12288, Purpose: dispatcher.PurposeAgent},
		{Name: "dev-us-west1", MemoryMB: 28000, Purpose: dispatcher.PurposeEnvironment, Max: 3},
	}
	if len(c.MachineKinds) != len(want) {
		t.Fatalf("the kinds are %+v, want %+v", c.MachineKinds, want)
	}
	for i := range want {
		if c.MachineKinds[i] != want[i] {
			t.Errorf("kind %d is %+v, want %+v", i, c.MachineKinds[i], want[i])
		}
	}
	if k, ok := c.MachineKind(""); !ok || k.Name != "standard" {
		t.Errorf("the default kind is %+v %v, want standard, the first agent kind", k, ok)
	}
	if k, ok := c.MachineKind("dev-us-east1"); !ok || k.Purpose.String() != "environment" {
		t.Errorf("the kind dev-us-east1 is %+v %v", k, ok)
	}
}

// With an environment kind, the commands that make and delete its VMs,
// and delete their kept disks, are necessary. With none, they are not.
func TestAnEnvironmentKindNeedsTheCommandsOfItsVMs(t *testing.T) {
	kinds := "standard=12288,dev-us-east1=30000:environment:15"
	for _, missing := range []string{dispatcher.EnvEnvironmentCreate, dispatcher.EnvEnvironmentDelete,
		dispatcher.EnvEnvironmentDiskDelete} {
		_, err := dispatcher.LoadConfig("", nomadEnv(map[string]string{dispatcher.EnvMachineKinds: kinds, missing: ""}))
		want := missing + " (the shell command that "
		if err == nil || !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), "dev-us-east1") {
			t.Errorf("with no %s: %v, want an error that names it and the kind", missing, err)
		}
	}
	if _, err := dispatcher.LoadConfig("", nomadEnv(map[string]string{dispatcher.EnvEnvironmentCreate: "",
		dispatcher.EnvEnvironmentDelete: "", dispatcher.EnvEnvironmentDiskDelete: ""})); err != nil {
		t.Errorf("with no environment kind and no commands: %v", err)
	}
	c, err := dispatcher.LoadConfig("", nomadEnv(map[string]string{dispatcher.EnvMachineKinds: kinds}))
	if err != nil || c.EnvironmentCreate != "environment-vm create {vm} {kind}" ||
		c.EnvironmentDelete != "environment-vm delete {vm} {kind}" ||
		c.EnvironmentDiskDelete != "environment-vm delete-disk {disk} {kind}" {
		t.Errorf("the commands are %q, %q and %q (%v)", c.EnvironmentCreate, c.EnvironmentDelete,
			c.EnvironmentDiskDelete, err)
	}
}

func TestTheConfigurationNamesTheOneWrongNomadSetting(t *testing.T) {
	cases := map[string]map[string]string{
		dispatcher.EnvNomadAddress:       {dispatcher.EnvNomadAddress: "nomad:4646"},
		dispatcher.EnvMachineKinds:       {dispatcher.EnvMachineKinds: ""},
		dispatcher.EnvDefaultMachineKind: {dispatcher.EnvDefaultMachineKind: "huge"},
		dispatcher.EnvWrapperURL:         {dispatcher.EnvWrapperURL: ""},
		dispatcher.EnvWrapperCommand:     {dispatcher.EnvWrapperCommand: "factory-wrapper"},
		dispatcher.EnvTakeOverAttach:     {dispatcher.EnvTakeOverAttach: "ssh {vm}\nrm -rf /"},
	}
	for _, kinds := range []string{"standard", "standard=0", "standard=12 GB", "a pool=1024", "standard=1024,standard=2048",
		"standard=1024,dev=30000:environment", "standard=1024,dev=30000:environment:0",
		"standard=1024,dev=30000:environment:x", "standard=1024,dev=30000:agent:15",
		"standard=1024,dev=30000:environment:15:1", "standard=1024,dev=:environment:15",
		// Task Runs need an agent kind.
		"dev=30000:environment:15"} {
		cases[dispatcher.EnvMachineKinds+" "+kinds] = map[string]string{dispatcher.EnvMachineKinds: kinds}
	}
	// The default kind must be an agent kind.
	cases[dispatcher.EnvDefaultMachineKind+" dev"] = map[string]string{dispatcher.EnvDefaultMachineKind: "dev",
		dispatcher.EnvMachineKinds: "standard=12288,dev=30000:environment:15"}
	all := []string{dispatcher.EnvNomadAddress, dispatcher.EnvMachineKinds, dispatcher.EnvDefaultMachineKind,
		dispatcher.EnvWrapperURL, dispatcher.EnvWrapperCommand, dispatcher.EnvTakeOverAttach}
	for name, changes := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := dispatcher.LoadConfig("", nomadEnv(changes))
			want := strings.Fields(name)[0]
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("the error %v does not name %s", err, want)
			}
			for _, other := range all {
				if other != want && !strings.HasPrefix(other, want) && strings.Contains(err.Error(), other+" ") {
					t.Errorf("the error %q names %s, which is valid", err, other)
				}
			}
		})
	}
	// With no Nomad address there is no Runner, and the rest is not needed.
	if _, err := dispatcher.LoadConfig("", nomadEnv(map[string]string{dispatcher.EnvNomadAddress: "",
		dispatcher.EnvMachineKinds: "", dispatcher.EnvWrapperURL: ""})); err != nil {
		t.Errorf("with no Nomad address: %v", err)
	}
}

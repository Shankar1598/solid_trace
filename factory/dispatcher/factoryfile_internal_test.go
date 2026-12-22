package dispatcher

import (
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/solidtrace/cli/dispatcherapi"
)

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
		f.Environment.Limits.TotalSeconds != 12*3600 || len(f.MCPServers) != 1 {
		t.Errorf("the example gives %+v", f)
	}
	if f.Model != "opus" || f.Effort != "xhigh" {
		t.Errorf("the example's model and effort are %q and %q, want opus and xhigh", f.Model, f.Effort)
	}
	want := dispatcherapi.TaskLogs{Project: "run-logs", Key: "${RUN_LOGS_KEY}", Files: []string{"log/test.log"}}
	if f.Logs == nil || !reflect.DeepEqual(*f.Logs, want) {
		t.Errorf("the example's Logs are %+v, want %+v", f.Logs, want)
	}
}

func TestThisRepositorysFactoryFileIsValid(t *testing.T) {
	body, err := os.ReadFile("../../.solidtrace/factory.toml")
	if err != nil {
		t.Fatal(err)
	}
	d := &Dispatcher{config: Config{MachineKinds: []MachineKind{{Name: "solidtrace-large", MemoryMB: 30000}}}}
	f, problem := d.parseFactoryFile(body)
	if problem != "" {
		t.Fatalf("the repository's factory file: %s", problem)
	}
	if f.MachineKind != "solidtrace-large" || len(f.AllowedHosts) == 0 {
		t.Errorf("the repository's factory file gives %+v", f)
	}
	setup, err := os.Stat("../../" + f.Setup)
	if err != nil || setup.Mode()&0o111 == 0 {
		t.Errorf("the setup command %q is not an executable file of the repository: %v", f.Setup, err)
	}
}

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

func TestTheModelAndTheEffortOfAFactoryFileAreAModelNameAndAnEffortOfClaude(t *testing.T) {
	d := &Dispatcher{}
	for _, c := range []struct{ body, model, effort, problem string }{
		{"", "", "", ""},
		{`model = " opus "`, "opus", "", ""},
		{`model = "claude-opus-5-5[1m]"` + "\neffort = \"max\"", "claude-opus-5-5[1m]", "max", ""},
		{`effort = "low"`, "", "low", ""},
		{`model = "claude-opus-4-1@20250805"`, "claude-opus-4-1@20250805", "", ""},
		{`model = "arn:aws:bedrock:us-east-1:123456789012:application-inference-profile/abc"`,
			"arn:aws:bedrock:us-east-1:123456789012:application-inference-profile/abc", "", ""},
		{`model = ""`, "", "", `model must be a model alias, such as opus, or a model id, such as claude-opus-5-6, not ""`},
		{`model = "--dangerously-skip-permissions"`, "", "", "model must be"},
		{`model = "opus high"`, "", "", "model must be"},
		{`effort = "huge"`, "", "", `effort must be one of low, medium, high, xhigh, max, not "huge"`},
		{`effort = "High"`, "", "", "effort must be one of"},
	} {
		f, problem := d.parseFactoryFile([]byte(c.body))
		switch {
		case c.problem == "" && problem != "":
			t.Errorf("%q: %s", c.body, problem)
		case c.problem != "" && !strings.HasPrefix(problem, c.problem):
			t.Errorf("%q: the problem is %q, want %q", c.body, problem, c.problem)
		case c.problem == "" && (f.Model != c.model || f.Effort != c.effort):
			t.Errorf("%q gives the model %q and the effort %q, want %q and %q", c.body, f.Model, f.Effort, c.model, c.effort)
		}
	}
}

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

func TestTheMCPServersOfAFactoryFileKeepTheirRunSecretNames(t *testing.T) {
	d := &Dispatcher{}
	f, problem := d.parseFactoryFile([]byte(`allowed_hosts = ["api.stripe.com"]
[[mcp_servers]]
name = " linear "
url = "https://mcp.linear.app/mcp"
headers = { Authorization = "Bearer ${LINEAR_TOKEN}", "X-Key" = "${A}-$B-${A}" }

[[mcp_servers]]
name = "docs_2"
url = "https://MCP.Example.com:443/mcp"
`))
	if problem != "" {
		t.Fatal(problem)
	}
	if len(f.MCPServers) != 2 || f.MCPServers[0].Name != "linear" || f.MCPServers[0].URL != "https://mcp.linear.app/mcp" ||
		f.MCPServers[0].Headers["Authorization"] != "Bearer ${LINEAR_TOKEN}" || f.MCPServers[0].Headers["X-Key"] != "${A}-$B-${A}" ||
		f.MCPServers[1].Name != "docs_2" || f.MCPServers[1].Headers != nil {
		t.Errorf("the servers are %+v", f.MCPServers)
	}
	if hosts := f.hosts(); !slices.Equal(hosts, []string{"api.stripe.com", "mcp.linear.app", "mcp.example.com"}) {
		t.Errorf("the hosts are %q", hosts)
	}
}

func TestAnMCPServerThatIsNotValidFailsTheFactoryFile(t *testing.T) {
	d := &Dispatcher{}
	server := func(name, url, headers string) string {
		return "[[mcp_servers]]\nname = \"" + name + "\"\nurl = \"" + url + "\"\nheaders = { " + headers + " }\n"
	}
	const example = "https://example.com"
	for body, want := range map[string]string{
		server("solidtrace", example, ""): "MCP server 1: the name solidtrace is reserved for SolidTrace's own " +
			"MCP server, which an Issue or a Monitor Run gets",
		server("Linear", example, ""): `MCP server 1: the name must be 1 to 32 lower-case letters, digits, '_' ` +
			`or '-', not "Linear"`,
		server("linear", "http://example.com", ""): "the MCP server linear: the url must be an https URL",
		server("linear", "example.com/mcp", ""):    "the MCP server linear: the url must be an https URL",
		server("linear", "https://10.0.0.3/mcp", ""): `the MCP server linear: the url's host must be a host name, ` +
			`such as mcp.linear.app, not "10.0.0.3"`,
		server("linear", "https://me:pw@example.com/mcp", ""):                       "the url must not have a user or a password",
		server("linear", example, "") + server("linear", "https://example.org", ""): "two MCP servers have the name linear",
		server("linear-${A}", example, ""):                                          "MCP server 1: only a header value can name a Run secret",
		server("linear", example+"/${A}", ""):                                       "MCP server 1: only a header value can name a Run secret",
		server("linear", example, `"X-${A}" = "b"`):                                 "MCP server 1: only a header value can name a Run secret",
		server("linear", example, `"Bad Name" = "b"`):                               `the MCP server linear: "Bad Name" is not a header name`,
		server("linear", example, `Authorization = "Bearer ${linear_token}"`): "the MCP server linear: the header " +
			"Authorization has ${linear_token}, but a Run secret's name is 1 to 64 capital letters",
		server("linear", example, `Authorization = "Bearer ${}"`): "the header Authorization has ${}, but",
		server("linear", example, `Authorization = "Bearer ${LINEAR_TOKEN"`): "the MCP server linear: the header " +
			"Authorization has a ${ with no }",
		server("linear", example, `Authorization = "a\nb"`): "the value of the header Authorization must be " +
			"printable ASCII on one line",
		server("linear", example, `"X-Key" = "a", "x-key" = "b"`): "the MCP server linear: two headers have the " +
			"name x-key",
		server("linear", example, `Authorization = "a", "X-Api" = "b", authorization = "c"`): "the MCP server " +
			"linear: two headers have the name authorization",
		server("linear", "https://mcp.example.com:8443/mcp", ""): "the MCP server linear: the url must use the " +
			"port 443, not 8443",
		"[[mcp_servers]]\nname = \"linear\"\nurl = \"https://example.com\"\nenv = { A = \"b\" }\n": "unknown key " +
			"mcp_servers.env",
	} {
		if _, problem := d.parseFactoryFile([]byte(body)); !strings.Contains(problem, want) {
			t.Errorf("%q: the problem is %q, want %q", body, problem, want)
		}
	}
}

package wrapper

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
)

func (h shellHome) writeTokenFile(t *testing.T, token string) {
	t.Helper()
	if err := os.MkdirAll(h.e.cfg.secrets(), 0o700); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(dispatcherapi.DevEnvironmentToken{URL: "https://console.example", MCPURL: "https://console.example/mcp",
		Token: token, ExpiresAt: time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)})
	os.Remove(h.e.cfg.tokenFile())
	if err := os.WriteFile(h.e.cfg.tokenFile(), b, 0o400); err != nil {
		t.Fatal(err)
	}
}

func TestAShellGetsTheTokenFileOnlyWhenItCanReadIt(t *testing.T) {
	h := newShellHome(t)
	h.start(t)
	if got := h.shell(t, h.home, "${SOLIDTRACE_TOKEN_FILE-unset}", "-il"); got != "unset" {
		t.Errorf("a shell with no sign-in file has SOLIDTRACE_TOKEN_FILE %q", got)
	}
	h.writeTokenFile(t, "st_child_ana")
	for _, flags := range []string{"-il", "-i", "-l"} {
		if got := h.shell(t, h.home, "$SOLIDTRACE_TOKEN_FILE", flags); got != h.e.cfg.tokenFile() {
			t.Errorf("bash %s has SOLIDTRACE_TOKEN_FILE %q, want %s", flags, got, h.e.cfg.tokenFile())
		}
	}
	if got := h.shell(t, h.home, "${CLAUDE_CODE_PROJECT_DIR_NAME-unset}", "-il"); got != "unset" {
		t.Errorf("a shell has CLAUDE_CODE_PROJECT_DIR_NAME %q: the wrapper would upload the person's sessions", got)
	}
	if os.Getuid() == 0 {
		return
	}
	if err := os.Chmod(h.e.cfg.tokenFile(), 0); err != nil {
		t.Fatal(err)
	}
	if got := h.shell(t, h.home, "${SOLIDTRACE_TOKEN_FILE-unset}", "-il"); got != "unset" {
		t.Errorf("a shell that cannot read the sign-in file has SOLIDTRACE_TOKEN_FILE %q", got)
	}
}

func solidtraceServerOf(t *testing.T, h shellHome) (map[string]any, []any) {
	t.Helper()
	project := projectOf(t, readClaudeJSON(t, h.config), h.checkout)
	servers, _ := project["mcpServers"].(map[string]any)
	server, _ := servers[solidtraceServer].(map[string]any)
	disabled, _ := project["disabledMcpjsonServers"].([]any)
	return server, disabled
}

func wantServer(t *testing.T, h shellHome, mark string) map[string]any {
	t.Helper()
	program, err := ownProgram()
	if err != nil {
		t.Fatal(err)
	}
	return map[string]any{"type": "http", "url": "https://console.example/mcp",
		"headersHelper": shellQuote(program) + " mcp-headers " + shellQuote(h.e.cfg.tokenFile()),
		"headers":       map[string]any{solidtraceServerMark: mark}}
}

func mcpHeaders(t *testing.T, h shellHome) (int, string, string) {
	t.Helper()
	var stdout, stderr strings.Builder
	code := MCPHeaders([]string{h.e.cfg.tokenFile()}, &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

func TestTheStartSetsTheSolidTraceServerOfTheTokenFileAndReplacesOnlyItsOwn(t *testing.T) {
	h := newShellHome(t)
	os.MkdirAll(h.config, 0o700)
	os.WriteFile(h.config+"/.claude.json", []byte(`{"projects": {"`+h.checkout+`": {"disabledMcpjsonServers": ["other"],
		"mcpServers": {"mine": {"type": "stdio", "command": "mine"}}}}}`), 0o600)

	h.writeTokenFile(t, "st_child_first")
	h.start(t)
	if server, disabled := solidtraceServerOf(t, h); !reflect.DeepEqual(server, wantServer(t, h, markServerAndDisabling)) ||
		!reflect.DeepEqual(disabled, []any{"other", "solidtrace"}) {
		t.Errorf("after a start with a token: server %v, disabled %v; want %v and [other solidtrace]", server,
			disabled, wantServer(t, h, markServerAndDisabling))
	}
	if code, stdout, stderr := mcpHeaders(t, h); code != 0 || stdout != `{"Authorization":"Bearer st_child_first"}`+"\n" {
		t.Errorf("the headersHelper: exit %d, %q %q; want the token's Authorization header", code, stdout, stderr)
	}

	h.writeTokenFile(t, "st_child_second")
	h.start(t)
	if server, disabled := solidtraceServerOf(t, h); !reflect.DeepEqual(server, wantServer(t, h, markServerAndDisabling)) ||
		!reflect.DeepEqual(disabled, []any{"other", "solidtrace"}) {
		t.Errorf("after a second start: server %v, disabled %v; want the same server, and solidtrace once", server,
			disabled)
	}
	if _, stdout, _ := mcpHeaders(t, h); !strings.Contains(stdout, "st_child_second") {
		t.Errorf("the headersHelper after a second start prints %q, want the new token", stdout)
	}
	if b, _ := os.ReadFile(h.config + "/.claude.json"); strings.Contains(string(b), "st_child") {
		t.Errorf(".claude.json holds the Dev environment token:\n%s", b)
	}

	os.Remove(h.e.cfg.tokenFile())
	h.start(t)
	project := projectOf(t, readClaudeJSON(t, h.config), h.checkout)
	if server, disabled := solidtraceServerOf(t, h); server != nil || !reflect.DeepEqual(disabled, []any{"other"}) ||
		project["mcpServers"].(map[string]any)["mine"] == nil {
		t.Errorf("after a start with no token: server %v, disabled %v, servers %v; want only the person's",
			server, disabled, project["mcpServers"])
	}
	if code, _, stderr := mcpHeaders(t, h); code == 0 || !strings.Contains(stderr, h.e.cfg.tokenFile()) {
		t.Errorf("the headersHelper with no token file: exit %d, %q; want a failure that names the file", code, stderr)
	}
}

func TestTheStartKeepsTheDisabledEntryOfThePerson(t *testing.T) {
	h := newShellHome(t)
	os.MkdirAll(h.config, 0o700)
	os.WriteFile(h.config+"/.claude.json", []byte(`{"projects": {"`+h.checkout+`": {"disabledMcpjsonServers": ["solidtrace"]}}}`),
		0o600)

	h.writeTokenFile(t, "st_child_ana")
	h.start(t)
	h.start(t)
	if server, disabled := solidtraceServerOf(t, h); !reflect.DeepEqual(server, wantServer(t, h, markServer)) ||
		!reflect.DeepEqual(disabled, []any{"solidtrace"}) {
		t.Errorf("after two starts with a token: server %v, disabled %v; want the wrapper's server, and the "+
			"person's solidtrace once", server, disabled)
	}
	os.Remove(h.e.cfg.tokenFile())
	h.start(t)
	if server, disabled := solidtraceServerOf(t, h); server != nil || !reflect.DeepEqual(disabled, []any{"solidtrace"}) {
		t.Errorf("after a start with no token: server %v, disabled %v; want no server, and the person's entry", server,
			disabled)
	}
}

func TestTheStartAddsNoDisabledListWhenItRemovesItsServer(t *testing.T) {
	h := newShellHome(t)
	h.writeTokenFile(t, "st_child_ana")
	h.start(t)
	got := readClaudeJSON(t, h.config)
	delete(projectOf(t, got, h.checkout), "disabledMcpjsonServers")
	b, _ := json.Marshal(got)
	os.WriteFile(h.config+"/.claude.json", b, 0o600)

	os.Remove(h.e.cfg.tokenFile())
	h.start(t)
	project := projectOf(t, readClaudeJSON(t, h.config), h.checkout)
	if server, _ := solidtraceServerOf(t, h); server != nil {
		t.Errorf("after a start with no token, the server is %v, want none", server)
	}
	if disabled, ok := project["disabledMcpjsonServers"]; ok {
		t.Errorf("the start wrote disabledMcpjsonServers %v, which the project did not have", disabled)
	}
}

func TestTheHeadersHelperFailsOnATokenFileWithNoToken(t *testing.T) {
	h := newShellHome(t)
	os.MkdirAll(h.e.cfg.secrets(), 0o700)
	for name, content := range map[string]string{"not JSON": "st_raw", "no token": `{"mcp_url": "https://console.example/mcp"}`} {
		os.WriteFile(h.e.cfg.tokenFile(), []byte(content), 0o600)
		if code, stdout, stderr := mcpHeaders(t, h); code == 0 || stdout != "" || !strings.Contains(stderr, h.e.cfg.tokenFile()) {
			t.Errorf("%s: exit %d, %q %q; want a failure that names the file, and no header", name, code, stdout, stderr)
		}
	}
}

func TestTheStartKeepsASolidTraceServerThatThePersonAdded(t *testing.T) {
	h := newShellHome(t)
	os.MkdirAll(h.config, 0o700)
	own := `{"projects": {"` + h.checkout + `": {"mcpServers": {"solidtrace": {"type": "http", ` +
		`"url": "https://other.example/mcp", "headers": {"Authorization": "Bearer st_own"}}}}}}`
	os.WriteFile(h.config+"/.claude.json", []byte(own), 0o600)
	before, _ := solidtraceServerOf(t, h)

	for _, token := range []string{"st_child_ana", ""} {
		if token == "" {
			os.Remove(h.e.cfg.tokenFile())
		} else {
			h.writeTokenFile(t, token)
		}
		h.start(t)
		if server, disabled := solidtraceServerOf(t, h); !reflect.DeepEqual(server, before) || disabled != nil {
			t.Errorf("sign-in %q: server %v, disabled %v; want the person's server as it was", token, server, disabled)
		}
	}
}

func writeLocalSettings(t *testing.T, h shellHome, content string) string {
	t.Helper()
	path := filepath.Join(h.checkout, ".claude", "settings.local.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func readLocalSettings(t *testing.T, path string) map[string]any {
	t.Helper()
	got, err := loadJSONObject(path)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestTheStartRemovesItsDisabledEntryAlsoWhereClaudeCodeMovedIt(t *testing.T) {
	h := newShellHome(t)
	h.writeTokenFile(t, "st_child_ana")
	h.start(t)
	got := readClaudeJSON(t, h.config)
	delete(projectOf(t, got, h.checkout), disabledKey)
	b, _ := json.Marshal(got)
	os.WriteFile(h.config+"/.claude.json", b, 0o600)
	settings := writeLocalSettings(t, h, `{"disabledMcpjsonServers": ["solidtrace"], "permissions": {"allow": ["Bash(ls)"]}}`)

	h.start(t)
	if server, disabled := solidtraceServerOf(t, h); !reflect.DeepEqual(server, wantServer(t, h, markServerAndDisabling)) ||
		disabled != nil {
		t.Errorf("after a start with the entry in settings.local.json: server %v, disabled %v; want the server, and "+
			"no second entry", server, disabled)
	}
	os.Remove(h.e.cfg.tokenFile())
	h.start(t)
	want := map[string]any{disabledKey: []any{}, "permissions": map[string]any{"allow": []any{"Bash(ls)"}}}
	if got := readLocalSettings(t, settings); !reflect.DeepEqual(got, want) {
		t.Errorf("settings.local.json after a start with no token is %v, want %v", got, want)
	}
}

func TestTheStartKeepsTheDisabledEntryOfThePersonInTheLocalSettings(t *testing.T) {
	h := newShellHome(t)
	settings := writeLocalSettings(t, h, `{"disabledMcpjsonServers": ["solidtrace"]}`)
	h.writeTokenFile(t, "st_child_ana")
	h.start(t)
	if server, disabled := solidtraceServerOf(t, h); !reflect.DeepEqual(server, wantServer(t, h, markServer)) ||
		disabled != nil {
		t.Errorf("after a start: server %v, disabled %v; want the wrapper's server, and no entry of the wrapper",
			server, disabled)
	}
	os.Remove(h.e.cfg.tokenFile())
	h.start(t)
	if got := readLocalSettings(t, settings); !reflect.DeepEqual(got[disabledKey], []any{"solidtrace"}) {
		t.Errorf("settings.local.json after a start with no token is %v, want the person's entry", got)
	}
}

func prepareShellsWithABashrcThatIsADirectory(t *testing.T, h shellHome) (int, string) {
	t.Helper()
	os.Remove(filepath.Join(h.home, ".bashrc"))
	if err := os.Mkdir(filepath.Join(h.home, ".bashrc"), 0o755); err != nil {
		t.Fatal(err)
	}
	template := filepath.Join(t.TempDir(), "claude.json")
	if err := os.WriteFile(template, []byte(`{"hasCompletedOnboarding": true, "projects": {}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	var stderr strings.Builder
	code := PrepareShells([]string{h.home, h.e.shellFile(), template, h.config, h.e.cfg.tokenFile(), h.checkout,
		h.workDir}, &stderr)
	return code, stderr.String()
}

func TestAShellIncludeThatFailsStillSetsTheSolidTraceMCPServer(t *testing.T) {
	h := newShellHome(t)
	h.writeTokenFile(t, "st_child_ana")

	code, stderr := prepareShellsWithABashrcThatIsADirectory(t, h)

	if code != 1 || !strings.Contains(stderr, ".bashrc") {
		t.Errorf("prepare-shells: exit %d: %s; want exit 1 that names .bashrc", code, stderr)
	}
	if server, _ := solidtraceServerOf(t, h); server == nil {
		t.Error("the token file is there, but .claude.json has no solidtrace MCP server")
	}
}

func TestAShellIncludeThatFailsStillRemovesTheServerOfASwitchThatIsOff(t *testing.T) {
	h := newShellHome(t)
	h.writeTokenFile(t, "st_child_ana")
	h.start(t)
	if server, _ := solidtraceServerOf(t, h); server == nil {
		t.Fatal("the first start set no solidtrace server")
	}
	if err := os.Remove(h.e.cfg.tokenFile()); err != nil {
		t.Fatal(err)
	}

	if code, stderr := prepareShellsWithABashrcThatIsADirectory(t, h); code != 1 {
		t.Errorf("prepare-shells: exit %d: %s; want exit 1", code, stderr)
	}

	if server, _ := solidtraceServerOf(t, h); server != nil {
		t.Errorf("the token file is gone, but .claude.json keeps the solidtrace MCP server: %v", server)
	}
}

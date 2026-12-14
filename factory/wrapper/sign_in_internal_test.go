package wrapper

import (
	"encoding/json"
	"os"
	"reflect"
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

func TestAShellGetsTheSignInFileOnlyWhenItCanReadIt(t *testing.T) {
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

func TestTheStartSetsTheSolidTraceServerOfTheSignInAndReplacesOnlyItsOwn(t *testing.T) {
	h := newShellHome(t)
	os.MkdirAll(h.config, 0o700)
	os.WriteFile(h.config+"/.claude.json", []byte(`{"projects": {"`+h.checkout+`": {"disabledMcpjsonServers": ["other"],
		"mcpServers": {"mine": {"type": "stdio", "command": "mine"}}}}}`), 0o600)

	h.writeTokenFile(t, "st_child_first")
	h.start(t)
	want := map[string]any{"type": "http", "url": "https://console.example/mcp", "headers": map[string]any{
		"Authorization": "Bearer st_child_first", solidtraceServerMark: "the dev environment writes this server at each start"}}
	if server, disabled := solidtraceServerOf(t, h); !reflect.DeepEqual(server, want) ||
		!reflect.DeepEqual(disabled, []any{"other", "solidtrace"}) {
		t.Errorf("after a start with a sign-in: server %v, disabled %v; want %v and [other solidtrace]", server,
			disabled, want)
	}

	h.writeTokenFile(t, "st_child_second")
	h.start(t)
	server, disabled := solidtraceServerOf(t, h)
	if headers, _ := server["headers"].(map[string]any); headers["Authorization"] != "Bearer st_child_second" ||
		!reflect.DeepEqual(disabled, []any{"other", "solidtrace"}) {
		t.Errorf("after a second start: server %v, disabled %v; want the new token, and solidtrace once", server, disabled)
	}

	os.Remove(h.e.cfg.tokenFile())
	h.start(t)
	project := projectOf(t, readClaudeJSON(t, h.config), h.checkout)
	if server, disabled := solidtraceServerOf(t, h); server != nil || !reflect.DeepEqual(disabled, []any{"other"}) ||
		project["mcpServers"].(map[string]any)["mine"] == nil {
		t.Errorf("after a start with no sign-in: server %v, disabled %v, servers %v; want only the person's",
			server, disabled, project["mcpServers"])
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

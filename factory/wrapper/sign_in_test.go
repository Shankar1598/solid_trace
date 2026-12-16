package wrapper_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/solidtrace/cli/agentsocket"
	"github.com/solidtrace/cli/dispatcherapi"
	"github.com/solidtrace/factory/internal/factorytest"
	"github.com/solidtrace/factory/internal/recorder"
)

func expectDevEnvironmentToken(t *testing.T, env *factorytest.Env, p *factorytest.Person, id, terminal, want string, n int) {
	t.Helper()
	execution := getRun(t, p, id).Executions[0].ID
	path := filepath.Join(filepath.Dir(env.Runner.Socket(execution)), "secrets", "solidtrace-token")
	b, err := os.ReadFile(path)
	var token dispatcherapi.DevEnvironmentToken
	if want == "" {
		if !os.IsNotExist(err) {
			t.Errorf("the dev environment %s has a sign-in file: %v", id, err)
		}
	} else if info, statErr := os.Stat(path); err != nil || statErr != nil || json.Unmarshal(b, &token) != nil ||
		token.Token != want || token.Person != p.Answer.Username || info.Mode().Perm() != 0o440 {
		t.Errorf("the sign-in file of %s: %v %v %s, want the token %s of %s, mode 0440", id, err, statErr, b, want,
			p.Answer.Username)
	}
	copied := filepath.Join(t.TempDir(), "claude.json")
	done := fmt.Sprintf("sign-in-%d", n)
	screen := typeLine(t, env, terminal, `bash -lic 'echo "${SOLIDTRACE_TOKEN_FILE:-none}"' 2>/dev/null; `+
		`{ cp "$HOME/.claude/.claude.json" '`+copied+`' 2>/dev/null || echo '{}' > '`+copied+`'; }; `+fmt.Sprintf("echo sign-in-$((%d+1))", n-1), done)
	wantFile := "none"
	if want != "" {
		wantFile = path
	}
	if !strings.Contains(screen, wantFile+"\n"+done) {
		t.Errorf("a login shell of %s does not have SOLIDTRACE_TOKEN_FILE %s:\n%s", id, wantFile, screen)
	}
	coreFile := ""
	if want != "" {
		coreFile = path
	}
	expectCoreLikeTheShell(t, env, terminal, dispatcherapi.EnvTokenFile, coreFile)
	b, err = os.ReadFile(copied)
	if err != nil {
		t.Fatal(err)
	}
	if want != "" && strings.Contains(string(b), want) {
		t.Errorf("the run user's .claude.json of %s holds the Dev environment token", id)
	}
	var claudeJSON struct {
		Projects map[string]struct {
			MCPServers map[string]struct {
				URL           string `json:"url"`
				HeadersHelper string `json:"headersHelper"`
			} `json:"mcpServers"`
			Disabled []string `json:"disabledMcpjsonServers"`
		} `json:"projects"`
	}
	if err := json.Unmarshal(b, &claudeJSON); err != nil {
		t.Fatal(err)
	}
	found, headers := "", ""
	for dir, project := range claudeJSON.Projects {
		if server, ok := project.MCPServers["solidtrace"]; ok {
			found = fmt.Sprintf("%s: %s %v", filepath.Base(dir), server.URL, project.Disabled)
			out, err := exec.Command("sh", "-c", server.HeadersHelper).Output()
			headers = fmt.Sprintf("%s%v", out, err)
		}
	}
	if wantServer := "shop: " + env.SolidTrace.URL() + "/mcp [solidtrace]"; want != "" && found != wantServer {
		t.Errorf("the solidtrace MCP server of %s is %q, want %q", id, found, wantServer)
	} else if want == "" && found != "" {
		t.Errorf("the solidtrace MCP server of %s is %q, want none", id, found)
	}
	if wantHeaders := `{"Authorization":"Bearer ` + want + `"}` + "\n<nil>"; want != "" && headers != wantHeaders {
		t.Errorf("the headersHelper of the solidtrace MCP server of %s prints %q, want %q", id, headers, wantHeaders)
	}
}

func expectNoAgentSocket(t *testing.T, env *factorytest.Env, terminal string) {
	t.Helper()
	screen := typeLine(t, env, terminal, `echo "core=${`+agentsocket.Env+`:-none}"; bash -lic 'echo "login=${`+
		agentsocket.Env+`:-none}"' 2>/dev/null; echo socket-$((1+1))`, "socket-2")
	if !strings.Contains(screen, "core=none\nlogin=none\nsocket-2") {
		t.Errorf("a shell of the dev environment has %s:\n%s", agentsocket.Env, screen)
	}
}

func childrenOf(r *recorder.Recorder, parent string) []recorder.ChildToken {
	var found []recorder.ChildToken
	for _, c := range r.ChildTokens() {
		if c.Parent == parent {
			found = append(found, c)
		}
	}
	return found
}

func TestADevEnvironmentWithNoSignInFromSolidTraceSaysSoInItsShell(t *testing.T) {
	env, ana := dataDiskEnv(t, "")
	ana.SetSignIn(true)
	env.SolidTrace.RefuseChildTokens(http.StatusServiceUnavailable)

	id, terminal := startEnvironment(t, env, ana)

	want := "SolidTrace: the Dispatcher could not make your dev environment token at SolidTrace, because SolidTrace " +
		"did not answer. So the CLI and the solidtrace MCP server of claude are not signed in as you here. To try " +
		"again, stop this dev environment (solidtrace stop " + id + ") and start it again with solidtrace env start: " +
		"the stop saves your work, and the new start restores it."
	if got := shellNote(t, env, terminal); got != want {
		t.Errorf("the shell's note is %q, want %q", got, want)
	}
	expectDevEnvironmentToken(t, env, ana, id, terminal, "", 1)
}

func TestADevEnvironmentSignsInAsTheStarterAlsoOnAKeptDataDisk(t *testing.T) {
	t.Setenv(agentsocket.Env, "/inherited/agent.sock")
	env, ana := dataDiskEnv(t, "")
	parent := ana.SetSignIn(true)
	first, terminal := startEnvironment(t, env, ana)
	children := childrenOf(env.SolidTrace, parent)
	if len(children) != 1 {
		t.Fatalf("Ana's sign-in token has %d children after the first start, want 1", len(children))
	}
	expectDevEnvironmentToken(t, env, ana, first, terminal, children[0].Secret, 1)
	expectNoAgentSocket(t, env, terminal)
	disk := stopAndFreeDisk(t, env, ana, first)
	if children := childrenOf(env.SolidTrace, parent); !children[0].Revoked {
		t.Errorf("the first dev environment's child token is not revoked after its stop")
	}

	second, terminal := startNthEnvironment(t, env, ana, 2)
	expectDisk(t, ana, second, disk, true)
	children = childrenOf(env.SolidTrace, parent)
	if len(children) != 2 {
		t.Fatalf("Ana's sign-in token has %d children after the second start, want 2", len(children))
	}
	expectDevEnvironmentToken(t, env, ana, second, terminal, children[1].Secret, 2)
	ana.SetSignIn(false)
	disk = stopAndFreeDisk(t, env, ana, second)

	third, terminal := startNthEnvironment(t, env, ana, 3)
	expectDisk(t, ana, third, disk, true)
	expectDevEnvironmentToken(t, env, ana, third, terminal, "", 3)
	if output := env.Runner.Fake.Output(getRun(t, ana, second).Executions[0].ID); strings.Contains(output, children[1].Secret) {
		t.Errorf("the wrapper's log holds Ana's child token:\n%s", output)
	}
}

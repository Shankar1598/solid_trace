package wrapper

import (
	"encoding/json"
	"errors"
	"net/url"
	"path/filepath"
	"regexp"

	"github.com/solidtrace/cli/dispatcherapi"
)

const mcpServerName = "solidtrace"

var mcpTokenPattern = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,512}$`)

func (c config) mcpToken() string  { return filepath.Join(c.secrets(), "mcp-token") }
func (c config) mcpConfig() string { return filepath.Join(c.secrets(), "mcp.json") }

func (e *execution) hasMCP() bool { return e.task.MCP != nil || len(e.task.MCPServers) > 0 }

func (e *execution) writeMCP() error {
	if !e.hasMCP() {
		return nil
	}
	servers := map[string]any{}
	for _, s := range e.task.MCPServers {
		server := map[string]any{"type": "http", "url": s.URL}
		if len(s.Headers) > 0 {
			server["headers"] = s.Headers
		}
		servers[s.Name] = server
	}
	if mcp := e.task.MCP; mcp != nil {
		if !mcpTokenPattern.MatchString(mcp.Token) {
			return errors.New("the task's MCP token is not an API token")
		}
		u, err := url.Parse(mcp.URL)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
			return errors.New("the task's MCP server URL is not an HTTPS URL")
		}
		if err := writeSecret(e.cfg.mcpToken(), []byte(mcp.Token), 0o440, e.runUser.share); err != nil {
			return err
		}
		helper := `printf '{"Authorization":"Bearer %s"}' "$(cat ` + shellQuote(e.cfg.mcpToken()) + `)"`
		servers[mcpServerName] = map[string]any{"type": "http", "url": mcp.URL, "headersHelper": helper}
	}
	config, err := json.Marshal(map[string]any{"mcpServers": servers})
	if err != nil {
		return err
	}
	return writeSecret(e.cfg.mcpConfig(), config, 0o440, e.runUser.share)
}

func (e *execution) mcpEnv() []string {
	if e.task.MCP == nil {
		return nil
	}
	return []string{dispatcherapi.EnvMCPTokenFile + "=" + e.cfg.mcpToken(), dispatcherapi.EnvMCPURL + "=" + e.task.MCP.URL}
}

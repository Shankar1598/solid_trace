package wrapper

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/solidtrace/cli/dispatcherapi"
)

// solidtraceServer is the name of the MCP server that the wrapper sets in
// a dev environment, the name of the server in the repository's .mcp.json.
const solidtraceServer = "solidtrace"

// solidtraceServerMark is the header that marks the solidtrace server that
// the wrapper wrote. The wrapper replaces or removes only a server with
// it: a solidtrace server that the person added stays. Claude Code keeps a
// server's headers as they are.
const solidtraceServerMark = "X-SolidTrace-Dev-Environment"

// setSolidTraceMCP sets the solidtrace MCP server at the local scope of the
// checkout in CONFIG/.claude.json, with the token of the sign-in file, and
// adds solidtrace to the project's disabledMcpjsonServers, so the server of
// the repository's .mcp.json asks for no approval and does not connect.
// Claude Code uses the entry of the checkout also in its folders. With no
// sign-in file, it removes the server that the wrapper wrote, and solidtrace
// from disabledMcpjsonServers.
func setSolidTraceMCP(config, tokenFile, checkout string) error {
	var token *dispatcherapi.DevEnvironmentToken
	if b, err := os.ReadFile(tokenFile); err == nil {
		token = &dispatcherapi.DevEnvironmentToken{}
		if err := json.Unmarshal(b, token); err != nil {
			return fmt.Errorf("the sign-in file %s: %w", tokenFile, err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	path := filepath.Join(config, ".claude.json")
	got, err := loadClaudeJSON(path)
	if err != nil {
		return err
	}
	projects, _ := got["projects"].(map[string]any)
	project, _ := projects[checkout].(map[string]any)
	servers, _ := project["mcpServers"].(map[string]any)
	server, _ := servers[solidtraceServer].(map[string]any)
	headers, _ := server["headers"].(map[string]any)
	if server != nil && headers[solidtraceServerMark] == nil || server == nil && token == nil {
		return nil
	}
	if projects == nil {
		projects = map[string]any{}
		got["projects"] = projects
	}
	if project == nil {
		project = map[string]any{}
		projects[checkout] = project
	}
	if servers == nil {
		servers = map[string]any{}
		project["mcpServers"] = servers
	}
	disabled, _ := project["disabledMcpjsonServers"].([]any)
	disabled = slices.DeleteFunc(disabled, func(name any) bool { return name == solidtraceServer })
	if token == nil {
		delete(servers, solidtraceServer)
	} else {
		servers[solidtraceServer] = map[string]any{"type": "http", "url": token.MCPURL,
			"headers": map[string]any{"Authorization": "Bearer " + token.Token,
				solidtraceServerMark: "the dev environment writes this server at each start"}}
		disabled = append(disabled, solidtraceServer)
	}
	project["disabledMcpjsonServers"] = disabled
	b, err := json.MarshalIndent(got, "", "  ")
	if err != nil {
		return err
	}
	return replaceFile(path, b, 0o600)
}

// loadClaudeJSON reads a .claude.json. A file that is not there is an
// empty object.
func loadClaudeJSON(path string) (map[string]any, error) {
	got := map[string]any{}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return got, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, &got); err != nil || got == nil {
		return nil, fmt.Errorf("%s is not a JSON object: %v", path, err)
	}
	return got, nil
}

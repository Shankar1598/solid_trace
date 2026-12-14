package wrapper

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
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
// server's headers as they are. Its value tells whether the wrapper also
// added solidtrace to disabledMcpjsonServers, or the person had it there.
const solidtraceServerMark = "X-SolidTrace-Dev-Environment"

const (
	markServer             = "the dev environment writes this server at each start"
	markServerAndDisabling = "the dev environment writes this server, and its disabledMcpjsonServers entry, at each start"
)

// MCPHeadersCommand is the wrapper's command that Claude Code runs as the
// headersHelper of the solidtrace MCP server of a dev environment. It
// prints the Authorization header of the Dev environment token in FILE.
// So the token stays in the secrets folder in memory, and .claude.json on
// the data disk does not hold it.
const MCPHeadersCommand = "mcp-headers"

// MCPHeaders prints, as a JSON object, the Authorization header of the Dev
// environment token in the file args[0].
func MCPHeaders(args []string, stdout, stderr io.Writer) int {
	if len(args) != 1 {
		fmt.Fprintln(stderr, "wrapper mcp-headers: give FILE, the file of the Dev environment token")
		return 2
	}
	token, err := readDevEnvironmentToken(args[0])
	if err == nil && token == nil {
		err = fmt.Errorf("%s is not there: this dev environment has no Dev environment token", args[0])
	}
	if err != nil {
		fmt.Fprintln(stderr, "wrapper mcp-headers:", err)
		return 1
	}
	b, _ := json.Marshal(map[string]string{"Authorization": "Bearer " + token.Token})
	fmt.Fprintf(stdout, "%s\n", b)
	return 0
}

// readDevEnvironmentToken reads the file of the Dev environment token. It
// is nil when the file is not there.
func readDevEnvironmentToken(path string) (*dispatcherapi.DevEnvironmentToken, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var token dispatcherapi.DevEnvironmentToken
	if err := json.Unmarshal(b, &token); err != nil || token.Token == "" || token.MCPURL == "" {
		return nil, fmt.Errorf("the Dev environment token file %s has no token and MCP URL: %v", path, err)
	}
	return &token, nil
}

// checkoutProject is the project entry of the checkout in .claude.json,
// where Claude Code keeps the local-scope MCP servers of the checkout.
type checkoutProject map[string]any

func (p checkoutProject) servers() map[string]any {
	servers, _ := p["mcpServers"].(map[string]any)
	return servers
}

func (p checkoutProject) solidtrace() map[string]any {
	server, _ := p.servers()[solidtraceServer].(map[string]any)
	return server
}

// mark is the value of the wrapper's mark on the solidtrace server ("":
// there is no server, or the person added it).
func (p checkoutProject) mark() string {
	headers, _ := p.solidtrace()["headers"].(map[string]any)
	mark, _ := headers[solidtraceServerMark].(string)
	return mark
}

// unchangedBy is true when a start with token (nil: none) leaves p as it
// is: the person added their own solidtrace server, or p has no server and
// gets none.
func (p checkoutProject) unchangedBy(token *dispatcherapi.DevEnvironmentToken) bool {
	if p.solidtrace() != nil && p.mark() == "" {
		return true
	}
	return p.solidtrace() == nil && token == nil
}

// projectEntry is the project entry of checkout in got. It makes the entry
// when got does not have it: the caller writes got only on a change.
func projectEntry(got map[string]any, checkout string) checkoutProject {
	projects, _ := got["projects"].(map[string]any)
	if projects == nil {
		projects = map[string]any{}
		got["projects"] = projects
	}
	project, _ := projects[checkout].(map[string]any)
	if project == nil {
		project = map[string]any{}
		projects[checkout] = project
	}
	return project
}

// disabledKey is the list of the servers of the repository's .mcp.json that
// do not connect and ask for no approval. The wrapper adds solidtrace to it
// in the project entry of .claude.json. At its next start, Claude Code moves
// the list to the checkout's .claude/settings.local.json.
const disabledKey = "disabledMcpjsonServers"

func disablesSolidTrace(o map[string]any) bool {
	list, _ := o[disabledKey].([]any)
	return slices.Contains(list, solidtraceServer)
}

// stopDisabling removes solidtrace from the list of o, and tells whether o
// changed. It adds no list that o does not have.
func stopDisabling(o map[string]any) bool {
	if !disablesSolidTrace(o) {
		return false
	}
	o[disabledKey] = slices.DeleteFunc(o[disabledKey].([]any), func(name any) bool { return name == solidtraceServer })
	return true
}

// setSolidTraceMCP sets the solidtrace MCP server at the local scope of the
// checkout in CONFIG/.claude.json, with the MCP URL of the Dev environment
// token in tokenFile. Its headersHelper is `program mcp-headers tokenFile`.
// Claude Code uses the entry of the checkout also in its folders. It adds
// solidtrace to disabledKey, so the server of the repository's .mcp.json
// asks for no approval and does not connect. With no token file, it removes
// the server that the wrapper wrote, and the disabledKey entry that the
// wrapper added, also from settings.local.json. A solidtrace server or
// disabledKey entry of the person stays.
func setSolidTraceMCP(config, program, tokenFile, checkout string) error {
	token, err := readDevEnvironmentToken(tokenFile)
	if err != nil {
		return err
	}
	path := filepath.Join(config, ".claude.json")
	got, err := loadJSONObject(path)
	if err != nil {
		return err
	}
	project := projectEntry(got, checkout)
	if project.unchangedBy(token) {
		return nil
	}
	settingsPath := filepath.Join(checkout, ".claude", "settings.local.json")
	settings, err := loadJSONObject(settingsPath)
	if err != nil {
		return err
	}
	settingsChanged := false
	if token == nil {
		if project.mark() == markServerAndDisabling {
			stopDisabling(project)
			settingsChanged = stopDisabling(settings)
		}
		delete(project.servers(), solidtraceServer)
	} else {
		project.setServer(program, tokenFile, token.MCPURL, settings)
	}
	if err := writeJSONObject(path, got, 0o600); err != nil {
		return err
	}
	if !settingsChanged {
		return nil
	}
	return writeJSONObject(settingsPath, settings, 0o644)
}

// setServer writes the wrapper's solidtrace server in p. When neither p nor
// settings disables the server of .mcp.json, it adds solidtrace to the
// disabledKey list of p, and the mark tells that the wrapper added it.
func (p checkoutProject) setServer(program, tokenFile, url string, settings map[string]any) {
	disabled := disablesSolidTrace(p) || disablesSolidTrace(settings)
	mark := markServer
	if p.mark() == markServerAndDisabling || !disabled {
		mark = markServerAndDisabling
	}
	if !disabled {
		list, _ := p[disabledKey].([]any)
		p[disabledKey] = append(list, solidtraceServer)
	}
	servers := p.servers()
	if servers == nil {
		servers = map[string]any{}
		p["mcpServers"] = servers
	}
	servers[solidtraceServer] = map[string]any{"type": "http", "url": url,
		"headersHelper": shellQuote(program) + " " + MCPHeadersCommand + " " + shellQuote(tokenFile),
		"headers":       map[string]any{solidtraceServerMark: mark}}
}

func writeJSONObject(path string, o map[string]any, perm os.FileMode) error {
	b, err := json.MarshalIndent(o, "", "  ")
	if err != nil {
		return err
	}
	return replaceFile(path, b, perm)
}

// loadJSONObject reads a JSON object of Claude Code, such as .claude.json.
// A file that is not there is an empty object.
func loadJSONObject(path string) (map[string]any, error) {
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

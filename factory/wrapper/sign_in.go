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

const solidtraceServer = "solidtrace"

const solidtraceServerMark = "X-SolidTrace-Dev-Environment"

const (
	markServer             = "the dev environment writes this server at each start"
	markServerAndDisabling = "the dev environment writes this server, and its disabledMcpjsonServers entry, at each start"
)

const MCPHeadersCommand = "mcp-headers"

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

type checkoutProject map[string]any

func (p checkoutProject) servers() map[string]any {
	servers, _ := p["mcpServers"].(map[string]any)
	return servers
}

func (p checkoutProject) solidtrace() map[string]any {
	server, _ := p.servers()[solidtraceServer].(map[string]any)
	return server
}

func (p checkoutProject) mark() string {
	headers, _ := p.solidtrace()["headers"].(map[string]any)
	mark, _ := headers[solidtraceServerMark].(string)
	return mark
}

func (p checkoutProject) unchangedBy(token *dispatcherapi.DevEnvironmentToken) bool {
	if p.solidtrace() != nil && p.mark() == "" {
		return true
	}
	return p.solidtrace() == nil && token == nil
}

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

const disabledKey = "disabledMcpjsonServers"

func disablesSolidTrace(o map[string]any) bool {
	list, _ := o[disabledKey].([]any)
	return slices.Contains(list, solidtraceServer)
}

func stopDisabling(o map[string]any) bool {
	if !disablesSolidTrace(o) {
		return false
	}
	o[disabledKey] = slices.DeleteFunc(o[disabledKey].([]any), func(name any) bool { return name == solidtraceServer })
	return true
}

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

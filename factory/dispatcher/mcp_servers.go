package dispatcher

import (
	"fmt"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/solidtrace/cli/dispatcherapi"
)

// The MCP servers of the factory file: remote servers that the harness of
// each task Run calls over HTTPS. A header value can name a Run secret of
// the Project as ${NAME}. The database keeps the file with each ${NAME}:
// only the task call puts the values in (resolveMCPServers).

// solidTraceMCPServer is the name of SolidTrace's own MCP server, which
// the wrapper gives an Issue or a Monitor Run.
const solidTraceMCPServer = "solidtrace"

// mcpServerName is the form of an MCP server's name. The harness puts it
// in the name of each tool of the server.
var mcpServerName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)

// headerName is the form of an HTTP header's name.
var headerName = regexp.MustCompile("^[A-Za-z0-9!#$%&'*+.^_`|~-]+$")

// secretRef is a ${...} in a header value.
var secretRef = regexp.MustCompile(`\$\{[^}]*\}`)

// secretName is the name in a ${NAME} that secretRef found.
func secretName(ref string) string { return ref[2 : len(ref)-1] }

// mcpServerTOML is one [[mcp_servers]] of the factory file.
type mcpServerTOML struct {
	Name    string            `toml:"name"`
	URL     string            `toml:"url"`
	Headers map[string]string `toml:"headers"`
}

// parseMCPServers checks the file's MCP servers, and gives the first
// problem.
func parseMCPServers(in []mcpServerTOML) ([]dispatcherapi.MCPServer, string) {
	var servers []dispatcherapi.MCPServer
	for i, s := range in {
		names := slices.Sorted(maps.Keys(s.Headers))
		if slices.ContainsFunc(append([]string{s.Name, s.URL}, names...), func(v string) bool {
			return strings.Contains(v, "${")
		}) {
			return nil, fmt.Sprintf("MCP server %d: only a header value can name a Run secret with ${...}", i+1)
		}
		name := strings.TrimSpace(s.Name)
		switch {
		case name == solidTraceMCPServer:
			return nil, fmt.Sprintf("MCP server %d: the name %s is reserved for SolidTrace's own MCP server, "+
				"which an Issue or a Monitor Run gets", i+1, solidTraceMCPServer)
		case !mcpServerName.MatchString(name):
			return nil, fmt.Sprintf("MCP server %d: the name must be 1 to 32 lower-case letters, digits, '_' or '-', "+
				"not %q", i+1, s.Name)
		case slices.ContainsFunc(servers, func(x dispatcherapi.MCPServer) bool { return x.Name == name }):
			return nil, fmt.Sprintf("two MCP servers have the name %s", name)
		}
		server := dispatcherapi.MCPServer{Name: name, URL: strings.TrimSpace(s.URL), Headers: s.Headers}
		if _, problem := mcpServerHost(server.URL); problem != "" {
			return nil, fmt.Sprintf("the MCP server %s: %s", name, problem)
		}
		seen := map[string]bool{}
		for _, header := range names {
			if problem := checkHeader(header, s.Headers[header]); problem != "" {
				return nil, fmt.Sprintf("the MCP server %s: %s", name, problem)
			}
			if seen[strings.ToLower(header)] {
				return nil, fmt.Sprintf("the MCP server %s: two headers have the name %s", name, header)
			}
			seen[strings.ToLower(header)] = true
		}
		servers = append(servers, server)
	}
	return servers, ""
}

// mcpServerHost gives the host of an MCP server's URL in Squid's form, or
// the problem with the URL.
func mcpServerHost(raw string) (string, string) {
	u, err := url.Parse(raw)
	switch {
	case err != nil || u.Scheme != "https" || u.Host == "":
		return "", fmt.Sprintf("the url must be an https URL, such as https://mcp.linear.app/mcp, not %q", raw)
	case u.User != nil:
		return "", "the url must not have a user or a password: put a token in a header"
	case u.Port() != "" && u.Port() != "443":
		return "", fmt.Sprintf("the url must use the port 443, not %s: Squid lets a Run's machine connect to no "+
			"other port", u.Port())
	}
	host, ok := squidHost(u.Hostname())
	if !ok || strings.HasPrefix(host, ".") {
		return "", fmt.Sprintf("the url's host must be a host name, such as mcp.linear.app, not %q", u.Hostname())
	}
	return host, ""
}

// checkHeader gives the problem with a header of an MCP server.
func checkHeader(name, value string) string {
	if !headerName.MatchString(name) {
		return fmt.Sprintf("%q is not a header name", name)
	}
	if strings.ContainsFunc(value, func(r rune) bool { return r < ' ' || r > '~' }) {
		return fmt.Sprintf("the value of the header %s must be printable ASCII on one line", name)
	}
	for _, ref := range secretRef.FindAllString(value, -1) {
		if !runSecretName.MatchString(secretName(ref)) {
			return fmt.Sprintf("the header %s has %s, but %s", name, ref, badRunSecretName)
		}
	}
	if strings.Contains(secretRef.ReplaceAllString(value, ""), "${") {
		return fmt.Sprintf("the header %s has a ${ with no }", name)
	}
	return ""
}

// hosts are the hosts that the file's Executions reach through Squid: its
// allowed_hosts and the host of each MCP server.
func (f factoryFile) hosts() []string {
	hosts := slices.Clone(f.AllowedHosts)
	for _, s := range f.MCPServers {
		if host, problem := mcpServerHost(s.URL); problem == "" {
			hosts = append(hosts, host)
		}
	}
	return hosts
}

// resolveMCPServers gives the servers with the value of each Run secret
// that a header names, and the values in use, each one time. The error is
// the reason that fails the Run: a server names a Run secret that the
// Project does not have, or a value does not open. It holds no value.
func (s *store) resolveMCPServers(organizationID, projectID string, servers []dispatcherapi.MCPServer) (
	[]dispatcherapi.MCPServer, []string, error) {
	var names []string
	for _, server := range servers {
		for _, value := range server.Headers {
			for _, ref := range secretRef.FindAllString(value, -1) {
				if !slices.Contains(names, secretName(ref)) {
					names = append(names, secretName(ref))
				}
			}
		}
	}
	values, err := s.openRunSecrets(organizationID, projectID, names)
	if err != nil {
		return nil, nil, fmt.Errorf("the Dispatcher could not open the Run secrets of the Project: %w", err)
	}
	var resolved []dispatcherapi.MCPServer
	var secrets []string
	for _, server := range servers {
		headers := make(map[string]string, len(server.Headers))
		for _, header := range slices.Sorted(maps.Keys(server.Headers)) {
			missing := ""
			headers[header] = secretRef.ReplaceAllStringFunc(server.Headers[header], func(ref string) string {
				name := secretName(ref)
				value, ok := values[name]
				if !ok && missing == "" {
					missing = name
				}
				if ok && !slices.Contains(secrets, value) {
					secrets = append(secrets, value)
				}
				return value
			})
			if missing != "" {
				return nil, nil, fmt.Errorf("the Factory file's MCP server %s needs the Run secret %s: "+
					"an Admin sets it with solidtrace projects secrets set", server.Name, missing)
			}
		}
		server.Headers = headers
		resolved = append(resolved, server)
	}
	return resolved, secrets, nil
}

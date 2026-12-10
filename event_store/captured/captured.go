package captured

import (
	"net/url"
	"strings"
)

func Matches(entry, repository string) bool {
	entry = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(entry)), ".git")
	repository = strings.TrimSuffix(strings.ToLower(repository), ".git")
	if workspace, ok := strings.CutSuffix(entry, "/*"); ok {
		return strings.HasPrefix(repository, workspace+"/")
	}
	return repository == entry
}

func URLNames(value string) []string {
	u, err := url.Parse(value)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" {
		return nil
	}
	host := strings.ToLower(u.Hostname())
	path := strings.Trim(strings.TrimSuffix(strings.Trim(u.Path, "/"), ".git"), "/")
	parts := strings.Split(path, "/")
	if len(parts) < 2 {
		return nil
	}
	for _, part := range parts {
		if part == "" || part == "." || part == ".." || strings.HasPrefix(part, "~") {
			return nil
		}
	}
	if len(parts) == 4 && parts[0] == "projects" && parts[2] == "repos" {
		return []string{host + "/scm/" + parts[1] + "/" + parts[3], host + "/" + parts[1] + "/" + parts[3]}
	}
	return []string{host + "/" + path}
}

type Filter struct {
	entries []string
}

func NewFilter(entries []string) *Filter {
	return &Filter{entries: entries}
}

func (f *Filter) Keeps(value string) bool {
	for _, name := range URLNames(value) {
		for _, entry := range f.entries {
			if Matches(entry, name) {
				return true
			}
		}
	}
	return false
}

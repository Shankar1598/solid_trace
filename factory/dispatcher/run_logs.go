package dispatcher

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/solidtrace/cli/dispatcherapi"
)

var projectSlug = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

type logsTOML struct {
	Project *string  `toml:"project"`
	Key     *string  `toml:"key"`
	Files   []string `toml:"files"`
}

func parseLogs(in *logsTOML) (*dispatcherapi.TaskLogs, string) {
	if in == nil {
		return nil, ""
	}
	var project, key string
	if in.Project != nil {
		project = strings.TrimSpace(*in.Project)
	}
	if in.Key != nil {
		key = strings.TrimSpace(*in.Key)
	}
	switch {
	case project == "":
		return nil, `logs.project is missing: give the slug of the Project that gets the Run Logs, such as "run-logs"`
	case !projectSlug.MatchString(project):
		return nil, fmt.Sprintf("logs.project must be the slug of a Project, such as run-logs, not %q", project)
	case key == "":
		return nil, `logs.key is missing: give the Run secret that holds the Project's key, such as "${RUN_LOGS_KEY}"`
	case secretRef.FindString(key) != key:
		return nil, fmt.Sprintf(`logs.key must be one Run secret, such as "${RUN_LOGS_KEY}", not %q`, key)
	case !runSecretName.MatchString(secretName(key)):
		return nil, fmt.Sprintf("logs.key has %s, but %s", key, badRunSecretName)
	}
	for _, f := range in.Files {
		_, globErr := path.Match(f, "")
		switch {
		case strings.TrimSpace(f) == "" || strings.ContainsAny(f, "\x00\n\r"):
			return nil, fmt.Sprintf("logs.files: %q is not a path", f)
		case f != strings.TrimSpace(f):
			return nil, fmt.Sprintf("logs.files: %q has a space at its start or end; remove the space", f)
		case path.IsAbs(f):
			return nil, fmt.Sprintf("logs.files: %q is an absolute path; give a path relative to the checkout, "+
				"such as log/test.log", f)
		case slices.Contains(strings.Split(f, "/"), ".."):
			return nil, fmt.Sprintf("logs.files: %q has a .. element; give a path in the checkout, such as log/test.log", f)
		case globErr != nil:
			return nil, fmt.Sprintf("logs.files: %q is not a valid glob; give a path or a glob such as log/*.log", f)
		}
	}
	return &dispatcherapi.TaskLogs{Project: project, Key: key, Files: in.Files}, ""
}

// resolveLogs gives logs with its key changed from ${NAME} to the value
// of the Project's Run secret NAME, and gives that value as a secret.
func (s *store) resolveLogs(organizationID, projectID string, logs *dispatcherapi.TaskLogs) (
	*dispatcherapi.TaskLogs, []string, error) {
	if logs == nil {
		return nil, nil, nil
	}
	name := secretName(logs.Key)
	values, err := s.openRunSecrets(organizationID, projectID, []string{name})
	if err != nil {
		return nil, nil, fmt.Errorf("the Dispatcher could not open the Run secrets of the Project: %w", err)
	}
	value, ok := values[name]
	if !ok {
		return nil, nil, missingRunSecret("[logs]", name)
	}
	resolved := *logs
	resolved.Key = value
	return &resolved, []string{value}, nil
}

// logsStart is what the start of an Execution keeps of its Run Logs.
type logsStart struct {
	// project is the Project that gets the Logs ("": none).
	project string
	// notSent is why the Execution sends no Logs although its factory
	// file has [logs].
	notSent string
}

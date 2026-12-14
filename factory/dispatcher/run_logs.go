package dispatcher

import (
	"errors"
	"fmt"
	"net/http"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
)

// projectSlug matches each slug that Console makes from a Project's name
// (Rails' parameterize), such as run-logs or _run-logs.
var projectSlug = regexp.MustCompile(`^[a-z0-9_]([a-z0-9_-]*[a-z0-9_])?$`)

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
		case globErr != nil || !vectorGlob(f):
			return nil, fmt.Sprintf("logs.files: %q is not a valid glob; give a path or a glob such as log/*.log", f)
		case strings.Contains(f, "**") && !recursiveGlob(f):
			return nil, fmt.Sprintf("logs.files: %q has ** in a part of the path with other characters; "+
				"** must be a whole part, such as log/**/*.log", f)
		}
	}
	return &dispatcherapi.TaskLogs{Project: project, Key: key, Files: in.Files}, ""
}

// vectorGlob is false for a glob that Vector refuses for a reason other
// than **: three or more * in a row, or a [ with no ] after one character.
// These are the rules of the Rust glob crate (0.3), which Vector uses.
func vectorGlob(f string) bool {
	r := []rune(f)
	for i := 0; i < len(r); i++ {
		switch r[i] {
		case '*':
			n := 0
			for i < len(r) && r[i] == '*' {
				i, n = i+1, n+1
			}
			if n > 2 {
				return false
			}
			i--
		case '[':
			// The first character of a class can be ], and ! at the start
			// negates it.
			first := i + 1
			if first < len(r) && r[first] == '!' {
				first++
			}
			end := slices.Index(r[min(first+1, len(r)):], ']')
			if first >= len(r) || end < 0 {
				return false
			}
			i = first + 1 + end
		}
	}
	return true
}

// recursiveGlob is true when each ** of f is a whole part of the path, as
// the Rust glob crate needs.
func recursiveGlob(f string) bool {
	for _, part := range strings.Split(f, "/") {
		if strings.Contains(part, "**") && part != "**" {
			return false
		}
	}
	return true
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

var logsEventKinds = map[string]string{dispatcherapi.LogsStarted: eventLogsStarted,
	dispatcherapi.LogsNotSent: eventLogsNotSent, dispatcherapi.LogsStopped: eventLogsStopped}

func (d *Dispatcher) logsEvent(w http.ResponseWriter, r *http.Request, e storedExecution) {
	var ev dispatcherapi.LogsEvent
	if !decode(w, r, &ev, "the body must be a JSON object with event and at") {
		return
	}
	kind, ok := logsEventKinds[ev.Event]
	if !ok {
		writeProblem(w, http.StatusBadRequest, fmt.Sprintf("the event must be %s, %s or %s",
			dispatcherapi.LogsStarted, dispatcherapi.LogsNotSent, dispatcherapi.LogsStopped))
		return
	}
	details := map[string]any{"execution.id": e.id, "logs.wrapper_time": ev.At.UTC().Format(time.RFC3339Nano)}
	if ev.Reason != "" {
		details["logs.reason"] = ev.Reason
	}
	if ev.Event == dispatcherapi.LogsStopped {
		details["logs.drain_seconds"] = ev.DrainSeconds
	}
	err := d.store.recordExecutionEvent(e.id, kind, details, d.now())
	switch {
	case errors.Is(err, errEnded):
		writeProblem(w, http.StatusConflict, errEnded.Error())
	case err != nil:
		d.serverError(w, "record the logs event", err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

func (s *store) recordExecutionEvent(executionID, kind string, details map[string]any, at time.Time) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var runID, state string
	if err := tx.QueryRow(`SELECT run_id, state FROM executions WHERE id = ?`, executionID).Scan(&runID,
		&state); err != nil {
		return err
	}
	if state != dispatcherapi.ExecutionRunning {
		return errEnded
	}
	if err := recordEvent(tx, at, runID, kind, details); err != nil {
		return err
	}
	return s.commit(tx)
}

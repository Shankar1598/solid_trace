package dispatcher

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
)

// The Run secrets of a Project: named values that the MCP servers of the
// Factory file use in the task Runs of the Project. Each member of the
// Organization lists the names, with who set each and when. Only an
// Admin sets and deletes them. No answer, log line, run event or error
// text holds a value: nobody reads a value back. Only the Dispatcher
// opens them (resolveMCPServers): at the dispatch of a task Run's
// Execution, to fail the Run when one is missing, and at its task call,
// which gives the values to the wrapper.
//
// A secret belongs to the SolidTrace Project id, not to its slug, as the
// Factory settings do: it follows the Project when its slug changes, and
// a new Project that takes the slug of a deleted Project does not get
// its secrets.

// runSecretName is the form of a Run secret's name, such as LINEAR_TOKEN.
var runSecretName = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,63}$`)

const badRunSecretName = "a Run secret's name is 1 to 64 capital letters, digits and _, and starts with a letter, " +
	"such as LINEAR_TOKEN"

// minRunSecret is the length of the shortest Run secret value. The
// wrapper changes each value to '*' in all that it sends (its mask). A
// short value, such as 42 or id, is also in JSON keys and numbers, so its
// mask would break each call to the Dispatcher and each transcript line.
const minRunSecret = 8

var shortRunSecret = fmt.Sprintf("a Run secret's value has at least %d characters, because the wrapper masks each "+
	"value in what it sends. Write a header value that is not secret in the Factory file", minRunSecret)

// runSecretPurpose is the purpose of a sealed Run secret, so that a
// sealed value copied to another Project's or name's row does not open.
func runSecretPurpose(organizationID, projectID, name string) string {
	return "run secret " + organizationID + "/" + projectID + "/" + name
}

// runSecretNamed gives the request's {name}, or answers 400.
func runSecretNamed(w http.ResponseWriter, r *http.Request) (string, bool) {
	name := r.PathValue("name")
	if !runSecretName.MatchString(name) {
		writeProblem(w, http.StatusBadRequest, badRunSecretName)
		return "", false
	}
	return name, true
}

func (d *Dispatcher) listRunSecrets(w http.ResponseWriter, r *http.Request, p person) {
	project, ok := d.project(w, r, p)
	if !ok {
		return
	}
	secrets, err := d.store.runSecrets(p.organization.id, project.id)
	if err != nil {
		d.serverError(w, "list the Run secrets", err)
		return
	}
	writeJSON(w, http.StatusOK, dispatcherapi.RunSecrets{Secrets: secrets})
}

func (d *Dispatcher) setRunSecret(w http.ResponseWriter, r *http.Request, p person) {
	name, ok := runSecretNamed(w, r)
	if !ok {
		return
	}
	var set dispatcherapi.SetRunSecret
	if !decode(w, r, &set, "the body must be a JSON object with value") {
		return
	}
	value := strings.TrimSpace(set.Value)
	// The value goes in an HTTP header.
	problem := checkLineToken(value, "a Run secret needs its value ("+atMostMaxToken+")",
		"a Run secret's value is printable ASCII with no space or line break")
	if problem == "" && len(value) < minRunSecret {
		problem = shortRunSecret
	}
	if problem != "" {
		writeProblem(w, http.StatusBadRequest, problem)
		return
	}
	project, ok := d.project(w, r, p)
	if !ok {
		return
	}
	secret := dispatcherapi.RunSecret{Name: name, SetBy: dispatcherapi.Person{ID: p.id, Name: p.email},
		SetAt: d.now().UTC().Truncate(time.Microsecond)}
	if err := d.store.setRunSecret(p.organization.id, project.id, secret, value); err != nil {
		d.serverError(w, "set the Run secret", err)
		return
	}
	d.log.Info("an Admin set a Run secret", "organization", p.organization.slug, "project", project.slug,
		"name", name, "person", p.email)
	writeJSON(w, http.StatusOK, secret)
}

func (d *Dispatcher) deleteRunSecret(w http.ResponseWriter, r *http.Request, p person) {
	name, ok := runSecretNamed(w, r)
	if !ok {
		return
	}
	project, ok := d.project(w, r, p)
	if !ok {
		return
	}
	err := d.store.deleteRunSecret(p.organization.id, project.id, name)
	if errors.Is(err, errNotFound) {
		writeProblem(w, http.StatusNotFound, "the Project "+project.slug+" has no Run secret "+name+
			": 'solidtrace projects secrets list "+project.slug+"' lists them")
		return
	}
	if err != nil {
		d.serverError(w, "delete the Run secret", err)
		return
	}
	d.log.Info("an Admin deleted a Run secret", "organization", p.organization.slug, "project", project.slug,
		"name", name, "person", p.email)
	w.WriteHeader(http.StatusNoContent)
}

func (s *store) setRunSecret(organizationID, projectID string, secret dispatcherapi.RunSecret, value string) error {
	_, err := s.db.Exec(`INSERT INTO run_secrets (organization_id, project_id, name, value, set_by_id, set_by_name,
		set_at) VALUES (?, ?, ?, ?, ?, ?, ?) ON CONFLICT (organization_id, project_id, name) DO UPDATE SET
		value = excluded.value, set_by_id = excluded.set_by_id, set_by_name = excluded.set_by_name,
		set_at = excluded.set_at`,
		organizationID, projectID, secret.Name,
		s.sealer.seal(runSecretPurpose(organizationID, projectID, secret.Name), []byte(value)),
		secret.SetBy.ID, secret.SetBy.Name, secret.SetAt.UnixMicro())
	return err
}

func (s *store) deleteRunSecret(organizationID, projectID, name string) error {
	result, err := s.db.Exec(`DELETE FROM run_secrets WHERE organization_id = ? AND project_id = ? AND name = ?`,
		organizationID, projectID, name)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n == 0 {
		err = errNotFound
	}
	return err
}

// runSecrets lists the Project's Run secrets by name, with no value.
func (s *store) runSecrets(organizationID, projectID string) ([]dispatcherapi.RunSecret, error) {
	rows, err := s.db.Query(`SELECT name, set_by_id, set_by_name, set_at FROM run_secrets
		WHERE organization_id = ? AND project_id = ? ORDER BY name`, organizationID, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	secrets := []dispatcherapi.RunSecret{}
	for rows.Next() {
		var secret dispatcherapi.RunSecret
		var setAt int64
		if err := rows.Scan(&secret.Name, &secret.SetBy.ID, &secret.SetBy.Name, &setAt); err != nil {
			return nil, err
		}
		secret.SetAt = time.UnixMicro(setAt).UTC()
		secrets = append(secrets, secret)
	}
	return secrets, rows.Err()
}

// openRunSecrets opens the Project's Run secrets of the names, for the
// task of an Execution. A name that the Project does not have is not in
// the map: the caller says which MCP server needs it.
func (s *store) openRunSecrets(organizationID, projectID string, names []string) (map[string]string, error) {
	values := make(map[string]string, len(names))
	for _, name := range names {
		var sealed []byte
		err := s.db.QueryRow(`SELECT value FROM run_secrets WHERE organization_id = ? AND project_id = ? AND name = ?`,
			organizationID, projectID, name).Scan(&sealed)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, err
		}
		value, err := s.sealer.open(runSecretPurpose(organizationID, projectID, name), sealed)
		if err != nil {
			return nil, fmt.Errorf("the Run secret %s does not open with the Dispatcher's key", name)
		}
		values[name] = string(value)
	}
	return values, nil
}

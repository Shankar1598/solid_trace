package dispatcher

import (
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
)

type storedSettings struct {
	dispatcherapi.FactorySettings
	projectID string
}

const settingsColumns = `s.project_id, s.project_slug, s.repository, s.folder, s.base_branch, COALESCE(c.name, ''),
	s.task_list, s.pr_gate, s.orphaned_at IS NOT NULL, s.updated_at, s.updated_by_id, s.updated_by_name`

const settingsFrom = ` FROM factory_settings s LEFT JOIN connections c ON c.id = s.connection_id `

func scanSettings(row interface{ Scan(...any) error }) (storedSettings, error) {
	var s storedSettings
	var updated int64
	err := row.Scan(&s.projectID, &s.Project, &s.Repository, &s.Folder, &s.BaseBranch, &s.Connection, &s.TaskList,
		&s.PRGate, &s.Orphaned, &updated, &s.UpdatedBy.ID, &s.UpdatedBy.Name)
	s.UpdatedAt = time.UnixMicro(updated).UTC()
	return s, err
}

func (s *store) settings(organizationID, projectID string) (storedSettings, error) {
	settings, err := scanSettings(s.db.QueryRow(`SELECT `+settingsColumns+settingsFrom+
		`WHERE s.organization_id = ? AND s.project_id = ?`, organizationID, projectID))
	if errors.Is(err, sql.ErrNoRows) {
		return settings, errNotFound
	}
	if err != nil {
		return settings, err
	}
	routes, err := s.routesOf(organizationID)
	settings.Routes = listOf(routes[projectID])
	return settings, err
}

func (s *store) allSettings(organizationID string) ([]storedSettings, error) {
	rows, err := s.db.Query(`SELECT `+settingsColumns+settingsFrom+`WHERE s.organization_id = ?
		ORDER BY s.repository, s.folder, s.project_slug`, organizationID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var all []storedSettings
	for rows.Next() {
		settings, err := scanSettings(rows)
		if err != nil {
			return nil, err
		}
		all = append(all, settings)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	routes, err := s.routesOf(organizationID)
	for i := range all {
		all[i].Routes = listOf(routes[all[i].projectID])
	}
	return all, err
}

func (s *store) saveSettings(organizationID, projectID, slug string, save dispatcherapi.SaveFactorySettings,
	connectionID string, routes []storedRoute, by person, at time.Time) error {
	connection := sql.NullString{String: connectionID, Valid: connectionID != ""}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := checkRunsForge(tx, organizationID, projectID, save.Repository); err != nil {
		return err
	}
	_, err = tx.Exec(`INSERT INTO factory_settings (project_id, organization_id, project_slug, repository, folder,
		base_branch, connection_id, task_list, pr_gate, orphaned_at, updated_at, updated_by_id, updated_by_name)
		VALUES (?, ?, ?, ?, ?, ?, ?, COALESCE(?, 0), COALESCE(?, ?), NULL, ?, ?, ?)
		ON CONFLICT (project_id) DO UPDATE SET organization_id = excluded.organization_id,
			project_slug = excluded.project_slug, repository = excluded.repository, folder = excluded.folder,
			base_branch = excluded.base_branch, connection_id = excluded.connection_id,
			task_list = COALESCE(?, factory_settings.task_list),
			pr_gate = COALESCE(?, factory_settings.pr_gate), orphaned_at = NULL,
			updated_at = excluded.updated_at, updated_by_id = excluded.updated_by_id,
			updated_by_name = excluded.updated_by_name`,
		projectID, organizationID, slug, save.Repository, save.Folder, save.BaseBranch, connection, save.TaskList,
		save.PRGate, dispatcherapi.PRGateRecord, at.UnixMicro(), by.id, by.email, save.TaskList, save.PRGate)
	if err == nil && routes != nil {
		err = saveRoutes(tx, projectID, routes)
	}
	if err != nil {
		return err
	}
	return tx.Commit()
}

type runsOnAnotherForge struct {
	host, newHost string
}

func (e *runsOnAnotherForge) Error() string {
	return "the Project has Runs on " + e.host + " that are not closed, and each Run keeps its repository: " +
		"make a new Project for the " + e.newHost + " repository, or move this Project when its Runs are closed"
}

// A Run keeps its repository but uses the Project's connection, so the
// Project cannot move to another forge while one of its Runs is not closed.
func checkRunsForge(tx *sql.Tx, organizationID, projectID, repository string) error {
	newHost, _, _ := strings.Cut(repository, "/")
	rows, err := tx.Query(`SELECT DISTINCT repository FROM runs
		WHERE organization_id = ? AND project_id = ? AND closed_at IS NULL AND repository != ''`,
		organizationID, projectID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var runRepository string
		if err := rows.Scan(&runRepository); err != nil {
			return err
		}
		if host, _, _ := strings.Cut(runRepository, "/"); host != newHost {
			return &runsOnAnotherForge{host, newHost}
		}
	}
	return rows.Err()
}

func (s *store) followSlug(projectID, slug string) error {
	_, err := s.db.Exec(`UPDATE factory_settings SET project_slug = ? WHERE project_id = ? AND project_slug != ?`,
		slug, projectID, slug)
	return err
}

func (s *store) orphan(organizationID string, projectIDs []string, at time.Time) ([]string, error) {
	var marked []string
	for _, id := range projectIDs {
		var slug string
		err := s.db.QueryRow(`UPDATE factory_settings SET orphaned_at = ?
			WHERE organization_id = ? AND project_id = ? AND orphaned_at IS NULL RETURNING project_slug`,
			at.UnixMicro(), organizationID, id).Scan(&slug)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return marked, err
		}
		marked = append(marked, slug)
	}
	return marked, nil
}

func (s *store) connectionID(organizationID, name string) (string, error) {
	var id string
	err := s.db.QueryRow(`SELECT id FROM connections WHERE organization_id = ? AND name = ?`,
		organizationID, name).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", errNotFound
	}
	return id, err
}

func connectionPurpose(id string) string { return "connection " + id }

func (s *store) saveConnection(organizationID, name string, c connection, by person, at time.Time) (bool, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var id string
	err = tx.QueryRow(`SELECT id FROM connections WHERE organization_id = ? AND name = ?`, organizationID, name).Scan(&id)
	made := errors.Is(err, sql.ErrNoRows)
	switch {
	case made:
		id = newRunID()
		_, err = tx.Exec(`INSERT INTO connections (id, organization_id, organization_slug, name, kind, token, email,
			updated_at, updated_by_id, updated_by_name) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, id, organizationID,
			by.organization.slug, name, c.kind, s.sealer.seal(connectionPurpose(id), []byte(c.token)), c.email, at.UnixMicro(),
			by.id, by.email)
	case err == nil:
		_, err = tx.Exec(`UPDATE connections SET organization_slug = ?, kind = ?, token = ?, email = ?, updated_at = ?,
			updated_by_id = ?, updated_by_name = ? WHERE id = ?`, by.organization.slug, c.kind,
			s.sealer.seal(connectionPurpose(id), []byte(c.token)), c.email, at.UnixMicro(), by.id, by.email, id)
	}
	if err != nil {
		return false, err
	}
	return made, tx.Commit()
}

type storedConnection struct {
	dispatcherapi.Connection
	id      string
	tracker dispatcherapi.TrackerSettings
}

func (s *store) connections(organizationID string) ([]storedConnection, error) {
	rows, err := s.db.Query(`SELECT id, name, kind, email, updated_at, updated_by_id, updated_by_name,
		webhook_secret IS NOT NULL, last_webhook_at, `+trackerColumns+` FROM connections WHERE organization_id = ?
		ORDER BY name`, organizationID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var connections []storedConnection
	for rows.Next() {
		var c storedConnection
		var updated int64
		var lastWebhook sql.NullInt64
		if err := rows.Scan(append([]any{&c.id, &c.Name, &c.Kind, &c.Email, &updated, &c.UpdatedBy.ID, &c.UpdatedBy.Name,
			&c.WebhookSecret, &lastWebhook}, trackerFields(&c.tracker)...)...); err != nil {
			return nil, err
		}
		c.UpdatedAt = time.UnixMicro(updated).UTC()
		if lastWebhook.Valid {
			at := time.UnixMicro(lastWebhook.Int64).UTC()
			c.LastWebhookAt = &at
		}
		connections = append(connections, c)
	}
	return connections, rows.Err()
}

func (s *store) connectionKind(organizationID, name string) (string, string, error) {
	var id, kind string
	err := s.db.QueryRow(`SELECT id, kind FROM connections WHERE organization_id = ? AND name = ?`,
		organizationID, name).Scan(&id, &kind)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", errNotFound
	}
	return id, kind, err
}

type connection struct {
	kind, token string
	email       string
}

func (s *store) connection(organizationID, name string) (connection, error) {
	var id string
	var c connection
	var sealed []byte
	err := s.db.QueryRow(`SELECT id, kind, token, email FROM connections WHERE organization_id = ? AND name = ?`,
		organizationID, name).Scan(&id, &c.kind, &sealed, &c.email)
	if errors.Is(err, sql.ErrNoRows) {
		return connection{}, errNotFound
	}
	if err != nil {
		return connection{}, err
	}
	token, err := s.sealer.open(connectionPurpose(id), sealed)
	c.token = string(token)
	return c, err
}

func listOf(routes []dispatcherapi.Route) []dispatcherapi.Route {
	if routes == nil {
		return []dispatcherapi.Route{}
	}
	return routes
}

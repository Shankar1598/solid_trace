package dispatcher

import (
	"database/sql"
	"errors"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
)

// storedSettings are one Project's Factory settings with the SolidTrace
// Project id that keys them.
type storedSettings struct {
	dispatcherapi.FactorySettings
	projectID string
}

const settingsColumns = `s.project_id, s.project_slug, s.repository, s.folder, s.base_branch, COALESCE(c.name, ''),
	s.task_list, s.orphaned_at IS NOT NULL, s.updated_at, s.updated_by_id, s.updated_by_name`

const settingsFrom = ` FROM factory_settings s LEFT JOIN connections c ON c.id = s.connection_id `

func scanSettings(row interface{ Scan(...any) error }) (storedSettings, error) {
	var s storedSettings
	var updated int64
	err := row.Scan(&s.projectID, &s.Project, &s.Repository, &s.Folder, &s.BaseBranch, &s.Connection, &s.TaskList, &s.Orphaned,
		&updated, &s.UpdatedBy.ID, &s.UpdatedBy.Name)
	s.UpdatedAt = time.UnixMicro(updated).UTC()
	return s, err
}

// settings reads the Factory settings of the Organization's Project.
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

// allSettings reads the Factory settings of each Project of the
// Organization, by repository and folder.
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

// saveSettings replaces the Factory settings of a Project, its routes
// unless routes is nil, and its task list unless save.TaskList is nil. A
// save is of a Project that SolidTrace has, so it is no longer orphaned. A
// route that another Project has is a *routeTaken.
func (s *store) saveSettings(organizationID, projectID, slug string, save dispatcherapi.SaveFactorySettings,
	connectionID string, routes []storedRoute, by person, at time.Time) error {
	connection := sql.NullString{String: connectionID, Valid: connectionID != ""}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.Exec(`INSERT INTO factory_settings (project_id, organization_id, project_slug, repository, folder,
		base_branch, connection_id, task_list, orphaned_at, updated_at, updated_by_id, updated_by_name)
		VALUES (?, ?, ?, ?, ?, ?, ?, COALESCE(?, 0), NULL, ?, ?, ?)
		ON CONFLICT (project_id) DO UPDATE SET organization_id = excluded.organization_id,
			project_slug = excluded.project_slug, repository = excluded.repository, folder = excluded.folder,
			base_branch = excluded.base_branch, connection_id = excluded.connection_id,
			task_list = COALESCE(?, factory_settings.task_list), orphaned_at = NULL,
			updated_at = excluded.updated_at, updated_by_id = excluded.updated_by_id,
			updated_by_name = excluded.updated_by_name`,
		projectID, organizationID, slug, save.Repository, save.Folder, save.BaseBranch, connection, save.TaskList,
		at.UnixMicro(), by.id, by.email, save.TaskList)
	if err == nil && routes != nil {
		err = saveRoutes(tx, projectID, routes)
	}
	if err != nil {
		return err
	}
	return tx.Commit()
}

// followSlug keeps the slug that SolidTrace gives now for a Project.
func (s *store) followSlug(projectID, slug string) error {
	_, err := s.db.Exec(`UPDATE factory_settings SET project_slug = ? WHERE project_id = ? AND project_slug != ?`,
		slug, projectID, slug)
	return err
}

// orphan marks the Factory settings of the Projects as orphaned, if they
// are not orphaned yet. It returns the slugs that it marked.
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

// connectionID is the id of the Organization's connection with name.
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

// saveConnection makes the Organization's connection with name, or
// replaces its kind, token and email. The token is sealed.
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

// storedConnection is a connection with its id, which its webhook URL
// holds.
type storedConnection struct {
	dispatcherapi.Connection
	id string
	// tracker is the saved tracker settings ("" values for the kind's
	// defaults).
	tracker dispatcherapi.TrackerSettings
}

// connections reads the Organization's connections, by name, with no
// token and no webhook secret.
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

// connectionKind gives the id and the kind of the Organization's
// connection with name.
func (s *store) connectionKind(organizationID, name string) (string, string, error) {
	var id, kind string
	err := s.db.QueryRow(`SELECT id, kind FROM connections WHERE organization_id = ? AND name = ?`,
		organizationID, name).Scan(&id, &kind)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", errNotFound
	}
	return id, kind, err
}

// connection is a connection of an Organization with its opened token.
type connection struct {
	kind, token string
	// email is the email of the Atlassian account whose API token the
	// token is ("" for an access token).
	email string
}

// connection gives the Organization's connection with name, with its
// opened token.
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

// listOf is routes, or an empty list for nil: the API gives a list.
func listOf(routes []dispatcherapi.Route) []dispatcherapi.Route {
	if routes == nil {
		return []dispatcherapi.Route{}
	}
	return routes
}

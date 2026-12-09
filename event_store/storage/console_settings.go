package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	_ "github.com/mattn/go-sqlite3"
)

const (
	defaultSQLQueriesEnabled  = true
	defaultLogRetentionDays   = 30
	defaultTraceRetentionDays = 14
	// DefaultTextMatchBudgetBytes is the budget of a Query that matches
	// text: logs_text_match_budget_mb's default, 4096 MiB.
	DefaultTextMatchBudgetBytes int64 = 4096 << 20
	// MaxLogReadThreads is the most threads logs_read_threads may give a
	// tagged Log read, as Console's validation allows.
	MaxLogReadThreads = 64
	// DefaultLocalCacheHours is how long Logs and Spans stay on local disk
	// before they move to the bucket, with one: local_cache_hours' default.
	DefaultLocalCacheHours = 24
	// MaxLocalCacheHours is the most local_cache_hours may be, 30 days, as
	// Console's validation allows.
	MaxLocalCacheHours = 720
	// DefaultArtifactRetentionDays is the Artifact Retention of an
	// Organization that has no Agent Project:
	// projects.artifact_retention_days' default.
	DefaultArtifactRetentionDays = 90
	// MaxArtifactRetentionDays is the most Artifact Retention may be, as
	// Console's validation allows.
	MaxArtifactRetentionDays = 3650
)

const instanceSettingsID = 1

type InstanceSettings struct {
	SQLQueriesEnabled       bool
	DefaultLogRetentionDays int
}

type ConsoleSettings struct {
	db *sql.DB
}

func NewConsoleSettings(sqlitePath string) (*ConsoleSettings, error) {
	// go-sqlite3 hands mode=ro to SQLite only for a file: URI; on a plain path
	// it drops the query string and opens the database read-write.
	db, err := sql.Open("sqlite3", "file:"+sqlitePath+"?mode=ro")
	if err != nil {
		return nil, err
	}
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, err
	}
	return &ConsoleSettings{db: db}, nil
}

func (s *ConsoleSettings) Close() error {
	return s.db.Close()
}

func (s *ConsoleSettings) Instance() (InstanceSettings, error) {
	var settings InstanceSettings
	err := s.db.QueryRow(
		"SELECT sql_queries_enabled, default_log_retention_days FROM instance_settings WHERE id = ?",
		instanceSettingsID,
	).Scan(&settings.SQLQueriesEnabled, &settings.DefaultLogRetentionDays)
	if errors.Is(err, sql.ErrNoRows) {
		return InstanceSettings{
			SQLQueriesEnabled:       defaultSQLQueriesEnabled,
			DefaultLogRetentionDays: defaultLogRetentionDays,
		}, nil
	}
	if err != nil {
		return InstanceSettings{}, err
	}
	return settings, nil
}

func (s *ConsoleSettings) TextMatchBudgetBytes() (int64, error) {
	var mb int64
	err := s.db.QueryRow(
		"SELECT logs_text_match_budget_mb FROM instance_settings WHERE id = ?", instanceSettingsID,
	).Scan(&mb)
	if errors.Is(err, sql.ErrNoRows) {
		return DefaultTextMatchBudgetBytes, nil
	}
	if err != nil {
		return 0, err
	}
	if mb < 0 {
		return 0, fmt.Errorf("the text-match budget is %d MiB", mb)
	}
	return mb << 20, nil
}

func (s *ConsoleSettings) LogReadThreads() (int, error) {
	var threads int
	err := s.db.QueryRow(
		"SELECT logs_read_threads FROM instance_settings WHERE id = ?", instanceSettingsID,
	).Scan(&threads)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if threads < 0 || threads > MaxLogReadThreads {
		return 0, fmt.Errorf("the Log read threads are %d, outside 0 to %d", threads, MaxLogReadThreads)
	}
	return threads, nil
}

func (s *ConsoleSettings) LocalCacheHours() (int, error) {
	var hours int
	err := s.db.QueryRow(
		"SELECT local_cache_hours FROM instance_settings WHERE id = ?", instanceSettingsID,
	).Scan(&hours)
	if errors.Is(err, sql.ErrNoRows) {
		return DefaultLocalCacheHours, nil
	}
	if err != nil {
		return 0, err
	}
	if hours < 0 || hours > MaxLocalCacheHours {
		return 0, fmt.Errorf("the hours on local disk are %d, outside 0 to %d", hours, MaxLocalCacheHours)
	}
	return hours, nil
}

func (s *ConsoleSettings) RedactionPatterns() ([]string, error) {
	var raw string
	err := s.db.QueryRow(
		"SELECT redaction_patterns FROM instance_settings WHERE id = ?", instanceSettingsID,
	).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return []string{}, nil
	}
	if err != nil {
		return nil, err
	}
	var patterns []string
	if err := json.Unmarshal([]byte(raw), &patterns); err != nil {
		return nil, fmt.Errorf("the Redaction patterns: %w", err)
	}
	return patterns, nil
}

func (s *ConsoleSettings) LogRetentionDays(projectID uint32) (int, error) {
	var days int
	err := s.db.QueryRow(`
		SELECT COALESCE(
			(SELECT log_retention_days FROM projects WHERE id = ?),
			(SELECT default_log_retention_days FROM instance_settings WHERE id = ?),
			?
		)`,
		projectID, instanceSettingsID, defaultLogRetentionDays,
	).Scan(&days)
	if err != nil {
		return 0, err
	}
	if days < 1 {
		return 0, fmt.Errorf("project %d has a Retention of %d days", projectID, days)
	}
	return days, nil
}

func (s *ConsoleSettings) ProjectSlug(projectID uint32) (string, error) {
	var slug sql.NullString
	err := s.db.QueryRow("SELECT slug FROM projects WHERE id = ?", projectID).Scan(&slug)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return slug.String, err
}

func (s *ConsoleSettings) ConsoleURL() (string, error) {
	var url sql.NullString
	err := s.db.QueryRow("SELECT console_url FROM instance_settings WHERE id = ?", instanceSettingsID).Scan(&url)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return url.String, err
}

func (s *ConsoleSettings) CapturedRepositories(organizationID int64) ([]string, error) {
	var raw string
	err := s.db.QueryRow(
		"SELECT captured_repositories FROM projects WHERE organization_id = ? AND agent = 1", organizationID,
	).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return []string{}, nil
	}
	if err != nil {
		return nil, err
	}
	var entries []string
	if err := json.Unmarshal([]byte(raw), &entries); err != nil {
		return nil, fmt.Errorf("captured repositories of Organization %d: %w", organizationID, err)
	}
	if entries == nil {
		entries = []string{}
	}
	return entries, nil
}

var ErrNoTaskLists = errors.New("this Console has no task lists")

func (s *ConsoleSettings) TaskListRepositories(organizationID int64) ([]string, error) {
	var raw string
	err := s.db.QueryRow(
		"SELECT task_list_repositories FROM projects WHERE organization_id = ? AND agent = 1", organizationID,
	).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return []string{}, nil
	}
	if err != nil && strings.Contains(err.Error(), "no such column: task_list_repositories") {
		return nil, fmt.Errorf("%w: %w", ErrNoTaskLists, err)
	}
	if err != nil {
		return nil, err
	}
	var entries []string
	if err := json.Unmarshal([]byte(raw), &entries); err != nil {
		return nil, fmt.Errorf("task-list repositories of Organization %d: %w", organizationID, err)
	}
	if entries == nil {
		entries = []string{}
	}
	return entries, nil
}

func (s *ConsoleSettings) AgentProject(organizationID int64) (uint32, bool, error) {
	var id uint32
	err := s.db.QueryRow("SELECT id FROM projects WHERE organization_id = ? AND agent = 1", organizationID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	return id, true, nil
}

// ArtifactRetention returns the Artifact Retention, in whole days, of each
// Organization's Agent Project (projects.agent), by Organization id. An
// Organization with no Agent Project is not in it. A Retention outside 1 to
// MaxArtifactRetentionDays, which only Console's validations prevent, is 0.
func (s *ConsoleSettings) ArtifactRetention() (map[int64]int, error) {
	rows, err := s.db.Query("SELECT organization_id, artifact_retention_days FROM projects WHERE agent = 1")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	retention := make(map[int64]int)
	for rows.Next() {
		var (
			organizationID int64
			days           int
		)
		if err := rows.Scan(&organizationID, &days); err != nil {
			return nil, err
		}
		retention[organizationID] = validArtifactRetention(days)
	}
	return retention, rows.Err()
}

func artifactRetentionOf(ctx context.Context, db *sql.DB, organizationID int64) (int, error) {
	var days int
	err := db.QueryRowContext(ctx, "SELECT artifact_retention_days FROM projects WHERE organization_id = ? AND agent = 1",
		organizationID).Scan(&days)
	if errors.Is(err, sql.ErrNoRows) {
		return DefaultArtifactRetentionDays, nil
	}
	if err != nil {
		return 0, err
	}
	return validArtifactRetention(days), nil
}

func validArtifactRetention(days int) int {
	if days < 1 || days > MaxArtifactRetentionDays {
		return 0
	}
	return days
}

func (s *ConsoleSettings) ProjectLogRetention() (map[uint32]int, error) {
	return s.projectRetention("log_retention_days", "default_log_retention_days", defaultLogRetentionDays)
}

func (s *ConsoleSettings) ProjectTraceRetention() (map[uint32]int, error) {
	return s.projectRetention("trace_retention_days", "default_trace_retention_days", defaultTraceRetentionDays)
}

func (s *ConsoleSettings) projectRetention(column, instanceColumn string, defaultDays int) (map[uint32]int, error) {
	rows, err := s.db.Query(`
		SELECT id, COALESCE(
			`+column+`,
			(SELECT `+instanceColumn+` FROM instance_settings WHERE id = ?),
			?
		)
		FROM projects`,
		instanceSettingsID, defaultDays)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	retention := make(map[uint32]int)
	for rows.Next() {
		var (
			projectID uint32
			days      int
		)
		if err := rows.Scan(&projectID, &days); err != nil {
			return nil, err
		}
		retention[projectID] = max(days, 0)
	}
	return retention, rows.Err()
}

type LogTransformVersion struct {
	ID      int64
	Program string
}

func (s *ConsoleSettings) LogTransform(projectID uint32) (LogTransformVersion, error) {
	var version LogTransformVersion
	err := s.db.QueryRow(
		"SELECT id, program FROM log_transform_versions WHERE project_id = ? ORDER BY id DESC LIMIT 1",
		projectID,
	).Scan(&version.ID, &version.Program)
	if errors.Is(err, sql.ErrNoRows) {
		return LogTransformVersion{}, nil
	}
	return version, err
}

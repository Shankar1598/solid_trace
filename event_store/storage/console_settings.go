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

// The instance settings until the operator first sets one, when Console's
// instance_settings table has no row. They mirror that table's column
// defaults in console/db/schema.rb, which owns them.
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
	// DefaultEvidenceRetentionDays is the Evidence Retention of an
	// Organization that has no Agent Project:
	// projects.evidence_retention_days' default.
	DefaultEvidenceRetentionDays = 90
	// MaxEvidenceRetentionDays is the most Evidence Retention may be, as
	// Console's validation allows.
	MaxEvidenceRetentionDays = 3650
)

// instanceSettingsID is the one instance_settings row (InstanceSetting::ID in
// Console).
const instanceSettingsID = 1

// InstanceSettings are the install-wide settings the operator sets in Console.
type InstanceSettings struct {
	// SQLQueriesEnabled lets every member run ClickHouse SQL, each query
	// limited to its Project (ADR 0003).
	SQLQueriesEnabled bool
	// DefaultLogRetentionDays is the Retention of a Project that sets none.
	DefaultLogRetentionDays int
}

// ConsoleSettings reads Console's instance settings and Projects' Retention,
// slugs and Log transforms from Console's SQLite database, read-only: Logs
// write no Console tables (ADR 0001). Every call reads the database, so a
// change in Console shows at once; callers that need a cache keep their own.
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

// Instance returns the instance settings.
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

// TextMatchBudgetBytes returns the most kept bytes a Query that matches text
// may read before a run that asks is refused; 0 refuses none. It's read apart
// from Instance, so that a Console that hasn't added the column yet fails
// only this. A negative budget, which only Console's validations prevent, is
// an error.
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

// LogReadThreads returns the ClickHouse max_threads of each tagged Log read,
// or 0 for ClickHouse's own default, one per CPU core: 0 until an Instance
// admin sets it. It's read apart from Instance, as TextMatchBudgetBytes is,
// so that a Console that hasn't added the column yet fails only this. A
// value outside 0 to MaxLogReadThreads, which only Console's validations
// prevent, is an error.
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

// LocalCacheHours returns how long Logs and Spans stay on local disk before
// their parts move to the bucket, with one: DefaultLocalCacheHours until an
// Instance admin sets it, and 0 moves them once stored. It's read apart from
// Instance, as TextMatchBudgetBytes is. A value outside 0 to
// MaxLocalCacheHours, which only Console's validations prevent, is an error.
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

// RedactionPatterns returns the extra Redaction patterns that an Instance
// admin added on Settings → Instance, after the default list
// (redaction.Defaults): none until one is saved. It's read apart from
// Instance, as TextMatchBudgetBytes is.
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

// LogRetentionDays returns a Project's effective Retention in whole days: its
// own, else the instance default. A Project with no row in projects gets the
// instance default; telling a deleted Project apart is the caller's job. A
// Retention below one day, which only Console's validations prevent, is an
// error.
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

// ProjectSlug returns a Project's slug, which Queries name its Logs by, or ""
// for a Project Console doesn't know or that has none.
func (s *ConsoleSettings) ProjectSlug(projectID uint32) (string, error) {
	var slug sql.NullString
	err := s.db.QueryRow("SELECT slug FROM projects WHERE id = ?", projectID).Scan(&slug)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return slug.String, err
}

// ConsoleURL returns the Console URL instance setting, as Console saved it
// (PublicUrls.clean): no slash at the end. It is "" when an Instance admin
// has set none.
func (s *ConsoleSettings) ConsoleURL() (string, error) {
	var url sql.NullString
	err := s.db.QueryRow("SELECT console_url FROM instance_settings WHERE id = ?", instanceSettingsID).Scan(&url)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return url.String, err
}

// CapturedRepositories returns the captured repositories of an
// Organization's Agent Project (projects.agent), as Console saved them
// (Project.normalise_captured_repository). It is an empty list when the
// Organization has no Agent Project, as Agent sessions are then off.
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

// ErrNoTaskLists is the error of TaskListRepositories when Console's
// database has no task lists: a Console from before them.
var ErrNoTaskLists = errors.New("this Console has no task lists")

// TaskListRepositories returns the entries of the captured repositories of
// an Organization's Agent Project whose agents are told to keep their Agent
// tasks (projects.task_list_repositories): none until an Admin turns one
// on, and none with no Agent Project. It's read apart from
// CapturedRepositories, as TextMatchBudgetBytes is, so that a Console that
// hasn't added the column yet fails only this, with ErrNoTaskLists.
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

// AgentProject returns the id of an Organization's Agent Project
// (projects.agent), and false when it has none, as Agent sessions are then
// off.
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

// EvidenceRetention returns the Evidence Retention, in whole days, of each
// Organization's Agent Project (projects.agent), by Organization id. An
// Organization with no Agent Project is not in it. A Retention outside 1 to
// MaxEvidenceRetentionDays, which only Console's validations prevent, is 0.
func (s *ConsoleSettings) EvidenceRetention() (map[int64]int, error) {
	rows, err := s.db.Query("SELECT organization_id, evidence_retention_days FROM projects WHERE agent = 1")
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
		retention[organizationID] = validEvidenceRetention(days)
	}
	return retention, rows.Err()
}

func evidenceRetentionOf(ctx context.Context, db *sql.DB, organizationID int64) (int, error) {
	var days int
	err := db.QueryRowContext(ctx, "SELECT evidence_retention_days FROM projects WHERE organization_id = ? AND agent = 1",
		organizationID).Scan(&days)
	if errors.Is(err, sql.ErrNoRows) {
		return DefaultEvidenceRetentionDays, nil
	}
	if err != nil {
		return 0, err
	}
	return validEvidenceRetention(days), nil
}

func validEvidenceRetention(days int) int {
	if days < 1 || days > MaxEvidenceRetentionDays {
		return 0
	}
	return days
}

// ProjectLogRetention returns the effective Retention, in whole days, of every
// Project in Console's projects table, by id. A Project missing from it has
// been deleted. A Project whose Retention is below one day, which only
// Console's validations prevent, has 0.
func (s *ConsoleSettings) ProjectLogRetention() (map[uint32]int, error) {
	return s.projectRetention("log_retention_days", "default_log_retention_days", defaultLogRetentionDays)
}

// ProjectTraceRetention returns the effective trace Retention, in whole days,
// of every Project in Console's projects table, as ProjectLogRetention does
// Log Retention: its own, else the instance default, else 14.
func (s *ConsoleSettings) ProjectTraceRetention() (map[uint32]int, error) {
	return s.projectRetention("trace_retention_days", "default_trace_retention_days", defaultTraceRetentionDays)
}

// projectRetention reads every Project's Retention in column, else the
// instance's in instanceColumn, else defaultDays.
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

// LogTransformVersion is a saved version of a Project's Log transform.
type LogTransformVersion struct {
	// ID is the version's id in Console's log_transform_versions table, or 0
	// when the Project has never saved one.
	ID int64
	// Program is the VRL program. An empty one means no Log transform.
	Program string
}

// LogTransform returns a Project's current Log transform: the newest version
// Console saved, or the zero version when there is none.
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

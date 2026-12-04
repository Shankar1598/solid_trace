package storage

import (
	"database/sql"
	"errors"
	"maps"
	"path/filepath"
	"strings"
	"testing"
)

// settingsTablesDDL copies the tables ConsoleSettings reads from
// console/db/schema.rb, which owns them.
const settingsTablesDDL = `
PRAGMA journal_mode=WAL;

CREATE TABLE instance_settings (
	id INTEGER PRIMARY KEY AUTOINCREMENT NOT NULL,
	created_at DATETIME NOT NULL,
	default_log_retention_days INTEGER DEFAULT 30 NOT NULL,
	local_cache_hours INTEGER DEFAULT 24 NOT NULL,
	logs_read_threads INTEGER DEFAULT 0 NOT NULL,
	logs_text_match_budget_mb INTEGER DEFAULT 4096 NOT NULL,
	sql_queries_enabled BOOLEAN DEFAULT FALSE NOT NULL,
	updated_at DATETIME NOT NULL
);

CREATE TABLE projects (
	id INTEGER PRIMARY KEY AUTOINCREMENT NOT NULL,
	agent BOOLEAN DEFAULT FALSE NOT NULL,
	created_at DATETIME NOT NULL,
	evidence_retention_days INTEGER DEFAULT 90 NOT NULL,
	log_retention_days INTEGER,
	name VARCHAR,
	organization_id INTEGER NOT NULL,
	slug VARCHAR,
	updated_at DATETIME NOT NULL
);
`

// newConsoleDB creates a Console-shaped database and returns its path and a
// read-write connection standing in for Console.
func newConsoleDB(t *testing.T) (string, *sql.DB) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "solid_trace.sqlite3")
	console, err := sql.Open("sqlite3", path)
	if err != nil {
		t.Fatalf("Failed to open SQLite: %v", err)
	}
	t.Cleanup(func() { console.Close() })

	if _, err := console.Exec(settingsTablesDDL); err != nil {
		t.Fatalf("Failed to create tables: %v", err)
	}
	return path, console
}

func openConsoleSettings(t *testing.T, path string) *ConsoleSettings {
	t.Helper()
	settings, err := NewConsoleSettings(path)
	if err != nil {
		t.Fatalf("Failed to open Console settings: %v", err)
	}
	t.Cleanup(func() { settings.Close() })
	return settings
}

func consoleExec(t *testing.T, console *sql.DB, query string, args ...any) {
	t.Helper()
	if _, err := console.Exec(query, args...); err != nil {
		t.Fatalf("Console write failed: %v", err)
	}
}

func addProject(t *testing.T, console *sql.DB, id int, logRetentionDays any) {
	t.Helper()
	consoleExec(t, console, `INSERT INTO projects (id, created_at, log_retention_days, name, organization_id, slug, updated_at)
		VALUES (?, datetime('now'), ?, 'Project', 1, 'project', datetime('now'))`, id, logRetentionDays)
}

func setInstanceSettings(t *testing.T, console *sql.DB, sqlQueriesEnabled bool, defaultLogRetentionDays int) {
	t.Helper()
	consoleExec(t, console, `INSERT INTO instance_settings (id, created_at, default_log_retention_days, sql_queries_enabled, updated_at)
		VALUES (1, datetime('now'), ?, ?, datetime('now'))
		ON CONFLICT (id) DO UPDATE SET default_log_retention_days = excluded.default_log_retention_days,
			sql_queries_enabled = excluded.sql_queries_enabled`, defaultLogRetentionDays, sqlQueriesEnabled)
}

func assertInstanceSettings(t *testing.T, settings *ConsoleSettings, want InstanceSettings) {
	t.Helper()
	got, err := settings.Instance()
	if err != nil {
		t.Fatalf("Instance: %v", err)
	}
	if got != want {
		t.Errorf("instance settings = %+v, want %+v", got, want)
	}
}

func assertLogRetentionDays(t *testing.T, settings *ConsoleSettings, projectID uint32, want int) {
	t.Helper()
	got, err := settings.LogRetentionDays(projectID)
	if err != nil {
		t.Fatalf("LogRetentionDays(%d): %v", projectID, err)
	}
	if got != want {
		t.Errorf("LogRetentionDays(%d) = %d, want %d", projectID, got, want)
	}
}

func TestConsoleSettings_FreshInstallHasSQLOnAndThirtyDayRetention(t *testing.T) {
	path, console := newConsoleDB(t)
	addProject(t, console, 1, nil)
	// Console isn't running: its connection is closed and the WAL files are gone.
	console.Close()

	settings := openConsoleSettings(t, path)

	assertInstanceSettings(t, settings, InstanceSettings{SQLQueriesEnabled: true, DefaultLogRetentionDays: 30})
	assertLogRetentionDays(t, settings, 1, 30)
}

func TestConsoleSettings_ReadsWhatTheOperatorAndAdminsSet(t *testing.T) {
	path, console := newConsoleDB(t)
	setInstanceSettings(t, console, true, 14)
	addProject(t, console, 1, nil)
	addProject(t, console, 2, 90)

	settings := openConsoleSettings(t, path)

	assertInstanceSettings(t, settings, InstanceSettings{SQLQueriesEnabled: true, DefaultLogRetentionDays: 14})
	assertLogRetentionDays(t, settings, 1, 14)
	assertLogRetentionDays(t, settings, 2, 90)
}

func TestConsoleSettings_SeesChangesWithoutReopening(t *testing.T) {
	path, console := newConsoleDB(t)
	addProject(t, console, 1, nil)
	settings := openConsoleSettings(t, path)
	assertLogRetentionDays(t, settings, 1, 30)

	setInstanceSettings(t, console, true, 7)
	assertInstanceSettings(t, settings, InstanceSettings{SQLQueriesEnabled: true, DefaultLogRetentionDays: 7})
	assertLogRetentionDays(t, settings, 1, 7)

	consoleExec(t, console, `UPDATE projects SET log_retention_days = 3 WHERE id = 1`)
	assertLogRetentionDays(t, settings, 1, 3)

	setInstanceSettings(t, console, false, 7)
	assertInstanceSettings(t, settings, InstanceSettings{SQLQueriesEnabled: false, DefaultLogRetentionDays: 7})
}

func TestConsoleSettings_ProjectWithoutRowGetsTheInstanceDefault(t *testing.T) {
	path, console := newConsoleDB(t)
	setInstanceSettings(t, console, false, 21)

	settings := openConsoleSettings(t, path)

	assertLogRetentionDays(t, settings, 123, 21)
}

func TestConsoleSettings_ListsEveryProjectsRetentionAndNoDeletedOnes(t *testing.T) {
	path, console := newConsoleDB(t)
	setInstanceSettings(t, console, false, 21)
	addProject(t, console, 1, nil)
	addProject(t, console, 2, 7)
	addProject(t, console, 3, nil)
	consoleExec(t, console, `DELETE FROM projects WHERE id = 3`)

	settings := openConsoleSettings(t, path)

	got, err := settings.ProjectLogRetention()
	if err != nil {
		t.Fatalf("ProjectLogRetention: %v", err)
	}
	if want := map[uint32]int{1: 21, 2: 7}; !maps.Equal(got, want) {
		t.Errorf("ProjectLogRetention() = %v, want %v", got, want)
	}
}

func TestConsoleSettings_ARetentionBelowOneDayIsAnError(t *testing.T) {
	path, console := newConsoleDB(t)
	addProject(t, console, 1, 0)
	addProject(t, console, 2, nil)
	setInstanceSettings(t, console, false, -1)

	settings := openConsoleSettings(t, path)

	for _, projectID := range []uint32{1, 2} {
		if days, err := settings.LogRetentionDays(projectID); err == nil {
			t.Errorf("LogRetentionDays(%d) = %d, want an error", projectID, days)
		}
	}
	// Both Projects still exist, so neither may look deleted.
	got, err := settings.ProjectLogRetention()
	if want := map[uint32]int{1: 0, 2: 0}; err != nil || !maps.Equal(got, want) {
		t.Errorf("ProjectLogRetention() = %v, %v; want %v", got, err, want)
	}
}

func TestConsoleSettings_ReadsAProjectsSlug(t *testing.T) {
	path, console := newConsoleDB(t)
	addProject(t, console, 1, nil)
	settings := openConsoleSettings(t, path)

	for id, want := range map[uint32]string{1: "project", 2: ""} {
		got, err := settings.ProjectSlug(id)
		if err != nil {
			t.Fatalf("ProjectSlug(%d): %v", id, err)
		}
		if got != want {
			t.Errorf("ProjectSlug(%d) = %q, want %q", id, got, want)
		}
	}
}

func assertTextMatchBudget(t *testing.T, settings *ConsoleSettings, want int64) {
	t.Helper()
	got, err := settings.TextMatchBudgetBytes()
	if err != nil {
		t.Fatalf("TextMatchBudgetBytes: %v", err)
	}
	if got != want {
		t.Errorf("TextMatchBudgetBytes() = %d, want %d", got, want)
	}
}

func TestConsoleSettings_TheTextMatchBudgetIs4GiBUntilAnInstanceAdminSetsIt(t *testing.T) {
	path, console := newConsoleDB(t)
	settings := openConsoleSettings(t, path)
	assertTextMatchBudget(t, settings, 4<<30)

	// A row saved for another setting has the column's default.
	setInstanceSettings(t, console, true, 30)
	assertTextMatchBudget(t, settings, 4<<30)

	consoleExec(t, console, `UPDATE instance_settings SET logs_text_match_budget_mb = 10240`)
	assertTextMatchBudget(t, settings, 10<<30)
	consoleExec(t, console, `UPDATE instance_settings SET logs_text_match_budget_mb = 0`)
	assertTextMatchBudget(t, settings, 0)
}

// A Console that hasn't run its migration yet has no budget column: reading
// the budget fails, and the other instance settings still read.
func TestConsoleSettings_AConsoleWithoutTheBudgetColumnFailsOnlyTheBudget(t *testing.T) {
	path, console := newConsoleDB(t)
	setInstanceSettings(t, console, true, 14)
	consoleExec(t, console, `ALTER TABLE instance_settings DROP COLUMN logs_text_match_budget_mb`)
	settings := openConsoleSettings(t, path)

	if budget, err := settings.TextMatchBudgetBytes(); err == nil {
		t.Errorf("TextMatchBudgetBytes() = %d, want an error", budget)
	}
	assertInstanceSettings(t, settings, InstanceSettings{SQLQueriesEnabled: true, DefaultLogRetentionDays: 14})
}

func assertLogReadThreads(t *testing.T, settings *ConsoleSettings, want int) {
	t.Helper()
	got, err := settings.LogReadThreads()
	if err != nil {
		t.Fatalf("LogReadThreads: %v", err)
	}
	if got != want {
		t.Errorf("LogReadThreads() = %d, want %d", got, want)
	}
}

func TestConsoleSettings_TheLogReadThreadsAre0UntilAnInstanceAdminSetsThem(t *testing.T) {
	path, console := newConsoleDB(t)
	settings := openConsoleSettings(t, path)
	assertLogReadThreads(t, settings, 0)

	// A row saved for another setting has the column's default.
	setInstanceSettings(t, console, true, 30)
	assertLogReadThreads(t, settings, 0)

	consoleExec(t, console, `UPDATE instance_settings SET logs_read_threads = 8`)
	assertLogReadThreads(t, settings, 8)
	consoleExec(t, console, `UPDATE instance_settings SET logs_read_threads = 64`)
	assertLogReadThreads(t, settings, 64)
	consoleExec(t, console, `UPDATE instance_settings SET logs_read_threads = 0`)
	assertLogReadThreads(t, settings, 0)
}

// Threads outside 0 to 64, which only Console's validations prevent, and a
// Console that hasn't run its migration yet are errors, which the query app
// takes as 0.
func TestConsoleSettings_LogReadThreadsOutOfRangeOrMissingAreAnError(t *testing.T) {
	path, console := newConsoleDB(t)
	setInstanceSettings(t, console, true, 14)
	settings := openConsoleSettings(t, path)

	for _, threads := range []int{-1, 65} {
		consoleExec(t, console, `UPDATE instance_settings SET logs_read_threads = ?`, threads)
		if got, err := settings.LogReadThreads(); err == nil {
			t.Errorf("LogReadThreads() with %d = %d, want an error", threads, got)
		}
	}

	consoleExec(t, console, `ALTER TABLE instance_settings DROP COLUMN logs_read_threads`)
	if got, err := settings.LogReadThreads(); err == nil {
		t.Errorf("LogReadThreads() without the column = %d, want an error", got)
	}
	assertInstanceSettings(t, settings, InstanceSettings{SQLQueriesEnabled: true, DefaultLogRetentionDays: 14})
}

func assertLocalCacheHours(t *testing.T, settings *ConsoleSettings, want int) {
	t.Helper()
	got, err := settings.LocalCacheHours()
	if err != nil {
		t.Fatalf("LocalCacheHours: %v", err)
	}
	if got != want {
		t.Errorf("LocalCacheHours() = %d, want %d", got, want)
	}
}

func TestConsoleSettings_LogsStayOnLocalDiskFor24HoursUntilAnInstanceAdminChangesIt(t *testing.T) {
	path, console := newConsoleDB(t)
	settings := openConsoleSettings(t, path)
	assertLocalCacheHours(t, settings, 24)

	// A row saved for another setting has the column's default.
	setInstanceSettings(t, console, true, 30)
	assertLocalCacheHours(t, settings, 24)

	for _, hours := range []int{6, 720, 0} {
		consoleExec(t, console, `UPDATE instance_settings SET local_cache_hours = ?`, hours)
		assertLocalCacheHours(t, settings, hours)
	}
}

// Hours outside 0 to 720, which only Console's validations prevent, and a
// Console that hasn't run its migration yet are errors, which leave the
// hours last set as they are.
func TestConsoleSettings_LocalCacheHoursOutOfRangeOrMissingAreAnError(t *testing.T) {
	path, console := newConsoleDB(t)
	setInstanceSettings(t, console, true, 14)
	settings := openConsoleSettings(t, path)

	for _, hours := range []int{-1, 721} {
		consoleExec(t, console, `UPDATE instance_settings SET local_cache_hours = ?`, hours)
		if got, err := settings.LocalCacheHours(); err == nil {
			t.Errorf("LocalCacheHours() with %d = %d, want an error", hours, got)
		}
	}

	consoleExec(t, console, `ALTER TABLE instance_settings DROP COLUMN local_cache_hours`)
	if got, err := settings.LocalCacheHours(); err == nil {
		t.Errorf("LocalCacheHours() without the column = %d, want an error", got)
	}
	assertInstanceSettings(t, settings, InstanceSettings{SQLQueriesEnabled: true, DefaultLogRetentionDays: 14})
}

func TestConsoleSettings_EvidenceRetentionIsEachAgentProjectsByOrganization(t *testing.T) {
	path, console := newConsoleDB(t)
	settings := openConsoleSettings(t, path)
	for _, project := range []struct {
		organizationID int
		agent          bool
		days           any
	}{
		{1, true, 7}, {2, true, nil}, {3, true, 0}, {4, true, 3651}, {5, false, 30},
	} {
		consoleExec(t, console, `INSERT INTO projects (agent, created_at, evidence_retention_days, name, organization_id, slug, updated_at)
			VALUES (?, datetime('now'), COALESCE(?, 90), 'Project', ?, 'project', datetime('now'))`,
			project.agent, project.days, project.organizationID)
	}
	got, err := settings.EvidenceRetention()
	if err != nil {
		t.Fatalf("EvidenceRetention: %v", err)
	}
	if want := map[int64]int{1: 7, 2: 90, 3: 0, 4: 0}; !maps.Equal(got, want) {
		t.Errorf("EvidenceRetention() = %v, want %v", got, want)
	}
}

func TestConsoleSettings_TaskListRepositoriesAreTheAgentProjectsAndAConsoleWithoutTheColumnFailsOnlyThem(t *testing.T) {
	path, console := newConsoleDB(t)
	consoleExec(t, console, `ALTER TABLE projects ADD COLUMN captured_repositories JSON DEFAULT '[]' NOT NULL`)
	consoleExec(t, console, `ALTER TABLE projects ADD COLUMN task_list_repositories JSON DEFAULT '[]' NOT NULL`)
	consoleExec(t, console, `INSERT INTO projects (agent, created_at, name, organization_id, slug, updated_at, captured_repositories,
		task_list_repositories) VALUES
		(1, datetime('now'), 'Agent sessions', 1, 'agent-sessions', datetime('now'), '["github.com/acme/*"]', '["github.com/acme/*"]'),
		(0, datetime('now'), 'Shop', 1, 'shop', datetime('now'), '[]', '[]'),
		(1, datetime('now'), 'Agent sessions', 2, 'agent-sessions', datetime('now'), '["github.com/beta/app"]', '[]')`)
	settings := openConsoleSettings(t, path)

	for organization, want := range map[int64]string{1: "github.com/acme/*", 2: "", 3: ""} {
		got, err := settings.TaskListRepositories(organization)
		if err != nil || got == nil || strings.Join(got, ",") != want {
			t.Errorf("TaskListRepositories(%d) = %q, %v; want %q", organization, got, err, want)
		}
	}

	consoleExec(t, console, `ALTER TABLE projects DROP COLUMN task_list_repositories`)
	if got, err := settings.TaskListRepositories(1); !errors.Is(err, ErrNoTaskLists) {
		t.Errorf("TaskListRepositories(1) = %q, %v; want ErrNoTaskLists", got, err)
	}
	if got, err := settings.CapturedRepositories(1); err != nil || strings.Join(got, ",") != "github.com/acme/*" {
		t.Errorf("CapturedRepositories(1) = %q, %v", got, err)
	}
}

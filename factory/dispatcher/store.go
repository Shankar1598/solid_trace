package dispatcher

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	_ "github.com/mattn/go-sqlite3"

	"github.com/solidtrace/cli/dispatcherapi"
)

var migrations = []string{
	`CREATE TABLE runs (
		id TEXT PRIMARY KEY,
		organization_id TEXT NOT NULL,
		organization_slug TEXT NOT NULL,
		project TEXT NOT NULL,
		prompt TEXT NOT NULL,
		state TEXT NOT NULL,
		started_by_id TEXT NOT NULL,
		started_by_name TEXT NOT NULL,
		created_at INTEGER NOT NULL
	);
	CREATE INDEX runs_by_organization ON runs (organization_id, created_at);`,
	`CREATE TABLE meta (name TEXT PRIMARY KEY, value BLOB NOT NULL);
	CREATE TABLE connections (
		id TEXT PRIMARY KEY,
		organization_id TEXT NOT NULL,
		name TEXT NOT NULL,
		kind TEXT NOT NULL,
		token BLOB NOT NULL,
		updated_at INTEGER NOT NULL,
		updated_by_id TEXT NOT NULL,
		updated_by_name TEXT NOT NULL,
		UNIQUE (organization_id, name)
	);
	CREATE TABLE factory_settings (
		project_id TEXT PRIMARY KEY,
		organization_id TEXT NOT NULL,
		project_slug TEXT NOT NULL,
		repository TEXT NOT NULL,
		folder TEXT NOT NULL,
		base_branch TEXT NOT NULL,
		connection_id TEXT REFERENCES connections (id),
		orphaned_at INTEGER,
		updated_at INTEGER NOT NULL,
		updated_by_id TEXT NOT NULL,
		updated_by_name TEXT NOT NULL
	);
	CREATE INDEX factory_settings_by_organization ON factory_settings (organization_id);
	ALTER TABLE runs ADD COLUMN project_id TEXT NOT NULL DEFAULT '';`,
	`ALTER TABLE runs ADD COLUMN reason TEXT NOT NULL DEFAULT '';
	ALTER TABLE runs ADD COLUMN question TEXT NOT NULL DEFAULT '';
	ALTER TABLE runs ADD COLUMN summary TEXT NOT NULL DEFAULT '';
	ALTER TABLE runs ADD COLUMN session_id TEXT NOT NULL DEFAULT '';
	CREATE INDEX runs_by_state ON runs (state, created_at);
	CREATE TABLE executions (
		id TEXT PRIMARY KEY,
		run_id TEXT NOT NULL REFERENCES runs (id),
		workload TEXT NOT NULL DEFAULT '',
		state TEXT NOT NULL,
		dispatched_at INTEGER NOT NULL,
		started_at INTEGER,
		ended_at INTEGER,
		task_delivered_at INTEGER,
		end_reason TEXT NOT NULL DEFAULT '',
		exit_code INTEGER,
		report_outcome TEXT NOT NULL DEFAULT '',
		report_summary TEXT NOT NULL DEFAULT '',
		report_question TEXT NOT NULL DEFAULT ''
	);
	CREATE INDEX executions_by_run ON executions (run_id, dispatched_at);`,
	`ALTER TABLE runs ADD COLUMN seq INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE runs ADD COLUMN repository TEXT NOT NULL DEFAULT '';
	ALTER TABLE runs ADD COLUMN folder TEXT NOT NULL DEFAULT '';
	ALTER TABLE runs ADD COLUMN base_branch TEXT NOT NULL DEFAULT '';
	ALTER TABLE runs ADD COLUMN trigger_kind TEXT NOT NULL DEFAULT '';
	CREATE TABLE outbox (id INTEGER PRIMARY KEY AUTOINCREMENT, body BLOB NOT NULL);`,
	`ALTER TABLE executions ADD COLUMN background_tasks_killed INTEGER NOT NULL DEFAULT 0;`,
	`CREATE TABLE run_sessions (
		session_id TEXT PRIMARY KEY,
		run_id TEXT NOT NULL REFERENCES runs (id),
		added_at INTEGER NOT NULL
	);
	CREATE INDEX run_sessions_by_run ON run_sessions (run_id, added_at);
	INSERT INTO run_sessions (session_id, run_id, added_at)
		SELECT session_id, id, created_at FROM runs WHERE session_id != '';
	CREATE TABLE execution_tokens (
		id TEXT PRIMARY KEY,
		execution_id TEXT NOT NULL REFERENCES executions (id),
		expires_at INTEGER NOT NULL,
		revoked_at INTEGER
	);
	CREATE INDEX execution_tokens_by_execution ON execution_tokens (execution_id);`,
	`ALTER TABLE connections ADD COLUMN webhook_secret BLOB;
	ALTER TABLE connections ADD COLUMN last_webhook_at INTEGER;
	ALTER TABLE connections ADD COLUMN organization_slug TEXT NOT NULL DEFAULT '';
	CREATE TABLE webhook_deliveries (
		connection_id TEXT NOT NULL REFERENCES connections (id),
		delivery TEXT NOT NULL,
		received_at INTEGER NOT NULL,
		PRIMARY KEY (connection_id, delivery)
	);
	CREATE INDEX webhook_deliveries_by_time ON webhook_deliveries (received_at);`,
	`CREATE TABLE schedules (
		id TEXT PRIMARY KEY,
		organization_id TEXT NOT NULL,
		organization_slug TEXT NOT NULL,
		project_id TEXT NOT NULL,
		name TEXT NOT NULL,
		cron TEXT NOT NULL,
		time_zone TEXT NOT NULL,
		prompt TEXT NOT NULL,
		base_branch TEXT NOT NULL,
		paused INTEGER NOT NULL DEFAULT 0,
		next_at INTEGER,
		created_at INTEGER NOT NULL,
		created_by_id TEXT NOT NULL,
		created_by_name TEXT NOT NULL,
		updated_at INTEGER NOT NULL,
		updated_by_id TEXT NOT NULL,
		updated_by_name TEXT NOT NULL
	);
	CREATE INDEX schedules_by_organization ON schedules (organization_id, project_id, name);
	CREATE INDEX schedules_by_next ON schedules (next_at) WHERE next_at IS NOT NULL;
	ALTER TABLE runs ADD COLUMN started_by_kind TEXT NOT NULL DEFAULT '';
	ALTER TABLE runs ADD COLUMN schedule_id TEXT NOT NULL DEFAULT '';
	ALTER TABLE runs ADD COLUMN fired_at INTEGER;
	ALTER TABLE runs ADD COLUMN scheduled_by_id TEXT NOT NULL DEFAULT '';
	ALTER TABLE runs ADD COLUMN scheduled_by_name TEXT NOT NULL DEFAULT '';
	CREATE UNIQUE INDEX runs_by_fire ON runs (schedule_id, fired_at) WHERE schedule_id != '';`,
	`CREATE TABLE commands (
		seq INTEGER PRIMARY KEY AUTOINCREMENT,
		execution_id TEXT NOT NULL REFERENCES executions (id),
		kind TEXT NOT NULL,
		created_at INTEGER NOT NULL
	);
	CREATE INDEX commands_by_execution ON commands (execution_id, seq);
	ALTER TABLE executions ADD COLUMN total_limit INTEGER NOT NULL DEFAULT 0;`,
	`CREATE TABLE senders (
		id TEXT PRIMARY KEY,
		organization_id TEXT NOT NULL,
		organization_slug TEXT NOT NULL,
		name TEXT NOT NULL,
		secret BLOB NOT NULL,
		projects TEXT NOT NULL,
		created_at INTEGER NOT NULL,
		created_by_id TEXT NOT NULL,
		created_by_name TEXT NOT NULL,
		last_delivery_at INTEGER
	);
	CREATE INDEX senders_by_organization ON senders (organization_id, name);
	CREATE TABLE sender_deliveries (
		sender_id TEXT NOT NULL REFERENCES senders (id) ON DELETE CASCADE,
		delivery TEXT NOT NULL,
		signature TEXT NOT NULL,
		run_id TEXT NOT NULL REFERENCES runs (id),
		received_at INTEGER NOT NULL,
		PRIMARY KEY (sender_id, delivery)
	);
	CREATE INDEX sender_deliveries_by_signature ON sender_deliveries (sender_id, signature);
	CREATE INDEX sender_deliveries_by_time ON sender_deliveries (received_at);
	ALTER TABLE runs ADD COLUMN title TEXT NOT NULL DEFAULT '';
	ALTER TABLE runs ADD COLUMN link TEXT NOT NULL DEFAULT '';
	ALTER TABLE runs ADD COLUMN attributes TEXT NOT NULL DEFAULT '';
	ALTER TABLE runs ADD COLUMN dedupe_key TEXT NOT NULL DEFAULT '';
	CREATE INDEX runs_by_starter ON runs (started_by_kind, started_by_id, created_at) WHERE started_by_kind != '';`,
	`ALTER TABLE runs ADD COLUMN ticket_connection_id TEXT NOT NULL DEFAULT '';
	ALTER TABLE runs ADD COLUMN ticket_id TEXT NOT NULL DEFAULT '';
	ALTER TABLE runs ADD COLUMN ticket_edit TEXT NOT NULL DEFAULT '';
	CREATE INDEX runs_by_ticket ON runs (ticket_connection_id, ticket_id) WHERE ticket_id != '';
	ALTER TABLE connections ADD COLUMN ready_status TEXT NOT NULL DEFAULT '';
	ALTER TABLE connections ADD COLUMN routing_field TEXT NOT NULL DEFAULT '';
	CREATE TABLE routes (
		connection_id TEXT NOT NULL REFERENCES connections (id),
		match_value TEXT NOT NULL,
		project_id TEXT NOT NULL REFERENCES factory_settings (project_id),
		PRIMARY KEY (connection_id, match_value)
	);
	CREATE INDEX routes_by_project ON routes (project_id);
	CREATE TABLE ticket_notices (
		connection_id TEXT NOT NULL REFERENCES connections (id),
		ticket_id TEXT NOT NULL,
		edit TEXT NOT NULL,
		noticed_at INTEGER NOT NULL,
		PRIMARY KEY (connection_id, ticket_id)
	);`,
	`ALTER TABLE runs ADD COLUMN pr_id INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE runs ADD COLUMN pr_url TEXT NOT NULL DEFAULT '';`,
	`ALTER TABLE executions ADD COLUMN factory_file TEXT NOT NULL DEFAULT '';
	CREATE TABLE repository_hosts (
		repository TEXT NOT NULL,
		folder TEXT NOT NULL,
		hosts TEXT NOT NULL,
		read_at INTEGER NOT NULL,
		PRIMARY KEY (repository, folder)
	);`,
	`ALTER TABLE executions ADD COLUMN report_checks TEXT NOT NULL DEFAULT '';
	ALTER TABLE executions ADD COLUMN report_evidence TEXT NOT NULL DEFAULT '';
	ALTER TABLE executions ADD COLUMN report_delivered INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE runs ADD COLUMN flags TEXT NOT NULL DEFAULT '';`,
	`ALTER TABLE runs ADD COLUMN closed_at INTEGER;
	ALTER TABLE runs ADD COLUMN pr_outcome TEXT NOT NULL DEFAULT '';
	ALTER TABLE runs ADD COLUMN wip_delete_due INTEGER NOT NULL DEFAULT 0;
	CREATE INDEX runs_not_closed ON runs (state) WHERE closed_at IS NULL;
	CREATE INDEX runs_wip_delete_due ON runs (closed_at) WHERE wip_delete_due = 1;`,
	`ALTER TABLE connections ADD COLUMN notion_database TEXT NOT NULL DEFAULT '';`,
	`ALTER TABLE connections ADD COLUMN working_status TEXT NOT NULL DEFAULT '';
	ALTER TABLE connections ADD COLUMN review_status TEXT NOT NULL DEFAULT '';
	ALTER TABLE connections ADD COLUMN waiting_status TEXT NOT NULL DEFAULT '';
	CREATE TABLE ticket_writes (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		run_id TEXT NOT NULL REFERENCES runs (id),
		execution_id TEXT NOT NULL,
		connection_id TEXT NOT NULL,
		ticket_id TEXT NOT NULL,
		step TEXT NOT NULL,
		status TEXT NOT NULL,
		comment INTEGER NOT NULL,
		text TEXT NOT NULL,
		pr_url TEXT NOT NULL,
		created_at INTEGER NOT NULL,
		status_set INTEGER NOT NULL DEFAULT 0,
		failures INTEGER NOT NULL DEFAULT 0,
		sent_at INTEGER,
		gave_up INTEGER NOT NULL DEFAULT 0
	);
	CREATE INDEX ticket_writes_pending ON ticket_writes (id) WHERE sent_at IS NULL;
	CREATE INDEX ticket_writes_by_run ON ticket_writes (run_id, step);`,
	`CREATE TABLE accounts (
		name TEXT PRIMARY KEY,
		token BLOB NOT NULL,
		added_at INTEGER NOT NULL,
		limited_until INTEGER
	);
	ALTER TABLE executions ADD COLUMN account TEXT NOT NULL DEFAULT '';
	CREATE INDEX executions_by_account ON executions (account, state);`,
	`CREATE TABLE messages (
		seq INTEGER PRIMARY KEY AUTOINCREMENT,
		id TEXT NOT NULL UNIQUE,
		run_id TEXT NOT NULL REFERENCES runs (id),
		text TEXT NOT NULL,
		actor_kind TEXT NOT NULL,
		actor_id TEXT NOT NULL,
		actor_name TEXT NOT NULL,
		accepted_at INTEGER NOT NULL,
		execution_id TEXT NOT NULL DEFAULT '',
		in_task INTEGER NOT NULL DEFAULT 0,
		sends INTEGER NOT NULL DEFAULT 0,
		written_at INTEGER,
		delivered_at INTEGER
	);
	CREATE INDEX messages_by_run ON messages (run_id, seq);
	CREATE INDEX messages_by_execution ON messages (execution_id, seq);
	ALTER TABLE commands ADD COLUMN message_id TEXT NOT NULL DEFAULT '';
	ALTER TABLE executions ADD COLUMN end_agreed INTEGER NOT NULL DEFAULT 0;`,
	`ALTER TABLE executions ADD COLUMN report_cause TEXT NOT NULL DEFAULT '';`,
	`CREATE TABLE pr_comments (
		run_id TEXT NOT NULL REFERENCES runs (id),
		comment_id INTEGER NOT NULL,
		edit TEXT NOT NULL,
		read_at INTEGER NOT NULL,
		PRIMARY KEY (run_id, comment_id)
	);
	ALTER TABLE runs ADD COLUMN closed_answer_at INTEGER NOT NULL DEFAULT 0;`,
	`CREATE TABLE ticket_comments (
		connection_id TEXT NOT NULL,
		comment_id TEXT NOT NULL,
		ticket_id TEXT NOT NULL,
		run_id TEXT NOT NULL,
		edit TEXT NOT NULL,
		read_at INTEGER NOT NULL,
		PRIMARY KEY (connection_id, comment_id)
	);`,
	`ALTER TABLE runs ADD COLUMN next_account TEXT NOT NULL DEFAULT '';`,
	`ALTER TABLE executions ADD COLUMN form TEXT NOT NULL DEFAULT '';
	ALTER TABLE executions ADD COLUMN vm TEXT NOT NULL DEFAULT '';
	ALTER TABLE executions ADD COLUMN attach TEXT NOT NULL DEFAULT '';
	ALTER TABLE executions ADD COLUMN taken_over_by_id TEXT NOT NULL DEFAULT '';
	ALTER TABLE executions ADD COLUMN taken_over_by_name TEXT NOT NULL DEFAULT '';
	ALTER TABLE executions ADD COLUMN after_execution TEXT NOT NULL DEFAULT '';
	CREATE INDEX executions_by_workload ON executions (workload, state);`,
	`ALTER TABLE executions ADD COLUMN placed_at INTEGER;
	ALTER TABLE executions ADD COLUMN wait_warned_at INTEGER;`,
	`ALTER TABLE executions ADD COLUMN machine_lost TEXT NOT NULL DEFAULT '';`,
	`CREATE TABLE run_counts (
		run_id TEXT NOT NULL,
		name TEXT NOT NULL,
		n INTEGER NOT NULL,
		first_at INTEGER NOT NULL,
		PRIMARY KEY (run_id, name)
	) WITHOUT ROWID;`,
	`ALTER TABLE runs ADD COLUMN take_over_by_id TEXT NOT NULL DEFAULT '';
	ALTER TABLE runs ADD COLUMN take_over_by_name TEXT NOT NULL DEFAULT '';`,
	`ALTER TABLE executions ADD COLUMN lost_restarted INTEGER NOT NULL DEFAULT 0;`,

	`ALTER TABLE senders ADD COLUMN factory INTEGER NOT NULL DEFAULT 0;`,

	`CREATE TABLE memory_versions (
		project_id TEXT NOT NULL REFERENCES factory_settings (project_id) ON DELETE CASCADE,
		name TEXT NOT NULL,
		version INTEGER NOT NULL,
		hash TEXT NOT NULL,
		written_at INTEGER NOT NULL,
		writer_kind TEXT NOT NULL,
		writer_run TEXT NOT NULL DEFAULT '',
		writer_execution TEXT NOT NULL DEFAULT '',
		writer_user_id TEXT NOT NULL DEFAULT '',
		writer_user_name TEXT NOT NULL DEFAULT '',
		base_version INTEGER NOT NULL,
		two_writers INTEGER NOT NULL DEFAULT 0,
		text TEXT,
		PRIMARY KEY (project_id, name, version)
	);
	CREATE INDEX memory_versions_by_run ON memory_versions (writer_run, written_at);
	CREATE INDEX memory_versions_by_person ON memory_versions (project_id, writer_user_id, written_at);`,

	`ALTER TABLE executions ADD COLUMN wrapper_version TEXT NOT NULL DEFAULT '';`,

	`ALTER TABLE commands ADD COLUMN idle_limit INTEGER NOT NULL DEFAULT 0;`,

	`ALTER TABLE executions ADD COLUMN not_saved TEXT NOT NULL DEFAULT '';`,

	`ALTER TABLE factory_settings ADD COLUMN task_list INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE runs ADD COLUMN task_list INTEGER NOT NULL DEFAULT 0;`,

	`ALTER TABLE runs ADD COLUMN kind TEXT NOT NULL DEFAULT 'task';
	ALTER TABLE runs ADD COLUMN machine_kind TEXT NOT NULL DEFAULT '';
	CREATE INDEX runs_environments ON runs (machine_kind, state) WHERE kind = 'environment';`,

	`ALTER TABLE runs ADD COLUMN vm TEXT NOT NULL DEFAULT '';
	ALTER TABLE runs ADD COLUMN vm_created_at INTEGER;
	ALTER TABLE runs ADD COLUMN vm_create_error TEXT NOT NULL DEFAULT '';
	ALTER TABLE runs ADD COLUMN vm_deleted_at INTEGER;
	ALTER TABLE runs ADD COLUMN vm_delete_error TEXT NOT NULL DEFAULT '';
	CREATE INDEX runs_vms ON runs (id) WHERE vm != '' AND vm_deleted_at IS NULL;`,

	`ALTER TABLE executions ADD COLUMN ready_at INTEGER;`,

	`CREATE TABLE person_forge_tokens (
		organization_id TEXT NOT NULL,
		person_id TEXT NOT NULL,
		token BLOB NOT NULL,
		commit_name TEXT NOT NULL,
		commit_email TEXT NOT NULL,
		set_at INTEGER NOT NULL,
		PRIMARY KEY (organization_id, person_id)
	);`,

	`ALTER TABLE runs ADD COLUMN fresh INTEGER NOT NULL DEFAULT 0;`,

	`ALTER TABLE executions ADD COLUMN saved INTEGER NOT NULL DEFAULT 0;`,

	`CREATE TABLE vms (
		name TEXT PRIMARY KEY,
		run_id TEXT NOT NULL,
		machine_kind TEXT NOT NULL,
		created_at INTEGER,
		create_error TEXT NOT NULL DEFAULT '',
		deleted_at INTEGER,
		delete_error TEXT NOT NULL DEFAULT ''
	);
	CREATE INDEX vms_not_deleted ON vms (run_id) WHERE deleted_at IS NULL;
	INSERT INTO vms (name, run_id, machine_kind, created_at, create_error, deleted_at, delete_error)
		SELECT vm, id, machine_kind, vm_created_at, vm_create_error, vm_deleted_at, vm_delete_error FROM runs
		WHERE vm != '';
	DROP INDEX runs_vms;
	ALTER TABLE runs DROP COLUMN vm_created_at;
	ALTER TABLE runs DROP COLUMN vm_create_error;
	ALTER TABLE runs DROP COLUMN vm_deleted_at;
	ALTER TABLE runs DROP COLUMN vm_delete_error;
	ALTER TABLE runs ADD COLUMN vm_lost_at INTEGER;`,

	`CREATE TABLE execution_saves (
		execution_id TEXT NOT NULL,
		commit_id TEXT NOT NULL,
		PRIMARY KEY (execution_id, commit_id)
	);`,

	`CREATE TABLE disks (
		name TEXT PRIMARY KEY,
		run_id TEXT NOT NULL,
		machine_kind TEXT NOT NULL,
		kept_at INTEGER NOT NULL,
		deleted_at INTEGER,
		delete_error TEXT NOT NULL DEFAULT ''
	);
	CREATE INDEX disks_not_deleted ON disks (run_id) WHERE deleted_at IS NULL;
	ALTER TABLE vms ADD COLUMN previous_disk TEXT;
	ALTER TABLE vms ADD COLUMN previous_failures INTEGER NOT NULL DEFAULT 0;`,

	`ALTER TABLE vms ADD COLUMN previous_wait_since INTEGER;
	ALTER TABLE vms ADD COLUMN previous_error TEXT NOT NULL DEFAULT '';
	ALTER TABLE vms ADD COLUMN previous_skipped TEXT NOT NULL DEFAULT '';`,

	`ALTER TABLE executions RENAME COLUMN report_evidence TO report_artifacts;`,

	`ALTER TABLE executions DROP COLUMN wrapper_version;`,
	`ALTER TABLE connections ADD COLUMN email TEXT NOT NULL DEFAULT '';`,

	`CREATE TABLE run_secrets (
		organization_id TEXT NOT NULL,
		project_id TEXT NOT NULL,
		name TEXT NOT NULL,
		value BLOB NOT NULL,
		set_by_id TEXT NOT NULL,
		set_by_name TEXT NOT NULL,
		set_at INTEGER NOT NULL,
		PRIMARY KEY (organization_id, project_id, name)
	);`,

	`ALTER TABLE executions ADD COLUMN logs_project TEXT NOT NULL DEFAULT '';`,

	// An attach command from before this step is the one that a wrapper
	// sent, not one from the Take-over setting: the CLI must never run it.
	`ALTER TABLE executions ADD COLUMN zone TEXT NOT NULL DEFAULT '';
	ALTER TABLE executions ADD COLUMN run_user TEXT NOT NULL DEFAULT '';
	UPDATE executions SET attach = '' WHERE run_user = '';`,

	`ALTER TABLE executions ADD COLUMN cloned_at INTEGER;
	ALTER TABLE executions ADD COLUMN setup_at INTEGER;
	ALTER TABLE runs ADD COLUMN start_queued_at INTEGER;`,

	`ALTER TABLE vms DROP COLUMN previous_disk;
	ALTER TABLE vms DROP COLUMN previous_failures;
	ALTER TABLE vms DROP COLUMN previous_wait_since;
	ALTER TABLE vms DROP COLUMN previous_error;
	ALTER TABLE vms DROP COLUMN previous_skipped;`,

	`DROP TABLE disks;
	CREATE TABLE disks (
		name TEXT PRIMARY KEY,
		run_id TEXT NOT NULL,
		organization_id TEXT NOT NULL,
		project_id TEXT NOT NULL,
		started_by_kind TEXT NOT NULL,
		started_by_id TEXT NOT NULL,
		base_branch TEXT NOT NULL,
		machine_kind TEXT NOT NULL,
		vm TEXT NOT NULL DEFAULT '',
		last_used_at INTEGER NOT NULL,
		attached_at INTEGER,
		deleted_at INTEGER,
		delete_error TEXT NOT NULL DEFAULT ''
	);
	CREATE INDEX disks_not_deleted ON disks (run_id) WHERE deleted_at IS NULL;
	CREATE UNIQUE INDEX disks_by_vm ON disks (vm) WHERE vm != '';
	CREATE INDEX disks_free ON disks (organization_id, project_id, started_by_kind, started_by_id, base_branch,
		machine_kind, last_used_at) WHERE vm = '' AND deleted_at IS NULL;
	ALTER TABLE vms ADD COLUMN data_disk TEXT NOT NULL DEFAULT '';
	CREATE INDEX vms_by_data_disk ON vms (data_disk) WHERE data_disk != '';`,

	`ALTER TABLE executions DROP COLUMN attach;`,

	`CREATE TABLE person_claude_tokens (
		organization_id TEXT NOT NULL,
		person_id TEXT NOT NULL,
		token BLOB NOT NULL,
		set_at INTEGER NOT NULL,
		PRIMARY KEY (organization_id, person_id)
	);`,

	`CREATE TABLE person_committers (
		organization_id TEXT NOT NULL,
		person_id TEXT NOT NULL,
		name TEXT NOT NULL,
		email TEXT NOT NULL,
		PRIMARY KEY (organization_id, person_id)
	);
	INSERT INTO person_committers (organization_id, person_id, name, email)
		SELECT organization_id, person_id, commit_name, commit_email FROM person_forge_tokens;
	ALTER TABLE person_forge_tokens DROP COLUMN commit_name;
	ALTER TABLE person_forge_tokens DROP COLUMN commit_email;`,

	`CREATE TABLE person_sign_in_tokens (
		organization_id TEXT NOT NULL,
		person_id TEXT NOT NULL,
		token BLOB NOT NULL,
		set_at INTEGER NOT NULL,
		PRIMARY KEY (organization_id, person_id)
	);
	ALTER TABLE execution_tokens ADD COLUMN of_starter INTEGER NOT NULL DEFAULT 0;`,

	`ALTER TABLE runs ADD COLUMN model TEXT NOT NULL DEFAULT '';
	ALTER TABLE runs ADD COLUMN effort TEXT NOT NULL DEFAULT '';`,

	`DROP TABLE person_claude_tokens;`,

	`ALTER TABLE runs ADD COLUMN stage TEXT NOT NULL DEFAULT '';
	CREATE TABLE build_tickets (
		run_id TEXT NOT NULL REFERENCES runs (id),
		id TEXT NOT NULL,
		title TEXT NOT NULL,
		stage TEXT NOT NULL,
		fail_count INTEGER NOT NULL DEFAULT 0,
		contract_commits TEXT NOT NULL DEFAULT '[]',
		test_commands TEXT NOT NULL DEFAULT '[]',
		created_at INTEGER NOT NULL,
		updated_at INTEGER NOT NULL,
		PRIMARY KEY (run_id, id)
	);
	CREATE TABLE stage_changes (
		seq INTEGER PRIMARY KEY AUTOINCREMENT,
		run_id TEXT NOT NULL REFERENCES runs (id),
		ticket_id TEXT NOT NULL DEFAULT '',
		event TEXT NOT NULL,
		from_stage TEXT NOT NULL,
		to_stage TEXT NOT NULL,
		applied INTEGER NOT NULL,
		reason TEXT NOT NULL DEFAULT '',
		actor_kind TEXT NOT NULL,
		actor_id TEXT NOT NULL,
		at INTEGER NOT NULL
	);
	CREATE INDEX stage_changes_by_run ON stage_changes (run_id, applied, seq);
	CREATE TABLE run_checks (
		seq INTEGER PRIMARY KEY AUTOINCREMENT,
		run_id TEXT NOT NULL REFERENCES runs (id),
		execution_id TEXT NOT NULL REFERENCES executions (id),
		name TEXT NOT NULL,
		command TEXT NOT NULL,
		exit_status INTEGER NOT NULL,
		passed INTEGER NOT NULL,
		started_at INTEGER NOT NULL,
		duration_ms INTEGER NOT NULL,
		head_commit TEXT NOT NULL,
		clean INTEGER NOT NULL,
		at INTEGER NOT NULL
	);
	CREATE INDEX run_checks_by_run ON run_checks (run_id, head_commit, seq);
	CREATE TABLE would_refuse (
		seq INTEGER PRIMARY KEY AUTOINCREMENT,
		run_id TEXT NOT NULL REFERENCES runs (id),
		execution_id TEXT NOT NULL,
		head_commit TEXT NOT NULL,
		open_tickets TEXT NOT NULL,
		no_check_passed INTEGER NOT NULL,
		at INTEGER NOT NULL
	);
	CREATE INDEX would_refuse_by_run ON would_refuse (run_id, seq);`,

	`ALTER TABLE runs ADD COLUMN last_event_at INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE runs ADD COLUMN last_event_estimated INTEGER NOT NULL DEFAULT 0;
	UPDATE runs SET last_event_estimated = 1, last_event_at = MAX(created_at, COALESCE(closed_at, 0),
		COALESCE((SELECT MAX(MAX(COALESCE(e.started_at, 0), COALESCE(e.ended_at, 0), COALESCE(e.ready_at, 0)))
			FROM executions e WHERE e.run_id = runs.id), 0),
		COALESCE((SELECT MAX(m.accepted_at) FROM messages m WHERE m.run_id = runs.id), 0),
		COALESCE((SELECT MAX(c.first_at) FROM run_counts c WHERE c.run_id = runs.id), 0));
	CREATE INDEX runs_by_last_event ON runs (organization_id, last_event_at, state);
	CREATE INDEX runs_open_by_last_event ON runs (organization_id, last_event_at, state) WHERE closed_at IS NULL;`,

	`CREATE TABLE run_events (
		run_id TEXT NOT NULL REFERENCES runs (id),
		seq INTEGER NOT NULL,
		body TEXT NOT NULL,
		PRIMARY KEY (run_id, seq)
	) WITHOUT ROWID;
	ALTER TABLE executions ADD COLUMN reported_at INTEGER;
	ALTER TABLE executions ADD COLUMN report_session_id TEXT NOT NULL DEFAULT '';
	UPDATE executions SET report_session_id = (SELECT session_id FROM run_sessions s WHERE s.run_id = executions.run_id)
		WHERE report_outcome != '' AND (SELECT COUNT(*) FROM run_sessions s WHERE s.run_id = executions.run_id) = 1;`,

	`CREATE TABLE pr_outcomes (
		run_id TEXT PRIMARY KEY REFERENCES runs (id),
		pr_id INTEGER NOT NULL,
		outcome TEXT NOT NULL,
		recorded_at INTEGER NOT NULL,
		opened_at INTEGER,
		decided_at INTEGER,
		people_commits INTEGER,
		merge_commit TEXT NOT NULL DEFAULT '',
		base_branch TEXT NOT NULL DEFAULT '',
		facts_final INTEGER NOT NULL DEFAULT 0,
		revert_state TEXT NOT NULL,
		revert_commit TEXT NOT NULL DEFAULT '',
		revert_at INTEGER,
		next_at INTEGER,
		failing_since INTEGER
	);
	CREATE INDEX pr_outcomes_due ON pr_outcomes (next_at) WHERE next_at IS NOT NULL;`,

	`ALTER TABLE would_refuse ADD COLUMN review TEXT;`,

	`ALTER TABLE would_refuse ADD COLUMN refused INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE factory_settings ADD COLUMN pr_gate TEXT NOT NULL DEFAULT 'record';`,
	`CREATE TABLE subagents (
		id INTEGER PRIMARY KEY,
		run_id TEXT NOT NULL REFERENCES runs (id),
		execution_id TEXT NOT NULL,
		tool_use_id TEXT,
		agent_id TEXT,
		description TEXT NOT NULL,
		agent_type TEXT NOT NULL,
		asked_model TEXT NOT NULL,
		model TEXT NOT NULL,
		ticket_id TEXT NOT NULL,
		role TEXT NOT NULL,
		first_at INTEGER NOT NULL,
		last_start_at INTEGER,
		last_stop_at INTEGER,
		UNIQUE (run_id, tool_use_id),
		UNIQUE (run_id, agent_id)
	);`,
}

type store struct {
	db            *sql.DB
	sealer        *sealer
	sendWake      chan struct{}
	writeBackWake chan struct{}
	vmWake        chan struct{}
	waitAtLimit   bool
	diskKeep      time.Duration
	vmSSH         string
	log           *slog.Logger
}

var errNotFound = errors.New("not found")

func openStore(path string, key []byte) (*store, error) {
	db, err := sql.Open("sqlite3", "file:"+path+"?_journal_mode=WAL&_busy_timeout=5000&_foreign_keys=on&_txlock=immediate")
	if err != nil {
		return nil, err
	}
	s, err := newSealer(key)
	if err == nil {
		err = migrate(db)
		if err != nil {
			err = fmt.Errorf("open the database %s: %w", path, err)
		}
	}
	if err == nil {
		err = checkKey(db, s)
	}
	if err != nil {
		db.Close()
		return nil, err
	}
	return &store{db: db, sealer: s, sendWake: make(chan struct{}, 1), writeBackWake: make(chan struct{}, 1),
		vmWake: make(chan struct{}, 1), log: slog.Default()}, nil
}

func migrate(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var version int
	if err := tx.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		return err
	}
	if version > len(migrations) {
		return fmt.Errorf("the database is from a newer Dispatcher (schema %d, this one knows %d)", version, len(migrations))
	}
	for i := version; i < len(migrations); i++ {
		if _, err := tx.Exec(migrations[i]); err != nil {
			return fmt.Errorf("schema step %d: %w", i+1, err)
		}
	}
	if _, err := tx.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, len(migrations))); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *store) close() error { return s.db.Close() }

type storedRun struct {
	dispatcherapi.Run
	organizationID                           string
	projectID                                string
	repository, folder, baseBranch, trigger  string
	taskList                                 bool
	dedupeKey                                string
	scheduleID                               string
	firedAt                                  time.Time
	ticketConnectionID, ticketID, ticketEdit string
	takeOverBy                               actor
	vm                                       string
	fresh                                    bool
}

func (s *store) insertRun(r storedRun) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := insertRun(tx, r); err != nil {
		return err
	}
	return s.commit(tx)
}

func insertRun(tx *sql.Tx, r storedRun) (bool, error) {
	var firedAt *int64
	if r.scheduleID != "" {
		at := r.firedAt.UnixMicro()
		firedAt = &at
	}
	var scheduledBy dispatcherapi.Person
	if r.ScheduledBy != nil {
		scheduledBy = *r.ScheduledBy
	}
	var attributes []byte
	if len(r.Attributes) > 0 {
		var err error
		if attributes, err = json.Marshal(r.Attributes); err != nil {
			return false, err
		}
	}
	result, err := tx.Exec(`INSERT INTO runs (id, organization_id, organization_slug, project, project_id, prompt, state,
		started_by_kind, started_by_id, started_by_name, created_at, repository, folder, base_branch, trigger_kind,
		schedule_id, fired_at, scheduled_by_id, scheduled_by_name, title, link, attributes, dedupe_key,
		ticket_connection_id, ticket_id, ticket_edit, reason, take_over_by_id, take_over_by_name, kind, machine_kind, fresh, task_list,
		model, effort)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (schedule_id, fired_at) WHERE schedule_id != '' DO NOTHING`,
		r.ID, r.organizationID, r.Organization, r.Project, r.projectID, r.Prompt, r.State, r.StartedBy.Kind,
		r.StartedBy.ID, r.StartedBy.Name, r.CreatedAt.UnixMicro(), r.repository, r.folder, r.baseBranch, r.trigger,
		r.scheduleID, firedAt, scheduledBy.ID, scheduledBy.Name, r.Title, r.Link, string(attributes), r.dedupeKey,
		r.ticketConnectionID, r.ticketID, r.ticketEdit, r.Reason, r.takeOverBy.id, r.takeOverBy.name,
		cmp.Or(r.Kind, dispatcherapi.RunTask), r.MachineKind, r.fresh, r.taskList, r.Model, r.Effort)
	if err != nil {
		return false, err
	}
	if n, err := result.RowsAffected(); err != nil || n == 0 {
		return false, err
	}
	if r.vm != "" {
		if err := setRunVM(tx, r.ID, r.vm); err != nil {
			return false, err
		}
	}
	for _, kind := range []string{eventCreated, eventQueued} {
		if err := recordEvent(tx, r.CreatedAt, r.ID, kind, nil); err != nil {
			return false, err
		}
	}
	if r.takeOverBy.name != "" {
		details := r.takeOverBy.details()
		details["run.started_interactive"] = true
		if err := recordEvent(tx, r.CreatedAt, r.ID, eventTakeOver, details); err != nil {
			return false, err
		}
	}
	return true, nil
}

const runColumns = `id, organization_slug, project, prompt, state, started_by_kind, started_by_id, started_by_name,
	created_at, reason, question, summary, scheduled_by_id, scheduled_by_name, title, link, attributes, pr_url, flags,
	pr_outcome, closed_at, kind, machine_kind, base_branch, model, effort`

func scanRun(row interface{ Scan(...any) error }) (dispatcherapi.Run, error) {
	var r dispatcherapi.Run
	var created int64
	var scheduledBy dispatcherapi.Person
	var attributes, flags string
	var closed sql.NullInt64
	err := row.Scan(&r.ID, &r.Organization, &r.Project, &r.Prompt, &r.State, &r.StartedBy.Kind, &r.StartedBy.ID,
		&r.StartedBy.Name, &created, &r.Reason, &r.Question, &r.Summary, &scheduledBy.ID, &scheduledBy.Name,
		&r.Title, &r.Link, &attributes, &r.PRURL, &flags, &r.PROutcome, &closed, &r.Kind, &r.MachineKind, &r.BaseBranch,
		&r.Model, &r.Effort)
	if err != nil {
		return r, err
	}
	r.Flags = runFlags(r.State, flags)
	r.CreatedAt = time.UnixMicro(created).UTC()
	if closed.Valid {
		at := time.UnixMicro(closed.Int64).UTC()
		r.ClosedAt = &at
	}
	if scheduledBy.ID != "" {
		r.ScheduledBy = &scheduledBy
	}
	if r.Title == "" {
		r.Title = title(r.Prompt)
	}
	if attributes != "" {
		err = json.Unmarshal([]byte(attributes), &r.Attributes)
	}
	return r, err
}

func (s *store) run(organizationID, id string) (dispatcherapi.Run, error) {
	r, err := scanRun(s.db.QueryRow(`SELECT `+runColumns+` FROM runs WHERE organization_id = ? AND id = ?`,
		organizationID, id))
	if errors.Is(err, sql.ErrNoRows) {
		return r, errNotFound
	}
	return r, err
}

func (s *store) runWithExecutions(organizationID, id string, at time.Time) (dispatcherapi.Run, error) {
	return s.readRun(organizationID, id, at, false, false)
}

func (s *store) readRun(organizationID, id string, at time.Time, board, detail bool) (dispatcherapi.Run, error) {
	ctx := context.Background()
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return dispatcherapi.Run{}, err
	}
	defer conn.Close()
	// BEGIN DEFERRED takes no write lock (the database's default is
	// IMMEDIATE), and its first read fixes the snapshot of each read.
	if _, err := conn.ExecContext(ctx, "BEGIN DEFERRED"); err != nil {
		return dispatcherapi.Run{}, err
	}
	defer func() { _, _ = conn.ExecContext(ctx, "ROLLBACK") }()
	r, err := scanRun(conn.QueryRowContext(ctx, `SELECT `+runColumns+` FROM runs WHERE organization_id = ? AND id = ?`,
		organizationID, id))
	if errors.Is(err, sql.ErrNoRows) {
		return r, errNotFound
	}
	if err != nil {
		return r, err
	}
	if r.Executions, err = executionsIn(ctx, conn, r.ID, s.vmSSH); err != nil {
		return r, err
	}
	if r.StartSteps, err = startStepsIn(ctx, conn, r); err != nil {
		return r, err
	}
	if r.DataDisk, err = dataDiskOf(ctx, conn, r.ID, at, s.keep()); err != nil {
		return r, err
	}
	if board {
		if err := boardIn(ctx, connReader{conn}, &r); err != nil {
			return r, err
		}
	}
	if detail {
		r.Detail, err = detailIn(ctx, conn, organizationID, r.ID)
	}
	return r, err
}

func (s *store) runs(organizationID string, limit int) ([]dispatcherapi.Run, error) {
	return s.queryRuns(`SELECT `+runColumns+` FROM runs WHERE organization_id = ?
		ORDER BY created_at DESC, id DESC LIMIT ?`, organizationID, limit)
}

func (s *store) activeRuns(organizationID, personID string, limit int) ([]dispatcherapi.Run, error) {
	const holds = `EXISTS (SELECT 1 FROM executions e WHERE e.run_id = runs.id AND e.taken_over_by_id = ?
		AND e.state != ?)`
	return s.queryRuns(`SELECT `+runColumns+` FROM runs WHERE organization_id = ?
		AND `+activeRunSQL(dispatcherapi.StateTakenOver)+`
		AND ((started_by_kind = '' AND started_by_id = ?) OR `+holds+`) AND (state != ? OR `+holds+`)
		ORDER BY created_at DESC, id DESC LIMIT ?`,
		slices.Concat([]any{organizationID}, activeRunArgs(dispatcherapi.StateTakenOver),
			[]any{personID, personID, dispatcherapi.ExecutionEnded, dispatcherapi.StateTakenOver, personID,
				dispatcherapi.ExecutionEnded, limit})...)
}

func (s *store) queryRuns(query string, args ...any) ([]dispatcherapi.Run, error) {
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	runs := []dispatcherapi.Run{}
	for rows.Next() {
		r, err := scanRun(rows)
		if err != nil {
			return nil, err
		}
		runs = append(runs, r)
	}
	return runs, rows.Err()
}

package dispatcher

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	_ "github.com/mattn/go-sqlite3"

	"github.com/solidtrace/cli/dispatcherapi"
)

// migrations are the database's schema steps, in order. PRAGMA user_version
// is the count of steps that the database has. Add steps at the end only.
var migrations = []string{
	// organization_slug is the slug when the Run started; it is data only.
	// The API gives the current slug from the token check.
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
	// meta holds the key check. A connection's token is sealed (see
	// sealer). factory_settings are keyed by the SolidTrace Project id;
	// project_slug is the slug that SolidTrace last gave for it.
	// orphaned_at is set when a trigger found no such Project.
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
	// session_id is the Run's Agent session id, set at its first
	// Execution. An Execution's workload is the Runner's name of the
	// workload that runs its wrapper (Runner.Dispatch). report_* is the last valid
	// report of the Execution.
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
	// seq is the count of the Run's run events (run.seq). repository,
	// folder and base_branch are the Factory settings when the Run
	// started; trigger_kind is what started it. outbox holds the run
	// events and warning Logs that SolidTrace does not have yet, oldest
	// first; each body is one Log as JSON.
	`ALTER TABLE runs ADD COLUMN seq INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE runs ADD COLUMN repository TEXT NOT NULL DEFAULT '';
	ALTER TABLE runs ADD COLUMN folder TEXT NOT NULL DEFAULT '';
	ALTER TABLE runs ADD COLUMN base_branch TEXT NOT NULL DEFAULT '';
	ALTER TABLE runs ADD COLUMN trigger_kind TEXT NOT NULL DEFAULT '';
	CREATE TABLE outbox (id INTEGER PRIMARY KEY AUTOINCREMENT, body BLOB NOT NULL);`,
	// background_tasks_killed is the count of the agent's background
	// tasks that the end of the Execution killed.
	`ALTER TABLE executions ADD COLUMN background_tasks_killed INTEGER NOT NULL DEFAULT 0;`,
	// run_sessions are the Agent session ids of each Run: the first one,
	// and each one that a wrapper saw later (a /clear). An id belongs to
	// one Run. execution_tokens are the child tokens that the Dispatcher
	// made for each Execution; it revokes them at the Execution's end.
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
	// A connection's webhook_secret is sealed (see sealer); last_webhook_at
	// is the time of its last verified webhook. organization_slug is the
	// slug when an Admin last saved the connection; it is data only, for
	// the warnings. webhook_deliveries are the delivery ids of the last 7
	// days, for the dedupe.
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
	// schedules start Runs of a Project at the fire times of their cron
	// expressions. next_at is the next fire time (NULL while paused).
	// organization_slug is the slug when the schedule was made (data
	// only). A Run that a schedule started has started_by_kind schedule,
	// the schedule as started_by_*, its fire time as fired_at (each fire
	// time gives at most one Run), and the member who made the schedule
	// as scheduled_by_*. started_by_kind '' is a person.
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
	// commands are what the Dispatcher tells the wrapper of an Execution,
	// which takes them with its long poll. total_limit is the Execution's
	// total limit in seconds, set at its task call; the backstop reads it.
	`CREATE TABLE commands (
		seq INTEGER PRIMARY KEY AUTOINCREMENT,
		execution_id TEXT NOT NULL REFERENCES executions (id),
		kind TEXT NOT NULL,
		created_at INTEGER NOT NULL
	);
	CREATE INDEX commands_by_execution ON commands (execution_id, seq);
	ALTER TABLE executions ADD COLUMN total_limit INTEGER NOT NULL DEFAULT 0;`,
	// senders start Runs with the generic webhook. A sender's secret is
	// sealed (see sealer); projects is a JSON array of {id, slug}, the
	// Projects that it can start Runs in ('' is each Project).
	// sender_deliveries are the delivery ids and signatures of the last 7
	// days, with the Run that each one gave. A Run that a sender started
	// has started_by_kind sender and the sender as started_by_*; title,
	// link, attributes (a JSON object or '') and dedupe_key are what its
	// trigger gave.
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
	// A Run that a tracker ticket started has started_by_kind tracker (the
	// tracker user who set the ready status) and the page of the ticket as
	// its link. ticket_* is the tracker ticket that started the Run, and its
	// edit. A connection's ready_status and
	// routing_field are its tracker settings ('' is the kind's default).
	// routes send a tracker connection's tickets to a Project. A
	// ticket_notice is the last edit of a ticket that got the "no route"
	// comment or warning.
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
	// The Run's PR (ticket 35): its id on the forge (0 = none) and its
	// link.
	`ALTER TABLE runs ADD COLUMN pr_id INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE runs ADD COLUMN pr_url TEXT NOT NULL DEFAULT '';`,
	// factory_file is the factory file that the Dispatcher read from the
	// default branch at the Execution's dispatch, as JSON ('' is the
	// defaults). repository_hosts are the extra allowed hosts of the last
	// factory file read for each repository and Project folder (a JSON
	// list), for the Squid allowlist. Two Projects can name one repository
	// with different folders, and the file of each folder can differ.
	`ALTER TABLE executions ADD COLUMN factory_file TEXT NOT NULL DEFAULT '';
	CREATE TABLE repository_hosts (
		repository TEXT NOT NULL,
		folder TEXT NOT NULL,
		hosts TEXT NOT NULL,
		read_at INTEGER NOT NULL,
		PRIMARY KEY (repository, folder)
	);`,
	// The report's Evidence (ticket 36): the checks and the Evidence
	// paths as JSON lists, and the delivered-message counter. flags are
	// the flags of a done Run (a JSON list), set when its Execution ends.
	`ALTER TABLE executions ADD COLUMN report_checks TEXT NOT NULL DEFAULT '';
	ALTER TABLE executions ADD COLUMN report_evidence TEXT NOT NULL DEFAULT '';
	ALTER TABLE executions ADD COLUMN report_delivered INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE runs ADD COLUMN flags TEXT NOT NULL DEFAULT '';`,
	// The close of a Run (ticket 45): closed_at (NULL while the Run is not
	// closed), the outcome of its PR (merged or declined; '' while it is
	// open or when there is none), and wip_delete_due (1 until the
	// Dispatcher deleted the Run's work-in-progress ref, or gave up).
	`ALTER TABLE runs ADD COLUMN closed_at INTEGER;
	ALTER TABLE runs ADD COLUMN pr_outcome TEXT NOT NULL DEFAULT '';
	ALTER TABLE runs ADD COLUMN wip_delete_due INTEGER NOT NULL DEFAULT 0;
	CREATE INDEX runs_not_closed ON runs (state) WHERE closed_at IS NULL;
	CREATE INDEX runs_wip_delete_due ON runs (closed_at) WHERE wip_delete_due = 1;`,
	// A Notion connection's notion_database is the id of its database.
	`ALTER TABLE connections ADD COLUMN notion_database TEXT NOT NULL DEFAULT '';`,
	// The write-back (ticket 73). A connection's working_status,
	// review_status and waiting_status are its tracker settings ('' is the
	// kind's default). ticket_writes is the outbox of the write-back to
	// the tickets of tracker Runs: each row is one step, with the status
	// to set ('' is none: working, review or waiting, whose names the
	// sender reads from the connection's settings at the send) and
	// whether it posts the step's comment. text is the summary, the
	// question or the reason of the step. status_set and sent_at record
	// what the sender did; a row that the sender gave up has sent_at and
	// gave_up 1.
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
	// accounts is the pool of subscription accounts (the Credential
	// source). A token is sealed with the purpose "account <name>".
	// limited_until is the reset time of an account at its usage limit.
	// An Execution's account is the name of the account that it got.
	`CREATE TABLE accounts (
		name TEXT PRIMARY KEY,
		token BLOB NOT NULL,
		added_at INTEGER NOT NULL,
		limited_until INTEGER
	);
	ALTER TABLE executions ADD COLUMN account TEXT NOT NULL DEFAULT '';
	CREATE INDEX executions_by_account ON executions (account, state);`,
	// messages are the messages to Runs. id is the uuid that the wrapper
	// writes; execution_id is the Execution that has the message now (''
	// is none: the Run keeps it for its next Execution), with in_task 1
	// when that Execution's task call gave it. sends counts the
	// Executions that got it. A message command (commands.message_id)
	// gives a message to a running Execution. end_agreed is 1 after the
	// wrapper's compare-and-end call agreed: the Execution gets no more
	// messages.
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
	// report_cause is the cause report of the Execution's last valid
	// report: an Issue or a Monitor Run's ('' is none).
	`ALTER TABLE executions ADD COLUMN report_cause TEXT NOT NULL DEFAULT '';`,
	// pr_comments are the comments on a Run's PR that the Dispatcher read
	// for the Run, with the edit that it read (Bitbucket's updated_on): a
	// comment goes to the Run one time, and again after an edit.
	// closed_answer_at is the time of the last answer comment on the PR
	// of a Closed Run (0 is none): at most one in a day.
	`CREATE TABLE pr_comments (
		run_id TEXT NOT NULL REFERENCES runs (id),
		comment_id INTEGER NOT NULL,
		edit TEXT NOT NULL,
		read_at INTEGER NOT NULL,
		PRIMARY KEY (run_id, comment_id)
	);
	ALTER TABLE runs ADD COLUMN closed_answer_at INTEGER NOT NULL DEFAULT 0;`,
	// ticket_comments are the trigger comments on tickets that the
	// Dispatcher read, by the connection and the comment's id, with the
	// edit that it read: a comment goes to a Run one time, and again
	// after an edit. run_id is the Run that it was for.
	`CREATE TABLE ticket_comments (
		connection_id TEXT NOT NULL,
		comment_id TEXT NOT NULL,
		ticket_id TEXT NOT NULL,
		run_id TEXT NOT NULL,
		edit TEXT NOT NULL,
		read_at INTEGER NOT NULL,
		PRIMARY KEY (connection_id, comment_id)
	);`,
	// next_account is the account that a switch (the automatic one at a
	// usage limit, or a person's) chose for the Run's next Execution (''
	// is none). The next Execution clears it.
	`ALTER TABLE runs ADD COLUMN next_account TEXT NOT NULL DEFAULT '';`,
	// The take-over (ticket 61). form is '' (headless) or 'interactive'.
	// vm and attach are what the wrapper's task call gave: the machine,
	// and the command that attaches a person to a take-over there.
	// taken_over_* is the person who took the Run over, and after the
	// headless Execution that the take-over Execution follows in the same
	// allocation (same workload).
	`ALTER TABLE executions ADD COLUMN form TEXT NOT NULL DEFAULT '';
	ALTER TABLE executions ADD COLUMN vm TEXT NOT NULL DEFAULT '';
	ALTER TABLE executions ADD COLUMN attach TEXT NOT NULL DEFAULT '';
	ALTER TABLE executions ADD COLUMN taken_over_by_id TEXT NOT NULL DEFAULT '';
	ALTER TABLE executions ADD COLUMN taken_over_by_name TEXT NOT NULL DEFAULT '';
	ALTER TABLE executions ADD COLUMN after_execution TEXT NOT NULL DEFAULT '';
	CREATE INDEX executions_by_workload ON executions (workload, state);`,
	// placed_at is when the Runner first said that the Execution has a
	// machine (Nomad placed it). wait_warned_at is when the Dispatcher
	// wrote the warning Log for an Execution that waited too long for
	// one: at most one for each Execution.
	`ALTER TABLE executions ADD COLUMN placed_at INTEGER;
	ALTER TABLE executions ADD COLUMN wait_warned_at INTEGER;`,
	// The restart after a lost machine (ticket 66). machine_lost is why
	// the Execution's machine went: preempted, machine stopped or machine
	// lost ('' is an Execution that ended for another reason).
	`ALTER TABLE executions ADD COLUMN machine_lost TEXT NOT NULL DEFAULT '';`,
	// The closing totals (ticket 84). run_counts counts the run events of
	// each Run by what they count as (see countsOf), with the time of the
	// first one.
	`CREATE TABLE run_counts (
		run_id TEXT NOT NULL,
		name TEXT NOT NULL,
		n INTEGER NOT NULL,
		first_at INTEGER NOT NULL,
		PRIMARY KEY (run_id, name)
	) WITHOUT ROWID;`,
	// The take-over of a Run with no live Execution (ticket 62):
	// take_over_by_* is the person whose take-over queued the Run ('' is
	// none). The Run's next Execution is then in the interactive form,
	// and its start clears them.
	`ALTER TABLE runs ADD COLUMN take_over_by_id TEXT NOT NULL DEFAULT '';
	ALTER TABLE runs ADD COLUMN take_over_by_name TEXT NOT NULL DEFAULT '';`,
	// lost_restarted is 1 when the lost machine of the Execution queued
	// its Run again by itself (a restart). A lost machine with no restart
	// ends the count of lost machines in a row: only a person continues
	// that Run.
	`ALTER TABLE executions ADD COLUMN lost_restarted INTEGER NOT NULL DEFAULT 0;`,

	// The sender of a 'Factory' Integration (deferred ticket 06): only its
	// deliveries can have the attributes of an Issue or a Monitor Run.
	`ALTER TABLE senders ADD COLUMN factory INTEGER NOT NULL DEFAULT 0;`,

	// The Factory memory: each version of each memory file of a Project.
	// A delete is a version with text NULL and hash ''. writer_kind is run
	// (writer_run and writer_execution) or person (writer_user_*).
	// base_version is the version that the writer started from (0 is
	// none). two_writers is the mark of two writers, set at the write.
	// text is the last column, so that a read of the other columns does
	// not read the text. Nothing changes a row.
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

	// wrapper_version is the version that the Execution's wrapper gave
	// in its task call. A wrapper from before the hand-back gives none
	// (knowsHandBack).
	`ALTER TABLE executions ADD COLUMN wrapper_version TEXT NOT NULL DEFAULT '';`,

	// idle_limit is 1 on the hand-back command of the wrapper's idle call
	// (dispatcherapi.Command.IdleLimit).
	`ALTER TABLE commands ADD COLUMN idle_limit INTEGER NOT NULL DEFAULT 0;`,

	// not_saved is why the end of the Execution possibly did not save its
	// work: notSavedFailed or notSavedNoEndCall ('' is an Execution that
	// saved it, or had none).
	`ALTER TABLE executions ADD COLUMN not_saved TEXT NOT NULL DEFAULT '';`,

	// task_list is 1 when the Project's Runs tell their agents to keep a
	// list of their Agent tasks. A Run copies it from the Factory settings
	// when it starts, as it copies repository, folder and base_branch.
	`ALTER TABLE factory_settings ADD COLUMN task_list INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE runs ADD COLUMN task_list INTEGER NOT NULL DEFAULT 0;`,

	// The dev environments: kind is task or environment
	// (dispatcherapi.RunKind), and machine_kind is the environment machine
	// kind that the person selected ('' for a task Run). The index serves
	// the count of the environments of a kind at each start.
	`ALTER TABLE runs ADD COLUMN kind TEXT NOT NULL DEFAULT 'task';
	ALTER TABLE runs ADD COLUMN machine_kind TEXT NOT NULL DEFAULT '';
	CREATE INDEX runs_environments ON runs (machine_kind, state) WHERE kind = 'environment';`,

	// The VM of a dev environment (environmentVM): vm is its name ('' for
	// a task Run). vm_created_at and vm_deleted_at are when the operator's
	// create and delete commands exited 0 (NULL is not yet), and
	// vm_create_error and vm_delete_error are the last failure of each
	// ('' is none). The index serves the VM loop: the VMs that are not
	// deleted.
	`ALTER TABLE runs ADD COLUMN vm TEXT NOT NULL DEFAULT '';
	ALTER TABLE runs ADD COLUMN vm_created_at INTEGER;
	ALTER TABLE runs ADD COLUMN vm_create_error TEXT NOT NULL DEFAULT '';
	ALTER TABLE runs ADD COLUMN vm_deleted_at INTEGER;
	ALTER TABLE runs ADD COLUMN vm_delete_error TEXT NOT NULL DEFAULT '';
	CREATE INDEX runs_vms ON runs (id) WHERE vm != '' AND vm_deleted_at IS NULL;`,

	// ready_at is when the shell of a dev environment's Execution was
	// ready (the wrapper's step call of dispatcherapi.StepReady; NULL is
	// not yet).
	`ALTER TABLE executions ADD COLUMN ready_at INTEGER;`,

	// The person's own forge token (person_forge_tokens.go): one for each
	// person of an Organization, sealed with personTokenPurpose, with the
	// git identity of the person's commits in a dev environment. set_at
	// is when the person set it.
	`CREATE TABLE person_forge_tokens (
		organization_id TEXT NOT NULL,
		person_id TEXT NOT NULL,
		token BLOB NOT NULL,
		commit_name TEXT NOT NULL,
		commit_email TEXT NOT NULL,
		set_at INTEGER NOT NULL,
		PRIMARY KEY (organization_id, person_id)
	);`,

	// fresh is 1 for a dev environment that restores no save of an
	// earlier dev environment (environmentRestore).
	`ALTER TABLE runs ADD COLUMN fresh INTEGER NOT NULL DEFAULT 0;`,

	// saved is 1 when the Execution's end call said that it pushed a
	// work-in-progress save (dispatcherapi.ExecutionEnd.Saved).
	`ALTER TABLE executions ADD COLUMN saved INTEGER NOT NULL DEFAULT 0;`,

	// The VMs of the dev environments (vms.go): a Run can have more than
	// one, after its VM did not come back from a Spot preemption. The
	// Run's current VM is runs.vm, and each other VM of the Run is one to
	// delete. created_at and deleted_at are when the operator's create
	// and delete commands exited 0 (NULL is not yet), and create_error
	// and delete_error are the last failure of each ('' is none). The VM
	// columns of runs move to this table (setRunVM writes the two).
	// vm_lost_at is when the Run's current VM was lost (NULL: it was not),
	// while the Run waits for it to come back (waitForVMReturn).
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

	// The commit of each work-in-progress save that the wrapper of a dev
	// environment's Execution recorded before its push (recordSave): of
	// the checkout and of each submodule. A restore of a dev environment
	// accepts only a recorded commit (dispatcherapi.Restore.Saves).
	`CREATE TABLE execution_saves (
		execution_id TEXT NOT NULL,
		commit_id TEXT NOT NULL,
		PRIMARY KEY (execution_id, commit_id)
	);`,

	// The kept disks of the VMs of the dev environments (disks.go). The
	// delete of such a VM keeps its boot disk, which has the VM's name.
	// kept_at is when the delete of the VM was done. deleted_at is when the
	// operator's disk delete command exited 0 (NULL is not yet), and
	// delete_error is its last failure ('' is none). A VM that was deleted
	// before this schema step lost its disk with it: it has no row.
	// previous_disk is the kept disk that a VM mounts read only (NULL: not
	// chosen yet, '' is none), and previous_failures counts the creates of
	// the VM with that disk that failed.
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

	// What the first shell on a dev environment's VM says about the disks that it does not
	// mount (disks.go). previous_wait_since is when the create of the VM
	// first waited for the delete of a VM whose disk it is to mount (NULL:
	// it did not wait). previous_error is the error of the last create with
	// the disk that failed ('' is none). previous_skipped says which disk
	// the VM does not mount because the delete of its VM did not end in the
	// wait, and why ('' is none).
	`ALTER TABLE vms ADD COLUMN previous_wait_since INTEGER;
	ALTER TABLE vms ADD COLUMN previous_error TEXT NOT NULL DEFAULT '';
	ALTER TABLE vms ADD COLUMN previous_skipped TEXT NOT NULL DEFAULT '';`,

	// Evidence files became Artifacts: the report's paths under artifacts/.
	`ALTER TABLE executions RENAME COLUMN report_evidence TO report_artifacts;`,

	// The Run secrets of each Project (run_secrets.go), by the SolidTrace
	// Project id. value is sealed with runSecretPurpose. set_at is when an
	// Admin set it, and set_by_name is that Admin's email.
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
}

// store is the Dispatcher's SQLite database.
type store struct {
	db     *sql.DB
	sealer *sealer
	// sendWake wakes the event sender after a commit that can hold run
	// events.
	sendWake chan struct{}
	// writeBackWake wakes the write-back loop after a commit that can hold
	// write-back steps.
	writeBackWake chan struct{}
	// vmWake wakes the VM loop after a commit that can start or end a dev
	// environment.
	vmWake chan struct{}
	// waitAtLimit is the operator's AtAccountLimitWait: a Run stays on
	// its account, and waits for its reset time.
	waitAtLimit bool
	// diskKeep is the operator's EnvironmentDiskKeep (keep).
	diskKeep time.Duration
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
		vmWake: make(chan struct{}, 1)}, nil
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

// storedRun is a Run with the Organization id that scopes it.
type storedRun struct {
	dispatcherapi.Run
	organizationID string
	// projectID is the SolidTrace Project id of the Run's Factory
	// settings. The Run's Project is its slug when the Run started.
	projectID string
	// repository, folder, baseBranch and taskList are of the Factory
	// settings when the Run started; trigger is the trigger kind.
	repository, folder, baseBranch, trigger string
	taskList                                bool
	// dedupeKey is the dedupe_key of a sender's delivery ("" is none).
	dedupeKey string
	// scheduleID and firedAt are the schedule that started the Run and
	// its fire time ("" and zero for another trigger).
	scheduleID string
	firedAt    time.Time
	// ticketConnectionID, ticketID and ticketEdit are the tracker ticket
	// that started the Run, and its edit ("" for another trigger).
	ticketConnectionID, ticketID, ticketEdit string
	// takeOverBy is the person of an interactive start (zero for a Run
	// that starts headless): insertRun writes them to take_over_by_*, as a
	// take-over of a Run with no live Execution does, so the Run's first
	// Execution is their take-over.
	takeOverBy actor
	// vm is the VM of a dev environment ("" for a task Run).
	vm string
	// fresh is true for a dev environment that restores no save of an
	// earlier dev environment.
	fresh bool
}

// insertRun adds a queued Run, with its created and queued events at its
// CreatedAt.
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

// insertRun adds a queued Run in tx, with its created and queued events.
// Its Title is the title that the trigger gave ("" is the first line of
// the prompt). It adds nothing and returns false when the Run's schedule
// has a Run for the same fire time.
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
		ticket_connection_id, ticket_id, ticket_edit, reason, take_over_by_id, take_over_by_name, kind, machine_kind, fresh, task_list)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (schedule_id, fired_at) WHERE schedule_id != '' DO NOTHING`,
		r.ID, r.organizationID, r.Organization, r.Project, r.projectID, r.Prompt, r.State, r.StartedBy.Kind,
		r.StartedBy.ID, r.StartedBy.Name, r.CreatedAt.UnixMicro(), r.repository, r.folder, r.baseBranch, r.trigger,
		r.scheduleID, firedAt, scheduledBy.ID, scheduledBy.Name, r.Title, r.Link, string(attributes), r.dedupeKey,
		r.ticketConnectionID, r.ticketID, r.ticketEdit, r.Reason, r.takeOverBy.id, r.takeOverBy.name,
		cmp.Or(r.Kind, dispatcherapi.RunTask), r.MachineKind, r.fresh, r.taskList)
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
	pr_outcome, closed_at, kind, machine_kind, base_branch`

func scanRun(row interface{ Scan(...any) error }) (dispatcherapi.Run, error) {
	var r dispatcherapi.Run
	var created int64
	var scheduledBy dispatcherapi.Person
	var attributes, flags string
	var closed sql.NullInt64
	err := row.Scan(&r.ID, &r.Organization, &r.Project, &r.Prompt, &r.State, &r.StartedBy.Kind, &r.StartedBy.ID,
		&r.StartedBy.Name, &created, &r.Reason, &r.Question, &r.Summary, &scheduledBy.ID, &scheduledBy.Name,
		&r.Title, &r.Link, &attributes, &r.PRURL, &flags, &r.PROutcome, &closed, &r.Kind, &r.MachineKind, &r.BaseBranch)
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

// run reads one Run of the Organization.
func (s *store) run(organizationID, id string) (dispatcherapi.Run, error) {
	r, err := scanRun(s.db.QueryRow(`SELECT `+runColumns+` FROM runs WHERE organization_id = ? AND id = ?`,
		organizationID, id))
	if errors.Is(err, sql.ErrNoRows) {
		return r, errNotFound
	}
	return r, err
}

// runWithExecutions reads one Run of the Organization and its Executions in
// one read transaction. With two reads, a take-over that starts between them
// gives a queued Run with a running take-over Execution.
func (s *store) runWithExecutions(organizationID, id string) (dispatcherapi.Run, error) {
	ctx := context.Background()
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return dispatcherapi.Run{}, err
	}
	defer conn.Close()
	// BEGIN DEFERRED takes no write lock (the database's default is
	// IMMEDIATE), and its first read fixes the snapshot of both reads.
	if _, err := conn.ExecContext(ctx, "BEGIN DEFERRED"); err != nil {
		return dispatcherapi.Run{}, err
	}
	defer func() { _, _ = conn.ExecContext(ctx, "ROLLBACK") }() // a read transaction has nothing to keep
	r, err := scanRun(conn.QueryRowContext(ctx, `SELECT `+runColumns+` FROM runs WHERE organization_id = ? AND id = ?`,
		organizationID, id))
	if errors.Is(err, sql.ErrNoRows) {
		return r, errNotFound
	}
	if err != nil {
		return r, err
	}
	r.Executions, err = executionsIn(ctx, conn, r.ID)
	return r, err
}

// runs reads the Organization's newest Runs, at most limit.
func (s *store) runs(organizationID string, limit int) ([]dispatcherapi.Run, error) {
	rows, err := s.db.Query(`SELECT `+runColumns+` FROM runs WHERE organization_id = ?
		ORDER BY created_at DESC, id DESC LIMIT ?`, organizationID, limit)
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

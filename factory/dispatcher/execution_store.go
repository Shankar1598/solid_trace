package dispatcher

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
)

var errEnded = errors.New("the Execution has ended")

type storedExecution struct {
	id, runID, organizationID, projectID string
	workload                             string
	state                                string
	account                              string
	form                                 string
	follows                              string
	kind                                 dispatcherapi.RunKind
	// vm and zone name the machine of the wrapper that calls: the
	// wrapper middleware sets them from the Runner.
	vm, zone string
}

func (e storedExecution) interactive() bool { return e.form == dispatcherapi.FormInteractive }

func (s *store) queuedRuns() ([]string, error) {
	rows, err := s.db.Query(`SELECT r.id FROM runs r WHERE r.state = ? AND r.closed_at IS NULL AND r.pr_outcome = ''
		AND NOT EXISTS
		(SELECT 1 FROM executions e WHERE e.run_id = r.id AND e.state != ?) ORDER BY r.created_at, r.id`,
		dispatcherapi.StateQueued, dispatcherapi.ExecutionEnded)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (s *store) addExecution(runID, id string, at time.Time) (bool, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var free bool
	var kind dispatcherapi.RunKind
	err = tx.QueryRow(`SELECT r.state = ? AND r.closed_at IS NULL AND r.pr_outcome = '' AND NOT EXISTS
		(SELECT 1 FROM executions e WHERE e.run_id = r.id AND e.state != ?), r.kind FROM runs r WHERE r.id = ?`,
		dispatcherapi.StateQueued, dispatcherapi.ExecutionEnded, runID).Scan(&free, &kind)
	if err != nil || !free {
		return false, ignoreNoRows(err)
	}
	account := ""
	if kind == dispatcherapi.RunEnvironment {
		saving, err := savingEnvironment(tx, runID, at)
		if err != nil {
			return false, err
		}
		if saving != "" {
			reason := reasonWaitingForSave(saving)
			if _, err := tx.Exec(`UPDATE runs SET reason = ? WHERE id = ? AND reason != ?`, reason, runID,
				reason); err != nil {
				return false, err
			}
			return false, tx.Commit()
		}
	} else {
		var reason string
		if account, reason, err = s.accountFor(tx, runID, at); err != nil {
			return false, err
		}
		if _, err := tx.Exec(`UPDATE runs SET reason = ? WHERE id = ? AND reason != ?`, reason, runID, reason); err != nil {
			return false, err
		}
		if account == "" {
			return false, tx.Commit()
		}
	}
	reason, args := vmWaitReason()
	if _, err := tx.Exec(`UPDATE runs SET reason = `+reason+` WHERE id = ? AND vm_lost_at IS NULL`,
		append(args, runID)...); err != nil {
		return false, err
	}
	if _, err := tx.Exec(`UPDATE runs SET next_account = '' WHERE id = ?`, runID); err != nil {
		return false, err
	}
	if _, err := tx.Exec(`INSERT INTO executions (id, run_id, state, dispatched_at, account, form, taken_over_by_id,
		taken_over_by_name) SELECT ?, id, ?, ?, ?, CASE WHEN take_over_by_name != '' THEN ? ELSE '' END,
		take_over_by_id, take_over_by_name FROM runs WHERE id = ?`,
		id, dispatcherapi.ExecutionDispatched, at.UnixMicro(), account, dispatcherapi.FormInteractive, runID); err != nil {
		return false, err
	}
	details := dispatcherActor.details()
	details["execution.id"] = id
	if err := recordEvent(tx, at, runID, eventQueued, details); err != nil {
		return false, err
	}
	return true, s.commit(tx)
}

func ignoreNoRows(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	return err
}

func (s *store) setWorkload(id, workload string) error {
	_, err := s.db.Exec(`UPDATE executions SET workload = ? WHERE id = ?`, workload, id)
	return err
}

func (s *store) setFactoryFile(id, file string) error {
	_, err := s.db.Exec(`UPDATE executions SET factory_file = ? WHERE id = ?`, file, id)
	return err
}

func (s *store) factoryFile(id string) (factoryFile, error) {
	var data string
	if err := s.db.QueryRow(`SELECT factory_file FROM executions WHERE id = ?`, id).Scan(&data); err != nil {
		return factoryFile{}, err
	}
	return decodeFactoryFile(data)
}

type checkoutOfRun struct {
	organizationID, projectID, repository, folder, baseBranch string
	kind                                                      dispatcherapi.RunKind
	machineKind                                               string
	vm                                                        string
	continued                                                 bool
	keptFile                                                  string
}

func (s *store) runCheckout(runID string) (checkoutOfRun, error) {
	var c checkoutOfRun
	err := s.db.QueryRow(`SELECT organization_id, project_id, repository, folder, base_branch, kind, machine_kind, vm,
		(SELECT count(*) FROM executions e WHERE e.run_id = r.id) > 1,
		COALESCE((SELECT factory_file FROM executions e WHERE e.run_id = r.id AND factory_file != ''
			ORDER BY dispatched_at, rowid LIMIT 1), '')
		FROM runs r WHERE id = ?`, runID).Scan(&c.organizationID, &c.projectID, &c.repository, &c.folder,
		&c.baseBranch, &c.kind, &c.machineKind, &c.vm, &c.continued, &c.keptFile)
	if c.kind != dispatcherapi.RunEnvironment {
		c.continued, c.keptFile = false, ""
	}
	return c, err
}

func (s *store) setBaseBranch(runID, branch string) error {
	_, err := s.db.Exec(`UPDATE runs SET base_branch = ? WHERE id = ? AND base_branch = ''`, branch, runID)
	return err
}

func (s *store) execution(id string) (storedExecution, error) {
	var e storedExecution
	err := s.db.QueryRow(`SELECT e.id, e.run_id, r.organization_id, r.project_id, e.workload, e.state, e.account, e.form,
		e.after_execution, r.kind FROM executions e JOIN runs r ON r.id = e.run_id WHERE e.id = ?`, id).
		Scan(&e.id, &e.runID, &e.organizationID, &e.projectID, &e.workload, &e.state, &e.account, &e.form, &e.follows,
			&e.kind)
	if errors.Is(err, sql.ErrNoRows) {
		return e, errNotFound
	}
	return e, err
}

type startedRun struct {
	prompt, sessionID                       string
	project, repository, folder, baseBranch string
	organizationSlug                        string
	model, effort                           string
	taskList                                bool
	resume                                  bool
	startedAt                               time.Time
	limits                                  dispatcherapi.Limits
	messages                                []dispatcherapi.Message
	form                                    string
	cause                                   runCause
	restore                                 *dispatcherapi.Restore
	lostMachine                             *dispatcherapi.LostMachine
}

// setPlace keeps a VM and a zone only when they are dispatcherapi.PlaceName
// names: the CLI prints the VM in the person's terminal.
func (s *store) setPlace(id string, p place) error {
	if !dispatcherapi.PlaceName(p.vm) {
		p.vm = ""
	}
	if !dispatcherapi.PlaceName(p.zone) {
		p.zone = ""
	}
	_, err := s.db.Exec(`UPDATE executions SET vm = CASE WHEN ? != '' THEN ? ELSE vm END,
		zone = CASE WHEN ? != '' THEN ? ELSE zone END, run_user = CASE WHEN ? != '' THEN ? ELSE run_user END
		WHERE id = ? AND state != ?`,
		p.vm, p.vm, p.zone, p.zone, p.runUser, p.runUser, id, dispatcherapi.ExecutionEnded)
	return err
}

var totalStartSQL = `COALESCE((SELECT min(f.started_at) FROM executions f JOIN runs fr ON fr.id = f.run_id
	WHERE f.run_id = e.run_id AND fr.kind = '` + string(dispatcherapi.RunEnvironment) + `'), e.started_at)`

func (s *store) startExecution(id string, at time.Time, limits dispatcherapi.Limits, logs logsStart) (startedRun, error) {
	var run startedRun
	tx, err := s.db.Begin()
	if err != nil {
		return run, err
	}
	defer tx.Rollback()
	var runID, state, takenOverByID, takenOverByName string
	if err := tx.QueryRow(`SELECT run_id, state, form, taken_over_by_id, taken_over_by_name
		FROM executions WHERE id = ?`, id).
		Scan(&runID, &state, &run.form, &takenOverByID, &takenOverByName); err != nil {
		return run, err
	}
	interactive := run.form == dispatcherapi.FormInteractive
	switch state {
	case dispatcherapi.ExecutionEnded:
		return run, errEnded
	case dispatcherapi.ExecutionDispatched:
		if _, err := tx.Exec(`UPDATE executions SET state = ?, started_at = ?, total_limit = ?, logs_project = ?
			WHERE id = ?`, dispatcherapi.ExecutionRunning, at.UnixMicro(), int64(limits.Total()/time.Second),
			logs.project, id); err != nil {
			return run, err
		}
		if _, err := tx.Exec(`UPDATE runs SET state = ?, reason = '' WHERE id = ? AND state = ? AND NOT ?`,
			dispatcherapi.StateRunning, runID, dispatcherapi.StateQueued, interactive); err != nil {
			return run, err
		}
		if _, err := tx.Exec(`UPDATE runs SET state = ?, reason = ?, take_over_by_id = '', take_over_by_name = ''
			WHERE id = ? AND state = ? AND ?`, dispatcherapi.StateTakenOver, "taken over by "+takenOverByName, runID,
			dispatcherapi.StateQueued, interactive); err != nil {
			return run, err
		}
		if _, err := tx.Exec(`UPDATE runs SET session_id = ? WHERE id = ? AND session_id = '' AND kind != ?`,
			newSessionID(), runID, dispatcherapi.RunEnvironment); err != nil {
			return run, err
		}
		if _, err := tx.Exec(`INSERT OR IGNORE INTO run_sessions (session_id, run_id, added_at)
			SELECT session_id, id, ? FROM runs WHERE id = ? AND session_id != ''`, at.UnixMicro(), runID); err != nil {
			return run, err
		}
	}
	var started, totalStart int64
	var startedBy, attributes string
	err = tx.QueryRow(`SELECT prompt, session_id, project, repository, folder, base_branch, model, effort, task_list, organization_slug, EXISTS (SELECT 1 FROM executions e WHERE e.run_id = r.id
		AND e.id != ? AND e.started_at IS NOT NULL), (SELECT started_at FROM executions WHERE id = ?),
		(SELECT `+totalStartSQL+` FROM executions e WHERE e.id = ?),
		(SELECT total_limit FROM executions WHERE id = ?), started_by_kind, attributes FROM runs r WHERE id = ?`, id, id, id, id,
		runID).
		Scan(&run.prompt, &run.sessionID, &run.project, &run.repository, &run.folder, &run.baseBranch, &run.model, &run.effort,
			&run.taskList, &run.organizationSlug, &run.resume,
			&started,
			&totalStart, &run.limits.TotalSeconds, &startedBy, &attributes)
	if err != nil {
		return run, err
	}
	run.limits.UsedSeconds = (started - totalStart) / int64(time.Second/time.Microsecond)
	if run.cause, err = causeOf(startedBy, attributes); err != nil {
		return run, err
	}
	if run.restore, err = restoreOf(tx, runID, id); err != nil {
		return run, err
	}
	if run.lostMachine, err = lastLostMachine(tx, runID, id); err != nil {
		return run, err
	}
	run.startedAt = time.UnixMicro(started).UTC()
	run.limits.IdleSeconds = limits.IdleSeconds
	if interactive {
		run.resume = run.sessionID != ""
	} else if run.messages, err = takeKeptMessages(tx, runID, id, state == dispatcherapi.ExecutionDispatched); err != nil {
		return run, err
	}
	if state == dispatcherapi.ExecutionDispatched {
		var account string
		if err := tx.QueryRow(`SELECT account FROM executions WHERE id = ?`, id).Scan(&account); err != nil {
			return run, err
		}
		details := map[string]any{"execution.id": id, "execution.account": account}
		if interactive {
			details = actor{kind: actorPerson, id: takenOverByID, name: takenOverByName}.details()
			details["execution.id"] = id
		}
		if run.prompt != "" {
			text := run.prompt
			if run.cause.any() {
				text = run.cause.withStandingTask(text)
			}
			details["message.id"] = dispatcherapi.TaskMessageID(id)
			details["message.sha256"] = dispatcherapi.TextSHA256(text)
		}
		if logs.project != "" {
			details["logs.project"] = logs.project
		}
		if err := s.addPlaceAndCommands(tx, id, details); err != nil {
			return run, err
		}
		if err := recordEvent(tx, at, runID, eventExecutionStarted, details); err != nil {
			return run, err
		}
		if logs.notSent != "" {
			if err := recordEvent(tx, at, runID, eventLogsNotSent, map[string]any{"execution.id": id,
				"logs.reason": logs.notSent}); err != nil {
				return run, err
			}
		}
	}
	return run, s.commit(tx)
}

func (s *store) saveReport(id string, report dispatcherapi.Report, at time.Time) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var runID string
	checks, err := jsonList(report.Checks)
	if err != nil {
		return err
	}
	artifacts, err := jsonList(report.Artifacts)
	if err != nil {
		return err
	}
	err = tx.QueryRow(`UPDATE executions SET report_outcome = ?, report_summary = ?, report_question = ?,
		report_checks = ?, report_artifacts = ?, report_delivered = ?, report_cause = ?, reported_at = ?,
		report_session_id = (SELECT session_id FROM runs WHERE runs.id = executions.run_id) WHERE id = ? AND state = ?
		RETURNING run_id`,
		report.Outcome, report.Summary, report.Question, checks, artifacts, report.DeliveredMessages, report.CauseReport,
		at.UnixMicro(), id, dispatcherapi.ExecutionRunning).Scan(&runID)
	if errors.Is(err, sql.ErrNoRows) {
		return errEnded
	}
	if err != nil {
		return err
	}
	err = recordEvent(tx, at, runID, eventReport, map[string]any{"execution.id": id,
		"report.outcome": report.Outcome, "report.summary": report.Summary, "report.question": report.Question,
		"report.checks": nonNil(report.Checks), "report.artifacts": nonNil(report.Artifacts),
		"report.delivered_messages": report.DeliveredMessages, "report.cause_report": report.CauseReport})
	if err != nil {
		return err
	}
	return s.commit(tx)
}

func (s *store) endExecution(id string, end dispatcherapi.ExecutionEnd, at time.Time) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var runID, state, checks, startedBy, attributes, account, form string
	var prID int
	var report dispatcherapi.Report
	var kind dispatcherapi.RunKind
	err = tx.QueryRow(`SELECT run_id, e.state, report_outcome, report_summary, report_question, report_checks,
		report_cause, r.pr_id, r.started_by_kind, r.attributes, e.account, e.form, r.kind FROM executions e
		JOIN runs r ON r.id = e.run_id WHERE e.id = ?`, id).
		Scan(&runID, &state, &report.Outcome, &report.Summary, &report.Question, &checks, &report.CauseReport, &prID,
			&startedBy, &attributes, &account, &form, &kind)
	if err != nil {
		return err
	}
	if state != dispatcherapi.ExecutionRunning {
		return errEnded
	}
	if kind == dispatcherapi.RunEnvironment {
		if err := endEnvironmentByCall(tx, runID, id, account, end, at); err != nil {
			return err
		}
		return s.commit(tx)
	}
	last := &report
	if report.Outcome == "" {
		last = nil
	}
	from := dispatcherapi.StateRunning
	runState, reason, question, summary := outcome(last, end)
	var nextAccount string
	lost := lostReason(end.Reason)
	inARow := 0
	endReason := endCallReason(end)
	switch {
	case form == dispatcherapi.FormInteractive:
		from = dispatcherapi.StateTakenOver
		runState, reason, question, summary = takeOverOutcome(last, end)
		if lost != "" {
			runState, reason, question = dispatcherapi.StateWaitingOnPerson, reasonTakeOverEnded+lost, ""
		}
	case lost != "":
		if runState, reason, inARow, err = restart(tx, runID, id, lost); err != nil {
			return err
		}
		question, summary = "", ""
		if runState == dispatcherapi.StateQueued {
			nextAccount = account
		}
	case runState == dispatcherapi.StateWaitingOnAccountLimit:
		if runState, reason, nextAccount, err = s.atUsageLimit(tx, account, at); err != nil {
			return err
		}
	}
	returned, err := settleMessages(tx, runID, id, end.Messages, at)
	if err != nil {
		return err
	}
	queuedReason := ""
	if form == dispatcherapi.FormInteractive {
		if queuedReason, err = handBackQueues(tx, runID, id, runState, returned, at); err != nil {
			return err
		}
	}
	if queuedReason == "" && lost == "" {
		again, err := continueForMessages(tx, runID, id, from, runState, returned, at)
		if err != nil {
			return err
		}
		switch {
		case again && form == dispatcherapi.FormInteractive:
			queuedReason = reasonMessagesAfterTakeOver
		case again:
			queuedReason = reasonSentAgain
		}
	}
	if queuedReason != "" {
		runState, reason, question, summary = dispatcherapi.StateQueued, queuedReason, "", ""
	}
	if err := setEndedByCall(tx, id, endReason, end, lost, at); err != nil {
		return err
	}
	var flags string
	if runState == dispatcherapi.StateDone {
		if err := unmarshalList(checks, &report.Checks); err != nil {
			return err
		}
		cause, err := causeOf(startedBy, attributes)
		if err != nil {
			return err
		}
		if flags, err = jsonList(cause.doneFlags(report, prID)); err != nil {
			return err
		}
	}
	res, err := tx.Exec(`UPDATE runs SET state = ?, reason = ?, question = ?, summary = ?, flags = ?, next_account = ?
		WHERE id = ? AND state = ?`,
		runState, reason, question, summary, flags, nextAccount, runID, from)
	if err != nil {
		return err
	}
	changed, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if changed == 0 {
		nextAccount = ""
	}
	restarted := form != dispatcherapi.FormInteractive && lost != "" && changed > 0 &&
		runState == dispatcherapi.StateQueued
	if restarted {
		if err := markRestarted(tx, id); err != nil {
			return err
		}
	}
	if end.Preemption != nil || lost != "" {
		p := dispatcherapi.Preemption{Reason: end.Reason}
		if end.Preemption != nil {
			p = *end.Preemption
		}
		details := preemptionDetails(id, p)
		if form != dispatcherapi.FormInteractive {
			details["preemption.lost_in_a_row"] = inARow
		}
		details["preemption.restart"] = restarted
		if err := recordEvent(tx, at, runID, eventPreemption, details); err != nil {
			return err
		}
	}
	details, err := endCallDetails(tx, id, endReason, account, end)
	if err != nil {
		return err
	}
	if err := recordEvent(tx, at, runID, eventExecutionEnded, details); err != nil {
		return err
	}
	if nextAccount != "" && nextAccount != account {
		switched := dispatcherActor.details()
		switched["account.old"], switched["account.new"] = account, nextAccount
		if err := recordEvent(tx, at, runID, eventAccountSwitched, switched); err != nil {
			return err
		}
	}
	return s.commit(tx)
}

func endCallReason(end dispatcherapi.ExecutionEnd) string {
	if end.Error != "" {
		return end.Reason + ": " + end.Error
	}
	return end.Reason
}

func setEndedByCall(tx *sql.Tx, id, reason string, end dispatcherapi.ExecutionEnd, lost string, at time.Time) error {
	var delivered sql.NullInt64
	if end.TaskDeliveredAt != nil {
		delivered = sql.NullInt64{Int64: end.TaskDeliveredAt.UnixMicro(), Valid: true}
	}
	var exit sql.NullInt64
	if end.ExitCode != nil {
		exit = sql.NullInt64{Int64: int64(*end.ExitCode), Valid: true}
	}
	notSaved := ""
	if end.SaveFailed {
		notSaved = notSavedFailed
	}
	if _, err := tx.Exec(`UPDATE executions SET state = ?, ended_at = ?, end_reason = ?, exit_code = ?,
		task_delivered_at = ?, background_tasks_killed = ?, not_saved = ?, saved = ? WHERE id = ?`,
		dispatcherapi.ExecutionEnded, at.UnixMicro(), reason, exit, delivered, max(end.BackgroundTasksKilled, 0), notSaved,
		end.Saved, id); err != nil {
		return err
	}
	if lost != "" {
		return markLost(tx, id, lost)
	}
	return nil
}

func endCallDetails(tx *sql.Tx, id, reason, account string, end dispatcherapi.ExecutionEnd) (map[string]any, error) {
	details := map[string]any{"execution.id": id, "execution.reason": reason, "execution.account": account}
	if err := addPlace(tx, id, details); err != nil {
		return nil, err
	}
	if end.ExitCode != nil {
		details["execution.exit_code"] = *end.ExitCode
	}
	details["execution.background_tasks_killed"] = max(end.BackgroundTasksKilled, 0)
	if end.ContainerStep != "" {
		details["execution.container_step"] = end.ContainerStep
	}
	if len(end.Memory) > 0 {
		details["execution.memory"] = end.Memory
	}
	return details, nil
}

const ownStateSQL = `(state = ? OR (state = ? AND NOT ?))`

func preemptionDetails(execution string, p dispatcherapi.Preemption) map[string]any {
	details := map[string]any{
		"execution.id":                execution,
		"preemption.reason":           p.Reason,
		"preemption.notice_at":        p.NoticeAt.UTC().Format(time.RFC3339Nano),
		"preemption.seconds_to_saved": p.SecondsToSaved,
		"preemption.seconds_to_end":   p.SecondsToEnd,
		"preemption.wip_commit":       p.WIPCommit,
		"preemption.skipped":          nonNil(p.Skipped),
		"preemption.problems":         nonNil(p.Problems),
	}
	if p.TranscriptOffset != nil {
		details["preemption.transcript_offset"] = *p.TranscriptOffset
	}
	if p.CheckpointAgeSeconds != nil {
		details["preemption.checkpoint_age_seconds"] = *p.CheckpointAgeSeconds
	}
	return details
}

func (s *store) recordPreempting(id string, p dispatcherapi.Preempting, at time.Time) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var runID string
	err = tx.QueryRow(`SELECT run_id FROM executions WHERE id = ? AND state = ?`, id,
		dispatcherapi.ExecutionRunning).Scan(&runID)
	if errors.Is(err, sql.ErrNoRows) {
		return errEnded
	}
	if err != nil {
		return err
	}
	err = recordEvent(tx, at, runID, eventPreempting, map[string]any{"execution.id": id,
		"preemption.reason": p.Reason, "preemption.notice_at": p.NoticeAt.UTC().Format(time.RFC3339Nano)})
	if err != nil {
		return err
	}
	return s.commit(tx)
}

const reasonTakeOverEnded = "the take-over ended: "

const reasonMachineLost = "the machine was lost"

func (s *store) failExecution(id, reason string, exitCode *int, at time.Time) (bool, error) {
	return s.endWithNoCall(id, reason, exitCode, "", at)
}

func (s *store) loseMachine(id string, at time.Time) (bool, error) {
	return s.endWithNoCall(id, reasonMachineLost, nil, dispatcherapi.MachineLost, at)
}

func (s *store) endWithNoCall(id, reason string, exitCode *int, lost string, at time.Time) (bool, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var runID string
	var started bool
	var exit sql.NullInt64
	if exitCode != nil {
		exit = sql.NullInt64{Int64: int64(*exitCode), Valid: true}
	}
	err = tx.QueryRow(`UPDATE executions SET state = ?, ended_at = ?, end_reason = ?, exit_code = ?, machine_lost = ?,
		not_saved = ? WHERE id = ? AND state != ? RETURNING run_id, started_at IS NOT NULL`, dispatcherapi.ExecutionEnded,
		at.UnixMicro(), reason, exit, lost, notSavedNoEndCall, id, dispatcherapi.ExecutionEnded).Scan(&runID, &started)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	returned, err := settleMessages(tx, runID, id, nil, at)
	if err != nil {
		return false, err
	}
	var form, account string
	var kind dispatcherapi.RunKind
	if err := tx.QueryRow(`SELECT e.form, e.account, r.kind FROM executions e JOIN runs r ON r.id = e.run_id
		WHERE e.id = ?`, id).Scan(&form, &account, &kind); err != nil {
		return false, err
	}
	if kind == dispatcherapi.RunEnvironment {
		if err := endEnvironmentWithNoCall(tx, runID, id, reason, exitCode, lost, started, at); err != nil {
			return false, err
		}
		return true, s.commit(tx)
	}
	var restarted bool
	inARow := 0
	if form == dispatcherapi.FormInteractive {
		runState, runReason := dispatcherapi.StateWaitingOnPerson, reasonTakeOverEnded+reason
		queuedReason, err := handBackQueues(tx, runID, id, runState, returned, at)
		if err != nil {
			return false, err
		}
		if queuedReason == "" && !started {
			again, err := continueForMessages(tx, runID, id, dispatcherapi.StateQueued, runState, returned, at)
			if err != nil {
				return false, err
			}
			if again {
				queuedReason = reasonMessagesAfterTakeOver
			}
		}
		if queuedReason != "" {
			runState, runReason = dispatcherapi.StateQueued, queuedReason
		}
		if _, err := tx.Exec(`UPDATE runs SET state = ?, reason = ?, question = '', summary = '', take_over_by_id = '',
			take_over_by_name = '' WHERE id = ? AND (state = ? OR (state = ? AND NOT ?))`,
			runState, runReason, runID, dispatcherapi.StateTakenOver, dispatcherapi.StateQueued, started); err != nil {
			return false, err
		}
	} else {
		runState, runReason, nextAccount := dispatcherapi.StateFailed, reason, ""
		if lost != "" {
			if runState, runReason, inARow, err = restart(tx, runID, id, lost); err != nil {
				return false, err
			}
			if runState == dispatcherapi.StateQueued {
				nextAccount = account
			}
		} else {
			again, err := continueForMessages(tx, runID, id, dispatcherapi.StateRunning, dispatcherapi.StateFailed,
				returned, at)
			if err != nil {
				return false, err
			}
			if again {
				runState, runReason = dispatcherapi.StateQueued, reasonSentAgain
			}
		}
		res, err := tx.Exec(`UPDATE runs SET state = ?, reason = ?, question = '', summary = '',
			next_account = CASE WHEN ? != '' THEN ? ELSE next_account END WHERE id = ? AND `+ownStateSQL,
			runState, runReason, nextAccount, nextAccount, runID, dispatcherapi.StateRunning, dispatcherapi.StateQueued,
			started)
		if err != nil {
			return false, err
		}
		changed, err := res.RowsAffected()
		if err != nil {
			return false, err
		}
		restarted = changed > 0 && lost != "" && runState == dispatcherapi.StateQueued
		if restarted {
			if err := markRestarted(tx, id); err != nil {
				return false, err
			}
		}
	}
	if lost != "" {
		details := map[string]any{"execution.id": id, "machine_lost.reason": lost, "machine_lost.restart": restarted}
		if form != dispatcherapi.FormInteractive {
			details["machine_lost.in_a_row"] = inARow
		}
		if err := recordEvent(tx, at, runID, eventMachineLost, details); err != nil {
			return false, err
		}
	}
	if err := recordNoCallEnd(tx, runID, id, reason, exitCode, at); err != nil {
		return false, err
	}
	return true, s.commit(tx)
}

func recordNoCallEnd(tx *sql.Tx, runID, id, reason string, exitCode *int, at time.Time) error {
	details := map[string]any{"execution.id": id, "execution.reason": reason}
	if err := addPlace(tx, id, details); err != nil {
		return err
	}
	if exitCode != nil {
		details["execution.exit_code"] = *exitCode
	}
	return recordEvent(tx, at, runID, eventExecutionEnded, details)
}

func (s *store) requeueExecution(id, reason string, at time.Time) (bool, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var runID string
	var started bool
	err = tx.QueryRow(`UPDATE executions SET state = ?, ended_at = ?, end_reason = ? WHERE id = ? AND state != ?
		RETURNING run_id, started_at IS NOT NULL`, dispatcherapi.ExecutionEnded, at.UnixMicro(), reason, id,
		dispatcherapi.ExecutionEnded).Scan(&runID, &started)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if _, err := tx.Exec(`UPDATE runs SET state = ?, reason = ? WHERE id = ? AND `+ownStateSQL,
		dispatcherapi.StateQueued, reason, runID, dispatcherapi.StateRunning, dispatcherapi.StateQueued,
		started); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

func (s *store) executionsOf(runID string) ([]dispatcherapi.Execution, error) {
	return executionsIn(context.Background(), s.db, runID, s.vmSSH)
}

type contextQuerier interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func executionsIn(ctx context.Context, q contextQuerier, runID, vmSSH string) ([]dispatcherapi.Execution, error) {
	rows, err := q.QueryContext(ctx, `SELECT id, state, dispatched_at, started_at, ended_at, task_delivered_at, end_reason,
		exit_code, background_tasks_killed, account, form, vm, zone, run_user, taken_over_by_id, taken_over_by_name,
		ready_at, cloned_at, setup_at, machine_lost, logs_project, (SELECT kind FROM runs WHERE runs.id = executions.run_id) FROM executions
		WHERE run_id = ? ORDER BY dispatched_at, rowid`, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []dispatcherapi.Execution
	for rows.Next() {
		var e dispatcherapi.Execution
		var dispatched int64
		var started, ended, delivered, exit, ready, cloned, setup sql.NullInt64
		var byID, byName string
		var zone, runUser string
		var kind dispatcherapi.RunKind
		if err := rows.Scan(&e.ID, &e.State, &dispatched, &started, &ended, &delivered, &e.EndReason, &exit,
			&e.BackgroundTasksKilled, &e.Account, &e.Form, &e.VM, &zone, &runUser, &byID, &byName,
			&ready, &cloned, &setup, &e.MachineLost, &e.LogsProject, &kind); err != nil {
			return nil, err
		}
		machine := placeOf(e.VM, zone, runUser, kind, e.Form)
		if c := machine.commands(vmSSH); c.attach != "" {
			e.Attach, e.Shell, e.RootShell, e.HerdrVia, e.Terminal = c.attach, c.shell, c.rootShell, c.herdrVia,
				machine.terminal
		}
		if e.Form == "" {
			e.Form = dispatcherapi.FormHeadless
		}
		if e.Form == dispatcherapi.FormInteractive {
			e.TakenOverBy = &dispatcherapi.Person{Kind: actorPerson, ID: byID, Name: byName}
		}
		e.DispatchedAt = time.UnixMicro(dispatched).UTC()
		e.StartedAt, e.EndedAt, e.TaskDeliveredAt, e.ReadyAt = timeOf(started), timeOf(ended), timeOf(delivered), timeOf(ready)
		e.ClonedAt, e.SetupAt = timeOf(cloned), timeOf(setup)
		if exit.Valid {
			code := int(exit.Int64)
			e.ExitCode = &code
		}
		list = append(list, e)
	}
	return list, rows.Err()
}

func timeOf(v sql.NullInt64) *time.Time {
	if !v.Valid {
		return nil
	}
	t := time.UnixMicro(v.Int64).UTC()
	return &t
}

func newSessionID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}

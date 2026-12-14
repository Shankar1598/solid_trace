package dispatcher

import (
	"database/sql"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
)

const eventTakeOver = "take_over"

const reasonMessagesAfterTakeOver = "messages came during the take-over: a new Execution gets them"

func reasonQueuedForTakeOver(by string) string {
	return "queued for the take-over by " + by + ": a new Execution continues the Agent session in a terminal"
}

func reasonQueuedToStartInATerminal(by string) string {
	return "queued to start in a terminal for " + by
}

type notTakeOverable struct {
	state   string
	closed  bool
	by      string
	resetAt *time.Time
}

func (e *notTakeOverable) Error() string {
	switch {
	case e.closed:
		return "the Run is closed (its PR is merged or declined, or it had no activity for 30 days): " +
			"it cannot be taken over; start a new Run"
	case e.state == dispatcherapi.StateTakenOver:
		return "the Run is taken over already, by " + e.by
	case e.state == dispatcherapi.StateQueued && e.by != "":
		return "the Run is queued for a take-over already, by " + e.by
	case e.state == dispatcherapi.StateRunning:
		return "the Run's Execution has not started on its machine yet: take it over when it runs"
	case e.state == dispatcherapi.StateWaitingOnAccountLimit && e.resetAt != nil:
		return "the Run waits on an account limit until " + limitText(*e.resetAt) +
			": no account can run it before then; take it over when it runs again"
	case e.state == dispatcherapi.StateWaitingOnAccountLimit:
		return "the Run waits on an account limit: no account can run it now; take it over when it runs again"
	}
	return "the Run is " + e.state + ": it can be taken over when it runs, waits on a person, is done, failed or stopped"
}

func (d *Dispatcher) takeOverRun(w http.ResponseWriter, r *http.Request, p person) {
	id := r.PathValue("id")
	by := actor{kind: actorPerson, id: p.id, name: p.email}
	queued, err := d.store.takeOver(p.organization.id, id, by, newRunID(), d.now())
	var refused *notTakeOverable
	switch {
	case errors.Is(err, errNotFound):
		writeProblem(w, http.StatusNotFound, "no Run "+id+" in this Organization")
		return
	case errors.As(err, &refused):
		writeProblem(w, http.StatusConflict, refused.Error())
		return
	case err != nil:
		d.serverError(w, "take over the Run", err)
		return
	}
	d.commandsAdded.wake()
	if queued {
		d.wakeDispatch()
	}
	run, err := d.store.runWithExecutions(p.organization.id, id, d.now())
	if err != nil {
		d.serverError(w, "read the Run", err)
		return
	}
	writeJSON(w, http.StatusOK, d.withURL(run, p))
}

func (s *store) takeOver(organizationID, runID string, by actor, newID string, at time.Time) (queued bool, err error) {
	tx, err := s.db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var state, prOutcome, queuedBy string
	var closed bool
	err = tx.QueryRow(`SELECT state, closed_at IS NOT NULL, pr_outcome, take_over_by_name FROM runs
		WHERE id = ? AND organization_id = ?`, runID, organizationID).Scan(&state, &closed, &prOutcome, &queuedBy)
	if errors.Is(err, sql.ErrNoRows) {
		return false, errNotFound
	}
	if err != nil {
		return false, err
	}
	switch {
	case closed || (prOutcome != "" && state != dispatcherapi.StateRunning && state != dispatcherapi.StateTakenOver):
		return false, &notTakeOverable{state: state, closed: true}
	case state == dispatcherapi.StateTakenOver:
		var name string
		err := tx.QueryRow(`SELECT taken_over_by_name FROM executions WHERE run_id = ? AND form = ?
			ORDER BY dispatched_at DESC, rowid DESC LIMIT 1`, runID, dispatcherapi.FormInteractive).Scan(&name)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return false, err
		}
		return false, &notTakeOverable{state: state, by: name}
	case slices.Contains(continuingStates, state):
		return true, s.queueTakeOver(tx, runID, state, by, at)
	case state == dispatcherapi.StateWaitingOnAccountLimit:
		reset, err := s.waitingResetTime(tx, runID, at)
		if err != nil {
			return false, err
		}
		return false, &notTakeOverable{state: state, resetAt: reset}
	case state != dispatcherapi.StateRunning:
		return false, &notTakeOverable{state: state, by: queuedBy}
	}
	var headless, workload string
	err = tx.QueryRow(`SELECT id, workload FROM executions WHERE run_id = ? AND state = ? AND form = ''
		ORDER BY dispatched_at DESC, rowid DESC LIMIT 1`, runID, dispatcherapi.ExecutionRunning).
		Scan(&headless, &workload)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && workload == "") {
		return false, &notTakeOverable{state: state}
	}
	if err != nil {
		return false, err
	}
	if _, err := tx.Exec(`INSERT INTO executions (id, run_id, state, dispatched_at, account, workload, factory_file,
		vm, zone, run_user, form, taken_over_by_id, taken_over_by_name, after_execution)
		SELECT ?, run_id, ?, ?, account, workload, factory_file, vm, zone, run_user, ?, ?, ?, id FROM executions
		WHERE id = ?`,
		newID, dispatcherapi.ExecutionDispatched, at.UnixMicro(), dispatcherapi.FormInteractive, by.id, by.name,
		headless); err != nil {
		return false, err
	}
	if _, err := tx.Exec(`INSERT INTO commands (execution_id, kind, created_at) VALUES (?, ?, ?)`,
		headless, dispatcherapi.CommandTakeOver, at.UnixMicro()); err != nil {
		return false, err
	}
	if _, err := tx.Exec(`UPDATE runs SET state = ?, reason = ?, question = '', summary = '', start_queued_at = ?
		WHERE id = ?`, dispatcherapi.StateTakenOver, "taken over by "+by.name, at.UnixMicro(), runID); err != nil {
		return false, err
	}
	details := by.details()
	details["execution.id"] = newID
	details["take_over.from_execution"] = headless
	if err := s.addPlaceAndCommands(tx, newID, details); err != nil {
		return false, err
	}
	if err := recordEvent(tx, at, runID, eventTakeOver, details); err != nil {
		return false, err
	}
	return false, s.commit(tx)
}

func (s *store) queueTakeOver(tx *sql.Tx, runID, from string, by actor, at time.Time) error {
	if _, err := tx.Exec(`UPDATE runs SET state = ?, reason = ?, question = '', summary = '', flags = '',
		take_over_by_id = ?, take_over_by_name = ?, start_queued_at = ? WHERE id = ?`, dispatcherapi.StateQueued,
		reasonQueuedForTakeOver(by.name), by.id, by.name, at.UnixMicro(), runID); err != nil {
		return err
	}
	details := by.details()
	details["run.continued_from"] = from
	if err := recordEvent(tx, at, runID, eventTakeOver, details); err != nil {
		return err
	}
	return s.commit(tx)
}

func (s *store) waitingResetTime(tx *sql.Tx, runID string, now time.Time) (*time.Time, error) {
	if s.waitAtLimit {
		var want string
		if err := tx.QueryRow(`SELECT next_account FROM runs WHERE id = ?`, runID).Scan(&want); err != nil {
			return nil, err
		}
		if want == "" {
			var err error
			if want, err = lastAccount(tx, runID); err != nil {
				return nil, err
			}
		}
		return limitOf(tx, want, now)
	}
	var first sql.NullInt64
	if err := tx.QueryRow(`SELECT MIN(limited_until) FROM accounts WHERE limited_until > ?`, now.UnixMicro()).
		Scan(&first); err != nil {
		return nil, err
	}
	if !first.Valid {
		return nil, nil
	}
	return timeOf(first), nil
}

func addPlace(tx *sql.Tx, executionID string, details map[string]any) error {
	var vm, form string
	if err := tx.QueryRow(`SELECT vm, form FROM executions WHERE id = ?`, executionID).Scan(&vm, &form); err != nil {
		return err
	}
	if vm != "" {
		details["execution.vm"] = vm
	}
	if form == dispatcherapi.FormInteractive {
		details["execution.form"] = form
	}
	return nil
}

// addPlaceAndCommands also adds the commands that reach the VM of an
// interactive Execution, for the Run page and get_run.
func (s *store) addPlaceAndCommands(tx *sql.Tx, executionID string, details map[string]any) error {
	if err := addPlace(tx, executionID, details); err != nil {
		return err
	}
	if details["execution.form"] != dispatcherapi.FormInteractive {
		return nil
	}
	var kind dispatcherapi.RunKind
	machine := place{}
	if err := tx.QueryRow(`SELECT e.vm, e.zone, e.run_user, r.kind FROM executions e JOIN runs r ON r.id = e.run_id
		WHERE e.id = ?`, executionID).Scan(&machine.vm, &machine.zone, &machine.runUser, &kind); err != nil {
		return err
	}
	machine.terminal = terminalOf(kind, dispatcherapi.FormInteractive)
	if c := machine.commands(s.vmSSH); c.attach != "" {
		details["execution.attach"] = c.attach
		details["execution.shell"] = c.shell
		details["execution.root_shell"] = c.rootShell
		details["execution.herdr_via"] = c.herdrVia
	}
	return nil
}

func (s *store) takeOverAfter(executionID string) (string, error) {
	var id string
	err := s.db.QueryRow(`SELECT id FROM executions WHERE after_execution = ? AND form = ? AND state = ?`,
		executionID, dispatcherapi.FormInteractive, dispatcherapi.ExecutionDispatched).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return id, err
}

func (s *store) executionsOfWorkload(executionID string) ([]string, error) {
	rows, err := s.db.Query(`SELECT e.id FROM executions e JOIN executions first ON first.id = ?
		WHERE (e.id = first.id OR (first.workload != '' AND e.workload = first.workload)) AND e.state != ?
		ORDER BY e.dispatched_at, e.rowid`, executionID, dispatcherapi.ExecutionEnded)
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

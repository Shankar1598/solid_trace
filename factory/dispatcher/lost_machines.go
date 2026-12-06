package dispatcher

import (
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
)

// The restart after a lost machine (the spec's V7). A preempted, a
// stopped and a lost machine queue the Run again, at most
// dispatcherapi.MaxLostInARow times in a row; the next one fails the
// Run. An Execution that ends for another reason starts the count again,
// and so does a person's continue of a Run that a lost machine did not
// restart.
// The new Execution gets a Restore in its task (V6), so that its wrapper
// puts the saved work back. The limits of an Execution count from its
// start, so the wait for a machine in the queue is not in them.

// eventMachineLost is the run event of a machine that went with no
// notice to the wrapper (the Runner's lost event): machine_lost.reason,
// machine_lost.in_a_row and machine_lost.restart. A preemption and a
// stopped machine have the preemption event, from the wrapper's end call.
const eventMachineLost = "machine_lost"

// lostReason is why the machine of an Execution that ended with
// endReason went ("" when it did not go).
func lostReason(endReason string) string {
	switch endReason {
	case dispatcherapi.EndPreempted, dispatcherapi.EndMachineStopped:
		return endReason
	}
	return ""
}

// Why the end of an Execution possibly did not save its work
// (executions.not_saved).
const (
	// notSavedFailed: the save at the end of a take-over failed.
	notSavedFailed = "save failed"
	// notSavedNoEndCall: the Execution ended with no end call.
	notSavedNoEndCall = "no end call"
)

// lostMachines is what a Run's ended Executions say about its lost
// machines and its last take-over.
type lostMachines struct {
	// inARow counts the lost machines in a row before now.
	inARow int
	// restorable is true when there is a lost machine or a take-over.
	restorable bool
	// restore is the Restore of a new Execution. Its Reason, LostAt, By
	// and SaveFailed are of the newest of its Executions.
	restore dispatcherapi.Restore
}

// lostMachinesOf reads the Run's ended Executions but except, newest
// first, until one after which the WIP ref holds no work that the Run
// lost. A lost machine counts, and its save can be restored. A lost
// machine that did not restart the Run (a take-over, too many lost
// machines, or a stop) ends the count: a person continued the Run after
// it. Each other Execution that started ends the count.
//
// An Execution that did not start its harness or its take-over's terminal
// changed no saved work, so it is passed over, and the save of an older
// one can be restored. (The Dispatcher knows it from the end call with no
// exit code. A headless Execution whose setup failed is also such a one.)
// So is an Execution whose work can be lost: its save, if it made one, or
// else the older save, is the last work of the Run. Such are an Execution
// with no end call, and a take-over whose save at its end failed.
//
// The save of a take-over can be restored: at its end, the wrapper saved
// the work that the person did not commit. A take-over whose terminal did
// not start also made one when it kept the checkout of the Execution that
// it followed. A headless Execution that worked to its end call ends the
// walk: its work is on the Run's branch, and an older save is stale.
func lostMachinesOf(tx *sql.Tx, runID, except string) (lostMachines, error) {
	var l lostMachines
	rows, err := tx.Query(`SELECT id, started_at IS NOT NULL, machine_lost, lost_restarted, end_reason,
		COALESCE(ended_at, 0), form, taken_over_by_name, exit_code IS NOT NULL, not_saved
		FROM executions WHERE run_id = ? AND id != ? AND state = ?
		ORDER BY dispatched_at DESC, rowid DESC`, runID, except, dispatcherapi.ExecutionEnded)
	if err != nil {
		return l, err
	}
	defer rows.Close()
	counting := true
	for rows.Next() {
		var id, lost, endReason, form, by, notSaved string
		var started, restarted, worked bool
		var ended int64
		if err := rows.Scan(&id, &started, &lost, &restarted, &endReason, &ended, &form, &by, &worked, &notSaved); err != nil {
			return l, err
		}
		takeOver := form == dispatcherapi.FormInteractive
		// add adds the Execution, whose save can be restored.
		add := func(reason string) {
			if len(l.restore.Executions) == 0 {
				l.restore.Reason, l.restore.LostAt = reason, time.UnixMicro(ended).UTC()
				if reason == dispatcherapi.TakeOverEnded {
					l.restore.By, l.restore.SaveFailed = by, notSaved != ""
				}
			}
			l.restore.Executions = append(l.restore.Executions, id)
			l.restorable = l.restorable || reason != dispatcherapi.WrapperLost
		}
		switch {
		case lost != "":
			counting = counting && restarted
			if counting {
				l.inARow++
			}
			add(lost)
			continue
		case !started:
			continue
		}
		counting = false
		switch {
		case takeOver:
			add(dispatcherapi.TakeOverEnded)
			if worked && notSaved == "" {
				return l, rows.Err()
			}
		case notSaved == notSavedNoEndCall:
			add(dispatcherapi.WrapperLost)
		case !worked, strings.HasPrefix(endReason, dispatcherapi.EndSetupFailed):
		default:
			return l, rows.Err()
		}
	}
	return l, rows.Err()
}

// restoreOf is the Restore of a new Execution of the Run (nil: its last
// machines were not lost, and its last Execution that worked was not a
// take-over). A dev environment has its own rules (environmentRestore).
func restoreOf(tx *sql.Tx, runID, execution string) (*dispatcherapi.Restore, error) {
	var kind dispatcherapi.RunKind
	if err := tx.QueryRow(`SELECT kind FROM runs WHERE id = ?`, runID).Scan(&kind); err != nil {
		return nil, err
	}
	if kind == dispatcherapi.RunEnvironment {
		return environmentRestore(tx, runID, execution)
	}
	l, err := lostMachinesOf(tx, runID, execution)
	if err != nil || !l.restorable {
		return nil, err
	}
	return &l.restore, nil
}

// restart is the Run's state after the headless Execution id lost its
// machine for lost: queued on the same account, or failed after too many
// lost machines in a row. n is the lost machines in a row with this one
// (the count does not read the row of id).
func restart(tx *sql.Tx, runID, id, lost string) (state, reason string, n int, err error) {
	l, err := lostMachinesOf(tx, runID, id)
	if err != nil {
		return "", "", 0, err
	}
	n = l.inARow + 1
	if n > dispatcherapi.MaxLostInARow {
		return dispatcherapi.StateFailed, dispatcherapi.ReasonLostTooOften, n, nil
	}
	return dispatcherapi.StateQueued, fmt.Sprintf("%s: a new Execution continues the Run (%d of %d lost machines in a row)",
		lost, n, dispatcherapi.MaxLostInARow), n, nil
}

// markLost keeps why the machine of the ended Execution id went.
func markLost(tx *sql.Tx, id, lost string) error {
	_, err := tx.Exec(`UPDATE executions SET machine_lost = ? WHERE id = ?`, lost, id)
	return err
}

// markRestarted keeps that the lost machine of the ended Execution id
// queued its Run again by itself.
func markRestarted(tx *sql.Tx, id string) error {
	_, err := tx.Exec(`UPDATE executions SET lost_restarted = 1 WHERE id = ?`, id)
	return err
}

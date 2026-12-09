package dispatcher

import (
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
)

const eventMachineLost = "machine_lost"

func lostReason(endReason string) string {
	switch endReason {
	case dispatcherapi.EndPreempted, dispatcherapi.EndMachineStopped:
		return endReason
	}
	return ""
}

const (
	notSavedFailed    = "save failed"
	notSavedNoEndCall = "no end call"
)

type lostMachines struct {
	inARow     int
	restorable bool
	restore    dispatcherapi.Restore
}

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

func markLost(tx *sql.Tx, id, lost string) error {
	_, err := tx.Exec(`UPDATE executions SET machine_lost = ? WHERE id = ?`, lost, id)
	return err
}

func markRestarted(tx *sql.Tx, id string) error {
	_, err := tx.Exec(`UPDATE executions SET lost_restarted = 1 WHERE id = ?`, id)
	return err
}

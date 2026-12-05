package dispatcher

import (
	"database/sql"
	"errors"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
)

// vmWaitWarning is how long a Run waits for a VM before the Dispatcher
// writes a warning Log. A cluster that is at its maximum, or a group that
// cannot get Spot capacity, makes Runs wait in the queue (the operator
// guide, "Scaling").
const vmWaitWarning = 10 * time.Minute

// reasonWaitingForVM is the reason of a queued Run whose Execution is
// with the Runner and has no machine yet.
const reasonWaitingForVM = "waiting for a VM: the Runner has not placed the Execution on a machine yet"

// warnLongVMWaits writes one warning Log for each Execution that has
// waited more than vmWaitWarning, at the Dispatcher's clock, for the
// Runner to give it a machine.
func (d *Dispatcher) warnLongVMWaits() {
	waits, err := d.store.longVMWaits(d.now().Add(-vmWaitWarning))
	if err != nil {
		d.log.Error("could not read the Executions that wait for a VM", "error", err)
		return
	}
	for _, w := range waits {
		warned, err := d.store.markVMWaitWarned(w.execution, d.now())
		if err != nil {
			d.log.Error("could not keep the warning of an Execution that waits for a VM", "error", err)
			continue
		}
		if !warned {
			continue
		}
		d.warn("a Run waited more than 10 minutes for a VM: the Runner has not placed its Execution on a machine. "+
			"The node pool may be at its maximum, or its group may have no capacity",
			"factory.run", w.run, "factory.execution", w.execution)
	}
}

type vmWait struct{ run, execution string }

// longVMWaits are the Executions that the Runner holds with no machine,
// that were dispatched at or before cutoff, and that have no warning
// yet. These are the Executions that the Runner dispatched: headless
// ones, a dev environment's, and the first of a Run that a take-over
// queued. A take-over of a running Run (after_execution) runs in the
// workload of the Execution before it: it waits for no VM. A dev
// environment that waits for its lost VM to come back (vm_lost_at) is not
// a Run that waits for capacity: the wait limit replaces its VM
// (replaceLostVMs).
func (s *store) longVMWaits(cutoff time.Time) ([]vmWait, error) {
	rows, err := s.db.Query(`SELECT e.run_id, e.id FROM executions e JOIN runs r ON r.id = e.run_id
		WHERE e.state = ? AND e.after_execution = '' AND e.placed_at IS NULL AND e.wait_warned_at IS NULL
		AND e.dispatched_at <= ? AND r.vm_lost_at IS NULL ORDER BY e.dispatched_at, e.id`,
		dispatcherapi.ExecutionDispatched, cutoff.UnixMicro())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var waits []vmWait
	for rows.Next() {
		var w vmWait
		if err := rows.Scan(&w.run, &w.execution); err != nil {
			return nil, err
		}
		waits = append(waits, w)
	}
	return waits, rows.Err()
}

// markVMWaitWarned records the warning of an Execution. It is false when
// the Execution has one already, or got a machine meanwhile.
func (s *store) markVMWaitWarned(id string, at time.Time) (bool, error) {
	res, err := s.db.Exec(`UPDATE executions SET wait_warned_at = ? WHERE id = ? AND state = ? AND placed_at IS NULL
		AND wait_warned_at IS NULL`, at.UnixMicro(), id, dispatcherapi.ExecutionDispatched)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// reasonPlaced is the reason of a queued Run whose Execution the Runner
// placed on a machine, before the wrapper takes the task.
const reasonPlaced = "starting on a machine: the Runner placed the Execution, and the wrapper has not started it yet"

// markPlaced records that the Runner gave the Execution a machine. A Run
// that waits for a VM for it is then queued with reasonPlaced, and a
// queued run event carries that reason: the Console pages read the
// reason from the last run event. A dev environment whose lost VM came
// back waits for it no more.
func (s *store) markPlaced(id string, at time.Time) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`UPDATE executions SET placed_at = ? WHERE id = ? AND placed_at IS NULL`, at.UnixMicro(), id)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return err
	}
	var runID string
	err = tx.QueryRow(`UPDATE runs SET reason = ?, vm_lost_at = NULL WHERE id = (SELECT run_id FROM executions
		WHERE id = ? AND state = ?) AND state = ? AND (reason = ? OR vm_lost_at IS NOT NULL) RETURNING id`, reasonPlaced,
		id, dispatcherapi.ExecutionDispatched, dispatcherapi.StateQueued, reasonWaitingForVM).Scan(&runID)
	if errors.Is(err, sql.ErrNoRows) {
		return tx.Commit()
	}
	if err != nil {
		return err
	}
	details := dispatcherActor.details()
	details["execution.id"] = id
	if err := recordEvent(tx, at, runID, eventQueued, details); err != nil {
		return err
	}
	return s.commit(tx)
}

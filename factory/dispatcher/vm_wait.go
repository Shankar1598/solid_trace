package dispatcher

import (
	"database/sql"
	"errors"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
)

const vmWaitWarning = 10 * time.Minute

const reasonWaitingForVM = "waiting for a VM: the Runner has not placed the Execution on a machine yet"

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

func (s *store) longVMWaits(cutoff time.Time) ([]vmWait, error) {
	rows, err := s.db.Query(`SELECT run_id, id FROM executions WHERE state = ? AND form = '' AND placed_at IS NULL
		AND wait_warned_at IS NULL AND dispatched_at <= ? ORDER BY dispatched_at, id`,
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

func (s *store) markVMWaitWarned(id string, at time.Time) (bool, error) {
	res, err := s.db.Exec(`UPDATE executions SET wait_warned_at = ? WHERE id = ? AND state = ? AND placed_at IS NULL
		AND wait_warned_at IS NULL`, at.UnixMicro(), id, dispatcherapi.ExecutionDispatched)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

const reasonPlaced = "starting on a machine: the Runner placed the Execution, and the wrapper has not started it yet"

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
	err = tx.QueryRow(`UPDATE runs SET reason = ? WHERE id = (SELECT run_id FROM executions WHERE id = ? AND state = ?)
		AND state = ? AND reason = ? RETURNING id`, reasonPlaced, id, dispatcherapi.ExecutionDispatched,
		dispatcherapi.StateQueued, reasonWaitingForVM).Scan(&runID)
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

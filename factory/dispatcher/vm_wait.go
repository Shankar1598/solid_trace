package dispatcher

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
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

// waitingForVM starts each reason of a Run whose Execution waits for a
// VM: reasonWaitingForVM, and vmCreateFailed with the error.
const waitingForVM = "waiting for a VM:"

// vmCreateFailed starts the reason of a dev environment that waits for a
// VM whose create command failed, before the command's error.
const vmCreateFailed = "waiting for a VM: its create command failed, and the Dispatcher tries it again each minute: "

// vmWaitReason is the SQL value of the reason of a Run (runs) whose
// Execution waits for a VM: vmCreateFailed with the error when the last
// create of the Run's current VM failed, else reasonWaitingForVM. It
// takes the two as its parameters.
const vmWaitReason = `COALESCE((SELECT ? || v.create_error FROM vms v WHERE v.name = runs.vm
	AND v.create_error != ''), ?)`

// setVMWaitReason sets the reason of the queued Run whose current VM is
// vm, and that waits for a VM, after a create of vm, with a queued run
// event when it changed: the Console pages read the reason from the run
// events.
func setVMWaitReason(tx *sql.Tx, vm string, at time.Time) error {
	var runID string
	err := tx.QueryRow(`UPDATE runs SET reason = `+vmWaitReason+` WHERE vm = ? AND state = ?
		AND substr(reason, 1, ?) = ? AND reason != `+vmWaitReason+` RETURNING id`, vmCreateFailed, reasonWaitingForVM,
		vm, dispatcherapi.StateQueued, len(waitingForVM), waitingForVM, vmCreateFailed, reasonWaitingForVM).Scan(&runID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return recordEvent(tx, at, runID, eventQueued, dispatcherActor.details())
}

// DefaultEnvironmentStartWait is how long a dev environment waits for
// its first VM to join, when the operator sets no other wait.
const DefaultEnvironmentStartWait = 30 * time.Minute

// reasonNoVMJoined is the reason of a dev environment that ended because
// no VM joined in wait. createError is the last error of its VM's create
// command ("": none).
func reasonNoVMJoined(wait time.Duration, createError string) string {
	reason := fmt.Sprintf("no VM joined in %s (%s): the dev environment ended", strings.TrimSuffix(wait.String(), "0s"),
		EnvEnvironmentStartWait)
	if createError != "" {
		reason += "; the create command of its VM failed: " + createError
	}
	return reason
}

// endEnvironmentsWithNoVM ends each dev environment whose first VM did
// not join in the start wait (Config.EnvironmentStartWait): its create
// command fails, or the cloud has no capacity. Its Execution that waits
// for the VM ends, the Runner stops its workload, and the VM loop deletes
// the VM, as at each end.
func (d *Dispatcher) endEnvironmentsWithNoVM(ctx context.Context) {
	wait := d.config.environmentStartWait()
	ended, err := d.store.endEnvironmentsWithNoVM(wait, d.now())
	if err != nil {
		d.log.Error("could not end the dev environments that no VM joined", "error", err)
		return
	}
	for _, e := range ended {
		d.warn("no VM joined a dev environment in the start wait: the dev environment ended", "factory.run", e.run,
			"factory.vm", e.vm, "reason", e.reason)
		for _, id := range e.executions {
			d.revokeTokens(id)
		}
		for _, w := range e.workloads {
			stop, cancel := context.WithTimeout(ctx, runnerStopWait)
			if err := d.runner.Stop(stop, w); err != nil {
				d.log.Warn("could not stop the workload of a dev environment that no VM joined", "run", e.run,
					"workload", w, "error", err)
			}
			cancel()
		}
		d.store.wakeVMs()
	}
}

// endedWithNoVM is a dev environment that endEnvironmentsWithNoVM ended.
type endedWithNoVM struct {
	run, vm, reason       string
	executions, workloads []string
}

// endEnvironmentsWithNoVM stops each queued dev environment that was made
// at least wait before at, whose VM was never replaced or lost, and none
// of whose Executions the Runner placed on a machine. Each of its
// Executions that has not ended ends with the reason.
func (s *store) endEnvironmentsWithNoVM(wait time.Duration, at time.Time) ([]endedWithNoVM, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	rows, err := tx.Query(`SELECT r.id, r.vm, COALESCE(v.create_error, '') FROM runs r
		LEFT JOIN vms v ON v.name = r.vm
		WHERE r.kind = ? AND r.state = ? AND r.created_at <= ? AND r.vm_lost_at IS NULL
			AND (SELECT count(*) FROM vms o WHERE o.run_id = r.id) = 1
			AND NOT EXISTS (SELECT 1 FROM executions e WHERE e.run_id = r.id AND e.placed_at IS NOT NULL)
		ORDER BY r.created_at, r.id`, dispatcherapi.RunEnvironment, dispatcherapi.StateQueued,
		at.Add(-wait).UnixMicro())
	if err != nil {
		return nil, err
	}
	var ended []endedWithNoVM
	for rows.Next() {
		var e endedWithNoVM
		var createError string
		if err := rows.Scan(&e.run, &e.vm, &createError); err != nil {
			rows.Close()
			return nil, err
		}
		e.reason = reasonNoVMJoined(wait, createError)
		ended = append(ended, e)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i, e := range ended {
		if ended[i].executions, ended[i].workloads, err = endWaitingExecutions(tx, e.run, e.reason, at); err != nil {
			return nil, err
		}
		if _, err := tx.Exec(`UPDATE runs SET state = ?, reason = ?, take_over_by_id = '', take_over_by_name = ''
			WHERE id = ?`, dispatcherapi.StateStopped, e.reason, e.run); err != nil {
			return nil, err
		}
		if err := recordEvent(tx, at, e.run, eventStop, dispatcherActor.details()); err != nil {
			return nil, err
		}
	}
	return ended, s.commit(tx)
}

// endWaitingExecutions ends each Execution of the Run that has not ended
// with reason, and gives them and their workloads.
func endWaitingExecutions(tx *sql.Tx, runID, reason string, at time.Time) (ids, workloads []string, err error) {
	rows, err := tx.Query(`UPDATE executions SET state = ?, ended_at = ?, end_reason = ? WHERE run_id = ? AND state != ?
		RETURNING id, workload`, dispatcherapi.ExecutionEnded, at.UnixMicro(), reason, runID,
		dispatcherapi.ExecutionEnded)
	if err != nil {
		return nil, nil, err
	}
	for rows.Next() {
		var id, workload string
		if err := rows.Scan(&id, &workload); err != nil {
			rows.Close()
			return nil, nil, err
		}
		ids = append(ids, id)
		if workload != "" {
			workloads = append(workloads, workload)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	for _, id := range ids {
		if err := recordEvent(tx, at, runID, eventExecutionEnded, map[string]any{"execution.id": id,
			"execution.reason": reason}); err != nil {
			return nil, nil, err
		}
	}
	return ids, workloads, nil
}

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
		WHERE id = ? AND state = ?) AND state = ? AND (substr(reason, 1, ?) = ? OR vm_lost_at IS NOT NULL)
		RETURNING id`, reasonPlaced, id, dispatcherapi.ExecutionDispatched, dispatcherapi.StateQueued, len(waitingForVM),
		waitingForVM).Scan(&runID)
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

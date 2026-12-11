package dispatcher

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
)

const DefaultEnvironmentReturnWait = 15 * time.Minute

const maxLostBeforeShell = 3

func reasonWaitingForVMReturn(lost string) string {
	return "waiting for the VM to come back (" + lost + "): after the wait limit, a new VM continues the dev " +
		"environment with its last save"
}

func reasonLostBeforeShell(n int) string {
	return fmt.Sprintf("the VM was lost %d times in a row before the shell was ready: the dev environment ended, "+
		"and its last save comes back in the next dev environment of the branch", n)
}

type vmReturn struct {
	queued          bool
	lostBeforeShell int
}

func waitForVMReturn(tx *sql.Tx, runID, id, lost string, started bool, at time.Time) (vmReturn, error) {
	var r vmReturn
	var err error
	if r.lostBeforeShell, err = lostBeforeShell(tx, runID); err != nil {
		return r, err
	}
	if r.lostBeforeShell > maxLostBeforeShell {
		return r, stopEnvironment(tx, runID, reasonLostBeforeShell(r.lostBeforeShell), started)
	}
	res, err := tx.Exec(`UPDATE runs SET state = ?, reason = ?, vm_lost_at = ?,
		start_queued_at = CASE WHEN state = ? THEN ? ELSE start_queued_at END, question = '', summary = '',
		take_over_by_id = (SELECT taken_over_by_id FROM executions WHERE id = ?),
		take_over_by_name = (SELECT taken_over_by_name FROM executions WHERE id = ?)
		WHERE id = ? AND (state = ? OR (state = ? AND NOT ?))`,
		dispatcherapi.StateQueued, reasonWaitingForVMReturn(lost), at.UnixMicro(),
		dispatcherapi.StateTakenOver, at.UnixMicro(),
		id, id,
		runID, dispatcherapi.StateTakenOver, dispatcherapi.StateQueued, started)
	if err != nil {
		return r, err
	}
	changed, err := res.RowsAffected()
	if err != nil || changed == 0 {
		return r, err
	}
	r.queued = true
	return r, markRestarted(tx, id)
}

// lastLostMachine is the last lost machine of a dev environment's Run, for
// the Execution id. Its VM is new when the two Executions have other VMs.
func lastLostMachine(tx *sql.Tx, runID, id string) (*dispatcherapi.LostMachine, error) {
	var l dispatcherapi.LostMachine
	var at int64
	err := tx.QueryRow(`SELECT e.machine_lost, e.ended_at,
		e.vm != '' AND me.vm != '' AND e.vm != me.vm
		FROM executions e JOIN runs r ON r.id = e.run_id JOIN executions me ON me.id = ?
		WHERE e.run_id = ? AND r.kind = ? AND e.machine_lost != '' AND e.ended_at IS NOT NULL
		ORDER BY e.ended_at DESC, e.rowid DESC LIMIT 1`, id, runID, dispatcherapi.RunEnvironment).
		Scan(&l.Reason, &at, &l.NewVM)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	l.At = time.UnixMicro(at).UTC()
	return &l, nil
}

func lostBeforeShell(tx *sql.Tx, runID string) (int, error) {
	rows, err := tx.Query(`SELECT machine_lost != '' AND ready_at IS NULL FROM executions
		WHERE run_id = ? AND state = ? AND (started_at IS NOT NULL OR machine_lost != '')
		ORDER BY dispatched_at DESC, rowid DESC`, runID, dispatcherapi.ExecutionEnded)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var counts bool
		if err := rows.Scan(&counts); err != nil {
			return 0, err
		}
		if !counts {
			break
		}
		n++
	}
	return n, rows.Err()
}

const dispatchRetryEvery = time.Minute

func (d *Dispatcher) dispatchFailed(run checkoutOfRun, runID, id, reason string) {
	if run.continued {
		now, wait := d.now(), d.config.environmentReturnWait()
		if first := d.retries.failed(runID, now); now.Sub(first) < wait {
			reason += fmt.Sprintf(": the dev environment stays queued, and the Dispatcher tries again in %s",
				dispatchRetryEvery)
			if err := d.store.retryDispatch(id, reason, now); err != nil {
				d.log.Error("could not keep a dev environment queued after its dispatch failed", "run", runID,
					"execution", id, "error", err)
			}
			return
		}
		reason += fmt.Sprintf(": the dispatch of the dev environment failed for %s in a row", wait)
	}
	d.retries.done(runID)
	d.endByDispatcher(id, reason, nil)
}

type dispatchRetries struct {
	mu   sync.Mutex
	runs map[string]dispatchRetry
}

type dispatchRetry struct{ first, last time.Time }

func (r *dispatchRetries) waits(runID string, now time.Time) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	f, ok := r.runs[runID]
	return ok && now.Sub(f.last) < dispatchRetryEvery
}

func (r *dispatchRetries) failed(runID string, now time.Time) time.Time {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.runs == nil {
		r.runs = map[string]dispatchRetry{}
	}
	f, ok := r.runs[runID]
	if !ok {
		f.first = now
	}
	f.last = now
	r.runs[runID] = f
	return f.first
}

func (r *dispatchRetries) done(runID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.runs, runID)
}

func (s *store) retryDispatch(id, reason string, at time.Time) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var runID string
	err = tx.QueryRow(`UPDATE executions SET state = ?, ended_at = ?, end_reason = ? WHERE id = ? AND state = ?
		RETURNING run_id`, dispatcherapi.ExecutionEnded, at.UnixMicro(), reason, id, dispatcherapi.ExecutionDispatched).
		Scan(&runID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE runs SET reason = ? WHERE id = ? AND state = ?`, reason, runID,
		dispatcherapi.StateQueued); err != nil {
		return err
	}
	if err := recordEvent(tx, at, runID, eventExecutionEnded, map[string]any{"execution.id": id,
		"execution.reason": reason}); err != nil {
		return err
	}
	return s.commit(tx)
}

func (d *Dispatcher) replaceLostVMs(ctx context.Context) {
	runs, err := d.store.lostVMs(d.now().Add(-d.config.environmentReturnWait()))
	if err != nil {
		d.log.Error("could not read the dev environments that wait for their VM", "error", err)
		return
	}
	for _, run := range runs {
		r, err := d.store.replaceVM(run, d.config.environmentReturnWait(), d.now())
		if errors.Is(err, errNotLost) {
			continue
		}
		if err != nil {
			d.log.Error("could not replace the VM of a dev environment", "run", run, "error", err)
			continue
		}
		d.log.Info("a new VM replaces the VM of a dev environment that did not come back", "run", run,
			"old_vm", r.old, "new_vm", r.vm)
		for _, w := range r.workloads {
			if err := d.stopWorkload(ctx, w); err != nil {
				d.log.Warn("could not stop the workload that waited for a VM that did not come back", "run", run,
					"workload", w, "error", err)
			}
		}
		d.store.wakeVMs()
	}
}

func setRunVM(tx *sql.Tx, runID, name string) error {
	if _, err := tx.Exec(`INSERT INTO vms (name, run_id, machine_kind) SELECT ?, id, machine_kind FROM runs
		WHERE id = ?`, name, runID); err != nil {
		return err
	}
	_, err := tx.Exec(`UPDATE runs SET vm = ? WHERE id = ?`, name, runID)
	return err
}

func (s *store) lostVMs(cutoff time.Time) ([]string, error) {
	rows, err := s.db.Query(`SELECT id FROM runs WHERE kind = ? AND state = ? AND vm_lost_at <= ?
		ORDER BY vm_lost_at, id`, dispatcherapi.RunEnvironment, dispatcherapi.StateQueued, cutoff.UnixMicro())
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

var errNotLost = errors.New("the Run's VM is not lost")

type replacedVM struct {
	old, vm   string
	workloads []string
}

func (s *store) replaceVM(runID string, wait time.Duration, at time.Time) (replacedVM, error) {
	var r replacedVM
	tx, err := s.db.Begin()
	if err != nil {
		return r, err
	}
	defer tx.Rollback()
	var n int
	err = tx.QueryRow(`SELECT vm, (SELECT count(*) FROM vms WHERE run_id = r.id) FROM runs r
		WHERE id = ? AND kind = ? AND state = ? AND vm_lost_at IS NOT NULL AND NOT EXISTS (SELECT 1 FROM executions e
			WHERE e.run_id = r.id AND e.state != ? AND (e.state != ? OR e.placed_at IS NOT NULL))`,
		runID, dispatcherapi.RunEnvironment, dispatcherapi.StateQueued, dispatcherapi.ExecutionEnded,
		dispatcherapi.ExecutionDispatched).Scan(&r.old, &n)
	if errors.Is(err, sql.ErrNoRows) {
		return r, errNotLost
	}
	if err != nil {
		return r, err
	}
	reason := fmt.Sprintf("the VM %s did not come back in %s", r.old, wait)
	rows, err := tx.Query(`UPDATE executions SET state = ?, ended_at = ?, end_reason = ? WHERE run_id = ? AND state = ?
		RETURNING id, workload`, dispatcherapi.ExecutionEnded, at.UnixMicro(), reason, runID,
		dispatcherapi.ExecutionDispatched)
	if err != nil {
		return r, err
	}
	var ended []string
	for rows.Next() {
		var id, workload string
		if err := rows.Scan(&id, &workload); err != nil {
			rows.Close()
			return r, err
		}
		ended = append(ended, id)
		if workload != "" {
			r.workloads = append(r.workloads, workload)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return r, err
	}
	for _, id := range ended {
		if err := recordEvent(tx, at, runID, eventExecutionEnded, map[string]any{"execution.id": id,
			"execution.reason": reason}); err != nil {
			return r, err
		}
	}
	r.vm = fmt.Sprintf("%s-%d", environmentVM(runID), n+1)
	if err := setRunVM(tx, runID, r.vm); err != nil {
		return r, err
	}
	if err := moveDataDisk(tx, r.old, r.vm); err != nil {
		return r, err
	}
	if _, err := tx.Exec(`UPDATE runs SET vm_lost_at = NULL, reason = ? WHERE id = ?`,
		reason+": a new VM, "+r.vm+", continues the dev environment with its last save", runID); err != nil {
		return r, err
	}
	details := dispatcherActor.details()
	details["vm.replaced"] = r.old
	if err := recordEvent(tx, at, runID, eventQueued, details); err != nil {
		return r, err
	}
	return r, s.commit(tx)
}

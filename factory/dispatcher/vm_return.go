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

// The return of a dev environment's VM. A dev VM is a Spot VM in a
// managed instance group with a stateful boot disk: when Google takes it
// back, the group makes it again with the same name and the same disk
// (the checkout, the run user's home and the Docker volumes). So a lost
// machine does not end a dev environment. The Run is queued again, with
// the reason reasonWaitingForVMReturn, and its next Execution waits for
// the node of the same VM. On that VM, the wrapper keeps the checkout
// and the home that are on the disk: no clone and no restore. The next
// Execution's Restore is still the Run's own save (environmentRestore):
// the wrapper uses it only when the disk has no complete checkout of the
// Run.
//
// When the VM does not come back in the wait limit
// (Config.EnvironmentReturnWait), replaceLostVMs replaces it: the
// Execution that waits for it ends, the Run gets a new VM
// (env-<run id>-<n>), the VM loop deletes the old VM and makes the new
// one, and the next Execution restores the Run's own save on the new VM.
// The database state of the old VM is lost then.
//
// The return does not count toward dispatcherapi.MaxLostInARow, which is
// for task Runs. A dev environment has its own limit: a VM that is lost
// maxLostBeforeShell+1 times in a row before its shell is ready ends the
// dev environment. A VM that comes back, gives the person a shell, and is
// lost later starts the count again.
//
// The later dispatches of a dev environment use the factory file of its
// first, and a forge or a Runner error does not end the Run at once: the
// Run stays queued and the Dispatcher tries again (dispatchFailed).

// DefaultEnvironmentReturnWait is how long a dev environment waits for
// its lost VM to come back, when the operator sets no other wait.
const DefaultEnvironmentReturnWait = 15 * time.Minute

// maxLostBeforeShell is how many lost machines in a row, each before the
// shell of its Execution was ready, a dev environment survives.
const maxLostBeforeShell = 3

// reasonWaitingForVMReturn is the reason of a dev environment whose VM
// was lost for lost, while it waits for the VM to come back.
func reasonWaitingForVMReturn(lost string) string {
	return "waiting for the VM to come back (" + lost + "): after the wait limit, a new VM continues the dev " +
		"environment with its last save"
}

// reasonLostBeforeShell is the reason of a dev environment that ended
// because its VM was lost n times in a row before the shell was ready.
func reasonLostBeforeShell(n int) string {
	return fmt.Sprintf("the VM was lost %d times in a row before the shell was ready: the dev environment ended, "+
		"and its last save comes back in the next dev environment of the branch", n)
}

// vmReturn is what waitForVMReturn did with a dev environment.
type vmReturn struct {
	// queued is true when the Run is queued again for its VM.
	queued bool
	// lostBeforeShell is the count of lost machines before the shell in
	// a row, with this one.
	lostBeforeShell int
}

// waitForVMReturn sets the dev environment of the Execution id, whose
// machine was lost for lost, after the Execution ended in tx: queued for
// the same VM, with the person who has it as the take-over of the next
// Execution, or stopped after too many lost machines before the shell.
// started is true when the Execution's wrapper took its task. A Run that
// a stop ended keeps the stop.
func waitForVMReturn(tx *sql.Tx, runID, id, lost string, started bool, at time.Time) (vmReturn, error) {
	var r vmReturn
	var err error
	if r.lostBeforeShell, err = lostBeforeShell(tx, runID); err != nil {
		return r, err
	}
	if r.lostBeforeShell > maxLostBeforeShell {
		return r, stopEnvironment(tx, runID, reasonLostBeforeShell(r.lostBeforeShell), started)
	}
	res, err := tx.Exec(`UPDATE runs SET state = ?, reason = ?, vm_lost_at = ?, question = '', summary = '',
		take_over_by_id = (SELECT taken_over_by_id FROM executions WHERE id = ?),
		take_over_by_name = (SELECT taken_over_by_name FROM executions WHERE id = ?)
		WHERE id = ? AND (state = ? OR (state = ? AND NOT ?))`, dispatcherapi.StateQueued,
		reasonWaitingForVMReturn(lost), at.UnixMicro(), id, id, runID, dispatcherapi.StateTakenOver,
		dispatcherapi.StateQueued, started)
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

// lastLostMachine is the last lost machine of the dev environment runID:
// why, and when its Execution ended. It is nil for a dev environment that
// lost no machine, and for a task Run.
func lastLostMachine(tx *sql.Tx, runID string) (*dispatcherapi.LostMachine, error) {
	var l dispatcherapi.LostMachine
	var at int64
	err := tx.QueryRow(`SELECT e.machine_lost, e.ended_at FROM executions e JOIN runs r ON r.id = e.run_id
		WHERE e.run_id = ? AND r.kind = ? AND e.machine_lost != '' AND e.ended_at IS NOT NULL
		ORDER BY e.ended_at DESC, e.rowid DESC LIMIT 1`, runID, dispatcherapi.RunEnvironment).Scan(&l.Reason, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	l.At = time.UnixMicro(at).UTC()
	return &l, nil
}

// lostBeforeShell counts the ended Executions of the Run, newest first,
// that lost their machine before their shell was ready, until one that
// does not. An Execution that did not start and lost no machine (one
// that waited for a VM until the replacement) is passed over.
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

// dispatchRetryEvery is how long the dispatch loop waits before it tries
// again the dispatch of a dev environment that failed (dispatchFailed).
const dispatchRetryEvery = time.Minute

// dispatchFailed ends the Execution id of runID, which the dispatch could
// not start, with reason. The later dispatch of a dev environment
// (run.continued) does not end the Run: its VM, or its last save, holds
// the person's work, and a forge or a Runner error can pass. The Run
// stays queued, and the dispatch loop tries again after
// dispatchRetryEvery, until the dispatches of the Run failed in a row for
// the return wait. Then, and for each other Run, the Run ends
// (endByDispatcher), and the VM loop deletes the VM.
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

// dispatchRetries holds, for each dev environment whose later dispatch
// failed, the time of the first failure in a row and of the last. The
// Dispatcher keeps them in memory: after its restart, the count starts
// again.
type dispatchRetries struct {
	mu   sync.Mutex
	runs map[string]dispatchRetry
}

type dispatchRetry struct{ first, last time.Time }

// waits tells if the Run's last failure was less than dispatchRetryEvery
// before now.
func (r *dispatchRetries) waits(runID string, now time.Time) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	f, ok := r.runs[runID]
	return ok && now.Sub(f.last) < dispatchRetryEvery
}

// failed records a failure of the Run at now, and gives the first of the
// failures in a row.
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

// done forgets the failures of the Run.
func (r *dispatchRetries) done(runID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.runs, runID)
}

// retryDispatch ends the dispatched Execution id, which the Dispatcher
// could not start, with reason, and keeps its queued Run queued with the
// reason, for the next try. A Run that a stop ended keeps the stop.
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

// replaceLostVMs replaces the VM of each dev environment that waited for
// it to come back for the wait limit, and stops the workload of the
// Execution that waited for it.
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

// setRunVM makes the VM name the current VM of the dev environment
// runID, in tx: a row of vms, with the Run's machine kind, and runs.vm.
// It is the one place that writes runs.vm, so that each runs.vm has its
// vms row, and the two machine kinds are the same.
func setRunVM(tx *sql.Tx, runID, name string) error {
	if _, err := tx.Exec(`INSERT INTO vms (name, run_id, machine_kind) SELECT ?, id, machine_kind FROM runs
		WHERE id = ?`, name, runID); err != nil {
		return err
	}
	_, err := tx.Exec(`UPDATE runs SET vm = ? WHERE id = ?`, name, runID)
	return err
}

// lostVMs are the queued dev environments whose VM was lost at or before
// cutoff.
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

// errNotLost is replaceVM's error for a Run whose VM does not wait for
// its return any more: it came back, or the Run ended.
var errNotLost = errors.New("the Run's VM is not lost")

// replacedVM is what replaceVM did: the old VM, the new one, and the
// workloads of the Executions that waited for the old one.
type replacedVM struct {
	old, vm   string
	workloads []string
}

// replaceVM gives the queued dev environment runID, whose VM did not come
// back in wait, a new VM, in one transaction: each Execution that waits
// for the old VM ends, the new VM is the Run's VM (env-<run id>-<n>, the
// nth VM of the Run), and the VM loop deletes the old VM. A Run whose
// Execution has a machine (the VM came back) keeps its VM: errNotLost.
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

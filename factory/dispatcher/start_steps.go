package dispatcher

import (
	"context"
	"database/sql"
	"slices"

	"github.com/solidtrace/cli/dispatcherapi"
)

// startStepsIn reads the steps of the Run's current start in a terminal:
// the start of a dev environment, a take-over, or a start in a terminal. The
// start's Execution is the Run's last Execution in the interactive form that
// did not end. A Run that ended, or that runs headless, has no steps.
func startStepsIn(ctx context.Context, q contextQuerier, r dispatcherapi.Run) ([]dispatcherapi.RunStep, error) {
	if slices.Contains(endedStates, r.State) {
		return nil, nil
	}
	rows, err := q.QueryContext(ctx, `SELECT COALESCE(r.start_queued_at, r.created_at), r.take_over_by_name != '',
		e.id IS NOT NULL, COALESCE(e.after_execution != '', 0), v.name IS NOT NULL, v.created_at,
		e.placed_at, e.started_at, e.cloned_at, e.setup_at, e.ready_at
		FROM runs r
		LEFT JOIN executions e ON e.id = (SELECT id FROM executions WHERE run_id = r.id AND state != ? AND form = ?
			ORDER BY dispatched_at DESC, rowid DESC LIMIT 1)
		LEFT JOIN vms v ON v.name = r.vm
			AND (v.created_at IS NULL OR v.created_at >= COALESCE(r.start_queued_at, r.created_at))
		WHERE r.id = ?`, dispatcherapi.ExecutionEnded, dispatcherapi.FormInteractive, r.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	if !rows.Next() {
		return nil, rows.Err()
	}
	var takeOverAsked, hasExecution, onHeadlessMachine, vmMadeForStart bool
	var queued, vmCreated, placed, started, cloned, setup, ready sql.NullInt64
	if err := rows.Scan(&queued, &takeOverAsked, &hasExecution, &onHeadlessMachine, &vmMadeForStart, &vmCreated,
		&placed, &started, &cloned, &setup, &ready); err != nil || (!hasExecution && !takeOverAsked) {
		return nil, err
	}
	steps := []dispatcherapi.RunStep{{Step: dispatcherapi.StepQueued, At: timeOf(queued)}}
	// A take-over of a running Run starts on the machine of its headless
	// Execution: the Dispatcher creates no VM, and the Runner does not
	// place it.
	if !onHeadlessMachine {
		if vmMadeForStart {
			steps = append(steps, dispatcherapi.RunStep{Step: dispatcherapi.StepVMCreated, At: timeOf(vmCreated)})
		}
		steps = append(steps, dispatcherapi.RunStep{Step: dispatcherapi.StepPlaced, At: timeOf(placed)})
	}
	steps = append(steps, dispatcherapi.RunStep{Step: dispatcherapi.StepStarted, At: timeOf(started)})
	if r.Kind == dispatcherapi.RunEnvironment {
		steps = append(steps, dispatcherapi.RunStep{Step: dispatcherapi.StepCloned, At: timeOf(cloned)},
			dispatcherapi.RunStep{Step: dispatcherapi.StepSetup, At: timeOf(setup)})
	}
	return append(steps, dispatcherapi.RunStep{Step: dispatcherapi.StepReady, At: timeOf(ready)}), nil
}

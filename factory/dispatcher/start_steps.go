package dispatcher

import (
	"context"
	"database/sql"
	"slices"

	"github.com/solidtrace/cli/dispatcherapi"
)

func startStepsIn(ctx context.Context, q contextQuerier, r dispatcherapi.Run) ([]dispatcherapi.RunStep, error) {
	// An ended Run gives the steps of its last start only when that start
	// failed before shell ready, so that the CLI puts ✗ on the step that
	// failed, not on the last step that it read.
	ended := slices.Contains(endedStates, r.State)
	rows, err := q.QueryContext(ctx, `SELECT COALESCE(r.start_queued_at, r.created_at), r.take_over_by_name != '',
		e.id IS NOT NULL, COALESCE(e.form = ?, 0), COALESCE(e.after_execution != '', 0), v.name IS NOT NULL,
		v.created_at, e.placed_at, e.started_at, e.cloned_at, e.setup_at, e.ready_at
		FROM runs r
		LEFT JOIN executions e ON e.id = (SELECT id FROM executions WHERE run_id = r.id
			AND (? OR state != ? AND form = ?) ORDER BY dispatched_at DESC, rowid DESC LIMIT 1)
		LEFT JOIN vms v ON v.name = r.vm
			AND (v.created_at IS NULL OR v.created_at >= COALESCE(r.start_queued_at, r.created_at))
		WHERE r.id = ?`, dispatcherapi.FormInteractive, ended, dispatcherapi.ExecutionEnded,
		dispatcherapi.FormInteractive, r.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	if !rows.Next() {
		return nil, rows.Err()
	}
	var takeOverAsked, hasExecution, interactive, onHeadlessMachine, vmMadeForStart bool
	var queued, vmCreated, placed, started, cloned, setup, ready sql.NullInt64
	if err := rows.Scan(&queued, &takeOverAsked, &hasExecution, &interactive, &onHeadlessMachine, &vmMadeForStart,
		&vmCreated, &placed, &started, &cloned, &setup, &ready); err != nil {
		return nil, err
	}
	if ended && (!interactive || ready.Valid) || !hasExecution && !takeOverAsked {
		return nil, nil
	}
	steps := []dispatcherapi.RunStep{{Step: dispatcherapi.StepQueued, At: timeOf(queued)}}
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

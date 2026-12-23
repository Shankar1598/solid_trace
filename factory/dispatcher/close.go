package dispatcher

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
	"github.com/solidtrace/factory/forge"
)

const (
	prCheckEvery    = 5 * time.Minute
	closeAfter      = 30 * 24 * time.Hour
	closeEvery      = 30 * time.Second
	wipDeleteFor    = 24 * time.Hour
	forgeCallBudget = time.Minute
)

const (
	closePRMerged   = "pr_merged"
	closePRDeclined = "pr_declined"
	closeNoActivity = "no_activity"
)

func activeRunSQL(also ...string) string {
	return `(closed_at IS NULL AND (state IN ` + inList(len(activeStates)+len(also)) + ` OR pr_id != 0))`
}

const noLiveExecutionSQL = `NOT EXISTS (SELECT 1 FROM executions e WHERE e.run_id = runs.id AND e.state != ?)`

func activeRunArgs(also ...string) []any { return anys(slices.Concat(activeStates, also)) }

func (d *Dispatcher) closeLoop(ctx context.Context) {
	var nextCheck time.Time
	for {
		now := d.now()
		if !now.Before(nextCheck) {
			d.checkPRs(ctx, now)
			d.deleteDueWIPRefs(ctx, now)
			nextCheck = now.Add(prCheckEvery)
		}
		d.closeDecidedRuns(ctx, now)
		d.closeIdleRuns(ctx, now)
		if d.closeChecked != nil {
			d.closeChecked(now)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(d.closeEvery):
		}
	}
}

type closingRun struct {
	id, organizationID, projectID, repository, prOutcome string
	prID                                                 int
	closedAt                                             time.Time
}

func (d *Dispatcher) checkPRs(ctx context.Context, now time.Time) {
	runs, err := d.store.closingRuns(`closed_at IS NULL AND pr_id != 0 AND pr_outcome = ''`)
	if err != nil {
		d.log.Error("could not read the Runs with an open PR", "error", err)
		return
	}
	for _, r := range runs {
		if ctx.Err() != nil {
			return
		}
		outcome, err := d.prOutcome(ctx, r)
		if err != nil {
			d.log.Warn("could not check the PR of a Run: the next check tries again", "run", r.id,
				"pr", r.prID, "error", err)
			continue
		}
		if outcome == "" {
			continue
		}
		if err := d.store.savePROutcome(r.id, outcome, now); err != nil {
			d.log.Error("could not record the outcome of a Run's PR", "run", r.id, "error", err)
			continue
		}
		d.log.Info("the PR of a Run has an outcome", "run", r.id, "outcome", outcome)
	}
}

func (d *Dispatcher) closeDecidedRuns(ctx context.Context, now time.Time) {
	runs, err := d.store.closingRuns(`closed_at IS NULL AND pr_outcome != '' AND `+noLiveExecutionSQL,
		dispatcherapi.ExecutionEnded)
	if err != nil {
		d.log.Error("could not read the Runs whose PR has an outcome", "error", err)
		return
	}
	for _, r := range runs {
		if ctx.Err() != nil {
			return
		}
		reason := closePRDeclined
		if r.prOutcome == dispatcherapi.PRMerged {
			reason = closePRMerged
		}
		d.close(ctx, r, reason, now)
	}
}

func (d *Dispatcher) prOutcome(ctx context.Context, r closingRun) (string, error) {
	f, repository, err := d.runForge(r)
	if err != nil {
		return "", err
	}
	return prOutcomeOn(ctx, f, repository, r.prID)
}

func prOutcomeOn(ctx context.Context, f forge.Forge, repository string, id int) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, forgeCallBudget)
	defer cancel()
	pr, err := f.PR(ctx, repository, id)
	if err != nil {
		return "", err
	}
	switch pr.State {
	case forge.PRMerged:
		return dispatcherapi.PRMerged, nil
	case forge.PRDeclined, forge.PRSuperseded:
		return dispatcherapi.PRDeclined, nil
	}
	return "", nil
}

func (d *Dispatcher) closeIdleRuns(ctx context.Context, now time.Time) {
	runs, err := d.store.idleRuns(now.Add(-closeAfter))
	if err != nil {
		d.log.Error("could not read the Runs with no activity", "error", err)
		return
	}
	for _, r := range runs {
		if ctx.Err() != nil {
			return
		}
		d.close(ctx, r, closeNoActivity, now)
	}
}

func (d *Dispatcher) close(ctx context.Context, r closingRun, reason string, now time.Time) {
	totals := d.runSessionTotals(ctx, r.id)
	closed, err := d.store.closeRun(r.id, reason, now, totals.attributes())
	if err != nil {
		d.log.Error("could not close a Run", "run", r.id, "error", err)
		return
	}
	if !closed {
		return
	}
	d.log.Info("a Run is closed", "run", r.id, "reason", reason)
	r.closedAt = now
	d.deleteWIPRef(ctx, r, now)
}

func (d *Dispatcher) deleteDueWIPRefs(ctx context.Context, now time.Time) {
	runs, err := d.store.closingRuns(`wip_delete_due = 1`)
	if err != nil {
		d.log.Error("could not read the Runs whose work-in-progress ref is to delete", "error", err)
		return
	}
	for _, r := range runs {
		if ctx.Err() != nil {
			return
		}
		d.deleteWIPRef(ctx, r, now)
	}
}

func (d *Dispatcher) deleteWIPRef(ctx context.Context, r closingRun, now time.Time) {
	f, repository, err := d.runForge(r)
	if err == nil {
		call, cancel := context.WithTimeout(ctx, forgeCallBudget)
		err = f.DeleteWIP(call, repository, r.id)
		cancel()
	}
	if err == nil {
		if err := d.store.wipDeleteDone(r.id); err != nil {
			d.log.Error("could not record the delete of a work-in-progress ref", "run", r.id, "error", err)
		}
		return
	}
	if ctx.Err() != nil {
		return
	}
	if now.Sub(r.closedAt) < wipDeleteFor {
		d.log.Warn("could not delete the work-in-progress ref of a Closed Run: the next PR check tries again",
			"run", r.id, "error", err)
		return
	}
	d.warn(fmt.Sprintf("could not delete the work-in-progress ref of the Closed Run %s for a day: %v; "+
		"the Dispatcher does not try again, so delete it on the forge by hand", r.id, err))
	if err := d.store.wipDeleteDone(r.id); err != nil {
		d.log.Error("could not record the end of the deletes of a work-in-progress ref", "run", r.id, "error", err)
	}
}

func (d *Dispatcher) runForge(r closingRun) (forge.Forge, string, error) {
	settings, err := d.store.settings(r.organizationID, r.projectID)
	if errors.Is(err, errNotFound) {
		return nil, "", errors.New("the Run's Project has no Factory settings")
	}
	if err != nil {
		return nil, "", err
	}
	repository := r.repository
	if repository == "" {
		repository = settings.Repository
	}
	f, err := d.connectedForge(r.organizationID, repository, settings.Connection)
	return f, repository, err
}

const closingColumns = `id, organization_id, project_id, repository, pr_id, pr_outcome, closed_at FROM runs`

func (s *store) closingRuns(where string, args ...any) ([]closingRun, error) {
	rows, err := s.db.Query(`SELECT `+closingColumns+` WHERE `+where+` ORDER BY created_at, id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var runs []closingRun
	for rows.Next() {
		var r closingRun
		var closed sql.NullInt64
		if err := rows.Scan(&r.id, &r.organizationID, &r.projectID, &r.repository, &r.prID, &r.prOutcome,
			&closed); err != nil {
			return nil, err
		}
		if closed.Valid {
			r.closedAt = time.UnixMicro(closed.Int64)
		}
		runs = append(runs, r)
	}
	return runs, rows.Err()
}

func (s *store) idleRuns(before time.Time) ([]closingRun, error) {
	return s.closingRuns(`closed_at IS NULL AND `+idleSQL+` AND `+noLiveExecutionSQL,
		append(idleArgs(before), dispatcherapi.ExecutionEnded)...)
}

var idleSQL = `state NOT IN ` + inList(len(liveStates)) + `
	AND MAX(created_at, COALESCE((SELECT MAX(e.ended_at) FROM executions e WHERE e.run_id = runs.id), 0),
	COALESCE((SELECT MAX(m.accepted_at) FROM messages m WHERE m.run_id = runs.id), 0)) <= ?`

func idleArgs(before time.Time) []any { return append(anys(liveStates), before.UnixMicro()) }

// savePROutcome makes the outcome row too. A row that it cannot make must not
// stop the close of the Run, so that error is only in the log. The row is the
// last change: an error for which SQLite ends the transaction then fails the
// commit, and the next check tries all of it again.
func (s *store) savePROutcome(runID, outcome string, at time.Time) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.Exec(`UPDATE runs SET pr_outcome = ? WHERE id = ? AND closed_at IS NULL AND pr_outcome = ''`,
		outcome, runID)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n == 0 {
		return err
	}
	if err := recordEvent(tx, at, runID, eventPROutcome, map[string]any{"pr.outcome": outcome}); err != nil {
		return err
	}
	if err := insertOutcome(tx, runID, outcome, at); err != nil {
		s.log.Error("could not make the outcome row of a Run's PR: the Run has none", "run", runID, "error", err)
	}
	return s.commit(tx)
}

func (s *store) closeRun(runID, reason string, at time.Time, sessionTotals map[string]any) (bool, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	where, args := noLiveExecutionSQL, []any{at.UnixMicro(), runID, dispatcherapi.ExecutionEnded}
	if reason == closeNoActivity {
		where += ` AND ` + idleSQL
		args = append(args, idleArgs(at.Add(-closeAfter))...)
	}
	result, err := tx.Exec(`UPDATE runs SET closed_at = ?, wip_delete_due = 1
		WHERE id = ? AND closed_at IS NULL AND `+where, args...)
	if err != nil {
		return false, err
	}
	if n, err := result.RowsAffected(); err != nil || n == 0 {
		return false, err
	}
	details, err := closingTotals(tx, runID)
	if err != nil {
		return false, err
	}
	for k, v := range sessionTotals {
		details[k] = v
	}
	details["run.close_reason"] = reason
	if err := recordEvent(tx, at, runID, eventClosed, details); err != nil {
		return false, err
	}
	return true, s.commit(tx)
}

func (s *store) wipDeleteDone(runID string) error {
	_, err := s.db.Exec(`UPDATE runs SET wip_delete_due = 0 WHERE id = ?`, runID)
	return err
}

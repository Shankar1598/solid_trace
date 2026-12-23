package dispatcher

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/solidtrace/cli/dispatcherapi"
)

// detailIn reads the detail of a Run that the caller found in organizationID, on the connection of the
// caller's snapshot.
func detailIn(ctx context.Context, conn *sql.Conn, organizationID, runID string) (*dispatcherapi.RunDetail, error) {
	list, err := queryRunRows(ctx, conn, `runs r`, `r.organization_id = ? AND r.id = ?`, []any{organizationID, runID}, 1)
	if err != nil {
		return nil, err
	}
	detail := &dispatcherapi.RunDetail{Row: list.Runs[0]}
	sessions, err := sessionsIn(ctx, conn, runID)
	if err != nil {
		return nil, err
	}
	detail.Sessions = nonNil(sessions)
	if detail.Reports, err = reportsIn(ctx, conn, runID); err != nil {
		return nil, err
	}
	// A Run with no stored event has its events from before the Dispatcher kept them.
	if err := conn.QueryRowContext(ctx, `SELECT COALESCE((SELECT MIN(seq) - 1 FROM run_events WHERE run_id = r.id), r.seq)
		FROM runs r WHERE r.id = ?`, runID).Scan(&detail.EventsMissing); err != nil {
		return nil, err
	}
	if detail.Events, err = eventsIn(ctx, conn, runID); err != nil {
		return nil, err
	}
	detail.Outcome, err = outcomeIn(ctx, conn, runID)
	return detail, err
}

func reportsIn(ctx context.Context, q contextQuerier, runID string) ([]dispatcherapi.RunReport, error) {
	rows, err := q.QueryContext(ctx, `SELECT id, report_session_id, reported_at, report_outcome, report_summary,
		report_question, report_cause, report_checks, report_artifacts, report_delivered FROM executions
		WHERE run_id = ? AND report_outcome != '' ORDER BY dispatched_at, rowid`, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	reports := []dispatcherapi.RunReport{}
	var lastChecks string
	for rows.Next() {
		var r dispatcherapi.RunReport
		var at sql.NullInt64
		var artifacts string
		if err := rows.Scan(&r.ExecutionID, &r.SessionID, &at, &r.Outcome, &r.Summary, &r.Question, &r.CauseReport,
			&lastChecks, &artifacts, &r.DeliveredMessages); err != nil {
			return nil, err
		}
		r.At = timeOf(at)
		if err := unmarshalList(artifacts, &r.Artifacts); err != nil {
			return nil, err
		}
		reports = append(reports, r)
	}
	if err := rows.Err(); err != nil || len(reports) == 0 {
		return reports, err
	}
	// Only the last report keeps its checks: they can be large.
	return reports, unmarshalList(lastChecks, &reports[len(reports)-1].Checks)
}

func eventsIn(ctx context.Context, q contextQuerier, runID string) ([]json.RawMessage, error) {
	rows, err := q.QueryContext(ctx, `SELECT body FROM run_events WHERE run_id = ? ORDER BY seq`, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	events := []json.RawMessage{}
	for rows.Next() {
		var body []byte
		if err := rows.Scan(&body); err != nil {
			return nil, err
		}
		events = append(events, body)
	}
	return events, rows.Err()
}

package dispatcher

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
)

const (
	boardNotApplied  = 200
	boardWouldRefuse = 20
)

// boardIn reads the stage fields of the read of one Run, in the snapshot of
// conn. A Run with no stage record gets no field but Active.
func boardIn(ctx context.Context, conn connReader, r *dispatcherapi.Run) error {
	q := rowReader(conn)
	stage, err := runStage(q, r.ID)
	if err != nil {
		return err
	}
	r.Stage = stage
	if r.Tickets, err = ticketsOf(q, r.ID); err != nil {
		return err
	}
	if r.NotApplied, err = notAppliedIn(q, r.ID); err != nil {
		return err
	}
	if r.WouldRefuse, err = wouldRefuseIn(q, r.ID); err != nil {
		return err
	}
	if r.HeadCommit, err = boardHeadCommit(q, r.ID); err != nil {
		return err
	}
	if r.HeadCommit != "" && len(r.Tickets) > 0 {
		if err := addLastChecks(q, r); err != nil {
			return err
		}
	}
	subagents, err := subagentsIn(ctx, conn.conn, `s.run_id = ?`, r.ID)
	if err != nil {
		return err
	}
	r.Subagents = subagents[r.ID]
	return conn.conn.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM runs WHERE id = ? AND `+
		activeRunSQL(dispatcherapi.StateTakenOver)+`)`,
		slices.Concat([]any{r.ID}, activeRunArgs(dispatcherapi.StateTakenOver))...).Scan(&r.Active)
}

// The head commit of the board is the one of the newest check or would-refuse
// row of the Run. A check with no stamp has none.
func boardHeadCommit(q rowReader, runID string) (string, error) {
	var head string
	rows, err := q.Query(`SELECT head_commit FROM (
			SELECT head_commit, at, seq FROM run_checks WHERE run_id = ? AND head_commit != ''
			UNION ALL SELECT head_commit, at, seq FROM would_refuse WHERE run_id = ? AND head_commit != '')
		ORDER BY at DESC, seq DESC LIMIT 1`, runID, runID)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	if rows.Next() {
		err = rows.Scan(&head)
	}
	if err != nil {
		return "", err
	}
	return head, rows.Err()
}

func notAppliedIn(q rowReader, runID string) ([]dispatcherapi.StageChange, error) {
	rows, err := q.Query(`SELECT ticket_id, event, from_stage, to_stage, reason, actor_kind, actor_id, at
		FROM stage_changes WHERE run_id = ? AND applied = 0 ORDER BY seq DESC LIMIT ?`, runID, boardNotApplied)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []dispatcherapi.StageChange
	for rows.Next() {
		c := dispatcherapi.StageChange{}
		var at int64
		if err := rows.Scan(&c.Ticket, &c.Event, &c.From, &c.To, &c.Reason, &c.Actor.Kind, &c.Actor.ID, &at); err != nil {
			return nil, err
		}
		c.At = time.UnixMicro(at).UTC()
		out = append(out, c)
	}
	slices.Reverse(out)
	return out, rows.Err()
}

func wouldRefuseIn(q rowReader, runID string) ([]dispatcherapi.WouldRefuse, error) {
	rows, err := q.Query(`SELECT execution_id, head_commit, open_tickets, no_check_passed, review, refused, at
		FROM would_refuse
		WHERE run_id = ? ORDER BY seq DESC LIMIT ?`, runID, boardWouldRefuse)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []dispatcherapi.WouldRefuse
	for rows.Next() {
		var w dispatcherapi.WouldRefuse
		var open string
		var review sql.NullString
		var at int64
		if err := rows.Scan(&w.ExecutionID, &w.HeadCommit, &open, &w.NoCheckPassed, &review, &w.Refused, &at); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(open), &w.OpenTickets); err != nil {
			return nil, err
		}
		w.OpenTickets = nonNil(w.OpenTickets)
		var facts *dispatcherapi.ReviewFacts
		if review.Valid {
			if err := json.Unmarshal([]byte(review.String), &facts); err != nil {
				return nil, err
			}
		}
		w.Missing = gateItems(w, facts, review.Valid)
		w.Refuses = len(w.Missing) > 0
		w.At = time.UnixMicro(at).UTC()
		out = append(out, w)
	}
	slices.Reverse(out)
	return out, rows.Err()
}

// addLastChecks gives each ticket the newest check at the head commit of one
// of its test commands. A check is a check of a test command only when the
// agent ran that exact command, with white space around it cut off.
func addLastChecks(q rowReader, r *dispatcherapi.Run) error {
	rows, err := q.Query(`SELECT name, command, exit_status, passed, started_at, duration_ms, head_commit, clean
		FROM run_checks WHERE run_id = ? AND head_commit = ? ORDER BY seq DESC`, r.ID, r.HeadCommit)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var c dispatcherapi.CheckResult
		var started int64
		if err := rows.Scan(&c.Name, &c.Command, &c.ExitStatus, &c.Passed, &started, &c.DurationMS, &c.HeadCommit,
			&c.Clean); err != nil {
			return err
		}
		c.StartedAt = time.UnixMicro(started).UTC()
		command := strings.TrimSpace(c.Command)
		for i := range r.Tickets {
			t := &r.Tickets[i]
			if t.LastCheck == nil && slices.ContainsFunc(t.TestCommands, func(s string) bool {
				return strings.TrimSpace(s) == command
			}) {
				check := c
				t.LastCheck = &check
			}
		}
	}
	return rows.Err()
}

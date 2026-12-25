package dispatcher

import (
	"cmp"
	"context"
	"database/sql"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
)

const (
	maxSubagentText = 200
	maxRunSubagents = 1000
	// branchTicket is the ticket of a subagent that works on the whole
	// branch.
	branchTicket = "branch"
)

var subagentDescriptionRegex = regexp.MustCompile(`^(\S+) (\S+): `)

// subagentWorksSQL is true for a subagent s of the Execution e that works now.
// A resume is a later start of the same subagent.
const subagentWorksSQL = `(s.last_start_at IS NOT NULL AND (s.last_stop_at IS NULL OR s.last_start_at > s.last_stop_at)
	AND e.ended_at IS NULL)`

// subagentRecord is one row of the table subagents. A time of 0 is not set.
type subagentRecord struct {
	id                                        int64
	executionID, toolUseID, agentID           string
	description, agentType, askedModel, model string
	ticket, role                              string
	firstAt, lastStartAt, lastStopAt          int64
}

// merge takes the facts of another row of the same subagent.
func (r *subagentRecord) merge(o subagentRecord) {
	r.toolUseID, r.agentID = cmp.Or(r.toolUseID, o.toolUseID), cmp.Or(r.agentID, o.agentID)
	r.description, r.agentType = cmp.Or(r.description, o.description), cmp.Or(r.agentType, o.agentType)
	r.askedModel, r.model = cmp.Or(r.askedModel, o.askedModel), cmp.Or(r.model, o.model)
	r.ticket, r.role = cmp.Or(r.ticket, o.ticket), cmp.Or(r.role, o.role)
	r.firstAt = min(r.firstAt, o.firstAt)
	r.lastStartAt, r.lastStopAt = max(r.lastStartAt, o.lastStartAt), max(r.lastStopAt, o.lastStopAt)
}

// apply takes the facts of one event. The hooks arrive in any order, and some
// two times, so each fact is a minimum, a maximum, or the first or last text.
func (r *subagentRecord) apply(e dispatcherapi.SubagentEvent) {
	at := e.At.UnixMicro()
	switch e.Kind {
	case dispatcherapi.SubagentStart:
		r.firstAt, r.lastStartAt = min(r.firstAt, at), max(r.lastStartAt, at)
	case dispatcherapi.SubagentStop:
		r.lastStopAt = max(r.lastStopAt, at)
	}
	r.toolUseID, r.agentID = cmp.Or(r.toolUseID, e.ToolUseID), cmp.Or(r.agentID, e.AgentID)
	r.description, r.agentType = cmp.Or(r.description, e.Description), cmp.Or(r.agentType, e.AgentType)
	r.askedModel, r.model = cmp.Or(r.askedModel, e.AskedModel), cmp.Or(e.Model, r.model)
}

// cutSubagentText gives the first line of text, at most maxSubagentText
// characters of it. The Dispatcher cuts and never refuses: the wrapper drops an
// event that gets a 400.
func cutSubagentText(text string) string {
	text = strings.TrimSpace(text)
	if i := strings.IndexAny(text, "\r\n"); i >= 0 {
		text = strings.TrimSpace(text[:i])
	}
	return shorten(text, maxSubagentText)
}

func (d *Dispatcher) subagents(w http.ResponseWriter, r *http.Request, e storedExecution) {
	var call dispatcherapi.SubagentEvent
	const shape = "the body must be a JSON object with kind (start, link or stop) and tool_use_id or agent_id"
	if !decode(w, r, &call, shape) {
		return
	}
	for _, text := range []*string{&call.ToolUseID, &call.AgentID, &call.Description, &call.AgentType,
		&call.AskedModel, &call.Model} {
		*text = cutSubagentText(*text)
	}
	switch call.Kind {
	case dispatcherapi.SubagentStart, dispatcherapi.SubagentLink, dispatcherapi.SubagentStop:
	default:
		writeProblem(w, http.StatusBadRequest, shape)
		return
	}
	if call.ToolUseID == "" && call.AgentID == "" {
		writeProblem(w, http.StatusBadRequest, shape)
		return
	}
	if d.refuseNotRunning(w, e) {
		return
	}
	if err := d.store.saveSubagent(e.runID, e.id, call); err != nil {
		d.serverError(w, "record the subagent", err)
		return
	}
	writeJSON(w, http.StatusOK, struct{}{})
}

// saveSubagent applies one event to the row of its subagent. A Run keeps at
// most maxRunSubagents rows: the oldest that do not work go first.
func (s *store) saveSubagent(runID, executionID string, e dispatcherapi.SubagentEvent) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	found, err := subagentRecordsOf(tx, runID, e.ToolUseID, e.AgentID)
	if err != nil {
		return err
	}
	for i := range found {
		// Another Execution is another VM, with another clock.
		if found[i].executionID != executionID {
			found[i].executionID, found[i].lastStartAt, found[i].lastStopAt = executionID, 0, 0
		}
	}
	row := subagentRecord{executionID: executionID, firstAt: e.At.UnixMicro()}
	if len(found) > 0 {
		row = found[0]
		// The spawn and the start of one subagent have a row each until an
		// event gives the two ids.
		for _, other := range found[1:] {
			row.merge(other)
			if _, err := tx.Exec(`DELETE FROM subagents WHERE id = ?`, other.id); err != nil {
				return err
			}
		}
	}
	row.apply(e)
	if m := subagentDescriptionRegex.FindStringSubmatch(row.description); row.ticket == "" && m != nil {
		known := m[1] == branchTicket
		if !known {
			ticket, err := ticketOf(tx, runID, m[1])
			if err != nil {
				return err
			}
			known = ticket != nil
		}
		if known {
			row.ticket, row.role = m[1], m[2]
		}
	}
	values := []any{row.executionID, row.toolUseID, row.agentID, row.description, row.agentType, row.askedModel,
		row.model, row.ticket, row.role, row.firstAt, row.lastStartAt, row.lastStopAt}
	if len(found) > 0 {
		if _, err := tx.Exec(`UPDATE subagents SET execution_id = ?, tool_use_id = NULLIF(?, ''),
			agent_id = NULLIF(?, ''), description = ?, agent_type = ?, asked_model = ?, model = ?, ticket_id = ?, role = ?,
			first_at = ?, last_start_at = NULLIF(?, 0), last_stop_at = NULLIF(?, 0) WHERE id = ?`,
			append(values, row.id)...); err != nil {
			return err
		}
		return tx.Commit()
	}
	if _, err := tx.Exec(`INSERT INTO subagents (execution_id, tool_use_id, agent_id, description, agent_type,
		asked_model, model, ticket_id, role, first_at, last_start_at, last_stop_at, run_id)
		VALUES (?, NULLIF(?, ''), NULLIF(?, ''), ?, ?, ?, ?, ?, ?, ?, NULLIF(?, 0), NULLIF(?, 0), ?)`,
		append(values, runID)...); err != nil {
		return err
	}
	// SQLite reads a negative LIMIT as no limit.
	if _, err := tx.Exec(`DELETE FROM subagents WHERE id IN (
		SELECT s.id FROM subagents s JOIN executions e ON e.id = s.execution_id WHERE s.run_id = ?
		ORDER BY `+subagentWorksSQL+`, s.first_at, s.id
		LIMIT max((SELECT COUNT(*) FROM subagents WHERE run_id = ?) - ?, 0))`,
		runID, runID, maxRunSubagents); err != nil {
		return err
	}
	return tx.Commit()
}

func subagentRecordsOf(q rowReader, runID, toolUseID, agentID string) ([]subagentRecord, error) {
	rows, err := q.Query(`SELECT id, execution_id, COALESCE(tool_use_id, ''), COALESCE(agent_id, ''), description,
		agent_type, asked_model, model, ticket_id, role, first_at, COALESCE(last_start_at, 0),
		COALESCE(last_stop_at, 0)
		FROM subagents WHERE run_id = ? AND (tool_use_id = NULLIF(?, '') OR agent_id = NULLIF(?, ''))
		ORDER BY id`, runID, toolUseID, agentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []subagentRecord
	for rows.Next() {
		var r subagentRecord
		if err := rows.Scan(&r.id, &r.executionID, &r.toolUseID, &r.agentID, &r.description, &r.agentType,
			&r.askedModel, &r.model, &r.ticket, &r.role, &r.firstAt, &r.lastStartAt, &r.lastStopAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// subagentsIn gives the subagents of each Run that match where, oldest first.
// A row with no start is left out. A foreground subagent has two rows until it
// ends: one of its spawn, with only a tool_use_id, and one of its start, with
// only an agent_id. So the second kind is left out while the first one works.
func subagentsIn(ctx context.Context, q contextQuerier, where string,
	args ...any) (map[string][]dispatcherapi.Subagent, error) {
	rows, err := q.QueryContext(ctx, `SELECT s.run_id, s.execution_id, s.tool_use_id IS NULL, s.agent_id IS NULL,
		s.description, s.agent_type, COALESCE(NULLIF(s.model, ''), s.asked_model), s.ticket_id, s.role, s.first_at,
		s.last_start_at, COALESCE(s.last_stop_at, 0), e.ended_at, `+subagentWorksSQL+`
		FROM subagents s JOIN executions e ON e.id = s.execution_id
		WHERE `+where+` AND s.last_start_at IS NOT NULL ORDER BY s.first_at, s.id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type read struct {
		dispatcherapi.Subagent
		runID              string
		noToolUse, noAgent bool
	}
	var all []read
	spawnWorks := map[string]bool{}
	for rows.Next() {
		var r read
		var firstAt, lastStartAt, lastStopAt int64
		var executionEnd sql.NullInt64
		if err := rows.Scan(&r.runID, &r.ExecutionID, &r.noToolUse, &r.noAgent, &r.Description, &r.AgentType, &r.Model,
			&r.Ticket, &r.Role, &firstAt, &lastStartAt, &lastStopAt, &executionEnd, &r.Working); err != nil {
			return nil, err
		}
		r.StartedAt = time.UnixMicro(firstAt).UTC()
		if !r.Working {
			end := lastStopAt
			if end < lastStartAt {
				end = executionEnd.Int64
			}
			at := time.UnixMicro(end).UTC()
			r.EndedAt = &at
		}
		if r.Working && r.noAgent {
			spawnWorks[r.ExecutionID] = true
		}
		all = append(all, r)
	}
	out := map[string][]dispatcherapi.Subagent{}
	for _, r := range all {
		if !r.noToolUse || !spawnWorks[r.ExecutionID] {
			out[r.runID] = append(out[r.runID], r.Subagent)
		}
	}
	return out, rows.Err()
}

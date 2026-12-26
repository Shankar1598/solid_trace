package dispatcher

import (
	"cmp"
	"context"
	"database/sql"
	"net/http"
	"regexp"
	"slices"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
)

const (
	maxSubagentText = 200
	maxRunSubagents = 1000
	branchTicket    = "branch"
)

var subagentDescriptionRegex = regexp.MustCompile(`^(\S+) (\S+): `)

// A resume is a later start of the same subagent.
const subagentWorksSQL = `(s.last_start_at IS NOT NULL AND (s.last_stop_at IS NULL OR s.last_start_at > s.last_stop_at)
	AND e.ended_at IS NULL)`

type subagentRecord struct {
	id                                        int64
	executionID, toolUseID, agentID           string
	description, agentType, askedModel, model string
	ticket, role                              string
	firstAt, lastStartAt, lastStopAt          int64
}

// fill gives r each text of o that r does not have.
func (r *subagentRecord) fill(o subagentRecord) {
	r.toolUseID, r.agentID = cmp.Or(r.toolUseID, o.toolUseID), cmp.Or(r.agentID, o.agentID)
	r.description, r.agentType = cmp.Or(r.description, o.description), cmp.Or(r.agentType, o.agentType)
	r.askedModel, r.model = cmp.Or(r.askedModel, o.askedModel), cmp.Or(r.model, o.model)
	r.ticket, r.role = cmp.Or(r.ticket, o.ticket), cmp.Or(r.role, o.role)
}

func (r *subagentRecord) merge(o subagentRecord) {
	r.fill(o)
	r.firstAt = min(r.firstAt, o.firstAt)
	r.lastStartAt, r.lastStopAt = max(r.lastStartAt, o.lastStartAt), max(r.lastStopAt, o.lastStopAt)
}

// The hooks arrive in any order, and some arrive two times. So each fact is a
// minimum, a maximum, or the first or last text.
func (r *subagentRecord) apply(e dispatcherapi.SubagentEvent) {
	at := e.At.UnixMicro()
	switch e.Kind {
	case dispatcherapi.SubagentStart:
		r.firstAt, r.lastStartAt = min(r.firstAt, at), max(r.lastStartAt, at)
	case dispatcherapi.SubagentStop:
		r.lastStopAt = max(r.lastStopAt, at)
	}
	r.fill(subagentRecord{toolUseID: e.ToolUseID, agentID: e.AgentID, description: e.Description,
		agentType: e.AgentType, askedModel: e.AskedModel})
	r.model = cmp.Or(e.Model, r.model)
}

func (d *Dispatcher) subagents(w http.ResponseWriter, r *http.Request, e storedExecution) {
	var call dispatcherapi.SubagentEvent
	const shape = "the body must be a JSON object with kind (start, link or stop) and tool_use_id or agent_id"
	if !decode(w, r, &call, shape) {
		return
	}
	// The Dispatcher cuts a long text and does not refuse it: the wrapper drops an
	// event that gets a 400.
	for _, text := range []*string{&call.ToolUseID, &call.AgentID, &call.Description, &call.AgentType,
		&call.AskedModel, &call.Model} {
		*text = firstLine(*text, maxSubagentText)
	}
	kinds := []string{dispatcherapi.SubagentStart, dispatcherapi.SubagentLink, dispatcherapi.SubagentStop}
	if !slices.Contains(kinds, call.Kind) || call.ToolUseID == "" && call.AgentID == "" {
		writeProblem(w, http.StatusBadRequest, shape)
		return
	}
	if d.refuseNotRunning(w, e) {
		return
	}
	// An agent can send any time, and JSON has no time after the year 9999. An
	// old time stays, because the clock of a VM can be behind.
	now := d.now()
	if call.At = call.At.UTC(); call.At.Year() < 2000 || call.At.After(now.Add(24*time.Hour)) {
		call.At = now
	}
	if err := d.store.saveSubagent(e.runID, e.id, call); err != nil {
		d.serverError(w, "record the subagent", err)
		return
	}
	writeJSON(w, http.StatusOK, struct{}{})
}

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
	// A new row has the id 0, so SQLite gives it one.
	if _, err := tx.Exec(`INSERT INTO subagents (id, run_id, execution_id, tool_use_id, agent_id, description,
		agent_type, asked_model, model, ticket_id, role, first_at, last_start_at, last_stop_at)
		VALUES (NULLIF(?, 0), ?, ?, NULLIF(?, ''), NULLIF(?, ''), ?, ?, ?, ?, ?, ?, ?, NULLIF(?, 0), NULLIF(?, 0))
		ON CONFLICT (id) DO UPDATE SET execution_id = excluded.execution_id, tool_use_id = excluded.tool_use_id,
			agent_id = excluded.agent_id, description = excluded.description, agent_type = excluded.agent_type,
			asked_model = excluded.asked_model, model = excluded.model, ticket_id = excluded.ticket_id,
			role = excluded.role, first_at = excluded.first_at, last_start_at = excluded.last_start_at,
			last_stop_at = excluded.last_stop_at`,
		row.id, runID, row.executionID, row.toolUseID, row.agentID, row.description, row.agentType, row.askedModel,
		row.model, row.ticket, row.role, row.firstAt, row.lastStartAt, row.lastStopAt); err != nil {
		return err
	}
	if len(found) > 0 {
		return tx.Commit()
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

type subagentRow struct {
	dispatcherapi.Subagent
	runID              string
	noToolUse, noAgent bool
	lastStartAt        int64
	lastStopAt         int64
	executionEnd       sql.NullInt64
	hidden             bool
}

// A foreground subagent has no event with its two ids until it ends, so it has
// two rows: one of its spawn, with only a tool_use_id, and one of its start,
// with only an agent_id. A call that fails, or an Execution that ends, leaves
// the two for ever. No id tells which two rows are one subagent, so each spawn
// row hides the first start row that can be its own. A spawn that ended is not
// the spawn of a subagent that first started after that end.
func hideSecondSubagentRows(rows []*subagentRow) {
	starts := map[string][]*subagentRow{} // by Execution
	for _, r := range rows {
		if r.noToolUse {
			starts[r.ExecutionID] = append(starts[r.ExecutionID], r)
		}
	}
	for _, spawn := range rows {
		if !spawn.noAgent {
			continue
		}
		free := starts[spawn.ExecutionID]
		i := slices.IndexFunc(free, func(start *subagentRow) bool {
			return !start.StartedAt.Before(spawn.StartedAt) &&
				(spawn.lastStopAt == 0 || start.StartedAt.UnixMicro() <= spawn.lastStopAt) &&
				(spawn.AgentType == "" || start.AgentType == "" || spawn.AgentType == start.AgentType)
		})
		if i < 0 {
			continue
		}
		start := free[i]
		starts[spawn.ExecutionID] = slices.Delete(free, i, i+1)
		start.hidden = true
		spawn.AgentType = cmp.Or(spawn.AgentType, start.AgentType)
		spawn.Model = cmp.Or(spawn.Model, start.Model)
		// The end of the spawn stays, unless the hidden row started again after it.
		if spawn.lastStopAt == 0 || start.lastStartAt > spawn.lastStopAt {
			spawn.lastStartAt = max(spawn.lastStartAt, start.lastStartAt)
			spawn.lastStopAt = max(spawn.lastStopAt, start.lastStopAt)
		}
	}
}

// subagentsIn gives the subagents of each Run, in the order of their starts.
// The rows that where selects must have each row of an Execution or none, else
// a second row of a subagent can show.
func subagentsIn(ctx context.Context, q contextQuerier, where string,
	args ...any) (map[string][]dispatcherapi.Subagent, error) {
	rows, err := q.QueryContext(ctx, `SELECT s.run_id, s.execution_id, s.tool_use_id IS NULL, s.agent_id IS NULL,
		s.description, s.agent_type, COALESCE(NULLIF(s.model, ''), s.asked_model), s.ticket_id, s.role, s.first_at,
		s.last_start_at, COALESCE(s.last_stop_at, 0), e.ended_at
		FROM subagents s JOIN executions e ON e.id = s.execution_id
		WHERE `+where+` AND s.last_start_at IS NOT NULL ORDER BY s.first_at, s.id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var all []*subagentRow
	for rows.Next() {
		r := &subagentRow{}
		var firstAt int64
		if err := rows.Scan(&r.runID, &r.ExecutionID, &r.noToolUse, &r.noAgent, &r.Description, &r.AgentType, &r.Model,
			&r.Ticket, &r.Role, &firstAt, &r.lastStartAt, &r.lastStopAt,
			&r.executionEnd); err != nil {
			return nil, err
		}
		r.StartedAt = time.UnixMicro(firstAt).UTC()
		all = append(all, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	hideSecondSubagentRows(all)
	out := map[string][]dispatcherapi.Subagent{}
	for _, r := range all {
		if r.hidden {
			continue
		}
		// A stop before the last start is from before a resume.
		stopped := r.lastStopAt >= r.lastStartAt
		r.Working = !stopped && !r.executionEnd.Valid
		if !r.Working {
			end := r.executionEnd.Int64
			if stopped {
				end = r.lastStopAt
			}
			at := time.UnixMicro(end).UTC()
			r.EndedAt = &at
		}
		out[r.runID] = append(out[r.runID], r.Subagent)
	}
	return out, nil
}

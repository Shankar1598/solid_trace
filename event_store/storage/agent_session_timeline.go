package storage

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/solidtrace/event_store/pkg/chsql"
)

type AgentTimelineStep struct {
	ID                              uuid.UUID
	Time                            time.Time
	Path                            string
	Version                         uint32
	Offset                          uint64
	Line, Role                      string
	Text                            string
	ToolName, ToolUseID, SubagentID string
	Model, Effort, Level            string
	UUID, SourceUUID                string
	Tokens                          *AgentStepTokens
	CostUSD                         *float64
	Cut                             bool
}

type AgentStepTokens struct {
	Input, Output, CacheRead, CacheWrite uint64
}

type AgentTimelineCursor struct {
	Time    time.Time `json:"t"`
	Path    string    `json:"p"`
	Version uint32    `json:"v"`
	Offset  uint64    `json:"o"`
}

func (s AgentTimelineStep) CursorOf() AgentTimelineCursor {
	return AgentTimelineCursor{Time: s.Time, Path: s.Path, Version: s.Version, Offset: s.Offset}
}

type AgentTimelinePage struct {
	Paths  []string
	After  *AgentTimelineCursor
	From   *AgentTimelineCursor
	Newest bool
	Limit  int
	Search string
	Role   string
}

func agentSessionLogs(projectID uint32, session AgentSessionTotals, paths []string) string {
	c := ClickHouseColumns{}
	var files []string
	for _, f := range session.Files {
		if !isTranscript(f.Path) || !slices.Contains(paths, f.Path) {
			continue
		}
		files = append(files, fmt.Sprintf("(file = %s AND %s = %d)", chsql.String(f.Path), c.Attribute(NumberAttribute, "agent.raw.version"), f.Version))
	}
	if len(files) == 0 {
		files = []string{"0"}
	}
	return fmt.Sprintf("project_id = %d AND service = %s AND toDate(time) >= toDate(%s) AND toDate(time) <= toDate(%s) AND %s = %s AND (%s)",
		projectID, chsql.String(session.Repository), chsql.Time(session.FirstDay), chsql.Time(session.LastDay),
		c.Attribute(StringAttribute, "agent.session_id"), chsql.String(session.SessionID.String()), strings.Join(files, " OR "))
}

func (s *ClickHouseLogs) AgentSessionTimeline(ctx context.Context, projectID uint32, session AgentSessionTotals, page AgentTimelinePage) (steps []AgentTimelineStep, err error) {
	c := ClickHouseColumns{}
	str := func(key string) string { return "ifNull(" + c.Attribute(StringAttribute, key) + ", '')" }
	num := func(key string) string { return c.Attribute(NumberAttribute, key) }
	own := "ifNull(parseDateTime64BestEffortOrNull(" + c.Attribute(StringAttribute, "original.time") + ", 6, 'UTC'), time)"
	version, offset := "toUInt32(ifNull("+num("agent.raw.version")+", 0))", "toUInt64(ifNull("+num("agent.raw.offset")+", 0))"
	direction, past := "", ">"
	if page.Newest {
		direction, past = " DESC", "<"
	}
	order := own + direction + ", file" + direction + ", " + version + direction + ", " + offset + direction
	place := own + ", file, " + version + ", " + offset

	where := agentSessionLogs(projectID, session, page.Paths) + " AND " + str("agent.role") + " != ''"
	inner := ""
	if page.Role != "" {
		inner += " AND " + str("agent.role") + " = " + chsql.String(page.Role)
	}
	if page.Search != "" {
		inner += " AND positionCaseInsensitiveUTF8(message, " + chsql.String(page.Search) + ") > 0"
	}
	if page.After != nil {
		a := page.After
		inner += fmt.Sprintf(" AND (%s) %s (%s, %s, %d, %d)", place, past, chsql.Time(a.Time), chsql.String(a.Path), a.Version, a.Offset)
	}
	if f := page.From; f != nil {
		inner += fmt.Sprintf(" AND (%s) %s= (%s, %s, %d, %d)", place, past, chsql.Time(f.Time), chsql.String(f.Path), f.Version, f.Offset)
	}
	query := fmt.Sprintf(`SELECT id, %s, file, %s, %s, %s, %s, message, %s, %s, %s, %s, %s, ifNull(level, ''),
		%s, %s, %s, %s, %s, ifNull(%s, false), %s, %s
		FROM logs WHERE %s AND id IN (SELECT id FROM logs WHERE %s%s ORDER BY %s LIMIT %d)
		ORDER BY %s`,
		own, version, offset, str("agent.line"), str("agent.role"), str("agent.tool_name"), str("agent.tool_use_id"),
		str("agent.subagent_id"), str("agent.model"), str("agent.effort"),
		num("agent.tokens.input"), num("agent.tokens.output"), num("agent.tokens.cache_read"), num("agent.tokens.cache_write"),
		num("agent.cost_usd"), c.Attribute(BoolAttribute, "solidtrace.truncated"),
		str("agent.uuid"), str("agent.source_uuid"), where, where, inner, order, page.Limit+1, order)
	began := time.Now()
	defer func() { recordStatement(ctx, query, began, err) }()
	rows, err := s.conn.Query(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("read the agent session timeline: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var (
			step                                 AgentTimelineStep
			input, output, cacheRead, cacheWrite *float64
		)
		if err := rows.Scan(&step.ID, &step.Time, &step.Path, &step.Version, &step.Offset, &step.Line, &step.Role,
			&step.Text, &step.ToolName, &step.ToolUseID, &step.SubagentID, &step.Model, &step.Effort, &step.Level,
			&input, &output, &cacheRead, &cacheWrite, &step.CostUSD, &step.Cut, &step.UUID, &step.SourceUUID); err != nil {
			return nil, fmt.Errorf("read the agent session timeline: %w", err)
		}
		step.Time = step.Time.UTC()
		if strings.HasSuffix(step.Line, "tool_use") && step.ToolName != "" {
			step.Text = strings.TrimPrefix(step.Text, step.ToolName+" ")
		}
		if output != nil {
			step.Tokens = &AgentStepTokens{Input: uintOf(input), Output: uintOf(output), CacheRead: uintOf(cacheRead), CacheWrite: uintOf(cacheWrite)}
		}
		steps = append(steps, step)
	}
	return steps, rows.Err()
}

func (s AgentSessionTotals) Paths() []string {
	paths := make([]string, 0, len(s.Files))
	for _, f := range s.Files {
		paths = append(paths, f.Path)
	}
	return paths
}

func uintOf(f *float64) uint64 {
	if f == nil || *f < 0 {
		return 0
	}
	return uint64(*f)
}

func (s *ClickHouseLogs) AgentSubagentCalls(ctx context.Context, projectID uint32, session AgentSessionTotals) (calls map[string]string, err error) {
	c := ClickHouseColumns{}
	subagent := c.Attribute(StringAttribute, "agent.subagent_id")
	query := fmt.Sprintf("SELECT %s, any(ifNull(%s, '')) FROM logs WHERE %s AND isNotNull(%s) GROUP BY 1",
		subagent, c.Attribute(StringAttribute, "agent.tool_use_id"), agentSessionLogs(projectID, session, session.Paths()), subagent)
	began := time.Now()
	defer func() { recordStatement(ctx, query, began, err) }()
	rows, err := s.conn.Query(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("read the agent session's subagents: %w", err)
	}
	defer rows.Close()
	calls = map[string]string{}
	for rows.Next() {
		var id *string
		var toolUseID string
		if err := rows.Scan(&id, &toolUseID); err != nil {
			return nil, fmt.Errorf("read the agent session's subagents: %w", err)
		}
		if id != nil {
			calls[*id] = toolUseID
		}
	}
	return calls, rows.Err()
}

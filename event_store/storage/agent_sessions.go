package storage

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
)

var agentSessionsMigration = clickHouseMigration{version: 11201, statements: []string{
	`CREATE TABLE IF NOT EXISTS agent_sessions (
		project_id UInt32,
		day Date,
		session_id UUID,
		path String,
		version UInt32,
		first_time SimpleAggregateFunction(min, DateTime64(6, 'UTC')),
		last_time SimpleAggregateFunction(max, DateTime64(6, 'UTC')),
		user_id SimpleAggregateFunction(any, UInt64),
		harness SimpleAggregateFunction(any, String),
		repository SimpleAggregateFunction(any, String),
		folder SimpleAggregateFunction(any, String),
		run_id SimpleAggregateFunction(any, String),
		factory_project SimpleAggregateFunction(any, String),
		parent_session_id SimpleAggregateFunction(max, String),
		input_tokens SimpleAggregateFunction(sum, UInt64),
		output_tokens SimpleAggregateFunction(sum, UInt64),
		cache_read_tokens SimpleAggregateFunction(sum, UInt64),
		cache_write_tokens SimpleAggregateFunction(sum, UInt64),
		price_cost_usd SimpleAggregateFunction(sum, Float64),
		replies SimpleAggregateFunction(sum, UInt64),
		unpriced_replies SimpleAggregateFunction(sum, UInt64),
		last_reply SimpleAggregateFunction(max, Tuple(UInt64, String)),
		last_cost_state SimpleAggregateFunction(max, Tuple(UInt64, Float64)),
		person_messages SimpleAggregateFunction(sum, UInt64),
		turns SimpleAggregateFunction(sum, UInt64),
		tool_calls SimpleAggregateFunction(sum, UInt64),
		has_start SimpleAggregateFunction(max, UInt8),
		flags SimpleAggregateFunction(groupBitOr, UInt8)
	) ENGINE = AggregatingMergeTree
	PARTITION BY (project_id, day)
	ORDER BY (project_id, session_id, day, path, version)
	SETTINGS storage_policy = '` + ClickHouseStoragePolicy + `', non_replicated_deduplication_window = ` + fmt.Sprint(agentFilesDedupWindow),
}}

var agentSessionTitlesMigration = clickHouseMigration{version: 11202, statements: []string{
	`ALTER TABLE agent_sessions ADD COLUMN IF NOT EXISTS title SimpleAggregateFunction(max, Tuple(UInt8, UInt64, String))`,
}}

var agentSessionEffortMigration = clickHouseMigration{version: 11203, statements: []string{
	`ALTER TABLE agent_sessions ADD COLUMN IF NOT EXISTS last_reply_effort SimpleAggregateFunction(max, Tuple(UInt64, String))`,
}}

var agentSessionCurrentStepMigration = clickHouseMigration{version: 11206, statements: []string{
	`ALTER TABLE agent_sessions
		ADD COLUMN IF NOT EXISTS last_person_message SimpleAggregateFunction(max, Tuple(UInt64, String)),
		ADD COLUMN IF NOT EXISTS last_agent_text SimpleAggregateFunction(max, Tuple(UInt64, String)),
		ADD COLUMN IF NOT EXISTS last_tool_call SimpleAggregateFunction(max, Tuple(UInt64, String, String)),
		ADD COLUMN IF NOT EXISTS last_line_kind SimpleAggregateFunction(max, Tuple(UInt64, String))`,
}}

var agentSessionTaskListMigration = clickHouseMigration{version: 11207, statements: []string{
	`ALTER TABLE agent_sessions ADD COLUMN IF NOT EXISTS task_list SimpleAggregateFunction(max, String)`,
}}

const (
	AgentTitleFirstMessage uint8 = 0
	AgentTitleAI           uint8 = 1
	AgentTitleCustom       uint8 = 2
)

type AgentTitle struct {
	Kind  uint8
	Order uint64
	Text  string
}

func (t AgentTitle) After(u AgentTitle) bool {
	if t.Kind != u.Kind {
		return t.Kind > u.Kind
	}
	if t.Order != u.Order {
		return t.Order > u.Order
	}
	return t.Text > u.Text
}

type CurrentStep struct {
	PersonMessage             string
	AgentText                 string
	ToolName, ToolDescription string
	LastLineKind              string
}

type CurrentStepEnds struct {
	PersonMessage, AgentText, ToolCall, LastLineKind uint64
}

var NoActivity = time.Unix(0, 0).UTC()

type AgentSessionDay struct {
	SessionID        uuid.UUID
	Day              time.Time
	Path             string
	Version          uint32
	First            time.Time
	Last             time.Time
	Session          AgentSession
	Input            uint64
	Output           uint64
	CacheRead        uint64
	CacheWrite       uint64
	PriceCost        float64
	Replies          uint64
	UnpricedReplies  uint64
	LastReplyEnd     uint64
	LastModel        string
	LastEffort       string
	LastCostStateEnd uint64
	TotalCostUSD     float64
	PersonMessages   uint64
	Turns            uint64
	ToolCalls        uint64
	HasStart         bool
	Flags            uint8
	Title            AgentTitle
	CurrentStep      CurrentStep
	CurrentStepEnds  CurrentStepEnds
	TaskList         string
}

const AgentTaskListFile = "/solidtrace/tasks.json"

func IsSubagentFile(path string) bool {
	return strings.HasPrefix(path, "subagents/") || strings.Contains(path, "/subagents/")
}

func isTranscript(path string) bool {
	return strings.HasSuffix(path, ".jsonl")
}

func IsMainTranscript(path string) bool {
	return isTranscript(path) && !strings.Contains(path, "/")
}

func (s *ClickHouseLogs) insertAgentSessions(ctx context.Context, projectID uint32, days []AgentSessionDay) error {
	block, err := s.conn.PrepareBatch(ctx, `INSERT INTO agent_sessions (project_id, day, session_id, path, version,
		first_time, last_time, user_id, harness, repository, folder, run_id, factory_project, parent_session_id,
		input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, price_cost_usd, replies, unpriced_replies,
		last_reply, last_cost_state, person_messages, turns, tool_calls, has_start, flags, title, last_reply_effort,
		last_person_message, last_agent_text, last_tool_call, last_line_kind, task_list)`)
	if err != nil {
		return err
	}
	defer block.Abort()
	for _, d := range days {
		var hasStart uint8
		if d.HasStart {
			hasStart = 1
		}
		step, ends := d.CurrentStep, d.CurrentStepEnds
		if err := block.Append(projectID, LogDay(d.Day), d.SessionID, d.Path, d.Version, d.First.UTC(), d.Last.UTC(),
			uint64(d.Session.UserID), d.Session.Harness, d.Session.Repository, d.Session.Folder, d.Session.RunID,
			d.Session.Project, d.Session.ParentSessionID, d.Input, d.Output, d.CacheRead, d.CacheWrite, d.PriceCost,
			d.Replies, d.UnpricedReplies, []any{d.LastReplyEnd, d.LastModel}, []any{d.LastCostStateEnd, d.TotalCostUSD},
			d.PersonMessages, d.Turns, d.ToolCalls, hasStart, d.Flags, []any{d.Title.Kind, d.Title.Order, d.Title.Text},
			[]any{d.LastReplyEnd, d.LastEffort}, []any{ends.PersonMessage, step.PersonMessage}, []any{ends.AgentText, step.AgentText},
			[]any{ends.ToolCall, step.ToolName, step.ToolDescription}, []any{ends.LastLineKind, step.LastLineKind},
			d.TaskList); err != nil {
			return err
		}
	}
	return block.Send()
}

type AgentSessionTotals struct {
	SessionID                            uuid.UUID
	First, Last                          time.Time
	UserID                               int64
	Harness                              string
	Repository                           string
	Folder                               string
	RunID                                string
	Project                              string
	ParentSessionID                      string
	Model                                string
	Effort                               string
	Title                                string
	CurrentStep                          CurrentStep
	TaskList                             string
	TaskListVersion                      uint32
	Input, Output, CacheRead, CacheWrite uint64
	CostUSD                              *float64
	PersonMessages, Turns, ToolCalls     uint64
	Subagents                            int
	Flags                                []string
	FirstDay, LastDay                    time.Time
	Files                                []AgentSessionFile
}

type AgentSessionFile struct {
	Path        string
	Version     uint32
	First, Last time.Time
}

type agentFileTotals struct {
	path                                 string
	version                              uint32
	first, last                          time.Time
	input, output, cacheRead, cacheWrite uint64
	priceCost                            float64
	replies, unpriced                    uint64
	replyEnd                             uint64
	model, effort                        string
	costEnd                              uint64
	stateCost                            float64
	person, turns, toolCalls             uint64
	hasStart                             bool
	firstDay, lastDay                    time.Time
	title                                string
	step                                 CurrentStep
	taskList                             string
}

func (s *ClickHouseLogs) AgentSessionTotals(ctx context.Context, projectID uint32, sessionIDs ...uuid.UUID) ([]AgentSessionTotals, error) {
	if len(sessionIDs) == 0 {
		return s.agentSessionTotals(ctx, projectID, AgentSessionOrder{}, "")
	}
	return s.agentSessionTotals(ctx, projectID, AgentSessionOrder{}, ` AND session_id IN ?`, sessionIDs)
}

type AgentSessionFilter struct {
	From, To   time.Time
	UserID     int64
	Repository string
	Project    string
	Run        string
	AlsoRuns   []string
	Order      AgentSessionOrder
}

const (
	AgentSessionsOfRuns  = "run"
	AgentSessionsOfNoRun = "none"
)

func (s *ClickHouseLogs) AgentSessionList(ctx context.Context, projectID uint32, f AgentSessionFilter) ([]AgentSessionTotals, error) {
	inDays, inRange := `day >= toDate(?)`, `max(last_time) >= ? AND min(first_time) <= ?`
	daysArgs, rangeArgs := []any{f.From.Add(-time.Hour)}, []any{f.From, f.To}
	if len(f.AlsoRuns) > 0 {
		inDays, inRange = `(`+inDays+` OR run_id IN ?)`, `(`+inRange+` OR any(run_id) IN ?)`
		daysArgs, rangeArgs = append(daysArgs, f.AlsoRuns), append(rangeArgs, f.AlsoRuns)
	}
	selected := `SELECT session_id FROM agent_sessions WHERE project_id = ? AND ` + inDays
	args := append([]any{projectID}, daysArgs...)
	if f.UserID != 0 {
		selected += ` AND user_id = ?`
		args = append(args, uint64(f.UserID))
	}
	if f.Repository != "" {
		selected += ` AND repository = ?`
		args = append(args, f.Repository)
	}
	if f.Project != "" {
		selected += ` AND factory_project = ?`
		args = append(args, f.Project)
	}
	switch f.Run {
	case AgentSessionsOfRuns:
		selected += ` AND run_id != ''`
	case AgentSessionsOfNoRun:
		selected += ` AND run_id = ''`
	}
	selected += ` AND endsWith(path, '.jsonl') GROUP BY session_id, day, path, version HAVING ` + inRange
	args = append(args, rangeArgs...)
	return s.agentSessionTotals(ctx, projectID, f.Order, ` AND session_id IN (`+selected+`)`, args...)
}

func (s *ClickHouseLogs) AgentSessionRepositories(ctx context.Context, projectID uint32, from time.Time) ([]string, error) {
	return s.agentSessionValues(ctx, "repository", projectID, from)
}

func (s *ClickHouseLogs) AgentSessionFactoryProjects(ctx context.Context, projectID uint32, from time.Time) ([]string, error) {
	return s.agentSessionValues(ctx, "factory_project", projectID, from)
}

func (s *ClickHouseLogs) agentSessionValues(ctx context.Context, column string, projectID uint32, from time.Time) ([]string, error) {
	rows, err := s.conn.Query(ctx, `SELECT DISTINCT `+column+` FROM agent_sessions
		WHERE project_id = ? AND day >= toDate(?) AND `+column+` != '' ORDER BY `+column, projectID, from.Add(-time.Hour))
	if err != nil {
		return nil, fmt.Errorf("read agent session %s values: %w", column, err)
	}
	defer rows.Close()
	values := []string{}
	for rows.Next() {
		var value string
		if err := rows.Scan(&value); err != nil {
			return nil, fmt.Errorf("read agent session %s values: %w", column, err)
		}
		values = append(values, value)
	}
	return values, rows.Err()
}

func (s *ClickHouseLogs) agentSessionTotals(ctx context.Context, projectID uint32, order AgentSessionOrder, condition string, conditionArgs ...any) ([]AgentSessionTotals, error) {
	query := `SELECT session_id, path, max(version) AS newest, min(first_time), max(last_time), any(user_id), any(harness),
		any(repository), any(folder), any(run_id), any(factory_project), max(parent_session_id), sum(input_tokens),
		sum(output_tokens), sum(cache_read_tokens), sum(cache_write_tokens), sum(price_cost_usd), sum(replies),
		sum(unpriced_replies), tupleElement(max(last_reply), 1), tupleElement(max(last_reply), 2),
		tupleElement(max(last_cost_state), 1), tupleElement(max(last_cost_state), 2),
		sum(person_messages), sum(turns), sum(tool_calls), max(has_start), groupBitOr(flags), min(day), max(day),
		tupleElement(max(title), 3), tupleElement(max(last_reply_effort), 2),
		tupleElement(max(last_person_message), 2), tupleElement(max(last_agent_text), 2),
		tupleElement(max(last_tool_call), 2), tupleElement(max(last_tool_call), 3), tupleElement(max(last_line_kind), 2),
		argMax(task_list, version)
		FROM agent_sessions WHERE project_id = ?` + condition + ` GROUP BY session_id, path, if(endsWith(path, '` + AgentTaskListFile + `'), 0, version) ORDER BY session_id, path, newest`
	rows, err := s.conn.Query(ctx, query, append([]any{projectID}, conditionArgs...)...)
	if err != nil {
		return nil, fmt.Errorf("read agent sessions: %w", err)
	}
	defer rows.Close()
	var (
		all   []AgentSessionTotals
		files [][]agentFileTotals
		flags []uint8
	)
	for rows.Next() {
		var (
			t        AgentSessionTotals
			f        agentFileTotals
			userID   uint64
			hasStart uint8
			bits     uint8
		)
		if err := rows.Scan(&t.SessionID, &f.path, &f.version, &f.first, &f.last, &userID, &t.Harness, &t.Repository,
			&t.Folder, &t.RunID, &t.Project, &t.ParentSessionID, &f.input, &f.output, &f.cacheRead, &f.cacheWrite,
			&f.priceCost, &f.replies, &f.unpriced, &f.replyEnd, &f.model, &f.costEnd, &f.stateCost,
			&f.person, &f.turns, &f.toolCalls, &hasStart, &bits, &f.firstDay, &f.lastDay, &f.title, &f.effort,
			&f.step.PersonMessage, &f.step.AgentText, &f.step.ToolName, &f.step.ToolDescription, &f.step.LastLineKind,
			&f.taskList); err != nil {
			return nil, fmt.Errorf("read agent sessions: %w", err)
		}
		t.UserID, f.hasStart = int64(userID), hasStart != 0
		n := len(all) - 1
		if n < 0 || all[n].SessionID != t.SessionID {
			all, files, flags = append(all, t), append(files, nil), append(flags, 0)
			n++
		} else if all[n].ParentSessionID < t.ParentSessionID {
			all[n].ParentSessionID = t.ParentSessionID
		}
		files[n], flags[n] = append(files[n], f), flags[n]|bits
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read agent sessions: %w", err)
	}
	for i := range all {
		sumAgentFiles(&all[i], files[i], flags[i])
	}
	order.sortSessions(all)
	return all, nil
}

const (
	AgentSortLast   = "last"
	AgentSortStart  = "start"
	AgentSortTokens = "tokens"
	AgentSortCost   = "cost"
)

func IsAgentSort(sort string) bool {
	return sort == AgentSortLast || sort == AgentSortStart || sort == AgentSortTokens || sort == AgentSortCost
}

type AgentSessionOrder struct {
	Sort      string
	Ascending bool
}

func (o AgentSessionOrder) sortSessions(sessions []AgentSessionTotals) {
	sign := -1
	if o.Ascending {
		sign = 1
	}
	slices.SortFunc(sessions, func(a, b AgentSessionTotals) int {
		var c int
		switch o.Sort {
		case AgentSortStart:
			c = sign * a.First.Compare(b.First)
		case AgentSortTokens:
			c = sign * cmp.Compare(a.Tokens(), b.Tokens())
		case AgentSortCost:
			switch {
			case a.CostUSD == nil && b.CostUSD == nil:
			case a.CostUSD == nil:
				c = 1
			case b.CostUSD == nil:
				c = -1
			default:
				c = sign * cmp.Compare(*a.CostUSD, *b.CostUSD)
			}
		default:
			c = sign * a.Last.Compare(b.Last)
		}
		if c != 0 {
			return c
		}
		return strings.Compare(a.SessionID.String(), b.SessionID.String())
	})
}

func (t AgentSessionTotals) Tokens() uint64 {
	return t.Input + t.Output + t.CacheRead + t.CacheWrite
}

func sumAgentFiles(t *AgentSessionTotals, files []agentFileTotals, flags uint8) {
	highest := map[string]uint32{}
	subagents := map[string]bool{}
	active := make([]bool, len(files))
	for i := range files {
		f := &files[i]
		active[i] = isTranscript(f.path) && f.last.After(NoActivity)
		if !f.last.After(NoActivity) {
			f.last = f.first
		}
	}
	transcripts := slices.Contains(active, true)
	for i, f := range files {
		if !transcripts || active[i] {
			if t.First.IsZero() || f.first.Before(t.First) {
				t.First = f.first
			}
			if f.last.After(t.Last) {
				t.Last = f.last
			}
		}
		if i == 0 || f.firstDay.Before(t.FirstDay) {
			t.FirstDay = f.firstDay
		}
		if f.lastDay.After(t.LastDay) {
			t.LastDay = f.lastDay
		}
		highest[f.path] = max(highest[f.path], f.version)
		if strings.HasSuffix(f.path, ".jsonl") && IsSubagentFile(f.path) {
			subagents[f.path] = true
		}
	}
	var (
		priceCost         float64
		replies, unpriced uint64
		partial           bool
		main              *agentFileTotals
	)
	for i := range files {
		f := &files[i]
		if f.version != highest[f.path] {
			continue
		}
		t.Files = append(t.Files, AgentSessionFile{Path: f.path, Version: f.version, First: f.first, Last: f.last})
		t.Input, t.Output, t.CacheRead, t.CacheWrite = t.Input+f.input, t.Output+f.output, t.CacheRead+f.cacheRead, t.CacheWrite+f.cacheWrite
		t.PersonMessages, t.Turns, t.ToolCalls = t.PersonMessages+f.person, t.Turns+f.turns, t.ToolCalls+f.toolCalls
		priceCost, replies, unpriced = priceCost+f.priceCost, replies+f.replies, unpriced+f.unpriced
		partial = partial || !f.hasStart
		if f.taskList != "" {
			t.TaskList, t.TaskListVersion = f.taskList, f.version
		}
		if IsMainTranscript(f.path) && (main == nil || f.last.After(main.last)) {
			main = f
		}
	}
	t.Subagents = len(subagents)
	switch {
	case main != nil && main.costEnd > main.replyEnd:
		t.CostUSD = &main.stateCost
	case unpriced == 0 && replies > 0:
		t.CostUSD = &priceCost
	}
	if main != nil {
		t.Model, t.Effort, t.Title, t.CurrentStep = main.model, main.effort, main.title, main.step
	}
	t.Flags = agentSessionFlags(flags, partial)
}

func agentSessionFlags(flags uint8, partial bool) []string {
	names := []string{}
	if flags&AgentFlagCut != 0 {
		names = append(names, "cut")
	}
	if partial {
		names = append(names, "partial")
	}
	if flags&AgentFlagTrimmed != 0 {
		names = append(names, "trimmed")
	}
	return names
}

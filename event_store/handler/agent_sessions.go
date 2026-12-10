package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"github.com/solidtrace/event_store/models"
	"github.com/solidtrace/event_store/pkg/logger"
	"github.com/solidtrace/event_store/storage"
)

type AgentSessionReader interface {
	AgentSessionList(ctx context.Context, projectID uint32, filter storage.AgentSessionFilter) ([]storage.AgentSessionTotals, error)
	AgentSessionRepositories(ctx context.Context, projectID uint32, from time.Time) ([]string, error)
	AgentSessionFactoryProjects(ctx context.Context, projectID uint32, from time.Time) ([]string, error)
	AgentSessionTotals(ctx context.Context, projectID uint32, sessionIDs ...uuid.UUID) ([]storage.AgentSessionTotals, error)
	AgentSessionTimeline(ctx context.Context, projectID uint32, session storage.AgentSessionTotals, page storage.AgentTimelinePage) ([]storage.AgentTimelineStep, error)
	AgentSubagentCalls(ctx context.Context, projectID uint32, session storage.AgentSessionTotals) (map[string]string, error)
	RunEvents(ctx context.Context, projectID uint32, runID string) ([]models.Log, error)
	ReadAgentRawLine(ctx context.Context, projectID uint32, sessionID uuid.UUID, path string, version uint32, offset uint64) (storage.AgentRawLine, bool, error)
}

type AgentSessionsHandler struct {
	sessions AgentSessionReader
}

func NewAgentSessionsHandler(sessions AgentSessionReader) *AgentSessionsHandler {
	return &AgentSessionsHandler{sessions: sessions}
}

func RegisterAgentQueryRoutes(app *fiber.App, h *AgentSessionsHandler) {
	app.Post("/api/:project_id/agent-sessions", h.List)
	app.Post("/api/:project_id/agent-sessions/by-id", h.ByID)
	app.Post("/api/:project_id/agent-sessions/:session_id", h.Show)
	app.Post("/api/:project_id/agent-sessions/:session_id/line", h.RawLine)
}

const (
	agentSessionsTimeout = 30 * time.Second
	agentSessionsLimit   = 500
)

type agentSessionsRequest struct {
	From       *time.Time `json:"from"`
	To         *time.Time `json:"to"`
	UserID     int64      `json:"user_id"`
	Repository string     `json:"repository"`
	Project    string     `json:"project"`
	Run        string     `json:"run"`
	AlsoRuns   []string   `json:"also_runs"`
	Limit      int        `json:"limit"`
	Sort       string     `json:"sort"`
	Direction  string     `json:"direction"`
}

type (
	agentSessionsAnswer struct {
		AgentSessions []agentSessionRow   `json:"agent_sessions"`
		Totals        agentSessionsTotals `json:"totals"`
		More          bool                `json:"more"`
		Repositories  []string            `json:"repositories"`
		Projects      []string            `json:"projects"`
	}
	agentSessionRow struct {
		ID              string            `json:"id"`
		First           time.Time         `json:"first"`
		Last            time.Time         `json:"last"`
		UserID          int64             `json:"user_id"`
		Harness         string            `json:"harness"`
		Repository      string            `json:"repository"`
		Folder          string            `json:"folder"`
		RunID           string            `json:"run_id"`
		Project         string            `json:"project"`
		ParentSessionID string            `json:"parent_session_id"`
		Model           string            `json:"model"`
		Effort          string            `json:"effort"`
		Title           string            `json:"title"`
		CurrentStep     *agentCurrentStep `json:"current_step,omitempty"`
		TaskList        json.RawMessage   `json:"task_list,omitempty"`
		TaskListVersion uint32            `json:"task_list_version,omitempty"`
		Input           uint64            `json:"input_tokens"`
		Output          uint64            `json:"output_tokens"`
		CacheRead       uint64            `json:"cache_read_tokens"`
		CacheWrite      uint64            `json:"cache_write_tokens"`
		CostUSD         *float64          `json:"cost_usd"`
		PersonMessages  uint64            `json:"person_messages"`
		Turns           uint64            `json:"turns"`
		ToolCalls       uint64            `json:"tool_calls"`
		Subagents       int               `json:"subagents"`
		Flags           []string          `json:"flags"`
	}
	agentCurrentStep struct {
		PersonMessage string         `json:"person_message,omitempty"`
		AgentText     string         `json:"agent_text,omitempty"`
		ToolCall      *agentToolCall `json:"tool_call,omitempty"`
		LastLineKind  string         `json:"last_line_kind,omitempty"`
	}
	agentToolCall struct {
		Name        string `json:"name"`
		Description string `json:"description,omitempty"`
	}
	agentSessionsTotals struct {
		AgentSessions int      `json:"agent_sessions"`
		Input         uint64   `json:"input_tokens"`
		Output        uint64   `json:"output_tokens"`
		CacheRead     uint64   `json:"cache_read_tokens"`
		CacheWrite    uint64   `json:"cache_write_tokens"`
		CostUSD       *float64 `json:"cost_usd"`
		NoCost        int      `json:"no_cost"`
	}
)

func (h *AgentSessionsHandler) List(c *fiber.Ctx) error {
	projectID, err := parseProjectID(c)
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "the Project id must be a number"})
	}
	var req agentSessionsRequest
	if err := c.BodyParser(&req); err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "the body must be JSON, its times RFC 3339 times"})
	}
	if req.From == nil || req.To == nil || req.To.Before(*req.From) {
		return c.Status(400).JSON(fiber.Map{"error": "from and to must be times, from before to"})
	}
	if req.Run != "" && req.Run != storage.AgentSessionsOfRuns && req.Run != storage.AgentSessionsOfNoRun {
		return c.Status(400).JSON(fiber.Map{"error": `run must be "run", "none" or absent`})
	}
	if len(req.AlsoRuns) > agentSessionsLimit {
		return c.Status(400).JSON(fiber.Map{"error": fmt.Sprintf("give at most %d also_runs", agentSessionsLimit)})
	}
	if req.Limit < 0 || req.Limit > agentSessionsLimit {
		return c.Status(400).JSON(fiber.Map{"error": "limit must be from 1 to 500"})
	}
	if req.Sort != "" && !storage.IsAgentSort(req.Sort) {
		return c.Status(400).JSON(fiber.Map{"error": "sort must be last, start, tokens or cost"})
	}
	if req.Direction != "" && req.Direction != "desc" && req.Direction != "asc" {
		return c.Status(400).JSON(fiber.Map{"error": "direction must be desc or asc"})
	}
	limit := req.Limit
	if limit == 0 {
		limit = agentSessionsLimit
	}

	ctx, cancel := context.WithTimeout(storage.TagRead(c.UserContext(), projectID, storage.ReadAgentSessions), agentSessionsTimeout)
	defer cancel()
	sessions, err := h.sessions.AgentSessionList(ctx, projectID, storage.AgentSessionFilter{
		From: *req.From, To: *req.To, UserID: req.UserID, Repository: req.Repository, Project: req.Project, Run: req.Run,
		AlsoRuns: req.AlsoRuns, Order: storage.AgentSessionOrder{Sort: req.Sort, Ascending: req.Direction == "asc"},
	})
	if err != nil {
		logger.L.Error("Reading the Agent sessions failed", "project_id", projectID, "error", err)
		return c.Status(500).JSON(fiber.Map{"error": "Internal error"})
	}
	repositories, err := h.sessions.AgentSessionRepositories(ctx, projectID, *req.From)
	if err != nil {
		logger.L.Error("Reading the Agent sessions' repositories failed", "project_id", projectID, "error", err)
		return c.Status(500).JSON(fiber.Map{"error": "Internal error"})
	}

	projects, err := h.sessions.AgentSessionFactoryProjects(ctx, projectID, *req.From)
	if err != nil {
		logger.L.Error("Reading the Projects of the Agent sessions' Runs failed", "project_id", projectID, "error", err)
		return c.Status(500).JSON(fiber.Map{"error": "Internal error"})
	}

	answer := agentSessionsAnswer{AgentSessions: []agentSessionRow{}, Repositories: repositories, Projects: projects, More: len(sessions) > limit}
	answer.Totals = sumAgentSessions(sessions)
	for _, s := range sessions[:min(limit, len(sessions))] {
		answer.AgentSessions = append(answer.AgentSessions, agentSessionRowOf(s))
	}
	return c.JSON(answer)
}

func (h *AgentSessionsHandler) ByID(c *fiber.Ctx) error {
	projectID, err := parseProjectID(c)
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "the Project id must be a number"})
	}
	ids, problem := parseSessionIDs(c)
	if problem != "" {
		return c.Status(400).JSON(fiber.Map{"error": problem})
	}
	rows := []agentSessionRow{}
	if len(ids) == 0 {
		return c.JSON(fiber.Map{"agent_sessions": rows})
	}

	ctx, cancel := context.WithTimeout(storage.TagRead(c.UserContext(), projectID, storage.ReadAgentSessions), agentSessionsByIDTimeout)
	defer cancel()
	sessions, err := h.sessions.AgentSessionTotals(ctx, projectID, ids...)
	if err != nil {
		logger.L.Error("Reading the Agent sessions by id failed", "project_id", projectID, "error", err)
		return c.Status(500).JSON(fiber.Map{"error": "Internal error"})
	}
	for _, s := range sessions {
		rows = append(rows, agentSessionRowOf(s))
	}
	return c.JSON(fiber.Map{"agent_sessions": rows})
}

const agentSessionsByIDTimeout = 10 * time.Second

func parseSessionIDs(c *fiber.Ctx) ([]uuid.UUID, string) {
	var req struct {
		SessionIDs []string `json:"session_ids"`
	}
	if err := c.BodyParser(&req); err != nil {
		return nil, "the body must be JSON"
	}
	if len(req.SessionIDs) > agentSessionsLimit {
		return nil, fmt.Sprintf("give at most %d session_ids", agentSessionsLimit)
	}
	ids := make([]uuid.UUID, 0, len(req.SessionIDs))
	for _, s := range req.SessionIDs {
		id, err := uuid.Parse(s)
		if err != nil {
			return nil, "each session_id must be a UUID"
		}
		ids = append(ids, id)
	}
	return ids, ""
}

func sumAgentSessions(sessions []storage.AgentSessionTotals) agentSessionsTotals {
	var t agentSessionsTotals
	var cost float64
	for _, s := range sessions {
		t.AgentSessions++
		t.Input, t.Output, t.CacheRead, t.CacheWrite = t.Input+s.Input, t.Output+s.Output, t.CacheRead+s.CacheRead, t.CacheWrite+s.CacheWrite
		if s.CostUSD == nil {
			t.NoCost++
		} else {
			cost += *s.CostUSD
			t.CostUSD = &cost
		}
	}
	return t
}

func agentSessionRowOf(s storage.AgentSessionTotals) agentSessionRow {
	return agentSessionRow{
		ID: s.SessionID.String(), First: s.First.UTC(), Last: s.Last.UTC(), UserID: s.UserID, Harness: s.Harness,
		Repository: s.Repository, Folder: s.Folder, RunID: s.RunID, Project: s.Project, ParentSessionID: s.ParentSessionID,
		Model: s.Model, Effort: s.Effort, Title: s.Title, Input: s.Input, Output: s.Output, CacheRead: s.CacheRead, CacheWrite: s.CacheWrite,
		CostUSD: s.CostUSD, PersonMessages: s.PersonMessages, Turns: s.Turns, ToolCalls: s.ToolCalls,
		Subagents: s.Subagents, Flags: s.Flags, CurrentStep: currentStepOf(s.CurrentStep),
		TaskList: json.RawMessage(s.TaskList), TaskListVersion: s.TaskListVersion,
	}
}

func currentStepOf(s storage.CurrentStep) *agentCurrentStep {
	if s == (storage.CurrentStep{}) {
		return nil
	}
	step := &agentCurrentStep{PersonMessage: s.PersonMessage, AgentText: s.AgentText, LastLineKind: s.LastLineKind}
	if s.ToolName != "" {
		step.ToolCall = &agentToolCall{Name: s.ToolName, Description: s.ToolDescription}
	}
	return step
}

package handler

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"github.com/solidtrace/event_store/config"
	"github.com/solidtrace/event_store/ingestgap"
	"github.com/solidtrace/event_store/logquery"
	"github.com/solidtrace/event_store/models"
	"github.com/solidtrace/event_store/pkg/clock"
	"github.com/solidtrace/event_store/pkg/logger"
	"github.com/solidtrace/event_store/storage"
)

const (
	defaultScanBudget = 1500 * time.Millisecond
	defaultQueryLogs  = 200
	maxQueryLogs      = 1000
	maxTableRows      = 10000
)

type LogsHandler struct {
	clickHouse *storage.ClickHouseLogs
	waiting    interface {
		WaitingLogBatch(projectID uint32, now time.Time) (storage.WaitingLogBatch, bool, error)
	}
	sql        *storage.ClickHouseSQL
	settings   ConsoleSettings
	clock      clock.Clock
	ScanBudget time.Duration
	HeavyReads *HeavyReads
	IngestGap  ingestgap.Gap
}

func NewLogsHandler(clickHouse *storage.ClickHouseLogs, sql *storage.ClickHouseSQL, settings ConsoleSettings, clock clock.Clock) *LogsHandler {
	return &LogsHandler{
		clickHouse: clickHouse, waiting: clickHouse, sql: sql, settings: settings, clock: clock, ScanBudget: defaultScanBudget,
		HeavyReads: NewHeavyReads(config.DefaultLogsHeavyReadSlots(runtime.NumCPU())),
	}
}

type queryRequest struct {
	Query            string              `json:"query"`
	From             time.Time           `json:"from"`
	To               time.Time           `json:"to"`
	Limit            int                 `json:"limit"`
	Cursor           string              `json:"cursor"`
	TimeoutSeconds   *float64            `json:"timeout_seconds"`
	AfterBatch       json.RawMessage     `json:"after_batch"`
	Totals           bool                `json:"totals"`
	Parameters       map[string][]string `json:"parameters"`
	HoldIfIncomplete bool                `json:"hold_if_incomplete"`
	budgetOptions
}

const (
	maxParameterValues      = 100
	maxParameterValueLength = 1000
)

func parametersProblem(parameters map[string][]string) fiber.Map {
	for name, values := range parameters {
		if len(values) > maxParameterValues {
			return fiber.Map{"error": fmt.Sprintf("parameters: %s has more than %d values", name, maxParameterValues)}
		}
		for _, v := range values {
			if len(v) > maxParameterValueLength {
				return fiber.Map{"error": fmt.Sprintf("parameters: a value of %s is longer than %d bytes", name, maxParameterValueLength)}
			}
		}
	}
	return nil
}

func (h *LogsHandler) Query(c *fiber.Ctx) error {
	projectID, err := parseProjectID(c)
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": err.Error()})
	}
	var req queryRequest
	if err := c.BodyParser(&req); err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "body must be JSON with query, from and to"})
	}
	if problem := parametersProblem(req.Parameters); problem != nil {
		return c.Status(400).JSON(problem)
	}
	read := "query"
	if req.AfterBatch != nil {
		read = "match"
	}
	run, problem := startRun(c, read, req.TimeoutSeconds)
	if problem != nil {
		return c.Status(400).JSON(problem)
	}
	defer run.end()
	if req.AfterBatch != nil {
		return h.afterBatch(c, run, projectID, req)
	}
	if problem := rangeProblem(req.From, req.To); problem != nil {
		return c.Status(400).JSON(problem)
	}
	limit, ok := limitOf(req.Limit)
	if !ok {
		return c.Status(400).JSON(fiber.Map{"error": "limit must be a positive whole number"})
	}
	var after *storage.LogPosition
	left := -1
	if req.Cursor != "" {
		if after, left, err = decodeCursor(req.Cursor); err != nil {
			return c.Status(400).JSON(fiber.Map{"error": "invalid cursor"})
		}
	}
	query, err := h.compile(projectID, req.Query, logquery.Bounds{From: req.From, To: req.To, Now: h.clock.Now()}, req.Parameters)
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"errors": queryErrors(req.Query, err)})
	}

	held, err := h.holdIfIncomplete(projectID, req.HoldIfIncomplete)
	if err != nil {
		logger.L.Error("Checking whether a Project's Logs are complete failed", "project_id", projectID, "error", err)
		return c.Status(500).JSON(fiber.Map{"error": "Internal error"})
	}
	if held != nil {
		return run.answer(c, fiber.Map{"incomplete": held})
	}

	from, to := query.Range()
	budget := req.budgetOptions
	budget.CheckBudget = budget.CheckBudget && req.Cursor == ""
	if answered, err := h.sizeUp(c, run, projectID, req.Query, query, from, to, budget); answered {
		return err
	}
	if req.Cursor == "" {
		if answered, err := h.holdSlot(c, run, projectID, req.Query, budget); answered {
			return err
		}
	}
	if query.Table() {
		run.ctx = storage.TagRead(run.ctx, projectID, storage.ReadTable)
		return h.table(c, run, projectID, query, from, to, req.Totals)
	}
	if take, ok := query.Take(); ok && (req.Cursor == "" || left < 0) {
		left = take
	}
	if left >= 0 {
		limit = min(limit, left)
	}
	page, err := h.clickHouse.ScanLogs(run.ctx, storage.LogScan{
		ProjectID: projectID,
		From:      from,
		To:        to,
		After:     after,
		Where:     func(cols storage.LogColumns) storage.Filter { return query.Filter(cols) },
		Limit:     limit,
		Budget:    h.ScanBudget,
	})
	if err != nil {
		if run.timedOut() {
			return run.stopped(c, shorterRange)
		}
		if run.replaced() {
			return run.answerReplaced(c)
		}
		logger.L.Error("Log query failed", "project_id", projectID, "error", err)
		return c.Status(500).JSON(fiber.Map{"error": "Internal error"})
	}
	var next *string
	if left >= 0 {
		left -= len(page.Logs)
	}
	if page.Next != nil && left != 0 {
		cursor := encodeCursor(*page.Next, left)
		next = &cursor
	}
	return run.answer(c, fiber.Map{"logs": page.Logs, "next_cursor": next})
}

func (h *LogsHandler) afterBatch(c *fiber.Ctx, run *run, projectID uint32, req queryRequest) error {
	afterBatch, after, ok := parseAfterBatch(req.AfterBatch)
	if !ok {
		return c.Status(400).JSON(fiber.Map{"error": "after_batch must be a Log batch id, or empty to arm a Monitor"})
	}
	limit, ok := limitOf(req.Limit)
	if !ok {
		return c.Status(400).JSON(fiber.Map{"error": "limit must be a positive whole number"})
	}
	query, err := h.compile(projectID, req.Query, logquery.Bounds{Now: h.clock.Now()}, nil)
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"errors": queryErrors(req.Query, err)})
	}
	if query.Table() {
		return c.Status(400).JSON(fiber.Map{"errors": []fiber.Map{{
			"message": "only a Query that returns Logs can read the Logs ingested after a batch, and this one returns a table",
		}}})
	}
	if take, ok := query.Take(); ok {
		limit = min(limit, take)
	}

	var found storage.IngestedLogs
	if afterBatch == "" {
		found.Logs = []models.Log{}
		found.Cursor, err = h.clickHouse.LogIngestCursor(projectID)
	} else {
		found, err = h.clickHouse.ScanLogsIngestedAfter(run.ctx, storage.IngestedLogScan{
			ProjectID: projectID,
			After:     after,
			Where:     func(cols storage.LogColumns) storage.Filter { return query.Filter(cols) },
			Limit:     limit,
		})
	}
	if err != nil {
		if run.timedOut() {
			return run.stopped(c, "too many Logs were ingested since the last run to read in time")
		}
		logger.L.Error("Log query after a batch failed", "project_id", projectID, "error", err)
		return c.Status(500).JSON(fiber.Map{"error": "Internal error"})
	}
	return run.answer(c, fiber.Map{
		"logs":          found.Logs,
		"next_cursor":   nil,
		"ingest_cursor": found.Cursor.String(),
		"total":         found.Total,
	})
}

func parseAfterBatch(raw json.RawMessage) (text string, after uuid.UUID, ok bool) {
	if string(raw) == "null" || json.Unmarshal(raw, &text) != nil {
		return "", uuid.Nil, false
	}
	if text == "" {
		return "", uuid.Nil, true
	}
	after, err := uuid.Parse(text)
	return text, after, err == nil
}

func limitOf(requested int) (limit int, ok bool) {
	if requested < 0 {
		return 0, false
	}
	if requested == 0 {
		return defaultQueryLogs, true
	}
	return min(requested, maxQueryLogs), true
}

func (h *LogsHandler) table(c *fiber.Ctx, run *run, projectID uint32, query *logquery.Query, from, to time.Time, totals bool) error {
	rows, truncated, err := h.scanTable(run, projectID, query, from, to, true)
	if err != nil {
		return h.tableFailed(c, run, projectID, err)
	}
	table := fiber.Map{
		"columns":   query.Columns(),
		"rows":      rows,
		"truncated": truncated,
		"fill_gaps": query.FillGaps() && !truncated,
		"from":      from.UTC().Format(time.RFC3339Nano),
		"to":        to.UTC().Format(time.RFC3339Nano),
	}
	if totalsQuery, ok := query.Totals(); totals && ok {
		rows, truncated, err := h.scanTable(run, projectID, totalsQuery, from, to, false)
		if err != nil {
			return h.tableFailed(c, run, projectID, err)
		}
		table["totals"] = fiber.Map{"columns": totalsQuery.Columns(), "rows": rows, "truncated": truncated}
	}
	return run.answer(c, fiber.Map{"table": table})
}

func (h *LogsHandler) scanTable(run *run, projectID uint32, query *logquery.Query, from, to time.Time, bins bool) ([][]any, bool, error) {
	scan := storage.TableScan{
		ProjectID: projectID,
		From:      from,
		To:        to,
		Where:     func(cols storage.LogColumns) storage.Filter { return query.Filter(cols) },
		Select:    func(cols storage.LogColumns) string { return query.Select(cols) },
		Query:     func(logs string) string { return query.TableSQL(logs, maxTableRows+1) },
		Now:       h.clock.Now(),
	}
	if b, ok := query.Bins(); ok && bins {
		scan.Bins = &storage.TableBins{Size: b.Size, Query: b.Key, Limit: maxTableRows + 1}
	}
	raw, err := h.clickHouse.ScanLogTable(run.ctx, scan)
	if err != nil {
		return nil, false, err
	}
	truncated := len(raw) > maxTableRows
	raw = raw[:min(len(raw), maxTableRows)]
	rows := make([][]any, len(raw))
	for i, r := range raw {
		rows[i] = query.Row(r)
	}
	return rows, truncated, nil
}

func (h *LogsHandler) tableFailed(c *fiber.Ctx, run *run, projectID uint32, err error) error {
	if run.timedOut() {
		return run.stopped(c, shorterRange)
	}
	if run.replaced() {
		return run.answerReplaced(c)
	}
	logger.L.Error("Log table query failed", "project_id", projectID, "error", err)
	return c.Status(500).JSON(fiber.Map{"error": "Internal error"})
}

func (h *LogsHandler) Validate(c *fiber.Ctx) error {
	projectID, err := parseProjectID(c)
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": err.Error()})
	}
	var req struct {
		Query string `json:"query"`
	}
	if err := c.BodyParser(&req); err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "body must be JSON with query"})
	}
	var source *string
	if name := logquery.SourceOf(req.Query); name != "" {
		source = &name
	}
	query, err := h.compile(projectID, req.Query, logquery.Bounds{Now: h.clock.Now()}, nil)
	if err != nil {
		return c.JSON(fiber.Map{
			"errors": queryErrors(req.Query, err), "source": source, "chips": nil, "stages": []logquery.Stage{}, "parameters": []string{},
		})
	}
	parameters := query.Parameters()
	if parameters == nil {
		parameters = []string{}
	}
	return c.JSON(fiber.Map{
		"errors": []logquery.Problem{}, "source": source, "chips": query.Chips(), "stages": query.Stages(), "parameters": parameters,
	})
}

func (h *LogsHandler) compile(projectID uint32, text string, bounds logquery.Bounds, values map[string][]string) (*logquery.Query, error) {
	query, err := logquery.Compile(text, bounds, values)
	if err != nil {
		return nil, err
	}
	slug, err := h.settings.ProjectSlug(projectID)
	if err != nil {
		logger.L.Error("Reading the Project's slug failed", "project_id", projectID, "error", err)
		return query, nil
	}
	if err := logquery.CheckSource(text, slug); err != nil {
		return nil, err
	}
	return query, nil
}

func (h *LogsHandler) Get(c *fiber.Ctx) error {
	projectID, err := parseProjectID(c)
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": err.Error()})
	}
	id, err := uuid.Parse(c.Params("log_id"))
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "Invalid Log id"})
	}
	var at *time.Time
	if value := c.Query("time"); value != "" {
		t, err := time.Parse(time.RFC3339Nano, value)
		if err != nil {
			return c.Status(400).JSON(fiber.Map{"error": "time must be an RFC 3339 time"})
		}
		at = &t
	}
	log, found, err := h.clickHouse.LogByID(storage.TagRead(c.UserContext(), projectID, storage.ReadLogByID), projectID, id, at)
	if err != nil {
		logger.L.Error("Log fetch failed", "project_id", projectID, "log_id", id, "error", err)
		return c.Status(500).JSON(fiber.Map{"error": "Internal error"})
	}
	if !found {
		return c.Status(404).JSON(fiber.Map{"error": "Log not found"})
	}
	return c.JSON(log)
}

func rangeProblem(from, to time.Time) fiber.Map {
	if from.IsZero() || to.IsZero() || to.Before(from) {
		return fiber.Map{"error": "from and to must be RFC 3339 times, from no later than to"}
	}
	return nil
}

func queryErrors(source string, err error) []logquery.Problem {
	var queryErr *logquery.Error
	if errors.As(err, &queryErr) {
		return []logquery.Problem{logquery.ProblemOf(source, queryErr)}
	}
	return []logquery.Problem{{Message: err.Error(), Line: 1, Column: 1, EndLine: 1, EndColumn: 1}}
}

func encodeCursor(at storage.LogPosition, left int) string {
	text := fmt.Sprintf("%s|%s", at.Time.UTC().Format(time.RFC3339Nano), at.ID)
	if left >= 0 {
		text += "|" + strconv.Itoa(left)
	}
	return base64.RawURLEncoding.EncodeToString([]byte(text))
}

func decodeCursor(cursor string) (*storage.LogPosition, int, error) {
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return nil, 0, err
	}
	parts := strings.Split(string(raw), "|")
	if len(parts) != 2 && len(parts) != 3 {
		return nil, 0, errors.New("invalid cursor")
	}
	at, err := time.Parse(time.RFC3339Nano, parts[0])
	if err != nil {
		return nil, 0, err
	}
	logID, err := uuid.Parse(parts[1])
	if err != nil {
		return nil, 0, err
	}
	left := -1
	if len(parts) == 3 {
		if left, err = strconv.Atoi(parts[2]); err != nil || left < 0 {
			return nil, 0, errors.New("invalid cursor")
		}
	}
	return &storage.LogPosition{Time: at, ID: logID}, left, nil
}

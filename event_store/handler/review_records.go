package handler

import (
	"context"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"github.com/solidtrace/event_store/pkg/logger"
	"github.com/solidtrace/event_store/storage"
)

type ReviewRecordReader interface {
	ReviewRecords(ctx context.Context, projectID uint32) ([]storage.ReviewRecord, error)
	ReviewRecordsOfSessions(ctx context.Context, projectID uint32, ids []uuid.UUID) ([]storage.ReviewRecord, error)
	ReviewRecordJSON(ctx context.Context, projectID uint32, id uuid.UUID) (string, bool, error)
}

type ReviewRecordsHandler struct {
	records ReviewRecordReader
}

func NewReviewRecordsHandler(records ReviewRecordReader) *ReviewRecordsHandler {
	return &ReviewRecordsHandler{records: records}
}

func RegisterReviewRecordRoutes(app *fiber.App, h *ReviewRecordsHandler) {
	app.Post("/api/:project_id/review-records", h.List)
	app.Post("/api/:project_id/review-records/record", h.Show)
	app.Post("/api/:project_id/review-records/sessions", h.OfSessions)
}

const reviewRecordsLimit = 500

type (
	reviewRecordRow struct {
		Key                   string    `json:"key"`
		ID                    string    `json:"id"`
		SessionID             string    `json:"session_id"`
		Path                  string    `json:"path"`
		Version               uint32    `json:"version"`
		Offset                uint64    `json:"offset"`
		StoredAt              time.Time `json:"stored_at"`
		PR                    string    `json:"pr"`
		Round                 uint32    `json:"round"`
		Title                 string    `json:"title"`
		Findings              uint32    `json:"findings"`
		Fixed                 uint32    `json:"fixed"`
		Missed                uint32    `json:"missed"`
		ConfirmationsNotGiven uint32    `json:"confirmations_not_given"`
	}
	reviewRecordsAnswer struct {
		ReviewRecords []listedReviewRecord `json:"review_records"`
		More          bool                 `json:"more"`
	}
	listedReviewRecord struct {
		reviewRecordRow
		Earlier int `json:"earlier"`
	}
	reviewRecordRequest struct {
		Key string `json:"key"`
		ID  string `json:"id"`
	}
	reviewRecordAnswer struct {
		ReviewRecord reviewRecordRow `json:"review_record"`
		Record       string          `json:"record"`
		Rounds       []reviewRound   `json:"rounds"`
	}
	reviewRound struct {
		ID        string    `json:"id"`
		SessionID string    `json:"session_id"`
		Path      string    `json:"path"`
		Version   uint32    `json:"version"`
		Offset    uint64    `json:"offset"`
		Round     uint32    `json:"round"`
		StoredAt  time.Time `json:"stored_at"`
	}
)

func (h *ReviewRecordsHandler) List(c *fiber.Ctx) error {
	projectID, err := parseProjectID(c)
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "the Project id must be a number"})
	}
	var req struct {
		Limit int `json:"limit"`
	}
	if len(c.Body()) > 0 {
		if err := c.BodyParser(&req); err != nil {
			return c.Status(400).JSON(fiber.Map{"error": "the body must be JSON"})
		}
	}
	if req.Limit < 0 || req.Limit > reviewRecordsLimit {
		return c.Status(400).JSON(fiber.Map{"error": "limit must be from 1 to 500"})
	}
	limit := req.Limit
	if limit == 0 {
		limit = reviewRecordsLimit
	}

	ctx, cancel := context.WithTimeout(storage.TagRead(c.UserContext(), projectID, storage.ReadReviewRecords), agentSessionsTimeout)
	defer cancel()
	records, err := h.records.ReviewRecords(ctx, projectID)
	if err != nil {
		logger.L.Error("Reading the Review records failed", "project_id", projectID, "error", err)
		return c.Status(500).JSON(fiber.Map{"error": "Internal error"})
	}
	prs := storage.ReviewRecordsByPR(records)
	answer := reviewRecordsAnswer{ReviewRecords: []listedReviewRecord{}, More: len(prs) > limit}
	for _, pr := range prs[:min(limit, len(prs))] {
		answer.ReviewRecords = append(answer.ReviewRecords, listedReviewRecord{reviewRecordRowOf(pr.Records[0]), len(pr.Records) - 1})
	}
	return c.JSON(answer)
}

func (h *ReviewRecordsHandler) Show(c *fiber.Ctx) error {
	projectID, err := parseProjectID(c)
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "the Project id must be a number"})
	}
	var req reviewRecordRequest
	if err := c.BodyParser(&req); err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "the body must be JSON"})
	}
	if (req.Key == "") == (req.ID == "") {
		return c.Status(400).JSON(fiber.Map{"error": "give key or id"})
	}
	var id uuid.UUID
	if req.ID != "" {
		if id, err = uuid.Parse(req.ID); err != nil {
			return c.Status(404).JSON(fiber.Map{"error": "no such Review record"})
		}
	}

	ctx, cancel := context.WithTimeout(storage.TagRead(c.UserContext(), projectID, storage.ReadReviewRecords), agentSessionsTimeout)
	defer cancel()
	fail := func(err error) error {
		logger.L.Error("Reading the Review record failed", "project_id", projectID, "error", err)
		return c.Status(500).JSON(fiber.Map{"error": "Internal error"})
	}
	records, err := h.records.ReviewRecords(ctx, projectID)
	if err != nil {
		return fail(err)
	}
	pr, shown, found := findReviewRecord(storage.ReviewRecordsByPR(records), req.Key, id)
	if !found {
		return c.Status(404).JSON(fiber.Map{"error": "no such Review record"})
	}
	record, found, err := h.records.ReviewRecordJSON(ctx, projectID, shown.ID)
	if err != nil {
		return fail(err)
	}
	if !found {
		return c.Status(404).JSON(fiber.Map{"error": "no such Review record"})
	}
	answer := reviewRecordAnswer{ReviewRecord: reviewRecordRowOf(shown), Record: record, Rounds: []reviewRound{}}
	for _, r := range pr.Records {
		answer.Rounds = append(answer.Rounds, reviewRound{ID: r.ID.String(), SessionID: r.SessionID.String(), Path: r.Path,
			Version: r.Version, Offset: r.Offset, Round: r.Round, StoredAt: r.StoredAt.UTC()})
	}
	return c.JSON(answer)
}

const sessionReviewRecordsTimeout = 3 * time.Second

type sessionReviewRecord struct {
	ID    string `json:"id"`
	PR    string `json:"pr"`
	Round uint32 `json:"round"`
}

func (h *ReviewRecordsHandler) OfSessions(c *fiber.Ctx) error {
	projectID, err := parseProjectID(c)
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "the Project id must be a number"})
	}
	ids, problem := parseSessionIDs(c)
	if problem != "" {
		return c.Status(400).JSON(fiber.Map{"error": problem})
	}
	answer := map[string]sessionReviewRecord{}
	if len(ids) == 0 {
		return c.JSON(fiber.Map{"sessions": answer})
	}

	ctx, cancel := context.WithTimeout(storage.TagRead(c.UserContext(), projectID, storage.ReadReviewRecords), sessionReviewRecordsTimeout)
	defer cancel()
	records, err := h.records.ReviewRecordsOfSessions(ctx, projectID, ids)
	if err != nil {
		logger.L.Error("Reading the Review records failed", "project_id", projectID, "error", err)
		return c.Status(500).JSON(fiber.Map{"error": "Internal error"})
	}
	for id, r := range storage.LatestBySession(storage.ReviewRecordsByPR(records)) {
		answer[id.String()] = sessionReviewRecord{ID: r.ID.String(), PR: r.PR, Round: r.Round}
	}
	return c.JSON(fiber.Map{"sessions": answer})
}

func findReviewRecord(prs []storage.ReviewRecordPR, key string, id uuid.UUID) (storage.ReviewRecordPR, storage.ReviewRecord, bool) {
	for _, pr := range prs {
		if key != "" && pr.Key == key {
			return pr, pr.Records[0], true
		}
		for _, r := range pr.Records {
			if key == "" && r.ID == id {
				return pr, r, true
			}
		}
	}
	return storage.ReviewRecordPR{}, storage.ReviewRecord{}, false
}

func reviewRecordRowOf(r storage.ReviewRecord) reviewRecordRow {
	return reviewRecordRow{
		Key: r.Key(), ID: r.ID.String(), SessionID: r.SessionID.String(), Path: r.Path, Version: r.Version, Offset: r.Offset,
		StoredAt: r.StoredAt.UTC(), PR: r.PR, Round: r.Round, Title: r.Title, Findings: r.Summary.Findings,
		Fixed: r.Summary.Fixed, Missed: r.Summary.Missed, ConfirmationsNotGiven: r.Summary.NotGiven,
	}
}

package handler

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"github.com/solidtrace/event_store/pkg/logger"
	"github.com/solidtrace/event_store/storage"
)

// AgentReviewRecords reads the Review records of an Agent Project
// (*storage.ClickHouseLogs).
type AgentReviewRecords interface {
	ReviewRecords(ctx context.Context, projectID uint32) ([]storage.ReviewRecord, error)
	ReviewRecordJSON(ctx context.Context, projectID uint32, id uuid.UUID) (string, bool, error)
}

// agentReviewRecordsLimit is the most PRs of one answer.
const agentReviewRecordsLimit = 100

type agentReviewRecord struct {
	PR                    string    `json:"pr"`
	Title                 string    `json:"title"`
	Round                 uint32    `json:"round"`
	StoredAt              time.Time `json:"stored_at"`
	Findings              uint32    `json:"findings"`
	Fixed                 uint32    `json:"fixed"`
	Missed                uint32    `json:"missed"`
	ConfirmationsNotGiven uint32    `json:"confirmations_not_given"`
	// Record is the JSON of the newest round's record, null when the
	// record is no longer stored.
	Record json.RawMessage `json:"record"`
}

// AgentReviewRecords answers GET /review-records?pr_prefix=<prefix>: the
// newest Review record of each PR whose URL starts with the prefix (the
// case does not matter), with its JSON. The PR whose newest record the
// server stored last comes first, and at most agentReviewRecordsLimit PRs
// come. `solidtrace review prs` reads the records of one repository with
// it. A token that is limited to the Agent sessions of a Run gets 403.
func (h *AgentHandler) AgentReviewRecords(c *fiber.Ctx) error {
	token := agentToken(c)
	if limitedToARun(token) {
		return c.Status(fiber.StatusForbidden).JSON(fiber.Map{
			"error": "This token is limited to the Agent sessions of a Run, and cannot read the Review records."})
	}
	prefix := strings.ToLower(c.Query("pr_prefix"))
	if !strings.HasPrefix(prefix, "https://") {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "Send pr_prefix: the start of the PRs' URLs, such as https://github.com/acme/shop/pull/."})
	}
	projectID, ok, err := h.agentProjectOf(c, token)
	if !ok {
		return err
	}
	ctx, cancel := context.WithTimeout(storage.TagRead(c.UserContext(), projectID, storage.ReadReviewRecords), agentSessionsTimeout)
	defer cancel()
	fail := func(err error) error {
		logger.L.Error("Failed to read the Review records", "project_id", projectID, "error", err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "The Review records could not be read. Try again later."})
	}
	records, err := h.reviewRecords.ReviewRecords(ctx, projectID)
	if err != nil {
		return fail(err)
	}
	answer := struct {
		ReviewRecords []agentReviewRecord `json:"review_records"`
		More          bool                `json:"more"`
	}{ReviewRecords: []agentReviewRecord{}}
	for _, pr := range storage.ReviewRecordsByPR(records) {
		if !strings.HasPrefix(strings.ToLower(pr.Key), prefix) {
			continue
		}
		if len(answer.ReviewRecords) == agentReviewRecordsLimit {
			answer.More = true
			break
		}
		newest := pr.Records[0]
		record, found, err := h.reviewRecords.ReviewRecordJSON(ctx, projectID, newest.ID)
		if err != nil {
			return fail(err)
		}
		row := agentReviewRecord{PR: newest.PR, Title: newest.Title, Round: newest.Round, StoredAt: newest.StoredAt.UTC(),
			Findings: newest.Summary.Findings, Fixed: newest.Summary.Fixed, Missed: newest.Summary.Missed,
			ConfirmationsNotGiven: newest.Summary.NotGiven}
		if found {
			row.Record = json.RawMessage(record)
		}
		answer.ReviewRecords = append(answer.ReviewRecords, row)
	}
	return c.JSON(answer)
}

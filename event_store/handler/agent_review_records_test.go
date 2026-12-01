package handler_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"github.com/solidtrace/event_store/auth"
	"github.com/solidtrace/event_store/handler"
	"github.com/solidtrace/event_store/pkg/clock"
	"github.com/solidtrace/event_store/pkg/logger"
	"github.com/solidtrace/event_store/storage"
)

// reviewTokens knows each token by its secret.
type reviewTokens map[string]auth.Token

func (t reviewTokens) Check(secret string, _ time.Time) (auth.Token, bool, error) {
	token, ok := t[secret]
	return token, ok, nil
}

// reviewSettings has the Agent Project 7 when on is true.
type reviewSettings struct {
	handler.AgentSettings
	on bool
}

func (s reviewSettings) AgentProject(int64) (uint32, bool, error) { return 7, s.on, nil }
func (reviewSettings) RedactionPatterns() ([]string, error)       { return nil, nil }

// reviewStore has records of the Agent Project 7. The JSON of a record is
// {"pr": <its PR>}.
type reviewStore struct{ records []storage.ReviewRecord }

func (s reviewStore) ReviewRecords(_ context.Context, projectID uint32) ([]storage.ReviewRecord, error) {
	if projectID != 7 {
		return nil, fmt.Errorf("project %d", projectID)
	}
	return s.records, nil
}

func (s reviewStore) ReviewRecordJSON(_ context.Context, _ uint32, id uuid.UUID) (string, bool, error) {
	for _, r := range s.records {
		if r.ID == id {
			pr, _ := json.Marshal(r.PR)
			return fmt.Sprintf(`{"pr":%s,"round":%d}`, pr, r.Round), true, nil
		}
	}
	return "", false, nil
}

var reviewedAt = time.Date(2026, 11, 27, 10, 0, 0, 0, time.UTC)

// reviewRecordOf is round of pr, stored minutes after reviewedAt.
func reviewRecordOf(pr string, round uint32, minutes int) storage.ReviewRecord {
	return storage.ReviewRecord{ID: uuid.New(), SessionID: uuid.New(), Path: "record.json", Version: 1, PR: pr, Round: round,
		StoredAt: reviewedAt.Add(time.Duration(minutes) * time.Minute), Title: "Fix " + pr,
		Summary: storage.ReviewSummary{Findings: 7, Fixed: 5, Missed: 1, NotGiven: 4}}
}

type reviewRecordsAnswer struct {
	status int
	body   string
	parsed struct {
		ReviewRecords []struct {
			PR                    string          `json:"pr"`
			Title                 string          `json:"title"`
			Round                 int             `json:"round"`
			StoredAt              time.Time       `json:"stored_at"`
			Findings              int             `json:"findings"`
			Fixed                 int             `json:"fixed"`
			Missed                int             `json:"missed"`
			ConfirmationsNotGiven int             `json:"confirmations_not_given"`
			Record                json.RawMessage `json:"record"`
		} `json:"review_records"`
		More bool `json:"more"`
	}
}

// askReviewRecords calls the review records call with the token secret
// and query, on an agent API with settings and records.
func askReviewRecords(t *testing.T, settings reviewSettings, records []storage.ReviewRecord, secret, query string) reviewRecordsAnswer {
	t.Helper()
	logger.Init()
	org := auth.Organization{ID: 1, Name: "Acme", Slug: "acme"}
	tokens := reviewTokens{
		"download": {UserID: 1, Organization: org, Scopes: []string{handler.ScopeSessionsDownload}},
		"write":    {UserID: 1, Organization: org, Scopes: []string{handler.ScopeSessionsWrite}},
		"run": {UserID: 1, Organization: org, Scopes: []string{handler.ScopeSessionsRead},
			AgentSessionIDs: []string{uuid.NewString()}},
	}
	app := fiber.New()
	handler.RegisterAgentRoutes(app, handler.NewAgentHandler(handler.AgentConfig{Tokens: tokens, Settings: settings,
		ReviewRecords: reviewStore{records}, Clock: clock.NewManual(reviewedAt), Version: "dev"}))
	req := httptest.NewRequest("GET", "/api/agent/v1/review-records"+query, nil)
	req.Header.Set("Authorization", "Bearer "+secret)
	resp, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	answer := reviewRecordsAnswer{status: resp.StatusCode, body: string(body)}
	if resp.StatusCode == 200 {
		if err := json.Unmarshal(body, &answer.parsed); err != nil {
			t.Fatalf("Expected JSON, got %s", body)
		}
	}
	return answer
}

func prefixQuery(prefix string) string {
	return "?pr_prefix=" + url.QueryEscape(prefix)
}

const shopPRs = "https://github.com/acme/shop/pull/"

func TestReviewRecordsCallGivesTheNewestRoundOfEachPROfTheRepository(t *testing.T) {
	records := []storage.ReviewRecord{
		reviewRecordOf("https://github.com/Acme/Shop/pull/7", 1, 1),
		reviewRecordOf("https://github.com/Acme/Shop/pull/7", 2, 30),
		reviewRecordOf("https://github.com/acme/shop/pull/8", 1, 20),
		reviewRecordOf("https://github.com/acme/other/pull/9", 1, 40),
		reviewRecordOf("local:docs/pr.md", 1, 50),
		reviewRecordOf("", 1, 60),
	}
	got := askReviewRecords(t, reviewSettings{on: true}, records, "download", prefixQuery("HTTPS://github.com/acme/shop/pull/"))
	if got.status != 200 {
		t.Fatalf("Expected 200, got %d: %s", got.status, got.body)
	}
	var prs []string
	for _, r := range got.parsed.ReviewRecords {
		prs = append(prs, fmt.Sprintf("%s round %d", r.PR, r.Round))
	}
	want := "https://github.com/Acme/Shop/pull/7 round 2, https://github.com/acme/shop/pull/8 round 1"
	if strings.Join(prs, ", ") != want || got.parsed.More {
		t.Fatalf("Expected %s and no more, got %s", want, got.body)
	}
	first := got.parsed.ReviewRecords[0]
	if first.Title != "Fix https://github.com/Acme/Shop/pull/7" || !first.StoredAt.Equal(reviewedAt.Add(30*time.Minute)) ||
		first.Findings != 7 || first.Fixed != 5 || first.Missed != 1 || first.ConfirmationsNotGiven != 4 {
		t.Errorf("Expected the newest round's summary, got %s", got.body)
	}
	if string(first.Record) != `{"pr":"https://github.com/Acme/Shop/pull/7","round":2}` {
		t.Errorf("Expected the newest round's record as an object, got %s", first.Record)
	}
}

func TestReviewRecordsCallGivesAtMost100PRs(t *testing.T) {
	var records []storage.ReviewRecord
	for n := 1; n <= 101; n++ {
		records = append(records, reviewRecordOf(fmt.Sprintf("%s%d", shopPRs, n), 1, n))
	}
	got := askReviewRecords(t, reviewSettings{on: true}, records, "download", prefixQuery(shopPRs))
	if got.status != 200 || len(got.parsed.ReviewRecords) != 100 || !got.parsed.More {
		t.Fatalf("Expected 100 PRs and more, got %d with %d PRs, more %v", got.status, len(got.parsed.ReviewRecords), got.parsed.More)
	}
	if newest := got.parsed.ReviewRecords[0].PR; newest != shopPRs+"101" {
		t.Errorf("Expected the PR stored last first, got %s", newest)
	}
}

func TestReviewRecordsCallRefusals(t *testing.T) {
	records := []storage.ReviewRecord{reviewRecordOf(shopPRs+"7", 1, 1)}
	for _, c := range []struct {
		name     string
		settings reviewSettings
		secret   string
		query    string
		status   int
		says     string
	}{
		{"a token without sessions:download or sessions:read", reviewSettings{on: true}, "write", prefixQuery(shopPRs), 403,
			"sessions:download or sessions:read"},
		{"a token of a Run", reviewSettings{on: true}, "run", prefixQuery(shopPRs), 403, "limited to the Agent sessions of a Run"},
		{"no token", reviewSettings{on: true}, "", prefixQuery(shopPRs), 401, "solidtrace login"},
		{"no prefix", reviewSettings{on: true}, "download", "", 400, "pr_prefix"},
		{"a prefix that is not https", reviewSettings{on: true}, "download", prefixQuery("local:"), 400, "pr_prefix"},
		{"no Agent Project", reviewSettings{on: false}, "download", prefixQuery(shopPRs), 403, "Agent sessions are off in Acme"},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := askReviewRecords(t, c.settings, records, c.secret, c.query)
			if got.status != c.status || !strings.Contains(got.body, c.says) {
				t.Errorf("Expected %d that says %q, got %d: %s", c.status, c.says, got.status, got.body)
			}
		})
	}
}

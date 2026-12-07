package handler_test

import (
	"context"
	"errors"
	"io"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"github.com/solidtrace/event_store/handler"
	"github.com/solidtrace/event_store/models"
	"github.com/solidtrace/event_store/pkg/logger"
	"github.com/solidtrace/event_store/storage"
)

// fakeAgentSessionReader records the filter of each read of the list and
// the ids of each read of totals, and has the Agent sessions of totals. A
// read of totals fails with err when it is set.
type fakeAgentSessionReader struct {
	filters []storage.AgentSessionFilter
	asked   [][]uuid.UUID
	totals  []storage.AgentSessionTotals
	err     error
}

func (f *fakeAgentSessionReader) AgentSessionList(_ context.Context, _ uint32, filter storage.AgentSessionFilter) ([]storage.AgentSessionTotals, error) {
	f.filters = append(f.filters, filter)
	return nil, nil
}

func (f *fakeAgentSessionReader) AgentSessionRepositories(context.Context, uint32, time.Time) ([]string, error) {
	return nil, nil
}

func (f *fakeAgentSessionReader) AgentSessionFactoryProjects(context.Context, uint32, time.Time) ([]string, error) {
	return nil, nil
}

func (f *fakeAgentSessionReader) AgentSessionTotals(_ context.Context, _ uint32, ids ...uuid.UUID) ([]storage.AgentSessionTotals, error) {
	f.asked = append(f.asked, ids)
	if f.err != nil {
		return nil, f.err
	}
	var found []storage.AgentSessionTotals
	for _, t := range f.totals {
		if slices.Contains(ids, t.SessionID) {
			found = append(found, t)
		}
	}
	return found, nil
}

func (f *fakeAgentSessionReader) AgentSessionTimeline(context.Context, uint32, storage.AgentSessionTotals, storage.AgentTimelinePage) ([]storage.AgentTimelineStep, error) {
	return nil, nil
}

func (f *fakeAgentSessionReader) AgentSubagentCalls(context.Context, uint32, storage.AgentSessionTotals) (map[string]string, error) {
	return nil, nil
}

func (f *fakeAgentSessionReader) RunEvents(context.Context, uint32, string) ([]models.Log, error) {
	return nil, nil
}

func (f *fakeAgentSessionReader) ReadAgentRawLine(context.Context, uint32, uuid.UUID, string, uint32, uint64) (storage.AgentRawLine, bool, error) {
	return storage.AgentRawLine{}, false, nil
}

// The sort and the direction of the Agent sessions list: each value goes
// to the read as its order, and any other value gets 400 with no read.
func TestTheAgentSessionsListTakesASortAndADirection(t *testing.T) {
	const timeRange = `"from":"2026-10-01T00:00:00Z","to":"2026-10-04T00:00:00Z"`
	cases := []struct {
		name, body string
		status     int
		errorText  string
		order      storage.AgentSessionOrder
	}{
		{"no sort", `{` + timeRange + `}`, 200, "", storage.AgentSessionOrder{}},
		{"the last activity", `{` + timeRange + `,"sort":"last"}`, 200, "", storage.AgentSessionOrder{Sort: storage.AgentSortLast}},
		{"the start, ascending", `{` + timeRange + `,"sort":"start","direction":"asc"}`, 200, "",
			storage.AgentSessionOrder{Sort: storage.AgentSortStart, Ascending: true}},
		{"the tokens, descending", `{` + timeRange + `,"sort":"tokens","direction":"desc"}`, 200, "",
			storage.AgentSessionOrder{Sort: storage.AgentSortTokens}},
		{"the cost", `{` + timeRange + `,"sort":"cost"}`, 200, "", storage.AgentSessionOrder{Sort: storage.AgentSortCost}},
		{"the default sort, ascending", `{` + timeRange + `,"direction":"asc"}`, 200, "", storage.AgentSessionOrder{Ascending: true}},
		{"a sort that is not one", `{` + timeRange + `,"sort":"title"}`, 400, "sort must be last, start, tokens or cost", storage.AgentSessionOrder{}},
		{"a sort in capitals", `{` + timeRange + `,"sort":"Tokens"}`, 400, "sort must be last, start, tokens or cost", storage.AgentSessionOrder{}},
		{"a direction that is not one", `{` + timeRange + `,"direction":"up"}`, 400, "direction must be desc or asc", storage.AgentSessionOrder{}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			reader := &fakeAgentSessionReader{}
			app := fiber.New()
			handler.RegisterAgentQueryRoutes(app, handler.NewAgentSessionsHandler(reader))
			req := httptest.NewRequest("POST", "/api/7/agent-sessions", strings.NewReader(c.body))
			req.Header.Set("Content-Type", "application/json")
			resp, err := app.Test(req)
			if err != nil {
				t.Fatal(err)
			}
			body, _ := io.ReadAll(resp.Body)
			if resp.StatusCode != c.status || !strings.Contains(string(body), c.errorText) {
				t.Fatalf("Expected %d with %q, got %d: %s", c.status, c.errorText, resp.StatusCode, body)
			}
			if c.status != 200 {
				if len(reader.filters) != 0 {
					t.Fatalf("Expected no read for a bad request, got %d", len(reader.filters))
				}
				return
			}
			if len(reader.filters) != 1 || reader.filters[0].Order != c.order {
				t.Fatalf("Expected one read with the order %+v, got %+v", c.order, reader.filters)
			}
		})
	}
}

// The Agent sessions by id: the row of each id that the Project has, and
// none for an id with no upload. A bad id or too many ids get 400 with no
// read.
func TestTheAgentSessionsByIDAreTheRowsOfTheIDsThatTheProjectHas(t *testing.T) {
	stored, described, noStep, missing := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	reader := &fakeAgentSessionReader{totals: []storage.AgentSessionTotals{
		{SessionID: stored, Title: "Group Artifact by session", UserID: 4, Repository: "github.com/acme/shop", Folder: "/work/shop",
			CurrentStep: storage.CurrentStep{AgentText: "I group the files.", ToolName: "Read", LastLineKind: "assistant/tool_use"}},
		{SessionID: described, CurrentStep: storage.CurrentStep{ToolName: "Bash", ToolDescription: "Run the tests"},
			TaskList: `{"queued":1,"current":[]}`, TaskListVersion: 3},
		{SessionID: noStep},
	}}
	app := fiber.New()
	handler.RegisterAgentQueryRoutes(app, handler.NewAgentSessionsHandler(reader))
	post := func(body string) (int, string) {
		req := httptest.NewRequest("POST", "/api/7/agent-sessions/by-id", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		answer, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(answer)
	}

	status, body := post(`{"session_ids":["` + stored.String() + `","` + described.String() + `","` + noStep.String() + `","` + missing.String() + `"]}`)
	if status != 200 {
		t.Fatalf("Expected 200, got %d: %s", status, body)
	}
	for _, part := range []string{`"id":"` + stored.String() + `"`, `"title":"Group Artifact by session"`, `"user_id":4`,
		`"repository":"github.com/acme/shop"`, `"folder":"/work/shop"`,
		`"current_step":{"agent_text":"I group the files.","tool_call":{"name":"Read"},"last_line_kind":"assistant/tool_use"}`,
		`"current_step":{"tool_call":{"name":"Bash","description":"Run the tests"}}`, `"task_list":{"queued":1,"current":[]},"task_list_version":3,`,
		`"id":"` + noStep.String() + `"`} {
		if !strings.Contains(body, part) {
			t.Fatalf("Expected %s in the answer, got %s", part, body)
		}
	}
	if n := strings.Count(body, `"current_step"`); n != 2 {
		t.Fatalf("Expected no current_step in the row with an empty one, got %d in %s", n, body)
	}
	if n := strings.Count(body, `"task_list`); n != 2 {
		t.Fatalf("Expected a task_list and its version in the one row that has Agent tasks, got %d in %s", n, body)
	}
	if strings.Contains(body, missing.String()) {
		t.Fatalf("Expected no row for the id with no upload, got %s", body)
	}

	if status, body := post(`{"session_ids":[]}`); status != 200 || body != `{"agent_sessions":[]}` {
		t.Fatalf("Expected no rows for no ids, got %d: %s", status, body)
	}
	tooMany := make([]string, 501)
	for i := range tooMany {
		tooMany[i] = `"` + uuid.NewString() + `"`
	}
	for body, errorText := range map[string]string{
		`{"session_ids":["cart"]}`:                             "each session_id must be a UUID",
		`{"session_ids":[` + strings.Join(tooMany, ",") + `]}`: "give at most 500 session_ids",
	} {
		if status, answer := post(body); status != 400 || !strings.Contains(answer, errorText) {
			t.Fatalf("Expected 400 with %q, got %d: %s", errorText, status, answer)
		}
	}
	if len(reader.asked) != 1 || !slices.Equal(reader.asked[0], []uuid.UUID{stored, described, noStep, missing}) {
		t.Fatalf("Expected one read of the four ids, got %v", reader.asked)
	}
}

// When the read of the Agent sessions by id fails, the answer is 500 with
// no rows, not 200.
func TestTheAgentSessionsByIDAnswer500WhenTheReadFails(t *testing.T) {
	logger.Init()
	reader := &fakeAgentSessionReader{err: errors.New("clickhouse: connection refused")}
	app := fiber.New()
	handler.RegisterAgentQueryRoutes(app, handler.NewAgentSessionsHandler(reader))
	req := httptest.NewRequest("POST", "/api/7/agent-sessions/by-id", strings.NewReader(`{"session_ids":["`+uuid.NewString()+`"]}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	answer, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 500 || string(answer) != `{"error":"Internal error"}` {
		t.Fatalf("Expected 500 with the internal error, got %d: %s", resp.StatusCode, answer)
	}
}

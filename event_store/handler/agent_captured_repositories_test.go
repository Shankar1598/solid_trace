package handler

import (
	"encoding/json"
	"errors"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/solidtrace/event_store/auth"
	"github.com/solidtrace/event_store/pkg/logger"
)

// olderConsoleSettings is a Console whose database has no task lists yet.
type olderConsoleSettings struct{ AgentSettings }

func (olderConsoleSettings) CapturedRepositories(int64) ([]string, error) {
	return []string{"github.com/acme/shop"}, nil
}

func (olderConsoleSettings) RedactionPatterns() ([]string, error) { return nil, nil }

func (olderConsoleSettings) TaskListRepositories(int64) ([]string, error) {
	return nil, errors.New(`column "task_list_repositories" does not exist`)
}

func TestCapturedRepositoriesAnswersWithNoTaskListsWhenConsoleHasNone(t *testing.T) {
	logger.Init()
	h := NewAgentHandler(AgentConfig{Settings: olderConsoleSettings{}})
	app := fiber.New()
	app.Get("/captured-repositories", func(c *fiber.Ctx) error {
		c.Locals(agentTokenKey, auth.Token{Organization: auth.Organization{ID: 1, Name: "Acme", Slug: "acme"}})
		return c.Next()
	}, h.CapturedRepositories)

	resp, err := app.Test(httptest.NewRequest("GET", "/captured-repositories", nil))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var body struct {
		Captured  []string `json:"captured_repositories"`
		TaskLists []string `json:"task_list_repositories"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != fiber.StatusOK || len(body.Captured) != 1 || body.Captured[0] != "github.com/acme/shop" ||
		body.TaskLists == nil || len(body.TaskLists) != 0 {
		t.Errorf("status %d, body %+v; want 200 with the captured repository and task_list_repositories []",
			resp.StatusCode, body)
	}
}

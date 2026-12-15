package handler

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/solidtrace/event_store/auth"
	"github.com/solidtrace/event_store/pkg/logger"
	"github.com/solidtrace/event_store/storage"
)

type olderConsoleSettings struct{ AgentSettings }

func (olderConsoleSettings) CapturedRepositories(int64) ([]string, error) {
	return []string{"github.com/acme/shop"}, nil
}

func (olderConsoleSettings) RedactionPatterns() ([]string, error) { return nil, nil }

func (olderConsoleSettings) TaskListRepositories(int64) ([]string, error) {
	return nil, fmt.Errorf("%w: no such column: task_list_repositories", storage.ErrNoTaskLists)
}

type lockedConsoleSettings struct{ olderConsoleSettings }

func (lockedConsoleSettings) TaskListRepositories(int64) ([]string, error) {
	return nil, errors.New("database is locked")
}

type capturedRepositoriesBody struct {
	Organization map[string]any `json:"organization"`
	Captured     []string       `json:"captured_repositories"`
	TaskLists    []string       `json:"task_list_repositories"`
}

var acme = auth.Organization{ID: 1, Name: "Acme", Slug: "acme"}

func getCapturedRepositories(t *testing.T, settings AgentSettings, org auth.Organization) (int, capturedRepositoriesBody) {
	t.Helper()
	logger.Init()
	h := NewAgentHandler(AgentConfig{Settings: settings})
	app := fiber.New()
	app.Get("/captured-repositories", func(c *fiber.Ctx) error {
		c.Locals(agentTokenKey, auth.Token{Organization: org})
		return c.Next()
	}, h.CapturedRepositories)

	resp, err := app.Test(httptest.NewRequest("GET", "/captured-repositories", nil))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var body capturedRepositoriesBody
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, body
}

func TestCapturedRepositoriesAnswersWithNoTaskListsWhenConsoleHasNone(t *testing.T) {
	status, body := getCapturedRepositories(t, olderConsoleSettings{}, acme)
	if status != fiber.StatusOK || len(body.Captured) != 1 || body.Captured[0] != "github.com/acme/shop" ||
		body.TaskLists == nil || len(body.TaskLists) != 0 {
		t.Errorf("status %d, body %+v; want 200 with the captured repository and task_list_repositories []",
			status, body)
	}
}

func TestCapturedRepositoriesFailsWhenTheTaskListsCannotBeRead(t *testing.T) {
	status, body := getCapturedRepositories(t, lockedConsoleSettings{}, acme)
	if status != fiber.StatusInternalServerError || body.Captured != nil || body.TaskLists != nil {
		t.Errorf("status %d, body %+v; want 500 with no lists", status, body)
	}
}

func TestCapturedRepositoriesGivesTheOrganizationsDispatcherURL(t *testing.T) {
	for _, url := range []string{"https://dispatcher.example.com", ""} {
		org := acme
		org.DispatcherURL = url
		status, body := getCapturedRepositories(t, olderConsoleSettings{}, org)
		got, ok := body.Organization["dispatcher_url"]
		if status != fiber.StatusOK || !ok || got != url || body.Organization["slug"] != "acme" {
			t.Errorf("Organization with Dispatcher URL %q: status %d, organization %+v; want 200 with dispatcher_url %q",
				url, status, body.Organization, url)
		}
	}
}

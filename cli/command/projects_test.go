package command_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/solidtrace/cli/dispatcherapi"
)

// projectDispatcher answers GET of shop's Factory settings with settings
// (nil is a 404 with a problem), and GET of its Run secrets with secrets
// (nil is a bare 404, as from a Dispatcher that is older than Run
// secrets). It counts every request in requests.
func projectDispatcher(settings *dispatcherapi.FactorySettings, secrets []dispatcherapi.RunSecret,
	requests *int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		*requests++
		path := strings.TrimPrefix(r.URL.Path, dispatcherapi.Path)
		switch {
		case path == "/projects/shop/settings" && settings != nil:
			json.NewEncoder(w).Encode(settings)
		case path == "/projects/shop/settings":
			w.WriteHeader(http.StatusNotFound)
			json.NewEncoder(w).Encode(dispatcherapi.Problem{Error: "the Project shop has no Factory settings"})
		case path == "/projects/shop/secrets" && secrets != nil:
			json.NewEncoder(w).Encode(dispatcherapi.RunSecrets{Secrets: secrets})
		default:
			http.NotFound(w, r)
		}
	}
}

var shopSettings = &dispatcherapi.FactorySettings{Project: "shop", Repository: "bitbucket.org/acme/shop",
	UpdatedAt: created, UpdatedBy: ann}

// An Admin can set a Run secret on a Project that has no Factory
// settings: 'projects get' shows its names and how to save the settings.
func TestProjectsGetShowsTheRunSecretsOfAProjectWithNoFactorySettings(t *testing.T) {
	var requests int
	code, out, stderr := dispatcherCLI(t, projectDispatcher(nil, []dispatcherapi.RunSecret{{Name: "LINEAR_TOKEN"}}, &requests),
		"projects", "get", "shop")
	want := "The Project shop has no Factory settings.\nRun secrets: LINEAR_TOKEN\nhelp[1]:\n" +
		"  Run `solidtrace projects set shop --repository <repository>` to save its Factory settings (an Admin only)\n"
	if code != 0 || out != want || stderr != "" {
		t.Errorf("exit %d\nstdout:\n%s\nwant:\n%s\nstderr: %s", code, out, want, stderr)
	}
}

// A new CLI against a Dispatcher that is older than Run secrets: the
// list of a Project whose settings it read gets a bare 404. 'projects
// get' shows the settings and says that the Run secrets are unknown.
func TestProjectsGetAgainstAnOlderDispatcherShowsTheSettings(t *testing.T) {
	var requests int
	code, out, stderr := dispatcherCLI(t, projectDispatcher(shopSettings, nil, &requests), "projects", "get", "shop")
	want := "Project:     shop\n" +
		"Repository:  bitbucket.org/acme/shop\n" +
		"Folder:      the root\n" +
		"Base branch: the repository's default branch\n" +
		"Connection:  none\n" +
		"Saved:       2026-12-04 09:30 UTC by Ann\n" +
		"Run secrets: unknown, the Dispatcher is older than Run secrets\n"
	if code != 0 || out != want || stderr != "" {
		t.Errorf("exit %d\nstdout:\n%s\nwant:\n%s\nstderr: %s", code, out, want, stderr)
	}
}

// A Project that has no Factory settings at an older Dispatcher, or that
// SolidTrace does not have, gets 404 on both: 'projects get' gives the
// settings' error.
func TestProjectsGetOfAProjectThatNothingKnowsFails(t *testing.T) {
	var requests int
	code, out, stderr := dispatcherCLI(t, projectDispatcher(nil, nil, &requests), "projects", "get", "shop")
	if code != 1 || out != "" || !strings.Contains(stderr, "has no Factory settings") {
		t.Errorf("exit %d\nstdout:\n%s\nstderr: %s", code, out, stderr)
	}
}

// A wrong 'projects secrets' command gives the usage with exit 2 and
// sends no request.
func TestAWrongProjectsSecretsCommandGivesTheUsage(t *testing.T) {
	for _, args := range [][]string{
		{},
		{"show", "shop"},
		{"list"},
		{"list", "shop", "LINEAR_TOKEN"},
		{"set", "shop"},
		{"set", "shop", "LINEAR_TOKEN", "value"},
		{"delete", "shop"},
		{"delete", "shop", "LINEAR_TOKEN", "NOTION_TOKEN"},
	} {
		var requests int
		code, out, stderr := dispatcherCLIIn(t, strings.NewReader("lin_api_value\n"),
			projectDispatcher(shopSettings, []dispatcherapi.RunSecret{}, &requests),
			append([]string{"projects", "secrets"}, args...)...)
		if code != 2 || out != "" || !strings.HasPrefix(stderr, "solidtrace projects secrets: give list PROJECT") ||
			requests != 0 {
			t.Errorf("projects secrets %v: exit %d, %d requests\nstdout: %s\nstderr: %s",
				args, code, requests, out, stderr)
		}
	}
}

// An error of the read of stdin is not an empty stdin: 'projects secrets
// set' gives the error with exit 1 and sends no request.
func TestProjectsSecretsSetGivesAnErrorOfStdin(t *testing.T) {
	var requests int
	code, out, stderr := dispatcherCLIIn(t, iotest.ErrReader(errors.New("input/output error")),
		projectDispatcher(shopSettings, []dispatcherapi.RunSecret{}, &requests),
		"projects", "secrets", "set", "shop", "LINEAR_TOKEN")
	want := "solidtrace projects secrets set: read the value on stdin: input/output error\n"
	if code != 1 || out != "" || stderr != want || requests != 0 {
		t.Errorf("exit %d, %d requests\nstdout: %s\nstderr: %s", code, requests, out, stderr)
	}
}

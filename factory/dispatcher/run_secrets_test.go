package dispatcher_test

import (
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
	"github.com/solidtrace/factory/internal/factorytest"
	"github.com/solidtrace/factory/internal/recorder"
)

// The Run secrets of a Project.

const runSecretValue = "lin_api_run-secret-for-tests"

// An Admin sets a Run secret with the value on stdin. The list shows its
// name, who set it and when, and no answer, output or log line holds the
// value.
func TestAnAdminSetsARunSecretAndTheListShowsNoValue(t *testing.T) {
	env := factorytest.New(t)
	env.Project("shop")
	dana, ana := admin(t, env), member(t, env)

	set := dana.RunCLI("", runSecretValue+"\n", "projects", "secrets", "set", "shop", "LINEAR_TOKEN")
	if set.Code != 0 || !strings.Contains(set.Stdout, "LINEAR_TOKEN") {
		t.Fatalf("projects secrets set: exit %d\n%s%s", set.Code, set.Stdout, set.Stderr)
	}
	setAt := env.Clock.Now().UTC().Format("2006-01-02 15:04")
	list := mustCLI(t, ana, "projects", "secrets", "list", "shop")
	if want := "secrets[1]{name,set_by,set_at}:\n  LINEAR_TOKEN,dana@example.com,\"" + setAt + " UTC\"\n"; list.Stdout != want {
		t.Errorf("projects secrets list:\n%s\nwant:\n%s", list.Stdout, want)
	}
	if got := mustCLI(t, ana, "projects", "get", "shop"); !strings.Contains(got.Stdout, "Run secrets: LINEAR_TOKEN\n") {
		t.Errorf("projects get has no Run secret names:\n%s", got.Stdout)
	}
	a := ana.API("GET", "/api/v1/projects/shop/secrets", nil)
	var secrets dispatcherapi.RunSecrets
	a.JSON(t, &secrets)
	if len(secrets.Secrets) != 1 || secrets.Secrets[0].Name != "LINEAR_TOKEN" ||
		secrets.Secrets[0].SetBy.Name != "dana@example.com" {
		t.Errorf("the list is %s", a.Body)
	}
	for what, text := range map[string]string{"the set's output": set.Stdout + set.Stderr, "the list's output": list.Stdout,
		"the list's answer": string(a.Body), "the Dispatcher's log": env.Logs()} {
		if strings.Contains(text, "run-secret-for-tests") {
			t.Errorf("%s holds the value:\n%s", what, text)
		}
	}
}

// A Member lists the names and cannot set or delete. An Admin's CLI token
// sets and deletes. A token with only MCP scopes is refused on each
// route.
func TestOnlyAnAdminSetsAndDeletesARunSecretAndAnMCPTokenIsRefused(t *testing.T) {
	env := factorytest.New(t)
	env.Project("shop")
	dana, ana := admin(t, env), member(t, env)
	if r := dana.RunCLI("", runSecretValue+"\n", "projects", "secrets", "set", "shop", "LINEAR_TOKEN"); r.Code != 0 {
		t.Fatalf("an Admin's set: exit %d: %s", r.Code, r.Stderr)
	}

	if r := ana.RunCLI("", "lin_api_ana\n", "projects", "secrets", "set", "shop", "NOTION_TOKEN"); r.Code != 1 ||
		!strings.Contains(r.Stderr, "only an Admin") {
		t.Errorf("a Member's set: exit %d, stderr %q", r.Code, r.Stderr)
	}
	if r := ana.CLI("projects", "secrets", "delete", "shop", "LINEAR_TOKEN"); r.Code != 1 ||
		!strings.Contains(r.Stderr, "only an Admin") {
		t.Errorf("a Member's delete: exit %d, stderr %q", r.Code, r.Stderr)
	}
	if list := mustCLI(t, ana, "projects", "secrets", "list", "shop"); !strings.Contains(list.Stdout, "LINEAR_TOKEN") ||
		strings.Contains(list.Stdout, "NOTION_TOKEN") {
		t.Errorf("the list after the Member's set and delete:\n%s", list.Stdout)
	}

	const mcpToken = "stk_mcp_token_of_an_agent"
	env.SolidTrace.Token(mcpToken, recorder.Answer{TokenType: "api_token", Sub: "1", Username: "dana@example.com",
		Scope: "mcp mcp:read", Organizations: []recorder.Organization{{ID: 7, Slug: "example", Role: "admin"}}})
	for verb, a := range map[string]factorytest.Answer{
		"list":   env.API(mcpToken, "GET", "/api/v1/projects/shop/secrets", nil),
		"set":    env.API(mcpToken, "PUT", "/api/v1/projects/shop/secrets/LINEAR_TOKEN", dispatcherapi.SetRunSecret{Value: runSecretValue}),
		"delete": env.API(mcpToken, "DELETE", "/api/v1/projects/shop/secrets/LINEAR_TOKEN", nil),
	} {
		if a.Status != http.StatusForbidden || !strings.Contains(string(a.Body), "no factory scope") {
			t.Errorf("an MCP token's %s: %d %s, want 403", verb, a.Status, a.Body)
		}
	}

	del := mustCLI(t, dana, "projects", "secrets", "delete", "shop", "LINEAR_TOKEN")
	if !strings.Contains(del.Stdout, "LINEAR_TOKEN") {
		t.Errorf("projects secrets delete: %s", del.Stdout)
	}
	if list := mustCLI(t, ana, "projects", "secrets", "list", "shop"); !strings.Contains(list.Stdout, "has no Run secrets") {
		t.Errorf("the list after the delete:\n%s", list.Stdout)
	}
	if got := mustCLI(t, ana, "projects", "get", "shop"); !strings.Contains(got.Stdout, "Run secrets: none\n") {
		t.Errorf("projects get after the delete:\n%s", got.Stdout)
	}
}

// A name or a value that is not valid is refused with the reason, which
// never holds the value. A delete of a name that the Project does not
// have and a Project that SolidTrace does not have get 404.
func TestARunSecretThatIsNotValidIsRefused(t *testing.T) {
	env := factorytest.New(t)
	env.Project("shop")
	dana := admin(t, env)
	path := "/api/v1/projects/shop/secrets/"
	// Each value holds zq9, which no reason may hold.
	for _, c := range []struct {
		about, name string
		body        any
		want        string
	}{
		{"a name in small letters", "linear_token", dispatcherapi.SetRunSecret{Value: "zq9"}, "capital letters"},
		{"a name that starts with a digit", "1TOKEN", dispatcherapi.SetRunSecret{Value: "zq9"}, "capital letters"},
		{"a name of 65 characters", "A" + strings.Repeat("B", 64), dispatcherapi.SetRunSecret{Value: "zq9"}, "capital letters"},
		{"no value", "LINEAR_TOKEN", dispatcherapi.SetRunSecret{Value: "  "}, "needs its value"},
		{"a value with a space", "LINEAR_TOKEN", dispatcherapi.SetRunSecret{Value: "lin zq9"}, "no space"},
		{"a value with a line break", "LINEAR_TOKEN", dispatcherapi.SetRunSecret{Value: "lin\nzq9"}, "no space"},
		{"a value with DEL", "LINEAR_TOKEN", dispatcherapi.SetRunSecret{Value: "lin\x7fzq9"}, "no space"},
		{"a value with a UTF-8 character", "LINEAR_TOKEN", dispatcherapi.SetRunSecret{Value: "lin\u00e9zq9"}, "no space"},
		{"a value of 7 characters", "LINEAR_TOKEN", dispatcherapi.SetRunSecret{Value: "zq9abcd"}, "at least 8 characters"},
		{"a value over 8 KiB", "LINEAR_TOKEN", dispatcherapi.SetRunSecret{Value: "zq9" + strings.Repeat("s", 8<<10-2)},
			"at most 8 KiB"},
		{"an unknown field", "LINEAR_TOKEN", map[string]string{"value": "zq9", "secret": "zq9"}, "a JSON object with value"},
	} {
		a := dana.API("PUT", path+c.name, c.body)
		if a.Status != http.StatusBadRequest || !strings.Contains(string(a.Body), c.want) ||
			strings.Contains(string(a.Body), "zq9") {
			t.Errorf("%s: %d %s, want 400 with %q and no value", c.about, a.Status, a.Body, c.want)
		}
	}
	if list := mustCLI(t, dana, "projects", "secrets", "list", "shop"); !strings.Contains(list.Stdout, "has no Run secrets") {
		t.Errorf("a refused set kept a secret:\n%s", list.Stdout)
	}
	if a := dana.API("PUT", path+"LINEAR_TOKEN", dispatcherapi.SetRunSecret{Value: strings.Repeat("s", 8<<10)}); a.Status != http.StatusOK {
		t.Errorf("a value of 8 KiB: %d %s, want 200", a.Status, a.Body)
	}
	if a := dana.API("PUT", path+"LINEAR_TOKEN", dispatcherapi.SetRunSecret{Value: "zq9abcde"}); a.Status != http.StatusOK {
		t.Errorf("a value of 8 characters: %d %s, want 200", a.Status, a.Body)
	}
	if a := dana.API("DELETE", path+"NOTION_TOKEN", nil); a.Status != http.StatusNotFound ||
		!strings.Contains(string(a.Body), "has no Run secret NOTION_TOKEN") {
		t.Errorf("a delete of a name that the Project does not have: %d %s, want 404", a.Status, a.Body)
	}
	if a := dana.API("PUT", "/api/v1/projects/gone/secrets/LINEAR_TOKEN", dispatcherapi.SetRunSecret{Value: runSecretValue}); a.Status !=
		http.StatusNotFound {
		t.Errorf("a set in a Project that SolidTrace does not have: %d %s, want 404", a.Status, a.Body)
	}
	if r := dana.RunCLI("", "", "projects", "secrets", "set", "shop", "LINEAR_TOKEN"); r.Code != 2 ||
		!strings.Contains(r.Stderr, "give the value on stdin") {
		t.Errorf("projects secrets set with no value on stdin: exit %d, stderr %q", r.Code, r.Stderr)
	}
}

// A Run secret belongs to the Project, not to its slug: it follows the
// Project when its slug changes, and a new Project with the old slug
// does not get it.
func TestARunSecretFollowsTheProjectWhenItsSlugChanges(t *testing.T) {
	env := factorytest.New(t)
	project := env.Project("shop")
	dana := admin(t, env)
	if r := dana.RunCLI("", runSecretValue+"\n", "projects", "secrets", "set", "shop", "LINEAR_TOKEN"); r.Code != 0 {
		t.Fatalf("projects secrets set: exit %d: %s", r.Code, r.Stderr)
	}

	project.Slug = "store"
	env.SolidTrace.SetProject(factorytest.Organization.Slug, project)
	env.SolidTraceProject("shop")
	if list := mustCLI(t, dana, "projects", "secrets", "list", "store"); !strings.Contains(list.Stdout, "LINEAR_TOKEN") {
		t.Errorf("the list of store, the old shop:\n%s", list.Stdout)
	}
	if list := mustCLI(t, dana, "projects", "secrets", "list", "shop"); !strings.Contains(list.Stdout, "has no Run secrets") {
		t.Errorf("the list of the new shop:\n%s", list.Stdout)
	}
}

// A second Admin's set replaces the value, and the list then shows that
// Admin and the time of the second set.
func TestASecondAdminsSetReplacesWhoSetTheRunSecretAndWhen(t *testing.T) {
	env := factorytest.New(t)
	env.Project("shop")
	dana := admin(t, env)
	eve := env.PersonIn("Eve", factorytest.Organization, "admin")
	if r := dana.RunCLI("", runSecretValue+"\n", "projects", "secrets", "set", "shop", "LINEAR_TOKEN"); r.Code != 0 {
		t.Fatalf("Dana's set: exit %d: %s", r.Code, r.Stderr)
	}
	env.Clock.Advance(90 * time.Minute)
	if r := eve.RunCLI("", "lin_api_eves-value\n", "projects", "secrets", "set", "shop", "LINEAR_TOKEN",
		"--dispatcher", env.URL()); r.Code != 0 {
		t.Fatalf("Eve's set: exit %d: %s", r.Code, r.Stderr)
	}
	setAt := env.Clock.Now().UTC().Format("2006-01-02 15:04")
	list := mustCLI(t, dana, "projects", "secrets", "list", "shop")
	if want := "secrets[1]{name,set_by,set_at}:\n  LINEAR_TOKEN,eve@example.com,\"" + setAt + " UTC\"\n"; list.Stdout != want {
		t.Errorf("projects secrets list after Eve's set:\n%s\nwant:\n%s", list.Stdout, want)
	}
}

// The route trims the value that it stores, as the CLI does: a value
// with a line break at its end opens with no line break.
func TestTheRouteStoresTheTrimmedRunSecretValue(t *testing.T) {
	env := factorytest.New(t)
	project := env.Project("shop")
	dana := admin(t, env)
	if a := dana.API("PUT", "/api/v1/projects/shop/secrets/LINEAR_TOKEN",
		dispatcherapi.SetRunSecret{Value: " " + runSecretValue + "\n"}); a.Status != http.StatusOK {
		t.Fatalf("the set: %d %s", a.Status, a.Body)
	}
	got, err := env.Dispatcher().OpenRunSecrets(strconv.FormatInt(factorytest.Organization.ID, 10), strconv.FormatInt(project.ID, 10),
		[]string{"LINEAR_TOKEN"})
	if err != nil || got["LINEAR_TOKEN"] != runSecretValue {
		t.Errorf("the opened value: %q %v, want %q", got["LINEAR_TOKEN"], err, runSecretValue)
	}
}

// An Admin can set a Run secret on a Project that has no Factory
// settings, and 'projects get' then shows its name.
func TestProjectsGetShowsTheRunSecretsOfAProjectWithNoFactorySettings(t *testing.T) {
	env := factorytest.New(t)
	env.SolidTraceProject("shop")
	dana := admin(t, env)
	if r := dana.RunCLI("", runSecretValue+"\n", "projects", "secrets", "set", "shop", "LINEAR_TOKEN"); r.Code != 0 {
		t.Fatalf("projects secrets set: exit %d: %s", r.Code, r.Stderr)
	}
	got := mustCLI(t, dana, "projects", "get", "shop")
	if !strings.Contains(got.Stdout, "The Project shop has no Factory settings.\nRun secrets: LINEAR_TOKEN\n") {
		t.Errorf("projects get:\n%s", got.Stdout)
	}
	if r := dana.CLI("projects", "get", "gone"); r.Code != 1 || !strings.Contains(r.Stderr, "SolidTrace has no Project gone") {
		t.Errorf("projects get of a Project that SolidTrace does not have: exit %d, stderr %q", r.Code, r.Stderr)
	}
}

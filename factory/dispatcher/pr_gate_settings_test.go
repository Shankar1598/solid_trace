package dispatcher_test

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/solidtrace/factory/internal/factorytest"
)

// gateSettings is the JSON of the Factory settings that a save of the PR
// gate must keep, and the mode.
type gateSettings struct {
	Project    string `json:"project"`
	Repository string `json:"repository"`
	Folder     string `json:"folder"`
	BaseBranch string `json:"base_branch"`
	Connection string `json:"connection"`
	TaskList   bool   `json:"task_list"`
	PRGate     string `json:"pr_gate"`
	Routes     []struct {
		Connection string `json:"connection"`
		Match      string `json:"match"`
	} `json:"routes"`
}

func readGateSettings(t *testing.T, p *factorytest.Person) gateSettings {
	t.Helper()
	var one gateSettings
	p.API("GET", "/api/v1/projects/checkout/settings", nil).JSON(t, &one)
	var list struct {
		Projects []gateSettings `json:"projects"`
	}
	p.API("GET", "/api/v1/projects", nil).JSON(t, &list)
	i := slices.IndexFunc(list.Projects, func(s gateSettings) bool { return s.Project == "checkout" })
	if i < 0 || list.Projects[i].PRGate != one.PRGate {
		t.Fatalf("the list has the settings %+v, want the PR gate %q for checkout", list.Projects, one.PRGate)
	}
	return one
}

func wantPRGate(t *testing.T, p *factorytest.Person, after, want string) {
	t.Helper()
	if got := readGateSettings(t, p).PRGate; got != want {
		t.Fatalf("after %s, the PR gate is %q, want %q", after, got, want)
	}
}

func TestPRGateIsRecordUntilAnAdminSetsItAndASaveThatDoesNotNameItKeepsIt(t *testing.T) {
	env := factorytest.New(t)
	env.SolidTraceProject("checkout")
	dana, ana := admin(t, env), member(t, env)
	save := func(p *factorytest.Person, body map[string]any) factorytest.Answer {
		t.Helper()
		body["repository"] = "bitbucket.org/example/shop"
		return p.API("PUT", "/api/v1/projects/checkout/settings", body)
	}
	mustSave := func(body map[string]any) {
		t.Helper()
		a := save(dana, body)
		if a.Status != http.StatusOK {
			t.Fatalf("a save of %v: %d %s, want 200", body, a.Status, a.Body)
		}
		var saved gateSettings
		a.JSON(t, &saved)
		if now := readGateSettings(t, ana).PRGate; saved.PRGate != now {
			t.Errorf("the answer of the save has the PR gate %q, and the settings have %q", saved.PRGate, now)
		}
	}

	mustSave(map[string]any{})
	wantPRGate(t, ana, "the first save", "record")
	mustSave(map[string]any{"pr_gate": "enforce"})
	wantPRGate(t, ana, "a save of enforce", "enforce")
	mustSave(map[string]any{"folder": "apps/checkout", "routes": []any{}, "task_list": true})
	wantPRGate(t, ana, "a save with no mode", "enforce")
	mustCLI(t, dana, "projects", "set", "checkout", "--repository", "bitbucket.org/example/shop")
	wantPRGate(t, ana, "projects set --repository", "enforce")

	for _, wrong := range []string{"", "off", "Enforce"} {
		a := save(dana, map[string]any{"pr_gate": wrong, "folder": "apps/other"})
		var problem struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(a.Body, &problem)
		if a.Status != http.StatusBadRequest || !strings.Contains(problem.Error, "record") ||
			!strings.Contains(problem.Error, "enforce") {
			t.Errorf("a save of the mode %q: %d %s, want 400 that names the two modes", wrong, a.Status, a.Body)
		}
	}
	if got := readGateSettings(t, ana); got.PRGate != "enforce" || got.Folder != "" {
		t.Errorf("after the refused saves, the settings are %+v, want enforce and no folder", got)
	}

	if a := save(ana, map[string]any{"pr_gate": "record"}); a.Status != http.StatusForbidden {
		t.Errorf("a member's save of the mode: %d %s, want 403", a.Status, a.Body)
	}
	wantPRGate(t, ana, "a member's save", "enforce")
	mustSave(map[string]any{"pr_gate": "record"})
	wantPRGate(t, ana, "a save of record", "record")
}

func TestPRGateOfTheCLIChangesOnlyTheModeAndAMemberReadsIt(t *testing.T) {
	env := factorytest.New(t)
	env.SolidTraceProject("checkout")
	env.TrackerConnection("board", secret)
	dana, ana := admin(t, env), member(t, env)
	mustCLIIn(t, dana, "forge-token\n", "connections", "set", "forge", "--kind", "bitbucket")
	a := dana.API("PUT", "/api/v1/projects/checkout/settings", map[string]any{"repository": "bitbucket.org/example/shop",
		"folder": "apps/checkout", "base_branch": "develop", "connection": "forge", "task_list": true,
		"routes": []map[string]string{{"connection": "board", "match": "Checkout"}}})
	if a.Status != http.StatusOK {
		t.Fatalf("save the settings: %d %s", a.Status, a.Body)
	}
	want := readGateSettings(t, ana)

	mustCLI(t, dana, "projects", "set", "checkout", "--pr-gate", "enforce")

	want.PRGate = "enforce"
	if got := readGateSettings(t, ana); got.PRGate != "enforce" || got.Repository != want.Repository ||
		got.Folder != want.Folder || got.BaseBranch != want.BaseBranch || got.Connection != want.Connection ||
		!got.TaskList || !slices.Equal(got.Routes, want.Routes) || len(got.Routes) != 1 {
		t.Errorf("after projects set --pr-gate enforce, the settings are %+v, want %+v", got, want)
	}
	if got := mustCLI(t, ana, "projects", "get", "checkout"); !strings.Contains(got.Stdout, "PR gate:") ||
		!strings.Contains(got.Stdout, "enforce") {
		t.Errorf("a member's projects get does not show the mode:\n%s", got.Stdout)
	}
	if r := ana.CLI("projects", "set", "checkout", "--pr-gate", "record"); r.Code != 1 ||
		!strings.Contains(r.Stderr, "only an Admin") {
		t.Errorf("a member's projects set --pr-gate: exit %d, stderr %q, want 1", r.Code, r.Stderr)
	}
	wantPRGate(t, ana, "a member's projects set", "enforce")
}

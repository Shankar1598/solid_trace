package command_test

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/solidtrace/cli/dispatcherapi"
)

// gateDispatcher answers as a Dispatcher that has the Factory settings of
// the Project shop, and keeps the body of each save. Nil settings are a
// Project with none.
type gateDispatcher struct {
	settings map[string]any
	saves    []map[string]any
}

func shopGateSettings() map[string]any {
	return map[string]any{"project": "shop", "repository": "bitbucket.org/acme/shop", "folder": "apps/shop",
		"base_branch": "develop", "connection": "forge", "task_list": true, "pr_gate": "record",
		"routes":     []any{map[string]any{"connection": "board", "match": "Shop"}},
		"updated_at": "2026-12-04T09:30:00Z", "updated_by": map[string]any{"id": "1", "name": "Ann"}}
}

func (d *gateDispatcher) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	answer := func(status int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(v)
	}
	switch path := strings.TrimPrefix(r.URL.Path, dispatcherapi.Path); {
	case path == "/projects/shop/secrets":
		answer(http.StatusOK, dispatcherapi.RunSecrets{Secrets: []dispatcherapi.RunSecret{}})
	case path != "/projects/shop/settings":
		answer(http.StatusNotFound, dispatcherapi.Problem{Error: "no " + r.URL.Path})
	case r.Method == http.MethodPut:
		var save map[string]any
		if err := json.NewDecoder(r.Body).Decode(&save); err != nil {
			answer(http.StatusBadRequest, dispatcherapi.Problem{Error: err.Error()})
			return
		}
		mode, named := save["pr_gate"]
		if named && mode != "record" && mode != "enforce" {
			answer(http.StatusBadRequest, dispatcherapi.Problem{Error: "the PR gate must be record or enforce"})
			return
		}
		d.saves = append(d.saves, save)
		saved := shopGateSettings()
		for name, value := range save {
			saved[name] = value
		}
		answer(http.StatusOK, saved)
	case d.settings == nil:
		answer(http.StatusNotFound, dispatcherapi.Problem{Error: "the Project shop has no Factory settings"})
	default:
		answer(http.StatusOK, d.settings)
	}
}

func (d *gateDispatcher) run(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	return dispatcherCLI(t, d.ServeHTTP, append([]string{"projects"}, args...)...)
}

// savedValues are the values that each save replaces, and the mode.
func savedValues(save map[string]any) map[string]any {
	values := map[string]any{}
	for _, name := range []string{"repository", "folder", "base_branch", "connection", "pr_gate"} {
		if value, ok := save[name]; ok {
			values[name] = value
		}
	}
	return values
}

func TestProjectsSetWithOnlyThePRGateSavesTheOtherValuesAgain(t *testing.T) {
	d := &gateDispatcher{settings: shopGateSettings()}

	code, out, stderr := d.run(t, "set", "shop", "--pr-gate", "enforce")

	if code != 0 || stderr != "" || !strings.Contains(out, "PR gate:     enforce\n") {
		t.Errorf("exit %d\nstdout:\n%s\nstderr: %s\nwant 0 with the new mode", code, out, stderr)
	}
	want := map[string]any{"repository": "bitbucket.org/acme/shop", "folder": "apps/shop", "base_branch": "develop",
		"connection": "forge", "pr_gate": "enforce"}
	if len(d.saves) != 1 || !reflect.DeepEqual(savedValues(d.saves[0]), want) {
		t.Fatalf("the saves are %v, want one with %v", d.saves, want)
	}
	// A save that leaves these out keeps them.
	if list, sent := d.saves[0]["task_list"]; sent && list != true {
		t.Errorf("the save turns the task list off: %v", d.saves[0])
	}
	if routes, sent := d.saves[0]["routes"]; sent && !reflect.DeepEqual(routes, d.settings["routes"]) {
		t.Errorf("the save changes the routes: %v", d.saves[0])
	}
}

func TestProjectsSetWithARepositoryNamesThePRGateOnlyWhenTheFlagIsThere(t *testing.T) {
	for name, c := range map[string]struct {
		flags []string
		want  map[string]any
	}{
		"no --pr-gate": {nil, map[string]any{"repository": "github.com/acme/shop", "folder": "", "base_branch": "",
			"connection": ""}},
		"with --pr-gate": {[]string{"--pr-gate", "record"}, map[string]any{"repository": "github.com/acme/shop",
			"folder": "", "base_branch": "", "connection": "", "pr_gate": "record"}},
	} {
		t.Run(name, func(t *testing.T) {
			d := &gateDispatcher{settings: shopGateSettings()}
			code, _, stderr := d.run(t, append([]string{"set", "shop", "--repository", "github.com/acme/shop"}, c.flags...)...)
			if code != 0 || len(d.saves) != 1 || !reflect.DeepEqual(savedValues(d.saves[0]), c.want) {
				t.Errorf("exit %d, the saves are %v, stderr %q; want one save with %v", code, d.saves, stderr, c.want)
			}
		})
	}
}

func TestProjectsSetWithAWrongPRGateSavesNothing(t *testing.T) {
	for name, c := range map[string]struct {
		settings map[string]any
		args     []string
		code     int // 0: any code but 0
		stderr   []string
	}{
		"a mode that is not there": {shopGateSettings(), []string{"--pr-gate", "off"}, 0, []string{"record", "enforce"}},
		"another value flag and no repository": {shopGateSettings(), []string{"--pr-gate", "enforce", "--folder", "apps/web"}, 2,
			[]string{"--repository"}},
		"a Project with no Factory settings": {nil, []string{"--pr-gate", "enforce"}, 1, []string{"has no Factory settings"}},
	} {
		t.Run(name, func(t *testing.T) {
			d := &gateDispatcher{settings: c.settings}
			code, out, stderr := d.run(t, append([]string{"set", "shop"}, c.args...)...)
			if code == 0 || (c.code != 0 && code != c.code) || out != "" || len(d.saves) != 0 {
				t.Errorf("exit %d, the saves are %v\nstdout: %s\nstderr: %s\nwant a failure and no save", code, d.saves, out, stderr)
			}
			for _, part := range c.stderr {
				if !strings.Contains(stderr, part) {
					t.Errorf("stderr has no %q: %s", part, stderr)
				}
			}
			if strings.Contains(stderr, "flag provided but not defined") {
				t.Errorf("projects set does not know --pr-gate: %s", stderr)
			}
		})
	}
}

func TestProjectsGetShowsThePRGate(t *testing.T) {
	d := &gateDispatcher{settings: shopGateSettings()}
	code, out, stderr := d.run(t, "get", "shop")
	if code != 0 || stderr != "" || !strings.Contains(out, "PR gate:     record\n") {
		t.Errorf("exit %d\nstdout:\n%s\nstderr: %s\nwant the line of the PR gate", code, out, stderr)
	}
}

func TestTheHelpOfProjectsSetNamesThePRGateAndSaysThatASaveKeepsIt(t *testing.T) {
	code, out, stderr := cli(t, "projects", "--help")
	_, set, _ := strings.Cut(out, "solidtrace projects set PROJECT")
	set, _, _ = strings.Cut(set, "solidtrace projects secrets")
	if code != 0 || !strings.Contains(set, "--pr-gate record|enforce") || !strings.Contains(set, "keep") {
		t.Errorf("exit %d, stderr %q; the help of projects set is\n%s\nwant --pr-gate record|enforce, and that a save keeps it",
			code, stderr, set)
	}
}

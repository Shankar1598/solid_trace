package command_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/solidtrace/cli/command"
	"github.com/solidtrace/cli/credentials"
	"github.com/solidtrace/cli/dispatcherapi"
)

// runsCLI runs solidtrace signed in, against a Dispatcher that lists runs,
// gives each of them by id, and starts Run "r9".
func runsCLI(t *testing.T, runs []dispatcherapi.Run, args ...string) (int, string, string) {
	t.Helper()
	dispatcher := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		path := strings.TrimPrefix(r.URL.Path, dispatcherapi.Path)
		switch {
		case path == "/runs" && r.Method == http.MethodGet:
			json.NewEncoder(w).Encode(dispatcherapi.Runs{Runs: runs})
		case path == "/runs" && r.Method == http.MethodPost:
			json.NewEncoder(w).Encode(dispatcherapi.Run{ID: "r9", State: dispatcherapi.StateQueued,
				URL: "https://console.example.com/acme/runs/r9"})
		default:
			for _, run := range runs {
				if path == "/runs/"+run.ID {
					json.NewEncoder(w).Encode(run)
					return
				}
			}
			w.WriteHeader(http.StatusNotFound)
			json.NewEncoder(w).Encode(dispatcherapi.Problem{Error: "no Run"})
		}
	}))
	t.Cleanup(dispatcher.Close)
	config := t.TempDir()
	if err := (credentials.Store{Dir: config}).Save(credentials.Credentials{InstanceURL: "https://console.example.com",
		AccessToken: "access", AccessTokenExpiresAt: time.Now().Add(time.Hour), RefreshToken: "refresh"}); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	code := command.Run(context.Background(), append(args, "--dispatcher", dispatcher.URL),
		command.Env{Stdout: &stdout, Stderr: &stderr, ConfigDir: config, HTTP: dispatcher.Client(), Now: time.Now})
	return code, stdout.String(), stderr.String()
}

var created = time.Date(2026, 12, 4, 9, 30, 0, 0, time.UTC)

func TestRunsListIsATableWithTheFirstCharactersOfEachPrompt(t *testing.T) {
	runs := []dispatcherapi.Run{
		{ID: "r2", State: dispatcherapi.StateRunning, Project: "shop", CreatedAt: created,
			Prompt: "Fix the cart, then the checkout\nwith tests"},
		{ID: "r1", State: dispatcherapi.StateDone, Project: "shop", CreatedAt: created, Prompt: strings.Repeat("a", 70)},
	}
	code, out, stderr := runsCLI(t, runs, "runs", "list")

	want := "runs[2]{id,state,project,started,prompt}:\n" +
		"  r2,running,shop,\"2026-12-04 09:30 UTC\",\"Fix the cart, then the checkout …\"\n" +
		"  r1,done,shop,\"2026-12-04 09:30 UTC\"," + strings.Repeat("a", 59) + "…\n" +
		"help[1]:\n  Run `solidtrace runs get <id>` to show one Run, with its whole prompt\n"
	if code != 0 || out != want || stderr != "" {
		t.Errorf("exit %d\nstdout:\n%s\nwant:\n%s\nstderr: %s", code, out, want, stderr)
	}
}

func TestRunsListWithNoRunsSaysSo(t *testing.T) {
	code, out, _ := runsCLI(t, nil, "runs", "list")
	if code != 0 || out != "No Runs.\nhelp[1]:\n  Run `solidtrace start <prompt>` to start a Run\n" {
		t.Errorf("exit %d\n%s", code, out)
	}
}

func TestRunsGetKeepsItsLinesAndGivesTheNextStepOfTheState(t *testing.T) {
	for state, want := range map[string]string{
		dispatcherapi.StateWaitingOnPerson:       "Run `solidtrace message r1 <answer>` to answer the Run and continue it",
		dispatcherapi.StateWaitingOnAccountLimit: "Run `solidtrace switch-account r1` to move the Run to a free account",
		dispatcherapi.StateRunning:               "Run `solidtrace wait r1` in the background",
		dispatcherapi.StateTakenOver:             "Run `solidtrace hand-back r1 [<message>]`",
		dispatcherapi.StateDone:                  "Run `solidtrace message r1 <message>` to continue the Run",
	} {
		run := dispatcherapi.Run{ID: "r1", State: state, Project: "shop", CreatedAt: created, Prompt: "Fix the cart"}
		code, out, _ := runsCLI(t, []dispatcherapi.Run{run}, "runs", "get", "r1")
		if code != 0 || !strings.Contains(out, "\nState:      "+state+"\n") || !strings.Contains(out, "\n\nhelp[") ||
			!strings.Contains(out, "\n  "+want) {
			t.Errorf("%s: exit %d\n%s", state, code, out)
		}
	}
	closed := dispatcherapi.Run{ID: "r1", State: dispatcherapi.StateDone, ClosedAt: &created, CreatedAt: created}
	if _, out, _ := runsCLI(t, []dispatcherapi.Run{closed}, "runs", "get", "r1"); strings.Contains(out, "help[") {
		t.Errorf("a closed Run has next steps:\n%s", out)
	}
}

// runs.spec.ts finds the Run's id in the first line.
func TestStartKeepsItsFirstLineAndGivesTheNextSteps(t *testing.T) {
	code, out, stderr := runsCLI(t, nil, "start", "--project", "shop", "Fix the cart")
	want := "Run r9 is queued.\nhttps://console.example.com/acme/runs/r9\nhelp[2]:\n" +
		"  Run `solidtrace wait r9` in the background to wait until the Run needs a person or ends\n" +
		"  Run `solidtrace runs get r9` to show the Run\n"
	if code != 0 || out != want || stderr != "" {
		t.Errorf("exit %d\nstdout:\n%s\nstderr: %s", code, out, stderr)
	}
}

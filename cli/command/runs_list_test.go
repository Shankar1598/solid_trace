package command_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/solidtrace/cli/command"
	"github.com/solidtrace/cli/credentials"
	"github.com/solidtrace/cli/dispatcherapi"
)

func runsCLI(t *testing.T, runs []dispatcherapi.Run, args ...string) (int, string, string) {
	t.Helper()
	return dispatcherCLI(t, func(w http.ResponseWriter, r *http.Request) {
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
	}, args...)
}

func dispatcherCLI(t *testing.T, handler http.HandlerFunc, args ...string) (int, string, string) {
	t.Helper()
	return dispatcherCLIIn(t, nil, handler, args...)
}

func dispatcherCLIIn(t *testing.T, stdin io.Reader, handler http.HandlerFunc, args ...string) (int, string, string) {
	t.Helper()
	dispatcher := httptest.NewServer(handler)
	t.Cleanup(dispatcher.Close)
	config := t.TempDir()
	if err := (credentials.Store{Dir: config}).Save(credentials.Credentials{InstanceURL: "https://console.example.com",
		AccessToken: "access", AccessTokenExpiresAt: time.Now().Add(time.Hour), RefreshToken: "refresh"}); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	code := command.Run(context.Background(), append(args, "--dispatcher", dispatcher.URL),
		command.Env{Stdin: stdin, Stdout: &stdout, Stderr: &stderr, ConfigDir: config, HTTP: dispatcher.Client(), Now: time.Now})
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

func TestRunsGetKeepsItsLinesAndGivesTheNextStepsOfTheState(t *testing.T) {
	wait := "Run `solidtrace wait r1` in the background to wait until the Run needs a person or ends"
	again := "Run `solidtrace message r1 <message>` to continue the Run"
	for _, c := range []struct {
		state string
		help  []string
	}{
		{dispatcherapi.StateQueued, []string{wait}},
		{dispatcherapi.StateRunning, []string{wait, "Run `solidtrace message r1 <message>` to send the agent a message"}},
		{dispatcherapi.StateWaitingOnPerson, []string{"Run `solidtrace message r1 <answer>` to answer the Run and continue it"}},
		{dispatcherapi.StateWaitingOnAccountLimit, []string{"Run `solidtrace switch-account r1` to move the Run to a free account"}},
		{dispatcherapi.StateTakenOver, []string{"Run `solidtrace hand-back r1 [<message>]` to give the Run back to the agent"}},
		{dispatcherapi.StateDone, []string{again}},
		{dispatcherapi.StateFailed, []string{again}},
		{dispatcherapi.StateStopped, []string{again}},
	} {
		run := dispatcherapi.Run{ID: "r1", State: c.state, Project: "shop", CreatedAt: created, Prompt: "Fix the cart"}
		code, out, stderr := runsCLI(t, []dispatcherapi.Run{run}, "runs", "get", "r1")
		help := fmt.Sprintf("\n\nhelp[%d]:\n  %s\n", len(c.help), strings.Join(c.help, "\n  "))
		if code != 0 || stderr != "" || !strings.Contains(out, "\nState:      "+c.state+"\n") || !strings.HasSuffix(out, help) {
			t.Errorf("%s: exit %d\nstdout:\n%s\nwant the end:%s\nstderr: %s", c.state, code, out, help, stderr)
		}
	}
	closed := dispatcherapi.Run{ID: "r1", State: dispatcherapi.StateDone, ClosedAt: &created, CreatedAt: created}
	if _, out, _ := runsCLI(t, []dispatcherapi.Run{closed}, "runs", "get", "r1"); strings.Contains(out, "help[") {
		t.Errorf("a closed Run has next steps:\n%s", out)
	}
}

func TestRunsGetGivesTheNextStepsOfADevEnvironment(t *testing.T) {
	live := []string{"Run `solidtrace env list` to get the command that attaches to its shell",
		"Run `solidtrace stop r1` to end the dev environment"}
	ended := []string{"Run `solidtrace env start --region <region>` to start a new dev environment"}
	for _, c := range []struct {
		state string
		help  []string
	}{
		{dispatcherapi.StateQueued, live},
		{dispatcherapi.StateTakenOver, live},
		{dispatcherapi.StateDone, ended},
		{dispatcherapi.StateFailed, ended},
		{dispatcherapi.StateStopped, ended},
	} {
		run := dispatcherapi.Run{ID: "r1", State: c.state, Project: "shop", CreatedAt: created,
			Kind: dispatcherapi.RunEnvironment, MachineKind: "dev-us-east1"}
		code, out, stderr := runsCLI(t, []dispatcherapi.Run{run}, "runs", "get", "r1")
		help := fmt.Sprintf("\n\nhelp[%d]:\n  %s\n", len(c.help), strings.Join(c.help, "\n  "))
		if code != 0 || stderr != "" || !strings.HasSuffix(out, help) {
			t.Errorf("%s: exit %d\nstdout:\n%s\nwant the end:%s\nstderr: %s", c.state, code, out, help, stderr)
		}
	}
}

func TestStartKeepsItsFirstLineAndGivesTheNextSteps(t *testing.T) {
	code, out, stderr := runsCLI(t, nil, "start", "--project", "shop", "Fix the cart")
	want := "Run r9 is queued.\nhttps://console.example.com/acme/runs/r9\nhelp[2]:\n" +
		"  Run `solidtrace wait r9` in the background to wait until the Run needs a person or ends\n" +
		"  Run `solidtrace runs get r9` to show the Run\n"
	if code != 0 || out != want || stderr != "" {
		t.Errorf("exit %d\nstdout:\n%s\nstderr: %s", code, out, stderr)
	}
}

func startBodies(t *testing.T, args ...string) (int, string, []map[string]any) {
	t.Helper()
	var bodies []map[string]any
	code, _, stderr := dispatcherCLI(t, func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		bodies = append(bodies, body)
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(dispatcherapi.Run{ID: "r9", State: dispatcherapi.StateQueued})
	}, append([]string{"start", "--project", "shop"}, args...)...)
	return code, stderr, bodies
}

func TestStartSendsTheModelAndTheEffortOfItsFlags(t *testing.T) {
	code, stderr, bodies := startBodies(t, "--model", "sonnet", "--effort", "high", "Fix the cart")
	if code != 0 || len(bodies) != 1 || bodies[0]["model"] != "sonnet" || bodies[0]["effort"] != "high" {
		t.Errorf("exit %d, stderr %q, bodies %v; want one start with model sonnet and effort high", code, stderr, bodies)
	}
}

func TestStartWithNoModelAndNoEffortSendsNeitherField(t *testing.T) {
	code, stderr, bodies := startBodies(t, "Fix the cart")
	if code != 0 || len(bodies) != 1 {
		t.Fatalf("exit %d, stderr %q, bodies %v; want one start", code, stderr, bodies)
	}
	for _, key := range []string{"model", "effort"} {
		if _, ok := bodies[0][key]; ok {
			t.Errorf("the start body %v has %q: a Dispatcher from before the choice refuses it", bodies[0], key)
		}
	}
}

func TestStartTrimsTheSpacesAroundTheModelAndTheEffort(t *testing.T) {
	code, stderr, bodies := startBodies(t, "--model", " sonnet ", "--effort", " high ", "Fix the cart")
	if code != 0 || len(bodies) != 1 || bodies[0]["model"] != "sonnet" || bodies[0]["effort"] != "high" {
		t.Errorf("exit %d, stderr %q, bodies %v; want one start with model sonnet and effort high", code, stderr, bodies)
	}

	code, stderr, bodies = startBodies(t, "--model", " ", "--effort", " ", "Fix the cart")
	if code != 0 || len(bodies) != 1 {
		t.Fatalf("exit %d, stderr %q, bodies %v; want one start", code, stderr, bodies)
	}
	for _, key := range []string{"model", "effort"} {
		if _, ok := bodies[0][key]; ok {
			t.Errorf("the start body %v has %q: a model or an effort of only spaces is no choice", bodies[0], key)
		}
	}
}

func TestStartRefusesABadModelOrEffortBeforeItCallsTheDispatcher(t *testing.T) {
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"--effort", "huge"}, `effort must be one of low, medium, high, xhigh, max, not "huge"`},
		{[]string{"--model", "-p"}, `model must be a model alias, such as opus, or a model id, such as claude-opus-5-5, not "-p"`},
	} {
		code, stderr, bodies := startBodies(t, append(c.args, "Fix the cart")...)
		if code != 2 || !strings.HasPrefix(stderr, "solidtrace start: "+c.want+"\n") || len(bodies) != 0 {
			t.Errorf("%v: exit %d, stderr %q, %d calls; want exit 2, %q and no call", c.args, code, stderr, len(bodies), c.want)
		}
	}
}

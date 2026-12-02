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

// handBack runs 'solidtrace hand-back' signed in, with args after the
// command's name, against a Dispatcher that answers a hand-back of r1. It
// gives the exit code, stdout, stderr, and the bodies of the hand-back
// calls.
func handBack(t *testing.T, args ...string) (int, string, string, []dispatcherapi.HandBack) {
	t.Helper()
	var bodies []dispatcherapi.HandBack
	dispatcher := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != dispatcherapi.Path+"/runs/r1/hand-back" {
			http.NotFound(w, r)
			return
		}
		var body dispatcherapi.HandBack
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		bodies = append(bodies, body)
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(dispatcherapi.Run{ID: "r1", State: dispatcherapi.StateTakenOver, URL: queuedRunURL})
	}))
	t.Cleanup(dispatcher.Close)
	config := t.TempDir()
	if err := (credentials.Store{Dir: config}).Save(credentials.Credentials{InstanceURL: "https://console.example.com",
		AccessToken: "access", AccessTokenExpiresAt: time.Now().Add(time.Hour), RefreshToken: "refresh"}); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	code := command.Run(context.Background(), append([]string{"hand-back", "--dispatcher", dispatcher.URL}, args...),
		command.Env{Stdout: &stdout, Stderr: &stderr, ConfigDir: config, HTTP: dispatcher.Client(), Now: time.Now,
			Sleep: noWait})
	return code, stdout.String(), stderr.String(), bodies
}

func TestHandBackWithNoRunIDExitsWithTwoAndCallsNoDispatcher(t *testing.T) {
	code, _, stderr, bodies := handBack(t)
	if code != 2 || !strings.Contains(stderr, "give a RUN_ID") || len(bodies) != 0 {
		t.Errorf("exit %d, stderr %q, %d hand-back calls; want 2, the usage and no call", code, stderr, len(bodies))
	}
}

func TestHandBackJoinsTheWordsOfTheMessage(t *testing.T) {
	code, stdout, stderr, bodies := handBack(t, "r1", "Open", "the PR", "now")
	if code != 0 || len(bodies) != 1 || bodies[0].Text != "Open the PR now" {
		t.Fatalf("exit %d, stderr %q, bodies %+v; want 0 and one hand-back with the joined message", code, stderr, bodies)
	}
	if !strings.HasPrefix(stdout, "Run r1 is handed back.") || !strings.Contains(stdout, queuedRunURL) {
		t.Errorf("stdout %q, want the hand-back and the Run's link", stdout)
	}
}

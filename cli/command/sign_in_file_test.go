package command_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
)

// devEnvironment gives the world the sign-in file of a dev environment of
// ana@example.com, with a token of acme that the fake server accepts.
func (w *world) devEnvironment() {
	w.t.Helper()
	b, _ := json.Marshal(dispatcherapi.DevEnvironmentToken{URL: w.oauth.URL(), MCPURL: w.oauth.URL() + "/mcp",
		IngestURL: w.agent.URL(), Token: w.oauth.AccessToken("acme"), ExpiresAt: w.clock.Now().Add(8 * time.Hour),
		Person: "ana@example.com", Organization: "acme"})
	w.tokenFile = filepath.Join(w.t.TempDir(), "solidtrace-token")
	if err := os.WriteFile(w.tokenFile, b, 0o440); err != nil {
		w.t.Fatal(err)
	}
}

func TestADevEnvironmentsSignInFileSignsInAsThePersonWithNoLogin(t *testing.T) {
	w := newWorld(t, acme)
	w.devEnvironment()

	out := w.status()
	want := "signed in to " + w.oauth.URL() + " as ana@example.com, in the Organization Acme"
	if !strings.Contains(out, "✓ Sign-in") || !strings.Contains(out, want) {
		t.Errorf("capture status has no ✓ Sign-in %q:\n%s", want, out)
	}

	s := w.sessionWithID(newID, w.gitRepo("origin=https://bitbucket.org/acme/shop.git"))
	s.begin("{\"n\":1}\n")
	s.stop()
	if got := s.stored(s.main()); got != s.started("{\"n\":1}\n") {
		log, _ := os.ReadFile(filepath.Join(w.dir, "capture.log"))
		t.Errorf("the session did not upload with the sign-in file: %q, log:\n%s", got, log)
	}
	if _, err := os.Stat(w.credentialsFile()); !os.IsNotExist(err) {
		t.Errorf("the sign-in file wrote a credentials file: %v", err)
	}
}

func TestARefusedDevEnvironmentSignInIsNotRefreshed(t *testing.T) {
	w := newWorld(t, acme)
	w.devEnvironment()
	w.oauth.ExpireAccessTokens()

	out := w.status()
	if !strings.Contains(out, "SolidTrace refused the sign-in of this dev environment") {
		t.Errorf("capture status does not say that the dev environment's sign-in was refused:\n%s", out)
	}
	if w.oauth.RefreshRequests != 0 {
		t.Errorf("the CLI sent %d refresh requests with a fixed sign-in", w.oauth.RefreshRequests)
	}
}

func TestTheCaptureHookUploadsNothingInsideARun(t *testing.T) {
	w := newWorld(t, acme)
	w.devEnvironment()
	w.agentSocket = filepath.Join(t.TempDir(), "agent.sock")

	s := w.sessionWithID(newID, w.gitRepo("origin=https://bitbucket.org/acme/shop.git"))
	s.begin("{\"n\":1}\n")
	s.stop()
	if n := len(w.agent.AllRequests()); n != 0 {
		t.Errorf("the capture hook inside a Run sent %d requests, want none: the wrapper uploads the Run's sessions", n)
	}
}

package command_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLoginToAConsoleWithNoConsoleURLTellsTheOperatorToSetIt(t *testing.T) {
	w := newWorld(t, acme)
	console := httptest.NewServer(http.NotFoundHandler())
	defer console.Close()

	if code := w.run("login", console.URL); code == 0 {
		t.Fatal("login passed with no OAuth metadata")
	}
	if !strings.Contains(w.stderr.String(), "set the Console URL in Settings → Instance") {
		t.Errorf("stderr: %s", w.stderr)
	}
	w.assertNotSignedIn()
}

func TestLoginWithOnlyTheConsoleURLUsesTheIngestURLThatConsoleGives(t *testing.T) {
	w := newWorld(t, acme)

	if code := w.run("login", w.oauth.URL()); code != 0 {
		t.Fatalf("exit %d\nstderr: %s", code, w.stderr)
	}
	if got := w.stored()["ingest_url"]; got != w.agent.URL() {
		t.Errorf("ingest_url = %v, want Console's %s", got, w.agent.URL())
	}
	if !strings.Contains(w.stdout.String(), "bitbucket.org/acme/shop") {
		t.Errorf("stdout has no captured repositories from ingest: %s", w.stdout)
	}
}

func TestLoginIngestURLFlagComesBeforeTheOneThatConsoleGives(t *testing.T) {
	w := newWorld(t, acme)
	w.oauth.IngestURL = "http://ingest.example.com:4000"

	if code := w.login("--ingest-url", w.agent.URL()); code != 0 {
		t.Fatalf("exit %d\nstderr: %s", code, w.stderr)
	}
	if got := w.stored()["ingest_url"]; got != w.agent.URL() {
		t.Errorf("ingest_url = %v, want the flag's %s", got, w.agent.URL())
	}
}

func TestLoginTakesTheIngestURLThatConsoleGivesBeforeTheKeptOne(t *testing.T) {
	w := newWorld(t, acme)
	if code := w.login("--ingest-url", "https://127.0.0.1:1"); code == 0 {
		t.Fatal("login passed with an Ingest URL that does not answer")
	}

	if code := w.login(); code != 0 {
		t.Fatalf("exit %d\nstderr: %s", code, w.stderr)
	}
	if got := w.stored()["ingest_url"]; got != w.agent.URL() {
		t.Errorf("ingest_url = %v, want Console's %s", got, w.agent.URL())
	}
}

func TestLoginRefusesAnIngestURLFromConsoleThatIsNotHTTPS(t *testing.T) {
	w := newWorld(t, acme)
	w.oauth.IngestURL = "http://ingest.example.com:4000"

	if code := w.login(); code == 0 {
		t.Fatal("login passed")
	}
	for _, want := range []string{"http://ingest.example.com:4000", "HTTPS", "--ingest-url"} {
		if !strings.Contains(w.stderr.String(), want) {
			t.Errorf("stderr has no %q: %s", want, w.stderr)
		}
	}
	if len(w.oauth.Authorizations) != 0 || len(w.oauth.DeviceRequests) != 0 {
		t.Errorf("the sign-in started")
	}
	w.assertNotSignedIn()
}

func TestLoginToAConsoleThatGivesNoIngestURLUsesTheKeptOne(t *testing.T) {
	w := newWorld(t, acme)
	w.oauth.IngestURL = ""
	if code := w.login("--ingest-url", w.agent.URL()); code != 0 {
		t.Fatalf("first login: exit %d\nstderr: %s", code, w.stderr)
	}

	if code := w.login(); code != 0 {
		t.Fatalf("exit %d\nstderr: %s", code, w.stderr)
	}
	if got := w.stored()["ingest_url"]; got != w.agent.URL() {
		t.Errorf("ingest_url = %v, want the kept %s", got, w.agent.URL())
	}
}

func TestLoginToAConsoleThatGivesNoIngestURLAsksForIt(t *testing.T) {
	w := newWorld(t, acme)
	w.oauth.IngestURL = ""

	if code := w.login(); code != 2 {
		t.Fatalf("exit %d, want 2\nstderr: %s", code, w.stderr)
	}
	if !strings.Contains(w.stderr.String(), "--ingest-url") {
		t.Errorf("stderr: %s", w.stderr)
	}
	if len(w.oauth.Authorizations) != 0 || len(w.oauth.DeviceRequests) != 0 {
		t.Errorf("the sign-in started")
	}
	w.assertNotSignedIn()
}

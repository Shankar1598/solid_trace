package command_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
)

func (w *world) devEnvironment(slug string) {
	w.t.Helper()
	b, _ := json.Marshal(dispatcherapi.DevEnvironmentToken{URL: w.oauth.URL(), MCPURL: w.oauth.URL() + "/mcp",
		IngestURL: w.agent.URL(), Token: w.oauth.AccessToken(slug), ExpiresAt: w.clock.Now().Add(8 * time.Hour),
		Person: "ana@example.com", Organization: slug})
	w.tokenFile = filepath.Join(w.t.TempDir(), "solidtrace-token")
	if err := os.WriteFile(w.tokenFile, b, 0o440); err != nil {
		w.t.Fatal(err)
	}
}

func TestADevEnvironmentsSignInFileSignsInAsThePersonWithNoLogin(t *testing.T) {
	w := newWorld(t, acme)
	w.devEnvironment("acme")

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
	w.devEnvironment("acme")
	w.oauth.ExpireAccessTokens()

	out := w.status()
	if line := statusLine(out, "Sign-in"); !strings.HasPrefix(line, "✗ Sign-in") ||
		!strings.Contains(line, "SolidTrace refused the Dev environment token of this dev environment ("+w.tokenFile+")") ||
		!strings.Contains(out, "Turn on Sign in my Dev environments in Console (Settings → Get started)") ||
		!strings.Contains(out, "or run 'solidtrace login' in this one") {
		t.Errorf("capture status does not show the refused Dev environment token at ✗ Sign-in, with the fix:\n%s", out)
	}
	if w.oauth.RefreshRequests != 0 {
		t.Errorf("the CLI sent %d refresh requests with a fixed sign-in", w.oauth.RefreshRequests)
	}
}

func TestTheCaptureHookUploadsNothingInsideARun(t *testing.T) {
	w := newWorld(t, acme)
	w.devEnvironment("acme")
	w.agentSocket = filepath.Join(t.TempDir(), "agent.sock")

	s := w.sessionWithID(newID, w.gitRepo("origin=https://bitbucket.org/acme/shop.git"))
	s.begin("{\"n\":1}\n")
	s.stop()
	if n := len(w.agent.AllRequests()); n != 0 {
		t.Errorf("the capture hook inside a Run sent %d requests, want none: the wrapper uploads the Run's sessions", n)
	}
}

func statusLine(out, name string) string {
	for _, line := range strings.Split(out, "\n") {
		if line = strings.TrimSpace(line); strings.HasPrefix(line[min(len(line), len("✗ ")):], name) {
			return line
		}
	}
	return ""
}

func TestALoginComesBeforeTheDevEnvironmentToken(t *testing.T) {
	for _, loginFirst := range []bool{false, true} {
		w := newWorld(t, acme, beta)
		if loginFirst {
			w.signIn()
			w.devEnvironment("beta")
		} else {
			w.devEnvironment("beta")
			w.signIn()
		}
		if got, _ := w.stored()["organization"].(map[string]any); got["slug"] != "acme" {
			t.Errorf("login first %v: the login kept the Organization %v, want acme: it read the Dev environment token",
				loginFirst, got)
		}
		out := w.status()
		if line := statusLine(out, "Sign-in"); !strings.HasPrefix(line, "✓ Sign-in") ||
			!strings.Contains(line, "in the Organization Acme") || strings.Contains(line, "ana@example.com") {
			t.Errorf("login first %v: the Sign-in step is %q, want the login's sign-in in Acme", loginFirst, line)
		}
	}
}

func TestTheDevEnvironmentTokenSignsInAgainWhenTheLoginEnds(t *testing.T) {
	w := newWorld(t, acme, beta)
	w.signIn()
	w.devEnvironment("beta")
	w.oauth.RevokeGrants()
	w.clock.Add(61 * time.Minute)
	w.status()
	w.devEnvironment("beta")

	if line := statusLine(w.status(), "Sign-in"); !strings.HasPrefix(line, "✓ Sign-in") ||
		!strings.Contains(line, "as ana@example.com, in the Organization Beta Labs") {
		t.Errorf("after the login ended, the Sign-in step is %q, want the Dev environment token", line)
	}
}

func TestABadDevEnvironmentTokenFileIsAnErrorThatNamesTheFile(t *testing.T) {
	dir := t.TempDir()
	unreadable := filepath.Join(dir, "unreadable")
	os.WriteFile(unreadable, []byte(`{}`), 0o200)
	for name, c := range map[string]struct{ path, content string }{
		"missing":    {path: filepath.Join(dir, "missing")},
		"unreadable": {path: unreadable},
		"bad JSON":   {content: `st_raw_token`},
		"no token":   {content: `{"url": "https://console.example", "ingest_url": "https://ingest.example"}`},
		"no URL":     {content: `{"ingest_url": "https://ingest.example", "token": "st_child"}`},
		"no ingest":  {content: `{"url": "https://console.example", "token": "st_child"}`},
	} {
		if name == "unreadable" && os.Getuid() == 0 {
			continue
		}
		w := newWorld(t, acme)
		w.tokenFile = c.path
		if c.path == "" {
			w.tokenFile = filepath.Join(t.TempDir(), "solidtrace-token")
			os.WriteFile(w.tokenFile, []byte(c.content), 0o440)
		}
		_, err := w.env().Source().Token(context.Background())
		code := w.run("capture", "status")
		out := w.stdout.String()
		if code != 1 || err == nil || !strings.Contains(err.Error(), w.tokenFile) || !strings.Contains(out, w.tokenFile) {
			t.Errorf("%s: the token is an error %v, and capture status exits %d with:\n%s\nwant an error that "+
				"names %s", name, err, code, out, w.tokenFile)
		}
		if n := len(w.agent.AllRequests()); n != 0 {
			t.Errorf("%s: the CLI sent %d requests, want none", name, n)
		}
	}
}

func TestTheStatusOfAMachineWithNoSignInNamesGetStarted(t *testing.T) {
	w := newWorld(t, acme)

	w.run("capture", "status")
	out := w.stdout.String()
	if !strings.Contains(out, "Run the 'solidtrace login' command from Console: Settings → Get started.") ||
		!strings.Contains(out, "Run the plugin commands from Console: Settings → Get started") ||
		strings.Contains(out, "Capture setup") {
		t.Errorf("capture status does not send the person to Settings → Get started:\n%s", out)
	}
}

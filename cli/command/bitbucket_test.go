package command_test

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/solidtrace/cli/command"
)

const (
	bbEmail = "dev@example.com"
	bbToken = "ATATT-not-a-real-token"
)

// fakeTerminal answers each ReadLine with the next line, and keeps what
// the command wrote and which reads were hidden.
type fakeTerminal struct {
	bytes.Buffer
	lines  []string
	hidden []bool
}

func (f *fakeTerminal) ReadLine(_ context.Context, hidden bool) (string, error) {
	f.hidden = append(f.hidden, hidden)
	if len(f.lines) == 0 {
		return "", errors.New("no more input")
	}
	line := f.lines[0]
	f.lines = f.lines[1:]
	return line, nil
}

func (f *fakeTerminal) Close() error { return nil }

// toServer sends each request to the test server, whatever its host.
type toServer struct{ url *url.URL }

func (s toServer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.URL.Scheme, r.URL.Host = s.url.Scheme, s.url.Host
	return http.DefaultTransport.RoundTrip(r)
}

type bitbucketRun struct {
	code           int
	stdout, stderr string
	term           *fakeTerminal
	requests       []*http.Request
}

// runBitbucketLogin runs `bitbucket login` with a Claude Code config
// directory claude, a terminal that types lines (nil: no terminal), and a
// Bitbucket that answers status.
func runBitbucketLogin(t *testing.T, claude string, lines []string, status int) bitbucketRun {
	t.Helper()
	var run bitbucketRun
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		run.requests = append(run.requests, r)
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{"display_name":"Dev One"}`))
	}))
	defer server.Close()
	u, _ := url.Parse(server.URL)
	var stdout, stderr bytes.Buffer
	env := command.Env{Stdout: &stdout, Stderr: &stderr, HTTP: &http.Client{Transport: toServer{u}},
		ClaudeProjectsDir: filepath.Join(claude, "projects"), Version: "0.28.0"}
	if lines != nil {
		run.term = &fakeTerminal{lines: lines}
		env.OpenTerminal = func() (command.Terminal, error) { return run.term, nil }
	}
	run.code = command.Run(context.Background(), []string{"bitbucket", "login"}, env)
	run.stdout, run.stderr = stdout.String(), stderr.String()
	return run
}

func TestBitbucketLoginSavesTheEmailAndTheTokenInClaudeCodesEnv(t *testing.T) {
	claude := t.TempDir()
	settings := filepath.Join(claude, "settings.json")
	before := `{
  "model": "opus",
  "env": {
    "FOO": "1"
  },
  "enabledPlugins": {
    "solidtrace@solidtrace": true
  }
}
`
	if err := os.WriteFile(settings, []byte(before), 0o640); err != nil {
		t.Fatal(err)
	}

	run := runBitbucketLogin(t, claude, []string{bbEmail, bbToken}, http.StatusOK)
	if run.code != 0 {
		t.Fatalf("exit %d\nstderr: %s\nterminal: %s", run.code, run.stderr, run.term)
	}
	want := `{
  "model": "opus",
  "env": {
    "FOO": "1",
    "BITBUCKET_EMAIL": "dev@example.com",
    "BITBUCKET_TOKEN": "ATATT-not-a-real-token"
  },
  "enabledPlugins": {
    "solidtrace@solidtrace": true
  }
}
`
	got, _ := os.ReadFile(settings)
	if string(got) != want {
		t.Errorf("settings.json:\n%s\nwant:\n%s", got, want)
	}
	if info, _ := os.Stat(settings); info.Mode().Perm() != 0o600 {
		t.Errorf("mode %v, want 0600: the file holds the token", info.Mode().Perm())
	}
	if len(run.requests) != 1 || run.requests[0].URL.Path != "/2.0/user" {
		t.Fatalf("requests to Bitbucket: %v", run.requests)
	}
	if user, pass, ok := run.requests[0].BasicAuth(); !ok || user != bbEmail || pass != bbToken {
		t.Errorf("Basic auth %q %q %v", user, pass, ok)
	}
	if len(run.term.hidden) != 2 || run.term.hidden[0] || !run.term.hidden[1] {
		t.Errorf("hidden reads %v, want the email visible and the token hidden", run.term.hidden)
	}
	shown := run.term.String()
	for _, want := range []string{"id.atlassian.com", "Create API token with scopes", "Bitbucket", "write:pullrequest:bitbucket",
		"email of the Atlassian account", "expiry date to one year", "Do not select an admin scope", "Dev One"} {
		if !strings.Contains(shown, want) {
			t.Errorf("the terminal has no %q:\n%s", want, shown)
		}
	}
	if strings.Contains(shown+run.stdout+run.stderr, bbToken) {
		t.Error("the command printed the token")
	}
}

func TestBitbucketLoginMakesANewSettingsFileThatOnlyThePersonReads(t *testing.T) {
	claude := filepath.Join(t.TempDir(), "claude")
	run := runBitbucketLogin(t, claude, []string{bbEmail, bbToken}, http.StatusOK)
	if run.code != 0 {
		t.Fatalf("exit %d: %s", run.code, run.stderr)
	}
	info, err := os.Stat(filepath.Join(claude, "settings.json"))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("settings.json: %v, %v", info, err)
	}
}

func TestBitbucketLoginSavesNothingWhenBitbucketRefusesTheToken(t *testing.T) {
	claude := t.TempDir()
	settings := filepath.Join(claude, "settings.json")
	if err := os.WriteFile(settings, []byte(`{"env":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	run := runBitbucketLogin(t, claude, []string{bbEmail, bbToken}, http.StatusUnauthorized)
	if run.code != 1 || !strings.Contains(run.stderr, "Bitbucket refused the email and the token (HTTP 401)") {
		t.Errorf("exit %d, stderr %s", run.code, run.stderr)
	}
	if got, _ := os.ReadFile(settings); string(got) != `{"env":{}}` {
		t.Errorf("settings.json changed: %s", got)
	}
	if strings.Contains(run.term.String()+run.stdout+run.stderr, bbToken) {
		t.Error("the command printed the token")
	}
}

func TestBitbucketLoginWithNoTerminalSaysToRunItInATerminal(t *testing.T) {
	run := runBitbucketLogin(t, t.TempDir(), nil, http.StatusOK)
	want := "solidtrace bitbucket login: no terminal. Run it in a terminal: solidtrace bitbucket login\n"
	if run.code != 1 || run.stderr != want {
		t.Errorf("exit %d, stderr %q, want %q", run.code, run.stderr, want)
	}
	if len(run.requests) != 0 {
		t.Error("the command called Bitbucket")
	}
}

func TestBitbucketLoginKeepsASettingsFileThatIsNotJSON(t *testing.T) {
	claude := t.TempDir()
	settings := filepath.Join(claude, "settings.json")
	if err := os.WriteFile(settings, []byte(`{"model": "opus",`), 0o600); err != nil {
		t.Fatal(err)
	}
	run := runBitbucketLogin(t, claude, []string{bbEmail, bbToken}, http.StatusOK)
	if run.code != 1 || !strings.Contains(run.stderr, "is not a JSON object") {
		t.Errorf("exit %d, stderr %s", run.code, run.stderr)
	}
	if got, _ := os.ReadFile(settings); string(got) != `{"model": "opus",` {
		t.Errorf("settings.json changed: %s", got)
	}
}

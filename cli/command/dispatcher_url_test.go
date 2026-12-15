package command_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/solidtrace/cli/dispatcherapi"
	"github.com/solidtrace/cli/internal/fake"
)

type namedDispatcher struct {
	*httptest.Server
	requests atomic.Int32
}

// newNamedDispatcher answers runs list with one Run whose id is name, so
// the output shows which Dispatcher answered.
func newNamedDispatcher(t *testing.T, name string) *namedDispatcher {
	t.Helper()
	d := &namedDispatcher{}
	d.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		d.requests.Add(1)
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(dispatcherapi.Runs{Runs: []dispatcherapi.Run{
			{ID: name, State: dispatcherapi.StateDone, Project: "shop", CreatedAt: created, Prompt: "Fix the cart"}}})
	}))
	t.Cleanup(d.Close)
	return d
}

func (w *world) runsList(args ...string) (code int, stdout, stderr string) {
	w.t.Helper()
	before, beforeErr := len(w.stdout.String()), len(w.stderr.String())
	code = w.run(append([]string{"runs", "list"}, args...)...)
	return code, w.stdout.String()[before:], w.stderr.String()[beforeErr:]
}

func TestADispatcherVerbUsesTheOrganizationsDispatcherURL(t *testing.T) {
	organization := newNamedDispatcher(t, "r-organization")
	org := acme
	org.DispatcherURL = organization.URL
	w := newWorld(t, org)
	w.signIn()

	code, out, stderr := w.runsList()
	if code != 0 || !strings.Contains(out, "r-organization,done") {
		t.Fatalf("runs list: exit %d\nstdout: %s\nstderr: %s", code, out, stderr)
	}
}

func TestTheDispatcherFlagIsForOneCommandOnly(t *testing.T) {
	organization := newNamedDispatcher(t, "r-organization")
	given := newNamedDispatcher(t, "r-given")
	org := acme
	org.DispatcherURL = organization.URL
	w := newWorld(t, org)
	w.signIn()

	if code, out, stderr := w.runsList("--dispatcher", given.URL); code != 0 || !strings.Contains(out, "r-given,done") {
		t.Fatalf("runs list --dispatcher: exit %d\nstdout: %s\nstderr: %s", code, out, stderr)
	}
	if code, out, stderr := w.runsList(); code != 0 || !strings.Contains(out, "r-organization,done") {
		t.Fatalf("runs list after --dispatcher: exit %d\nstdout: %s\nstderr: %s", code, out, stderr)
	}
	if n := given.requests.Load(); n != 1 {
		t.Errorf("the --dispatcher Dispatcher got %d requests, want 1", n)
	}
}

func TestAnOrganizationWithNoUsableDispatcherURLGivesAnError(t *testing.T) {
	for _, tc := range []struct{ url, want string }{
		{"", "the Organization acme has no Dispatcher URL. An Instance admin sets it in Console, in Settings → " +
			"Instance. Until then, give --dispatcher URL on each command"},
		{"dispatcher.example.com:7600", `the Organization's Dispatcher URL "dispatcher.example.com:7600" is not an ` +
			"http:// or https:// URL"},
	} {
		org := acme
		org.DispatcherURL = tc.url
		w := newWorld(t, org)
		w.signIn()

		code, out, stderr := w.runsList()
		if code != 1 || out != "" || !strings.Contains(stderr, tc.want) {
			t.Errorf("Dispatcher URL %q: exit %d\nstdout: %s\nstderr: %s\nwant stderr with: %s", tc.url, code, out, stderr, tc.want)
		}
	}
}

func TestAnOldKeptDispatcherURLIsRemovedAndNotRead(t *testing.T) {
	organization := newNamedDispatcher(t, "r-organization")
	old := newNamedDispatcher(t, "r-old")
	org := acme
	org.DispatcherURL = organization.URL
	w := newWorld(t, org)
	w.signIn()
	kept := filepath.Join(w.dir, "dispatcher.json")
	if err := os.WriteFile(kept, []byte(`{"url":"`+old.URL+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	if code, out, stderr := w.runsList(); code != 0 || !strings.Contains(out, "r-organization,done") {
		t.Fatalf("runs list: exit %d\nstdout: %s\nstderr: %s", code, out, stderr)
	}
	if n := old.requests.Load(); n != 0 {
		t.Errorf("the old kept Dispatcher got %d requests, want 0", n)
	}
	if _, err := os.Stat(kept); !os.IsNotExist(err) {
		t.Errorf("%s is still there (%v)", kept, err)
	}
}

func TestAServerFromBeforeTheFieldAsksForTheDispatcherOnEachCommand(t *testing.T) {
	org := acme
	org.OlderServer = true
	w := newWorld(t, org)
	w.signIn()

	code, out, stderr := w.runsList()
	want := "the SolidTrace server is older than this CLI and does not give the Organization's Dispatcher URL. " +
		"Give --dispatcher URL on each command until the server is upgraded"
	if code != 1 || out != "" || !strings.Contains(stderr, want) {
		t.Errorf("exit %d\nstdout: %s\nstderr: %s\nwant stderr with: %s", code, out, stderr, want)
	}
}

func TestWithEventStoreDownTheVerbSaysSoAndTheDispatcherFlagStillWorks(t *testing.T) {
	organization := newNamedDispatcher(t, "r-organization")
	given := newNamedDispatcher(t, "r-given")
	org := acme
	org.DispatcherURL = organization.URL
	w := newWorld(t, org)
	w.signIn()
	w.agent.Set(func(a *fake.AgentAPI) { a.Down = true })

	code, out, stderr := w.runsList()
	if code != 1 || out != "" || !strings.Contains(stderr, "get the Organization's Dispatcher URL: ") ||
		strings.Contains(stderr, "has no Dispatcher URL") {
		t.Errorf("runs list with EventStore down: exit %d\nstdout: %s\nstderr: %s", code, out, stderr)
	}
	if code, out, stderr := w.runsList("--dispatcher", given.URL); code != 0 || !strings.Contains(out, "r-given,done") {
		t.Errorf("runs list --dispatcher with EventStore down: exit %d\nstdout: %s\nstderr: %s", code, out, stderr)
	}
	if n := organization.requests.Load(); n != 0 {
		t.Errorf("the Organization's Dispatcher got %d requests, want 0", n)
	}
}

func TestTheDispatcherURLMayEndWithASlash(t *testing.T) {
	organization := newNamedDispatcher(t, "r-organization")
	org := acme
	org.DispatcherURL = organization.URL + "/"
	w := newWorld(t, org)
	w.signIn()

	if code, out, stderr := w.runsList(); code != 0 || !strings.Contains(out, "r-organization,done") {
		t.Errorf("runs list: exit %d\nstdout: %s\nstderr: %s", code, out, stderr)
	}
}

func TestADispatcherFlagThatIsNotAnHTTPURLIsRefused(t *testing.T) {
	organization := newNamedDispatcher(t, "r-organization")
	org := acme
	org.DispatcherURL = organization.URL
	w := newWorld(t, org)
	w.signIn()

	code, out, stderr := w.runsList("--dispatcher", "dispatcher.example.com:7600")
	want := `--dispatcher must be an http:// or https:// URL, not "dispatcher.example.com:7600"`
	if code != 1 || out != "" || !strings.Contains(stderr, want) || organization.requests.Load() != 0 {
		t.Errorf("exit %d\nstdout: %s\nstderr: %s\nwant stderr with: %s", code, out, stderr, want)
	}
}

func TestWithEventStoreDownTheErrorGivesTheDispatcherURLThatTheCaptureKept(t *testing.T) {
	organization := newNamedDispatcher(t, "r-organization")
	org := acme
	org.DispatcherURL = organization.URL
	w := newWorld(t, org)
	w.signIn()
	w.session(w.gitRepo("origin=https://bitbucket.org/acme/shop.git")).keepList()
	w.agent.Set(func(a *fake.AgentAPI) { a.Down = true })

	code, _, stderr := w.runsList()
	want := ". The last Dispatcher URL of the Organization was " + organization.URL + ": give --dispatcher " +
		organization.URL + " to use it for one command"
	if code != 1 || !strings.Contains(stderr, want) {
		t.Errorf("exit %d\nstderr: %s\nwant stderr with: %s", code, stderr, want)
	}
}

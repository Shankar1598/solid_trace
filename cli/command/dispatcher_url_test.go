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
		{"", "the Organization acme has no Dispatcher URL. An admin sets it in Console, in Settings → Instance. " +
			"Or give --dispatcher URL for one command"},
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

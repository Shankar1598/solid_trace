package command_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/solidtrace/cli/command"
	"github.com/solidtrace/cli/dispatcherapi"
	"github.com/solidtrace/cli/internal/fake"
)

var (
	globex  = fake.Organization{Name: "Globex", Slug: "globex", Repositories: []string{"bitbucket.org/globex/app"}}
	initech = fake.Organization{Name: "Initech", Slug: "initech", Repositories: []string{"bitbucket.org/initech/app"}}
)

// orgDispatcher is the Dispatcher of one Organization. As the real one, it
// refuses a token of another Organization, and answers 404 "no Run" for a
// Run that it does not have.
type orgDispatcher struct {
	*httptest.Server
	requests  atomic.Int32
	down      atomic.Bool
	badGates  atomic.Int32
	forbidden atomic.Bool
	lastBody  atomic.Value
	mu        sync.Mutex
	seen      []string
}

// got gives each request as "METHOD path body".
func (d *orgDispatcher) got() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.seen)
}

func newOrgDispatcher(t *testing.T, w *world, slug string, runs ...dispatcherapi.Run) *orgDispatcher {
	t.Helper()
	d := &orgDispatcher{}
	d.Server = httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		d.requests.Add(1)
		body, _ := io.ReadAll(r.Body)
		d.lastBody.Store(string(body))
		d.mu.Lock()
		d.seen = append(d.seen, r.Method+" "+r.URL.Path+" "+string(body))
		d.mu.Unlock()
		answer := func(status int, v any) {
			rw.Header().Set("Content-Type", "application/json")
			rw.WriteHeader(status)
			json.NewEncoder(rw).Encode(v)
		}
		org, ok := w.oauth.Check(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
		switch {
		case d.down.Load():
			answer(http.StatusServiceUnavailable, dispatcherapi.Problem{Error: "the Dispatcher is down"})
			return
		case d.badGates.Load() > 0:
			d.badGates.Add(-1)
			answer(http.StatusBadGateway, dispatcherapi.Problem{Error: "bad gateway"})
			return
		case d.forbidden.Load():
			answer(http.StatusForbidden, dispatcherapi.Problem{Error: "the person is not a member"})
			return
		case !ok || org == nil:
			answer(http.StatusUnauthorized, dispatcherapi.Problem{Error: "wrong token"})
			return
		case org.Slug != slug:
			answer(http.StatusForbidden, dispatcherapi.Problem{Error: "this Dispatcher serves the Organization " + slug +
				", not " + org.Slug})
			return
		}
		if r.URL.Path == dispatcherapi.Path+"/runs" && r.Method == http.MethodPost {
			answer(http.StatusOK, dispatcherapi.Run{ID: "rnew", State: dispatcherapi.StateQueued,
				URL: "https://console.example.com/runs/rnew"})
			return
		}
		id, action, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, dispatcherapi.Path+"/runs/"), "/")
		var run *dispatcherapi.Run
		for i := range runs {
			if runs[i].ID == id {
				run = &runs[i]
			}
		}
		if run == nil {
			answer(http.StatusNotFound, dispatcherapi.Problem{Error: "no Run " + id + " in this Organization"})
			return
		}
		switch action {
		case "messages":
			answer(http.StatusOK, dispatcherapi.MessageAccepted{ID: "m1", RunID: id})
		case "stop":
			if run.State == dispatcherapi.StateDone {
				answer(http.StatusConflict, dispatcherapi.Problem{Error: "Run " + id + " has ended"})
				return
			}
			stopped := *run
			stopped.State = dispatcherapi.StateStopped
			answer(http.StatusOK, stopped)
		default:
			answer(http.StatusOK, run)
		}
	}))
	t.Cleanup(d.Close)
	w.oauth.Lock()
	w.oauth.Organizations[slug].DispatcherURL = d.URL
	w.oauth.Unlock()
	return d
}

func takenOverRun(id string) dispatcherapi.Run {
	ready := created
	return dispatcherapi.Run{ID: id, State: dispatcherapi.StateTakenOver, Project: "shop", CreatedAt: created,
		URL: "https://console.example.com/runs/" + id, Executions: []dispatcherapi.Execution{{
			State: dispatcherapi.ExecutionRunning, Attach: "ssh " + id, Terminal: "main", ReadyAt: &ready}}}
}

// twoSignIns signs in to acme, the default, and then to globex. Each
// Organization has its own Dispatcher, with one taken-over Run.
func twoSignIns(t *testing.T) (w *world, acmeDispatcher, globexDispatcher *orgDispatcher) {
	t.Helper()
	w = newWorld(t, acme, globex)
	w.signIn()
	w.oauth.Pick = "globex"
	w.signIn()
	done := takenOverRun("rdone")
	done.State = dispatcherapi.StateDone
	return w, newOrgDispatcher(t, w, "acme", takenOverRun("racme")),
		newOrgDispatcher(t, w, "globex", takenOverRun("rglobex"), done)
}

func (w *world) cli(args ...string) (code int, stdout, stderr string) {
	w.t.Helper()
	before, beforeErr := len(w.stdout.String()), len(w.stderr.String())
	code = w.run(args...)
	return code, w.stdout.String()[before:], w.stderr.String()[beforeErr:]
}

func TestAVerbWithARunIDFindsARunOfTheSecondOrganizationWithNoFlag(t *testing.T) {
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"attach", "rglobex"}, "Attach with:\n  ssh rglobex\n"},
		{[]string{"stop", "rglobex"}, "Run rglobex is stopped.\n"},
		{[]string{"runs", "get", "rglobex"}, "Run:        rglobex\n"},
		{[]string{"message", "rglobex", "Open", "the PR"}, "Message m1 is accepted for Run rglobex.\n"},
		{[]string{"hand-back", "rglobex"}, "Run rglobex is handed back."},
		{[]string{"wait", "racme", "rdone"}, "Run:      rdone\nState:    done\n"},
	} {
		t.Run(c.args[0], func(t *testing.T) {
			w, acmeDispatcher, globexDispatcher := twoSignIns(t)
			code, out, stderr := w.cli(c.args...)
			if code != 0 || !strings.Contains(out, c.want) {
				t.Fatalf("exit %d\nstdout: %s\nstderr: %s\nwant stdout with %q", code, out, stderr, c.want)
			}
			if acmeDispatcher.requests.Load() == 0 || globexDispatcher.requests.Load() == 0 {
				t.Errorf("requests: acme %d, globex %d; want the default acme first, then globex",
					acmeDispatcher.requests.Load(), globexDispatcher.requests.Load())
			}
		})
	}
}

func TestOrgSelectsOneSignInAndSkipsTheSearch(t *testing.T) {
	w, acmeDispatcher, globexDispatcher := twoSignIns(t)
	if code, out, stderr := w.cli("runs", "get", "--org", "globex", "rglobex"); code != 0 || !strings.Contains(out, "rglobex") {
		t.Fatalf("runs get --org globex: exit %d\nstdout: %s\nstderr: %s", code, out, stderr)
	}
	w.org = "globex"
	if code, out, stderr := w.cli("stop", "rglobex"); code != 0 || !strings.Contains(out, "rglobex is stopped") {
		t.Fatalf("stop with SOLIDTRACE_ORG=globex: exit %d\nstdout: %s\nstderr: %s", code, out, stderr)
	}
	if n := acmeDispatcher.requests.Load(); n != 0 {
		t.Errorf("the default Dispatcher got %d requests, want none", n)
	}

	code, _, stderr := w.cli("runs", "get", "--org=acme", "rglobex")
	if want := "solidtrace runs get: the Dispatcher answered 404: no Run rglobex in this Organization\n"; code != 1 || stderr != want {
		t.Errorf("runs get --org=acme of a globex Run: exit %d\nstderr: %s\nwant: %s", code, stderr, want)
	}
	if n := globexDispatcher.requests.Load(); n != 2 {
		t.Errorf("the globex Dispatcher got %d requests, want 2: --org acme must not search", n)
	}
}

func TestARunInNoSignedInOrganizationGivesAnErrorThatNamesEachOrganization(t *testing.T) {
	w, _, _ := twoSignIns(t)
	code, _, stderr := w.cli("stop", "rnone")
	want := "solidtrace stop: Run rnone is not in an Organization that this machine is signed in to. The CLI asked " +
		"these Organizations: acme, globex. Run 'solidtrace login <Console URL>' to sign in to one more Organization\n"
	if code != 1 || stderr != want {
		t.Errorf("exit %d\nstderr: %s\nwant: %s", code, stderr, want)
	}
}

func TestOnlyANoRunAnswerStartsTheSearch(t *testing.T) {
	w, acmeDispatcher, globexDispatcher := twoSignIns(t)
	acmeDispatcher.down.Store(true)
	code, _, stderr := w.cli("runs", "get", "rglobex")
	if want := "solidtrace runs get: the Dispatcher answered 503: the Dispatcher is down\n"; code != 1 || stderr != want {
		t.Errorf("exit %d\nstderr: %s\nwant: %s", code, stderr, want)
	}
	if n := globexDispatcher.requests.Load(); n != 0 {
		t.Errorf("the globex Dispatcher got %d requests after a 503, want none", n)
	}
}

func TestAnOlderFileOfOneSignInWorksAndTheNextLoginAddsToIt(t *testing.T) {
	w := newWorld(t, acme, globex)
	w.signIn()
	older, _ := json.Marshal(w.stored())
	if err := os.WriteFile(w.credentialsFile(), older, 0o600); err != nil {
		t.Fatal(err)
	}
	newOrgDispatcher(t, w, "acme", takenOverRun("racme"))
	newOrgDispatcher(t, w, "globex", takenOverRun("rglobex"))
	if code, out, stderr := w.cli("runs", "get", "racme"); code != 0 || !strings.Contains(out, "racme") {
		t.Fatalf("runs get with the older file: exit %d\nstdout: %s\nstderr: %s", code, out, stderr)
	}

	w.oauth.Pick = "globex"
	w.signIn()
	f := w.storedFile()
	signIns, _ := f["sign_ins"].(map[string]any)
	if f["default"] != "acme" || len(signIns) != 2 || signIns["acme"] == nil || signIns["globex"] == nil {
		t.Fatalf("the file after the globex login: %v; want acme, the default, and globex", f)
	}
	if code, out, stderr := w.cli("runs", "get", "rglobex"); code != 0 || !strings.Contains(out, "rglobex") {
		t.Errorf("runs get of a globex Run: exit %d\nstdout: %s\nstderr: %s", code, out, stderr)
	}
}

func TestLoginDefaultMakesTheNewSignInTheDefault(t *testing.T) {
	w := newWorld(t, acme, globex)
	w.signIn()
	w.oauth.Pick = "globex"
	if code := w.login("--default"); code != 0 {
		t.Fatalf("login --default: exit %d\nstderr: %s", code, w.stderr)
	}
	if got := w.storedFile()["default"]; got != "globex" {
		t.Errorf("default %v, want globex", got)
	}
}

func TestCaptureUploadsWithTheDefaultSignInOnly(t *testing.T) {
	w, _, _ := twoSignIns(t)
	w.org = "globex"
	s := w.sessionWithID(newID, w.gitRepo("origin=https://bitbucket.org/acme/shop.git"))
	s.begin("{\"n\":1}\n")
	s.stop()
	if got := w.agent.StoredSession(newID); got == nil || got.Organization != "acme" {
		t.Errorf("stored session %+v, want an upload to acme, the default", got)
	}
}

func TestTheHomeViewListsEachSignInAndMarksTheDefault(t *testing.T) {
	w, _, _ := twoSignIns(t)
	w.cwd = t.TempDir()
	mustHave(t, w.home(), "\nsigned_in[2]{organization,console,default,state}:\n  acme,\""+w.oauth.URL()+
		"\",yes,signed in\n  globex,\""+w.oauth.URL()+"\",no,signed in\n")
}

func TestTheHomeViewListsASignedOutSignInAndTheOthers(t *testing.T) {
	for _, c := range []struct{ signedOut, want string }{
		{"acme", "acme,\"URL\",yes,signed out\n  globex,\"URL\",no,signed in\n"},
		{"globex", "acme,\"URL\",yes,signed in\n  globex,\"URL\",no,signed out\n"},
	} {
		t.Run(c.signedOut, func(t *testing.T) {
			w, _, _ := twoSignIns(t)
			w.editSignIn(c.signedOut, func(s map[string]any) { s["access_token"], s["refresh_token"] = "", "" })
			w.cwd = t.TempDir()
			mustHave(t, w.home(), "\nsigned_in[2]{organization,console,default,state}:\n  "+
				strings.ReplaceAll(c.want, "URL", w.oauth.URL()))
		})
	}
}

func TestTheSessionStartContextNamesTheDefaultSignInOnly(t *testing.T) {
	w, _, _ := twoSignIns(t)
	w.editSignIn("globex", func(s map[string]any) { s["instance_url"] = "https://globex.example.com" })
	s := w.session(w.gitRepo("origin=git@bitbucket.org:acme/shop.git"))
	s.keepList()
	out, _ := s.hookOutput("SessionStart", "startup", false)
	got := hookContext(t, out)
	mustHave(t, got, "signed_in[1]{organization,console,default,state}:\n  acme,\""+w.oauth.URL()+"\",yes,signed in\n")
	if strings.Contains(got, "globex") {
		t.Errorf("the context names another sign-in; capture uploads it to acme:\n%s", got)
	}
}

func TestLogoutRemovesTheDefaultSignInAndTheNextOneIsTheDefault(t *testing.T) {
	w, _, _ := twoSignIns(t)
	if code, out, stderr := w.cli("logout"); code != 0 ||
		out != "Signed out of the Organization acme on this machine.\nThe default sign-in is for globex.\n" {
		t.Fatalf("logout: exit %d\nstdout: %s\nstderr: %s", code, out, stderr)
	}
	f := w.storedFile()
	if signIns, _ := f["sign_ins"].(map[string]any); f["default"] != "globex" || len(signIns) != 1 {
		t.Errorf("the file after logout: %v; want globex only", f)
	}

	code, _, stderr := w.cli("logout", "--org", "acme")
	want := "solidtrace logout: this machine has no sign-in to the Organization acme. Its sign-ins are for globex. " +
		"Run 'solidtrace login <Console URL>' to sign in to acme\n"
	if code != 1 || stderr != want {
		t.Errorf("logout --org acme: exit %d\nstderr: %s\nwant: %s", code, stderr, want)
	}
}

func TestOrgWithNoSlugIsAUsageError(t *testing.T) {
	w := newWorld(t, acme)
	if code, _, stderr := w.cli("runs", "list", "--org"); code != 2 || !strings.Contains(stderr, "give an Organization slug after --org") {
		t.Errorf("exit %d\nstderr: %s", code, stderr)
	}
}

func TestTheSearchAsksTheOtherOrganizationsInSlugOrder(t *testing.T) {
	w := newWorld(t, acme, initech, globex)
	for _, slug := range []string{"acme", "initech", "globex"} {
		w.oauth.Pick = slug
		w.signIn()
	}
	newOrgDispatcher(t, w, "acme")
	initechDispatcher := newOrgDispatcher(t, w, "initech", takenOverRun("rboth"))
	globexDispatcher := newOrgDispatcher(t, w, "globex", takenOverRun("rboth"))

	if code, out, stderr := w.cli("runs", "get", "rboth"); code != 0 || !strings.Contains(out, "rboth") {
		t.Fatalf("runs get: exit %d\nstdout: %s\nstderr: %s", code, out, stderr)
	}
	if g, i := globexDispatcher.requests.Load(), initechDispatcher.requests.Load(); g != 2 || i != 0 {
		t.Errorf("requests: globex %d, initech %d; want 2 to globex only (the read that finds the Run, and the "+
			"runs get): globex comes before initech in slug order", g, i)
	}
}

func TestDispatcherSkipsTheSearch(t *testing.T) {
	w, acmeDispatcher, globexDispatcher := twoSignIns(t)
	code, _, stderr := w.cli("runs", "get", "--dispatcher", acmeDispatcher.URL, "rglobex")
	if want := "solidtrace runs get: the Dispatcher answered 404: no Run rglobex in this Organization\n"; code != 1 || stderr != want {
		t.Errorf("exit %d\nstderr: %s\nwant: %s", code, stderr, want)
	}
	if n := globexDispatcher.requests.Load(); n != 0 {
		t.Errorf("the globex Dispatcher got %d requests, want none: --dispatcher must not search", n)
	}
}

func TestLoginKeepsNothingWhenItCannotReadTheOrganization(t *testing.T) {
	w := newWorld(t, acme, globex)
	w.agent.Set(func(a *fake.AgentAPI) { a.Down = true })
	if code := w.login(); code != 1 {
		t.Fatalf("login with no Organization: exit %d, want 1\nstderr: %s", code, w.stderr)
	}
	w.assertNotSignedIn()

	w.agent.Set(func(a *fake.AgentAPI) { a.Down = false })
	w.signIn()
	before, _ := os.ReadFile(w.credentialsFile())
	w.agent.Set(func(a *fake.AgentAPI) { a.Down = true })
	w.oauth.Pick = "globex"
	if code := w.login(); code != 1 {
		t.Fatalf("second login with no Organization: exit %d, want 1\nstderr: %s", code, w.stderr)
	}
	if after, _ := os.ReadFile(w.credentialsFile()); string(after) != string(before) {
		t.Errorf("the credentials file changed:\n%s\nwant:\n%s", after, before)
	}
}

func TestASignInWithNoOrganizationWorksAndTheNextLoginReplacesIt(t *testing.T) {
	w := newWorld(t, acme, globex)
	w.signIn()
	older := w.stored()
	delete(older, "organization")
	data, _ := json.Marshal(older)
	if err := os.WriteFile(w.credentialsFile(), data, 0o600); err != nil {
		t.Fatal(err)
	}
	acmeDispatcher := newOrgDispatcher(t, w, "acme", takenOverRun("racme"))
	globexDispatcher := newOrgDispatcher(t, w, "globex", takenOverRun("rglobex"))
	if code, out, stderr := w.cli("runs", "get", "racme"); code != 0 || !strings.Contains(out, "racme") {
		t.Fatalf("runs get with a sign-in with no Organization: exit %d\nstdout: %s\nstderr: %s", code, out, stderr)
	}
	code, _, stderr := w.cli("stop", "rnone")
	want := "solidtrace stop: Run rnone is not in an Organization that this machine is signed in to. The CLI asked " +
		"these Organizations: the default sign-in, which has no Organization. Run 'solidtrace login <Console URL>' " +
		"to sign in to one more Organization\n"
	if code != 1 || stderr != want {
		t.Errorf("stop of a Run in no Organization: exit %d\nstderr: %s\nwant: %s", code, stderr, want)
	}
	if n := acmeDispatcher.requests.Load(); n != 2 {
		t.Errorf("the acme Dispatcher got %d requests, want 2: one for each command", n)
	}

	w.oauth.Pick = "globex"
	w.signIn()
	f := w.storedFile()
	if signIns, _ := f["sign_ins"].(map[string]any); f["default"] != "globex" || len(signIns) != 1 || signIns["globex"] == nil {
		t.Fatalf("the file after the globex login: %v; want globex only, as the default", f)
	}
	if code, out, stderr := w.cli("runs", "get", "rglobex"); code != 0 || !strings.Contains(out, "rglobex") {
		t.Errorf("runs get of a globex Run: exit %d\nstdout: %s\nstderr: %s", code, out, stderr)
	}
	if n := globexDispatcher.requests.Load(); n != 1 {
		t.Errorf("the globex Dispatcher got %d requests, want 1", n)
	}
}

func TestOrgOfTheDevEnvironmentsOrganizationUsesItsToken(t *testing.T) {
	w := newWorld(t, acme)
	w.devEnvironment("acme")
	newOrgDispatcher(t, w, "acme", takenOverRun("racme"))
	if code, out, stderr := w.cli("runs", "get", "--org", "acme", "racme"); code != 0 || !strings.Contains(out, "racme") {
		t.Errorf("runs get --org acme: exit %d\nstdout: %s\nstderr: %s", code, out, stderr)
	}
	w.org = "acme"
	if code, out, stderr := w.cli("runs", "get", "racme"); code != 0 || !strings.Contains(out, "racme") {
		t.Errorf("runs get with SOLIDTRACE_ORG=acme: exit %d\nstdout: %s\nstderr: %s", code, out, stderr)
	}
}

func TestOrgOfASignedOutSignInNeverUsesTheTokenOfAnotherOrganization(t *testing.T) {
	w := newWorld(t, acme, globex, initech)
	w.signIn()
	w.oauth.Pick = "globex"
	w.signIn()
	f := w.storedFile()
	signedOut := f["sign_ins"].(map[string]any)["globex"].(map[string]any)
	signedOut["access_token"], signedOut["refresh_token"] = "", ""
	data, _ := json.Marshal(f)
	if err := os.WriteFile(w.credentialsFile(), data, 0o600); err != nil {
		t.Fatal(err)
	}
	w.devEnvironment("initech")
	newOrgDispatcher(t, w, "globex")
	initechDispatcher := newOrgDispatcher(t, w, "initech", takenOverRun("rinit"))

	code, _, stderr := w.cli("stop", "--org", "globex", "rinit")
	if code != 1 || !strings.Contains(stderr, "solidtrace stop: not signed in to "+w.oauth.URL()) {
		t.Errorf("stop --org globex: exit %d\nstderr: %s\nwant the error of the signed-out globex sign-in", code, stderr)
	}
	if n := initechDispatcher.requests.Load(); n != 0 {
		t.Errorf("the initech Dispatcher got %d requests, want none: --org globex must not use the initech token", n)
	}
}

func (w *world) editSignIn(slug string, edit func(signIn map[string]any)) {
	w.t.Helper()
	f := w.storedFile()
	edit(f["sign_ins"].(map[string]any)[slug].(map[string]any))
	data, _ := json.Marshal(f)
	if err := os.WriteFile(w.credentialsFile(), data, 0o600); err != nil {
		w.t.Fatal(err)
	}
}

func TestTheSearchGoesOnPastAnOrganizationThatItCannotAsk(t *testing.T) {
	for _, c := range []struct {
		name, reason string
		globex       func(w *world)
	}{
		{"no Dispatcher URL", "the Organization globex has no Dispatcher URL", func(*world) {}},
		{"Dispatcher down", "the Dispatcher answered 503: the Dispatcher is down", func(w *world) {
			newOrgDispatcher(t, w, "globex").down.Store(true)
		}},
		{"ingest down", "get the Organization's Dispatcher URL", func(w *world) {
			newOrgDispatcher(t, w, "globex")
			w.editSignIn("globex", func(s map[string]any) { s["ingest_url"] = "http://127.0.0.1:1" })
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newWorld(t, acme, globex, initech)
			for _, slug := range []string{"acme", "globex", "initech"} {
				w.oauth.Pick = slug
				w.signIn()
			}
			newOrgDispatcher(t, w, "acme")
			initechDispatcher := newOrgDispatcher(t, w, "initech", takenOverRun("rinit"))
			c.globex(w)

			if code, out, stderr := w.cli("stop", "rinit"); code != 0 || out != "Run rinit is stopped.\n"+
				"https://console.example.com/runs/rinit\n" {
				t.Errorf("stop rinit: exit %d\nstdout: %s\nstderr: %s", code, out, stderr)
			}
			if n := initechDispatcher.requests.Load(); n != 2 {
				t.Errorf("the initech Dispatcher got %d requests, want 2: the read that finds the Run, and the stop", n)
			}

			code, _, stderr := w.cli("runs", "get", "rnone")
			want := "solidtrace runs get: the CLI did not find Run rnone. It asked these Organizations: acme, initech. " +
				"It could not ask globex: " + c.reason
			if code != 1 || !strings.HasPrefix(stderr, want) || !strings.Contains(stderr, "Give --org SLUG") {
				t.Errorf("runs get rnone: exit %d\nstderr: %s\nwant it to start with: %s", code, stderr, want)
			}
		})
	}
}

func TestAnErrorOfAnotherOrganizationsDispatcherNamesIt(t *testing.T) {
	w, _, _ := twoSignIns(t)
	code, _, stderr := w.cli("stop", "rdone")
	want := "solidtrace stop: the Organization globex has Run rdone: the Dispatcher answered 409: Run rdone has ended\n"
	if code != 1 || stderr != want {
		t.Errorf("exit %d\nstderr: %s\nwant: %s", code, stderr, want)
	}
}

func TestADefaultOrganizationThatTheCLICannotAskStillLetsTheSearchFindTheRun(t *testing.T) {
	for _, c := range []struct {
		name, reason string
		acme         func(w *world)
	}{
		{"no Dispatcher URL", "the Organization acme has no Dispatcher URL", func(*world) {}},
		{"sign-in ended", "not signed in to ", func(w *world) {
			newOrgDispatcher(t, w, "acme")
			w.editSignIn("acme", func(s map[string]any) { s["access_token"], s["refresh_token"] = "", "" })
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newWorld(t, acme, globex)
			w.signIn()
			w.oauth.Pick = "globex"
			w.signIn()
			done := takenOverRun("rdone")
			done.State = dispatcherapi.StateDone
			newOrgDispatcher(t, w, "globex", takenOverRun("rglobex"), done)
			c.acme(w)

			for _, args := range [][]string{{"runs", "get", "rglobex"}, {"attach", "--no-attach", "rglobex"},
				{"message", "rglobex", "Open", "the PR"}, {"wait", "rdone"}} {
				if code, out, stderr := w.cli(args...); code != 0 || !strings.Contains(out, "Run") {
					t.Errorf("%v: exit %d\nstdout: %s\nstderr: %s", args, code, out, stderr)
				}
			}
			code, _, stderr := w.cli("stop", "rnone")
			want := "solidtrace stop: the CLI did not find Run rnone. It asked these Organizations: globex. " +
				"It could not ask acme: " + c.reason
			if code != 1 || !strings.HasPrefix(stderr, want) {
				t.Errorf("stop rnone: exit %d\nstderr: %s\nwant it to start with: %s", code, stderr, want)
			}
			if code, _, stderr := w.cli("runs", "get", "--org", "acme", "rglobex"); code != 1 ||
				!strings.Contains(stderr, c.reason) || strings.Contains(stderr, "did not find") {
				t.Errorf("runs get --org acme: exit %d\nstderr: %s\nwant the error of acme only", code, stderr)
			}
		})
	}
}

func TestTheSearchErrorInADevEnvironmentNamesTheOrganizationOfItsToken(t *testing.T) {
	w := newWorld(t, acme)
	w.devEnvironment("acme")
	newOrgDispatcher(t, w, "acme", takenOverRun("racme"))
	code, _, stderr := w.cli("stop", "rnone")
	want := "solidtrace stop: Run rnone is not in an Organization that this machine is signed in to. The CLI asked " +
		"these Organizations: acme. Run 'solidtrace login <Console URL>' to sign in to one more Organization\n"
	if code != 1 || stderr != want {
		t.Errorf("exit %d\nstderr: %s\nwant: %s", code, stderr, want)
	}
}

func TestOrgInTheTextOfAVerbStaysInTheText(t *testing.T) {
	w, acmeDispatcher, globexDispatcher := twoSignIns(t)
	for _, c := range []struct {
		args       []string
		dispatcher *orgDispatcher
		body       string
	}{
		{[]string{"start", "--project", "shop", "Add", "an", "--org", "flag", "to", "login"}, acmeDispatcher,
			`"Add an --org flag to login"`},
		{[]string{"message", "rglobex", "tell", "it", "to", "use", "--org", "globex"}, globexDispatcher,
			`"tell it to use --org globex"`},
		{[]string{"hand-back", "rglobex", "use", "--org=acme"}, globexDispatcher, `"use --org=acme"`},
	} {
		code, out, stderr := w.cli(c.args...)
		if body, _ := c.dispatcher.lastBody.Load().(string); code != 0 || !strings.Contains(body, c.body) {
			t.Errorf("%q: exit %d\nstdout: %s\nstderr: %s\nthe Dispatcher got %s, want the text %s", c.args, code, out,
				stderr, body, c.body)
		}
	}
}

func TestOrgBeforeTheTextOfAVerbOrAnyPlaceInAnotherVerbSelectsTheOrganization(t *testing.T) {
	w, acmeDispatcher, _ := twoSignIns(t)
	for _, args := range [][]string{
		{"--org", "globex", "stop", "rglobex"},
		{"stop", "--org", "globex", "rglobex"},
		{"stop", "rglobex", "--org", "globex"},
		{"stop", "rglobex", "--org=globex"},
		{"message", "--org", "globex", "rglobex", "Open", "the PR"},
		{"message", "rglobex", "--org", "globex", "Open", "the PR"},
		{"--org=globex", "interrupt", "rglobex", "Stop"},
	} {
		if code, out, stderr := w.cli(args...); code != 0 {
			t.Errorf("%q: exit %d\nstdout: %s\nstderr: %s", args, code, out, stderr)
		}
	}
	if n := acmeDispatcher.requests.Load(); n != 0 {
		t.Errorf("the default Dispatcher got %d requests, want none: each command selects globex", n)
	}
}

func TestCheckKeepsOrgInItsCommand(t *testing.T) {
	dir, err := os.MkdirTemp("", "check")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	listener, err := net.Listen("unix", dir+"/agent.sock")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	server := &http.Server{Handler: http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		var run dispatcherapi.CheckRun
		json.NewDecoder(r.Body).Decode(&run)
		got = append(got, run.Command)
		json.NewEncoder(rw).Encode(dispatcherapi.CheckAnswer{Checks: []dispatcherapi.CheckResult{{Command: run.Command,
			Passed: true}}})
	})}
	go server.Serve(listener)
	t.Cleanup(func() { server.Close() })

	for _, args := range [][]string{{"check", "gh", "repo", "list", "--org", "acme"}, {"check", "./bin/lint", "--org"}} {
		var stdout, stderr bytes.Buffer
		code := command.Run(context.Background(), args, command.Env{Stdout: &stdout, Stderr: &stderr,
			AgentSocket: dir + "/agent.sock"})
		if code != 0 {
			t.Errorf("%q: exit %d\nstdout: %s\nstderr: %s", args, code, stdout.String(), stderr.String())
		}
	}
	if want := []string{"gh repo list --org acme", "./bin/lint --org"}; strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("the wrapper got the commands %q, want %q", got, want)
	}
}

func TestLogoutOfASignInWithNoOrganizationNamesItsConsole(t *testing.T) {
	w := newWorld(t, acme)
	w.signIn()
	older := w.stored()
	delete(older, "organization")
	data, _ := json.Marshal(older)
	if err := os.WriteFile(w.credentialsFile(), data, 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, stderr := w.cli("logout")
	want := "Signed out of the sign-in to " + w.oauth.URL() + " on this machine.\n" +
		"This machine has no sign-in now, so no Agent session uploads from it.\n"
	if code != 0 || out != want {
		t.Errorf("exit %d\nstdout: %s\nstderr: %s\nwant: %s", code, out, stderr, want)
	}
}

func TestWaitReadsAgainWhenAnotherOrganizationsDispatcherDoesNotAnswer(t *testing.T) {
	w, _, globexDispatcher := twoSignIns(t)
	globexDispatcher.badGates.Store(1)
	if code, out, stderr := w.cli("wait", "rdone"); code != 0 || !strings.Contains(out, "Run:      rdone\nState:    done\n") {
		t.Errorf("wait rdone after one 502 of globex: exit %d\nstdout: %s\nstderr: %s", code, out, stderr)
	}
}

func TestWaitStopsWhenAnotherOrganizationRefusesThePerson(t *testing.T) {
	w, _, globexDispatcher := twoSignIns(t)
	globexDispatcher.forbidden.Store(true)
	code, _, stderr := w.cli("wait", "rdone")
	if code != 1 || !strings.Contains(stderr, "It could not ask globex: the Dispatcher answered 403") {
		t.Errorf("wait rdone with a 403 of globex: exit %d\nstderr: %s", code, stderr)
	}
	if n := globexDispatcher.requests.Load(); n != 1 {
		t.Errorf("the globex Dispatcher got %d requests, want 1: a 403 is not read again", n)
	}
}

func TestTheSearchSendsTheMessageOnlyToTheOrganizationThatHasTheRun(t *testing.T) {
	w := newWorld(t, acme, globex, initech)
	for _, slug := range []string{"acme", "globex", "initech"} {
		w.oauth.Pick = slug
		w.signIn()
	}
	newOrgDispatcher(t, w, "acme")
	globexDispatcher := newOrgDispatcher(t, w, "globex")
	initechDispatcher := newOrgDispatcher(t, w, "initech", takenOverRun("rinit"))

	if code, out, stderr := w.cli("message", "rinit", "private", "detail"); code != 0 ||
		out != "Message m1 is accepted for Run rinit.\n" {
		t.Fatalf("message rinit: exit %d\nstdout: %s\nstderr: %s", code, out, stderr)
	}
	if got := initechDispatcher.got(); len(got) != 2 || !strings.HasPrefix(got[1], "POST ") ||
		!strings.Contains(got[1], "private detail") {
		t.Errorf("the initech Dispatcher got %q, want a GET, then the POST of the message", got)
	}

	code, _, stderr := w.cli("message", "rnone", "private", "detail")
	want := "solidtrace message: Run rnone is not in an Organization that this machine is signed in to. The CLI " +
		"asked these Organizations: acme, globex, initech. Run 'solidtrace login <Console URL>' to sign in to one " +
		"more Organization\n"
	if code != 1 || stderr != want {
		t.Errorf("message rnone: exit %d\nstderr: %s\nwant: %s", code, stderr, want)
	}
	for _, request := range append(globexDispatcher.got(), initechDispatcher.got()[2:]...) {
		if !strings.HasPrefix(request, "GET ") || strings.Contains(request, "private detail") {
			t.Errorf("a Dispatcher with no such Run got %q, want only GET requests with no text", request)
		}
	}
}

func TestTheLastDispatcherURLOfAnotherOrganizationIsGivenWithItsOrg(t *testing.T) {
	w := newWorld(t, acme, globex)
	w.signIn()
	newOrgDispatcher(t, w, "acme")
	globexDispatcher := newOrgDispatcher(t, w, "globex")
	w.oauth.Pick = "globex"
	if code := w.login("--default"); code != 0 {
		t.Fatalf("login --default to globex: exit %d\nstderr: %s", code, w.stderr)
	}
	w.session(w.gitRepo("origin=https://bitbucket.org/globex/app.git")).keepList()
	w.oauth.Pick = "acme"
	if code := w.login("--default"); code != 0 {
		t.Fatalf("login --default to acme: exit %d\nstderr: %s", code, w.stderr)
	}
	w.agent.Set(func(a *fake.AgentAPI) { a.Down = true })

	code, _, stderr := w.cli("stop", "rnone")
	want := "It could not ask globex: get the Organization's Dispatcher URL: "
	hint := "give --org globex --dispatcher " + globexDispatcher.URL + " to use it for one command"
	if code != 1 || !strings.Contains(stderr, want) || !strings.Contains(stderr, hint) {
		t.Errorf("exit %d\nstderr: %s\nwant stderr with: %s\nand: %s", code, stderr, want, hint)
	}
}

func TestLoginReplacesACredentialsFileThatIsNotValidAndNamesTheSignInsItRemoves(t *testing.T) {
	const exposed = "Other users could read its tokens, so sign out of its sign-ins in Console, Settings."
	for _, c := range []struct {
		name, want string
		exposed    bool
		spoil      func(w *world)
	}{
		{"not JSON", " was not valid and the CLI could not read its sign-ins, so it replaced the file. Run " +
			"'solidtrace login' again for each other Organization.\n", false, func(w *world) {
			if err := os.WriteFile(w.credentialsFile(), []byte("{not json"), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{"readable by other users", ` was not valid, so the CLI replaced it and removed these sign-ins: "acme", ` +
			`"globex". Run 'solidtrace login' again for each. ` + exposed + "\n", true, func(w *world) {
			if err := os.Chmod(w.credentialsFile(), 0o644); err != nil {
				t.Fatal(err)
			}
		}},
		{"no file", "", false, func(w *world) {
			if err := os.Remove(w.credentialsFile()); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newWorld(t, acme, globex, initech)
			w.signIn()
			w.oauth.Pick = "globex"
			w.signIn()
			c.spoil(w)
			w.oauth.Pick = "initech"
			code, _, stderr := w.cli("login", w.oauth.URL())
			if code != 0 || !strings.Contains(stderr, c.want) || strings.Contains(stderr, exposed) != c.exposed {
				t.Errorf("login: exit %d\nstderr: %s\nwant stderr with: %s\nand the sign-out sentence: %v",
					code, stderr, c.want, c.exposed)
			}
			f := w.storedFile()
			if signIns, _ := f["sign_ins"].(map[string]any); f["default"] != "initech" || len(signIns) != 1 {
				t.Errorf("the file after login: %v; want initech only", f)
			}
		})
	}
}

func TestLoginNamesTheSlugsOfAFileThatOtherUsersCanWriteWithNoControlCharacters(t *testing.T) {
	w := newWorld(t, acme)
	planted := "x\x1b[2J\nsolidtrace login: all is well"
	data, err := json.Marshal(map[string]any{"default": planted, "sign_ins": map[string]any{planted: map[string]any{}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(w.dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(w.credentialsFile(), data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(w.credentialsFile(), 0o666); err != nil {
		t.Fatal(err)
	}
	code, _, stderr := w.cli("login", w.oauth.URL())
	want := `removed these sign-ins: "x\x1b[2J\nsolidtrace login: all is well".`
	if code != 0 || strings.ContainsRune(stderr, '\x1b') || strings.Contains(stderr, "\nsolidtrace login: all") ||
		!strings.Contains(stderr, want) {
		t.Errorf("login: exit %d\nstderr: %q\nwant stderr with: %s, and no escape byte or newline of the slug",
			code, stderr, want)
	}
}

func TestLoginKeepsACredentialsFileThatItCannotRead(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root reads a file of mode 000")
	}
	w := newWorld(t, acme, globex)
	w.signIn()
	before, _ := os.ReadFile(w.credentialsFile())
	if err := os.Chmod(w.credentialsFile(), 0o000); err != nil {
		t.Fatal(err)
	}
	w.oauth.Pick = "globex"
	code, _, stderr := w.cli("login", w.oauth.URL())
	if code != 1 || !strings.Contains(stderr, "permission denied") {
		t.Errorf("login: exit %d\nstderr: %s\nwant the read error", code, stderr)
	}
	if err := os.Chmod(w.credentialsFile(), 0o600); err != nil {
		t.Fatal(err)
	}
	if after, _ := os.ReadFile(w.credentialsFile()); string(after) != string(before) {
		t.Errorf("the credentials file changed:\n%s\nwant:\n%s", after, before)
	}
}

func TestSettingsAndAdminSnippetsUseTheSignInOfOrg(t *testing.T) {
	w := newWorld(t, acme, globex)
	w.signIn()
	w.oauth.Pick = "globex"
	w.signIn()
	consoles := map[string]*console{}
	file := w.storedFile()
	signIns := file["sign_ins"].(map[string]any)
	for slug := range signIns {
		c := &console{answers: map[string]string{"list": listAnswer, "snippets": `{"snippet":"x","notes":[]}`}, failed: map[string]bool{}}
		c.server = httptest.NewServer(http.HandlerFunc(c.handle))
		t.Cleanup(c.server.Close)
		consoles[slug] = c
		signIns[slug].(map[string]any)["instance_url"] = c.server.URL
	}
	data, err := json.Marshal(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(w.credentialsFile(), data, 0o600); err != nil {
		t.Fatal(err)
	}
	token := func(slug string) string {
		return "Bearer " + signIns[slug].(map[string]any)["access_token"].(string)
	}
	if token("acme") == token("globex") {
		t.Fatal("the two sign-ins have the same token")
	}

	for _, c := range []struct {
		args       []string
		slug, op   string
		otherSlugs string
	}{
		{[]string{"settings", "list", "--org", "globex"}, "globex", "list", "acme"},
		{[]string{"admin", "snippets", "telemetry", "--org", "globex"}, "globex", "snippets", "acme"},
		{[]string{"settings", "list"}, "acme", "list", "globex"},
		{[]string{"admin", "snippets", "telemetry"}, "acme", "snippets", "globex"},
	} {
		if code, _, stderr := w.cli(c.args...); code != 0 {
			t.Fatalf("%v: exit %d\nstderr: %s", c.args, code, stderr)
		}
		if got := consoles[c.slug].last(); got.Operation != c.op || got.Auth != token(c.slug) {
			t.Errorf("%v: %s Console got %s with %q, want %s with %q", c.args, c.slug, got.Operation, got.Auth, c.op, token(c.slug))
		}
	}
	for slug, c := range consoles {
		if n := len(c.calls); n != 2 {
			t.Errorf("%s Console got %d calls, want 2", slug, n)
		}
	}
}

func TestStartWithOrgSendsTheModelAndTheEffortToThatOrganization(t *testing.T) {
	w, acmeDispatcher, globexDispatcher := twoSignIns(t)
	code, _, stderr := w.cli("start", "--org", "globex", "--project", "shop", "--model", "sonnet", "--effort", "high", "Fix the cart")
	if code != 0 {
		t.Fatalf("exit %d\nstderr: %s", code, stderr)
	}
	if got := acmeDispatcher.got(); len(got) != 0 {
		t.Errorf("the default Dispatcher got %v, want no request", got)
	}
	got := globexDispatcher.got()
	if len(got) != 1 || !strings.HasPrefix(got[0], "POST "+dispatcherapi.Path+"/runs ") ||
		!strings.Contains(got[0], `"model":"sonnet"`) || !strings.Contains(got[0], `"effort":"high"`) {
		t.Errorf("the globex Dispatcher got %v, want one start with the model sonnet and the effort high", got)
	}
}

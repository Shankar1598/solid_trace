package command_test

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/solidtrace/cli/agentapi"
	"github.com/solidtrace/cli/agentsocket"
)

const (
	artifactSession = "0b6f3c1e-8d2a-4c5b-9e7f-1a2b3c4d5e6f"
	unknownArtifact = "5f0c1d2e-3a4b-4c5d-8e6f-7a8b9c0d1e2f"
)

func agentSocket(t *testing.T, handler http.HandlerFunc) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "agent-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	path := filepath.Join(dir, "agent.sock")
	listener, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: handler}
	go server.Serve(listener)
	t.Cleanup(func() { server.Close() })
	return path
}

// inARun gives the world the agent's socket of a Run. As the wrapper does, the
// socket sends the Artifact calls to SolidTrace with a token of its own, here
// of the Organization with that slug.
func (w *world) inARun(slug string) {
	w.t.Helper()
	solidTrace, err := url.Parse(w.agent.URL())
	if err != nil {
		w.t.Fatal(err)
	}
	token := w.oauth.AccessToken(slug)
	relay := &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) {
			r.SetURL(solidTrace)
			r.Out.Header.Set("Authorization", "Bearer "+token)
		},
		ModifyResponse: func(resp *http.Response) error {
			resp.Header.Set(agentapi.VersionHeader, "v9.9.9")
			return nil
		},
	}
	mux := http.NewServeMux()
	for _, route := range []string{agentsocket.AddArtifactRoute, agentsocket.ChangeArtifactRoute, agentsocket.DeleteArtifactRoute} {
		mux.Handle(route, relay)
	}
	w.agentSocket = agentSocket(w.t, func(rw http.ResponseWriter, r *http.Request) {
		if sent := r.Header.Get("Authorization"); sent != "" {
			w.t.Errorf("%s %s on the socket has the Authorization %q, want none", r.Method, r.URL.Path, sent)
		}
		mux.ServeHTTP(rw, r)
	})
	w.claudeSession = artifactSession
}

// inARunThatAnswers gives the world an agent's socket with one answer to each
// call. version is the wrapper's version header ("": it sends none).
func (w *world) inARunThatAnswers(version string, status int, message func(r *http.Request) string) {
	w.t.Helper()
	w.agentSocket = agentSocket(w.t, func(rw http.ResponseWriter, r *http.Request) {
		if version != "" {
			rw.Header().Set(agentapi.VersionHeader, version)
		}
		rw.Header().Set("Content-Type", "application/json")
		rw.WriteHeader(status)
		_ = json.NewEncoder(rw).Encode(map[string]string{"error": message(r)})
	})
	w.claudeSession = artifactSession
}

func (w *world) wantPrinted(code int, stdout, stderr string, args ...string) {
	w.t.Helper()
	w.stdout, w.stderr = &syncBuffer{}, &syncBuffer{}
	if got := w.run(args...); got != code || w.stdout.String() != stdout || w.stderr.String() != stderr {
		w.t.Fatalf("%q: exit %d\nstdout: %s\nstderr: %s\nwant exit %d\nstdout: %s\nstderr: %s", args, got, w.stdout,
			w.stderr, code, stdout, stderr)
	}
}

func TestTheArtifactCommandsInARunWithNoSignInPrintTheLinesOfASignedInComputer(t *testing.T) {
	computer, run := newArtifactWorld(t), newWorld(t, acme)
	run.agent.ConsoleURL = computer.agent.ConsoleURL
	run.inARun("acme")
	shot := run.artifact("shot.png", pngHead, 86000)
	report := run.artifact("report.md", "# Flow report\n", 2000)
	page := run.artifact("page.html", "<!doctype html><title>Flow report</title>", 5000)

	for name, w := range map[string]*world{"a signed-in computer": computer, "a Run": run} {
		w.stdout = &syncBuffer{}
		if code := w.run("artifact", "add", shot, report, "--caption", "The cart"); code != 0 {
			t.Fatalf("%s: artifact add: exit %d\nstderr: %s", name, code, w.stderr)
		}
		stored := w.agent.StoredArtifacts()
		if len(stored) != 2 {
			t.Fatalf("%s: SolidTrace has %d Artifacts, want 2", name, len(stored))
		}
		for _, file := range stored {
			if file.SessionID != artifactSession || file.Caption != "The cart" {
				t.Errorf("%s: stored in %s with the caption %q, want %s and The cart", name, file.SessionID, file.Caption, artifactSession)
			}
		}
		first := "https://console.example.com/acme/artifacts/" + stored[0].ID
		second := "https://console.example.com/acme/artifacts/" + stored[1].ID
		if got, want := w.stdout.String(), first+" image/png 84 KB\n"+second+" text/markdown 2 KB\n"; got != want {
			t.Errorf("%s: artifact add printed %q, want %q", name, got, want)
		}

		w.wantPrinted(0, first+" text/html 5 KB\n", "", "artifact", "update", first, page)
		w.wantPrinted(0, second+" text/markdown 2 KB\n", "", "artifact", "update", stored[1].ID, "--caption", "")
		stored = w.agent.StoredArtifacts()
		if stored[0].Caption != "The cart" || stored[0].ContentType != "text/html" || stored[1].Caption != "" {
			t.Errorf("%s: after the updates, SolidTrace has the captions %q and %q and the type %s", name,
				stored[0].Caption, stored[1].Caption, stored[0].ContentType)
		}

		w.wantPrinted(0, first+" deleted\n"+second+" deleted\n", "", "artifact", "delete", first, stored[1].ID)
		for _, file := range w.agent.StoredArtifacts() {
			if !file.Deleted {
				t.Errorf("%s: %s is not deleted", name, file.ID)
			}
		}
	}
	if _, err := os.Stat(run.credentialsFile()); !os.IsNotExist(err) {
		t.Errorf("the commands in a Run made a credentials file: %v", err)
	}
}

func TestTheArtifactCommandsInARunUseTheSocketAlsoWithASignIn(t *testing.T) {
	w := newWorld(t, acme, beta)
	w.agent.ConsoleURL = "https://console.example.com"
	w.signIn()
	w.inARun("beta")

	link := w.addedArtifact(w.artifact("shot.png", pngHead, 100))

	stored := w.agent.StoredArtifacts()
	if len(stored) != 1 || stored[0].Organization != "beta" || link != "https://console.example.com/beta/artifacts/"+stored[0].ID {
		t.Fatalf("artifact add printed the link %s and SolidTrace has %+v, want one Artifact in the Run's Organization beta", link, stored)
	}
	w.wantPrinted(0, link+" image/png 100 B\n", "", "artifact", "update", link, "--caption", "The cart")
	w.wantPrinted(0, link+" deleted\n", "", "artifact", "delete", link)
}

func TestAnArtifactLinkWithNoHostInARunIsPrintedAsTheWrapperGivesIt(t *testing.T) {
	for name, signedIn := range map[string]bool{"no sign-in": false, "a sign-in": true} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t, acme)
			if signedIn {
				w.signIn()
			}
			w.inARun("acme")

			link := w.addedArtifact(w.artifact("shot.png", pngHead, 100))

			if want := "/acme/artifacts/" + w.agent.StoredArtifacts()[0].ID; link != want {
				t.Errorf("artifact add printed the link %s, want %s", link, want)
			}
		})
	}
}

func TestArtifactAddInARunSendsToTheSessionOfClaudeCodeOrOfTheFlag(t *testing.T) {
	const given = "7c1d2e3f-4a5b-4c6d-8e9f-0a1b2c3d4e5f"
	for _, c := range []struct {
		name, want string
		flag       []string
	}{
		{"of Claude Code", artifactSession, nil},
		{"of the flag", given, []string{"--session", given}},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newWorld(t, acme)
			w.inARun("acme")

			if code := w.run(append([]string{"artifact", "add", w.artifact("shot.png", pngHead, 100)}, c.flag...)...); code != 0 {
				t.Fatalf("exit %d\nstderr: %s", code, w.stderr)
			}
			if stored := w.agent.StoredArtifacts(); len(stored) != 1 || stored[0].SessionID != c.want {
				t.Errorf("stored: %+v, want one file in %s", stored, c.want)
			}
		})
	}
}

func TestArtifactAddInARunGoesOnAfterAFileThatFailsAndExits1(t *testing.T) {
	w := newWorld(t, acme)
	w.agent.ConsoleURL = "https://console.example.com"
	w.inARun("acme")
	page := w.artifact("page.pdf", "%PDF-1.7\n\xe2\xe3\xcf\xd3", 60)
	report := w.artifact("report.md", "# Report\n", agentapi.MaxMarkdownArtifactBytes+1)

	code := w.run("artifact", "add", w.artifact("first.png", pngHead, 100), page, report, w.artifact("last.png", pngHead, 200))

	stored := w.agent.StoredArtifacts()
	if code != 1 || len(stored) != 2 {
		t.Fatalf("exit %d with %d stored files, want 1 with 2\nstderr: %s", code, len(stored), w.stderr)
	}
	link := "https://console.example.com/acme/artifacts/"
	if got, want := w.stdout.String(), link+stored[0].ID+" image/png 100 B\n"+link+stored[1].ID+" image/png 200 B\n"; got != want {
		t.Errorf("stdout: %q, want %q", got, want)
	}
	want := "solidtrace artifact add: " + page + ": SolidTrace keeps only PNG, JPEG, WebP and GIF images, MP4 and WebM videos, " +
		"HTML pages in UTF-8 that start with <!doctype html> or <html>, and Markdown text files in UTF-8 as Artifacts\n" +
		"solidtrace artifact add: " + report + ": An Artifact of type Markdown is at most 1 MiB; this one has 1048577 bytes.\n"
	if got := w.stderr.String(); got != want {
		t.Errorf("stderr: %q, want %q", got, want)
	}
}

func (w *world) artifactCommands() [][]string {
	return [][]string{
		{"artifact", "add", w.artifact("shot.png", pngHead, 100)},
		{"artifact", "update", unknownArtifact, "--caption", "The cart"},
		{"artifact", "delete", unknownArtifact},
	}
}

func TestTheArtifactCommandsInARunPrintTheMessageOfARefusalAndExit1(t *testing.T) {
	for _, c := range []struct {
		status  int
		message string
	}{
		{http.StatusForbidden, "This token is limited to the Agent sessions of a Run, and " + artifactSession + " is not one of them."},
		{http.StatusNotFound, "No Artifact " + unknownArtifact + " in Acme."},
		{http.StatusConflict, "the Execution is ending: the wrapper uploads no Artifact now"},
		{http.StatusGone, "This Artifact is deleted, so it cannot change."},
		{http.StatusRequestEntityTooLarge, "an Artifact is at most 32 MiB"},
		{http.StatusBadGateway, "SolidTrace does not accept the token of this Execution"},
	} {
		t.Run(http.StatusText(c.status), func(t *testing.T) {
			w := newWorld(t, acme)
			w.inARunThatAnswers("v9.9.9", c.status, func(*http.Request) string { return c.message })
			for _, args := range w.artifactCommands() {
				w.wantPrinted(1, "", "solidtrace artifact "+args[1]+": "+args[2]+": "+c.message+"\n", args...)
			}
		})
	}
}

func TestTheArtifactCommandsOnAnOlderWrapperSayThatTheFactoryIsTooOld(t *testing.T) {
	w := newWorld(t, acme)
	w.inARunThatAnswers("", http.StatusNotFound, func(r *http.Request) string {
		return "the agent's socket has no " + r.Method + " " + r.URL.Path
	})
	for _, args := range w.artifactCommands() {
		w.wantPrinted(1, "", "solidtrace artifact "+args[1]+": "+args[2]+": this factory is too old for Artifacts: "+
			"ask its operator to bake the agent VM image of a newer release\n", args...)
	}
}

func TestTheArtifactCommandsInARunOfAnOlderServerSayToUpgradeTheServer(t *testing.T) {
	w := newWorld(t, acme)
	w.inARunThatAnswers("v9.9.9", http.StatusNotFound, func(*http.Request) string { return "" })
	for _, args := range w.artifactCommands() {
		tooOld := "this SolidTrace server is too old to change or delete Artifacts: ask the operator to upgrade it"
		if args[1] == "add" {
			tooOld = "this SolidTrace server is too old for Artifacts: ask the operator to upgrade it"
		}
		w.wantPrinted(1, "", "solidtrace artifact "+args[1]+": "+args[2]+": "+tooOld+"\n", args...)
	}
}

func TestAnArtifactCommandInARunWhoseWrapperIsGoneSaysSoAndExits1(t *testing.T) {
	w := newWorld(t, acme)
	w.agentSocket = filepath.Join(t.TempDir(), "agent.sock")
	w.claudeSession = artifactSession

	code := w.run(w.artifactCommands()[0]...)

	if code != 1 || !strings.Contains(w.stderr.String(), w.agentSocket) {
		t.Errorf("exit %d\nstderr: %s\nwant 1 and the socket's path", code, w.stderr)
	}
}

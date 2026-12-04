package command_test

import (
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/solidtrace/cli/capture"
	"github.com/solidtrace/cli/internal/fake"
)

// The SessionStart sweep: each Agent session on the machine whose
// repository is captured gets what it did not send, also after a crash, a
// failed upload or a change to the list.

const (
	crashedID = "0a5b8c1d-2e3f-4a5b-8c6d-7e8f9a0b1c2d"
	newID     = "9e8d7c6b-5a4f-4e3d-8c2b-1a0f9e8d7c6b"
	otherID   = "3c4d5e6f-7a8b-4c9d-8e0f-1a2b3c4d5e6f"
)

// begin writes <id>.jsonl as Claude Code does: its first line has the
// working directory where the Agent session started. The sweep has no
// hook input, so it reads that line.
func (s *agentSession) begin(content string) {
	s.w.t.Helper()
	s.write("", s.started(content))
}

// started is content after the first line that begin writes.
func (s *agentSession) started(content string) string {
	return `{"type":"user","cwd":"` + s.cwd + `"}` + "\n" + content
}

// startSession runs the SessionStart hook of a new Agent session in cwd:
// it starts the sweep.
func (w *world) startSession(cwd string) *agentSession {
	w.t.Helper()
	s := w.sessionWithID(newID, cwd)
	s.hook("SessionStart")
	return s
}

// age makes each file of the Agent session older than the clock by d, as
// files that a crashed Claude Code left.
func (s *agentSession) age(d time.Duration) {
	s.w.t.Helper()
	at := s.w.clock.Now().Add(-d)
	for _, p := range []string{s.file(""), filepath.Join(s.dir, s.id)} {
		_ = filepath.Walk(p, func(path string, _ os.FileInfo, err error) error {
			if err == nil {
				_ = os.Chtimes(path, at, at)
			}
			return nil
		})
	}
}

func (w *world) status(args ...string) string {
	w.t.Helper()
	before := len(w.stdout.String())
	if code := w.run(append([]string{"capture", "status"}, args...)...); code != 0 {
		w.t.Fatalf("capture status: exit %d\nstderr: %s", code, w.stderr)
	}
	return w.stdout.String()[before:]
}

// statusOf is the line of 'capture status --all' for an Agent session.
func (w *world) statusOf(id string) string {
	w.t.Helper()
	for _, line := range strings.Split(w.status("--all"), "\n") {
		if strings.Contains(line, id) {
			return line
		}
	}
	w.t.Fatalf("capture status --all has no line for %s:\n%s", id, w.status("--all"))
	return ""
}

func TestTheSweepUploadsWhatACrashedClaudeCodeLeft(t *testing.T) {
	w := newWorld(t, acme)
	w.signIn()
	repo := w.gitRepo("origin=https://bitbucket.org/acme/shop.git")
	crashed := w.sessionWithID(crashedID, repo)
	crashed.begin("{\"n\":1}\n")
	crashed.stop()
	// Claude Code crashed after these: no hook ran.
	crashed.add("", "{\"n\":2}\n")
	crashed.write("tool-results/t1.txt", "output that no hook saw")
	crashed.age(time.Hour)

	w.startSession(repo)
	if got := crashed.stored(crashed.main()); got != crashed.started("{\"n\":1}\n{\"n\":2}\n") {
		t.Errorf("stored lines after the sweep: %q\nlog: %s", got, w.captureLog())
	}
	if got := crashed.stored(crashed.id + "/tool-results/t1.txt"); got != "output that no hook saw" {
		t.Errorf("stored tool result after the sweep: %q", got)
	}
	if line := w.statusOf(crashedID); !strings.Contains(line, "uploaded") || !strings.Contains(line, "bitbucket.org/acme/shop") {
		t.Errorf("status: %q", line)
	}
}

func TestTheSweepWaitsForAFileThatChangesNow(t *testing.T) {
	w := newWorld(t, acme)
	w.signIn()
	repo := w.gitRepo("origin=https://bitbucket.org/acme/shop.git")
	open := w.sessionWithID(otherID, repo)
	open.begin("{\"n\":1}\n")
	open.write("tool-results/t1.txt", "being written")
	open.age(0)

	w.startSession(repo)
	if got := open.stored(open.id + "/tool-results/t1.txt"); got != "" {
		t.Errorf("the sweep sent a file that changed at once: %q", got)
	}
	if got := open.stored(open.main()); got != open.started("{\"n\":1}\n") {
		t.Errorf("stored lines: %q", got)
	}
}

// A file that was not settled at the first sweep stays pending: the next
// sweep sends it when it settles, also when nothing changed in between.
func TestTheNextSweepSendsAFileThatSettledWithNoChange(t *testing.T) {
	w := newWorld(t, acme)
	w.signIn()
	repo := w.gitRepo("origin=https://bitbucket.org/acme/shop.git")
	open := w.sessionWithID(otherID, repo)
	open.begin("{\"n\":1}\n")
	open.write("tool-results/t1.txt", "being written")
	open.age(0)

	w.startSession(repo)
	if got := open.stored(open.id + "/tool-results/t1.txt"); got != "" {
		t.Fatalf("the first sweep sent a file that changed at once: %q", got)
	}
	w.clock.Add(2 * capture.SettleAfter)
	w.sessionWithID(newID, repo).hook("SessionStart")
	if got := open.stored(open.id + "/tool-results/t1.txt"); got != "being written" {
		t.Errorf("the second sweep did not send the settled file: %q\nlog: %s", got, w.captureLog())
	}
}

func TestTheSweepSendsNoRequestForAnAgentSessionThatDidNotChange(t *testing.T) {
	w := newWorld(t, acme)
	w.signIn()
	repo := w.gitRepo("origin=https://bitbucket.org/acme/shop.git")
	done := w.sessionWithID(crashedID, repo)
	done.begin("{\"n\":1}\n")
	done.hook("SessionEnd")

	w.startSession(repo)
	before := len(w.agent.AllRequests())
	w.sessionWithID(newID, repo).hook("SessionStart")
	for _, r := range w.agent.AllRequests()[before:] {
		if r.SessionID == crashedID {
			t.Errorf("the second sweep sent %s %v for an Agent session that did not change", r.Method, r.Query)
		}
	}
}

func TestTheSweepUploadsARepositoryAddedLaterAndStopsForARemovedOne(t *testing.T) {
	w := newWorld(t, acme)
	w.signIn()
	later := w.gitRepo("origin=https://github.com/acme/later.git")
	s := w.sessionWithID(crashedID, later)
	s.begin("{\"n\":1}\n")
	s.age(time.Hour)

	w.startSession(t.TempDir())
	if s.stored(s.main()) != "" {
		t.Fatalf("uploaded before the repository was in the list")
	}
	if line := w.statusOf(crashedID); !strings.Contains(line, "not captured") {
		t.Errorf("status before: %q", line)
	}

	w.oauth.Lock()
	w.oauth.Organizations["acme"].Repositories = []string{"github.com/acme/later"}
	w.oauth.Unlock()
	w.clock.Add(10 * time.Minute)
	w.startSession(t.TempDir())
	if got := s.stored(s.main()); got != s.started("{\"n\":1}\n") {
		t.Fatalf("not uploaded at the sweep after the repository was added: %q\nlog: %s", got, w.captureLog())
	}
	if line := w.statusOf(crashedID); !strings.Contains(line, "uploaded") {
		t.Errorf("status after: %q", line)
	}

	// An Admin removes it again: the new lines stay on the machine.
	w.oauth.Lock()
	w.oauth.Organizations["acme"].Repositories = []string{"bitbucket.org/acme/shop"}
	w.oauth.Unlock()
	w.clock.Add(10 * time.Minute)
	s.add("", "{\"n\":2}\n")
	s.age(time.Hour)
	before := len(w.agent.AllRequests())
	w.startSession(t.TempDir())
	for _, r := range w.agent.AllRequests()[before:] {
		if r.SessionID == crashedID {
			t.Errorf("the sweep sent %s for a removed repository", r.Method)
		}
	}
	if line := w.statusOf(crashedID); !strings.Contains(line, "not captured") {
		t.Errorf("status after the removal: %q", line)
	}
}

func TestAfterNoNetworkTheNextCallOrSweepSendsWhatIsMissing(t *testing.T) {
	w := newWorld(t, acme)
	w.signIn()
	repo := w.gitRepo("origin=https://bitbucket.org/acme/shop.git")
	s := w.sessionWithID(crashedID, repo)
	s.begin("{\"n\":1}\n")
	s.stop()
	w.agent.Set(func(f *fake.AgentAPI) { f.Down = true })
	s.add("", "{\"n\":2}\n")
	s.stop()
	if line := w.statusOf(crashedID); !strings.Contains(line, "failed") {
		t.Errorf("status with no network: %q", line)
	}

	w.agent.Set(func(f *fake.AgentAPI) { f.Down = false })
	w.startSession(repo)
	if got := s.stored(s.main()); got != s.started("{\"n\":1}\n{\"n\":2}\n") {
		t.Errorf("stored after the sweep: %q\nlog: %s", got, w.captureLog())
	}
	if line := w.statusOf(crashedID); !strings.Contains(line, "uploaded") {
		t.Errorf("status after the sweep: %q", line)
	}
}

func TestAfterAnExpiredSignInTheSweepSendsWhatIsMissing(t *testing.T) {
	w := newWorld(t, acme)
	w.signIn()
	repo := w.gitRepo("origin=https://bitbucket.org/acme/shop.git")
	s := w.sessionWithID(crashedID, repo)
	s.begin("{\"n\":1}\n")
	s.stop()

	// The sign-in ends: the access token expires and its Grant is revoked,
	// so the rotating refresh token is refused.
	w.oauth.RevokeGrants()
	w.oauth.ExpireAccessTokens()
	s.add("", "{\"n\":2}\n")
	s.stop()
	if !strings.Contains(w.captureLog(), "solidtrace login") {
		t.Errorf("the log does not say to sign in again: %s", w.captureLog())
	}
	if got := s.stored(s.main()); got != s.started("{\"n\":1}\n") {
		t.Fatalf("stored with an expired sign-in: %q", got)
	}

	w.signIn()
	s.age(time.Hour)
	w.startSession(repo)
	if got := s.stored(s.main()); got != s.started("{\"n\":1}\n{\"n\":2}\n") {
		t.Errorf("stored after the new sign-in and the sweep: %q\nlog: %s", got, w.captureLog())
	}
}

func TestTheSweepStopsAtAFailureOfEachUploadAndMarksTheRestFailed(t *testing.T) {
	w := newWorld(t, acme)
	w.signIn()
	repo := w.gitRepo("origin=https://bitbucket.org/acme/shop.git")
	a := w.sessionWithID(crashedID, repo)
	a.begin("{\"a\":1}\n")
	b := w.sessionWithID(otherID, repo)
	b.begin("{\"b\":1}\n")
	w.agent.Set(func(f *fake.AgentAPI) { f.UploadsDown = true })

	w.startSession(repo)
	if n := len(w.agent.AllRequests()); n > 2 {
		// The list call is not in Requests: one offsets call and one upload
		// at most, for the first Agent session with new bytes.
		t.Errorf("the sweep went on after a server failure: %d requests", n)
	}
	for _, id := range []string{crashedID, otherID} {
		if line := w.statusOf(id); !strings.Contains(line, "failed") || !strings.Contains(line, "500") {
			t.Errorf("status of %s: %q", id, line)
		}
	}
}

// A refusal of one Agent session (400, 403, 404, 409) does not stop the
// sweep. A failure that the next Agent session would get too (401, 500)
// stops it, and the next Agent session gets that failure with no request.
func TestWhichRefusalsStopTheSweep(t *testing.T) {
	for _, tc := range []struct {
		status int
		stops  bool
	}{
		{http.StatusBadRequest, false},
		{http.StatusForbidden, false},
		{http.StatusNotFound, false},
		{http.StatusConflict, false},
		{http.StatusUnauthorized, true},
		{http.StatusInternalServerError, true},
	} {
		t.Run(strconv.Itoa(tc.status), func(t *testing.T) {
			w := newWorld(t, acme)
			w.signIn()
			repo := w.gitRepo("origin=https://bitbucket.org/acme/shop.git")
			// The sweep reads the files of a project directory in name
			// order: a comes before b.
			a := w.sessionWithID(crashedID, repo)
			a.begin("{\"a\":1}\n")
			b := w.sessionWithID(otherID, repo)
			b.begin("{\"b\":1}\n")
			w.agent.Set(func(f *fake.AgentAPI) { f.Refuse = map[string]int{a.main(): tc.status} })

			w.startSession(repo)
			sentB := false
			for _, r := range w.agent.AllRequests() {
				if r.SessionID == otherID {
					sentB = true
				}
			}
			if !tc.stops {
				if got := b.stored(b.main()); got != b.started("{\"b\":1}\n") {
					t.Errorf("after a %d for another Agent session, stored lines: %q\nlog: %s", tc.status, got, w.captureLog())
				}
				return
			}
			if sentB {
				t.Errorf("the sweep went on after a %d", tc.status)
			}
			// The next Agent session gets the failure of the upload of a.
			if line := w.statusOf(otherID); !strings.Contains(line, "failed") || !strings.Contains(line, a.main()) {
				t.Errorf("status of the next Agent session: %q", line)
			}
		})
	}
}

func TestTheServersMinimumVersionGoesToTheLogAndToCaptureStatus(t *testing.T) {
	w := newWorld(t, acme)
	w.signIn()
	s := w.sessionWithID(crashedID, w.gitRepo("origin=https://bitbucket.org/acme/shop.git"))
	s.begin("{\"n\":1}\n")
	s.stop()
	w.agent.Set(func(f *fake.AgentAPI) { f.MinimumVersion = "0.20.0" })
	s.add("", "{\"n\":2}\n")
	s.stop()
	if !strings.Contains(w.captureLog(), "install 0.20.0 or later") {
		t.Errorf("log: %s", w.captureLog())
	}
	out := w.status()
	if !strings.Contains(out, "install 0.20.0 or later") {
		t.Errorf("capture status does not name the minimum version:\n%s", out)
	}
	if line := w.statusOf(crashedID); !strings.Contains(line, "failed") {
		t.Errorf("status line: %q", line)
	}
}

func TestCaptureStatusShowsTheOrganizationItsListAndWhoCanReadTheUploads(t *testing.T) {
	w := newWorld(t, acme)
	w.signIn()
	captured := w.sessionWithID(crashedID, w.gitRepo("origin=https://bitbucket.org/acme/shop.git"))
	captured.begin("{\"n\":1}\n")
	captured.stop()
	private := w.sessionWithID(otherID, t.TempDir())
	private.begin("{\"n\":1}\n")
	private.stop()
	unchecked := w.sessionWithID("5f6e7d8c-9b0a-4f1e-8d2c-3b4a5f6e7d8c", t.TempDir())
	unchecked.begin("{\"n\":1}\n")

	out := w.status()
	for _, want := range []string{
		"Acme", "bitbucket.org/acme/shop", "bitbucket.org/acme-tools/*",
		"Each member of Acme can read",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("capture status has no %q:\n%s", want, out)
		}
	}
	for id, want := range map[string]string{crashedID: "uploaded", otherID: "not captured",
		unchecked.id: "not checked yet"} {
		if line := w.statusOf(id); !strings.Contains(line, want) {
			t.Errorf("status of %s: %q, want %q", id, line, want)
		}
	}
}

func TestCaptureStatusWithAnEmptyListSaysThatNothingUploads(t *testing.T) {
	w := newWorld(t, fake.Organization{Name: "Acme", Slug: "acme"})
	w.signIn()
	if out := w.status(); !strings.Contains(out, "nothing uploads") {
		t.Errorf("capture status:\n%s", out)
	}
}

func TestCaptureStatusWithNoSignIn(t *testing.T) {
	w := newWorld(t, acme)
	if code := w.run("capture", "status"); code != 1 {
		t.Errorf("exit %d, want 1", code)
	}
	if !strings.Contains(w.stdout.String()+w.stderr.String(), "solidtrace login") {
		t.Errorf("out: %s %s", w.stdout, w.stderr)
	}
}

func TestWithNoListTheSweepMarksTheChangedAgentSessionsOfACapturedRepositoryFailed(t *testing.T) {
	w := newWorld(t, acme)
	w.signIn()
	repo := w.gitRepo("origin=https://bitbucket.org/acme/shop.git")
	crashed := w.sessionWithID(crashedID, repo)
	crashed.begin("{\"n\":1}\n")
	crashed.stop()
	private := w.sessionWithID(otherID, t.TempDir())
	private.begin("{\"n\":1}\n")
	private.stop()
	// Claude Code crashed after these lines.
	crashed.add("", "{\"n\":2}\n")
	private.add("", "{\"n\":2}\n")
	crashed.age(time.Hour)
	private.age(time.Hour)

	// The cached list expires, and the sweep has no network.
	w.clock.Add(10 * time.Minute)
	w.agent.Set(func(f *fake.AgentAPI) { f.Down = true })
	w.startSession(repo)
	if line := w.statusOf(crashedID); !strings.Contains(line, "failed") {
		t.Errorf("status of an Agent session with bytes not sent, after a sweep with no list: %q", line)
	}
	if line := w.statusOf(otherID); !strings.Contains(line, "not captured") {
		t.Errorf("status of an Agent session not in the list: %q", line)
	}
}

func TestTheSweepSendsTheNewLinesOfATranscriptWithNoWorkingDirectory(t *testing.T) {
	w := newWorld(t, acme)
	w.signIn()
	repo := w.gitRepo("origin=https://bitbucket.org/acme/shop.git")
	s := w.sessionWithID(crashedID, repo)
	// No line has a cwd: the hook's cwd matched the repository.
	s.write("", "{\"n\":1}\n")
	s.stop()
	s.add("", "{\"n\":2}\n")
	s.age(time.Hour)

	w.startSession(repo)
	if got := s.stored(s.main()); got != "{\"n\":1}\n{\"n\":2}\n" {
		t.Errorf("stored after the sweep: %q\nlog: %s", got, w.captureLog())
	}
	if line := w.statusOf(crashedID); !strings.Contains(line, "uploaded") {
		t.Errorf("status: %q", line)
	}
}

// holdLock holds a lock of capture as another process does, until the
// returned function is called.
func (w *world) holdLock(name string) func() {
	w.t.Helper()
	dir := filepath.Join(w.dir, "capture")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		w.t.Fatal(err)
	}
	f, err := os.OpenFile(filepath.Join(dir, name+".lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		w.t.Fatal(err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		w.t.Fatal(err)
	}
	released := false
	release := func() {
		if !released {
			released = true
			_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
			f.Close()
		}
	}
	w.t.Cleanup(release)
	return release
}

func TestOnlyOneSweepRunsAtATime(t *testing.T) {
	w := newWorld(t, acme)
	w.signIn()
	repo := w.gitRepo("origin=https://bitbucket.org/acme/shop.git")
	s := w.sessionWithID(crashedID, repo)
	s.begin("{\"n\":1}\n")
	s.age(time.Hour)

	release := w.holdLock("sweep")
	start := time.Now()
	w.startSession(repo)
	if d := time.Since(start); d > 10*time.Second {
		t.Errorf("the sweep waited %s for the other sweep", d)
	}
	if n := len(w.agent.AllRequests()); n != 0 {
		t.Errorf("the second sweep sent %d requests", n)
	}
	if !strings.Contains(w.captureLog(), "another sweep runs") {
		t.Errorf("log: %s", w.captureLog())
	}

	release()
	w.startSession(repo)
	if got := s.stored(s.main()); got != s.started("{\"n\":1}\n") {
		t.Errorf("stored after the next sweep: %q", got)
	}
}

func TestTheSweepSkipsAnAgentSessionThatAHookUploads(t *testing.T) {
	w := newWorld(t, acme)
	w.signIn()
	repo := w.gitRepo("origin=https://bitbucket.org/acme/shop.git")
	busy := w.sessionWithID(crashedID, repo)
	busy.begin("{\"a\":1}\n")
	busy.age(time.Hour)
	other := w.sessionWithID(otherID, repo)
	other.begin("{\"b\":1}\n")
	other.age(time.Hour)

	release := w.holdLock(crashedID)
	start := time.Now()
	w.startSession(repo)
	if d := time.Since(start); d > 10*time.Second {
		t.Errorf("the sweep waited %s for the hook's call", d)
	}
	for _, r := range w.agent.AllRequests() {
		if r.SessionID == crashedID {
			t.Errorf("the sweep sent %s for an Agent session that a hook uploads", r.Method)
		}
	}
	if got := other.stored(other.main()); got != other.started("{\"b\":1}\n") {
		t.Errorf("the other Agent session after the sweep: %q", got)
	}

	release()
	w.startSession(repo)
	if got := busy.stored(busy.main()); got != busy.started("{\"a\":1}\n") {
		t.Errorf("stored at the next sweep: %q\nlog: %s", got, w.captureLog())
	}
}

func TestCaptureStatusWithNoNetworkShowsTheListKeptOnThisMachine(t *testing.T) {
	w := newWorld(t, acme)
	w.signIn()
	s := w.sessionWithID(crashedID, w.gitRepo("origin=https://bitbucket.org/acme/shop.git"))
	s.begin("{\"n\":1}\n")
	s.stop()

	w.agent.Set(func(f *fake.AgentAPI) { f.Down = true })
	out := w.status()
	for _, want := range []string{"could not be read", "The list kept on this machine is from", "bitbucket.org/acme/shop"} {
		if !strings.Contains(out, want) {
			t.Errorf("capture status has no %q:\n%s", want, out)
		}
	}
}

// installPlugin writes Claude Code's record of the SolidTrace plugin, and
// its settings when settings is not "".
func (w *world) installPlugin(settings string) {
	w.t.Helper()
	claude := filepath.Dir(w.projectsDir())
	files := map[string]string{
		"plugins/installed_plugins.json": `{"version":2,"plugins":{"solidtrace@solidtrace":[{"scope":"user","version":"1.2.3"}]}}`,
	}
	if settings != "" {
		files["settings.json"] = settings
	}
	for name, body := range files {
		path := filepath.Join(claude, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			w.t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			w.t.Fatal(err)
		}
	}
}

func TestCaptureStatusChecksEachSetupStep(t *testing.T) {
	w := newWorld(t, acme)
	w.signIn()

	out := w.status()
	for _, want := range []string{"Capture is off", "✓ Sign-in", "✗ Claude Code plugin", "is not installed", "claude plugin"} {
		if !strings.Contains(out, want) {
			t.Errorf("with no plugin, capture status has no %q:\n%s", want, out)
		}
	}

	w.installPlugin(`{"enabledPlugins":{"solidtrace@solidtrace":false}}`)
	if out := w.status(); !strings.Contains(out, "✗ Claude Code plugin") || !strings.Contains(out, "turned off") {
		t.Errorf("with the plugin turned off:\n%s", out)
	}

	w.installPlugin(`{"enabledPlugins":{"solidtrace@solidtrace":true}}`)
	out = w.status()
	for _, want := range []string{"Capture works", "✓ Claude Code plugin", "1.2.3", "✓ Captured repositories", "✓ Uploads"} {
		if !strings.Contains(out, want) {
			t.Errorf("with the plugin on, capture status has no %q:\n%s", want, out)
		}
	}
}

func TestCaptureStatusBeforeTheFirstHookSaysThatCaptureIsReady(t *testing.T) {
	w := newWorld(t, acme)
	w.signIn()
	w.installPlugin("")
	// An Agent session of before the install: no hook ran for it.
	w.sessionWithID(otherID, t.TempDir()).begin("{\"n\":1}\n")

	out := w.status()
	for _, want := range []string{
		"Ready: run /reload-plugins in Claude Code, or start a new session, to start capture.",
		"… Uploads", "after /reload-plugins",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("capture status has no %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "✗") || strings.Contains(out, "problem") {
		t.Errorf("capture status shows a fault before the first hook:\n%s", out)
	}
}

func TestCaptureStatusCountsTheAgentSessionsAndListsEachOnlyWithAll(t *testing.T) {
	w := newWorld(t, acme)
	w.signIn()
	w.installPlugin("")
	captured := w.sessionWithID(crashedID, w.gitRepo("origin=https://bitbucket.org/acme/shop.git"))
	captured.begin("{\"n\":1}\n")
	captured.stop()
	private := w.sessionWithID(otherID, t.TempDir())
	private.begin("{\"n\":1}\n")
	private.stop()
	unchecked := w.sessionWithID("5f6e7d8c-9b0a-4f1e-8d2c-3b4a5f6e7d8c", t.TempDir())
	unchecked.begin("{\"n\":1}\n")

	out := w.status()
	for _, want := range []string{"Agent sessions on this machine", ": 3\n", "1  uploaded", "1  not captured", "0  failed",
		"1  not checked yet", "Uploaded, by repository", "bitbucket.org/acme/shop", "capture status --all"} {
		if !strings.Contains(out, want) {
			t.Errorf("capture status has no %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, crashedID) {
		t.Errorf("capture status lists the full id of an Agent session with no --all:\n%s", out)
	}
	if out := w.status("--all"); !strings.Contains(out, crashedID) || !strings.Contains(out, otherID) || !strings.Contains(out, unchecked.id) {
		t.Errorf("capture status --all does not list each Agent session:\n%s", out)
	}
}

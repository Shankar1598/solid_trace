package command_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/solidtrace/cli/internal/fake"
)

const (
	pngHead  = "\x89PNG\r\n\x1a\n"
	webmHead = "\x1a\x45\xdf\xa3\x42\x82\x84webm"
)

func (w *world) artifact(name, head string, size int) string {
	w.t.Helper()
	path := filepath.Join(w.t.TempDir(), name)
	data := []byte(head + strings.Repeat("x", size-len(head)))
	if err := os.WriteFile(path, data, 0o600); err != nil {
		w.t.Fatal(err)
	}
	return path
}

func (w *world) lines() []string {
	return strings.Split(strings.TrimSpace(w.stdout.String()), "\n")
}

var artifactLine = regexp.MustCompile(`^https://console\.example\.com/acme/artifacts/[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12} ((?:image|video|text)/[a-z0-9]+) ([0-9]+ (?:B|KB)|[0-9]+\.[0-9] MB)$`)

func TestArtifactAddUploadsEachFileToTheSessionOfClaudeCodeAndPrintsItsLink(t *testing.T) {
	w := newWorld(t, acme)
	w.agent.ConsoleURL = "https://console.example.com"
	w.signIn()
	w.stdout = &syncBuffer{}
	w.claudeSession = "0b6f3c1e-8d2a-4c5b-9e7f-1a2b3c4d5e6f"
	shot := w.artifact("shot.png", pngHead, 86000)
	video := w.artifact("flow.webm", webmHead, 3_500_000)
	report := w.artifact("report.md", "# Flow report\n", 2000)
	page := w.artifact("page.html", "<!doctype html><title>Flow report</title>", 5000)

	if code := w.run("artifact", "add", shot, video, report, page, "--caption", "Review records list"); code != 0 {
		t.Fatalf("exit %d\nstderr: %s", code, w.stderr)
	}
	lines := w.lines()
	if len(lines) != 4 {
		t.Fatalf("stdout: %q, want 4 lines", lines)
	}
	for i, want := range [][2]string{{"image/png", "84 KB"}, {"video/webm", "3.3 MB"}, {"text/markdown", "2 KB"}, {"text/html", "5 KB"}} {
		m := artifactLine.FindStringSubmatch(lines[i])
		if m == nil || m[1] != want[0] || m[2] != want[1] {
			t.Errorf("line %d: %q, want the link, %s and %s", i+1, lines[i], want[0], want[1])
		}
	}
	stored := w.agent.StoredArtifacts()
	if len(stored) != 4 {
		t.Fatalf("stored: %d files, want 4", len(stored))
	}
	for _, file := range stored {
		if file.SessionID != w.claudeSession || file.Caption != "Review records list" {
			t.Errorf("stored in %s with the caption %q, want %s and the caption", file.SessionID, file.Caption, w.claudeSession)
		}
	}
	if !strings.Contains(lines[0], stored[0].ID) {
		t.Errorf("line 1 %q does not link to the first file %s", lines[0], stored[0].ID)
	}
}

func TestArtifactAddSendsToTheSessionOfTheFlagBeforeTheOneOfClaudeCode(t *testing.T) {
	w := newWorld(t, acme)
	w.signIn()
	w.claudeSession = "0b6f3c1e-8d2a-4c5b-9e7f-1a2b3c4d5e6f"
	given := "7c1d2e3f-4a5b-4c6d-8e9f-0a1b2c3d4e5f"

	if code := w.run("artifact", "add", "--session", given, w.artifact("shot.png", pngHead, 100)); code != 0 {
		t.Fatalf("exit %d\nstderr: %s", code, w.stderr)
	}
	if stored := w.agent.StoredArtifacts(); len(stored) != 1 || stored[0].SessionID != given {
		t.Fatalf("stored: %+v, want one file in %s", stored, given)
	}
}

func TestArtifactAddWithNoSessionStopsBeforeItUploads(t *testing.T) {
	w := newWorld(t, acme)
	w.signIn()

	if code := w.run("artifact", "add", w.artifact("shot.png", pngHead, 100)); code != 1 {
		t.Fatalf("exit %d, want 1", code)
	}
	if want := "no Agent session: run this from Claude Code, or give --session"; !strings.Contains(w.stderr.String(), want) {
		t.Errorf("stderr: %q, want %q", w.stderr, want)
	}
	if stored := w.agent.StoredArtifacts(); len(stored) != 0 {
		t.Errorf("stored: %d files, want none", len(stored))
	}
}

func TestArtifactAddJoinsALinkWithNoHostToTheConsoleURLOfTheSignIn(t *testing.T) {
	w := newWorld(t, acme)
	w.signIn()
	w.stdout = &syncBuffer{}
	w.claudeSession = "0b6f3c1e-8d2a-4c5b-9e7f-1a2b3c4d5e6f"

	if code := w.run("artifact", "add", w.artifact("shot.png", pngHead, 100)); code != 0 {
		t.Fatalf("exit %d\nstderr: %s", code, w.stderr)
	}
	want := w.oauth.URL() + "/acme/artifacts/" + w.agent.StoredArtifacts()[0].ID + " image/png 100 B"
	if got := strings.TrimSpace(w.stdout.String()); got != want {
		t.Errorf("stdout: %q, want %q", got, want)
	}
}

func TestArtifactAddGoesOnAfterAFileThatFailsAndExits1(t *testing.T) {
	w := newWorld(t, acme)
	w.agent.ConsoleURL = "https://console.example.com"
	w.signIn()
	w.stdout = &syncBuffer{}
	w.claudeSession = "0b6f3c1e-8d2a-4c5b-9e7f-1a2b3c4d5e6f"
	page := w.artifact("page.pdf", "%PDF-1.7\n\xe2\xe3\xcf\xd3", 60)
	missing := filepath.Join(t.TempDir(), "gone.png")
	shot := w.artifact("shot.png", pngHead, 100)

	if code := w.run("artifact", "add", page, missing, shot); code != 1 {
		t.Fatalf("exit %d, want 1\nstderr: %s", code, w.stderr)
	}
	if lines := w.lines(); len(lines) != 1 || !artifactLine.MatchString(lines[0]) {
		t.Errorf("stdout: %q, want one link", lines)
	}
	stderr := w.stderr.String()
	for _, want := range []string{
		page + ": SolidTrace keeps only PNG, JPEG, WebP and GIF images, MP4 and WebM videos, HTML pages in UTF-8 that start with <!doctype html> or <html>, and Markdown text files in UTF-8 as Artifacts",
		missing + ": ",
	} {
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr: %q, want %q", stderr, want)
		}
	}
}

func TestArtifactAddOfAnHTMLOrMarkdownFileOverItsLimitPrintsTheLimitThatTheServerGives(t *testing.T) {
	w := newWorld(t, acme)
	w.signIn()
	w.claudeSession = "0b6f3c1e-8d2a-4c5b-9e7f-1a2b3c4d5e6f"
	report := w.artifact("report.md", "# Report\n", fake.MarkdownLimit+1)
	page := w.artifact("page.html", "<html>", fake.HTMLLimit+1)

	if code := w.run("artifact", "add", report, page); code != 1 {
		t.Fatalf("exit %d, want 1\nstderr: %s", code, w.stderr)
	}
	for _, want := range []string{
		report + ": An Artifact of type Markdown is at most 1 MiB; this one has 1048577 bytes.",
		page + ": An Artifact of type HTML is at most 8 MiB; this one has 8388609 bytes.",
	} {
		if !strings.Contains(w.stderr.String(), want) {
			t.Errorf("stderr: %q, want %q", w.stderr, want)
		}
	}
}

func TestHelpOfArtifactAddNamesEachTypeWithItsLimit(t *testing.T) {
	_, out, _ := cli(t, "help", "artifact")
	help := strings.Join(strings.Fields(out), " ")
	for _, want := range []string{
		"MP4 or WebM video, of at most 32 MiB;",
		"an HTML page in UTF-8, of at most 8 MiB, that starts with <!doctype html> or <html> and holds all of its scripts, styles and pictures;",
		"a Markdown text file in UTF-8, for example a test report, of at most 1 MiB.",
	} {
		if !strings.Contains(help, want) {
			t.Errorf("help artifact does not say %q:\n%s", want, out)
		}
	}
}

func TestArtifactAddRefusesAFileOver32MiBBeforeItUploads(t *testing.T) {
	w := newWorld(t, acme)
	w.signIn()
	w.claudeSession = "0b6f3c1e-8d2a-4c5b-9e7f-1a2b3c4d5e6f"
	big := w.artifact("long.webm", webmHead, fake.BodyLimit+1)

	if code := w.run("artifact", "add", big); code != 1 {
		t.Fatalf("exit %d, want 1", code)
	}
	if want := big + ": an Artifact is at most 32 MiB; this one has 33554433 bytes\n"; !strings.HasSuffix(w.stderr.String(), want) {
		t.Errorf("stderr: %q, want %q", w.stderr, want)
	}
	if stored := w.agent.StoredArtifacts(); len(stored) != 0 {
		t.Errorf("stored: %d files, want none", len(stored))
	}
}

func TestArtifactAddToAnOlderServerSaysToUpgradeIt(t *testing.T) {
	w := newWorld(t, acme)
	w.agent.NoArtifacts = true
	w.signIn()
	w.claudeSession = "0b6f3c1e-8d2a-4c5b-9e7f-1a2b3c4d5e6f"

	if code := w.run("artifact", "add", w.artifact("shot.png", pngHead, 100)); code != 1 {
		t.Fatalf("exit %d, want 1", code)
	}
	if want := "this SolidTrace server is too old for Artifacts: ask the operator to upgrade it"; !strings.Contains(w.stderr.String(), want) {
		t.Errorf("stderr: %q, want %q", w.stderr, want)
	}
}

func TestTheArtifactCommandsOutsideARunOnAServerThatGivesNoVersionSayToUpgradeTheServer(t *testing.T) {
	w := newArtifactWorld(t)
	w.agent.NoArtifacts = true
	w.agent.Version = ""

	for _, args := range w.artifactCommands() {
		tooOld := "this SolidTrace server is too old to change or delete Artifacts: ask the operator to upgrade it"
		if args[1] == "add" {
			tooOld = "this SolidTrace server is too old for Artifacts: ask the operator to upgrade it"
		}
		w.wantPrinted(1, "", "solidtrace artifact "+args[1]+": "+args[2]+": "+tooOld+"\n", args...)
	}
}

func TestArtifactAddToAnotherPersonsSessionSaysThatSolidTraceRefusedIt(t *testing.T) {
	w := newWorld(t, acme, beta)
	session := "0b6f3c1e-8d2a-4c5b-9e7f-1a2b3c4d5e6f"
	w.agent.Sessions = map[string]*fake.Session{session: {Organization: "beta"}}
	w.signIn()
	w.claudeSession = session
	file := w.artifact("shot.png", pngHead, 100)

	if code := w.run("artifact", "add", file); code != 1 {
		t.Fatalf("exit %d, want 1", code)
	}
	want := "solidtrace artifact add: " + file + ": Agent session " + session + " was uploaded by another person.\n"
	if got := w.stderr.String(); got != want {
		t.Errorf("stderr: %q, want %q", got, want)
	}
}

func TestArtifactAddOfTheSameFileAgainGivesTheSameLink(t *testing.T) {
	w := newWorld(t, acme)
	w.signIn()
	w.stdout = &syncBuffer{}
	w.claudeSession = "0b6f3c1e-8d2a-4c5b-9e7f-1a2b3c4d5e6f"
	shot := w.artifact("shot.png", pngHead, 100)

	for range 2 {
		if code := w.run("artifact", "add", shot); code != 0 {
			t.Fatalf("exit %d\nstderr: %s", code, w.stderr)
		}
	}
	if lines := w.lines(); len(lines) != 2 || lines[0] != lines[1] {
		t.Errorf("stdout: %q, want the same line twice", lines)
	}
	if stored := w.agent.StoredArtifacts(); len(stored) != 1 {
		t.Errorf("stored: %d files, want 1", len(stored))
	}
}

func TestAnArtifactUploadIsNotStoppedByTheTimeoutOfTheSmallCalls(t *testing.T) {
	w := newWorld(t, acme)
	w.signIn()
	w.claudeSession = "0b6f3c1e-8d2a-4c5b-9e7f-1a2b3c4d5e6f"
	w.httpTimeout = 200 * time.Millisecond
	w.agent.Set(func(f *fake.AgentAPI) { f.UploadDelay = 400 * time.Millisecond })

	if code := w.run("artifact", "add", w.artifact("shot.png", pngHead, 100)); code != 0 {
		t.Fatalf("exit %d\nstderr: %s", code, w.stderr)
	}
	if stored := w.agent.StoredArtifacts(); len(stored) != 1 {
		t.Errorf("stored: %d files, want 1", len(stored))
	}
}

func TestArtifactAddToASessionIDThatIsNotAUUIDGivesTheServersMessage(t *testing.T) {
	w := newWorld(t, acme)
	w.signIn()
	file := w.artifact("shot.png", pngHead, 100)

	if code := w.run("artifact", "add", "--session", "my-session", file); code != 1 {
		t.Fatalf("exit %d, want 1", code)
	}
	want := "solidtrace artifact add: " + file + `: "my-session" is not an Agent session id: send the UUID that the harness gives it.` + "\n"
	if got := w.stderr.String(); got != want {
		t.Errorf("stderr: %q, want %q", got, want)
	}
}

func TestArtifactAddGivesTheServersMessageWhenTheServerRefusesTheSize(t *testing.T) {
	w := newWorld(t, acme)
	w.agent.Set(func(f *fake.AgentAPI) { f.ArtifactLimit = 1 << 20 })
	w.signIn()
	w.claudeSession = "0b6f3c1e-8d2a-4c5b-9e7f-1a2b3c4d5e6f"
	file := w.artifact("long.webm", webmHead, 1<<20+1)

	if code := w.run("artifact", "add", file); code != 1 {
		t.Fatalf("exit %d, want 1", code)
	}
	want := "solidtrace artifact add: " + file + ": An Artifact is at most 1 MiB; this one has 1048577 bytes.\n"
	if got := w.stderr.String(); got != want {
		t.Errorf("stderr: %q, want %q", got, want)
	}
}

const artifactHelpHint = "help[1]:\n  Run `solidtrace artifact --help`\n"

func TestArtifactWithNoAddOrNoFileExits2BeforeItUploads(t *testing.T) {
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"artifact"}, "solidtrace artifact: give add FILE... [--caption TEXT] [--session ID], update ID|LINK [FILE] [--caption TEXT], or delete ID|LINK...\n"},
		{[]string{"artifact", "list"}, "solidtrace artifact: give add FILE... [--caption TEXT] [--session ID], update ID|LINK [FILE] [--caption TEXT], or delete ID|LINK...\n"},
		{[]string{"artifact", "add"}, "solidtrace artifact add: give one FILE or more\n"},
		{[]string{"artifact", "add", "--caption", "A page"}, "solidtrace artifact add: give one FILE or more\n"},
	} {
		t.Run(strings.Join(c.args, " "), func(t *testing.T) {
			w := newWorld(t, acme)
			w.signIn()
			w.claudeSession = "0b6f3c1e-8d2a-4c5b-9e7f-1a2b3c4d5e6f"

			if code := w.run(c.args...); code != 2 {
				t.Fatalf("exit %d, want 2", code)
			}
			if got := w.stderr.String(); got != c.want+artifactHelpHint {
				t.Errorf("stderr: %q, want %q", got, c.want)
			}
			if stored := w.agent.StoredArtifacts(); len(stored) != 0 {
				t.Errorf("stored: %d files, want none", len(stored))
			}
		})
	}
}

func TestArtifactAddOfADirectorySaysThatItIsNotAFileAndGoesOn(t *testing.T) {
	w := newWorld(t, acme)
	w.signIn()
	w.stdout = &syncBuffer{}
	w.claudeSession = "0b6f3c1e-8d2a-4c5b-9e7f-1a2b3c4d5e6f"
	dir := t.TempDir()

	if code := w.run("artifact", "add", dir, w.artifact("shot.png", pngHead, 100)); code != 1 {
		t.Fatalf("exit %d, want 1", code)
	}
	if want := "solidtrace artifact add: " + dir + ": not a file\n"; w.stderr.String() != want {
		t.Errorf("stderr: %q, want %q", w.stderr, want)
	}
	if stored := w.agent.StoredArtifacts(); len(stored) != 1 {
		t.Errorf("stored: %d files, want 1", len(stored))
	}
}

func TestArtifactAddWithACaptionOver200CharactersExits2BeforeItUploads(t *testing.T) {
	w := newWorld(t, acme)
	w.signIn()
	w.claudeSession = "0b6f3c1e-8d2a-4c5b-9e7f-1a2b3c4d5e6f"
	shot := w.artifact("shot.png", pngHead, 100)

	if code := w.run("artifact", "add", shot, "--caption", strings.Repeat("é", 201)); code != 2 {
		t.Fatalf("exit %d, want 2", code)
	}
	if want := "solidtrace artifact add: a caption is at most 200 characters, in UTF-8; this one has 201\n" + artifactHelpHint; w.stderr.String() != want {
		t.Errorf("stderr: %q, want %q", w.stderr, want)
	}
	if stored := w.agent.StoredArtifacts(); len(stored) != 0 {
		t.Errorf("stored: %d files, want none", len(stored))
	}

	if code := w.run("artifact", "add", shot, "--caption", strings.Repeat("é", 200)); code != 0 {
		t.Fatalf("a caption of 200 characters: exit %d\nstderr: %s", code, w.stderr)
	}
}

func TestArtifactAddPrintsASizeUnder1MBInKBAndASizeThatRoundsTo1024KBInMB(t *testing.T) {
	w := newWorld(t, acme)
	w.signIn()
	w.stdout = &syncBuffer{}
	w.claudeSession = "0b6f3c1e-8d2a-4c5b-9e7f-1a2b3c4d5e6f"
	under := w.artifact("under.png", pngHead, 1<<20-513)
	rounds := w.artifact("rounds.png", pngHead, 1<<20-512)

	if code := w.run("artifact", "add", under, rounds); code != 0 {
		t.Fatalf("exit %d\nstderr: %s", code, w.stderr)
	}
	lines := w.lines()
	for i, want := range []string{" image/png 1023 KB", " image/png 1.0 MB"} {
		if i >= len(lines) || !strings.HasSuffix(lines[i], want) {
			t.Errorf("stdout: %q, want line %d to end with %q", lines, i+1, want)
		}
	}
}

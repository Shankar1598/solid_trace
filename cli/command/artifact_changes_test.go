package command_test

import (
	"strings"
	"testing"
)

func (w *world) addedArtifact(file string) string {
	w.t.Helper()
	w.stdout = &syncBuffer{}
	if code := w.run("artifact", "add", file); code != 0 {
		w.t.Fatalf("artifact add: exit %d\nstderr: %s", code, w.stderr)
	}
	link, _, _ := strings.Cut(strings.TrimSpace(w.stdout.String()), " ")
	w.stdout = &syncBuffer{}
	w.stderr = &syncBuffer{}
	return link
}

func newArtifactWorld(t *testing.T) *world {
	w := newWorld(t, acme)
	w.agent.ConsoleURL = "https://console.example.com"
	w.signIn()
	w.claudeSession = "0b6f3c1e-8d2a-4c5b-9e7f-1a2b3c4d5e6f"
	return w
}

func TestArtifactUpdateReplacesTheFileAndTheCaptionOfTheLinkThatAddPrintedAndKeepsTheLink(t *testing.T) {
	w := newArtifactWorld(t)
	link := w.addedArtifact(w.artifact("shot.png", pngHead, 100))
	report := w.artifact("report.md", "# Flow report\n", 2000)

	if code := w.run("artifact", "update", link, report, "--caption", "Flow report"); code != 0 {
		t.Fatalf("exit %d\nstderr: %s", code, w.stderr)
	}
	if got, want := strings.TrimSpace(w.stdout.String()), link+" text/markdown 2 KB"; got != want {
		t.Errorf("stdout: %q, want %q", got, want)
	}
	stored := w.agent.StoredArtifacts()
	if len(stored) != 1 || stored[0].Caption != "Flow report" || stored[0].ContentType != "text/markdown" {
		t.Errorf("stored: %+v, want one Markdown file with the caption Flow report", stored)
	}
}

func TestArtifactUpdateOfTheCaptionOnlyTakesTheIdAndAnEmptyCaptionRemovesIt(t *testing.T) {
	w := newArtifactWorld(t)
	w.addedArtifact(w.artifact("shot.png", pngHead, 100))
	id := w.agent.StoredArtifacts()[0].ID

	if code := w.run("artifact", "update", strings.ToUpper(id), "--caption", "The cart page"); code != 0 {
		t.Fatalf("exit %d\nstderr: %s", code, w.stderr)
	}
	if got := w.agent.StoredArtifacts()[0]; got.Caption != "The cart page" || got.ContentType != "image/png" {
		t.Errorf("stored: %+v, want the PNG with the caption The cart page", got)
	}
	if code := w.run("artifact", "update", id, "--caption", ""); code != 0 {
		t.Fatalf("exit %d\nstderr: %s", code, w.stderr)
	}
	if got := w.agent.StoredArtifacts()[0].Caption; got != "" {
		t.Errorf("caption: %q, want none", got)
	}
}

func TestArtifactUpdateAndDeleteGiveTheServersRefusal(t *testing.T) {
	w := newArtifactWorld(t)
	first := w.artifact("first.png", pngHead, 100)
	w.addedArtifact(first)
	link := w.addedArtifact(w.artifact("second.png", pngHead, 101))
	locked := w.addedArtifact(w.artifact("third.png", pngHead, 102))
	w.agent.LockArtifact(locked[strings.LastIndex(locked, "/")+1:])
	unknown := "https://console.example.com/acme/artifacts/5f0c1d2e-3a4b-4c5d-8e6f-7a8b9c0d1e2f"

	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"update", link, first}, "Another Artifact of this Agent session has the same file."},
		{[]string{"update", locked, "--caption", "Mine"}, "Only the person who uploaded Artifact"},
		{[]string{"delete", locked}, "Only the person who uploaded Artifact"},
		{[]string{"update", unknown, "--caption", "Mine"}, "No Artifact 5f0c1d2e-3a4b-4c5d-8e6f-7a8b9c0d1e2f in Acme."},
		{[]string{"delete", unknown}, "No Artifact 5f0c1d2e-3a4b-4c5d-8e6f-7a8b9c0d1e2f in Acme."},
	} {
		w.stderr = &syncBuffer{}
		if code := w.run(append([]string{"artifact"}, c.args...)...); code != 1 {
			t.Errorf("%v: exit %d, want 1", c.args, code)
		}
		if want := "solidtrace artifact " + c.args[0] + ": " + c.args[1] + ": " + c.want; !strings.HasPrefix(w.stderr.String(), want) {
			t.Errorf("%v: stderr %q, want %q", c.args, w.stderr, want)
		}
	}
}

func TestArtifactUpdateAndAddOfAnEmptyFileExit1BeforeTheyCallTheServer(t *testing.T) {
	w := newArtifactWorld(t)
	empty := w.artifact("empty.md", "", 0)
	w.agent.Down = true

	for _, args := range [][]string{
		{"update", "5f0c1d2e-3a4b-4c5d-8e6f-7a8b9c0d1e2f", empty, "--caption", "Flow report"},
		{"add", empty},
	} {
		w.stderr = &syncBuffer{}
		if code := w.run(append([]string{"artifact"}, args...)...); code != 1 {
			t.Errorf("%v: exit %d, want 1", args, code)
		}
		if got, want := w.stderr.String(), "solidtrace artifact "+args[0]+": "+empty+": the file is empty\n"; got != want {
			t.Errorf("%v: stderr %q, want %q", args, got, want)
		}
	}
}

func TestArtifactDeleteDeletesEachLinkPrintsItAndAnUpdateAfterIsRefusedWith410(t *testing.T) {
	w := newArtifactWorld(t)
	shot := w.addedArtifact(w.artifact("shot.png", pngHead, 100))
	report := w.addedArtifact(w.artifact("report.md", "# Report\n", 200))
	unknown := "5f0c1d2e-3a4b-4c5d-8e6f-7a8b9c0d1e2f"

	if code := w.run("artifact", "delete", shot, unknown, report); code != 1 {
		t.Fatalf("exit %d, want 1 for the unknown id\nstderr: %s", code, w.stderr)
	}
	if got, want := w.lines(), []string{shot + " deleted", report + " deleted"}; strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("stdout: %q, want %q", got, want)
	}
	for _, file := range w.agent.StoredArtifacts() {
		if !file.Deleted {
			t.Errorf("%s is not deleted", file.ID)
		}
	}
	w.stderr = &syncBuffer{}
	if code := w.run("artifact", "update", shot, "--caption", "Again"); code != 1 {
		t.Fatalf("exit %d, want 1", code)
	}
	if want := "solidtrace artifact update: " + shot + ": This Artifact is deleted, so it cannot change.\n"; w.stderr.String() != want {
		t.Errorf("stderr: %q, want %q", w.stderr, want)
	}
}

func TestArtifactUpdateAndDeleteOnAnOlderServerSayToUpgradeIt(t *testing.T) {
	w := newArtifactWorld(t)
	w.agent.NoArtifacts = true
	id := "5f0c1d2e-3a4b-4c5d-8e6f-7a8b9c0d1e2f"

	for _, args := range [][]string{{"artifact", "update", id, "--caption", "A"}, {"artifact", "delete", id}} {
		w.stderr = &syncBuffer{}
		if code := w.run(args...); code != 1 {
			t.Fatalf("%v: exit %d, want 1", args, code)
		}
		if want := "this SolidTrace server is too old to change or delete Artifacts: ask the operator to upgrade it"; !strings.Contains(w.stderr.String(), want) {
			t.Errorf("%v: stderr %q, want %q", args, w.stderr, want)
		}
	}
}

func TestArtifactUpdateAndDeleteExit2BeforeTheyCallTheServerThatIsDown(t *testing.T) {
	id := "5f0c1d2e-3a4b-4c5d-8e6f-7a8b9c0d1e2f"
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"update"}, "solidtrace artifact update: give ID|LINK and a FILE, --caption TEXT, or both\n"},
		{[]string{"update", id}, "solidtrace artifact update: give ID|LINK and a FILE, --caption TEXT, or both\n"},
		{[]string{"update", "my-artifact", "--caption", "A"}, `solidtrace artifact update: "my-artifact" is not an Artifact id or the link that artifact add prints` + "\n"},
		{[]string{"update", "https://console.example.com/acme/agent_sessions/" + id, "--caption", "A"}, `solidtrace artifact update: "https://console.example.com/acme/agent_sessions/` + id + `" is not an Artifact id or the link that artifact add prints` + "\n"},
		{[]string{"update", id, "--caption", strings.Repeat("é", 201)}, "solidtrace artifact update: a caption is at most 200 characters, in UTF-8; this one has 201\n"},
		{[]string{"delete"}, "solidtrace artifact delete: give one ID|LINK or more\n"},
		{[]string{"delete", id, "not-an-id"}, `solidtrace artifact delete: "not-an-id" is not an Artifact id or the link that artifact add prints` + "\n"},
	} {
		t.Run(strings.Join(c.args, " "), func(t *testing.T) {
			w := newArtifactWorld(t)
			w.agent.Down = true

			if code := w.run(append([]string{"artifact"}, c.args...)...); code != 2 {
				t.Fatalf("exit %d, want 2", code)
			}
			if got := w.stderr.String(); got != c.want+artifactHelpHint {
				t.Errorf("stderr: %q, want %q", got, c.want)
			}
		})
	}
}

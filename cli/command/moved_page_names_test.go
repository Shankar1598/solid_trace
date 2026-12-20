package command_test

import (
	"context"
	"strings"
	"testing"
)

const getStarted = "Settings → Get started"

func TestTheVersionWarningSendsToGetStartedNotToTheCaptureSetupPage(t *testing.T) {
	w := newWorld(t, acme)
	w.signIn()
	w.instanceAt("v0.20.0")

	if _, err := w.api().CapturedRepositories(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(w.stderr.String(), "Warning: this solidtrace is v0.19.0") {
		t.Fatalf("no version warning: %s", w.stderr)
	}
	assertNamesGetStarted(t, w.stderr.String())
}

func TestLoginToAConsoleWithNoIngestURLSendsToGetStartedNotToTheCaptureSetupPage(t *testing.T) {
	w := newWorld(t, acme)
	w.oauth.IngestURL = ""

	if code := w.login(); code != 2 {
		t.Fatalf("exit %d, want 2\nstderr: %s", code, w.stderr)
	}
	assertNamesGetStarted(t, w.stderr.String())
}

func assertNamesGetStarted(t *testing.T, text string) {
	t.Helper()
	if !strings.Contains(text, getStarted) {
		t.Errorf("does not name %q: %s", getStarted, text)
	}
	if strings.Contains(text, "capture setup page") {
		t.Errorf("names the capture setup page: %s", text)
	}
}

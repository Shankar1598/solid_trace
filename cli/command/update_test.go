package command_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/solidtrace/cli/internal/fake"
)

func TestUpdateInstallsTheReleaseOfTheInstanceAlsoWithAutoUpdateOff(t *testing.T) {
	w := newWorld(t, acme)
	w.signIn()
	w.instanceAt("v0.20.0")

	if code := w.run("update"); code != 0 {
		t.Fatalf("update: exit %d\nstderr: %s", code, w.stderr)
	}
	if !slices.Equal(w.updates, []string{"v0.20.0"}) {
		t.Fatalf("updates: %v, want [v0.20.0]", w.updates)
	}
	for _, want := range []string{
		"This solidtrace is v0.19.0, and the instance is v0.20.0: installing v0.20.0",
		"setup: installing v0.20.0",
		"Installed v0.20.0. The new plugin loads in the next Claude Code session, or after /reload-plugins.",
	} {
		if !strings.Contains(w.stdout.String(), want) {
			t.Errorf("stdout does not have %q:\n%s", want, w.stdout)
		}
	}
}

func TestUpdateAtTheSameReleaseInstallsItAgainForThePlugin(t *testing.T) {
	w := newWorld(t, acme)
	w.signIn()
	w.instanceAt("v0.19.0")

	if code := w.run("update"); code != 0 {
		t.Fatalf("update: exit %d\nstderr: %s", code, w.stderr)
	}
	if !slices.Equal(w.updates, []string{"v0.19.0"}) {
		t.Fatalf("updates: %v, want [v0.19.0]", w.updates)
	}
}

func TestUpdateInstallsAlsoWhenTheInstanceRefusesThisOldSolidtrace(t *testing.T) {
	w := newWorld(t, acme)
	w.signIn()
	w.agent.Set(func(a *fake.AgentAPI) { a.Version, a.MinimumVersion = "v0.20.0", "v0.20.0" })

	if code := w.run("update"); code != 0 {
		t.Fatalf("update: exit %d\nstderr: %s", code, w.stderr)
	}
	if !slices.Equal(w.updates, []string{"v0.20.0"}) {
		t.Fatalf("updates: %v, want [v0.20.0]", w.updates)
	}
}

func TestUpdateInstallsNothing(t *testing.T) {
	for _, c := range []struct {
		name     string
		cli      string
		instance string
		want     string
	}{
		{"to a build from a checkout", "dev", "v0.20.0", "this solidtrace is not a release build"},
		{"from an older instance", "v0.19.0", "v0.18.4", "the instance's release is older than this solidtrace"},
		{"from an instance that is a build from a checkout", "v0.19.0", "dev", "the instance did not send a release tag"},
		{"from a version with shell text", "v0.19.0", "v0.20.0; touch /tmp/x", "the instance did not send a release tag"},
		{"from an instance that sends no version", "v0.19.0", "", "the version of the instance is not known"},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newWorld(t, acme)
			w.signIn()
			w.version = c.cli
			w.instanceAt(c.instance)
			if code := w.run("update"); code != 1 {
				t.Fatalf("update: exit %d, want 1\nstdout: %s\nstderr: %s", code, w.stdout, w.stderr)
			}
			if len(w.updates) != 0 {
				t.Fatalf("updates: %v, want none", w.updates)
			}
			if !strings.Contains(w.stderr.String(), c.want) {
				t.Errorf("stderr does not have %q:\n%s", c.want, w.stderr)
			}
		})
	}
}

func TestAFailedUpdateExitsWithItsError(t *testing.T) {
	w := newWorld(t, acme)
	w.signIn()
	w.instanceAt("v0.20.0")
	w.updateErr = errors.New("exit status 1")

	if code := w.run("update"); code != 1 {
		t.Fatalf("update: exit %d, want 1", code)
	}
	if want := "solidtrace update: installing v0.20.0 failed: exit status 1"; !strings.Contains(w.stderr.String(), want) {
		t.Errorf("stderr does not have %q:\n%s", want, w.stderr)
	}
}

func TestUpdateWithNoSignInAsksForOne(t *testing.T) {
	w := newWorld(t, acme)

	if code := w.run("update"); code != 1 {
		t.Fatalf("update: exit %d, want 1", code)
	}
	if len(w.updates) != 0 {
		t.Fatalf("updates: %v, want none", w.updates)
	}
	if !strings.Contains(w.stderr.String(), "solidtrace login") {
		t.Errorf("stderr does not name solidtrace login:\n%s", w.stderr)
	}
}

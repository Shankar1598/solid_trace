package command_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/solidtrace/cli/autoupdate"
	"github.com/solidtrace/cli/internal/fake"
)

// Auto-update: after its upload, the background capture installs the
// instance's release when the person turned auto-update on and the
// instance is newer.

// autoUpdate runs `solidtrace auto-update` with arg, and checks exit 0.
func (w *world) autoUpdate(arg string) string {
	w.t.Helper()
	before := len(w.stdout.String())
	if code := w.run("auto-update", arg); code != 0 {
		w.t.Fatalf("auto-update %s: exit %d\nstderr: %s", arg, code, w.stderr)
	}
	return w.stdout.String()[before:]
}

// instanceAt makes the instance send version in each answer.
func (w *world) instanceAt(version string) {
	w.agent.Set(func(a *fake.AgentAPI) { a.Version = version })
}

func TestAutoUpdateInstallsTheNewerReleaseOfTheInstanceAtMostOnceAnHour(t *testing.T) {
	w := newWorld(t, acme)
	s := w.capturedSession()
	w.autoUpdate("on")
	w.instanceAt("v0.20.0")

	s.write("", "{\"n\":1}\n")
	s.stop()
	if got := s.stored(s.main()); got != "{\"n\":1}\n" {
		t.Fatalf("stored: %q\nlog: %s", got, w.captureLog())
	}
	if !slices.Equal(w.updates, []string{"v0.20.0"}) {
		t.Fatalf("updates: %v, want [v0.20.0]\nlog: %s", w.updates, w.captureLog())
	}
	for _, want := range []string{
		"auto-update: this solidtrace is v0.19.0, and the instance is v0.20.0: installing v0.20.0",
		"setup: installing v0.20.0",
		"auto-update: installed v0.20.0.",
	} {
		if !strings.Contains(w.captureLog(), want) {
			t.Errorf("the log does not have %q:\n%s", want, w.captureLog())
		}
	}

	w.clock.Add(59 * time.Minute)
	s.add("", "{\"n\":2}\n")
	s.stop()
	if len(w.updates) != 1 {
		t.Fatalf("a second try in the same hour: %v", w.updates)
	}

	w.clock.Add(time.Minute)
	s.add("", "{\"n\":3}\n")
	s.stop()
	if len(w.updates) != 2 {
		t.Fatalf("no try 1 hour after the last: %v", w.updates)
	}
}

func TestAutoUpdateInstallsNothing(t *testing.T) {
	for _, c := range []struct {
		name     string
		on       bool
		cli      string
		instance string
	}{
		{"when it is off", false, "v0.19.0", "v0.20.0"},
		{"to a build from a checkout", true, "dev", "v0.20.0"},
		{"from an instance that is a build from a checkout", true, "v0.19.0", "dev"},
		{"from an instance of the same release", true, "v0.19.0", "v0.19.0"},
		{"from an older instance", true, "v0.19.0", "v0.18.4"},
		{"from a version that is not a release tag", true, "v0.19.0", "v0.20.0-rc.1"},
		{"from a version with shell text", true, "v0.19.0", "v0.20.0; touch /tmp/x"},
		{"from an instance that sends no version", true, "v0.19.0", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newWorld(t, acme)
			s := w.capturedSession()
			w.version = c.cli
			if c.on {
				w.autoUpdate("on")
			}
			w.instanceAt(c.instance)
			s.write("", "{\"n\":1}\n")
			s.stop()
			if got := s.stored(s.main()); got != "{\"n\":1}\n" {
				t.Fatalf("stored: %q\nlog: %s", got, w.captureLog())
			}
			if len(w.updates) != 0 {
				t.Fatalf("updates: %v, want none", w.updates)
			}
			if strings.Contains(w.captureLog(), "auto-update") {
				t.Errorf("the log has auto-update lines:\n%s", w.captureLog())
			}
		})
	}
}

func TestAFailedAutoUpdateGoesToTheLogAndWaitsAnHour(t *testing.T) {
	w := newWorld(t, acme)
	s := w.capturedSession()
	w.autoUpdate("on")
	w.instanceAt("v0.20.0")
	w.updateErr = errors.New("exit status 1")

	s.write("", "{\"n\":1}\n")
	s.stop()
	if got := s.stored(s.main()); got != "{\"n\":1}\n" {
		t.Fatalf("stored: %q", got)
	}
	if want := "auto-update to v0.20.0 failed: exit status 1"; !strings.Contains(w.captureLog(), want) {
		t.Errorf("the log does not have %q:\n%s", want, w.captureLog())
	}
	s.add("", "{\"n\":2}\n")
	s.stop()
	if len(w.updates) != 1 {
		t.Fatalf("updates after a failed try: %v, want 1 try", w.updates)
	}
}

func TestAutoUpdateRunsAlsoWhenTheInstanceRefusesThisOldSolidtrace(t *testing.T) {
	w := newWorld(t, acme)
	s := w.capturedSession()
	w.autoUpdate("on")
	w.agent.Set(func(a *fake.AgentAPI) { a.Version, a.MinimumVersion = "v0.20.0", "v0.20.0" })

	s.write("", "{\"n\":1}\n")
	s.stop()
	if got := s.stored(s.main()); got != "" {
		t.Fatalf("stored by a refused solidtrace: %q", got)
	}
	if !slices.Equal(w.updates, []string{"v0.20.0"}) {
		t.Fatalf("updates: %v, want [v0.20.0]\nlog: %s", w.updates, w.captureLog())
	}
}

func TestAutoUpdateRunsAfterTheSessionStartSweep(t *testing.T) {
	w := newWorld(t, acme)
	w.signIn()
	w.autoUpdate("on")
	w.instanceAt("v0.20.0")
	w.startSession(w.gitRepo("origin=https://bitbucket.org/acme/shop.git"))
	if !slices.Equal(w.updates, []string{"v0.20.0"}) {
		t.Fatalf("updates: %v, want [v0.20.0]\nlog: %s", w.updates, w.captureLog())
	}
}

func TestAutoUpdateInstallsNothingWhenItCannotWriteTheTry(t *testing.T) {
	// Without the time of the try, a failed install tries again at each
	// capture.
	if os.Geteuid() == 0 {
		t.Skip("root writes into a read-only folder")
	}
	w := newWorld(t, acme)
	s := w.capturedSession()
	w.autoUpdate("on")
	s.write("", "{\"n\":1}\n")
	s.stop()
	// The log file is there before its folder becomes read-only.
	if f, err := os.OpenFile(filepath.Join(w.dir, "capture.log"), os.O_CREATE|os.O_WRONLY, 0o600); err != nil {
		t.Fatal(err)
	} else {
		f.Close()
	}
	if err := os.Chmod(w.dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(w.dir, 0o700) })

	w.instanceAt("v0.20.0")
	s.add("", "{\"n\":2}\n")
	s.stop()
	if len(w.updates) != 0 {
		t.Fatalf("updates with no written try: %v", w.updates)
	}
	if log := w.captureLog(); !strings.Contains(log, "auto-update: ") || !strings.Contains(log, "permission denied") {
		t.Errorf("the log does not say that the try could not be written:\n%s", log)
	}
}

func TestAnAutoUpdateSettingThatCannotBeRead(t *testing.T) {
	w := newWorld(t, acme)
	s := w.capturedSession()
	w.instanceAt("v0.20.0")
	file := filepath.Join(w.dir, "auto-update.json")
	if err := os.WriteFile(file, []byte(`{"enabled":tr`), 0o600); err != nil {
		t.Fatal(err)
	}

	s.write("", "{\"n\":1}\n")
	s.stop()
	if got := s.stored(s.main()); got != "{\"n\":1}\n" {
		t.Fatalf("stored: %q\nlog: %s", got, w.captureLog())
	}
	if len(w.updates) != 0 {
		t.Fatalf("updates with a setting that cannot be read: %v", w.updates)
	}
	if want := "auto-update: " + file + ": "; !strings.Contains(w.captureLog(), want) {
		t.Errorf("the log does not have %q:\n%s", want, w.captureLog())
	}

	if out := w.status(); !strings.Contains(out, "Auto-update: the setting could not be read: "+file) {
		t.Errorf("status:\n%s", out)
	}
	if out := w.autoUpdate("off"); out != "Auto-update is off.\n" {
		t.Errorf("auto-update off: %q", out)
	}
	if st, err := autoupdate.Read(w.dir); err != nil || st.Enabled {
		t.Errorf("the setting after off: %+v, %v", st, err)
	}
	if out := w.status(); !strings.Contains(out, "Auto-update: off.") {
		t.Errorf("status after off:\n%s", out)
	}
}

func TestAutoUpdateSkipsWhileAnotherCaptureHoldsItsLock(t *testing.T) {
	w := newWorld(t, acme)
	s := w.capturedSession()
	w.autoUpdate("on")
	w.instanceAt("v0.20.0")

	f, err := os.OpenFile(filepath.Join(w.dir, "auto-update.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	s.write("", "{\"n\":1}\n")
	s.stop()
	if got := s.stored(s.main()); got != "{\"n\":1}\n" {
		t.Fatalf("stored: %q", got)
	}
	if len(w.updates) != 0 {
		t.Fatalf("updates while another capture holds the lock: %v", w.updates)
	}
}

func TestAutoUpdateOnAndOffAndCaptureStatus(t *testing.T) {
	w := newWorld(t, acme)
	s := w.capturedSession()
	w.instanceAt("v0.20.0")

	if out := w.status(); !strings.Contains(out, "Auto-update: off. To turn it on: solidtrace auto-update on") {
		t.Errorf("status before on:\n%s", out)
	}
	if out := w.autoUpdate("on"); !strings.HasPrefix(out, "Auto-update is on.") {
		t.Errorf("auto-update on: %q", out)
	}
	if out := w.status(); !strings.Contains(out, "Auto-update: on. The next capture installs v0.20.0, the release of the instance.") {
		t.Errorf("status after on:\n%s", out)
	}
	// status warns on stderr that the instance is newer; the hook must not.
	w.stderr = &syncBuffer{}

	s.write("", "{\"n\":1}\n")
	s.stop()
	w.clock.Add(3 * time.Minute)
	want := "Auto-update: on. No update now: the last try was less than 1 hour ago (this solidtrace is v0.19.0, the instance is v0.20.0). The last try was 3 minutes ago."
	if out := w.status(); !strings.Contains(out, want) {
		t.Errorf("status after a try, want %q:\n%s", want, out)
	}
	w.stderr = &syncBuffer{}

	if out := w.autoUpdate("off"); out != "Auto-update is off.\n" {
		t.Errorf("auto-update off: %q", out)
	}
	s.add("", "{\"n\":2}\n")
	w.clock.Add(2 * time.Hour)
	s.stop()
	if len(w.updates) != 1 {
		t.Errorf("updates after off: %v", w.updates)
	}
	if out := w.status(); !strings.Contains(out, "Auto-update: off.") {
		t.Errorf("status after off:\n%s", out)
	}
}

func TestCaptureStatusShowsAutoUpdateAlsoWhenNotSignedIn(t *testing.T) {
	w := newWorld(t, acme)
	w.autoUpdate("on")
	if code := w.run("capture", "status"); code != 1 {
		t.Fatalf("capture status: exit %d, want 1\n%s", code, w.stdout)
	}
	want := "Auto-update: on. No update now: the version of the instance is not known (this solidtrace is v0.19.0, the instance is -)."
	if out := w.stdout.String(); !strings.Contains(out, "✗ Sign-in") || !strings.Contains(out, want) {
		t.Errorf("status, want %q:\n%s", want, out)
	}
}

func TestAutoUpdateRefusesOtherArguments(t *testing.T) {
	for _, args := range [][]string{{}, {"yes"}, {"on", "off"}} {
		w := newWorld(t)
		if code := w.run(append([]string{"auto-update"}, args...)...); code != 2 {
			t.Errorf("auto-update %v: exit %d, want 2", args, code)
		}
		if !strings.Contains(w.stderr.String(), "solidtrace auto-update on|off") {
			t.Errorf("auto-update %v: stderr %q", args, w.stderr)
		}
	}
}

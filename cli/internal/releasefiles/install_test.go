package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
)

func installFrom(t *testing.T, dist string) (string, string, error) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "bin")
	out, err := installInto(t, dist, dir)
	return dir, out, err
}

func installInto(t *testing.T, dist, dir string) (string, error) {
	t.Helper()
	server := httptest.NewServer(http.FileServer(http.Dir(dist)))
	t.Cleanup(server.Close)
	cmd := exec.Command("sh", filepath.Join(dist, "install.sh"))
	cmd.Env = append(os.Environ(), "SOLIDTRACE_DOWNLOAD_URL="+server.URL, "SOLIDTRACE_INSTALL_DIR="+dir)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func thisBinary() string {
	return "solidtrace-" + runtime.GOOS + "-" + runtime.GOARCH
}

func TestTheInstallScriptInstallsTheBinaryOfThisMachine(t *testing.T) {
	dist := release(t)

	dir, out, err := installFrom(t, dist)
	if err != nil {
		t.Fatalf("install: %v\n%s", err, out)
	}
	got, err := os.ReadFile(filepath.Join(dir, "solidtrace"))
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if string(got) != "binary "+thisBinary() {
		t.Fatalf("installed %q", got)
	}
	if info, _ := os.Stat(filepath.Join(dir, "solidtrace")); info.Mode().Perm()&0o111 == 0 {
		t.Fatalf("mode %v: not executable", info.Mode())
	}
	if !strings.Contains(out, "v0.19.0") {
		t.Fatalf("output does not name the version: %s", out)
	}
}

func TestTheInstallScriptReplacesASolidtraceThatRuns(t *testing.T) {
	// Auto-update installs from a running solidtrace capture. A write into
	// the file of a running program fails with "Text file busy". The
	// download is on another filesystem than the install folder, as /tmp
	// often is, so a move of it copies its bytes.
	dist := release(t)
	dir := filepath.Join(t.TempDir(), "bin")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", otherFilesystem(t, dir))
	sleep, err := exec.LookPath("sleep")
	if err != nil {
		t.Skip("no sleep on PATH")
	}
	program, err := os.ReadFile(sleep)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "solidtrace"), program, 0o755); err != nil {
		t.Fatal(err)
	}
	running := exec.Command(filepath.Join(dir, "solidtrace"), "30")
	if err := running.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = running.Process.Kill(); _ = running.Wait() })

	out, err := installInto(t, dist, dir)
	if err != nil {
		t.Fatalf("install: %v\n%s", err, out)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "solidtrace")); string(got) != "binary "+thisBinary() {
		t.Fatalf("installed %q", got)
	}
	if running.ProcessState != nil {
		t.Fatal("the running solidtrace stopped")
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Errorf("the install folder has more than solidtrace: %v", entries)
	}
}

func otherFilesystem(t *testing.T, dir string) string {
	t.Helper()
	var a, b syscall.Stat_t
	if syscall.Stat(dir, &a) != nil || syscall.Stat("/dev/shm", &b) != nil || a.Dev == b.Dev {
		t.Skip("this machine has no /dev/shm on another filesystem than " + dir)
	}
	tmp, err := os.MkdirTemp("/dev/shm", "solidtrace-install-")
	if err != nil {
		t.Skip("cannot make a folder in /dev/shm: " + err.Error())
	}
	t.Cleanup(func() { _ = os.RemoveAll(tmp) })
	return tmp
}

func TestTheInstallScriptRefusesABinaryWhoseSHA256DoesNotMatch(t *testing.T) {
	dist := release(t)
	if err := os.WriteFile(filepath.Join(dist, thisBinary()), []byte("another binary"), 0o755); err != nil {
		t.Fatal(err)
	}

	dir, out, err := installFrom(t, dist)
	if err == nil {
		t.Fatalf("install passed:\n%s", out)
	}
	if !strings.Contains(out, "SHA-256") {
		t.Fatalf("output: %s", out)
	}
	if _, err := os.Stat(filepath.Join(dir, "solidtrace")); !os.IsNotExist(err) {
		t.Fatal("the install script installed a binary whose SHA-256 does not match")
	}
}

func TestTheInstallScriptRefusesABinaryThatTheChecksumFileDoesNotList(t *testing.T) {
	dist := release(t)
	sums, _ := os.ReadFile(filepath.Join(dist, "SHA256SUMS"))
	var kept []string
	for _, line := range strings.SplitAfter(string(sums), "\n") {
		if !strings.HasSuffix(strings.TrimSpace(line), "  "+thisBinary()) {
			kept = append(kept, line)
		}
	}
	if err := os.WriteFile(filepath.Join(dist, "SHA256SUMS"), []byte(strings.Join(kept, "")), 0o644); err != nil {
		t.Fatal(err)
	}

	dir, out, err := installFrom(t, dist)
	if err == nil {
		t.Fatalf("install passed:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(dir, "solidtrace")); !os.IsNotExist(err) {
		t.Fatal("installed a binary with no checksum")
	}
}

func TestTheInstallScriptSendsToGetStartedNotToTheCaptureSetupPage(t *testing.T) {
	_, out, err := installFrom(t, release(t))
	if err != nil {
		t.Fatalf("install: %v\n%s", err, out)
	}
	if !strings.Contains(out, "Settings → Get started") {
		t.Errorf("the output does not name Settings → Get started: %s", out)
	}
	if strings.Contains(out, "capture setup page") {
		t.Errorf("the output names the capture setup page: %s", out)
	}
}

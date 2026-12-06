package wrapper

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
)

// fakeMount is a mount program that writes its arguments, one line for
// each call, to the file calls, and exits with the status in the file
// exit (0 when it is not there).
func fakeMount(t *testing.T) (program, calls, exit string) {
	t.Helper()
	dir := t.TempDir()
	program, calls, exit = filepath.Join(dir, "mount"), filepath.Join(dir, "calls"), filepath.Join(dir, "exit")
	script := "#!/bin/sh\nprintf '%s\\n' \"$*\" >>'" + calls + "'\n" +
		"if [ -e '" + exit + "' ]; then echo 'mount: wrong fs type' >&2; exit \"$(cat '" + exit + "')\"; fi\n"
	if err := os.WriteFile(program, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return program, calls, exit
}

// previousDiskExecution is a dev environment's Execution whose task has
// the kept disk p, with the mount program and the disk source.
func previousDiskExecution(t *testing.T, program, source string, p *dispatcherapi.PreviousDisk) (*execution,
	*bytes.Buffer) {
	t.Helper()
	var log bytes.Buffer
	return &execution{cfg: config{home: t.TempDir(), mount: program, previousDisk: source}, log: &log,
		task: dispatcherapi.Task{Kind: dispatcherapi.RunEnvironment, PreviousDisk: p}}, &log
}

// The wrapper mounts the kept disk at ~/previous, read only, with no
// set-user-ID programs, no device files and no programs that run from
// it. A block device mounts as ext4 with no journal replay, else as xfs
// with no log recovery and no UUID check (the disk is a clone of the boot
// disk's image), and a folder as a bind. The first shell says whose files
// are there, or why they are not there.
func TestTheKeptDiskMountsReadOnlyAtPrevious(t *testing.T) {
	kept := &dispatcherapi.PreviousDisk{Disk: "env-r0", Run: "r0",
		KeptUntil: time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)}
	device := filepath.Join(t.TempDir(), "google-previous-part1")
	if err := os.WriteFile(device, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	folder := t.TempDir()
	for _, c := range []struct {
		name, source string
		// exit is the fake mount's exit status ("": 0).
		exit      string
		p         *dispatcherapi.PreviousDisk
		wantCalls []string
		wantNote  string
	}{
		{name: "a block device", source: device, p: kept,
			wantCalls: []string{"-o ro,noload,nosuid,nodev,noexec " + device + " TARGET"},
			wantNote:  "SolidTrace: the files of r0's VM (kept until 2026-12-12 09:00 UTC) are at ~/previous, read only."},
		{name: "a folder", source: folder, p: kept,
			wantCalls: []string{"--rbind -o ro,nosuid,nodev,noexec " + folder + " TARGET"},
			wantNote:  "SolidTrace: the files of r0's VM (kept until 2026-12-12 09:00 UTC) are at ~/previous, read only."},
		{name: "a mount that fails", source: device, exit: "32", p: kept,
			wantCalls: []string{"-o ro,noload,nosuid,nodev,noexec " + device + " TARGET",
				"-t xfs -o ro,norecovery,nouuid,nosuid,nodev,noexec " + device + " TARGET"},
			wantNote: "SolidTrace: the files of r0's VM are on its disk env-r0 until 2026-12-12 09:00 UTC, but their " +
				"mount at ~/previous failed: "},
		{name: "a disk that the VM was made without", source: device,
			p: &dispatcherapi.PreviousDisk{Disk: "env-r0", Run: "r0", KeptUntil: kept.KeptUntil,
				NotMounted: "2 creates of this VM with the disk failed"},
			wantNote: "SolidTrace: the files of r0's VM stayed on its disk env-r0 until 2026-12-12 09:00 UTC: they " +
				"are not mounted, because 2 creates of this VM with the disk failed."},
		{name: "a disk whose VM was not deleted in the wait", source: device,
			p:        &dispatcherapi.PreviousDisk{Skipped: "the files of r0's VM env-r0 are not at ~/previous"},
			wantNote: "SolidTrace: the files of r0's VM env-r0 are not at ~/previous."},
	} {
		t.Run(c.name, func(t *testing.T) {
			program, calls, exit := fakeMount(t)
			if c.exit != "" {
				if err := os.WriteFile(exit, []byte(c.exit), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			e, log := previousDiskExecution(t, program, c.source, c.p)
			e.mountPreviousDisk()
			got, _ := os.ReadFile(calls)
			want := strings.ReplaceAll(strings.Join(c.wantCalls, "\n"), "TARGET", e.cfg.previousDir())
			if strings.TrimSpace(string(got)) != want {
				t.Errorf("the mount calls are\n%s\nwant\n%s", got, want)
			}
			if !strings.HasPrefix(e.shellNote, c.wantNote) || strings.Count(e.shellNote, "\n") != 0 {
				t.Errorf("the shell's line is %q, want %q", e.shellNote, c.wantNote)
			}
			if c.exit != "" && (!strings.Contains(e.shellNote, "mount: wrong fs type") ||
				!strings.Contains(log.String(), "wrapper: mount the kept disk:")) {
				t.Errorf("the shell's line %q and the log %q do not have the mount's error", e.shellNote, log)
			}
		})
	}
}

// Root makes ~/previous and mounts on it, so it follows no link that the
// run user left there: a link or a file at ~/previous stops the mount.
func TestTheKeptDiskDoesNotMountOnALinkOrAFile(t *testing.T) {
	for _, c := range []struct {
		name  string
		place func(t *testing.T, target string)
	}{
		{"a link to a folder", func(t *testing.T, target string) {
			if err := os.Symlink(t.TempDir(), target); err != nil {
				t.Fatal(err)
			}
		}},
		{"a file", func(t *testing.T, target string) {
			if err := os.WriteFile(target, nil, 0o644); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			program, calls, _ := fakeMount(t)
			e, _ := previousDiskExecution(t, program, t.TempDir(), &dispatcherapi.PreviousDisk{Disk: "env-r0",
				Run: "r0"})
			c.place(t, e.cfg.previousDir())
			e.mountPreviousDisk()
			if got, _ := os.ReadFile(calls); len(got) != 0 {
				t.Errorf("the wrapper mounted on %s: %s", c.name, got)
			}
			if !strings.Contains(e.shellNote, "their mount at ~/previous failed") ||
				!strings.Contains(e.shellNote, "is not a directory") {
				t.Errorf("the shell's line is %q, want that the mount failed", e.shellNote)
			}
		})
	}
}

// The secrets directory of an Execution is a tmpfs mount, so that a token
// never gets to the disk, which the delete of a dev environment's VM keeps.
// A wrapper that cannot mount keeps the secrets on the disk, and writes why
// to its log. The delete removes the directory.
func TestTheSecretsAreOnATmpfsMount(t *testing.T) {
	for _, fails := range []bool{false, true} {
		program, calls, exit := fakeMount(t)
		if fails {
			if err := os.WriteFile(exit, []byte("1"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		var log bytes.Buffer
		e := &execution{cfg: config{dir: t.TempDir(), mount: program}, log: &log}
		if err := e.makeSecrets(); err != nil {
			t.Fatal(err)
		}
		got, _ := os.ReadFile(calls)
		if want := "-t tmpfs -o mode=0700,size=16m,nosuid,nodev,noexec tmpfs " + e.cfg.secrets(); strings.TrimSpace(
			string(got)) != want {
			t.Errorf("the mount calls are %q, want %q", got, want)
		}
		if info, err := os.Lstat(e.cfg.secrets()); err != nil || !info.IsDir() || info.Mode().Perm() != 0o750 {
			t.Errorf("the secrets directory is %v (%v), want a directory with the mode 0750", info, err)
		}
		if logged := strings.Contains(log.String(), "the secrets stay on the disk"); logged != fails {
			t.Errorf("a mount that fails %v: the log is %q", fails, log.String())
		}
		if err := e.deleteSecrets(); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Lstat(e.cfg.secrets()); !os.IsNotExist(err) {
			t.Errorf("the secrets directory is there after the delete: %v", err)
		}
	}
}

// The create command attaches the kept disk after the VM runs: the
// wrapper waits for it, for at most previousDiskWait.
func TestTheWrapperWaitsForTheKeptDisk(t *testing.T) {
	defer func(wait time.Duration) { previousDiskWait = wait }(previousDiskWait)
	previousDiskWait = 5 * time.Second
	program, calls, _ := fakeMount(t)
	device := filepath.Join(t.TempDir(), "google-previous-part1")
	go func() {
		time.Sleep(1500 * time.Millisecond)
		os.WriteFile(device, nil, 0o644)
	}()
	if err := mountReadOnly(program, runUser{}, device, filepath.Join(t.TempDir(), "previous")); err != nil {
		t.Fatalf("the mount of a disk that comes after the start: %v", err)
	}
	if got, _ := os.ReadFile(calls); !strings.Contains(string(got), device) {
		t.Errorf("the mount calls are %q, want a mount of %s", got, device)
	}

	previousDiskWait = 100 * time.Millisecond
	err := mountReadOnly(program, runUser{}, device+"-none", filepath.Join(t.TempDir(), "previous"))
	if err == nil || !strings.Contains(err.Error(), "the VM has no disk at") {
		t.Errorf("the mount of a disk that does not come: %v, want an error after the wait", err)
	}
}

// A folder that is a mount point (the volumes of a VM of a dev environment
// on the local stack) is not removed: os.RemoveAll gives EBUSY, in a
// *PathError. It counts as deleted only when nothing is in it.
func TestABusyFolderIsEmptiedOnlyWhenNothingIsInIt(t *testing.T) {
	empty, full := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(full, "notes.txt"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	busy := func(dir string) error { return &os.PathError{Op: "unlinkat", Path: dir, Err: syscall.EBUSY} }
	for _, c := range []struct {
		name string
		dir  string
		err  error
		want bool
	}{
		{"a folder that went", filepath.Join(empty, "gone"), nil, true},
		{"an empty mount point", empty, busy(empty), true},
		{"a mount point with a file in it", full, busy(full), false},
		{"another error", empty, &os.PathError{Op: "unlinkat", Path: empty, Err: syscall.EACCES}, false},
	} {
		if got := emptied(c.dir, c.err); got != c.want {
			t.Errorf("%s: emptied is %v, want %v", c.name, got, c.want)
		}
	}
}

// A target that is a mount point already stays: an earlier Execution on
// the same VM mounted the disk there.
func TestTheKeptDiskIsNotMountedTwice(t *testing.T) {
	program, calls, _ := fakeMount(t)
	// / is a mount point of each mount namespace.
	if err := mountReadOnly(program, runUser{}, t.TempDir(), "/"); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(calls); len(got) != 0 {
		t.Errorf("the wrapper mounted on a mount point: %s", got)
	}
}

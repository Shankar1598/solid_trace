package wrapper

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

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

func TestAMountPointIsFoundOnlyWhereAFileSystemIsMounted(t *testing.T) {
	if !mountPoint("/") {
		t.Error("mountPoint(\"/\") = false, want true: the root is always a mount point")
	}
	if dir := t.TempDir(); mountPoint(dir) {
		t.Errorf("mountPoint(%q) = true, want false for a plain folder", dir)
	}
}

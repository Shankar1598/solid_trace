package wrapper

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/solidtrace/cli/dispatcherapi"
)

func TestADevEnvironmentNeedsItsWorkspaceAndHomeAsMountPointsAlsoWithASpaceInThePath(t *testing.T) {
	const bind = "36 25 8:16 /workspace /work\\040space rw,relatime shared:1 - ext4 /dev/sdb rw\n"
	for name, c := range map[string]struct {
		mountinfo string
		missing   string
	}{
		"both":        {bind + "37 25 8:16 /home /home/agent rw - ext4 /dev/sdb rw\n", ""},
		"no home":     {bind + "38 25 8:1 / /home rw - ext4 /dev/sda1 rw\n", "/home/agent"},
		"none":        {"25 1 8:1 / / rw - ext4 /dev/sda1 rw\n", "/work space"},
		"a subfolder": {"39 25 8:16 /w /work\\040space/a rw - ext4 /dev/sdb rw\n", "/work space"},
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			if err := os.MkdirAll(filepath.Join(root, "proc", "self"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(root, "proc", "self", "mountinfo"), []byte(c.mountinfo), 0o644); err != nil {
				t.Fatal(err)
			}
			e := &execution{cfg: config{machine: machineAt(root), workspace: "/work space", home: "/home/agent"}}
			err := e.checkDataDisk()
			switch {
			case c.missing == "" && err != nil:
				t.Errorf("the check refused mounted folders: %v", err)
			case c.missing != "" && (err == nil || !strings.Contains(err.Error(), c.missing+" is not a mount point")):
				t.Errorf("the check gave %v, want that %s is not a mount point", err, c.missing)
			}
		})
	}
}

func TestAHomeThatTheWrapperCannotPrepareGivesTheDevEnvironmentsShellANoteAndFailsATaskRun(t *testing.T) {
	// A dev environment does not restore the Factory memory, so a memory
	// folder that the wrapper cannot make gives it no note.
	linked := func(t *testing.T) string {
		t.Helper()
		link := filepath.Join(t.TempDir(), "link")
		if err := os.Symlink(t.TempDir(), link); err != nil {
			t.Fatal(err)
		}
		return link
	}
	for _, c := range []struct {
		part, note  string
		memoryHome  func(t *testing.T) string
		projectHome func(t *testing.T) string
	}{
		{"the project directory", "SolidTrace: the wrapper could not make the project directory: ",
			func(t *testing.T) string { return t.TempDir() }, linked},
		{"the Factory memory", "", linked, func(t *testing.T) string { return t.TempDir() }},
	} {
		for _, kind := range []dispatcherapi.RunKind{dispatcherapi.RunEnvironment, dispatcherapi.RunTask} {
			t.Run(c.part+", "+string(kind)+" Run", func(t *testing.T) {
				var log bytes.Buffer
				e := &execution{task: dispatcherapi.Task{Kind: kind}, log: &log,
					uploads: &uploads{projectDir: filepath.Join(c.projectHome(t), ".claude", "projects", "shop")},
					memory:  emptyMemory(t, config{home: c.memoryHome(t)}, &log)}

				err := e.prepareHome(context.Background())

				if kind == dispatcherapi.RunTask {
					if err == nil {
						t.Errorf("the task Run went on when the wrapper could not prepare %s", c.part)
					}
					return
				}
				if err != nil {
					t.Errorf("the dev environment ended when the wrapper could not prepare %s: %v", c.part, err)
				}
				switch {
				case c.note == "" && e.shellNote != "":
					t.Errorf("the shell's note is %q, want none", e.shellNote)
				case c.note != "" && (!strings.HasPrefix(e.shellNote, c.note) || strings.Count(e.shellNote, "SolidTrace: ") != 1):
					t.Errorf("the shell's note is %q, want one note that starts with %q", e.shellNote, c.note)
				}
			})
		}
	}
}

func TestANewTerminalStartsInTheProjectsFolderElseTheCheckoutsRootElseTheHome(t *testing.T) {
	home, checkout := t.TempDir(), t.TempDir()
	folder := filepath.Join(checkout, "app")
	if err := os.Mkdir(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	e := &execution{cfg: config{home: home}, checkout: checkout, workDir: folder}
	for _, step := range []struct {
		gone, want string
	}{
		{"", folder},
		{folder, checkout},
		{checkout, home},
	} {
		if step.gone != "" {
			if err := os.RemoveAll(step.gone); err != nil {
				t.Fatal(err)
			}
		}
		if got := e.terminalDir(); got != step.want {
			t.Errorf("with %s gone, the terminal starts in %s, want %s", step.gone, got, step.want)
		}
	}
}

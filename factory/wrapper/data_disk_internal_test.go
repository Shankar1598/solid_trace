package wrapper

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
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

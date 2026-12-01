package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/solidtrace/cli/autoupdate"
)

// setupURL is the setup script of a release tag.
const setupURL = "https://raw.githubusercontent.com/Shankar1598/solid_trace/%s/cli/setup-claude-code.sh"

// update runs the setup script of the release tag, with the folder of this
// binary as SOLIDTRACE_INSTALL_DIR. The script installs the CLI, the
// marketplace and the plugin of tag. Its output goes to log.
//
// The update has no time limit, and it does not use the context. A stop
// between the remove of the old marketplace and the add of the new one
// leaves the machine with no plugin, and then no hook runs capture to
// repair it.
func update(_ context.Context, tag string, log io.Writer) error {
	if !autoupdate.IsTag(tag) {
		return fmt.Errorf("%q is not a release tag", tag)
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	// The values go in the environment, not in the command line. With set
	// -e, a failed download stops the command, so sh never runs an empty
	// script and says that it worked.
	cmd := exec.Command("sh", "-c", `set -e; script="$(curl -fsSL "$SOLIDTRACE_SETUP_URL")"; printf '%s\n' "$script" | sh`)
	cmd.Env = append(os.Environ(),
		"SOLIDTRACE_SETUP_URL="+fmt.Sprintf(setupURL, tag),
		"SOLIDTRACE_VERSION="+tag,
		"SOLIDTRACE_INSTALL_DIR="+filepath.Dir(self))
	cmd.Stdout = log
	cmd.Stderr = log
	return cmd.Run()
}

package command

import (
	"context"
	"errors"
	"fmt"

	"github.com/solidtrace/cli/autoupdate"
)

const autoUpdateUsage = "solidtrace auto-update on|off: turn auto-update on or off on this machine."

// autoUpdateCommand turns auto-update on or off. The time of the last try
// stays.
func autoUpdateCommand(args []string, env Env) int {
	if len(args) == 1 && (args[0] == "-h" || args[0] == "--help") {
		fmt.Fprintln(env.Stdout, autoUpdateUsage)
		return 0
	}
	if len(args) != 1 || (args[0] != "on" && args[0] != "off") {
		fmt.Fprintln(env.Stderr, autoUpdateUsage)
		return 2
	}
	unlock, err := autoupdate.Lock(env.ConfigDir)
	if err != nil {
		fmt.Fprintf(env.Stderr, "solidtrace auto-update: %v\n", err)
		return 1
	}
	defer unlock()
	// A file that cannot be read is replaced.
	s, err := autoupdate.Read(env.ConfigDir)
	if err != nil {
		s = autoupdate.State{}
	}
	s.Enabled = args[0] == "on"
	if err := autoupdate.Write(env.ConfigDir, s); err != nil {
		fmt.Fprintf(env.Stderr, "solidtrace auto-update: %v\n", err)
		return 1
	}
	if s.Enabled {
		fmt.Fprintln(env.Stdout, "Auto-update is on. After each upload, the background capture installs the release of your SolidTrace instance when it is newer than this solidtrace.")
	} else {
		fmt.Fprintln(env.Stdout, "Auto-update is off.")
	}
	return 0
}

// updateAfterCapture installs the instance's release server when
// claimUpdate gives one. A problem goes to the log only.
func updateAfterCapture(ctx context.Context, env Env, log *localLog, server string) {
	if env.Update == nil {
		return
	}
	tag, err := claimUpdate(env, server)
	if err != nil {
		log.Printf("auto-update: %v", err)
		return
	}
	if tag == "" {
		return
	}
	log.Printf("auto-update: this solidtrace is %s, and the instance is %s: installing %s", env.Version, server, tag)
	if err := env.Update(ctx, tag, log); err != nil {
		log.Printf("auto-update to %s failed: %v", tag, err)
		return
	}
	log.Printf("auto-update: installed %s. The new plugin loads in the next Claude Code session, or after /reload-plugins.", tag)
}

// claimUpdate gives the release to install now ("": none), from the
// setting and the instance's version server. It writes the time of the
// try before it gives a release, so a failed install waits
// autoupdate.Interval. While another process holds the lock, it gives "".
func claimUpdate(env Env, server string) (string, error) {
	unlock, err := autoupdate.Lock(env.ConfigDir)
	if errors.Is(err, autoupdate.ErrBusy) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer unlock()
	s, err := autoupdate.Read(env.ConfigDir)
	if err != nil {
		return "", err
	}
	tag, _ := autoupdate.Decide(s, env.Version, server, env.Now())
	if tag == "" {
		return "", nil
	}
	s.LastTry = env.Now()
	if err := autoupdate.Write(env.ConfigDir, s); err != nil {
		return "", err
	}
	return tag, nil
}

// autoUpdateLine is the line of `capture status` about auto-update, with
// the instance's version server.
func autoUpdateLine(env Env, server string) string {
	s, err := autoupdate.Read(env.ConfigDir)
	if err != nil {
		return fmt.Sprintf("Auto-update: the setting could not be read: %v. Run 'solidtrace auto-update on' or 'off' again.", err)
	}
	if !s.Enabled {
		return "Auto-update: off. To turn it on: solidtrace auto-update on"
	}
	text := "Auto-update: on. "
	if tag, reason := autoupdate.Decide(s, env.Version, server, env.Now()); tag != "" {
		text += fmt.Sprintf("The next capture installs %s, the release of the instance.", tag)
	} else {
		text += fmt.Sprintf("No update now: %s (this solidtrace is %s, the instance is %s).", reason, env.Version, orDash(server))
	}
	if !s.LastTry.IsZero() {
		text += " The last try was " + ago(env.Now(), s.LastTry) + "."
	}
	return text
}

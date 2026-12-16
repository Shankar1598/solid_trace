package command

import (
	"context"
	"errors"
	"fmt"

	"github.com/solidtrace/cli/agentapi"
	"github.com/solidtrace/cli/autoupdate"
	"github.com/solidtrace/cli/signin"
)

func updateCommand(ctx context.Context, args []string, env Env) int {
	if len(args) != 0 {
		return wrongCall(env, "update")
	}
	creds, err := env.Source().Credentials()
	if err != nil {
		fmt.Fprintf(env.Stderr, "solidtrace update: %v. Run the 'solidtrace login' command from Console: Settings → Agent sessions → Capture setup.\n", err)
		return 1
	}
	// No Warnings: the command says the two versions itself. Any answer
	// gives the instance's release, also a refusal of this old solidtrace.
	client := &agentapi.Client{IngestURL: creds.IngestURL, HTTP: env.HTTP, Tokens: env.Source(), Version: env.Version}
	_, err = client.CapturedRepositories(ctx)
	server := client.ServerVersion()
	if server == "" && errors.Is(err, signin.ErrSignInAgain) {
		fmt.Fprintf(env.Stderr, "solidtrace update: %v. Run 'solidtrace login' again.\n", err)
		return 1
	}
	if server == "" && err != nil {
		fmt.Fprintf(env.Stderr, "solidtrace update: %s could not be reached: %v\n", creds.InstanceURL, err)
		return 1
	}
	tag, reason := autoupdate.Target(env.Version, server)
	if reason != "" {
		fmt.Fprintf(env.Stderr, "solidtrace update: nothing to install: %s (this solidtrace is %s, the instance is %s).\n",
			reason, env.Version, orDash(server))
		return 1
	}

	unlock, err := autoupdate.Lock(env.ConfigDir)
	if errors.Is(err, autoupdate.ErrBusy) {
		fmt.Fprintln(env.Stderr, "solidtrace update: an auto-update runs now. Run the command again in a minute.")
		return 1
	}
	if err != nil {
		fmt.Fprintf(env.Stderr, "solidtrace update: %v\n", err)
		return 1
	}
	defer unlock()
	fmt.Fprintf(env.Stdout, "This solidtrace is %s, and the instance is %s: installing %s, the CLI and the plugin.\n", env.Version, server, tag)
	if err := env.Update(ctx, tag, env.Stdout); err != nil {
		fmt.Fprintf(env.Stderr, "solidtrace update: installing %s failed: %v\n", tag, err)
		return 1
	}
	fmt.Fprintf(env.Stdout, "Installed %s. The new plugin loads in the next Claude Code session, or after /reload-plugins.\n", tag)
	return 0
}

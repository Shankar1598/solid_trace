package command

import (
	"context"
	"flag"
	"fmt"
	"strings"

	"github.com/solidtrace/cli/internal/axi"
)

var snippetKinds = map[string]string{"telemetry": "telemetry", "managed-settings": "managed_settings"}

func admin(ctx context.Context, args []string, env Env) int {
	if len(args) == 0 || args[0] != "snippets" {
		return wrongCall(env, "admin")
	}
	flags := flag.NewFlagSet("admin snippets", flag.ContinueOnError)
	flags.SetOutput(env.Stderr)
	withTelemetry := flags.Bool("with-telemetry", false, "for managed-settings: add the telemetry")
	rest, ok := parseInterspersed(flags, args[1:])
	if !ok {
		return 2
	}
	kind, known := "", false
	if len(rest) == 1 {
		kind, known = snippetKinds[rest[0]]
	}
	if !known || (*withTelemetry && kind != "managed_settings") {
		return wrongCall(env, "admin")
	}
	client, ok := consoleClient("admin snippets", env)
	if !ok {
		return 1
	}
	answer, ok := callConsole(ctx, "admin snippets", client, "snippets",
		map[string]any{"kind": kind, "with_telemetry": *withTelemetry}, env)
	if !ok {
		return 1
	}
	var snippet struct {
		Snippet string   `json:"snippet"`
		Notes   []string `json:"notes"`
	}
	if err := answer.JSON(&snippet); err != nil {
		fmt.Fprintf(env.Stderr, "solidtrace admin snippets: read the answer of Console: %v\n", err)
		return 1
	}
	fmt.Fprintln(env.Stdout, strings.TrimRight(snippet.Snippet, "\n"))
	if len(snippet.Notes) > 0 {
		axi.Lines(env.Stderr, "notes", snippet.Notes...)
	}
	return 0
}

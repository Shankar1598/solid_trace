package command

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/solidtrace/cli/review"
)

// reviewModelsFile is the review configuration of a repository, at its
// git top level.
const reviewModelsFile = ".solidtrace/review.toml"

// reviewModels prints the model and the effort of each role of the review
// skills, one line for each role and each adversary of deep-review.
func reviewModels(ctx context.Context, args []string, env Env) int {
	flags := flag.NewFlagSet("review models", flag.ContinueOnError)
	flags.SetOutput(env.Stderr)
	positional, ok := parseInterspersed(flags, args)
	if !ok {
		return 2
	}
	if len(positional) > 0 {
		fmt.Fprintln(env.Stderr, "solidtrace review models: give no arguments")
		return 2
	}
	config, err := readReviewConfig(ctx, env.Dir)
	if err != nil {
		fmt.Fprintf(env.Stderr, "solidtrace review models: %v: each role uses its default\n", err)
	}
	inherit := review.Inherit{Effort: env.ClaudeEffort}
	if path, err := sessionTranscript(env.ClaudeProjectsDir, env.ClaudeSessionID); err == nil {
		if f, err := os.Open(path); err == nil {
			inherit.Alias, _ = review.SessionAlias(f)
			f.Close()
		}
	}
	roles, problems := review.ReviewModels(config, inherit)
	for _, p := range problems {
		fmt.Fprintf(env.Stderr, "solidtrace review models: %s: %s\n", reviewModelsFile, p)
	}
	var out strings.Builder
	for _, r := range roles {
		out.WriteString(r.String() + "\n")
	}
	if _, err := fmt.Fprint(env.Stdout, out.String()); err != nil {
		fmt.Fprintf(env.Stderr, "solidtrace review models: %v\n", err)
		return 1
	}
	return 0
}

// readReviewConfig is the text of the review configuration of the git
// repository of dir, or "" when it has none or dir is not in one.
func readReviewConfig(ctx context.Context, dir string) (string, error) {
	if dir == "" {
		dir = "."
	}
	top, err := exec.CommandContext(ctx, "git", "-C", dir, "rev-parse", "--show-toplevel").Output()
	if err != nil {
		return "", nil
	}
	data, err := os.ReadFile(filepath.Join(strings.TrimSpace(string(top)), reviewModelsFile))
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	return string(data), err
}

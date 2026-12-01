package command

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os/exec"
	"strings"

	"github.com/solidtrace/cli/review"
)

// maxStdin is the most bytes of a block or a record on stdin.
const maxStdin = 1 << 20

// readStdin parses the flags of the command name, which takes no
// arguments, and reads at most maxStdin bytes of what on stdin. A code
// that is not 0 is the exit code of a failure.
func readStdin(args []string, env Env, name, what string) (data []byte, code int) {
	flags := flag.NewFlagSet(name, flag.ContinueOnError)
	flags.SetOutput(env.Stderr)
	positional, ok := parseInterspersed(flags, args)
	if !ok {
		return nil, 2
	}
	if len(positional) > 0 {
		fmt.Fprintf(env.Stderr, "solidtrace %s: give the %s's JSON on stdin, and no arguments\n", name, what)
		return nil, 2
	}
	if env.Stdin != nil {
		var err error
		if data, err = io.ReadAll(io.LimitReader(env.Stdin, maxStdin+1)); err != nil {
			fmt.Fprintf(env.Stderr, "solidtrace %s: %v\n", name, err)
			return nil, 1
		}
	}
	if len(data) > maxStdin {
		fmt.Fprintf(env.Stderr, "solidtrace %s: the %s is more than %d bytes\n", name, what, maxStdin)
		return nil, 1
	}
	return data, 0
}

func reviewBlock(ctx context.Context, args []string, env Env) int {
	data, code := readStdin(args, env, "review block", "block")
	if code != 0 {
		return code
	}
	block, problems := review.CheckBlock(data)
	if len(problems) == 0 {
		dir := env.Dir
		if dir == "" {
			dir = "."
		}
		var err error
		if problems, err = checkCommits(ctx, dir, review.BlockCommits(block)); err != nil {
			fmt.Fprintf(env.Stderr, "solidtrace review block: cannot check the commits of the block: %v\n", err)
			return 1
		}
	}
	if len(problems) > 0 {
		for _, p := range problems {
			fmt.Fprintf(env.Stderr, "solidtrace review block: %s\n", p)
		}
		return 1
	}
	if _, err := io.WriteString(env.Stdout, review.FenceBlock(block)); err != nil {
		fmt.Fprintf(env.Stderr, "solidtrace review block: %v\n", err)
		return 1
	}
	return 0
}

// checkCommits gives a problem for each value of commits that is not the
// full hash of a commit of the repository at dir, and for a base that is
// not an ancestor of its head.
func checkCommits(ctx context.Context, dir string, commits []review.BlockCommit) ([]string, error) {
	if len(commits) == 0 {
		return nil, nil
	}
	var names strings.Builder
	for _, c := range commits {
		// A new line in a value would make two input lines.
		names.WriteString(strings.ReplaceAll(c.Value, "\n", " ") + "^{commit}\n")
	}
	// One git process for all the values. A value that is not a commit
	// gives "<value>^{commit} missing" (or "ambiguous").
	cmd := exec.CommandContext(ctx, "git", "-C", dir, "cat-file", "--batch-check=%(objectname)")
	cmd.Stdin = strings.NewReader(names.String())
	out, err := cmd.Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			err = fmt.Errorf("git cat-file: %s", strings.TrimSpace(string(exit.Stderr)))
		}
		return nil, err
	}
	resolved := lines(strings.TrimRight(string(out), "\n"))
	var problems []string
	good := map[string]string{} // the path of each good value, to the value
	for i, c := range commits {
		switch hash := resolved[i]; {
		case hash == c.Value:
			good[c.Path] = c.Value
		case strings.Contains(hash, " "):
			problems = append(problems, fmt.Sprintf("%s: %q is not a commit of this repository", c.Path, c.Value))
		default:
			problems = append(problems, fmt.Sprintf("%s: %q is not the full hash of a commit: write %s", c.Path, c.Value, hash))
		}
	}
	if base, head := good["base"], good["head"]; base != "" && head != "" {
		err := exec.CommandContext(ctx, "git", "-C", dir, "merge-base", "--is-ancestor", base, head).Run()
		var exit *exec.ExitError
		switch {
		case errors.As(err, &exit) && exit.ExitCode() == 1:
			problems = append(problems, fmt.Sprintf("base: %s is not an ancestor of head %s", base, head))
		case err != nil:
			return nil, fmt.Errorf("git merge-base: %v", err)
		}
	}
	return problems, nil
}

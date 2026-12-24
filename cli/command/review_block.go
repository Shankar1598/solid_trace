package command

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/solidtrace/cli/review"
)

const maxStdin = 1 << 20

// maxPrinted is the most characters that review block prints when the digest
// can take the block only from its output: Claude Code cuts the output of a
// command at 30,000 characters.
const maxPrinted = 25000

const notDiscarded = "the output goes to " + os.DevNull + ", and the Review record reads the block from it: " +
	"run the command again with no redirection"

// discards is true when w is the null device. Claude Code gives a command
// a file as its stdout, so a redirection to another file looks the same.
func discards(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	out, err := f.Stat()
	if err != nil {
		return false
	}
	null, err := os.Stat(os.DevNull)
	return err == nil && os.SameFile(out, null)
}

func readBlock(env Env) ([]byte, error) {
	if env.Stdin == nil {
		return nil, nil
	}
	data, err := io.ReadAll(io.LimitReader(env.Stdin, maxStdin+1))
	if err == nil && len(data) > maxStdin {
		err = fmt.Errorf("the block is more than %d bytes", maxStdin)
	}
	return data, err
}

func reviewBlock(ctx context.Context, args []string, env Env) int {
	flags := flag.NewFlagSet("review block", flag.ContinueOnError)
	flags.SetOutput(env.Stderr)
	save := flags.String("save", "", "the file to write the accepted block's JSON to")
	paths, ok := parseInterspersed(flags, args)
	if !ok {
		return 2
	}
	refuse := func(problems ...string) int {
		for _, p := range problems {
			fmt.Fprintf(env.Stderr, "solidtrace review block: %s\n", p)
		}
		return 1
	}
	if discards(env.Stdout) {
		return refuse(notDiscarded)
	}
	data, err := readBlock(env)
	if err != nil {
		return refuse(err.Error())
	}
	var problems []string
	if len(paths) > 0 {
		var files []review.ReviewerFile
		if files, problems = readReviewerFiles(paths); len(problems) == 0 {
			data, problems = review.MergeBlock(data, files)
		}
		if len(problems) > 0 {
			return refuse(problems...)
		}
	}
	block, problems := review.CheckBlock(data)
	if len(problems) > 0 {
		return refuse(problems...)
	}
	commits := review.BlockCommits(block)
	hashes, problems, err := fullHashes(ctx, dirOf(env), commits)
	if err != nil {
		return refuse(fmt.Sprintf("cannot check the commits of the block: %v", err))
	}
	if len(problems) > 0 {
		return refuse(problems...)
	}
	onlyInOutput := len(paths) > 0
	if slices.ContainsFunc(commits, func(c review.BlockCommit) bool { return hashes[c.Value] != c.Value }) {
		block, onlyInOutput = review.WithFullHashes(block, hashes), true
	}
	out := review.FenceBlock(block)
	if n := utf8.RuneCountInString(out); onlyInOutput && n > maxPrinted {
		return refuse(fmt.Sprintf("the block: has %d characters, more than %d, and Claude Code cuts a long output: "+
			"split the run into two runs, or give the full findings and the full hashes on stdin, with no FILE", n, maxPrinted))
	}
	if *save != "" {
		if err := saveBlock(*save, block); err != nil {
			return refuse(fmt.Sprintf("cannot save the block: %v", err))
		}
	}
	if _, err := io.WriteString(env.Stdout, out); err != nil {
		return refuse(err.Error())
	}
	return 0
}

func dirOf(env Env) string {
	if env.Dir == "" {
		return "."
	}
	return env.Dir
}

func readReviewerFiles(paths []string) ([]review.ReviewerFile, []string) {
	var files []review.ReviewerFile
	var problems []string
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			problems = append(problems, err.Error())
			continue
		}
		f, wrong := review.CheckReviewerFile(data)
		for _, p := range wrong {
			problems = append(problems, path+": "+p)
		}
		files = append(files, f)
	}
	return files, problems
}

func saveBlock(path string, block []byte) error {
	folder := filepath.Dir(path)
	if err := os.MkdirAll(folder, 0o755); err != nil {
		return err
	}
	return writeThenRename(folder, path, append(slices.Clone(block), '\n'))
}

// fullHashes gives the full hash of the commit that each value names in the
// repository of dir, and a problem for each value that names none.
func fullHashes(ctx context.Context, dir string, commits []review.BlockCommit) (map[string]string, []string, error) {
	if len(commits) == 0 {
		return nil, nil, nil
	}
	var names strings.Builder
	for _, c := range commits {
		names.WriteString(strings.ReplaceAll(c.Value, "\n", " ") + "^{commit}\n")
	}
	// A value that is not a commit
	// gives "<value>^{commit} missing" (or "ambiguous").
	cmd := exec.CommandContext(ctx, "git", "-C", dir, "cat-file", "--batch-check=%(objectname)")
	cmd.Stdin = strings.NewReader(names.String())
	out, err := cmd.Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			err = fmt.Errorf("git cat-file: %s", strings.TrimSpace(string(exit.Stderr)))
		}
		return nil, nil, err
	}
	resolved := lines(strings.TrimRight(string(out), "\n"))
	var problems []string
	good, hashes := map[string]string{}, map[string]string{}
	for i, c := range commits {
		hash := resolved[i]
		if strings.Contains(hash, " ") {
			problems = append(problems, fmt.Sprintf("%s: %q is not a commit of this repository", c.Path, c.Value))
			continue
		}
		good[c.Path], hashes[c.Value] = hash, hash
	}
	if base, head := good["base"], good["head"]; base != "" && head != "" {
		err := exec.CommandContext(ctx, "git", "-C", dir, "merge-base", "--is-ancestor", base, head).Run()
		var exit *exec.ExitError
		switch {
		case errors.As(err, &exit) && exit.ExitCode() == 1:
			problems = append(problems, fmt.Sprintf("base: %s is not an ancestor of head %s", base, head))
		case err != nil:
			return nil, nil, fmt.Errorf("git merge-base: %v", err)
		}
	}
	return hashes, problems, nil
}

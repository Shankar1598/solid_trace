package command

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/solidtrace/cli/review"
)

var sessionIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

func reviewCommand(ctx context.Context, args []string, env Env) int {
	if len(args) > 0 {
		switch args[0] {
		case "digest":
			return reviewDigest(args[1:], env)
		case "sessions":
			return reviewSessions(ctx, args[1:], env)
		case "check":
			return reviewCheck(args[1:], env)
		case "fixed":
			return reviewFixed(ctx, args[1:], env)
		case "block":
			return reviewBlock(ctx, args[1:], env)
		case "findings":
			return reviewFindings(args[1:], env)
		case "notes":
			return reviewNotes(args[1:], env)
		case "record":
			return reviewRecord(ctx, args[1:], env)
		case "final":
			return reviewFinal(args[1:], env)
		case "models":
			return reviewModels(ctx, args[1:], env)
		}
	}
	fmt.Fprintln(env.Stderr, "solidtrace review: give digest, sessions, check, fixed, block, findings, notes, record, final or models")
	return 2
}

type stringList []string

func (l *stringList) String() string     { return strings.Join(*l, ",") }
func (l *stringList) Set(s string) error { *l = append(*l, s); return nil }

func reviewDigest(args []string, env Env) int {
	flags := flag.NewFlagSet("review digest", flag.ContinueOnError)
	flags.SetOutput(env.Stderr)
	var sessions, files stringList
	flags.Var(&sessions, "session", "the id of an Agent session (more than once for more sessions)")
	flags.Var(&files, "file", "the path of a main transcript (more than once for more transcripts)")
	skills := flags.String("skills", review.DefaultSkills, "a regular expression that matches the names of the review skills")
	positional, ok := parseInterspersed(flags, args)
	if !ok {
		return 2
	}
	if len(positional) > 0 || len(sessions)+len(files) == 0 {
		fmt.Fprintln(env.Stderr, "solidtrace review digest: give --session ID or --file PATH (one or more)")
		return 2
	}
	pattern, err := regexp.Compile(*skills)
	if err != nil {
		fmt.Fprintf(env.Stderr, "solidtrace review digest: --skills: %v\n", err)
		return 2
	}
	var sources []digestSource
	for _, id := range sessions {
		path, err := sessionTranscript(env.ClaudeProjectsDir, id)
		if several := (severalTranscripts{}); errors.As(err, &several) {
			fmt.Fprintf(env.Stderr, "solidtrace review digest: %v: give --file with one of them\n", err)
			return 1
		}
		if err != nil {
			fmt.Fprintf(env.Stderr, "solidtrace review digest: %v\n", err)
			return 1
		}
		sources = append(sources, sourceOf(id, path))
	}
	for _, path := range files {
		sources = append(sources, digestSource{trimExt(filepath.Base(path)), path, nil})
	}
	digest, err := digestOf(sources, pattern)
	if err != nil {
		fmt.Fprintf(env.Stderr, "solidtrace review digest: %v\n", err)
		return 1
	}
	return printJSON(env, "review digest", digest)
}

type digestSource struct {
	id, path  string
	subagents []string
}

func sourceOf(id, transcript string) digestSource {
	subagents, _ := filepath.Glob(filepath.Join(filepath.Dir(transcript), id, "subagents", "*.jsonl"))
	return digestSource{id, transcript, subagents}
}

func digestOf(sources []digestSource, skills *regexp.Regexp) (review.Digest, error) {
	var digests []review.Digest
	for _, s := range sources {
		d, err := readDigest(s.path, s.id, skills, s.subagents)
		if err != nil {
			return review.Digest{}, err
		}
		digests = append(digests, d)
	}
	return review.Merge(digests...), nil
}

func readDigest(path, id string, skills *regexp.Regexp, subagentPaths []string) (review.Digest, error) {
	f, err := os.Open(path)
	if err != nil {
		return review.Digest{}, err
	}
	defer f.Close()
	var subagents []review.Subagent
	for _, p := range subagentPaths {
		sf, err := os.Open(p)
		if err != nil {
			return review.Digest{}, err
		}
		defer sf.Close()
		// Claude Code names a subagent's transcript agent-<id>.jsonl.
		agent := strings.TrimPrefix(trimExt(filepath.Base(p)), "agent-")
		subagents = append(subagents, review.Subagent{ID: agent, Transcript: sf})
	}
	d, err := review.Read(f, id, skills, subagents...)
	if err != nil {
		return review.Digest{}, fmt.Errorf("%s: %w", path, err)
	}
	return d, nil
}

func writeJSON(w io.Writer, v any) error {
	out := json.NewEncoder(w)
	out.SetEscapeHTML(false)
	out.SetIndent("", "  ")
	return out.Encode(v)
}

func printJSON(env Env, verb string, v any) int {
	if err := writeJSON(env.Stdout, v); err != nil {
		fmt.Fprintf(env.Stderr, "solidtrace %s: %v\n", verb, err)
		return 1
	}
	return 0
}

type severalTranscripts struct {
	id, projects string
	paths        []string
}

func (e severalTranscripts) Error() string {
	return fmt.Sprintf("%d transcripts of the Agent session %s in %s: %v", len(e.paths), e.id, e.projects, e.paths)
}

func sessionTranscript(projects, id string) (string, error) {
	if !sessionIDPattern.MatchString(id) {
		return "", fmt.Errorf("%q is not an Agent session id", id)
	}
	if projects == "" {
		return "", fmt.Errorf("no Claude Code projects folder: set CLAUDE_CONFIG_DIR or HOME")
	}
	matches, err := filepath.Glob(filepath.Join(projects, "*", id+".jsonl"))
	if err != nil {
		return "", err
	}
	switch len(matches) {
	case 0:
		return "", fmt.Errorf("no transcript of the Agent session %s in %s", id, projects)
	case 1:
		return matches[0], nil
	default:
		return "", severalTranscripts{id, projects, matches}
	}
}

func trimExt(name string) string {
	return name[:len(name)-len(filepath.Ext(name))]
}

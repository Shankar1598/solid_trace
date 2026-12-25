package command

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/solidtrace/cli/review"
)

// The files of a Review record in the folder that review record start and
// review record finish share with the agent.
const (
	sessionsUsedFile = "sessions-used.json" // the agent writes it: [{"id", "why"}]
	digestFile       = "digest.json"
	record0File      = "record0.json" // the record before the notes
	recordFileInDir  = "record.json"
	bodyFile         = "body.md" // the agent writes it
)

func recordStart(ctx context.Context, args []string, env Env) int {
	flags := flag.NewFlagSet("review record start", flag.ContinueOnError)
	flags.SetOutput(env.Stderr)
	round := flags.Int("round", 1, "the record's round: 1 for open-pr, one more for each update-pr")
	positional, ok := parseInterspersed(flags, args)
	if !ok {
		return 2
	}
	if len(positional) != 1 || *round < 1 {
		fmt.Fprintln(env.Stderr, "solidtrace review record start: give the folder that has "+sessionsUsedFile+", and --round 1 or more")
		return 2
	}
	dir := positional[0]
	fail := func(err error) int {
		fmt.Fprintf(env.Stderr, "solidtrace review record start: %v\n", err)
		return 1
	}
	sources, err := sessionsUsed(env, filepath.Join(dir, sessionsUsedFile))
	if err != nil {
		return fail(err)
	}
	digest, err := digestOf(sources, regexp.MustCompile(review.DefaultSkills))
	if err != nil {
		return fail(err)
	}
	var data bytes.Buffer
	if err := writeJSON(&data, digest); err != nil {
		return fail(err)
	}
	head, err := gitOutput(ctx, dirOf(env), "rev-parse", "HEAD")
	if err != nil {
		head = ""
		fmt.Fprintf(env.Stderr, "solidtrace review record start: warning: the record has no head commit: %v\n", err)
	}
	record, warnings, err := review.BuildRecord(data.Bytes(), review.RecordOptions{Round: *round, Head: head})
	if err != nil {
		return fail(err)
	}
	for _, w := range warnings {
		fmt.Fprintf(env.Stderr, "solidtrace review record start: warning: %s\n", w)
	}
	// A record of an earlier start has other events than this digest.
	if err := os.Remove(filepath.Join(dir, recordFileInDir)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fail(err)
	}
	if err := os.WriteFile(filepath.Join(dir, digestFile), data.Bytes(), 0o600); err != nil {
		return fail(err)
	}
	if err := saveRecord(filepath.Join(dir, record0File), record); err != nil {
		return fail(err)
	}
	fmt.Fprintf(env.Stdout, "record: round %d, %d review runs, %d findings. Its %s, %s and %s are in %s\n",
		record.Round, len(record.Reviews), len(record.Findings), digestFile, record0File, sessionsUsedFile, dir)
	return 0
}

func sessionsUsed(env Env, path string) ([]digestSource, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var used []struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(data, &used); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if len(used) == 0 {
		return nil, fmt.Errorf("%s has no session", path)
	}
	var sources []digestSource
	for _, s := range used {
		transcript, err := newestTranscript(env.ClaudeProjectsDir, s.ID)
		if err != nil {
			return nil, err
		}
		sources = append(sources, sourceOf(s.ID, transcript))
	}
	return sources, nil
}

func recordFinish(args []string, env Env) int {
	flags := flag.NewFlagSet("review record finish", flag.ContinueOnError)
	flags.SetOutput(env.Stderr)
	noNotes := flags.Bool("no-notes", false, "make the record without the notes of the record writer")
	pr := flags.String("pr", "", "the PR's URL, local:<file>, or none when no PR opened: also write the record to the Agent session")
	session := sessionFlag(flags)
	positional, ok := parseInterspersed(flags, args)
	if !ok {
		return 2
	}
	if len(positional) != 1 {
		fmt.Fprintln(env.Stderr, "solidtrace review record finish: give the folder of review record start")
		return 2
	}
	fail := func(err error) int {
		var refused *review.NotesError
		if errors.As(err, &refused) {
			for _, p := range refused.Problems {
				fmt.Fprintf(env.Stderr, "solidtrace review record finish: %s\n", p)
			}
			return 1
		}
		fmt.Fprintf(env.Stderr, "solidtrace review record finish: %v\n", err)
		return 1
	}
	sessionID, ok := agentSessionID(*session, env)
	if !ok {
		return fail(errors.New(noAgentSession))
	}
	dir := positional[0]
	body, err := os.ReadFile(filepath.Join(dir, bodyFile))
	if err != nil && (!errors.Is(err, fs.ErrNotExist) || *pr != "") {
		return fail(err)
	}
	if err := bodyFits(body); err != nil {
		return fail(err)
	}
	record, problems, err := finishedRecord(env, dir, sessionID, *noNotes)
	if err != nil {
		return fail(err)
	}
	record.PRBody = string(body)
	if *pr != "" && *pr != "none" {
		record.PR = pr
	}
	path := filepath.Join(dir, recordFileInDir)
	if err := saveRecord(path, record); err != nil {
		return fail(err)
	}
	for _, p := range problems {
		fmt.Fprintf(env.Stdout, "problem: %s\n", p)
	}
	if *pr != "" {
		return keepWithLink(env, sessionID, path, fail)
	}
	printRecordLine(env, record, path)
	if body == nil {
		fmt.Fprintf(env.Stdout, "\n%s", review.PRFacts(record, maxPrinted))
	}
	if len(problems) > 0 {
		return 1
	}
	return 0
}

// finishedRecord gives the record of the folder, with the problems that review
// check finds in it. A record that is there stays as it is until the record
// writer answers again, so that a record that the agent accepted with its
// problems, or without notes, keeps them.
func finishedRecord(env Env, dir, sessionID string, noNotes bool) (review.Record, []string, error) {
	started, err := os.Stat(filepath.Join(dir, record0File))
	if err != nil {
		return review.Record{}, nil, fmt.Errorf("%w: run solidtrace review record start first", err)
	}
	var opts review.RecordOptions
	if !noNotes {
		transcript, err := newestTranscript(env.ClaudeProjectsDir, sessionID)
		if err != nil {
			return review.Record{}, nil, err
		}
		agent, reply, err := newestRecordWriter(transcript, sessionID)
		if err != nil {
			return review.Record{}, nil, err
		}
		if record, ok := keptRecord(filepath.Join(dir, recordFileInDir), reply.Last); ok {
			return record, nil, nil
		}
		if agent != "" && !reply.Last.After(started.ModTime()) {
			return review.Record{}, nil, fmt.Errorf("the last work of the %s %s is older than the digest: give this one its files", recordWriter, agent)
		}
		notes, err := notesFrom(agent, reply, sessionID)
		if err != nil {
			return review.Record{}, nil, err
		}
		if opts.Notes, opts.NotesBy = []byte(notes), reply.By; reply.By == nil {
			fmt.Fprintf(env.Stderr, "solidtrace review record finish: warning: the transcript of the %s %s does not give its model and its effort: notes_by is null\n", recordWriter, agent)
		}
	}
	if opts.Round, opts.Head, err = startOf(filepath.Join(dir, record0File)); err != nil {
		return review.Record{}, nil, err
	}
	digest, err := os.ReadFile(filepath.Join(dir, digestFile))
	if err != nil {
		return review.Record{}, nil, err
	}
	record, warnings, err := review.BuildRecord(digest, opts)
	if err != nil {
		return review.Record{}, nil, err
	}
	for _, w := range warnings {
		fmt.Fprintf(env.Stderr, "solidtrace review record finish: warning: %s\n", w)
	}
	var data bytes.Buffer
	if err := writeJSON(&data, record); err != nil {
		return review.Record{}, nil, err
	}
	if noNotes {
		// review check wants what only the notes give, such as the story. The
		// Agent session still refuses what review final refuses.
		if _, err := review.ReadFinal(data.Bytes()); err != nil {
			return record, strings.Split(err.Error(), "\n"), nil
		}
		return record, nil, nil
	}
	result, err := review.Check(digest, data.Bytes())
	return record, result.Problems, err
}

func keptRecord(path string, answered time.Time) (review.Record, bool) {
	info, err := os.Stat(path)
	if err != nil || answered.After(info.ModTime()) {
		return review.Record{}, false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return review.Record{}, false
	}
	var record review.Record
	return record, json.Unmarshal(data, &record) == nil
}

// startOf gives what review record finish takes from the record of the start:
// the digest does not have it.
func startOf(path string) (round int, head string, err error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, "", err
	}
	var record struct {
		Round int    `json:"round"`
		Head  string `json:"head"`
	}
	if err := json.Unmarshal(data, &record); err != nil {
		return 0, "", fmt.Errorf("%s: %w", path, err)
	}
	return record.Round, record.Head, nil
}

func saveRecord(path string, record review.Record) error {
	var data bytes.Buffer
	if err := writeJSON(&data, record); err != nil {
		return err
	}
	return os.WriteFile(path, data.Bytes(), 0o600)
}

func keepWithLink(env Env, sessionID, path string, fail func(error) int) int {
	data, err := readRecordFile(path)
	if err != nil {
		return fail(err)
	}
	link, err := keepRecord(env, sessionID, data)
	switch {
	case err != nil:
		return fail(err)
	case link != "":
		fmt.Fprintf(env.Stdout, "link: %s\n", link)
	case env.AgentSocket != "":
		fmt.Fprintln(env.Stdout, "no link: the Dispatcher or the agent VM image is too old to give it")
	default:
		fmt.Fprintln(env.Stdout, "no link: the CLI is not signed in")
	}
	return 0
}

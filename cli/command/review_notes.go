package command

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/solidtrace/cli/review"
)

const recordWriter = "solidtrace:record-writer"

func reviewNotes(args []string, env Env) int {
	flags := flag.NewFlagSet("review notes", flag.ContinueOnError)
	flags.SetOutput(env.Stderr)
	session := sessionFlag(flags)
	positional, ok := parseInterspersed(flags, args)
	if !ok {
		return 2
	}
	if len(positional) > 0 {
		fmt.Fprintln(env.Stderr, "solidtrace review notes: give only --session ID")
		return 2
	}
	fail := func(err error) int {
		fmt.Fprintf(env.Stderr, "solidtrace review notes: %v\n", err)
		return 1
	}
	sessionID, ok := agentSessionID(*session, env)
	if !ok {
		return fail(errors.New(noAgentSession))
	}
	transcript, err := newestTranscript(env.ClaudeProjectsDir, sessionID)
	if err != nil {
		return fail(err)
	}
	agent, reply, err := newestRecordWriter(transcript, sessionID)
	if err != nil {
		return fail(err)
	}
	notes, err := notesFrom(agent, reply, sessionID)
	if err != nil {
		return fail(err)
	}
	if _, err := fmt.Fprintln(env.Stdout, notes); err != nil {
		return fail(err)
	}
	return 0
}

func notesFrom(agent string, reply review.Reply, sessionID string) (string, error) {
	switch {
	case agent == "":
		return "", fmt.Errorf("the Agent session %s has no %s subagent", sessionID, recordWriter)
	case reply.Text == "":
		return "", fmt.Errorf("the %s %s has not replied to its last message", recordWriter, agent)
	}
	notes, err := review.NotesOf(reply.Text)
	if err != nil {
		return "", fmt.Errorf("the %s %s: %w", recordWriter, agent, err)
	}
	return notes, nil
}

// newestRecordWriter gives the record writer that worked last, also when it
// has no reply: the notes of an older one are not the notes of this record.
func newestRecordWriter(transcript, sessionID string) (agent string, newest review.Reply, err error) {
	metas, err := filepath.Glob(filepath.Join(filepath.Dir(transcript), sessionID, "subagents", "agent-*.meta.json"))
	if err != nil {
		return "", newest, err
	}
	for _, path := range metas {
		data, err := os.ReadFile(path)
		if err != nil {
			return "", newest, err
		}
		var meta struct {
			AgentType string `json:"agentType"`
		}
		if json.Unmarshal(data, &meta) != nil || meta.AgentType != recordWriter {
			continue
		}
		base := strings.TrimSuffix(path, ".meta.json")
		r, err := lastReply(base + ".jsonl")
		if err != nil {
			return "", newest, err
		}
		if agent == "" || r.Last.After(newest.Last) {
			agent, newest = strings.TrimPrefix(filepath.Base(base), "agent-"), r
		}
	}
	return agent, newest, nil
}

func lastReply(path string) (review.Reply, error) {
	f, err := os.Open(path)
	if err != nil {
		return review.Reply{}, err
	}
	defer f.Close()
	return review.LastReply(f)
}

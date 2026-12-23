package storage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/solidtrace/event_store/models"
	"github.com/solidtrace/event_store/pkg/chsql"
)

const (
	AuthorFactory        = "factory"
	AuthorFactoryName    = "the factory"
	AuthorNotFromAPerson = "not from a person"
)

const (
	runEventExecutionStarted = "execution_started"
	runEventMessageDelivered = "message_delivered"
	runEventTakeOver         = "take_over"
)

type AgentAuthor struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
	Name string `json:"name"`
}

func TextSHA256(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

type messageEvent struct {
	id, sha   string
	author    AgentAuthor
	execution string
	delivered bool
	matched   bool
}

const runsFilePrefix = "runs/"

// RunEvents reads the events of a Run for AgentAuthors: they say who wrote each message of its Agent session.
func (s *ClickHouseLogs) RunEvents(ctx context.Context, projectID uint32, runID string) ([]models.Log, error) {
	logs, err := s.queryLogs(ctx, fmt.Sprintf(`SELECT %s FROM logs WHERE project_id = %d AND file = %s
		ORDER BY attributes.run.seq.:Float64, time, %s LIMIT 1 BY attributes.run.seq.:Float64`,
		logSelectList, projectID, chsql.String(runsFilePrefix+runID), chsql.UUIDOrder("id")))
	if err != nil {
		return nil, fmt.Errorf("read run events: %w", err)
	}
	return logs, nil
}

func AgentAuthors(events []models.Log, people []AgentTimelineStep) map[string]AgentAuthor {
	type execution struct {
		id      string
		started time.Time
		takenBy *AgentAuthor
	}
	var executions []*execution
	byExecution := map[string]*execution{}
	takenBy := map[string]AgentAuthor{}
	var named []*messageEvent
	byMessage := map[string]*messageEvent{}
	for _, log := range events {
		s := log.Attributes.String
		kind, executionID := s["event.kind"], s["execution.id"]
		author := AgentAuthor{Kind: s["actor.kind"], ID: s["actor.id"], Name: s["actor.name"]}
		switch kind {
		case runEventExecutionStarted:
			if _, ok := byExecution[executionID]; !ok && executionID != "" {
				x := &execution{id: executionID, started: log.Time}
				executions = append(executions, x)
				byExecution[executionID] = x
			}
		case runEventTakeOver:
			if executionID != "" && author.Kind != "" {
				takenBy[executionID] = author
			}
		}
		id := s["message.id"]
		if kind == runEventExecutionStarted {
			author = AgentAuthor{Kind: AuthorFactory, Name: AuthorFactoryName}
		}
		if id == "" || author.Kind == "" {
			continue
		}
		m := byMessage[id]
		if m == nil {
			m = &messageEvent{id: id}
			byMessage[id] = m
			named = append(named, m)
		}
		m.author = author
		if sha := s["message.sha256"]; sha != "" {
			m.sha = sha
		}
		if executionID != "" {
			m.execution = executionID
		}
		if kind == runEventMessageDelivered || kind == runEventExecutionStarted {
			m.delivered = true
		}
	}
	for _, x := range executions {
		if author, ok := takenBy[x.id]; ok {
			x.takenBy = &author
		}
	}
	slices.SortStableFunc(executions, func(a, b *execution) int { return a.started.Compare(b.started) })
	executionAt := func(t time.Time) *execution {
		var found *execution
		for _, x := range executions {
			if !x.started.After(t) {
				found = x
			}
		}
		return found
	}

	authors := make(map[string]AgentAuthor, len(people))
	var unmatched []AgentTimelineStep
	for _, p := range people {
		id := p.SourceUUID
		if id == "" {
			id = p.UUID
		}
		if m := byMessage[id]; m != nil && id != "" {
			m.matched = true
			authors[p.ID.String()] = m.author
			continue
		}
		unmatched = append(unmatched, p)
	}
	slices.SortStableFunc(unmatched, func(a, b AgentTimelineStep) int { return a.Time.Compare(b.Time) })
	for _, p := range unmatched {
		x := executionAt(p.Time)
		author := AgentAuthor{Kind: AuthorNotFromAPerson}
		if x != nil {
			shas := promptSHA256s(p.Text)
			for _, m := range named {
				if m.delivered && !m.matched && m.execution == x.id && slices.Contains(shas, m.sha) {
					m.matched = true
					author = m.author
					break
				}
			}
			if author.Kind == AuthorNotFromAPerson && x.takenBy != nil {
				author = *x.takenBy
			}
		}
		authors[p.ID.String()] = author
	}
	return authors
}

// promptSHA256s are the hashes of the prompt that a person line can stand
// for. Claude Code writes a slash command as its tags, and a wrapper from
// before v0.33.0 put the factory's commands and "The task:" before the
// prompt, while the Dispatcher hashes the prompt as it is.
func promptSHA256s(text string) []string {
	shas := []string{TextSHA256(text)}
	if name, ok := tagValue(text, "command-name"); ok {
		prompt := name
		if args, _ := tagValue(text, "command-args"); args != "" {
			prompt += " " + args
		}
		shas = append(shas, TextSHA256(prompt))
	}
	if strings.HasPrefix(text, "You work in a SolidTrace factory Run.") {
		if _, task, ok := strings.Cut(text, "\nThe task:\n\n"); ok {
			shas = append(shas, TextSHA256(task))
		}
	}
	return shas
}

func tagValue(text, name string) (string, bool) {
	_, after, ok := strings.Cut(text, "<"+name+">")
	if !ok {
		return "", false
	}
	inside, _, ok := strings.Cut(after, "</"+name+">")
	return inside, ok
}

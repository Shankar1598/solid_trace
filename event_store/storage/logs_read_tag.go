package storage

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"

	"github.com/ClickHouse/clickhouse-go/v2"
)

const (
	ReadNewestPage    = "newest page"
	ReadTable         = "table"
	ReadMatch         = "Match monitor run"
	ReadHistogram     = "histogram"
	ReadLogByID       = "Log by id"
	ReadFields        = "Fields"
	ReadSQLQuery      = "SQL query"
	ReadTrace         = "trace"
	ReadTransactions  = "transactions"
	ReadTransaction   = "transaction"
	ReadAgentSessions = "Agent sessions"
	ReadRuns          = "Runs"
	ReadAgentSession  = "Agent session"
	ReadReviewRecords = "Review records"
)

type readTag struct {
	ProjectID uint32 `json:"project_id"`
	Read      string `json:"read"`
	Run       string `json:"run"`
	Forced    bool   `json:"forced,omitempty"`
}

// ClickHouse weighs only the statements that have a priority.
const (
	readPriority       = 1
	forcedReadPriority = 10
)

func TagRead(ctx context.Context, projectID uint32, kind string) context.Context {
	tag, _ := ctx.Value(readTagKey{}).(readTag)
	tag.ProjectID, tag.Read = projectID, kind
	return withTag(ctx, tag)
}

func ForceRead(ctx context.Context) context.Context {
	tag, ok := ctx.Value(readTagKey{}).(readTag)
	if !ok {
		return ctx
	}
	tag.Forced = true
	return withTag(ctx, tag)
}

func WithReadThreads(ctx context.Context, threads func() int) context.Context {
	return context.WithValue(ctx, readThreadsKey{}, threads)
}

func withTag(ctx context.Context, tag readTag) context.Context {
	if tag.Run == "" {
		run := make([]byte, 8)
		_, _ = rand.Read(run)
		tag.Run = hex.EncodeToString(run)
	}
	comment, _ := json.Marshal(tag)
	priority := readPriority
	if tag.Forced {
		priority = forcedReadPriority
	}
	settings := clickhouse.Settings{"log_comment": string(comment), "priority": priority}
	if threads, ok := ctx.Value(readThreadsKey{}).(func() int); ok {
		if n := threads(); n > 0 {
			settings["max_threads"] = n
		}
	}
	ctx = context.WithValue(ctx, readTagKey{}, tag)
	return clickhouse.Context(ctx, clickhouse.WithSettings(settings))
}

type readTagKey struct{}

type readThreadsKey struct{}

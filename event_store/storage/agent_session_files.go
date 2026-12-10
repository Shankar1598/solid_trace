package storage

import (
	"bytes"
	"fmt"

	"github.com/google/uuid"
)

const agentFilesDedupWindow = 10000

var agentSessionFilesMigration = clickHouseMigration{version: 10601, statements: []string{
	`CREATE TABLE IF NOT EXISTS agent_session_files (
		project_id UInt32,
		day Date,
		stored_at DateTime64(6, 'UTC'),
		session_id UUID,
		path String,
		version UInt32,
		offset UInt64,
		end_offset UInt64,
		content_hash String,
		bytes String CODEC(ZSTD(1)),
		flags UInt8,
		user_id UInt64,
		harness LowCardinality(String),
		repository LowCardinality(String),
		folder LowCardinality(String),
		run_id LowCardinality(String),
		factory_project LowCardinality(String)
	) ENGINE = MergeTree
	PARTITION BY (project_id, day)
	ORDER BY (project_id, session_id, path, version, offset)
	SETTINGS storage_policy = '` + ClickHouseStoragePolicy + `', non_replicated_deduplication_window = ` + fmt.Sprint(agentFilesDedupWindow),
}}

var AgentDays = DayFamily{Name: "Agent sessions", Tables: []string{"agent_session_files", "agent_sessions", "review_records"}, TimeColumn: "stored_at"}

const agentFileRowBytes = 1 << 20

type AgentFileInsert struct {
	After, UpTo uuid.UUID
	Units       []AgentFileUnit
}

func (i AgentFileInsert) token(projectID uint32) string {
	return fmt.Sprintf("agent-files-%d-%s-%s", projectID, i.After, i.UpTo)
}

func (ch *ClickHouse) InsertAgentFiles(projectID uint32, insert AgentFileInsert) error {
	if len(insert.Units) == 0 {
		return nil
	}
	block, err := ch.conn.PrepareBatch(insertContext(insert.token(projectID)), `INSERT INTO agent_session_files (project_id, day,
		stored_at, session_id, path, version, offset, end_offset, content_hash, bytes, flags, user_id, harness, repository,
		folder, run_id, factory_project)`)
	if err != nil {
		return fmt.Errorf("insert agent session files: %w", err)
	}
	defer block.Abort()
	for _, u := range insert.Units {
		stored := u.StoredAt.UTC()
		rows := agentFileRows(u.Offset, u.Bytes)
		for i, row := range rows {
			end := row.offset + uint64(len(row.bytes))
			if i == len(rows)-1 {
				end = u.End()
			}
			if err := block.Append(projectID, LogDay(stored), stored, u.SessionID, u.Path, u.Version, row.offset,
				end, u.ContentHash, string(row.bytes), u.Flags, uint64(u.Session.UserID),
				u.Session.Harness, u.Session.Repository, u.Session.Folder, u.Session.RunID, u.Session.Project); err != nil {
				return fmt.Errorf("insert agent session files: %w", err)
			}
		}
	}
	if err := block.Send(); err != nil {
		return fmt.Errorf("insert agent session files: %w", err)
	}
	return nil
}

type agentFileRow struct {
	offset uint64
	bytes  []byte
}

func agentFileRows(offset uint64, unit []byte) []agentFileRow {
	var rows []agentFileRow
	for len(unit) > 0 {
		n := len(unit)
		if n > agentFileRowBytes {
			n = agentFileRowBytes
			if newline := bytes.LastIndexByte(unit[:n], '\n'); newline >= 0 {
				n = newline + 1
			}
		}
		rows = append(rows, agentFileRow{offset: offset, bytes: unit[:n]})
		offset += uint64(n)
		unit = unit[n:]
	}
	return rows
}

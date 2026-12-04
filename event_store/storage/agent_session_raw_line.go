package storage

import (
	"bytes"
	"context"
	"fmt"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/google/uuid"
)

const AgentRawLineMaxBytes = 16 << 20

type AgentRawLine struct {
	Line string
	Cut  bool
}

func (s *ClickHouseLogs) ReadAgentRawLine(ctx context.Context, projectID uint32, sessionID uuid.UUID, path string, version uint32, offset uint64) (line AgentRawLine, found bool, err error) {
	ctx, cancel := context.WithCancel(clickhouse.Context(ctx, clickhouse.WithSettings(clickhouse.Settings{
		"max_block_size":              4,
		"read_in_order_use_buffering": 0,
	})))
	query := `SELECT offset, end_offset, bytes FROM agent_session_files
		WHERE project_id = ? AND session_id = ? AND path = ? AND version = ? AND end_offset > ?
		ORDER BY offset`
	began := time.Now()
	defer func() { recordStatement(ctx, query, began, err) }()
	rows, err := s.conn.Query(ctx, query, projectID, sessionID, path, version, offset)
	if err != nil {
		cancel()
		return AgentRawLine{}, false, fmt.Errorf("read the raw line: %w", err)
	}
	defer func() {
		cancel()
		rows.Close()
	}()
	var out []byte
	at := offset
	var unitEnd uint64
	for rows.Next() {
		var rowOffset, rowEnd uint64
		var data string
		if err := rows.Scan(&rowOffset, &rowEnd, &data); err != nil {
			return AgentRawLine{}, false, fmt.Errorf("read the raw line: %w", err)
		}
		end := rowOffset + uint64(len(data))
		if end <= at {
			continue
		}
		if rowOffset > at {
			return AgentRawLine{Line: string(out), Cut: true}, found, nil
		}
		found = true
		part := []byte(data[at-rowOffset:])
		if newline := bytes.IndexByte(part, '\n'); newline >= 0 {
			part = part[:newline]
			out = append(out, part...)
			if len(out) > AgentRawLineMaxBytes {
				return AgentRawLine{Line: string(out[:AgentRawLineMaxBytes]), Cut: true}, true, nil
			}
			return AgentRawLine{Line: string(out)}, true, nil
		}
		out = append(out, part...)
		if len(out) > AgentRawLineMaxBytes {
			return AgentRawLine{Line: string(out[:AgentRawLineMaxBytes]), Cut: true}, true, nil
		}
		at = end
		unitEnd = rowEnd
	}
	if err := rows.Err(); err != nil {
		return AgentRawLine{}, false, fmt.Errorf("read the raw line: %w", err)
	}
	if at < unitEnd {
		return AgentRawLine{Line: string(out), Cut: true}, found, nil
	}
	return AgentRawLine{Line: string(out)}, found, nil
}

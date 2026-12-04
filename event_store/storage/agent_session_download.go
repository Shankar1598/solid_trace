package storage

import (
	"context"
	"errors"
	"fmt"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/google/uuid"
)

// length(bytes) reads the size stream of the column, not the bytes.

const AgentDownloadLogComment = "agent session download"

var ErrAgentDownloadChanged = errors.New("the Agent session's rows changed during the download")

type AgentOffsetRange struct {
	From, To uint64
}

type AgentDownloadFile struct {
	Path        string
	Version     uint32
	StartOffset uint64
	EndOffset   uint64
	Size        uint64
	Missing     []AgentOffsetRange
	rows        []uint64
}

func (f AgentDownloadFile) Partial() bool { return f.StartOffset > 0 }

func (ch *ClickHouse) AgentDownloadFiles(ctx context.Context, projectID uint32, sessionID uuid.UUID) ([]AgentDownloadFile, error) {
	rows, err := ch.conn.Query(ctx, `
		SELECT path, version, offset, end_offset, length(bytes)
		FROM agent_session_files
		WHERE project_id = ? AND session_id = ?
		ORDER BY path, version, offset`, projectID, sessionID)
	if err != nil {
		return nil, fmt.Errorf("read the files of agent session %s: %w", sessionID, err)
	}
	defer rows.Close()
	var files []AgentDownloadFile
	var at uint64
	for rows.Next() {
		var path string
		var version uint32
		var offset, end, length uint64
		if err := rows.Scan(&path, &version, &offset, &end, &length); err != nil {
			return nil, fmt.Errorf("read the files of agent session %s: %w", sessionID, err)
		}
		last := len(files) - 1
		switch {
		case last < 0 || files[last].Path != path:
			files = append(files, AgentDownloadFile{Path: path, Version: version, StartOffset: offset})
			at = offset
		case version > files[last].Version:
			files[last] = AgentDownloadFile{Path: path, Version: version, StartOffset: offset}
			at = offset
		case offset < at:
			continue
		}
		f := &files[len(files)-1]
		if offset > at {
			f.Missing = append(f.Missing, AgentOffsetRange{From: at, To: offset})
		}
		at = offset + length
		if end > at {
			f.Missing = append(f.Missing, AgentOffsetRange{From: at, To: end})
			at = end
		}
		f.rows = append(f.rows, offset)
		f.Size += length
		f.EndOffset = at
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read the files of agent session %s: %w", sessionID, err)
	}
	return files, nil
}

func (ch *ClickHouse) ReadAgentDownload(ctx context.Context, projectID uint32, sessionID uuid.UUID, files []AgentDownloadFile, write func(file int, bytes []byte) error) error {
	if len(files) == 0 {
		return nil
	}
	paths := make([]string, len(files))
	versions := make([]uint32, len(files))
	for i, f := range files {
		paths[i], versions[i] = f.Path, f.Version
	}
	// When the download stops before the last row, rows.Close reads all
	// the rest of the query. The cancel before it stops the query in
	// ClickHouse first.
	ctx, cancel := context.WithCancel(ctx)
	ctx = clickhouse.Context(ctx, clickhouse.WithSettings(clickhouse.Settings{
		"max_block_size":              16,
		"read_in_order_use_buffering": 0,
		"log_comment":                 AgentDownloadLogComment,
	}))
	rows, err := ch.conn.Query(ctx, `
		SELECT path, version, offset, bytes
		FROM agent_session_files
		WHERE project_id = ? AND session_id = ? AND has(?, path) AND version = transform(path, ?, ?, toUInt32(0))
		ORDER BY path, version, offset`, projectID, sessionID, paths, paths, versions)
	if err != nil {
		cancel()
		return fmt.Errorf("read the bytes of agent session %s: %w", sessionID, err)
	}
	defer func() {
		cancel()
		rows.Close()
	}()
	file, row := 0, 0
	for rows.Next() {
		var path, data string
		var version uint32
		var offset uint64
		if err := rows.Scan(&path, &version, &offset, &data); err != nil {
			return fmt.Errorf("read the bytes of agent session %s: %w", sessionID, err)
		}
		for file < len(files) && files[file].Path < path {
			if row != len(files[file].rows) {
				return ErrAgentDownloadChanged
			}
			file, row = file+1, 0
		}
		if file == len(files) || files[file].Path != path || version != files[file].Version {
			return fmt.Errorf("read the bytes of agent session %s: a row of %s version %d was not asked for", sessionID, path, version)
		}
		planned := files[file].rows
		switch {
		case row < len(planned) && offset == planned[row]:
			row++
			if err := write(file, []byte(data)); err != nil {
				return err
			}
		case row < len(planned) && offset > planned[row]:
			return ErrAgentDownloadChanged
		default:
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("read the bytes of agent session %s: %w", sessionID, err)
	}
	for ; file < len(files); file, row = file+1, 0 {
		if row != len(files[file].rows) {
			return ErrAgentDownloadChanged
		}
	}
	return nil
}

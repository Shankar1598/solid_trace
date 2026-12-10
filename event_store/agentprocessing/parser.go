package agentprocessing

import (
	"fmt"

	"github.com/google/uuid"
	"github.com/solidtrace/event_store/pkg/logger"
	"github.com/solidtrace/event_store/storage"
)

type LogStore interface {
	InsertLogBatches(projectID uint32, insert storage.LogInsert) error
}

type Retention interface {
	LogRetentionDays(projectID uint32) (int, error)
}

type Parser struct {
	*loop
	batches   *storage.PebbleWriter
	logs      LogStore
	retention Retention
}

func NewParser(batches *storage.PebbleWriter, logs LogStore, retention Retention) *Parser {
	p := &Parser{batches: batches, logs: logs, retention: retention}
	p.loop = newLoop("The parse of Agent sessions", p.parseUnits)
	return p
}

func (p *Parser) Prepare() error {
	projects, err := p.batches.ProjectsWithAgentFileBatches()
	if err != nil {
		return fmt.Errorf("list projects with agent file batches: %w", err)
	}
	for _, projectID := range projects {
		cursor, err := p.batches.AgentParseCursor(projectID)
		if err != nil {
			return fmt.Errorf("read the parse cursor of project %d: %w", projectID, err)
		}
		if cursor != uuid.Nil {
			if err := p.batches.DeleteAgentFileBatchesUpTo(projectID, cursor); err != nil {
				return fmt.Errorf("delete parsed agent file batches of project %d: %w", projectID, err)
			}
		}
		p.Notify(projectID)
	}
	return nil
}

func (p *Parser) parseUnits(projectID uint32) (more bool, err error) {
	cursor, err := p.batches.AgentParseCursor(projectID)
	if err != nil {
		return false, fmt.Errorf("read the parse cursor: %w", err)
	}
	recorded, err := p.batches.RecordedAgentParseInsert(projectID)
	if err != nil {
		return false, fmt.Errorf("read the recorded range of the parse: %w", err)
	}
	stored, err := p.batches.AgentFileCursor(projectID)
	if err != nil {
		return false, fmt.Errorf("read agent file processing cursor: %w", err)
	}
	if stored == uuid.Nil {
		return false, nil
	}
	batches, err := p.batches.AgentFileBatchesAfter(projectID, cursor, maxBytesPerInsert)
	if err != nil {
		return false, fmt.Errorf("read agent file batches: %w", err)
	}
	batches, again := nextRange(upTo(batches, stored), cursor, recorded)
	if len(batches) == 0 {
		return false, nil
	}
	last := batches[len(batches)-1].ID
	if !again {
		if err := p.batches.RecordAgentParseInsert(projectID, last); err != nil {
			return false, fmt.Errorf("record the range of the parse: %w", err)
		}
	}

	retentionDays, err := p.retention.LogRetentionDays(projectID)
	if err != nil {
		return false, fmt.Errorf("read retention: %w", err)
	}
	units := make([]storage.AgentFileUnit, len(batches))
	for i, batch := range batches {
		units[i] = batch.Unit
	}
	encoded, err := p.batches.AgentParseState(projectID)
	if err != nil {
		return false, fmt.Errorf("read the parse state: %w", err)
	}
	state, err := decodeParseState(encoded)
	if err != nil {
		return false, err
	}
	logsOfUnits, sessionDays, reviewRecords, state := parseUnits(units, retentionDays, state)
	encoded, err = state.encode()
	if err != nil {
		return false, err
	}
	var parsed []storage.LogBatch
	for i, logs := range logsOfUnits {
		if len(logs) > 0 {
			parsed = append(parsed, storage.LogBatch{ID: batches[i].ID, Logs: logs})
		}
	}
	insert := storage.LogInsert{After: cursor, UpTo: last, Batches: parsed, Again: again, Range: "agent",
		AgentSessions: sessionDays, ReviewRecords: reviewRecords}
	if err := p.logs.InsertLogBatches(projectID, insert); err != nil {
		return false, fmt.Errorf("insert the Logs of agent sessions: %w", err)
	}
	if err := p.batches.SetAgentParseCursor(projectID, last, encoded); err != nil {
		return false, fmt.Errorf("move the parse cursor: %w", err)
	}
	if err := p.batches.DeleteAgentFileBatchesUpTo(projectID, last); err != nil {
		logger.L.Warn("Deleting parsed agent file batches failed", "project_id", projectID, "error", err)
	}
	return true, nil
}

package agentprocessing

import (
	"bytes"
	"fmt"

	"github.com/google/uuid"
	"github.com/solidtrace/event_store/storage"
)

const maxBytesPerInsert = 16 << 20

type Store interface {
	InsertAgentFiles(projectID uint32, insert storage.AgentFileInsert) error
}

type Processor struct {
	*loop
	batches *storage.PebbleWriter
	store   Store
	stored  func(projectID uint32)
}

func New(batches *storage.PebbleWriter, store Store, stored func(projectID uint32)) *Processor {
	p := &Processor{batches: batches, store: store, stored: stored}
	p.loop = newLoop("Agent file processing", p.storeUnits)
	return p
}

func (p *Processor) Prepare() error {
	projects, err := p.batches.ProjectsWithAgentFileBatches()
	if err != nil {
		return fmt.Errorf("list projects with agent file batches: %w", err)
	}
	for _, projectID := range projects {
		p.Notify(projectID)
	}
	return nil
}

func (p *Processor) storeUnits(projectID uint32) (more bool, err error) {
	cursor, err := p.batches.AgentFileCursor(projectID)
	if err != nil {
		return false, fmt.Errorf("read agent file processing cursor: %w", err)
	}
	recorded, err := p.batches.RecordedAgentFileInsert(projectID)
	if err != nil {
		return false, fmt.Errorf("read the recorded range of agent file batches: %w", err)
	}
	batches, err := p.batches.AgentFileBatchesAfter(projectID, cursor, maxBytesPerInsert)
	if err != nil {
		return false, fmt.Errorf("read agent file batches: %w", err)
	}
	batches, again := nextRange(batches, cursor, recorded)
	if len(batches) == 0 {
		return false, nil
	}
	last := batches[len(batches)-1].ID
	if !again {
		if err := p.batches.RecordAgentFileInsert(projectID, last); err != nil {
			return false, fmt.Errorf("record the range of agent file batches: %w", err)
		}
	}

	units := make([]storage.AgentFileUnit, len(batches))
	for i, batch := range batches {
		units[i] = batch.Unit
	}
	if err := p.store.InsertAgentFiles(projectID, storage.AgentFileInsert{After: cursor, UpTo: last, Units: units}); err != nil {
		return false, fmt.Errorf("store agent session files: %w", err)
	}
	if err := p.batches.SetAgentFileCursor(projectID, last); err != nil {
		return false, fmt.Errorf("move agent file processing cursor: %w", err)
	}
	if p.stored != nil {
		p.stored(projectID)
	}
	return true, nil
}

func nextRange(batches []storage.AgentFileBatch, cursor, recorded uuid.UUID) (_ []storage.AgentFileBatch, again bool) {
	if bytes.Compare(recorded[:], cursor[:]) <= 0 {
		return batches, false
	}
	return upTo(batches, recorded), true
}

func upTo(batches []storage.AgentFileBatch, last uuid.UUID) []storage.AgentFileBatch {
	for i, batch := range batches {
		if bytes.Compare(batch.ID[:], last[:]) > 0 {
			return batches[:i]
		}
	}
	return batches
}

package storage

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/cockroachdb/pebble/v2"
	"github.com/google/uuid"
	"github.com/vmihailenco/msgpack/v5"
)

type AgentSession struct {
	UserID          int64  `msgpack:"user_id"`
	Harness         string `msgpack:"harness"`
	Repository      string `msgpack:"repository"`
	Folder          string `msgpack:"folder"`
	RunID           string `msgpack:"run_id"`
	Project         string `msgpack:"project"`
	ParentSessionID string `msgpack:"parent_session_id,omitempty"`
	Flags           uint8  `msgpack:"flags"`
}

const (
	AgentFlagCut     uint8 = 1
	AgentFlagTrimmed uint8 = 2
)

func AgentFlagNames(flags uint8) []string {
	names := []string{}
	if flags&AgentFlagCut != 0 {
		names = append(names, "cut")
	}
	if flags&AgentFlagTrimmed != 0 {
		names = append(names, "trimmed")
	}
	return names
}

type AgentFileUnit struct {
	SessionID   uuid.UUID    `msgpack:"session_id"`
	Path        string       `msgpack:"path"`
	Version     uint32       `msgpack:"version"`
	Offset      uint64       `msgpack:"offset"`
	ContentHash string       `msgpack:"content_hash"`
	Bytes       []byte       `msgpack:"bytes"`
	StoredAt    time.Time    `msgpack:"stored_at"`
	Session     AgentSession `msgpack:"session"`
	Size        uint64       `msgpack:"size,omitempty"`
	Flags       uint8        `msgpack:"flags,omitempty"`
}

func (u AgentFileUnit) End() uint64 {
	if u.Size > uint64(len(u.Bytes)) {
		return u.Offset + u.Size
	}
	return u.Offset + uint64(len(u.Bytes))
}

type AgentFileState struct {
	Path        string    `msgpack:"-"`
	Version     uint32    `msgpack:"version"`
	EndOffset   uint64    `msgpack:"end_offset"`
	ContentHash string    `msgpack:"content_hash"`
	Batch       uuid.UUID `msgpack:"batch"`
}

type AgentFileBatch struct {
	ID   uuid.UUID
	Unit AgentFileUnit
}

type AgentUploadConflict struct {
	Reason string
	State  AgentFileState
}

func (c *AgentUploadConflict) Error() string { return c.Reason }

var ErrAgentSessionOfAnotherPerson = errors.New("the Agent session is another person's")

var ErrAgentSessionOfAnotherRun = errors.New("the Agent session is not of this Run")

type AgentUpload struct {
	Unit      AgentFileUnit
	AnyPerson bool
}

var (
	agentFileBatchKeyspace    = append(eventKeyPrefix(0), "agentunits/"...)
	agentFileBatchKeyspaceEnd = append(eventKeyPrefix(0), "agentunits0"...)
)

func agentFileBatchPrefix(projectID uint32) []byte {
	return binary.BigEndian.AppendUint32(bytes.Clone(agentFileBatchKeyspace), projectID)
}

func agentFileBatchUpperBound(projectID uint32) []byte {
	if projectID == math.MaxUint32 {
		return agentFileBatchKeyspaceEnd
	}
	return agentFileBatchPrefix(projectID + 1)
}

func agentFileBatchKey(projectID uint32, batchID uuid.UUID) []byte {
	return append(agentFileBatchPrefix(projectID), batchID[:]...)
}

func agentFileStatePrefix(projectID uint32, sessionID uuid.UUID) []byte {
	key := binary.BigEndian.AppendUint32(append(eventKeyPrefix(0), "agentfile/"...), projectID)
	return append(key, sessionID[:]...)
}

func agentSessionKey(projectID uint32, sessionID uuid.UUID) []byte {
	key := binary.BigEndian.AppendUint32(append(eventKeyPrefix(0), "agentsession/"...), projectID)
	return append(key, sessionID[:]...)
}

func agentFileCursorKey(projectID uint32) []byte {
	return binary.BigEndian.AppendUint32(append(eventKeyPrefix(0), "agentcursor/"...), projectID)
}

func agentFileInsertKey(projectID uint32) []byte {
	return binary.BigEndian.AppendUint32(append(eventKeyPrefix(0), "agentinsert/"...), projectID)
}

func agentParseCursorKey(projectID uint32) []byte {
	return binary.BigEndian.AppendUint32(append(eventKeyPrefix(0), "agentparsecursor/"...), projectID)
}

func agentParseStateKey(projectID uint32) []byte {
	return binary.BigEndian.AppendUint32(append(eventKeyPrefix(0), "agentparsestate/"...), projectID)
}

func agentParseInsertKey(projectID uint32) []byte {
	return binary.BigEndian.AppendUint32(append(eventKeyPrefix(0), "agentparseinsert/"...), projectID)
}

func (w *PebbleWriter) AgentParseCursor(projectID uint32) (uuid.UUID, error) {
	return w.logBatchID(agentParseCursorKey(projectID))
}

func (w *PebbleWriter) SetAgentParseCursor(projectID uint32, cursor uuid.UUID, state []byte) error {
	batch := w.db.NewBatch()
	defer batch.Close()
	if err := batch.Set(agentParseCursorKey(projectID), cursor[:], nil); err != nil {
		return err
	}
	if len(state) == 0 {
		if err := batch.Delete(agentParseStateKey(projectID), nil); err != nil {
			return err
		}
	} else if err := batch.Set(agentParseStateKey(projectID), state, nil); err != nil {
		return err
	}
	return batch.Commit(pebble.NoSync)
}

func (w *PebbleWriter) AgentParseState(projectID uint32) ([]byte, error) {
	value, closer, err := w.db.Get(agentParseStateKey(projectID))
	if errors.Is(err, pebble.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer closer.Close()
	return bytes.Clone(value), nil
}

func (w *PebbleWriter) RecordAgentParseInsert(projectID uint32, upTo uuid.UUID) error {
	return w.db.Set(agentParseInsertKey(projectID), upTo[:], pebble.Sync)
}

func (w *PebbleWriter) RecordedAgentParseInsert(projectID uint32) (uuid.UUID, error) {
	return w.logBatchID(agentParseInsertKey(projectID))
}

const agentFileBatchFormat byte = 1

func (w *PebbleWriter) WriteAgentFileUnit(projectID uint32, upload AgentUpload) (state AgentFileState, stored bool, err error) {
	unit := upload.Unit
	encode := func() (*bytes.Buffer, error) {
		var buf bytes.Buffer
		buf.WriteByte(agentFileBatchFormat)
		if err := msgpack.NewEncoder(&buf).Encode(unit); err != nil {
			return nil, fmt.Errorf("encode agent file batch: %w", err)
		}
		return &buf, nil
	}
	buf, err := encode()
	if err != nil {
		return state, false, err
	}

	w.agentMu.Lock()
	defer w.agentMu.Unlock()
	session, known, err := w.agentSession(projectID, unit.SessionID)
	if err != nil {
		return state, false, err
	}
	if known && !upload.AnyPerson && session.UserID != unit.Session.UserID {
		return state, false, ErrAgentSessionOfAnotherPerson
	}
	if known && upload.AnyPerson && session.RunID != unit.Session.RunID {
		return state, false, ErrAgentSessionOfAnotherRun
	}
	stateKey := append(agentFileStatePrefix(projectID, unit.SessionID), unit.Path...)
	have, err := w.agentFileState(stateKey)
	if err != nil {
		return state, false, err
	}
	have.Path = unit.Path
	end := unit.End()
	whole := !strings.HasSuffix(unit.Path, ".jsonl")
	switch {
	case whole && have.Version > 0 && unit.ContentHash == have.ContentHash && unit.Version >= have.Version:
		return have, false, nil
	case whole && unit.Version == have.Version:
		return have, false, &AgentUploadConflict{State: have, Reason: fmt.Sprintf(
			"Another hash: the server has version %d of %s with the hash %s. Upload a changed file as version %d.",
			have.Version, unit.Path, have.ContentHash, have.Version+1)}
	case unit.Version > have.Version && unit.Offset == 0:
		state = AgentFileState{Path: unit.Path, Version: unit.Version, EndOffset: end, ContentHash: unit.ContentHash}
	case unit.Version > have.Version:
		return have, false, &AgentUploadConflict{State: have, Reason: fmt.Sprintf(
			"The server has no version %d of %s yet: a new version starts at offset 0, not %d.", unit.Version, unit.Path, unit.Offset)}
	case unit.Version < have.Version:
		return have, false, &AgentUploadConflict{State: have, Reason: fmt.Sprintf(
			"The server has version %d of %s, which is newer than version %d.", have.Version, unit.Path, unit.Version)}
	case end <= have.EndOffset:
		return have, false, nil
	case unit.Offset > have.EndOffset:
		return have, false, &AgentUploadConflict{State: have, Reason: fmt.Sprintf(
			"A gap: the server has version %d of %s up to offset %d, and this upload starts at offset %d. Upload from offset %d.",
			have.Version, unit.Path, have.EndOffset, unit.Offset, have.EndOffset)}
	case unit.Offset < have.EndOffset:
		return have, false, &AgentUploadConflict{State: have, Reason: fmt.Sprintf(
			"An overlap: the server has version %d of %s up to offset %d, and this upload starts at offset %d and ends at %d. Upload from offset %d.",
			have.Version, unit.Path, have.EndOffset, unit.Offset, end, have.EndOffset)}
	default:
		state = AgentFileState{Path: unit.Path, Version: have.Version, EndOffset: end, ContentHash: unit.ContentHash}
	}
	if !whole && have.Version > 0 && unit.Version > have.Version && unit.Flags&AgentFlagTrimmed == 0 {
		unit.Flags |= AgentFlagTrimmed
		if buf, err = encode(); err != nil {
			return have, false, err
		}
	}
	batch := w.db.NewBatch()
	defer batch.Close()
	if !known {
		session = unit.Session
		session.Flags = 0
	}
	newParent := known && session.ParentSessionID == "" && unit.Session.ParentSessionID != ""
	if newParent {
		session.ParentSessionID = unit.Session.ParentSessionID
	}
	if flags := session.Flags | unit.Flags; !known || newParent || flags != session.Flags {
		session.Flags = flags
		encodedSession, err := msgpack.Marshal(session)
		if err != nil {
			return have, false, fmt.Errorf("encode agent session: %w", err)
		}
		if err := batch.Set(agentSessionKey(projectID, unit.SessionID), encodedSession, nil); err != nil {
			return have, false, err
		}
	}

	w.mu.Lock()
	defer w.mu.Unlock()
	if w.stopped {
		return have, false, ErrShuttingDown
	}
	batchID, err := newLogBatchID(unit.StoredAt)
	if err != nil {
		return have, false, fmt.Errorf("generate agent file batch id: %w", err)
	}
	if bytes.Compare(batchID[:], w.logBatchFloor[:]) <= 0 {
		batchID = nextLogBatchID(w.logBatchFloor)
	}
	if err := batch.Set(agentFileBatchKey(projectID, batchID), buf.Bytes(), nil); err != nil {
		return have, false, err
	}
	state.Batch = batchID
	encodedState, err := msgpack.Marshal(state)
	if err != nil {
		return have, false, fmt.Errorf("encode agent file state: %w", err)
	}
	if err := batch.Set(stateKey, encodedState, nil); err != nil {
		return have, false, err
	}
	if err := batch.Commit(pebble.NoSync); err != nil {
		return have, false, err
	}
	w.logBatchFloor = batchID
	return state, true, nil
}

func (w *PebbleWriter) agentSession(projectID uint32, sessionID uuid.UUID) (AgentSession, bool, error) {
	var session AgentSession
	value, err := w.get(agentSessionKey(projectID, sessionID))
	if err != nil || value == nil {
		return session, false, err
	}
	if err := msgpack.Unmarshal(value, &session); err != nil {
		return session, false, fmt.Errorf("agent session %s: %w", sessionID, err)
	}
	return session, true, nil
}

func (w *PebbleWriter) agentFileState(key []byte) (AgentFileState, error) {
	var state AgentFileState
	value, err := w.get(key)
	if err != nil || value == nil {
		return state, err
	}
	if err := msgpack.Unmarshal(value, &state); err != nil {
		return state, fmt.Errorf("agent file state %x: %w", key, err)
	}
	return state, nil
}

func (w *PebbleWriter) AgentSessionFiles(projectID uint32, sessionID uuid.UUID) (session AgentSession, known bool, files []AgentFileState, err error) {
	session, known, err = w.agentSession(projectID, sessionID)
	if err != nil || !known {
		return session, known, nil, err
	}
	prefix := agentFileStatePrefix(projectID, sessionID)
	upper := append(bytes.Clone(prefix), 0xff)
	iter, err := w.db.NewIter(&pebble.IterOptions{LowerBound: prefix, UpperBound: upper})
	if err != nil {
		return session, known, nil, err
	}
	defer iter.Close()
	files = []AgentFileState{}
	for valid := iter.First(); valid; valid = iter.Next() {
		var state AgentFileState
		if err := msgpack.Unmarshal(iter.Value(), &state); err != nil {
			return session, known, nil, fmt.Errorf("agent file state %x: %w", iter.Key(), err)
		}
		state.Path = string(iter.Key()[len(prefix):])
		files = append(files, state)
	}
	return session, known, files, iter.Error()
}

func (w *PebbleWriter) AgentFilesInserted(projectID uint32, files []AgentFileState) (bool, error) {
	cursor, err := w.AgentFileCursor(projectID)
	if err != nil {
		return false, err
	}
	return cursorPassed(cursor, files), nil
}

func (w *PebbleWriter) AgentFilesParsed(projectID uint32, files []AgentFileState) (bool, error) {
	cursor, err := w.AgentParseCursor(projectID)
	if err != nil {
		return false, err
	}
	return cursorPassed(cursor, files), nil
}

func cursorPassed(cursor uuid.UUID, files []AgentFileState) bool {
	for _, f := range files {
		if bytes.Compare(f.Batch[:], cursor[:]) > 0 {
			return false
		}
	}
	return true
}

func (w *PebbleWriter) AgentFileBatchesAfter(projectID uint32, after uuid.UUID, maxBytes int) ([]AgentFileBatch, error) {
	lower := agentFileBatchPrefix(projectID)
	if after != uuid.Nil {
		lower = append(agentFileBatchKey(projectID, after), 0)
	}
	iter, err := w.db.NewIter(&pebble.IterOptions{LowerBound: lower, UpperBound: agentFileBatchUpperBound(projectID)})
	if err != nil {
		return nil, err
	}
	defer iter.Close()
	var batches []AgentFileBatch
	size := 0
	for valid := iter.First(); valid && size < maxBytes; valid = iter.Next() {
		key := iter.Key()
		batchID, err := uuid.FromBytes(key[len(key)-16:])
		if err != nil {
			return nil, fmt.Errorf("agent file batch key %x: %w", key, err)
		}
		value := iter.Value()
		if len(value) == 0 || value[0] != agentFileBatchFormat {
			return nil, fmt.Errorf("agent file batch %x: unknown format", key)
		}
		batch := AgentFileBatch{ID: batchID}
		if err := msgpack.Unmarshal(value[1:], &batch.Unit); err != nil {
			return nil, fmt.Errorf("agent file batch %x: %w", key, err)
		}
		batches = append(batches, batch)
		size += len(value)
	}
	return batches, iter.Error()
}

func (w *PebbleWriter) DeleteAgentFileBatchesUpTo(projectID uint32, upTo uuid.UUID) error {
	return w.db.DeleteRange(agentFileBatchPrefix(projectID), append(agentFileBatchKey(projectID, upTo), 0), pebble.NoSync)
}

func (w *PebbleWriter) ProjectsWithAgentFileBatches() ([]uint32, error) {
	iter, err := w.db.NewIter(&pebble.IterOptions{LowerBound: agentFileBatchKeyspace, UpperBound: agentFileBatchKeyspaceEnd})
	if err != nil {
		return nil, err
	}
	defer iter.Close()
	var projects []uint32
	for valid := iter.First(); valid; {
		projectID := binary.BigEndian.Uint32(iter.Key()[len(agentFileBatchKeyspace):])
		projects = append(projects, projectID)
		valid = iter.SeekGE(agentFileBatchUpperBound(projectID))
	}
	return projects, iter.Error()
}

func (w *PebbleWriter) AgentFileCursor(projectID uint32) (uuid.UUID, error) {
	return w.logBatchID(agentFileCursorKey(projectID))
}

func (w *PebbleWriter) SetAgentFileCursor(projectID uint32, cursor uuid.UUID) error {
	return w.db.Set(agentFileCursorKey(projectID), cursor[:], pebble.NoSync)
}

func (w *PebbleWriter) RecordAgentFileInsert(projectID uint32, upTo uuid.UUID) error {
	return w.db.Set(agentFileInsertKey(projectID), upTo[:], pebble.Sync)
}

func (w *PebbleWriter) RecordedAgentFileInsert(projectID uint32) (uuid.UUID, error) {
	return w.logBatchID(agentFileInsertKey(projectID))
}

func (w *PebbleWriter) LogIngestCursor(projectID uint32) (uuid.UUID, error) {
	logs, err := w.LogProcessingCursor(projectID)
	if err != nil {
		return uuid.Nil, err
	}
	firstLogBatch, logsWait, err := w.firstBatchAfter(logBatchPrefix(projectID), logBatchUpperBound(projectID), logs)
	if err != nil {
		return uuid.Nil, err
	}
	parse, err := w.AgentParseCursor(projectID)
	if err != nil {
		return uuid.Nil, err
	}
	firstAgentBatch, parseWaits, err := w.firstBatchAfter(agentFileBatchPrefix(projectID), agentFileBatchUpperBound(projectID), parse)
	if err != nil {
		return uuid.Nil, err
	}
	cursor := uuid.Nil
	if !parseWaits || bytes.Compare(logs[:], firstAgentBatch[:]) < 0 {
		cursor = logs
	}
	if (!logsWait || bytes.Compare(parse[:], firstLogBatch[:]) < 0) && bytes.Compare(parse[:], cursor[:]) > 0 {
		cursor = parse
	}
	return cursor, nil
}

func (w *PebbleWriter) firstBatchAfter(prefix, upper []byte, after uuid.UUID) (uuid.UUID, bool, error) {
	lower := prefix
	if after != uuid.Nil {
		lower = append(append(bytes.Clone(prefix), after[:]...), 0)
	}
	iter, err := w.db.NewIter(&pebble.IterOptions{LowerBound: lower, UpperBound: upper})
	if err != nil {
		return uuid.Nil, false, err
	}
	defer iter.Close()
	if !iter.First() {
		return uuid.Nil, false, iter.Error()
	}
	key := iter.Key()
	id, err := uuid.FromBytes(key[len(key)-16:])
	if err != nil {
		return uuid.Nil, false, fmt.Errorf("batch key %x: %w", key, err)
	}
	return id, true, nil
}

package storage

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"math"
	"time"

	"github.com/cockroachdb/pebble/v2"
	"github.com/google/uuid"
	"github.com/solidtrace/event_store/models"
	"github.com/vmihailenco/msgpack/v5"
)

type LogBatch struct {
	ID   uuid.UUID
	Logs []models.Log
}

var logBatchKeyspace = append(eventKeyPrefix(0), "logs/"...)

var logBatchKeyspaceEnd = append(eventKeyPrefix(0), "logs0"...)

func logBatchPrefix(projectID uint32) []byte {
	return binary.BigEndian.AppendUint32(bytes.Clone(logBatchKeyspace), projectID)
}

func logBatchUpperBound(projectID uint32) []byte {
	if projectID == math.MaxUint32 {
		return logBatchKeyspaceEnd
	}
	return logBatchPrefix(projectID + 1)
}

func logBatchKey(projectID uint32, batchID uuid.UUID) []byte {
	return append(logBatchPrefix(projectID), batchID[:]...)
}

func (w *PebbleWriter) WriteLogBatch(projectID uint32, logs []models.Log, receivedAt time.Time) error {
	value, err := encodeLogBatch(logs)
	if err != nil {
		return fmt.Errorf("encode log batch: %w", err)
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	if w.stopped {
		return ErrShuttingDown
	}

	batchID, err := newLogBatchID(receivedAt)
	if err != nil {
		return fmt.Errorf("generate log batch id: %w", err)
	}
	if bytes.Compare(batchID[:], w.logBatchFloor[:]) <= 0 {
		batchID = nextLogBatchID(w.logBatchFloor)
	}
	w.logBatchFloor = batchID

	return w.db.Set(logBatchKey(projectID, batchID), value, pebble.NoSync)
}

func newLogBatchID(at time.Time) (uuid.UUID, error) {
	var id uuid.UUID
	if _, err := rand.Read(id[:]); err != nil {
		return uuid.Nil, err
	}
	var ms [8]byte
	binary.BigEndian.PutUint64(ms[:], uint64(at.UnixMilli()))
	copy(id[:6], ms[2:])
	id[6] = 0x70 | id[6]&0x0f // version 7
	id[8] = 0x80 | id[8]&0x3f // RFC 9562 variant
	return id, nil
}

func nextLogBatchID(id uuid.UUID) uuid.UUID {
	for i := 15; i > 8; i-- {
		if id[i]++; id[i] != 0 {
			return id
		}
	}
	id[8] = 0x80 | (id[8]+1)&0x3f
	return id
}

func (w *PebbleWriter) keepBatchIDsAbove(id uuid.UUID) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if bytes.Compare(id[:], w.logBatchFloor[:]) > 0 {
		w.logBatchFloor = id
	}
}

func (w *PebbleWriter) keepBatchIDsAboveBatchesAndCursors() error {
	for _, keyspace := range [][2][]byte{
		{logBatchKeyspace, logBatchKeyspaceEnd},
		{transactionBatchKeyspace, transactionBatchKeyspaceEnd},
		{agentFileBatchKeyspace, agentFileBatchKeyspaceEnd},
	} {
		if err := w.keepBatchIDsAboveNewestBatches(keyspace[0], keyspace[1]); err != nil {
			return err
		}
	}
	for _, cursors := range []string{"logcursor", "txncursor", "agentcursor"} {
		if err := w.keepBatchIDsAboveCursors(cursors); err != nil {
			return err
		}
	}
	return nil
}

func (w *PebbleWriter) keepBatchIDsAboveNewestBatches(lower, upper []byte) error {
	iter, err := w.db.NewIter(&pebble.IterOptions{LowerBound: lower, UpperBound: upper})
	if err != nil {
		return err
	}
	defer iter.Close()
	for valid := iter.Last(); valid; {
		key := iter.Key()
		batchID, err := uuid.FromBytes(key[len(key)-16:])
		if err != nil {
			return fmt.Errorf("batch key %x: %w", key, err)
		}
		w.keepBatchIDsAbove(batchID)
		projectStart := binary.BigEndian.AppendUint32(bytes.Clone(lower), binary.BigEndian.Uint32(key[len(lower):]))
		valid = iter.SeekLT(projectStart)
	}
	return iter.Error()
}

func (w *PebbleWriter) keepBatchIDsAboveCursors(name string) error {
	iter, err := w.db.NewIter(&pebble.IterOptions{
		LowerBound: append(eventKeyPrefix(0), name+"/"...),
		UpperBound: append(eventKeyPrefix(0), name+"0"...),
	})
	if err != nil {
		return err
	}
	defer iter.Close()
	for valid := iter.First(); valid; valid = iter.Next() {
		cursor, err := uuid.FromBytes(iter.Value())
		if err != nil {
			return fmt.Errorf("%s %x: %w", name, iter.Key(), err)
		}
		w.keepBatchIDsAbove(cursor)
	}
	return iter.Error()
}

func (w *PebbleWriter) LogBatchesAfter(projectID uint32, after uuid.UUID, maxLogs int) ([]LogBatch, error) {
	lower := logBatchPrefix(projectID)
	if after != uuid.Nil {
		lower = append(logBatchKey(projectID, after), 0)
	}
	iter, err := w.db.NewIter(&pebble.IterOptions{LowerBound: lower, UpperBound: logBatchUpperBound(projectID)})
	if err != nil {
		return nil, err
	}
	defer iter.Close()

	var batches []LogBatch
	logs := 0
	for valid := iter.First(); valid && logs < maxLogs; valid = iter.Next() {
		key := iter.Key()
		batchID, err := logBatchKeyID(key)
		if err != nil {
			return nil, err
		}
		batch, err := decodeLogBatch(iter.Value())
		if err != nil {
			return nil, fmt.Errorf("log batch %x: %w", key, err)
		}
		batches = append(batches, LogBatch{ID: batchID, Logs: batch})
		logs += len(batch)
	}
	return batches, iter.Error()
}

func (w *PebbleWriter) DeleteLogBatchesUpTo(projectID uint32, upTo uuid.UUID) error {
	return w.db.DeleteRange(logBatchPrefix(projectID), append(logBatchKey(projectID, upTo), 0), pebble.NoSync)
}

func (w *PebbleWriter) ProjectsWithLogBatches() ([]uint32, error) {
	oldest, err := w.OldestLogBatches()
	projects := make([]uint32, len(oldest))
	for i, batch := range oldest {
		projects[i] = batch.ProjectID
	}
	return projects, err
}

type OldestLogBatch struct {
	ProjectID uint32
	BatchID   uuid.UUID
}

func (w *PebbleWriter) OldestLogBatches() ([]OldestLogBatch, error) {
	iter, err := w.db.NewIter(&pebble.IterOptions{LowerBound: logBatchKeyspace, UpperBound: logBatchKeyspaceEnd})
	if err != nil {
		return nil, err
	}
	defer iter.Close()

	var oldest []OldestLogBatch
	for valid := iter.First(); valid; {
		key := iter.Key()
		projectID := binary.BigEndian.Uint32(key[len(logBatchKeyspace):])
		batchID, err := logBatchKeyID(key)
		if err != nil {
			return nil, err
		}
		oldest = append(oldest, OldestLogBatch{projectID, batchID})
		valid = iter.SeekGE(logBatchUpperBound(projectID))
	}
	return oldest, iter.Error()
}

func (w *PebbleWriter) OldestWaitingLogBatch(projectID uint32) (uuid.UUID, bool, error) {
	cursor, err := w.LogProcessingCursor(projectID)
	if err != nil {
		return uuid.Nil, false, err
	}
	lower := logBatchPrefix(projectID)
	if cursor != uuid.Nil {
		lower = append(logBatchKey(projectID, cursor), 0)
	}
	iter, err := w.db.NewIter(&pebble.IterOptions{LowerBound: lower, UpperBound: logBatchUpperBound(projectID)})
	if err != nil {
		return uuid.Nil, false, err
	}
	defer iter.Close()
	if !iter.First() {
		return uuid.Nil, false, iter.Error()
	}
	batchID, err := logBatchKeyID(iter.Key())
	if err != nil {
		return uuid.Nil, false, err
	}
	return batchID, true, nil
}

func logBatchKeyID(key []byte) (uuid.UUID, error) {
	batchID, err := uuid.FromBytes(key[len(key)-16:])
	if err != nil {
		return uuid.Nil, fmt.Errorf("log batch key %x: %w", key, err)
	}
	return batchID, nil
}

func logProcessingCursorKey(projectID uint32) []byte {
	return binary.BigEndian.AppendUint32(append(eventKeyPrefix(0), "logcursor/"...), projectID)
}

func logInsertKey(projectID uint32) []byte {
	return binary.BigEndian.AppendUint32(append(eventKeyPrefix(0), "loginsert/"...), projectID)
}

var ingestBeatKey = append(eventKeyPrefix(0), "ingestbeat"...)

func (w *PebbleWriter) WriteIngestBeat(at time.Time) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.stopped {
		return ErrShuttingDown
	}
	return w.db.Set(ingestBeatKey, binary.BigEndian.AppendUint64(nil, uint64(at.UnixMilli())), pebble.NoSync)
}

func (w *PebbleWriter) LastIngestBeat() (time.Time, bool, error) {
	value, err := w.get(ingestBeatKey)
	if err != nil || value == nil {
		return time.Time{}, false, err
	}
	if len(value) != 8 {
		return time.Time{}, false, fmt.Errorf("ingest heartbeat %x is not 8 bytes", value)
	}
	return time.UnixMilli(int64(binary.BigEndian.Uint64(value))), true, nil
}

func (w *PebbleWriter) LogProcessingCursor(projectID uint32) (uuid.UUID, error) {
	return w.logBatchID(logProcessingCursorKey(projectID))
}

func (w *PebbleWriter) SetLogProcessingCursor(projectID uint32, cursor uuid.UUID) error {
	return w.db.Set(logProcessingCursorKey(projectID), cursor[:], pebble.NoSync)
}

func (w *PebbleWriter) SetLogProcessingCursors(cursors map[uint32]uuid.UUID) error {
	batch := w.db.NewBatch()
	defer batch.Close()
	for projectID, cursor := range cursors {
		w.keepBatchIDsAbove(cursor)
		if err := batch.Set(logProcessingCursorKey(projectID), cursor[:], nil); err != nil {
			return err
		}
	}
	return batch.Commit(pebble.Sync)
}

func (w *PebbleWriter) RecordLogInsert(projectID uint32, upTo uuid.UUID) error {
	return w.db.Set(logInsertKey(projectID), upTo[:], pebble.Sync)
}

func (w *PebbleWriter) RecordedLogInsert(projectID uint32) (uuid.UUID, error) {
	return w.logBatchID(logInsertKey(projectID))
}

func (w *PebbleWriter) logBatchID(key []byte) (uuid.UUID, error) {
	value, err := w.get(key)
	if err != nil || value == nil {
		return uuid.Nil, err
	}
	id, err := uuid.FromBytes(value)
	if err != nil {
		return uuid.Nil, fmt.Errorf("log batch id at %x: %w", key, err)
	}
	return id, nil
}

const LogProcessingLag = time.Minute

func LogBatchWrittenAt(batchID uuid.UUID) time.Time {
	return time.Unix(batchID.Time().UnixTime())
}

const logBatchFormat byte = 1

func encodeLogBatch(logs []models.Log) ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteByte(logBatchFormat)
	if err := msgpack.NewEncoder(&buf).Encode(logs); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func decodeLogBatch(value []byte) ([]models.Log, error) {
	if len(value) == 0 || value[0] != logBatchFormat {
		return nil, fmt.Errorf("unknown log batch format")
	}
	var logs []models.Log
	if err := msgpack.Unmarshal(value[1:], &logs); err != nil {
		return nil, err
	}
	for i := range logs {
		// msgpack decodes times in the local zone.
		logs[i].Time = logs[i].Time.UTC()
	}
	return logs, nil
}

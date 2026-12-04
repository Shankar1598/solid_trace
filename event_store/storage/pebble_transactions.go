package storage

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"time"

	"github.com/cockroachdb/pebble/v2"
	"github.com/google/uuid"
	"github.com/solidtrace/event_store/models"
	"github.com/vmihailenco/msgpack/v5"
)

type TransactionBatch struct {
	ID           uuid.UUID
	Transactions []models.Transaction
}

var (
	transactionBatchKeyspace    = append(eventKeyPrefix(0), "txns/"...)
	transactionBatchKeyspaceEnd = append(eventKeyPrefix(0), "txns0"...)
)

func transactionBatchPrefix(projectID uint32) []byte {
	return binary.BigEndian.AppendUint32(bytes.Clone(transactionBatchKeyspace), projectID)
}

func transactionBatchUpperBound(projectID uint32) []byte {
	if projectID == math.MaxUint32 {
		return transactionBatchKeyspaceEnd
	}
	return transactionBatchPrefix(projectID + 1)
}

func transactionBatchKey(projectID uint32, batchID uuid.UUID) []byte {
	return append(transactionBatchPrefix(projectID), batchID[:]...)
}

func (w *PebbleWriter) WriteTransactionBatch(projectID uint32, transactions []models.Transaction, receivedAt time.Time) error {
	var buf bytes.Buffer
	buf.WriteByte(transactionBatchFormat)
	if err := msgpack.NewEncoder(&buf).Encode(transactions); err != nil {
		return fmt.Errorf("encode transaction batch: %w", err)
	}

	w.mu.Lock()
	defer w.mu.Unlock()
	if w.stopped {
		return ErrShuttingDown
	}
	batchID, err := newLogBatchID(receivedAt)
	if err != nil {
		return fmt.Errorf("generate transaction batch id: %w", err)
	}
	if bytes.Compare(batchID[:], w.logBatchFloor[:]) <= 0 {
		batchID = nextLogBatchID(w.logBatchFloor)
	}
	w.logBatchFloor = batchID
	return w.db.Set(transactionBatchKey(projectID, batchID), buf.Bytes(), pebble.NoSync)
}

func (w *PebbleWriter) TransactionBatchesAfter(projectID uint32, after uuid.UUID, maxBytes int) ([]TransactionBatch, error) {
	lower := transactionBatchPrefix(projectID)
	if after != uuid.Nil {
		lower = justAfter(transactionBatchKey(projectID, after))
	}
	iter, err := w.db.NewIter(&pebble.IterOptions{LowerBound: lower, UpperBound: transactionBatchUpperBound(projectID)})
	if err != nil {
		return nil, err
	}
	defer iter.Close()

	var batches []TransactionBatch
	size := 0
	for valid := iter.First(); valid && size < maxBytes; valid = iter.Next() {
		key := iter.Key()
		batchID, err := uuid.FromBytes(key[len(key)-16:])
		if err != nil {
			return nil, fmt.Errorf("transaction batch key %x: %w", key, err)
		}
		value := iter.Value()
		if len(value) == 0 || value[0] != transactionBatchFormat {
			return nil, fmt.Errorf("transaction batch %x: unknown format", key)
		}
		var transactions []models.Transaction
		if err := msgpack.Unmarshal(value[1:], &transactions); err != nil {
			return nil, fmt.Errorf("transaction batch %x: %w", key, err)
		}
		batches = append(batches, TransactionBatch{ID: batchID, Transactions: transactions})
		size += len(value)
	}
	return batches, iter.Error()
}

func (w *PebbleWriter) DeleteTransactionBatchesUpTo(projectID uint32, upTo uuid.UUID) error {
	return w.db.DeleteRange(transactionBatchPrefix(projectID), justAfter(transactionBatchKey(projectID, upTo)), pebble.NoSync)
}

func (w *PebbleWriter) ProjectsWithTransactionBatches() ([]uint32, error) {
	iter, err := w.db.NewIter(&pebble.IterOptions{LowerBound: transactionBatchKeyspace, UpperBound: transactionBatchKeyspaceEnd})
	if err != nil {
		return nil, err
	}
	defer iter.Close()
	var projects []uint32
	for valid := iter.First(); valid; {
		projectID := binary.BigEndian.Uint32(iter.Key()[len(transactionBatchKeyspace):])
		projects = append(projects, projectID)
		valid = iter.SeekGE(transactionBatchUpperBound(projectID))
	}
	return projects, iter.Error()
}

func spanProcessingCursorKey(projectID uint32) []byte {
	return binary.BigEndian.AppendUint32(append(eventKeyPrefix(0), "txncursor/"...), projectID)
}

func spanInsertKey(projectID uint32) []byte {
	return binary.BigEndian.AppendUint32(append(eventKeyPrefix(0), "txninsert/"...), projectID)
}

func (w *PebbleWriter) SpanProcessingCursor(projectID uint32) (uuid.UUID, error) {
	return w.logBatchID(spanProcessingCursorKey(projectID))
}

func (w *PebbleWriter) SetSpanProcessingCursor(projectID uint32, cursor uuid.UUID) error {
	return w.db.Set(spanProcessingCursorKey(projectID), cursor[:], pebble.NoSync)
}

func (w *PebbleWriter) RecordSpanInsert(projectID uint32, upTo uuid.UUID) error {
	return w.db.Set(spanInsertKey(projectID), upTo[:], pebble.Sync)
}

func (w *PebbleWriter) RecordedSpanInsert(projectID uint32) (uuid.UUID, error) {
	return w.logBatchID(spanInsertKey(projectID))
}

const transactionBatchFormat byte = 1

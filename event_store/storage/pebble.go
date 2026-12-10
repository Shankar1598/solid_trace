package storage

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"os"
	"sync"
	"time"

	"github.com/cockroachdb/pebble/v2"
	"github.com/cockroachdb/pebble/v2/objstorage/remote"
	"github.com/cockroachdb/pebble/v2/vfs"
	"github.com/google/uuid"
	"github.com/solidtrace/event_store/config"
	"github.com/solidtrace/event_store/models"
)

var ErrShuttingDown = errors.New("event writer is shutting down")

type PebbleWriter struct {
	db *pebble.DB

	mu            sync.Mutex
	stopped       bool
	logBatchFloor uuid.UUID
	agentMu       sync.Mutex
	seen          waitingSeen
}

func NewPebbleWriter(cfg *config.Config) (*PebbleWriter, error) {
	if err := os.MkdirAll(cfg.PebblePath, 0755); err != nil {
		return nil, err
	}

	opts := &pebble.Options{
		// Pebble's format ratchet is one-way.
		FormatMajorVersion:    pebble.FormatValueSeparation,
		MemTableSize:          64 << 20,
		LBaseMaxBytes:         64 << 20,
		L0CompactionThreshold: 4,
		L0StopWritesThreshold: 12,
	}
	opts.ApplyCompressionSettings(func() pebble.DBCompressionSettings { return pebble.DBCompressionBalanced })

	if len(cfg.StorageTiers) > 0 {
		factoryMap := make(map[remote.Locator]remote.Storage)
		var mainLocator remote.Locator
		var strategy remote.CreateOnSharedStrategy

		for _, tier := range cfg.StorageTiers {
			var remoteStore remote.Storage
			var err error

			switch tier.Kind {
			case "s3":
				remoteStore, err = NewS3Storage(context.Background(), tier.Bucket, tier.Prefix, tier.Endpoint)
			case "gcs":
				remoteStore, err = NewGCSStorage(context.Background(), tier.Bucket, tier.Prefix)
			case "local":
				remoteStore = remote.NewLocalFS(tier.Bucket, vfs.Default)
			default:
				return nil, fmt.Errorf("unknown storage tier kind: %s", tier.Kind)
			}

			if err != nil {
				return nil, err
			}

			loc := remote.Locator(tier.Locator)
			factoryMap[loc] = remoteStore

			if mainLocator == "" {
				mainLocator = loc
				if tier.Level > 0 {
					strategy = remote.CreateOnSharedLower // For L5 and L6
				} else {
					strategy = remote.CreateOnSharedAll
				}
			}
		}

		opts.Experimental.RemoteStorage = remote.MakeSimpleFactory(factoryMap)
		opts.Experimental.CreateOnShared = strategy
		opts.Experimental.CreateOnSharedLocator = mainLocator
	}

	db, err := pebble.Open(cfg.PebblePath, opts)
	if err != nil {
		return nil, err
	}

	if len(cfg.StorageTiers) > 0 {
		// Pebble needs a creator ID to enable remote storage.
		if err := db.SetCreatorID(1); err != nil {
			db.Close()
			return nil, err
		}
	}

	w := &PebbleWriter{db: db}
	if err := w.keepBatchIDsAboveBatchesAndCursors(); err != nil {
		db.Close()
		return nil, fmt.Errorf("read newest batches and Processing cursors: %w", err)
	}
	return w, nil
}

func (w *PebbleWriter) WriteEvent(event *models.Event) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	if w.stopped {
		return ErrShuttingDown
	}

	eventUUID, err := uuid.NewV7()
	if err != nil {
		return fmt.Errorf("generate event uuid: %w", err)
	}
	event.EventUUID = eventUUID.String()

	batch := w.db.NewBatch()
	defer batch.Close()
	if err := batch.Set(KeyForEvent(event.ProjectID, event.EventUUID), event.RawJSON, nil); err != nil {
		return err
	}

	// A NoSync write survives a process crash in the page cache. A power loss
	// or kernel crash can lose the last few ms.
	return batch.Commit(pebble.NoSync)
}

func (w *PebbleWriter) StopWrites() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.stopped = true
}

func (w *PebbleWriter) GetEvent(key []byte) ([]byte, error) {
	return w.get(key)
}

func (w *PebbleWriter) get(key []byte) ([]byte, error) {
	val, closer, err := w.db.Get(key)
	if err == pebble.ErrNotFound {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer closer.Close()

	data := make([]byte, len(val))
	copy(data, val)
	return data, nil
}

func (w *PebbleWriter) Close() {
	w.StopWrites()
	w.db.Close()
}

func (w *PebbleWriter) Ping() error {
	_, closer, err := w.db.Get([]byte("__health_check__"))
	if err == pebble.ErrNotFound {
		return nil
	}
	if err != nil {
		return err
	}
	closer.Close()
	return nil
}

func eventKeyPrefix(projectID uint32) []byte {
	return binary.BigEndian.AppendUint32(make([]byte, 0, 4), projectID)
}

func justAfter(key []byte) []byte {
	return append(key, 0)
}

func eventKeyUpperBound(projectID uint32) []byte {
	if projectID == math.MaxUint32 {
		return nil
	}
	return eventKeyPrefix(projectID + 1)
}

func (w *PebbleWriter) EventsAfter(projectID uint32, afterUUID string, limit int) ([]models.Event, error) {
	lower := eventKeyPrefix(projectID)
	if afterUUID != "" {
		lower = justAfter(KeyForEvent(projectID, afterUUID))
	}
	iter, err := w.db.NewIter(&pebble.IterOptions{LowerBound: lower, UpperBound: eventKeyUpperBound(projectID)})
	if err != nil {
		return nil, err
	}
	defer iter.Close()

	var events []models.Event
	for valid := iter.First(); valid && len(events) < limit; valid = iter.Next() {
		key := iter.Key()
		eventUUID, err := uuid.FromBytes(key[4:])
		if err != nil {
			return nil, fmt.Errorf("event key %x: %w", key, err)
		}
		events = append(events, models.Event{
			ProjectID: projectID,
			EventUUID: eventUUID.String(),
			RawJSON:   bytes.Clone(iter.Value()),
		})
	}
	return events, iter.Error()
}

func (w *PebbleWriter) ProjectsWithEvents() ([]uint32, error) {
	iter, err := w.db.NewIter(&pebble.IterOptions{LowerBound: eventKeyPrefix(1)})
	if err != nil {
		return nil, err
	}
	defer iter.Close()

	var projects []uint32
	for valid := iter.First(); valid; {
		projectID := binary.BigEndian.Uint32(iter.Key()[:4])
		projects = append(projects, projectID)
		upper := eventKeyUpperBound(projectID)
		if upper == nil {
			break
		}
		valid = iter.SeekGE(upper)
	}
	return projects, iter.Error()
}

func processingCursorKey(projectID uint32) []byte {
	key := append(eventKeyPrefix(0), "cursor/"...)
	return binary.BigEndian.AppendUint32(key, projectID)
}

func (w *PebbleWriter) ProcessingCursor(projectID uint32) (string, error) {
	value, err := w.get(processingCursorKey(projectID))
	if err != nil || value == nil {
		return "", err
	}
	cursor, err := uuid.FromBytes(value)
	if err != nil {
		return "", fmt.Errorf("processing cursor of project %d: %w", projectID, err)
	}
	return cursor.String(), nil
}

func (w *PebbleWriter) SetProcessingCursor(projectID uint32, eventUUID string) error {
	cursor, err := uuid.Parse(eventUUID)
	if err != nil {
		return err
	}
	batch := w.db.NewBatch()
	defer batch.Close()
	if err := batch.Set(processingCursorKey(projectID), cursor[:], nil); err != nil {
		return err
	}
	if err := batch.Delete(eventRangeKey(projectID), nil); err != nil {
		return err
	}
	return batch.Commit(pebble.NoSync)
}

func eventRangeKey(projectID uint32) []byte {
	key := append(eventKeyPrefix(0), "eventrange/"...)
	return binary.BigEndian.AppendUint32(key, projectID)
}

func (w *PebbleWriter) RecordEventRange(r EventRange) error {
	through, err := uuid.Parse(r.Through)
	if err != nil {
		return err
	}
	value := through[:]
	if r.After != "" {
		after, err := uuid.Parse(r.After)
		if err != nil {
			return err
		}
		value = append(value, after[:]...)
	}
	return w.db.Set(eventRangeKey(r.ProjectID), value, pebble.Sync)
}

func (w *PebbleWriter) RecordedEventRange(projectID uint32) (EventRange, bool, error) {
	value, err := w.get(eventRangeKey(projectID))
	if err != nil || value == nil {
		return EventRange{}, false, err
	}
	r := EventRange{ProjectID: projectID}
	if len(value) != 16 && len(value) != 32 {
		return EventRange{}, false, fmt.Errorf("event range of project %d: %d bytes", projectID, len(value))
	}
	r.Through = uuid.UUID(value[:16]).String()
	if len(value) == 32 {
		r.After = uuid.UUID(value[16:]).String()
	}
	return r, true, nil
}

func (w *PebbleWriter) DeleteProjectEvents(projectID uint32) error {
	if projectID == 0 {
		return errors.New("project id 0 holds processing cursors, not Events")
	}
	upper := eventKeyUpperBound(projectID)
	if upper == nil {
		upper = append(eventKeyPrefix(projectID), bytes.Repeat([]byte{0xff}, 17)...)
	}
	batch := w.db.NewBatch()
	defer batch.Close()
	if err := batch.DeleteRange(eventKeyPrefix(projectID), upper, nil); err != nil {
		return err
	}
	if err := batch.Delete(processingCursorKey(projectID), nil); err != nil {
		return err
	}
	if err := batch.Delete(eventRangeKey(projectID), nil); err != nil {
		return err
	}
	return batch.Commit(pebble.Sync)
}

func KeyForEvent(projectID uint32, eventUUID string) []byte {
	key := binary.BigEndian.AppendUint32(make([]byte, 0, 20), projectID)
	u, err := uuid.Parse(eventUUID)
	if err != nil {
		return append(key, eventUUID...)
	}
	return append(key, u[:]...)
}

func ReceiveTimeForEventKey(key []byte) time.Time {
	var ms [8]byte
	copy(ms[2:], key[4:10])
	return time.UnixMilli(int64(binary.BigEndian.Uint64(ms[:])))
}

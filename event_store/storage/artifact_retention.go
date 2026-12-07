package storage

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/solidtrace/event_store/pkg/logger"
)

const (
	artifactSweepBatch    = 500
	artifactDeletes       = 16
	uploadInProgressGrace = 24 * time.Hour
)

type ArtifactSweep struct {
	Deleted      int
	Unreferenced int
}

// DeletePastRetention runs Artifact Retention at now. retention is the
// Artifact Retention in whole days of each Organization
// ((*ConsoleSettings).ArtifactRetention); an Organization that is not in it
// has DefaultArtifactRetentionDays, and one with 0 keeps its files. For
// each Artifact older than that, it deletes the bytes, then sets
// deleted_at, so a change of the setting applies to the files already
// there. The row stays, so its link can say when the file was deleted.
// Then it deletes each object under artifactKeyPrefix that is older than a
// day and that no row names.
//
// A run that stops after the delete of some bytes and before the update of
// their rows leaves the rows as they were. The next run deletes the bytes
// again, which are already gone, and marks the rows.
func (e *Artifacts) DeletePastRetention(ctx context.Context, now time.Time, retention map[int64]int) (ArtifactSweep, error) {
	var sweep ArtifactSweep
	organizations, err := e.organizationsWithFiles(ctx)
	if err != nil {
		return sweep, fmt.Errorf("read the Organizations of Artifacts: %w", err)
	}
	var failed []error
	for _, organizationID := range organizations {
		days, ok := retention[organizationID]
		if !ok {
			days = DefaultArtifactRetentionDays
		}
		cutoff, ok := artifactCutoff(now, days)
		if !ok {
			logger.L.Error("Keeping the Artifacts of an Organization with no valid Artifact Retention", "organization_id", organizationID)
			continue
		}
		deleted, err := e.deleteCreatedBefore(ctx, organizationID, cutoff, now)
		sweep.Deleted += deleted
		if err != nil {
			failed = append(failed, fmt.Errorf("Organization %d: %w", organizationID, err))
		}
	}
	sweep.Unreferenced, err = e.deleteUnreferenced(ctx, now.Add(-uploadInProgressGrace))
	if err != nil {
		failed = append(failed, fmt.Errorf("objects with no row: %w", err))
	}
	return sweep, errors.Join(failed...)
}

func artifactCutoff(now time.Time, days int) (time.Time, bool) {
	if days < 1 {
		return time.Time{}, false
	}
	return now.Add(-time.Duration(days) * 24 * time.Hour), true
}

func (e *Artifacts) organizationsWithFiles(ctx context.Context) ([]int64, error) {
	rows, err := e.db.QueryContext(ctx, "SELECT DISTINCT organization_id FROM artifacts WHERE deleted_at IS NULL")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var organizations []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		organizations = append(organizations, id)
	}
	return organizations, rows.Err()
}

func (e *Artifacts) deleteCreatedBefore(ctx context.Context, organizationID int64, cutoff, now time.Time) (int, error) {
	deleted := 0
	for {
		ids, keys, err := e.filesCreatedBefore(ctx, organizationID, cutoff)
		if err != nil || len(ids) == 0 {
			return deleted, err
		}
		gone, deleteErr := e.deleteObjects(ctx, keys)
		goneIDs := make([]any, 0, len(ids))
		for i, id := range ids {
			if gone[i] {
				goneIDs = append(goneIDs, id)
			}
		}
		if err := e.markDeleted(ctx, goneIDs, now); err != nil {
			return deleted, errors.Join(deleteErr, err)
		}
		deleted += len(goneIDs)
		if deleteErr != nil {
			return deleted, deleteErr
		}
	}
}

func (e *Artifacts) filesCreatedBefore(ctx context.Context, organizationID int64, cutoff time.Time) ([]string, []string, error) {
	rows, err := e.db.QueryContext(ctx, `
		SELECT id, storage_key FROM artifacts
		WHERE organization_id = ? AND created_at < ? AND deleted_at IS NULL
		ORDER BY created_at LIMIT ?`,
		organizationID, cutoff.UTC().Format(railsTimeLayout), artifactSweepBatch)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	var ids, keys []string
	for rows.Next() {
		var id, key string
		if err := rows.Scan(&id, &key); err != nil {
			return nil, nil, err
		}
		ids, keys = append(ids, id), append(keys, key)
	}
	return ids, keys, rows.Err()
}

func (e *Artifacts) markDeleted(ctx context.Context, ids []any, at time.Time) error {
	if len(ids) == 0 {
		return nil
	}
	_, err := e.db.ExecContext(ctx, "UPDATE artifacts SET deleted_at = ? WHERE deleted_at IS NULL AND id IN "+sqlList(len(ids)),
		append([]any{at.UTC().Format(railsTimeLayout)}, ids...)...)
	return err
}

func (e *Artifacts) deleteObjects(ctx context.Context, keys []string) ([]bool, error) {
	gone := make([]bool, len(keys))
	errs := make([]error, len(keys))
	slots := make(chan struct{}, artifactDeletes)
	var wg sync.WaitGroup
	for i, key := range keys {
		slots <- struct{}{}
		wg.Go(func() {
			defer func() { <-slots }()
			errs[i] = e.deleteBytes(ctx, key)
			gone[i] = errs[i] == nil
		})
	}
	wg.Wait()
	failed := slices.DeleteFunc(errs, func(err error) bool { return err == nil })
	if len(failed) > 0 {
		return gone, fmt.Errorf("%d of %d deletes failed, the first: %w", len(failed), len(keys), failed[0])
	}
	return gone, nil
}

func (e *Artifacts) deleteUnreferenced(ctx context.Context, cutoff time.Time) (int, error) {
	objects, err := e.listObjects(ctx)
	if err != nil {
		return 0, err
	}
	var old []string
	for _, object := range objects {
		if object.Modified.Before(cutoff) {
			old = append(old, object.Key)
		}
	}
	deleted := 0
	for batch := range slices.Chunk(old, artifactSweepBatch) {
		named, err := e.namedKeys(ctx, batch)
		if err != nil {
			return deleted, err
		}
		unnamed := slices.DeleteFunc(batch, func(key string) bool { return named[key] })
		if len(unnamed) == 0 {
			continue
		}
		logger.L.Info("Deleting Artifact objects that have no row", "count", len(unnamed), "first", unnamed[0])
		gone, err := e.deleteObjects(ctx, unnamed)
		for _, ok := range gone {
			if ok {
				deleted++
			}
		}
		if err != nil {
			return deleted, err
		}
	}
	return deleted, nil
}

func sqlList(n int) string {
	if n < 1 {
		panic("an SQL list needs at least one value")
	}
	return "(" + strings.Repeat("?, ", n-1) + "?)"
}

func (e *Artifacts) namedKeys(ctx context.Context, batch []string) (map[string]bool, error) {
	ids := make([]any, len(batch))
	for i, key := range batch {
		ids[i] = artifactIDOfStorageKey(key)
	}
	rows, err := e.db.QueryContext(ctx, "SELECT storage_key FROM artifacts WHERE deleted_at IS NULL AND id IN "+sqlList(len(ids)), ids...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	named := map[string]bool{}
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			return nil, err
		}
		named[key] = true
	}
	return named, rows.Err()
}

func (e *Artifacts) listObjects(ctx context.Context) ([]StoredObject, error) {
	if e.bucket != nil {
		return e.bucket.List(ctx, artifactKeyPrefix)
	}
	var objects []StoredObject
	root := e.localPath(strings.TrimSuffix(artifactKeyPrefix, "/"))
	err := filepath.WalkDir(root, func(file string, entry fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil || !entry.Type().IsRegular() {
			return err
		}
		info, err := entry.Info()
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(e.dir, file)
		if err != nil {
			return err
		}
		objects = append(objects, StoredObject{Key: filepath.ToSlash(rel), Size: info.Size(), Modified: info.ModTime()})
		return nil
	})
	return objects, err
}

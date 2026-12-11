package storage

import (
	"bytes"
	"context"
	"errors"
	"maps"
	"regexp"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
)

var changeAt = time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC)

func artifactFileOf(data []byte) *ArtifactFile {
	contentType, _ := ArtifactContentType(data)
	return &ArtifactFile{ContentType: contentType, Bytes: data}
}

func addTestArtifact(t *testing.T, e *Artifacts, data []byte, caption string) Artifact {
	t.Helper()
	upload := artifactUpload(data)
	upload.Caption = caption
	file, created, err := e.Add(context.Background(), upload)
	if err != nil || !created {
		t.Fatalf("Add an Artifact: %v, %v", created, err)
	}
	return file
}

func storedKeys(store *memoryStore) []string {
	return slices.Sorted(maps.Keys(store.objects))
}

func caption(text string) *string { return &text }

func TestAChangeOfTheCaptionOnlyKeepsTheFileAndItsKey(t *testing.T) {
	store := newMemoryStore()
	e := newTestArtifacts(t, store, t.TempDir())
	shot := addTestArtifact(t, e, artifactPNG(500), "Before")

	changed, err := e.Change(context.Background(), shot.ID, ArtifactChange{Caption: caption("After"), At: changeAt})
	if err != nil {
		t.Fatal(err)
	}
	row, _, _ := e.Artifact(context.Background(), shot.ID)
	if row.Caption != "After" || row.StorageKey != shot.StorageKey || row.SHA256 != shot.SHA256 || !row.ChangedAt.Equal(changeAt) {
		t.Errorf("Expected the caption After with the same file and changed_at %v, got %+v", changeAt, row)
	}
	if changed.Caption != row.Caption || store.puts != 1 {
		t.Errorf("Expected the answer to be the row and no new put, got %+v and %d puts", changed, store.puts)
	}

	if _, err := e.Change(context.Background(), shot.ID, ArtifactChange{Caption: caption(""), At: changeAt}); err != nil {
		t.Fatal(err)
	}
	if row, _, _ := e.Artifact(context.Background(), shot.ID); row.Caption != "" {
		t.Errorf("Expected an empty caption to clear it, got %q", row.Caption)
	}
}

func TestAChangeRecordsItsPersonAndALaterChangeRecordsTheLaterPerson(t *testing.T) {
	e := newTestArtifacts(t, newMemoryStore(), t.TempDir())
	shot := addTestArtifact(t, e, artifactPNG(500), "Before")

	changed, err := e.Change(context.Background(), shot.ID, ArtifactChange{Caption: caption("By the Admin"), ByUserID: 9, At: changeAt})
	if err != nil {
		t.Fatal(err)
	}
	if row, _, _ := e.Artifact(context.Background(), shot.ID); row.ChangedByUserID != 9 || changed.ChangedByUserID != 9 || row.UploadedByUserID != shot.UploadedByUserID {
		t.Errorf("Expected changed by user 9 and the same uploader, got the row %d by %d and the answer by %d",
			row.UploadedByUserID, row.ChangedByUserID, changed.ChangedByUserID)
	}

	if _, err := e.Change(context.Background(), shot.ID, ArtifactChange{File: artifactFileOf([]byte("# Report\n")), ByUserID: 10, At: changeAt.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if row, _, _ := e.Artifact(context.Background(), shot.ID); row.ChangedByUserID != 10 {
		t.Errorf("Expected changed by user 10, got %d", row.ChangedByUserID)
	}
}

var replacedKey = regexp.MustCompile(`^evidence/org=1/([0-9a-f-]{36})\.[0-9a-f]{16}\.md$`)

func TestAChangeOfTheFileStoresItAtANewKeyDeletesTheOldBytesAndKeepsTheIdCaptionAndUploadTime(t *testing.T) {
	store := newMemoryStore()
	e := newTestArtifacts(t, store, t.TempDir())
	shot := addTestArtifact(t, e, artifactPNG(500), "The cart page")
	report := []byte("# Flow report\n\nAll passed.\n")

	changed, err := e.Change(context.Background(), shot.ID, ArtifactChange{File: artifactFileOf(report), At: changeAt})
	if err != nil {
		t.Fatal(err)
	}
	row, _, _ := e.Artifact(context.Background(), shot.ID)
	if m := replacedKey.FindStringSubmatch(row.StorageKey); m == nil || m[1] != shot.ID.String() {
		t.Fatalf("Expected a key evidence/org=1/<id>.<random>.md, got %s", row.StorageKey)
	}
	if row.ContentType != "text/markdown" || row.ByteSize != int64(len(report)) || row.SHA256 == shot.SHA256 ||
		row.Caption != "The cart page" || !row.CreatedAt.Equal(shot.CreatedAt) || !row.ChangedAt.Equal(changeAt) {
		t.Errorf("Expected the new file's facts with the first caption and upload time, got %+v", row)
	}
	if changed.StorageKey != row.StorageKey {
		t.Errorf("Expected the answer to be the row, got %+v", changed)
	}
	if keys := storedKeys(store); !slices.Equal(keys, []string{row.StorageKey}) {
		t.Errorf("Expected only the new bytes, got %v", keys)
	}
	if got := readArtifact(t, e, row, 0, row.ByteSize); !bytes.Equal(got, report) {
		t.Errorf("Expected the new bytes, got %q", got)
	}
}

func TestAChangeOfTheCaptionAndTheFileChangesBoth(t *testing.T) {
	e := newTestArtifacts(t, newMemoryStore(), t.TempDir())
	shot := addTestArtifact(t, e, artifactPNG(500), "Before")
	page := []byte("<!doctype html><title>Flow report</title>")

	if _, err := e.Change(context.Background(), shot.ID, ArtifactChange{Caption: caption("After"), File: artifactFileOf(page), At: changeAt}); err != nil {
		t.Fatal(err)
	}
	if row, _, _ := e.Artifact(context.Background(), shot.ID); row.Caption != "After" || row.ContentType != "text/html" {
		t.Errorf("Expected the caption After and text/html, got %q and %s", row.Caption, row.ContentType)
	}
}

func TestAChangeToTheSameBytesStoresNothingAndChangesOnlyTheCaptionAndChangedAt(t *testing.T) {
	store := newMemoryStore()
	e := newTestArtifacts(t, store, t.TempDir())
	shot := addTestArtifact(t, e, artifactPNG(500), "Before")

	if _, err := e.Change(context.Background(), shot.ID, ArtifactChange{Caption: caption("After"), File: artifactFileOf(artifactPNG(500)), At: changeAt}); err != nil {
		t.Fatal(err)
	}
	row, _, _ := e.Artifact(context.Background(), shot.ID)
	if row.Caption != "After" || !row.ChangedAt.Equal(changeAt) || row.StorageKey != shot.StorageKey ||
		row.SHA256 != shot.SHA256 || row.ContentType != shot.ContentType || row.ByteSize != shot.ByteSize {
		t.Errorf("Expected only the caption After and changed_at %v, got %+v", changeAt, row)
	}
	if keys := storedKeys(store); store.puts != 1 || !slices.Equal(keys, []string{shot.StorageKey}) {
		t.Errorf("Expected no new put and the first bytes only, got %d puts and %v", store.puts, keys)
	}
}

func TestAChangeOfTheFileGivesTheRowTheChaptersOfTheNewFile(t *testing.T) {
	e := newTestArtifacts(t, newMemoryStore(), t.TempDir())
	video := addTestArtifact(t, e, chapteredMP4(), "")

	if _, err := e.Change(context.Background(), video.ID, ArtifactChange{File: artifactFileOf(artifactPNG(500)), At: changeAt}); err != nil {
		t.Fatal(err)
	}
	if got := storedChapters(t, e, video); got.Valid {
		t.Errorf("Expected no chapters for a PNG, got %s", got.String)
	}
	if _, err := e.Change(context.Background(), video.ID, ArtifactChange{File: artifactFileOf(chapteredMP4()), At: changeAt}); err != nil {
		t.Fatal(err)
	}
	if got := storedChapters(t, e, video); got.String != chapteredMP4Chapters {
		t.Errorf("Expected the chapters %s of the new MP4, got %v", chapteredMP4Chapters, got)
	}
}

func TestAChangeOfTheFileOnlyKeepsACaptionThatAnotherChangeSetsMeanwhile(t *testing.T) {
	store := newMemoryStore()
	e := newTestArtifacts(t, store, t.TempDir())
	shot := addTestArtifact(t, e, artifactPNG(500), "Before")
	store.onPut = func() {
		if _, err := e.db.Exec("UPDATE artifacts SET caption = 'Meanwhile' WHERE id = ?", shot.ID.String()); err != nil {
			t.Error(err)
		}
	}

	changed, err := e.Change(context.Background(), shot.ID, ArtifactChange{File: artifactFileOf([]byte("# Report\n")), At: changeAt})
	if err != nil {
		t.Fatal(err)
	}
	if row, _, _ := e.Artifact(context.Background(), shot.ID); row.Caption != "Meanwhile" || row.ContentType != "text/markdown" {
		t.Errorf("Expected the caption Meanwhile with the new file, got %q and %s", row.Caption, row.ContentType)
	}
	if changed.Caption != "Meanwhile" {
		t.Errorf("Expected the answer to have the caption of the row, got %q", changed.Caption)
	}
}

func TestAChangeToTheFileOfAnotherArtifactOfTheSessionIsRefusedAndStoresNothing(t *testing.T) {
	store := newMemoryStore()
	e := newTestArtifacts(t, store, t.TempDir())
	first := addTestArtifact(t, e, artifactPNG(500), "")
	second := addTestArtifact(t, e, artifactPNG(600), "")
	before := storedKeys(store)

	_, err := e.Change(context.Background(), second.ID, ArtifactChange{File: artifactFileOf(artifactPNG(500)), At: changeAt})
	if !errors.Is(err, ErrArtifactFileInUse) {
		t.Fatalf("Expected ErrArtifactFileInUse, got %v", err)
	}
	if keys := storedKeys(store); !slices.Equal(keys, before) {
		t.Errorf("Expected the objects %v as they were, got %v", before, keys)
	}
	if row, _, _ := e.Artifact(context.Background(), second.ID); row.SHA256 != second.SHA256 || row.ChangedAt != nil {
		t.Errorf("Expected the row as it was, got %+v", row)
	}
	if row, _, _ := e.Artifact(context.Background(), first.ID); row.StorageKey != first.StorageKey {
		t.Errorf("Expected the first row as it was, got %+v", row)
	}
}

func TestAChangeOfADeletedOrUnknownArtifactIsRefused(t *testing.T) {
	e := newTestArtifacts(t, newMemoryStore(), t.TempDir())
	shot := addTestArtifact(t, e, artifactPNG(500), "")
	if _, err := e.Delete(context.Background(), shot.ID, 7, changeAt); err != nil {
		t.Fatal(err)
	}

	if _, err := e.Change(context.Background(), shot.ID, ArtifactChange{Caption: caption("After"), At: changeAt}); !errors.Is(err, ErrArtifactDeleted) {
		t.Errorf("Expected ErrArtifactDeleted, got %v", err)
	}
	if _, err := e.Change(context.Background(), uuid.New(), ArtifactChange{Caption: caption("After"), At: changeAt}); !errors.Is(err, ErrNoArtifact) {
		t.Errorf("Expected ErrNoArtifact, got %v", err)
	}
}

func TestAChangeThatLosesTheRaceToAnotherChangeIsRefusedAndDeletesItsBytes(t *testing.T) {
	store := newMemoryStore()
	e := newTestArtifacts(t, store, t.TempDir())
	shot := addTestArtifact(t, e, artifactPNG(500), "")
	store.onPut = func() {
		if _, err := e.db.Exec("UPDATE artifacts SET storage_key = 'evidence/org=1/winner.png' WHERE id = ?", shot.ID.String()); err != nil {
			t.Error(err)
		}
	}

	_, err := e.Change(context.Background(), shot.ID, ArtifactChange{File: artifactFileOf(artifactPNG(700)), At: changeAt})
	if !errors.Is(err, ErrArtifactChangedMeanwhile) {
		t.Fatalf("Expected ErrArtifactChangedMeanwhile, got %v", err)
	}
	if keys := storedKeys(store); !slices.Equal(keys, []string{shot.StorageKey}) {
		t.Errorf("Expected only the first bytes, got %v", keys)
	}
}

func TestTheSweepKeepsAReplacedFileAndDeletesTheOldBytesThatAChangeCouldNotDelete(t *testing.T) {
	store := newMemoryStore()
	e := newTestArtifacts(t, store, t.TempDir())
	shot := addTestArtifact(t, e, artifactPNG(500), "")
	store.failDelete = func(string) error { return errors.New("the bucket is down") }

	if _, err := e.Change(context.Background(), shot.ID, ArtifactChange{File: artifactFileOf([]byte("# Report\n")), At: changeAt}); err != nil {
		t.Fatalf("Expected the change to succeed when the old bytes stay, got %v", err)
	}
	row, _, _ := e.Artifact(context.Background(), shot.ID)
	store.failDelete = nil
	for _, key := range storedKeys(store) {
		store.modified[key] = time.Now().Add(-48 * time.Hour)
	}

	result, err := e.DeletePastRetention(context.Background(), time.Now(), nil)
	if err != nil || result != (ArtifactSweep{Unreferenced: 1}) {
		t.Fatalf("Expected the old bytes deleted, got %+v (%v)", result, err)
	}
	if keys := storedKeys(store); !slices.Equal(keys, []string{row.StorageKey}) {
		t.Errorf("Expected only the replaced file %s, got %v", row.StorageKey, keys)
	}
}

func TestADeleteMarksTheRowWithItsPersonDeletesTheBytesAndAnswersTheSameAgain(t *testing.T) {
	store := newMemoryStore()
	e := newTestArtifacts(t, store, t.TempDir())
	shot := addTestArtifact(t, e, artifactPNG(500), "")

	deleted, err := e.Delete(context.Background(), shot.ID, 9, changeAt)
	if err != nil {
		t.Fatal(err)
	}
	if deleted.DeletedAt == nil || !deleted.DeletedAt.Equal(changeAt) || deleted.DeletedByUserID != 9 {
		t.Errorf("Expected deleted at %v by user 9, got %v by %d", changeAt, deleted.DeletedAt, deleted.DeletedByUserID)
	}
	if len(store.objects) != 0 {
		t.Errorf("Expected no bytes, got %v", storedKeys(store))
	}

	again, err := e.Delete(context.Background(), shot.ID, 10, changeAt.Add(time.Hour))
	if err != nil || !again.DeletedAt.Equal(changeAt) || again.DeletedByUserID != 9 {
		t.Errorf("Expected the first delete again, got %v by %d (%v)", again.DeletedAt, again.DeletedByUserID, err)
	}
	if _, err := e.Delete(context.Background(), uuid.New(), 9, changeAt); !errors.Is(err, ErrNoArtifact) {
		t.Errorf("Expected ErrNoArtifact, got %v", err)
	}
}

func TestADeleteWhoseBytesStayIsMarkedAndTheSweepDeletesTheBytes(t *testing.T) {
	store := newMemoryStore()
	e := newTestArtifacts(t, store, t.TempDir())
	shot := addTestArtifact(t, e, artifactPNG(500), "")
	store.failDelete = func(string) error { return errors.New("the bucket is down") }

	if deleted, err := e.Delete(context.Background(), shot.ID, 9, changeAt); err != nil || deleted.DeletedAt == nil {
		t.Fatalf("Expected the row marked, got %+v (%v)", deleted, err)
	}
	store.failDelete = nil
	store.modified[shot.StorageKey] = time.Now().Add(-48 * time.Hour)

	if result, err := e.DeletePastRetention(context.Background(), time.Now(), nil); err != nil || result != (ArtifactSweep{Unreferenced: 1}) {
		t.Errorf("Expected the sweep to delete the bytes, got %+v (%v)", result, err)
	}
}

func TestADeleteAfterAChangeOfTheFileDeletesTheBytesOfTheKeyThatTheRowHasThen(t *testing.T) {
	store := newMemoryStore()
	e := newTestArtifacts(t, store, t.TempDir())
	shot := addTestArtifact(t, e, artifactPNG(500), "")
	store.failDelete = func(key string) error {
		if key == shot.StorageKey {
			return errors.New("the bucket is down")
		}
		return nil
	}
	changed, err := e.Change(context.Background(), shot.ID, ArtifactChange{File: artifactFileOf([]byte("# Report\n")), At: changeAt})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := e.Delete(context.Background(), shot.ID, 9, changeAt); err != nil {
		t.Fatal(err)
	}
	if keys := storedKeys(store); !slices.Equal(keys, []string{shot.StorageKey}) {
		t.Errorf("Expected the bytes of %s deleted and only the first bytes left for the sweep, got %v", changed.StorageKey, keys)
	}
}

func TestADeleteAnswersWhenTheBucketHangsAndLeavesTheBytesToTheSweep(t *testing.T) {
	store := newMemoryStore()
	e := newTestArtifacts(t, store, t.TempDir())
	shot := addTestArtifact(t, e, artifactPNG(500), "")
	defer func(limit time.Duration) { artifactCleanupTimeout = limit }(artifactCleanupTimeout)
	artifactCleanupTimeout = 50 * time.Millisecond
	store.blockDelete = true

	start := time.Now()
	deleted, err := e.Delete(context.Background(), shot.ID, 9, changeAt)
	if err != nil || deleted.DeletedAt == nil {
		t.Fatalf("Expected the row marked, got %+v (%v)", deleted, err)
	}
	if took := time.Since(start); took > 2*time.Second {
		t.Errorf("Expected the delete to answer soon after the cleanup limit, it took %v", took)
	}
	if _, ok := store.objects[shot.StorageKey]; !ok {
		t.Errorf("Expected the bytes left for the sweep, got %v", storedKeys(store))
	}
}

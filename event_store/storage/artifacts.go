package storage

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/solidtrace/event_store/pkg/logger"
)

const (
	MaxArtifactBytes     = 32 << 20
	MaxHTMLArtifactBytes = 8 << 20
)

type Artifact struct {
	ID               uuid.UUID
	OrganizationID   int64
	AgentSessionID   uuid.UUID
	SHA256           string
	Caption          string
	ContentType      string
	ByteSize         int64
	StorageKey       string
	UploadedByUserID int64
	CreatedAt        time.Time
	DeletedAt        *time.Time
	DeletedByUserID  int64
	ChangedAt        *time.Time
	Chapters         []Chapter
}

type ArtifactFile struct {
	ContentType ArtifactType
	Bytes       []byte
}

// ArtifactChange is a change of an Artifact. A nil Caption keeps the
// caption, and an empty one clears it. A nil File keeps the file.
type ArtifactChange struct {
	Caption *string
	File    *ArtifactFile
	At      time.Time
}

var (
	ErrNoArtifact               = errors.New("no such Artifact")
	ErrArtifactDeleted          = errors.New("the Artifact is deleted")
	ErrArtifactFileInUse        = errors.New("another Artifact of the Agent session has the same file")
	ErrArtifactChangedMeanwhile = errors.New("another change of the Artifact came first")
)

type ArtifactUpload struct {
	ArtifactFile
	OrganizationID int64
	AgentSessionID uuid.UUID
	UserID         int64
	Caption        string
	At             time.Time
}

type artifactType struct {
	contentType, extension, name string
	maxBytes                     int
	matches                      func(data []byte) bool
}

var artifactTypes = []artifactType{
	{contentType: "image/png", extension: "png", name: "PNG", maxBytes: MaxArtifactBytes, matches: prefix("\x89PNG\r\n\x1a\n")},
	{contentType: "image/jpeg", extension: "jpg", name: "JPEG", maxBytes: MaxArtifactBytes, matches: prefix("\xff\xd8\xff")},
	{contentType: "image/gif", extension: "gif", name: "GIF", maxBytes: MaxArtifactBytes, matches: func(b []byte) bool { return prefix("GIF87a")(b) || prefix("GIF89a")(b) }},
	{contentType: "image/webp", extension: "webp", name: "WebP", maxBytes: MaxArtifactBytes, matches: func(b []byte) bool { return len(b) >= 12 && prefix("RIFF")(b) && string(b[8:12]) == "WEBP" }},
	{contentType: "video/mp4", extension: "mp4", name: "MP4", maxBytes: MaxArtifactBytes, matches: isMP4},
	{contentType: "video/webm", extension: "webm", name: "WebM", maxBytes: MaxArtifactBytes, matches: isWebM},
	{contentType: "text/html", extension: "html", name: "HTML", maxBytes: MaxHTMLArtifactBytes, matches: isHTML},
}

var markdownType = artifactType{contentType: "text/markdown", extension: "md", name: "Markdown", maxBytes: 1 << 20, matches: isText}

func prefix(magic string) func([]byte) bool {
	return func(b []byte) bool { return bytes.HasPrefix(b, []byte(magic)) }
}

// mp4Brands are the ftyp brands of an MP4 file that a browser plays. HEIC,
// AVIF and QuickTime files have an ftyp box too, with other brands.
var mp4Brands = map[string]bool{
	"isom": true, "iso2": true, "iso4": true, "iso5": true, "iso6": true,
	"mp41": true, "mp42": true, "avc1": true, "dash": true, "M4V ": true,
}

func isMP4(b []byte) bool {
	if len(b) < 12 || string(b[4:8]) != "ftyp" {
		return false
	}
	size := int(b[0])<<24 | int(b[1])<<16 | int(b[2])<<8 | int(b[3])
	if size < 12 || size > len(b) {
		return false
	}
	majorBrand, compatibleBrands := string(b[8:12]), b[min(16, size):size]
	if mp4Brands[majorBrand] {
		return true
	}
	for i := 0; i+4 <= len(compatibleBrands); i += 4 {
		if mp4Brands[string(compatibleBrands[i:i+4])] {
			return true
		}
	}
	return false
}

// Matroska files have the same EBML header as WebM, with the DocType
// matroska.
func isWebM(b []byte) bool {
	head := b[:min(len(b), 64)]
	docType := bytes.Index(head, []byte("\x42\x82"))
	return prefix("\x1a\x45\xdf\xa3")(head) && docType > 0 &&
		bytes.Contains(head[docType:min(len(head), docType+12)], []byte("webm"))
}

func isText(b []byte) bool {
	return len(b) > 0 && bytes.IndexByte(b, 0) < 0 && utf8.Valid(b)
}

func isHTML(b []byte) bool {
	start := bytes.TrimLeft(bytes.TrimPrefix(b, []byte("\xef\xbb\xbf")), "\t\n\f\r ")
	return (hasPrefixFold(start, "<!doctype html") || hasPrefixFold(start, "<html")) && isText(b)
}

func hasPrefixFold(b []byte, prefix string) bool {
	return len(b) >= len(prefix) && bytes.EqualFold(b[:len(prefix)], []byte(prefix))
}

type ArtifactType struct{ t *artifactType }

func (t ArtifactType) String() string { return t.t.contentType }

func (t ArtifactType) Name() string { return t.t.name }

func (t ArtifactType) MaxBytes() int { return t.t.maxBytes }

func ArtifactContentType(data []byte) (ArtifactType, bool) {
	for i := range artifactTypes {
		if artifactTypes[i].matches(data) {
			return ArtifactType{&artifactTypes[i]}, true
		}
	}
	if markdownType.matches(data) {
		return ArtifactType{&markdownType}, true
	}
	return ArtifactType{}, false
}

const artifactKeyPrefix = "evidence/"

func artifactStorageKey(organizationID int64, id uuid.UUID, t ArtifactType) string {
	return fmt.Sprintf(artifactKeyPrefix+"org=%d/%s.%s", organizationID, id, t.t.extension)
}

// replacedStorageKey is the key of a file that replaces another. Its random
// part keeps it apart from the old key, whose bytes can stay until the
// sweep deletes them.
func replacedStorageKey(organizationID int64, id uuid.UUID, t ArtifactType) (string, error) {
	random := make([]byte, 8)
	if _, err := rand.Read(random); err != nil {
		return "", err
	}
	return fmt.Sprintf(artifactKeyPrefix+"org=%d/%s.%s.%s", organizationID, id, hex.EncodeToString(random), t.t.extension), nil
}

func artifactIDOfStorageKey(key string) string {
	id, _, _ := strings.Cut(path.Base(key), ".")
	return id
}

type Artifacts struct {
	db     *sql.DB
	bucket ObjectStore
	dir    string
}

func NewArtifacts(sqlite *SQLiteWriter, bucket ObjectStore, dir string) (*Artifacts, error) {
	tmp := filepath.Join(dir, "tmp")
	if err := os.RemoveAll(tmp); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(tmp, 0o750); err != nil {
		return nil, err
	}
	return &Artifacts{db: sqlite.db, bucket: bucket, dir: dir}, nil
}

func (e *Artifacts) Add(ctx context.Context, upload ArtifactUpload) (Artifact, bool, error) {
	sum := sha256.Sum256(upload.Bytes)
	hash := hex.EncodeToString(sum[:])
	old, found, err := e.find(ctx, upload.OrganizationID, upload.AgentSessionID, hash)
	if err != nil {
		return Artifact{}, false, err
	}
	if found {
		past, err := e.pastRetention(ctx, old, upload.At)
		if err != nil {
			return Artifact{}, false, err
		}
		if !past {
			return old, false, nil
		}
		if err := e.deleteBytes(ctx, old.StorageKey); err != nil {
			return Artifact{}, false, err
		}
		if err := e.markDeleted(ctx, []any{old.ID.String()}, upload.At); err != nil {
			return Artifact{}, false, err
		}
	}
	id := uuid.New()
	file := Artifact{
		ID:               id,
		OrganizationID:   upload.OrganizationID,
		AgentSessionID:   upload.AgentSessionID,
		SHA256:           hash,
		Caption:          upload.Caption,
		ContentType:      upload.ContentType.String(),
		ByteSize:         int64(len(upload.Bytes)),
		StorageKey:       artifactStorageKey(upload.OrganizationID, id, upload.ContentType),
		UploadedByUserID: upload.UserID,
		CreatedAt:        upload.At.UTC(),
	}
	if upload.ContentType.String() == "video/mp4" {
		file.Chapters = MP4Chapters(upload.Bytes)
	}
	if err := e.put(ctx, file.StorageKey, upload.Bytes); err != nil {
		return Artifact{}, false, err
	}
	inserted, err := e.insert(ctx, file)
	if err != nil || !inserted {
		if deleteErr := e.deleteBytes(ctx, file.StorageKey); deleteErr != nil {
			err = errors.Join(err, deleteErr)
		}
	}
	if err != nil {
		return Artifact{}, false, err
	}
	if !inserted {
		file, _, err = e.find(ctx, upload.OrganizationID, upload.AgentSessionID, hash)
		return file, false, err
	}
	return file, true, nil
}

func (e *Artifacts) pastRetention(ctx context.Context, file Artifact, now time.Time) (bool, error) {
	days, err := artifactRetentionOf(ctx, e.db, file.OrganizationID)
	if err != nil {
		return false, fmt.Errorf("read the Artifact Retention of Organization %d: %w", file.OrganizationID, err)
	}
	cutoff, ok := artifactCutoff(now, days)
	return ok && file.CreatedAt.Before(cutoff), nil
}

func (e *Artifacts) put(ctx context.Context, key string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Join(e.dir, "tmp"), "upload-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(data)
	if err == nil && e.bucket == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return fmt.Errorf("write an Artifact: %w", err)
	}
	if e.bucket != nil {
		return e.bucket.Put(ctx, key, tmp.Name())
	}
	path := e.localPath(key)
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func (e *Artifacts) deleteBytes(ctx context.Context, key string) error {
	if e.bucket != nil {
		return e.bucket.Delete(ctx, key)
	}
	if err := os.Remove(e.localPath(key)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func (e *Artifacts) localPath(key string) string {
	return filepath.Join(e.dir, filepath.FromSlash(key))
}

func chaptersColumn(chapters []Chapter) (sql.NullString, error) {
	if chapters == nil {
		return sql.NullString{}, nil
	}
	text, err := json.Marshal(chapters)
	return sql.NullString{String: string(text), Valid: true}, err
}

// Change changes the caption, the file, or both, of a live Artifact. Its id
// and created_at stay. A new file goes to a new key before the row names
// it, and the old bytes are deleted after. When that delete fails, the
// sweep deletes them later, as no row names them.
func (e *Artifacts) Change(ctx context.Context, id uuid.UUID, change ArtifactChange) (Artifact, error) {
	old, found, err := e.Artifact(ctx, id)
	if err != nil {
		return Artifact{}, err
	}
	if !found {
		return Artifact{}, ErrNoArtifact
	}
	if old.DeletedAt != nil {
		return Artifact{}, ErrArtifactDeleted
	}
	file := old
	at := change.At.UTC()
	file.ChangedAt = &at
	newBytes := false
	if change.File != nil {
		sum := sha256.Sum256(change.File.Bytes)
		if hash := hex.EncodeToString(sum[:]); hash != old.SHA256 {
			newBytes = true
			file.SHA256, file.Chapters = hash, nil
			file.ContentType, file.ByteSize = change.File.ContentType.String(), int64(len(change.File.Bytes))
			if file.ContentType == "video/mp4" {
				file.Chapters = MP4Chapters(change.File.Bytes)
			}
			if file.StorageKey, err = replacedStorageKey(old.OrganizationID, id, change.File.ContentType); err != nil {
				return Artifact{}, err
			}
			if err := e.put(ctx, file.StorageKey, change.File.Bytes); err != nil {
				return Artifact{}, err
			}
		}
	}
	if file.Caption, err = e.update(ctx, file, old.StorageKey, change.Caption, newBytes); err != nil {
		if newBytes {
			if deleteErr := e.deleteBytes(ctx, file.StorageKey); deleteErr != nil {
				err = errors.Join(err, deleteErr)
			}
		}
		return Artifact{}, err
	}
	if newBytes {
		e.deleteBytesOrLeaveToTheSweep(ctx, id, old.StorageKey)
	}
	return file, nil
}

// update sets the caption only when the change has one, so that a change of
// the file only keeps a caption that another change sets meanwhile. It
// answers the caption of the row.
func (e *Artifacts) update(ctx context.Context, file Artifact, oldKey string, caption *string, newBytes bool) (string, error) {
	query := "UPDATE artifacts SET changed_at = ?"
	args := []any{file.ChangedAt.Format(railsTimeLayout)}
	if caption != nil {
		query += ", caption = ?"
		args = append(args, sql.NullString{String: *caption, Valid: *caption != ""})
	}
	if newBytes {
		chapters, err := chaptersColumn(file.Chapters)
		if err != nil {
			return "", err
		}
		query += ", sha256 = ?, content_type = ?, byte_size = ?, storage_key = ?, chapters = ?"
		args = append(args, file.SHA256, file.ContentType, file.ByteSize, file.StorageKey, chapters)
	}
	var stored sql.NullString
	err := e.db.QueryRowContext(ctx, query+" WHERE id = ? AND storage_key = ? AND deleted_at IS NULL RETURNING caption",
		append(args, file.ID.String(), oldKey)...).Scan(&stored)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return "", ErrArtifactChangedMeanwhile
	case err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed"):
		return "", ErrArtifactFileInUse
	case err != nil:
		return "", fmt.Errorf("change Artifact %s: %w", file.ID, err)
	}
	return stored.String, nil
}

// Delete marks a live Artifact deleted by a person, then deletes the bytes
// of the key that the row has at that time. A delete of a deleted Artifact
// answers it as it is.
func (e *Artifacts) Delete(ctx context.Context, id uuid.UUID, byUserID int64, at time.Time) (Artifact, error) {
	var key string
	err := e.db.QueryRowContext(ctx, `UPDATE artifacts SET deleted_at = ?, deleted_by_user_id = ?
		WHERE id = ? AND deleted_at IS NULL RETURNING storage_key`,
		at.UTC().Format(railsTimeLayout), sql.NullInt64{Int64: byUserID, Valid: byUserID != 0}, id.String()).Scan(&key)
	switch {
	case err == nil:
		e.deleteBytesOrLeaveToTheSweep(ctx, id, key)
	case !errors.Is(err, sql.ErrNoRows):
		return Artifact{}, fmt.Errorf("delete Artifact %s: %w", id, err)
	}
	file, found, err := e.Artifact(ctx, id)
	if err == nil && !found {
		err = ErrNoArtifact
	}
	return file, err
}

func (e *Artifacts) deleteBytesOrLeaveToTheSweep(ctx context.Context, id uuid.UUID, key string) {
	if err := e.deleteBytes(ctx, key); err != nil {
		logger.L.Error("Failed to delete the bytes of an Artifact that no row names; the sweep deletes them later",
			"id", id, "storage_key", key, "error", err)
	}
}

func (e *Artifacts) insert(ctx context.Context, file Artifact) (bool, error) {
	chapters, err := chaptersColumn(file.Chapters)
	if err != nil {
		return false, err
	}
	result, err := e.db.ExecContext(ctx, `
		INSERT INTO artifacts (id, organization_id, agent_session_id, sha256, caption, content_type, byte_size,
			storage_key, uploaded_by_user_id, created_at, chapters)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (organization_id, agent_session_id, sha256) WHERE deleted_at IS NULL DO NOTHING`,
		file.ID.String(), file.OrganizationID, file.AgentSessionID.String(), file.SHA256,
		sql.NullString{String: file.Caption, Valid: file.Caption != ""}, file.ContentType, file.ByteSize,
		file.StorageKey, file.UploadedByUserID, file.CreatedAt.Format(railsTimeLayout), chapters)
	if err != nil {
		return false, fmt.Errorf("insert Artifact %s: %w", file.ID, err)
	}
	n, err := result.RowsAffected()
	return n == 1, err
}

const artifactColumns = `id, organization_id, agent_session_id, sha256, caption, content_type, byte_size, storage_key,
	uploaded_by_user_id, created_at, deleted_at, deleted_by_user_id, changed_at`

func (e *Artifacts) find(ctx context.Context, organizationID int64, sessionID uuid.UUID, hash string) (Artifact, bool, error) {
	return scanArtifact(e.db.QueryRowContext(ctx, "SELECT "+artifactColumns+` FROM artifacts
		WHERE organization_id = ? AND agent_session_id = ? AND sha256 = ? AND deleted_at IS NULL`, organizationID, sessionID.String(), hash))
}

func (e *Artifacts) Artifact(ctx context.Context, id uuid.UUID) (Artifact, bool, error) {
	return scanArtifact(e.db.QueryRowContext(ctx, "SELECT "+artifactColumns+" FROM artifacts WHERE id = ?", id.String()))
}

func (e *Artifacts) OpenArtifact(ctx context.Context, file Artifact, offset, length int64) (io.ReadCloser, error) {
	if e.bucket != nil {
		return e.bucket.Get(ctx, file.StorageKey, offset, length)
	}
	f, err := os.Open(e.localPath(file.StorageKey))
	if err != nil {
		return nil, err
	}
	return struct {
		io.Reader
		io.Closer
	}{io.NewSectionReader(f, offset, length), f}, nil
}

const railsTimeLayout = "2006-01-02 15:04:05.000000"

func scanArtifact(row *sql.Row) (Artifact, bool, error) {
	var file Artifact
	var id, sessionID, createdAt string
	var caption, deletedAt, changedAt sql.NullString
	var userID, deletedBy sql.NullInt64
	err := row.Scan(&id, &file.OrganizationID, &sessionID, &file.SHA256, &caption, &file.ContentType, &file.ByteSize,
		&file.StorageKey, &userID, &createdAt, &deletedAt, &deletedBy, &changedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Artifact{}, false, nil
	}
	if err != nil {
		return Artifact{}, false, err
	}
	if file.ID, err = uuid.Parse(id); err != nil {
		return Artifact{}, false, fmt.Errorf("Artifact id %q: %w", id, err)
	}
	if file.AgentSessionID, err = uuid.Parse(sessionID); err != nil {
		return Artifact{}, false, fmt.Errorf("Agent session of Artifact %s: %w", id, err)
	}
	file.Caption = caption.String
	file.UploadedByUserID = userID.Int64
	file.DeletedByUserID = deletedBy.Int64
	if file.CreatedAt, err = parseRailsTime(createdAt); err != nil {
		return Artifact{}, false, fmt.Errorf("created_at of Artifact %s: %w", id, err)
	}
	if deletedAt.Valid {
		at, err := parseRailsTime(deletedAt.String)
		if err != nil {
			return Artifact{}, false, fmt.Errorf("deleted_at of Artifact %s: %w", id, err)
		}
		file.DeletedAt = &at
	}
	if changedAt.Valid {
		at, err := parseRailsTime(changedAt.String)
		if err != nil {
			return Artifact{}, false, fmt.Errorf("changed_at of Artifact %s: %w", id, err)
		}
		file.ChangedAt = &at
	}
	return file, true, nil
}

func parseRailsTime(text string) (time.Time, error) {
	return time.ParseInLocation("2006-01-02 15:04:05.999999999", text, time.UTC)
}

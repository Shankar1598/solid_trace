package storage

import (
	"bytes"
	"context"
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
)

// MaxArtifactBytes is the largest Artifact: 32 MiB, which fits in
// the ingest app's body limit. A type can have a lower limit (MaxBytes).
const MaxArtifactBytes = 32 << 20

// Artifact is a row of Console's artifacts table, which EventStore
// writes (ADR 0001; Console's migrations own its schema, see
// console/db/schema.rb).
type Artifact struct {
	ID             uuid.UUID
	OrganizationID int64
	AgentSessionID uuid.UUID
	SHA256         string
	Caption        string
	ContentType    string
	ByteSize       int64
	// StorageKey is the key of the bytes in the bucket, or their path under
	// the Artifacts folder: evidence/org=<id>/<id>.<ext> (artifactKeyPrefix).
	StorageKey string
	// UploadedByUserID is 0 after Console deletes the user.
	UploadedByUserID int64
	CreatedAt        time.Time
	DeletedAt        *time.Time
	// Chapters are the chapter markers of an MP4 file (MP4Chapters), nil
	// for a file with none. Only Add sets them: Console reads them.
	Chapters []Chapter
}

// ArtifactUpload is one upload of an Artifact: its bytes, with the
// type that their first bytes have (ArtifactContentType).
type ArtifactUpload struct {
	OrganizationID int64
	AgentSessionID uuid.UUID
	UserID         int64
	Caption        string
	ContentType    ArtifactType
	Bytes          []byte
	At             time.Time
}

type artifactType struct {
	contentType, extension, name string
	maxBytes                     int
	matches                      func(data []byte) bool
}

// The first type that matches is the type of the bytes, so Markdown, which
// has no magic bytes, is last. Console serves the bytes from its own domain
// with the stored type. It serves HTML only to a locked frame, so HTML is a
// type. SVG is not a type: an SVG body is kept as Markdown text.
var artifactTypes = []artifactType{
	{contentType: "image/png", extension: "png", name: "PNG", maxBytes: MaxArtifactBytes, matches: prefix("\x89PNG\r\n\x1a\n")},
	{contentType: "image/jpeg", extension: "jpg", name: "JPEG", maxBytes: MaxArtifactBytes, matches: prefix("\xff\xd8\xff")},
	{contentType: "image/gif", extension: "gif", name: "GIF", maxBytes: MaxArtifactBytes, matches: func(b []byte) bool { return prefix("GIF87a")(b) || prefix("GIF89a")(b) }},
	{contentType: "image/webp", extension: "webp", name: "WebP", maxBytes: MaxArtifactBytes, matches: func(b []byte) bool { return len(b) >= 12 && prefix("RIFF")(b) && string(b[8:12]) == "WEBP" }},
	{contentType: "video/mp4", extension: "mp4", name: "MP4", maxBytes: MaxArtifactBytes, matches: isMP4},
	{contentType: "video/webm", extension: "webm", name: "WebM", maxBytes: MaxArtifactBytes, matches: isWebM},
	{contentType: "text/html", extension: "html", name: "HTML", maxBytes: 8 << 20, matches: isHTML},
	{contentType: "text/markdown", extension: "md", name: "Markdown", maxBytes: 1 << 20, matches: isText},
}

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

// isText takes UTF-8 with no NUL byte. A binary file almost never is.
func isText(b []byte) bool {
	return len(b) > 0 && bytes.IndexByte(b, 0) < 0 && utf8.Valid(b)
}

// isHTML takes text that starts with "<!doctype html" or "<html", in any
// case, after an optional UTF-8 BOM and ASCII whitespace.
func isHTML(b []byte) bool {
	start := bytes.TrimLeft(bytes.TrimPrefix(b, []byte("\xef\xbb\xbf")), "\t\n\f\r ")
	return (hasPrefixFold(start, "<!doctype html") || hasPrefixFold(start, "<html")) && isText(b)
}

func hasPrefixFold(b []byte, prefix string) bool {
	return len(b) >= len(prefix) && bytes.EqualFold(b[:len(prefix)], []byte(prefix))
}

type ArtifactType struct{ t *artifactType }

func (t ArtifactType) String() string { return t.t.contentType }

// Name is the short name of the type, as "PNG" or "Markdown".
func (t ArtifactType) Name() string { return t.t.name }

// MaxBytes is the largest file of the type.
func (t ArtifactType) MaxBytes() int { return t.t.maxBytes }

func ArtifactContentType(data []byte) (ArtifactType, bool) {
	for i := range artifactTypes {
		if artifactTypes[i].matches(data) {
			return ArtifactType{&artifactTypes[i]}, true
		}
	}
	return ArtifactType{}, false
}

// artifactKeyPrefix starts the key of each Artifact. It keeps its old name,
// "evidence/", because the bucket and the folder of production already hold
// objects under it, and each row keeps its storage_key: a new name would move
// every object.
const artifactKeyPrefix = "evidence/"

func artifactStorageKey(organizationID int64, id uuid.UUID, t ArtifactType) string {
	return fmt.Sprintf(artifactKeyPrefix+"org=%d/%s.%s", organizationID, id, t.t.extension)
}

func artifactIDOfStorageKey(key string) string {
	return strings.TrimSuffix(path.Base(key), path.Ext(key))
}

type Artifacts struct {
	db     *sql.DB
	bucket ObjectStore
	dir    string
}

// NewArtifacts keeps the rows through sqlite's write pool, and the
// bytes in bucket, or under dir when bucket is nil. The temporary files of
// uploads go in dir/tmp, which it empties: a file there is from an upload
// that stopped.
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

// Add stores an uploaded Artifact, and reports whether it is new. The
// same bytes again to the same Agent session give the row of the first
// upload, and store nothing, while that row is within its Organization's
// Artifact Retention. A row past it is deleted first, as the next run of
// Artifact Retention would delete it, and the upload gets a new row.
// The bytes are stored before the row, so a row always has its bytes.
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

func (e *Artifacts) insert(ctx context.Context, file Artifact) (bool, error) {
	var chapters sql.NullString
	if file.Chapters != nil {
		text, err := json.Marshal(file.Chapters)
		if err != nil {
			return false, err
		}
		chapters = sql.NullString{String: string(text), Valid: true}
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
	uploaded_by_user_id, created_at, deleted_at`

func (e *Artifacts) find(ctx context.Context, organizationID int64, sessionID uuid.UUID, hash string) (Artifact, bool, error) {
	return scanArtifact(e.db.QueryRowContext(ctx, "SELECT "+artifactColumns+` FROM artifacts
		WHERE organization_id = ? AND agent_session_id = ? AND sha256 = ? AND deleted_at IS NULL`, organizationID, sessionID.String(), hash))
}

func (e *Artifacts) Artifact(ctx context.Context, id uuid.UUID) (Artifact, bool, error) {
	return scanArtifact(e.db.QueryRowContext(ctx, "SELECT "+artifactColumns+" FROM artifacts WHERE id = ?", id.String()))
}

// OpenArtifact reads length bytes of file's bytes from offset. The
// caller closes the reader.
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
	var caption, deletedAt sql.NullString
	var userID sql.NullInt64
	err := row.Scan(&id, &file.OrganizationID, &sessionID, &file.SHA256, &caption, &file.ContentType, &file.ByteSize,
		&file.StorageKey, &userID, &createdAt, &deletedAt)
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
	return file, true, nil
}

func parseRailsTime(text string) (time.Time, error) {
	return time.ParseInLocation("2006-01-02 15:04:05.999999999", text, time.UTC)
}

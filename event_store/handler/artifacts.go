package handler

import (
	"context"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"github.com/solidtrace/event_store/auth"
	"github.com/solidtrace/event_store/pkg/clock"
	"github.com/solidtrace/event_store/pkg/logger"
	"github.com/solidtrace/event_store/storage"
)

type Artifacts interface {
	Add(ctx context.Context, upload storage.ArtifactUpload) (storage.Artifact, bool, error)
	Artifact(ctx context.Context, id uuid.UUID) (storage.Artifact, bool, error)
	OpenArtifact(ctx context.Context, file storage.Artifact, offset, length int64) (io.ReadCloser, error)
	Change(ctx context.Context, id uuid.UUID, change storage.ArtifactChange) (storage.Artifact, error)
	Delete(ctx context.Context, id uuid.UUID, byUserID int64, at time.Time) (storage.Artifact, error)
}

const artifactCaptionLimit = 200

const artifactTimeout = 10 * time.Minute

func (h *AgentHandler) UploadArtifact(c *fiber.Ctx) error {
	token := agentToken(c)
	projectID, sessionID, ok, err := h.agentSessionOf(c, token)
	if !ok {
		return err
	}
	session, known, _, err := h.files.AgentSessionFiles(projectID, sessionID)
	if err != nil {
		logger.L.Error("Failed to read an Agent session", "project_id", projectID, "session_id", sessionID, "error", err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "The Agent session could not be read. Try again later."})
	}
	if known && anotherPersonsSession(token, session) {
		return anotherPersons(c, sessionID)
	}
	caption, ok, err := artifactCaption(c)
	if !ok {
		return err
	}
	if len(c.Request().Body()) == 0 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "The body is empty: send the bytes of the file."})
	}
	upload, ok, err := artifactFileOfBody(c)
	if !ok {
		return err
	}

	ctx, cancel := context.WithTimeout(c.UserContext(), artifactTimeout)
	defer cancel()
	file, created, err := h.artifacts.Add(ctx, storage.ArtifactUpload{
		OrganizationID: token.Organization.ID,
		AgentSessionID: sessionID,
		UserID:         token.UserID,
		Caption:        caption,
		ContentType:    upload.ContentType,
		Bytes:          upload.Bytes,
		At:             h.clock.Now(),
	})
	if err != nil {
		logger.L.Error("Failed to store an Artifact", "organization_id", token.Organization.ID, "session_id", sessionID, "error", err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "The Artifact could not be stored. Try again later."})
	}
	link, ok, err := h.artifactLink(c, token, file.ID)
	if !ok {
		return err
	}
	status := fiber.StatusOK
	if created {
		status = fiber.StatusCreated
	}
	return c.Status(status).JSON(fiber.Map{
		"id":           file.ID.String(),
		"url":          link,
		"content_type": file.ContentType,
		"byte_size":    file.ByteSize,
	})
}

func (h *AgentHandler) artifactLink(c *fiber.Ctx, token auth.Token, id uuid.UUID) (string, bool, error) {
	consoleURL, err := h.settings.ConsoleURL()
	if err != nil {
		logger.L.Error("Failed to read the Console URL", "error", err)
		return "", false, c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "The Console URL could not be read. Try again later."})
	}
	if consoleURL == "" {
		consoleURL = h.consoleURL
	}
	return fmt.Sprintf("%s/%s/artifacts/%s", consoleURL, token.Organization.Slug, id), true, nil
}

func artifactCaption(c *fiber.Ctx) (string, bool, error) {
	caption := strings.TrimSpace(c.Query("caption"))
	if !utf8.ValidString(caption) || utf8.RuneCountInString(caption) > artifactCaptionLimit {
		return "", false, c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": fmt.Sprintf("Send a caption of at most %d characters, in UTF-8.", artifactCaptionLimit)})
	}
	return caption, true, nil
}

// artifactFileOfBody checks a body that is not empty as the file of an
// Artifact.
func artifactFileOfBody(c *fiber.Ctx) (storage.ArtifactFile, bool, error) {
	body := c.Request().Body()
	if len(body) > storage.MaxArtifactBytes {
		return storage.ArtifactFile{}, false, c.Status(fiber.StatusRequestEntityTooLarge).JSON(fiber.Map{
			"error": fmt.Sprintf("An Artifact is at most %d MiB; this one has %d bytes.", storage.MaxArtifactBytes>>20, len(body))})
	}
	contentType, known := storage.ArtifactContentType(body)
	if coding, err := contentCoding(c.Get(fiber.HeaderContentEncoding)); err != nil || coding != "" || !known {
		return storage.ArtifactFile{}, false, c.Status(fiber.StatusUnsupportedMediaType).JSON(fiber.Map{
			"error": "An Artifact is a PNG, JPEG, WebP or GIF image, an MP4 or WebM video, an HTML page in UTF-8, or a Markdown text file in UTF-8, sent as its bytes with no Content-Encoding."})
	}
	if len(body) > contentType.MaxBytes() {
		return storage.ArtifactFile{}, false, c.Status(fiber.StatusRequestEntityTooLarge).JSON(fiber.Map{
			"error": fmt.Sprintf("An Artifact of type %s is at most %d MiB; this one has %d bytes.", contentType.Name(), contentType.MaxBytes()>>20, len(body))})
	}
	return storage.ArtifactFile{ContentType: contentType, Bytes: body}, true, nil
}

type ArtifactsHandler struct {
	files Artifacts
	clock clock.Clock
}

func NewArtifactsHandler(files Artifacts, clock clock.Clock) *ArtifactsHandler {
	return &ArtifactsHandler{files: files, clock: clock}
}

// Console checks who can change or delete an Artifact before it calls
// PATCH and DELETE.
func RegisterArtifactQueryRoutes(app *fiber.App, h *ArtifactsHandler) {
	app.Get("/artifacts/:id", h.Show)
	app.Get("/artifacts/:id/content", h.Content)
	app.Patch("/artifacts/:id", h.Change)
	app.Delete("/artifacts/:id", h.Delete)
}

func (h *ArtifactsHandler) find(c *fiber.Ctx) (storage.Artifact, bool, error) {
	id, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return storage.Artifact{}, false, nil
	}
	file, found, err := h.files.Artifact(c.UserContext(), id)
	if err != nil {
		logger.L.Error("Failed to read an Artifact", "id", id, "error", err)
	}
	return file, found, err
}

func answerNoArtifact(c *fiber.Ctx, err error) error {
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Internal error"})
	}
	return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "No such Artifact"})
}

func (h *ArtifactsHandler) Show(c *fiber.Ctx) error {
	file, found, err := h.find(c)
	if err != nil || !found {
		return answerNoArtifact(c, err)
	}
	return c.JSON(artifactRow(file))
}

func artifactRow(file storage.Artifact) fiber.Map {
	answer := fiber.Map{
		"id":                  file.ID.String(),
		"organization_id":     file.OrganizationID,
		"agent_session_id":    file.AgentSessionID.String(),
		"sha256":              file.SHA256,
		"caption":             nil,
		"content_type":        file.ContentType,
		"byte_size":           file.ByteSize,
		"uploaded_by_user_id": nil,
		"created_at":          file.CreatedAt,
		"deleted_at":          file.DeletedAt,
		"deleted_by_user_id":  nil,
		"changed_at":          file.ChangedAt,
	}
	if file.Caption != "" {
		answer["caption"] = file.Caption
	}
	if file.UploadedByUserID != 0 {
		answer["uploaded_by_user_id"] = file.UploadedByUserID
	}
	if file.DeletedByUserID != 0 {
		answer["deleted_by_user_id"] = file.DeletedByUserID
	}
	return answer
}

func (h *ArtifactsHandler) Content(c *fiber.Ctx) error {
	file, found, err := h.find(c)
	if err != nil || !found {
		return answerNoArtifact(c, err)
	}
	if file.DeletedAt != nil {
		return c.Status(fiber.StatusGone).JSON(fiber.Map{"error": "This Artifact is deleted", "deleted_at": file.DeletedAt})
	}
	offset, length, status := int64(0), file.ByteSize, fiber.StatusOK
	if header := c.Get(fiber.HeaderRange); header != "" {
		switch r := byteRange(header, file.ByteSize); r.kind {
		case outsideFile:
			c.Set(fiber.HeaderContentRange, fmt.Sprintf("bytes */%d", file.ByteSize))
			return c.Status(fiber.StatusRequestedRangeNotSatisfiable).JSON(fiber.Map{"error": "The range is outside the file"})
		case partOfFile:
			offset, length, status = r.start, r.end-r.start+1, fiber.StatusPartialContent
			c.Set(fiber.HeaderContentRange, fmt.Sprintf("bytes %d-%d/%d", r.start, r.end, file.ByteSize))
		}
	}
	// The body streams after this returns, so the read's context ends when
	// the stream closes.
	ctx, cancel := context.WithTimeout(context.Background(), artifactTimeout)
	reader, err := h.files.OpenArtifact(ctx, file, offset, length)
	if err != nil {
		cancel()
		logger.L.Error("Failed to read an Artifact's bytes", "id", file.ID, "error", err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Internal error"})
	}
	c.Set(fiber.HeaderContentType, file.ContentType)
	c.Set(fiber.HeaderAcceptRanges, "bytes")
	return c.Status(status).SendStream(cancelOnClose{reader, cancel}, int(length))
}

type cancelOnClose struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (r cancelOnClose) Close() error {
	defer r.cancel()
	return r.ReadCloser.Close()
}

type rangeKind int

const (
	wholeFile rangeKind = iota
	partOfFile
	outsideFile
)

type fileRange struct {
	kind       rangeKind
	start, end int64
}

func byteRange(header string, size int64) fileRange {
	spec, found := strings.CutPrefix(strings.TrimSpace(header), "bytes=")
	first, last, dash := strings.Cut(spec, "-")
	if !found || !dash || strings.Contains(spec, ",") {
		return fileRange{kind: wholeFile}
	}
	if first == "" {
		suffix, err := strconv.ParseInt(last, 10, 64)
		if err != nil || suffix < 0 {
			return fileRange{kind: wholeFile}
		}
		if suffix == 0 {
			return fileRange{kind: outsideFile}
		}
		return fileRange{kind: partOfFile, start: max(size-suffix, 0), end: size - 1}
	}
	start, err := strconv.ParseInt(first, 10, 64)
	if err != nil || start < 0 {
		return fileRange{kind: wholeFile}
	}
	end := size - 1
	if last != "" {
		if end, err = strconv.ParseInt(last, 10, 64); err != nil || end < start {
			return fileRange{kind: wholeFile}
		}
	}
	if start >= size {
		return fileRange{kind: outsideFile}
	}
	return fileRange{kind: partOfFile, start: start, end: min(end, size-1)}
}

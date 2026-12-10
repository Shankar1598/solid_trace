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
	"github.com/solidtrace/event_store/pkg/logger"
	"github.com/solidtrace/event_store/storage"
)

type Artifacts interface {
	Add(ctx context.Context, upload storage.ArtifactUpload) (storage.Artifact, bool, error)
	Artifact(ctx context.Context, id uuid.UUID) (storage.Artifact, bool, error)
	OpenArtifact(ctx context.Context, file storage.Artifact, offset, length int64) (io.ReadCloser, error)
}

const artifactCaptionLimit = 200

const artifactTimeout = 10 * time.Minute

// UploadArtifact stores one Artifact of an Agent session: the body
// is its bytes, and the query can give a caption. The type is found from
// the bytes: PNG, JPEG, WebP, GIF, MP4 or WebM, else HTML when the bytes are
// text that starts as an HTML page, else Markdown when they are text, else
// 415. A file over 32 MiB, an HTML file over 8 MiB, or a Markdown file over
// 1 MiB, gets 413. An Agent session that another person uploaded gets 403,
// as UploadAgentFile answers. The file can come before its Agent session.
//
// 201 answers the new file's id, its Console URL, its type and its size.
// The same bytes again to the same Agent session answer 200 with the first
// upload's row, and store nothing.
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
	caption := strings.TrimSpace(c.Query("caption"))
	if !utf8.ValidString(caption) || utf8.RuneCountInString(caption) > artifactCaptionLimit {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": fmt.Sprintf("Send a caption of at most %d characters, in UTF-8.", artifactCaptionLimit)})
	}
	body := c.Request().Body()
	if len(body) > storage.MaxArtifactBytes {
		return c.Status(fiber.StatusRequestEntityTooLarge).JSON(fiber.Map{
			"error": fmt.Sprintf("An Artifact is at most %d MiB; this one has %d bytes.", storage.MaxArtifactBytes>>20, len(body))})
	}
	if len(body) == 0 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "The body is empty: send the bytes of the file."})
	}
	contentType, known := storage.ArtifactContentType(body)
	if coding, err := contentCoding(c.Get(fiber.HeaderContentEncoding)); err != nil || coding != "" || !known {
		return c.Status(fiber.StatusUnsupportedMediaType).JSON(fiber.Map{
			"error": "An Artifact is a PNG, JPEG, WebP or GIF image, an MP4 or WebM video, an HTML page in UTF-8, or a Markdown text file in UTF-8, sent as its bytes with no Content-Encoding."})
	}
	if len(body) > contentType.MaxBytes() {
		return c.Status(fiber.StatusRequestEntityTooLarge).JSON(fiber.Map{
			"error": fmt.Sprintf("An Artifact of type %s is at most %d MiB; this one has %d bytes.", contentType.Name(), contentType.MaxBytes()>>20, len(body))})
	}

	ctx, cancel := context.WithTimeout(c.UserContext(), artifactTimeout)
	defer cancel()
	file, created, err := h.artifacts.Add(ctx, storage.ArtifactUpload{
		OrganizationID: token.Organization.ID,
		AgentSessionID: sessionID,
		UserID:         token.UserID,
		Caption:        caption,
		ContentType:    contentType,
		Bytes:          body,
		At:             h.clock.Now(),
	})
	if err != nil {
		logger.L.Error("Failed to store an Artifact", "organization_id", token.Organization.ID, "session_id", sessionID, "error", err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "The Artifact could not be stored. Try again later."})
	}
	consoleURL, err := h.settings.ConsoleURL()
	if err != nil {
		logger.L.Error("Failed to read the Console URL", "error", err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "The Console URL could not be read. Try again later."})
	}
	if consoleURL == "" {
		consoleURL = h.consoleURL
	}
	status := fiber.StatusOK
	if created {
		status = fiber.StatusCreated
	}
	return c.Status(status).JSON(fiber.Map{
		"id":           file.ID.String(),
		"url":          fmt.Sprintf("%s/%s/artifacts/%s", consoleURL, token.Organization.Slug, file.ID),
		"content_type": file.ContentType,
		"byte_size":    file.ByteSize,
	})
}

// ArtifactsHandler serves Console's reads of Artifacts on the
// loopback query listener. Console checks that the person is a member of
// the file's Organization.
type ArtifactsHandler struct {
	files Artifacts
}

func NewArtifactsHandler(files Artifacts) *ArtifactsHandler {
	return &ArtifactsHandler{files: files}
}

func RegisterArtifactQueryRoutes(app *fiber.App, h *ArtifactsHandler) {
	app.Get("/artifacts/:id", h.Show)
	app.Get("/artifacts/:id/content", h.Content)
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
	}
	if file.Caption != "" {
		answer["caption"] = file.Caption
	}
	if file.UploadedByUserID != 0 {
		answer["uploaded_by_user_id"] = file.UploadedByUserID
	}
	return c.JSON(answer)
}

// Content answers GET /artifacts/:id/content: the file's bytes, 200 for all
// of them, or 206 for the one range of a Range header. 410 when Artifact
// Retention deleted them.
func (h *ArtifactsHandler) Content(c *fiber.Ctx) error {
	file, found, err := h.find(c)
	if err != nil || !found {
		return answerNoArtifact(c, err)
	}
	if file.DeletedAt != nil {
		return c.Status(fiber.StatusGone).JSON(fiber.Map{"error": "Artifact Retention deleted this Artifact", "deleted_at": file.DeletedAt})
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

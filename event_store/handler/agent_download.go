package handler

import (
	"archive/tar"
	"bufio"
	"context"
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"github.com/solidtrace/event_store/pkg/logger"
	"github.com/solidtrace/event_store/storage"
)

const ScopeSessionsRead = "sessions:read"

const ScopeSessionsDownload = "sessions:download"

const agentDownloadTimeout = 10 * time.Minute

const agentDownloadsAtOnce = 2

const agentDownloadRetryAfter = "5"

const AgentSessionFlagsHeader = "SolidTrace-Agent-Session-Flags"

const (
	paxVersion     = "SOLIDTRACE.version"
	paxStartOffset = "SOLIDTRACE.start_offset"
	paxEndOffset   = "SOLIDTRACE.end_offset"
	paxFlags       = "SOLIDTRACE.flags"
	paxMissing     = "SOLIDTRACE.missing"
)

type AgentDownloads interface {
	AgentDownloadFiles(ctx context.Context, projectID uint32, sessionID uuid.UUID) ([]storage.AgentDownloadFile, error)
	ReadAgentDownload(ctx context.Context, projectID uint32, sessionID uuid.UUID, files []storage.AgentDownloadFile, write func(file int, bytes []byte) error) error
}

func (h *AgentHandler) DownloadAgentSession(c *fiber.Ctx) error {
	token := agentToken(c)
	if token.AgentSessionIDs == nil && !token.Has(ScopeSessionsDownload) {
		return c.Status(fiber.StatusForbidden).JSON(fiber.Map{
			"error": "A download needs a token with sessions:download, or with sessions:read for a list of Agent session ids, and this token has neither."})
	}
	projectID, sessionID, ok, err := h.agentSessionOf(c, token)
	if !ok {
		return err
	}
	session, known, states, err := h.files.AgentSessionFiles(projectID, sessionID)
	if err != nil {
		logger.L.Error("Failed to read an Agent session's files", "project_id", projectID, "session_id", sessionID, "error", err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "The Agent session could not be read. Try again later."})
	}
	if !known {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{
			"error": fmt.Sprintf("The server has no Agent session %s.", sessionID)})
	}
	inserted, err := h.files.AgentFilesInserted(projectID, states)
	if err != nil {
		logger.L.Error("Failed to read Agent file processing's cursor", "project_id", projectID, "error", err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "The Agent session could not be read. Try again later."})
	}
	if !inserted {
		c.Set(fiber.HeaderRetryAfter, "1")
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{
			"error": "The last uploads of this Agent session are stored but not yet ready to download. Try again in a second."})
	}
	release := func() {}
	if !token.Child {
		var refusal string
		if release, refusal = h.reading.take(token.UserID); refusal != "" {
			c.Set(fiber.HeaderRetryAfter, agentDownloadRetryAfter)
			return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{"error": refusal})
		}
	}
	files, err := h.downloads.AgentDownloadFiles(c.UserContext(), projectID, sessionID)
	if err != nil {
		release()
		logger.L.Error("Failed to read an Agent session's files", "project_id", projectID, "session_id", sessionID, "error", err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "The Agent session could not be read. Try again later."})
	}
	files = withDroppedFiles(files, states)

	flags := storage.AgentFlagNames(session.Flags)
	for _, f := range files {
		if f.Partial() {
			flags = append(flags, "partial")
			break
		}
	}
	c.Set(fiber.HeaderContentType, "application/x-tar")
	c.Set(AgentSessionFlagsHeader, strings.Join(flags, ", "))

	reader, writer := io.Pipe()
	go h.sendDownload(writer, agentDownloadTimeout, release, projectID, sessionID, files)
	c.Context().SetBodyStream(reader, -1)
	return nil
}

const downloadsBusy = "The server sends as many downloads as it can now."

type downloadLimit struct {
	mu     sync.Mutex
	people map[int64]struct{}
}

func (l *downloadLimit) take(user int64) (release func(), refusal string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, ok := l.people[user]; ok {
		return nil, downloadsBusy + " It sends 1 download at a time to each person, and another download " +
			"of yours reads now. Try again when it ends."
	}
	if len(l.people) >= agentDownloadsAtOnce {
		return nil, downloadsBusy + " Try again in a few seconds."
	}
	l.people[user] = struct{}{}
	return func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		delete(l.people, user)
	}, ""
}

// fasthttp closes the body reader at the end of the answer, also when the
// client goes away, which makes the next write fail.
func (h *AgentHandler) sendDownload(w *io.PipeWriter, timeout time.Duration, release func(), projectID uint32, sessionID uuid.UUID, files []storage.AgentDownloadFile) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	stop := context.AfterFunc(ctx, func() { w.CloseWithError(ctx.Err()) })
	defer stop()
	err := h.writeDownload(ctx, w, projectID, sessionID, files)
	release()
	if err != nil {
		logger.L.Error("Failed to send an Agent session's download", "project_id", projectID, "session_id", sessionID, "error", err)
	}
	w.CloseWithError(err)
}

func (h *AgentHandler) writeDownload(ctx context.Context, w io.Writer, projectID uint32, sessionID uuid.UUID, files []storage.AgentDownloadFile) error {
	buffered := bufio.NewWriterSize(w, 256<<10)
	archive := tar.NewWriter(buffered)
	next := 0
	headersUpTo := func(file int) error {
		for ; next <= file; next++ {
			if err := archive.WriteHeader(downloadHeader(files[next])); err != nil {
				return err
			}
		}
		return nil
	}
	err := h.downloads.ReadAgentDownload(ctx, projectID, sessionID, files, func(file int, bytes []byte) error {
		if err := headersUpTo(file); err != nil {
			return err
		}
		_, err := archive.Write(bytes)
		return err
	})
	if err != nil {
		return err
	}
	if err := headersUpTo(len(files) - 1); err != nil {
		return err
	}
	if err := archive.Close(); err != nil {
		return err
	}
	return buffered.Flush()
}

func downloadHeader(f storage.AgentDownloadFile) *tar.Header {
	records := map[string]string{
		paxVersion:     strconv.FormatUint(uint64(f.Version), 10),
		paxStartOffset: strconv.FormatUint(f.StartOffset, 10),
		paxEndOffset:   strconv.FormatUint(f.EndOffset, 10),
	}
	var flags, missing []string
	if f.Partial() {
		flags = append(flags, "partial")
	}
	if len(f.Missing) > 0 {
		flags = append(flags, "cut")
		for _, r := range f.Missing {
			missing = append(missing, fmt.Sprintf("%d-%d", r.From, r.To))
		}
		records[paxMissing] = strings.Join(missing, ",")
	}
	if len(flags) > 0 {
		records[paxFlags] = strings.Join(flags, ",")
	}
	return &tar.Header{
		Typeflag:   tar.TypeReg,
		Name:       f.Path,
		Size:       int64(f.Size),
		Mode:       0o600,
		ModTime:    time.Unix(0, 0),
		Format:     tar.FormatPAX,
		PAXRecords: records,
	}
}

func withDroppedFiles(files []storage.AgentDownloadFile, states []storage.AgentFileState) []storage.AgentDownloadFile {
	held := make(map[string]bool, len(files))
	for _, f := range files {
		held[f.Path] = true
	}
	var all []storage.AgentDownloadFile
	i := 0
	for _, s := range states {
		if held[s.Path] {
			continue
		}
		for ; i < len(files) && files[i].Path < s.Path; i++ {
			all = append(all, files[i])
		}
		all = append(all, storage.AgentDownloadFile{Path: s.Path, Version: s.Version, StartOffset: s.EndOffset, EndOffset: s.EndOffset})
	}
	return append(all, files[i:]...)
}

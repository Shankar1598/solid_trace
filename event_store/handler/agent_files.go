package handler

import (
	"errors"
	"fmt"
	"path"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"github.com/solidtrace/event_store/auth"
	"github.com/solidtrace/event_store/captured"
	"github.com/solidtrace/event_store/pkg/logger"
	"github.com/solidtrace/event_store/storage"
)

const (
	agentUnitLimit = 32 << 20
	agentBodyLimit = agentUnitLimit + 1<<20
	agentPathLimit = 1024
)

type AgentFiles interface {
	WriteAgentFileUnit(projectID uint32, upload storage.AgentUpload) (storage.AgentFileState, bool, error)
	AgentSessionFiles(projectID uint32, sessionID uuid.UUID) (storage.AgentSession, bool, []storage.AgentFileState, error)
	AgentFilesInserted(projectID uint32, files []storage.AgentFileState) (bool, error)
	AgentFilesParsed(projectID uint32, files []storage.AgentFileState) (bool, error)
}

func (h *AgentHandler) agentSessionOf(c *fiber.Ctx, token auth.Token) (projectID uint32, sessionID uuid.UUID, ok bool, err error) {
	text := c.Params("session_id")
	sessionID, parseErr := uuid.Parse(text)
	if parseErr != nil || len(text) != 36 {
		return 0, uuid.Nil, false, c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": fmt.Sprintf("%q is not an Agent session id: send the UUID that the harness gives it.", text)})
	}
	if token.AgentSessionIDs != nil && !limitHas(token.AgentSessionIDs, sessionID) {
		return 0, uuid.Nil, false, c.Status(fiber.StatusForbidden).JSON(fiber.Map{
			"error": fmt.Sprintf("This token is limited to the Agent sessions of a Run, and %s is not one of them.", sessionID)})
	}
	projectID, ok, err = h.agentProjectOf(c, token)
	return projectID, sessionID, ok, err
}

func (h *AgentHandler) agentProjectOf(c *fiber.Ctx, token auth.Token) (projectID uint32, ok bool, err error) {
	projectID, on, err := h.settings.AgentProject(token.Organization.ID)
	if err != nil {
		logger.L.Error("Failed to find the Agent Project", "organization_id", token.Organization.ID, "error", err)
		return 0, false, c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "The Agent Project could not be read. Try again later."})
	}
	if !on {
		return 0, false, c.Status(fiber.StatusForbidden).JSON(fiber.Map{
			"error": fmt.Sprintf("Agent sessions are off in %s. An Admin turns them on in Console on Settings → Agent sessions.",
				token.Organization.Name)})
	}
	return projectID, true, nil
}

func limitHas(ids []string, sessionID uuid.UUID) bool {
	for _, id := range ids {
		if strings.EqualFold(id, sessionID.String()) {
			return true
		}
	}
	return false
}

func limitedToARun(token auth.Token) bool {
	return token.AgentSessionIDs != nil
}

func anotherPersonsSession(token auth.Token, session storage.AgentSession) bool {
	return !limitedToARun(token) && session.UserID != token.UserID
}

func anotherPersons(c *fiber.Ctx, sessionID uuid.UUID) error {
	return c.Status(fiber.StatusForbidden).JSON(fiber.Map{
		"error": fmt.Sprintf("Agent session %s was uploaded by another person. Only its person, or a token of its Run, adds to it.", sessionID)})
}

func (h *AgentHandler) AgentSessionFiles(c *fiber.Ctx) error {
	token := agentToken(c)
	projectID, sessionID, ok, err := h.agentSessionOf(c, token)
	if !ok {
		return err
	}
	session, known, files, err := h.files.AgentSessionFiles(projectID, sessionID)
	if err != nil {
		logger.L.Error("Failed to read an Agent session's files", "project_id", projectID, "session_id", sessionID, "error", err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "The Agent session could not be read. Try again later."})
	}
	answer := fiber.Map{"agent_session": nil, "files": []fiber.Map{}}
	if !known {
		return c.JSON(answer)
	}
	if anotherPersonsSession(token, session) && !token.Has(ScopeSessionsDownload) {
		return anotherPersons(c, sessionID)
	}
	list := make([]fiber.Map, len(files))
	for i, f := range files {
		list[i] = fiber.Map{"path": f.Path, "version": f.Version, "end_offset": f.EndOffset, "content_hash": f.ContentHash}
	}
	answer["agent_session"] = fiber.Map{
		"id":                sessionID.String(),
		"person":            fiber.Map{"user_id": session.UserID},
		"harness":           session.Harness,
		"repository":        session.Repository,
		"folder":            session.Folder,
		"run_id":            session.RunID,
		"project":           session.Project,
		"parent_session_id": session.ParentSessionID,
		"flags":             storage.AgentFlagNames(session.Flags),
	}
	answer["files"] = list
	return c.JSON(answer)
}

func (h *AgentHandler) UploadAgentFile(c *fiber.Ctx) error {
	token := agentToken(c)
	projectID, sessionID, ok, err := h.agentSessionOf(c, token)
	if !ok {
		return err
	}
	unit, problem := agentUnitOf(c, token)
	if problem == "" && unit.Session.ParentSessionID == sessionID.String() {
		problem = "Send parent_session_id, the Agent session that this one came from: not its own id."
	}
	if problem != "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": problem})
	}
	if token.AgentSessionIDs == nil {
		if ok, err := h.capturedRepository(c, token, unit.Session.Repository); !ok {
			return err
		}
	}
	coding, err := contentCoding(c.Get(fiber.HeaderContentEncoding))
	if err != nil {
		return renderBodyError(c, err)
	}
	body, err := decodeBody(c.Request().Body(), coding)
	if err != nil {
		return renderBodyError(c, err)
	}
	if len(body) == 0 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "The body is empty: send the bytes of the unit."})
	}
	whole := unit.Size == 0 || unit.Size == uint64(len(body))
	if whole && strings.HasSuffix(unit.Path, ".jsonl") && body[len(body)-1] != '\n' {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "A unit of a .jsonl file is whole lines: send the bytes up to the last newline."})
	}
	if body, problem = cutUnit(&unit, body); problem != "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": problem})
	}
	patterns, err := h.redaction.Current()
	if err != nil {
		logger.L.Error("Failed to read the Redaction patterns", "error", err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "The Redaction patterns could not be read, so nothing was stored. Try again later. " +
				"If this goes on, an Instance admin checks the extra patterns on Settings → Instance."})
	}
	patterns.Unit(body, strings.HasSuffix(unit.Path, ".jsonl"))
	unit.SessionID = sessionID
	unit.Bytes = body
	unit.StoredAt = h.clock.Now().UTC()

	state, stored, err := h.files.WriteAgentFileUnit(projectID, storage.AgentUpload{Unit: unit, AnyPerson: token.AgentSessionIDs != nil})
	var conflict *storage.AgentUploadConflict
	switch {
	case errors.As(err, &conflict):
		return c.Status(fiber.StatusConflict).JSON(fiber.Map{
			"error": conflict.Reason, "path": conflict.State.Path, "version": conflict.State.Version,
			"end_offset": conflict.State.EndOffset,
		})
	case errors.Is(err, storage.ErrAgentSessionOfAnotherPerson):
		return anotherPersons(c, sessionID)
	case errors.Is(err, storage.ErrAgentSessionOfAnotherRun):
		return c.Status(fiber.StatusForbidden).JSON(fiber.Map{
			"error": fmt.Sprintf("Agent session %s is not an Agent session of Run %s. A Run's token adds only to its Run's Agent sessions.",
				sessionID, unit.Session.RunID)})
	case errors.Is(err, storage.ErrShuttingDown):
		c.Set(fiber.HeaderRetryAfter, retryAfterSeconds)
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{"error": "The server is shutting down. Try again in a few seconds."})
	case err != nil:
		logger.L.Error("Failed to store an Agent session's unit", "project_id", projectID, "session_id", sessionID, "error", err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "The unit could not be stored. Try again later."})
	}
	if stored {
		h.notifyFiles(projectID)
	}
	return c.JSON(fiber.Map{"path": state.Path, "version": state.Version, "end_offset": state.EndOffset, "stored": stored})
}

func agentUnitOf(c *fiber.Ctx, token auth.Token) (storage.AgentFileUnit, string) {
	unit := storage.AgentFileUnit{
		Path:        c.Query("path"),
		ContentHash: c.Query("content_hash"),
		Session: storage.AgentSession{
			UserID:     token.UserID,
			Harness:    strings.TrimSpace(c.Query("harness")),
			Repository: strings.TrimSpace(c.Query("repository")),
			Folder:     strings.Trim(strings.TrimSpace(c.Query("folder")), "/"),
			RunID:      strings.TrimSpace(c.Query("run_id")),
			Project:    strings.TrimSpace(c.Query("project")),
		},
	}
	if problem := relativePathProblem("path", unit.Path); problem != "" {
		return unit, problem
	}
	version, err := strconv.ParseUint(c.Query("version"), 10, 32)
	if err != nil || version == 0 {
		return unit, "Send version, the version of the path: a whole number from 1."
	}
	unit.Version = uint32(version)
	if unit.Offset, err = strconv.ParseUint(c.Query("offset"), 10, 64); err != nil {
		return unit, "Send offset, where the unit starts in the file: a whole number from 0."
	}
	if unit.Session.Harness == "" {
		return unit, "Send harness, the name of the coding agent, as claude-code."
	}
	if !repositoryShape(unit.Session.Repository) {
		return unit, "Send repository, the matched remote, as host/workspace/name."
	}
	if unit.Session.Folder != "" {
		if problem := relativePathProblem("folder", unit.Session.Folder); problem != "" {
			return unit, problem
		}
	}
	limited := token.AgentSessionIDs != nil
	if limited && (unit.Session.RunID == "" || unit.Session.Project == "") {
		return unit, "A token of a Run sends run_id and project, the Run and its Project."
	}
	if !limited && (unit.Session.RunID != "" || unit.Session.Project != "") {
		return unit, "Only a token of a Run sends run_id and project."
	}
	if !strings.HasSuffix(unit.Path, ".jsonl") && (unit.Offset != 0 || unit.ContentHash == "") {
		return unit, "A file that is not .jsonl is uploaded whole: send it at offset 0 with its content_hash."
	}
	if parent := strings.TrimSpace(c.Query("parent_session_id")); parent != "" {
		id, err := uuid.Parse(parent)
		if err != nil {
			return unit, "Send parent_session_id, the Agent session that this one came from: a UUID."
		}
		unit.Session.ParentSessionID = id.String()
	}
	if size := c.Query("size"); size != "" {
		if unit.Size, err = strconv.ParseUint(size, 10, 64); err != nil {
			return unit, "Send size, the size of the unit on disk: a whole number."
		}
	}
	return unit, ""
}

func cutUnit(unit *storage.AgentFileUnit, body []byte) ([]byte, string) {
	size := max(unit.Size, uint64(len(body)))
	if unit.Size != 0 && unit.Size < uint64(len(body)) {
		return body, fmt.Sprintf("The size %d is less than the %d bytes of the body.", unit.Size, len(body))
	}
	if size > uint64(len(body)) && len(body) != agentUnitLimit {
		return body, fmt.Sprintf("A unit over %d bytes is sent as its first %d bytes with its size; this body has %d bytes.",
			agentUnitLimit, agentUnitLimit, len(body))
	}
	if size <= agentUnitLimit {
		unit.Size = 0
		return body, ""
	}
	unit.Size = size
	unit.Flags |= storage.AgentFlagCut
	return body[:agentUnitLimit], ""
}

func (h *AgentHandler) capturedRepository(c *fiber.Ctx, token auth.Token, repository string) (ok bool, err error) {
	entries, err := h.settings.CapturedRepositories(token.Organization.ID)
	if err != nil {
		logger.L.Error("Failed to read the captured repositories", "organization_id", token.Organization.ID, "error", err)
		return false, c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "The captured repositories could not be read. Try again later."})
	}
	for _, entry := range entries {
		if captured.Matches(entry, repository) {
			return true, nil
		}
	}
	return false, c.Status(fiber.StatusForbidden).JSON(fiber.Map{"error": fmt.Sprintf(
		"The repository %s is not in the captured repositories of %s, so its Agent sessions are not uploaded. An Admin adds it in Console on Settings → Agent sessions.",
		repository, token.Organization.Name)})
}

func relativePathProblem(name, p string) string {
	switch {
	case p == "":
		return fmt.Sprintf("Send %s, a path relative to its root.", name)
	case len(p) > agentPathLimit:
		return fmt.Sprintf("The %s is longer than %d bytes.", name, agentPathLimit)
	case !utf8.ValidString(p) || strings.ContainsAny(p, "\\\x00"):
		return fmt.Sprintf("The %s must be UTF-8 with / between its parts.", name)
	case strings.HasPrefix(p, "/") || path.Clean(p) != p || p == "." || p == ".." || strings.HasPrefix(p, "../"):
		return fmt.Sprintf("The %s %q must be relative to its root, with no . or .. part.", name, p)
	}
	return ""
}

func repositoryShape(repository string) bool {
	parts := strings.Split(repository, "/")
	if len(parts) < 3 {
		return false
	}
	for _, part := range parts {
		if part == "" {
			return false
		}
	}
	return true
}

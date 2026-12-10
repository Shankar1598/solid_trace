package handler

import (
	"bytes"
	"context"
	"mime"
	"path"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"github.com/solidtrace/event_store/pkg/logger"
	"github.com/solidtrace/event_store/storage"
)

type AgentArtifactHandler struct {
	files AgentDownloads
}

func NewAgentArtifactHandler(files AgentDownloads) *AgentArtifactHandler {
	return &AgentArtifactHandler{files: files}
}

func RegisterAgentArtifactRoute(app *fiber.App, h *AgentArtifactHandler) {
	app.Get("/api/:project_id/agent-sessions/:session_id/artifacts", h.Show)
}

const (
	agentArtifactTimeout = 30 * time.Second
	agentArtifactsDir    = "artifacts/"
)

func (h *AgentArtifactHandler) Show(c *fiber.Ctx) error {
	projectID, err := parseProjectID(c)
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "the Project id must be a number"})
	}
	sessionID, err := uuid.Parse(c.Params("session_id"))
	if err != nil {
		return c.Status(404).JSON(fiber.Map{"error": "No such Agent session"})
	}
	name := c.Query("path")
	if !artifactPath(name) {
		return c.Status(400).JSON(fiber.Map{"error": "path must be a file under artifacts/"})
	}

	ctx, cancel := context.WithTimeout(storage.TagRead(c.UserContext(), projectID, storage.ReadAgentSession), agentArtifactTimeout)
	defer cancel()
	files, err := h.files.AgentDownloadFiles(ctx, projectID, sessionID)
	if err != nil {
		logger.L.Error("Reading an Artifact failed", "project_id", projectID, "session_id", sessionID, "error", err)
		return c.Status(500).JSON(fiber.Map{"error": "Internal error"})
	}
	var file []storage.AgentDownloadFile
	for _, f := range files {
		if f.Path == name {
			file = []storage.AgentDownloadFile{f}
		}
	}
	if file == nil {
		return c.Status(404).JSON(fiber.Map{"error": "The Agent session has no such Artifact"})
	}
	var body bytes.Buffer
	if err := h.files.ReadAgentDownload(ctx, projectID, sessionID, file, func(_ int, b []byte) error {
		_, err := body.Write(b)
		return err
	}); err != nil {
		logger.L.Error("Reading an Artifact failed", "project_id", projectID, "session_id", sessionID, "error", err)
		return c.Status(500).JSON(fiber.Map{"error": "Internal error"})
	}
	c.Set(fiber.HeaderContentType, artifactType(name))
	return c.Send(body.Bytes())
}

func artifactPath(name string) bool {
	return strings.HasPrefix(name, agentArtifactsDir) && len(name) > len(agentArtifactsDir) &&
		path.Clean(name) == name && !strings.Contains(name, "\x00")
}

func artifactType(name string) string {
	switch strings.ToLower(path.Ext(name)) {
	case ".md":
		return "text/markdown; charset=utf-8"
	case ".txt", ".log":
		return "text/plain; charset=utf-8"
	}
	if kind := mime.TypeByExtension(path.Ext(name)); kind != "" {
		return kind
	}
	return "application/octet-stream"
}

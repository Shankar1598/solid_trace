package handler

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"github.com/solidtrace/event_store/auth"
	"github.com/solidtrace/event_store/pkg/logger"
	"github.com/solidtrace/event_store/storage"
)

func changeArtifact(c *fiber.Ctx, files Artifacts, id uuid.UUID, byUserID int64, at time.Time, typeOf artifactTyping) (storage.Artifact, bool, error) {
	change := storage.ArtifactChange{ByUserID: byUserID, At: at}
	if c.Context().QueryArgs().Has("caption") {
		caption, ok, err := artifactCaption(c)
		if !ok {
			return storage.Artifact{}, false, err
		}
		change.Caption = &caption
	}
	if len(c.Request().Body()) > 0 {
		file, ok, err := artifactFileOfBody(c, typeOf)
		if !ok {
			return storage.Artifact{}, false, err
		}
		change.File = &file
	}
	if change.Caption == nil && change.File == nil {
		return storage.Artifact{}, false, c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "Send a caption, a file as the body, or both."})
	}
	ctx, cancel := context.WithTimeout(c.UserContext(), artifactTimeout)
	defer cancel()
	file, err := files.Change(ctx, id, change)
	if err != nil {
		return storage.Artifact{}, false, answerArtifactChangeError(c, id, err)
	}
	return file, true, nil
}

func deleteArtifact(c *fiber.Ctx, files Artifacts, id uuid.UUID, byUserID int64, at time.Time) (storage.Artifact, bool, error) {
	ctx, cancel := context.WithTimeout(c.UserContext(), artifactTimeout)
	defer cancel()
	file, err := files.Delete(ctx, id, byUserID, at)
	if err != nil {
		return storage.Artifact{}, false, answerArtifactChangeError(c, id, err)
	}
	return file, true, nil
}

func answerArtifactChangeError(c *fiber.Ctx, id uuid.UUID, err error) error {
	status, text := fiber.StatusInternalServerError, "The Artifact could not be changed. Try again later."
	switch {
	case errors.Is(err, storage.ErrNoArtifact):
		status, text = fiber.StatusNotFound, "No such Artifact"
	case errors.Is(err, storage.ErrArtifactDeleted):
		status, text = fiber.StatusGone, "This Artifact is deleted, so it cannot change."
	case errors.Is(err, storage.ErrArtifactFileInUse):
		status, text = fiber.StatusConflict, "Another Artifact of this Agent session has the same file. Send another file, or use the link of that Artifact."
	case errors.Is(err, storage.ErrArtifactChangedMeanwhile):
		status, text = fiber.StatusConflict, "Another change of this Artifact came first. Try again."
	default:
		logger.L.Error("Failed to change an Artifact", "id", id, "error", err)
	}
	return c.Status(status).JSON(fiber.Map{"error": text})
}

func (h *AgentHandler) ChangeArtifact(c *fiber.Ctx) error {
	token := agentToken(c)
	file, ok, err := h.changeableArtifact(c, token)
	if !ok {
		return err
	}
	if file, ok, err = changeArtifact(c, h.artifacts, file.ID, token.UserID, h.clock.Now(), storage.ArtifactContentType); !ok {
		return err
	}
	link, ok, err := h.artifactLink(c, token, file.ID)
	if !ok {
		return err
	}
	return c.JSON(fiber.Map{
		"id":           file.ID.String(),
		"url":          link,
		"caption":      file.Caption,
		"content_type": file.ContentType,
		"byte_size":    file.ByteSize,
	})
}

func (h *AgentHandler) DeleteArtifact(c *fiber.Ctx) error {
	token := agentToken(c)
	file, ok, err := h.changeableArtifact(c, token)
	if !ok {
		return err
	}
	if file, ok, err = deleteArtifact(c, h.artifacts, file.ID, token.UserID, h.clock.Now()); !ok {
		return err
	}
	link, ok, err := h.artifactLink(c, token, file.ID)
	if !ok {
		return err
	}
	return c.JSON(fiber.Map{"id": file.ID.String(), "url": link, "deleted_at": file.DeletedAt})
}

func (h *AgentHandler) changeableArtifact(c *fiber.Ctx, token auth.Token) (storage.Artifact, bool, error) {
	text := c.Params("id")
	noSuch := func() error {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{
			"error": fmt.Sprintf("No Artifact %s in %s.", text, token.Organization.Name)})
	}
	id, err := uuid.Parse(text)
	if err != nil {
		return storage.Artifact{}, false, noSuch()
	}
	file, found, err := h.artifacts.Artifact(c.UserContext(), id)
	if err != nil {
		logger.L.Error("Failed to read an Artifact", "id", id, "error", err)
		return storage.Artifact{}, false, c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "The Artifact could not be read. Try again later."})
	}
	if !found || file.OrganizationID != token.Organization.ID {
		return storage.Artifact{}, false, noSuch()
	}
	if !canChangeArtifact(token, file) {
		return storage.Artifact{}, false, c.Status(fiber.StatusForbidden).JSON(fiber.Map{
			"error": fmt.Sprintf("Only the person who uploaded Artifact %s, a token of its Run, or an Admin of %s can change or delete it.",
				file.ID, token.Organization.Name)})
	}
	return file, true, nil
}

func canChangeArtifact(token auth.Token, file storage.Artifact) bool {
	if limitedToARun(token) {
		if !limitHas(token.AgentSessionIDs, file.AgentSessionID) {
			return false
		}
		if token.Child {
			return true
		}
	}
	return token.UserID == file.UploadedByUserID || token.Admin
}

func (h *ArtifactsHandler) Change(c *fiber.Ctx) error {
	id, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return answerNoArtifact(c, nil)
	}
	userID, ok, err := artifactUserID(c, "changes")
	if !ok {
		return err
	}
	typeOf := storage.ArtifactContentType
	if c.QueryBool("text") {
		typeOf = storage.TextArtifactContentType
	}
	file, ok, err := changeArtifact(c, h.files, id, userID, h.clock.Now(), typeOf)
	if !ok {
		return err
	}
	return c.JSON(artifactRow(file))
}

func (h *ArtifactsHandler) Delete(c *fiber.Ctx) error {
	id, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return answerNoArtifact(c, nil)
	}
	userID, ok, err := artifactUserID(c, "deletes")
	if !ok {
		return err
	}
	file, ok, err := deleteArtifact(c, h.files, id, userID, h.clock.Now())
	if !ok {
		return err
	}
	return c.JSON(artifactRow(file))
}

func artifactUserID(c *fiber.Ctx, verb string) (int64, bool, error) {
	userID, err := strconv.ParseInt(c.Query("user_id"), 10, 64)
	if err != nil || userID < 1 {
		return 0, false, c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": fmt.Sprintf("Send user_id, the id of the person who %s the Artifact.", verb)})
	}
	return userID, true, nil
}

package recorder

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
)

const ArtifactsPath = "/api/agent/v1/artifacts/"

type Artifact struct {
	ID, Session, Caption, ContentType string
	Bytes                             []byte
	Deleted                           bool
}

func (r *Recorder) Artifacts() []Artifact {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]Artifact, len(r.artifacts))
	for i, a := range r.artifacts {
		out[i] = *a
	}
	return out
}

func artifactType(file []byte) string {
	if t := http.DetectContentType(file); !strings.HasPrefix(t, "text/plain") {
		return t
	}
	return "text/markdown"
}

func (r *Recorder) answerArtifact(w http.ResponseWriter, status int, child *ChildToken, a *Artifact) {
	slug := r.answers[child.Secret].Organizations[0].Slug
	answerJSON(w, status, map[string]any{"id": a.ID, "url": r.URL() + "/" + slug + "/artifacts/" + a.ID,
		"content_type": a.ContentType, "byte_size": len(a.Bytes)})
}

func (r *Recorder) addArtifact(w http.ResponseWriter, req *http.Request, child *ChildToken, session string, file []byte) {
	a := &Artifact{ID: fmt.Sprintf("00000000-0000-4000-8000-%012d", len(r.artifacts)+1), Session: session,
		Caption: req.URL.Query().Get("caption"), ContentType: artifactType(file), Bytes: file}
	r.artifacts = append(r.artifacts, a)
	r.answerArtifact(w, http.StatusCreated, child, a)
}

func (r *Recorder) changeArtifact(w http.ResponseWriter, req *http.Request, call Call) {
	token, _ := strings.CutPrefix(call.Authorization, "Bearer ")
	id := strings.TrimPrefix(req.URL.Path, ArtifactsPath)
	r.mu.Lock()
	defer r.mu.Unlock()
	child := r.activeChild(token)
	if child == nil {
		answerJSON(w, http.StatusUnauthorized, map[string]string{"error": "the token is unknown or revoked"})
		return
	}
	i := slices.IndexFunc(r.artifacts, func(a *Artifact) bool { return a.ID == id })
	if i < 0 {
		answerJSON(w, http.StatusNotFound, map[string]string{"error": "No Artifact " + id + "."})
		return
	}
	a := r.artifacts[i]
	switch {
	case !slices.Contains(child.AgentSessionIDs, a.Session):
		answerJSON(w, http.StatusForbidden, map[string]string{"error": "the token cannot change the Artifact " + id})
		return
	case req.Method == http.MethodDelete:
		a.Deleted = true
	case req.Method != http.MethodPatch:
		answerJSON(w, http.StatusNotFound, map[string]string{"error": "no such path"})
		return
	case a.Deleted:
		answerJSON(w, http.StatusGone, map[string]string{"error": "This Artifact is deleted, so it cannot change."})
		return
	default:
		if q := req.URL.Query(); q.Has("caption") {
			a.Caption = q.Get("caption")
		}
		if len(call.Body) > 0 {
			a.Bytes, a.ContentType = call.Body, artifactType(call.Body)
		}
	}
	r.answerArtifact(w, http.StatusOK, child, a)
}

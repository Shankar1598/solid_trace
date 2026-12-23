package wrapper

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/solidtrace/cli/agentapi"
	"github.com/solidtrace/cli/agentsocket"
	"github.com/solidtrace/cli/dispatcherapi"
	"github.com/solidtrace/cli/version"
)

// artifactSlots is how many files of Artifacts the wrapper holds in memory at
// a time. The next upload waits before the wrapper reads its file.
const artifactSlots = 2

var errArtifactsStopped = errors.New("the wrapper uploads no Artifact now")

// artifactCall makes one Artifact call of SolidTrace for the agent's call r.
// id is the Agent session of an add, else the Artifact.
type artifactCall func(ctx context.Context, w http.ResponseWriter, r *http.Request, id string) (agentapi.Artifact, error)

// relayArtifacts serves the three Artifact calls of the agent ingest API, and
// no other call of it. The wrapper sends each one with the Execution's token.
func (e *execution) relayArtifacts(mux *http.ServeMux) {
	solidTrace := func() *agentapi.Client { return e.uploads.capturer.API }
	mux.HandleFunc(agentsocket.AddArtifactRoute, e.relayArtifact("session", e.withFile(
		func(ctx context.Context, session string, caption *string, file []byte) (agentapi.Artifact, error) {
			text := ""
			if caption != nil {
				text = *caption
			}
			return solidTrace().AddArtifact(ctx, session, text, file)
		})))
	mux.HandleFunc(agentsocket.ChangeArtifactRoute, e.relayArtifact("id", e.withFile(
		func(ctx context.Context, id string, caption *string, file []byte) (agentapi.Artifact, error) {
			return solidTrace().ChangeArtifact(ctx, id, caption, file)
		})))
	mux.HandleFunc(agentsocket.DeleteArtifactRoute, e.relayArtifact("id",
		func(ctx context.Context, _ http.ResponseWriter, _ *http.Request, id string) (agentapi.Artifact, error) {
			return solidTrace().DeleteArtifact(ctx, id)
		}))
}

func (e *execution) relayArtifact(wildcard string, call artifactCall) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(agentapi.VersionHeader, version.Version)
		id := r.PathValue(wildcard)
		// SolidTrace resolves an escaped slash and a dot segment, so such an
		// id could name another call of the ingest API, with the wrapper's
		// token.
		if id == "." || id == ".." || strings.ContainsAny(id, `/\`) {
			e.refuseArtifact(w, http.StatusNotFound, "the id in the path of an Artifact call is one path segment")
			return
		}
		ctx, stop := context.WithCancel(r.Context())
		defer stop()
		defer context.AfterFunc(e.working, stop)()
		var artifact agentapi.Artifact
		err := errArtifactsStopped
		if e.artifactsStopped() == "" {
			artifact, err = call(ctx, w, r, id)
		}
		if err == nil {
			e.answerArtifact(w, http.StatusOK, artifact)
			return
		}
		var tooLarge *http.MaxBytesError
		var refused *agentapi.Error
		switch why := e.artifactsStopped(); {
		case why != "":
			// The server reads the rest of a small body before it sends the
			// answer. The end does not wait for a body that does not come.
			_ = http.NewResponseController(w).SetReadDeadline(time.Now())
			e.refuseArtifact(w, http.StatusConflict, why+": "+errArtifactsStopped.Error())
		case errors.As(err, &tooLarge):
			e.refuseArtifact(w, http.StatusRequestEntityTooLarge, "an Artifact is at most 32 MiB")
		case errors.As(err, &refused) && refused.Status == http.StatusUnauthorized:
			e.refuseArtifact(w, http.StatusBadGateway, "SolidTrace does not accept the token of this Execution")
		case errors.As(err, &refused) && refused.Status >= http.StatusBadRequest:
			e.refuseArtifact(w, refused.Status, refused.Message)
		default:
			e.refuseArtifact(w, http.StatusBadGateway, "the wrapper could not send the Artifact to SolidTrace: "+err.Error())
		}
	}
}

// artifactsStopped says why the wrapper takes no Artifact call now ("": it
// takes them).
func (e *execution) artifactsStopped() string {
	if e.isMarked() {
		return errMarked.Error()
	}
	e.mu.Lock()
	ending := e.ending
	e.mu.Unlock()
	if ending || e.working.Err() != nil {
		return "the Execution is ending"
	}
	return ""
}

// withFile gives send the caption and the file of the agent's call, with the
// Run secrets masked. The caption is nil when the call has none, and the file
// is nil when the call has no body.
func (e *execution) withFile(
	send func(ctx context.Context, id string, caption *string, file []byte) (agentapi.Artifact, error)) artifactCall {
	return func(ctx context.Context, w http.ResponseWriter, r *http.Request, id string) (agentapi.Artifact, error) {
		select {
		case e.artifactSlots <- struct{}{}:
			defer func() { <-e.artifactSlots }()
		case <-ctx.Done():
			return agentapi.Artifact{}, ctx.Err()
		}
		file, err := e.readArtifact(w, r)
		if err != nil {
			return agentapi.Artifact{}, err
		}
		if isText(file) {
			file = e.client.mask.bytes(file)
		}
		var caption *string
		if query := r.URL.Query(); query.Has("caption") {
			masked := string(e.client.mask.bytes([]byte(query.Get("caption"))))
			caption = &masked
		}
		return send(ctx, id, caption, file)
	}
}

// readArtifact reads the body of the agent's call. The end of a context does
// not stop a read of a body, so the end of the work sets a read deadline.
func (e *execution) readArtifact(w http.ResponseWriter, r *http.Request) ([]byte, error) {
	stopped := make(chan struct{})
	reading := context.AfterFunc(e.working, func() {
		defer close(stopped)
		_ = http.NewResponseController(w).SetReadDeadline(time.Now())
	})
	var file bytes.Buffer
	file.Grow(int(min(max(r.ContentLength, 0), agentapi.MaxArtifactBytes)) + bytes.MinRead)
	_, err := file.ReadFrom(http.MaxBytesReader(w, r.Body, agentapi.MaxArtifactBytes))
	if !reading() {
		// A deadline that comes later would stop the next call on the
		// connection.
		<-stopped
	}
	if err != nil || file.Len() == 0 {
		return nil, err
	}
	return file.Bytes(), nil
}

// isText tells the files that get the mask. It is the rule by which SolidTrace
// takes a file as text, so no image or video changes, and SolidTrace keeps no
// text that has a secret.
func isText(data []byte) bool {
	return len(data) > 0 && bytes.IndexByte(data, 0) < 0 && utf8.Valid(data)
}

func (e *execution) refuseArtifact(w http.ResponseWriter, status int, message string) {
	e.answerArtifact(w, status, dispatcherapi.Problem{Error: message})
}

// answerArtifact writes each answer of the Artifact calls. SolidTrace or the
// Dispatcher can name a token in its answer, and the agent must not get it.
func (e *execution) answerArtifact(w http.ResponseWriter, status int, answer any) {
	body, _ := json.Marshal(answer)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(e.uploads.tokenMask().bytes(body))
}

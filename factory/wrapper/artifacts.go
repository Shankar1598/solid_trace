package wrapper

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/solidtrace/cli/agentapi"
	"github.com/solidtrace/cli/agentsocket"
	"github.com/solidtrace/cli/dispatcherapi"
	"github.com/solidtrace/cli/version"
)

// artifactSlots is how many files of Artifacts the wrapper sends at a time.
const artifactSlots = 2

// readBeforeWait is the largest file that the wrapper reads before the wait for
// a slot.
const readBeforeWait = 1 << 20

// readsBeforeWait is how many calls do that read, so that the files of the
// calls that wait do not use up the wrapper's memory.
const readsBeforeWait = 64

const noArtifactNow = "the wrapper uploads no Artifact now"

type artifactCall func(ctx context.Context, w http.ResponseWriter, r *http.Request, id string) (agentapi.Artifact, error)

// relayArtifacts serves the three Artifact calls of the agent ingest API, and
// no other call of it. The wrapper sends each one with the Execution's token.
func (e *execution) relayArtifacts(mux *http.ServeMux) {
	mux.HandleFunc(agentsocket.AddArtifactRoute, e.relayArtifact("session", e.withFile(
		func(ctx context.Context, session string, caption *string, file []byte) (agentapi.Artifact, error) {
			text := ""
			if caption != nil {
				text = *caption
			}
			return e.uploads.artifactAPI().AddArtifact(ctx, session, text, file)
		})))
	mux.HandleFunc(agentsocket.ChangeArtifactRoute, e.relayArtifact("id", e.withFile(
		func(ctx context.Context, id string, caption *string, file []byte) (agentapi.Artifact, error) {
			return e.uploads.artifactAPI().ChangeArtifact(ctx, id, caption, file)
		})))
	mux.HandleFunc(agentsocket.DeleteArtifactRoute, e.relayArtifact("id",
		func(ctx context.Context, _ http.ResponseWriter, _ *http.Request, id string) (agentapi.Artifact, error) {
			return e.uploads.artifactAPI().DeleteArtifact(ctx, id)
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
		if why := e.artifactStopReason(); why != "" {
			e.refuseStoppedArtifact(w, why)
			return
		}
		artifact, err := call(ctx, w, r, id)
		if err != nil {
			e.refuseFailedArtifact(w, err)
			return
		}
		artifact.URL = e.consoleLink(artifact.URL)
		e.answerArtifact(w, http.StatusOK, artifact)
	}
}

// consoleLink adds the host of Console to a link with no host, which
// SolidTrace gives when it has no Console URL. Such a link starts with the
// slug, the last segment of the Organization URL.
func (e *execution) consoleLink(link string) string {
	slash := strings.LastIndex(e.task.OrganizationURL, "/")
	if slash < 0 || !strings.HasPrefix(link, "/") {
		return link
	}
	return e.task.OrganizationURL[:slash] + link
}

// artifactStopReason says why the wrapper uploads no Artifact: "" while it
// does. The work also ends when the harness exits by itself.
func (e *execution) artifactStopReason() string {
	why := e.stopReason()
	if why == "" && e.working.Err() != nil {
		return executionEnding
	}
	return why
}

func (e *execution) refuseStoppedArtifact(w http.ResponseWriter, why string) {
	// The server reads the rest of a small body before it sends the answer.
	// The end does not wait for a body that does not come.
	_ = http.NewResponseController(w).SetReadDeadline(time.Now())
	e.refuseArtifact(w, http.StatusConflict, why+": "+noArtifactNow)
}

func (e *execution) refuseFailedArtifact(w http.ResponseWriter, err error) {
	// The end of the work stops a call that runs, which then fails.
	if why := e.artifactStopReason(); why != "" {
		e.refuseStoppedArtifact(w, why)
		return
	}
	var tooLarge *http.MaxBytesError
	var refused *agentapi.Error
	switch {
	case errors.As(err, &tooLarge):
		e.refuseArtifact(w, http.StatusRequestEntityTooLarge,
			fmt.Sprintf("an Artifact is at most %d MiB", agentapi.MaxArtifactBytes>>20))
	case errors.As(err, &refused) && refused.Status == http.StatusUnauthorized:
		e.refuseArtifact(w, http.StatusBadGateway, "SolidTrace does not accept the token of this Execution")
	case errors.As(err, &refused) && refused.Status >= http.StatusBadRequest:
		e.refuseArtifact(w, refused.Status, refused.Message)
	default:
		e.refuseArtifact(w, http.StatusBadGateway, "the wrapper could not send the Artifact to SolidTrace: "+err.Error())
	}
}

func (e *execution) withFile(
	send func(ctx context.Context, id string, caption *string, file []byte) (agentapi.Artifact, error)) artifactCall {
	return func(ctx context.Context, w http.ResponseWriter, r *http.Request, id string) (agentapi.Artifact, error) {
		read := sync.OnceValues(func() ([]byte, error) { return e.readArtifact(w, r) })
		// A call whose client left is to send nothing. After the whole body,
		// net/http ends ctx when the client goes away, so a small file is read
		// before the wait, while a place is free. The read of a larger file fails.
		freePlace := func() {}
		if r.ContentLength >= 0 && r.ContentLength <= readBeforeWait {
			select {
			case e.earlyReads <- struct{}{}:
				freePlace = sync.OnceFunc(func() { <-e.earlyReads })
				defer freePlace()
				if _, err := read(); err != nil {
					return agentapi.Artifact{}, err
				}
			default:
			}
		}
		select {
		case e.artifactSlots <- struct{}{}:
			defer func() { <-e.artifactSlots }()
			freePlace()
		case <-ctx.Done():
			return agentapi.Artifact{}, ctx.Err()
		}
		file, err := read()
		if err != nil {
			return agentapi.Artifact{}, err
		}
		if isText(file) {
			file = e.maskArtifact(file)
		}
		var caption *string
		if query := r.URL.Query(); query.Has("caption") {
			masked := string(e.maskArtifact([]byte(query.Get("caption"))))
			caption = &masked
		}
		// The end of the work cancels ctx a moment later than e.working.
		if err := errors.Join(ctx.Err(), e.working.Err()); err != nil {
			return agentapi.Artifact{}, err
		}
		return send(ctx, id, caption, file)
	}
}

// maskArtifact hides in a text of an Artifact each value that the Run Logs
// mask. One mask has all of them, so a longer value goes first.
func (e *execution) maskArtifact(text []byte) []byte {
	return e.client.mask.bytes(newMask(maskedInLogs(e.task)).bytes(text))
}

// artifactAPI is the client of the transcript upload with a transport of its
// own. Over HTTP/2 the calls of one transport share a connection, and a held
// Artifact would stop the transcript.
func (u *uploads) artifactAPI() *agentapi.Client {
	api := u.capturer.API
	hc := *api.HTTP
	hc.Transport = u.artifactTransport()
	return &agentapi.Client{IngestURL: api.IngestURL, HTTP: &hc, Tokens: api.Tokens, Version: api.Version}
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

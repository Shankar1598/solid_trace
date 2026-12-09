package fake

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"time"
	"unicode/utf8"
)

type Artifact struct {
	ID          string
	SessionID   string
	Caption     string
	ContentType string
	Bytes       []byte
}

type artifactKind struct {
	contentType, name string
	limit             int
	matches           func([]byte) bool
}

var artifactTypes = []artifactKind{
	{"image/png", "PNG", BodyLimit, prefix("\x89PNG\r\n\x1a\n")},
	{"image/jpeg", "JPEG", BodyLimit, prefix("\xff\xd8\xff")},
	{"image/gif", "GIF", BodyLimit, func(b []byte) bool { return prefix("GIF87a")(b) || prefix("GIF89a")(b) }},
	{"image/webp", "WebP", BodyLimit, func(b []byte) bool { return len(b) >= 12 && prefix("RIFF")(b) && string(b[8:12]) == "WEBP" }},
	{"video/mp4", "MP4", BodyLimit, isMP4},
	{"video/webm", "WebM", BodyLimit, isWebM},
	{"text/html", "HTML", HTMLLimit, isHTML},
	{"text/markdown", "Markdown", MarkdownLimit, isText},
}

// HTMLLimit and MarkdownLimit are the largest HTML and Markdown Artifacts,
// as EventStore keeps.
const (
	HTMLLimit     = 8 << 20
	MarkdownLimit = 1 << 20
)

func isText(b []byte) bool { return bytes.IndexByte(b, 0) < 0 && utf8.Valid(b) }

func isHTML(b []byte) bool {
	start := bytes.TrimLeft(bytes.TrimPrefix(b, []byte("\xef\xbb\xbf")), "\t\n\f\r ")
	start = bytes.ToLower(start[:min(len(start), 16)])
	return (bytes.HasPrefix(start, []byte("<!doctype html")) || bytes.HasPrefix(start, []byte("<html"))) && isText(b)
}

func prefix(magic string) func([]byte) bool {
	return func(b []byte) bool { return bytes.HasPrefix(b, []byte(magic)) }
}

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
	if mp4Brands[string(b[8:12])] {
		return true
	}
	compatibleBrands := b[min(16, size):size]
	for i := 0; i+4 <= len(compatibleBrands); i += 4 {
		if mp4Brands[string(compatibleBrands[i:i+4])] {
			return true
		}
	}
	return false
}

func isWebM(b []byte) bool {
	head := b[:min(len(b), 64)]
	docType := bytes.Index(head, []byte("\x42\x82"))
	return prefix("\x1a\x45\xdf\xa3")(head) && docType > 0 &&
		bytes.Contains(head[docType:min(len(head), docType+12)], []byte("webm"))
}

func artifactType(body []byte) (artifactKind, bool) {
	for _, t := range artifactTypes {
		if t.matches(body) {
			return t, true
		}
	}
	return artifactKind{}, false
}

var sessionIDPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

func (f *AgentAPI) addArtifact(w http.ResponseWriter, r *http.Request) {
	org := f.check(w, r)
	if org == nil {
		return
	}
	body, err := io.ReadAll(r.Body)
	f.mu.Lock()
	delay := f.UploadDelay
	f.mu.Unlock()
	time.Sleep(delay)

	f.mu.Lock()
	defer f.mu.Unlock()
	if f.NoArtifacts {
		http.NotFound(w, r)
		return
	}
	sessionID, caption := r.PathValue("id"), r.URL.Query().Get("caption")
	if !sessionIDPattern.MatchString(sessionID) {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error": fmt.Sprintf("%q is not an Agent session id: send the UUID that the harness gives it.", sessionID)})
		return
	}
	limit := cmp.Or(f.ArtifactLimit, BodyLimit)
	if s := f.Sessions[sessionID]; s != nil && s.Organization != org.Slug {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "Agent session " + sessionID + " was uploaded by another person."})
		return
	}
	switch {
	case err != nil:
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "The body is bad."})
		return
	case utf8.RuneCountInString(caption) > 200:
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Send a caption of at most 200 characters, in UTF-8."})
		return
	case len(body) > limit:
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{
			"error": fmt.Sprintf("An Artifact is at most %d MiB; this one has %d bytes.", limit>>20, len(body))})
		return
	case len(body) == 0:
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "The body is empty: send the bytes of the file."})
		return
	}
	kind, known := artifactType(body)
	if coding := r.Header.Get("Content-Encoding"); !known || (coding != "" && coding != "identity") {
		writeJSON(w, http.StatusUnsupportedMediaType, map[string]any{
			"error": "An Artifact is a PNG, JPEG, WebP or GIF image, an MP4 or WebM video, an HTML page in UTF-8, or a Markdown text file in UTF-8, sent as its bytes with no Content-Encoding."})
		return
	}
	if len(body) > kind.limit {
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{
			"error": fmt.Sprintf("An Artifact of type %s is at most %d MiB; this one has %d bytes.", kind.name, kind.limit>>20, len(body))})
		return
	}
	id := artifactID(sessionID, body)
	status := http.StatusCreated
	file := f.artifacts[id]
	if file == nil {
		file = &Artifact{ID: id, SessionID: sessionID, Caption: caption, ContentType: kind.contentType, Bytes: body}
		if f.artifacts == nil {
			f.artifacts = map[string]*Artifact{}
		}
		f.artifacts[id] = file
		f.artifactOrder = append(f.artifactOrder, id)
	} else {
		status = http.StatusOK
	}
	writeJSON(w, status, map[string]any{
		"id":           file.ID,
		"url":          fmt.Sprintf("%s/%s/artifacts/%s", f.ConsoleURL, org.Slug, file.ID),
		"content_type": file.ContentType,
		"byte_size":    len(file.Bytes),
	})
}

func artifactID(sessionID string, body []byte) string {
	sum := sha256.Sum256([]byte(sessionID + "\x00" + string(body)))
	return fmt.Sprintf("%x-%x-%x-%x-%x", sum[0:4], sum[4:6], sum[6:8], sum[8:10], sum[10:16])
}

// StoredArtifacts are copies of the stored Artifacts, in the order of
// their first upload.
func (f *AgentAPI) StoredArtifacts() []Artifact {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]Artifact, 0, len(f.artifactOrder))
	for _, id := range f.artifactOrder {
		out = append(out, *f.artifacts[id])
	}
	return out
}

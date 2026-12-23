package wrapper

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/solidtrace/cli/agentapi"
	"github.com/solidtrace/cli/agentsocket"
	"github.com/solidtrace/cli/dispatcherapi"
	"github.com/solidtrace/cli/version"
)

const (
	runSession   = "5f0c1d1e-52f4-4f0e-9c55-0f4f3b1c7a01"
	otherSession = "5f0c1d1e-52f4-4f0e-9c55-0f4f3b1c7a02"
	artifactID   = "0a4f8a1e-7a39-4a53-8d0a-3d6d7c1f2b11"

	addPath    = "/api/agent/v1/agent-sessions/" + runSession + "/artifacts"
	changePath = "/api/agent/v1/artifacts/" + artifactID

	firstToken  = "stk_first_token_of_the_execution"
	secondToken = "stk_second_token_of_the_execution"
	runSecret   = "lin_api_value-for-the-artifact-tests"

	answersWithin = 5 * time.Second
	stopsWithin   = 2 * time.Second
)

var maskedSecret = strings.Repeat("*", len(runSecret))

var artifactCalls = []struct {
	name, method, path string
	body               []byte
}{
	{"add", http.MethodPost, addPath, []byte("# Cart\n")},
	{"change", http.MethodPatch, changePath, []byte("# Cart\n")},
	{"delete", http.MethodDelete, changePath, nil},
}

type solidTraceCall struct {
	method, path string
	query        url.Values
	header       http.Header
	body         []byte
}

// artifactRun is an Execution that serves the agent's socket, between a fake
// SolidTrace and a fake Dispatcher.
type artifactRun struct {
	e          *execution
	server     *http.Server
	dispatcher *scriptedDispatcher
	log        *lockedLog

	mu     sync.Mutex
	calls  []solidTraceCall
	answer func(w http.ResponseWriter, r *http.Request, call solidTraceCall)
	// token is the fake Dispatcher's answer to a token call.
	token func() (int, any)
}

func sessionToken(token string) dispatcherapi.SessionToken {
	return dispatcherapi.SessionToken{Token: token, ExpiresAt: time.Now().Add(time.Hour),
		AgentSessionIDs: []string{runSession}, SessionID: runSession}
}

func (r *artifactRun) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	body, _ := io.ReadAll(req.Body)
	call := solidTraceCall{method: req.Method, path: req.URL.EscapedPath(), query: req.URL.Query(), header: req.Header, body: body}
	r.mu.Lock()
	r.calls = append(r.calls, call)
	r.mu.Unlock()
	r.answer(w, req, call)
}

func (r *artifactRun) got() []solidTraceCall {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.calls)
}

func (r *artifactRun) one(t *testing.T) solidTraceCall {
	t.Helper()
	calls := r.got()
	if len(calls) != 1 {
		t.Fatalf("SolidTrace got %d calls, want 1", len(calls))
	}
	return calls[0]
}

func answerWith(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func storedArtifact(size int) agentapi.Artifact {
	return agentapi.Artifact{ID: artifactID, URL: "https://solidtrace.example/acme/artifacts/" + artifactID,
		ContentType: "image/png", ByteSize: int64(size)}
}

func newArtifactRun(t *testing.T, configure func(cfg *config, task *dispatcherapi.Task)) *artifactRun {
	t.Helper()
	r := &artifactRun{log: &lockedLog{},
		answer: func(w http.ResponseWriter, _ *http.Request, call solidTraceCall) {
			answerWith(w, http.StatusCreated, storedArtifact(len(call.body)))
		},
		token: func() (int, any) { return http.StatusOK, sessionToken(secondToken) }}
	solidTrace := httptest.NewServer(r)
	t.Cleanup(solidTrace.Close)
	scripted, d := executionWithScript(t, &fakeBoundary{emptyAfter: 1}, func(verb string, _ []byte) (int, any) {
		switch verb {
		case "token":
			return r.token()
		case "pr":
			return http.StatusOK, openedPR
		}
		return http.StatusOK, struct{}{}
	})
	r.dispatcher = d
	cfg := scripted.cfg
	cfg.claudeConfig, cfg.projectName = filepath.Join(cfg.home, ".claude"), "shop"
	task := dispatcherapi.Task{RunID: "r-1", Project: "shop", Repository: "bitbucket.org/example/shop",
		SessionID: runSession, IngestURL: solidTrace.URL, Uploads: sessionToken(firstToken)}
	if configure != nil {
		configure(&cfg, &task)
	}
	c := newClient(cfg)
	c.mask = newMask([]string{runSecret})
	r.e = newExecution(context.Background(), cfg, c, task, r.log, startBoundary{}, runUser{})
	return r
}

func serveArtifacts(t *testing.T, configure func(cfg *config, task *dispatcherapi.Task)) *artifactRun {
	t.Helper()
	r := newArtifactRun(t, configure)
	server, err := r.e.serveSocket(os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { server.Close() })
	r.server = server
	return r
}

type socketAnswer struct {
	status int
	header http.Header
	body   []byte
	err    error
}

func (a socketAnswer) String() string {
	if a.err != nil {
		return a.err.Error()
	}
	return fmt.Sprintf("%d %s", a.status, a.body)
}

func (r *artifactRun) send(method, target string, body io.Reader, header http.Header) socketAnswer {
	client := agentsocket.Client(r.e.cfg.socket())
	client.Timeout = 30 * time.Second
	defer client.CloseIdleConnections()
	req, err := http.NewRequest(method, "http://agent-socket"+target, body)
	if err != nil {
		return socketAnswer{err: err}
	}
	for name, values := range header {
		req.Header[name] = values
	}
	resp, err := client.Do(req)
	if err != nil {
		return socketAnswer{err: err}
	}
	defer resp.Body.Close()
	answer, err := io.ReadAll(resp.Body)
	return socketAnswer{status: resp.StatusCode, header: resp.Header, body: answer, err: err}
}

func (r *artifactRun) call(method, target string, body []byte) socketAnswer {
	if body == nil {
		return r.send(method, target, nil, nil)
	}
	return r.send(method, target, bytes.NewReader(body), nil)
}

func wantArtifact(t *testing.T, what string, a socketAnswer, want agentapi.Artifact) {
	t.Helper()
	var got agentapi.Artifact
	if a.err != nil || a.status != http.StatusOK || json.Unmarshal(a.body, &got) != nil || got != want {
		t.Fatalf("%s: %s, want 200 with %+v", what, a, want)
	}
}

func query(caption string) string { return "?" + url.Values{"caption": {caption}}.Encode() }

func TestTheSocketSendsAnArtifactAsItsBytesWithTheWrappersToken(t *testing.T) {
	r := serveArtifacts(t, nil)
	file := realFiles(t)["PNG"]

	a := r.send(http.MethodPost, addPath, bytes.NewReader(file),
		http.Header{"Authorization": {"Bearer of-the-agent"}, "Cookie": {"agent=1"}})

	wantArtifact(t, "the add", a, storedArtifact(len(file)))
	got := r.one(t)
	if got.method != http.MethodPost || got.path != addPath || !bytes.Equal(got.body, file) {
		t.Errorf("SolidTrace got %s %s with %d bytes, want POST %s with the file's %d bytes", got.method, got.path,
			len(got.body), addPath, len(file))
	}
	if auth := got.header.Values("Authorization"); !slices.Equal(auth, []string{"Bearer " + firstToken}) {
		t.Errorf("SolidTrace got the Authorization %q, want the Execution's token", auth)
	}
	if got.header.Get("Cookie") != "" || got.header.Get("Content-Encoding") != "" {
		t.Errorf("SolidTrace got the headers %v, want no header of the agent and no Content-Encoding", got.header)
	}
}

func TestTheSocketKeepsTheAgentSessionInThePathOfAnArtifact(t *testing.T) {
	r := serveArtifacts(t, nil)
	path := strings.Replace(addPath, runSession, otherSession, 1)

	wantArtifact(t, "the add", r.call(http.MethodPost, path, []byte("# Cart\n")), storedArtifact(7))

	if got := r.one(t); got.path != path {
		t.Errorf("SolidTrace got the path %s, want %s", got.path, path)
	}
}

func TestTheSocketKeepsTheCaptionOfAnArtifactAbsentEmptyOrPresent(t *testing.T) {
	const text = "After: 50% & “more” + ünï"
	cases := []struct {
		name, method, target string
		body                 []byte
		caption              []string
	}{
		{"add with none", http.MethodPost, addPath, []byte("# Cart\n"), nil},
		{"add with one", http.MethodPost, addPath + query(text), []byte("# Cart\n"), []string{text}},
		{"change of the file only", http.MethodPatch, changePath, []byte("# Cart\n"), nil},
		{"change that removes it", http.MethodPatch, changePath + "?caption=", nil, []string{""}},
		{"change of the caption only", http.MethodPatch, changePath + query(text), nil, []string{text}},
		{"change of both", http.MethodPatch, changePath + query(text), []byte("# Cart\n"), []string{text}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := serveArtifacts(t, nil)

			wantArtifact(t, "the call", r.call(c.method, c.target, c.body), storedArtifact(len(c.body)))

			got := r.one(t)
			if caption, has := got.query["caption"]; !slices.Equal(caption, c.caption) || has != (c.caption != nil) {
				t.Errorf("SolidTrace got the caption %q (%v), want %q", caption, has, c.caption)
			}
			if got.method != c.method || !bytes.Equal(got.body, c.body) {
				t.Errorf("SolidTrace got %s with %q, want %s with %q", got.method, got.body, c.method, c.body)
			}
		})
	}
}

func TestTheSocketSendsTheDeleteOfAnArtifact(t *testing.T) {
	r := serveArtifacts(t, nil)
	deleted := agentapi.Artifact{ID: artifactID, URL: storedArtifact(0).URL}
	r.answer = func(w http.ResponseWriter, _ *http.Request, _ solidTraceCall) {
		answerWith(w, http.StatusOK, map[string]any{"id": deleted.ID, "url": deleted.URL, "deleted_at": time.Now()})
	}

	wantArtifact(t, "the delete", r.call(http.MethodDelete, changePath, nil), deleted)

	if got := r.one(t); got.method != http.MethodDelete || got.path != changePath || len(got.body) != 0 {
		t.Errorf("SolidTrace got %s %s with %d bytes, want DELETE %s with none", got.method, got.path, len(got.body), changePath)
	}
}

var tooLargeImage = sync.OnceValue(func() []byte {
	file := make([]byte, agentapi.MaxArtifactBytes+1)
	_, _ = rand.NewChaCha8([32]byte{}).Read(file)
	copy(file, "\x89PNG\r\n\x1a\n")
	return file
})

func TestAnArtifactOf32MiBPassesThroughASolidTraceThatIsSlowerThanTheClientsLimit(t *testing.T) {
	const limit, slow = 100 * time.Millisecond, 400 * time.Millisecond
	file := tooLargeImage()[:agentapi.MaxArtifactBytes]
	for _, c := range artifactCalls[:2] {
		t.Run(c.name, func(t *testing.T) {
			r := serveArtifacts(t, nil)
			r.e.uploads.capturer.API.HTTP.Timeout = limit
			r.answer = func(w http.ResponseWriter, _ *http.Request, call solidTraceCall) {
				time.Sleep(slow)
				answerWith(w, http.StatusCreated, storedArtifact(len(call.body)))
			}

			wantArtifact(t, "the call with 32 MiB", r.call(c.method, c.path, file), storedArtifact(len(file)))

			if got := r.one(t); !bytes.Equal(got.body, file) {
				t.Errorf("SolidTrace got %d bytes that are not the file's %d bytes", len(got.body), len(file))
			}
		})
	}
}

func TestTheSocketRefusesAnArtifactOfMoreThan32MiBAndSendsNothing(t *testing.T) {
	file := tooLargeImage()
	r := serveArtifacts(t, nil)
	for _, c := range artifactCalls[:2] {
		bodies := map[string]io.Reader{
			"with its length": bytes.NewReader(file),
			"in chunks":       io.MultiReader(bytes.NewReader(file)),
		}
		for name, body := range bodies {
			a := r.send(c.method, c.path, body, nil)
			if a.err != nil || a.status != http.StatusRequestEntityTooLarge || !strings.Contains(problemOf(a.body), "32 MiB") {
				t.Errorf("the %s of 32 MiB and 1 byte %s: %s, want 413 that names 32 MiB", c.name, name, a)
			}
		}
	}
	if n := len(r.got()); n != 0 {
		t.Errorf("SolidTrace got %d calls, want none", n)
	}
}

func TestTheRefusalsOfAnArtifactCallReachTheAgentWithTheirStatusAndMessage(t *testing.T) {
	cases := []struct {
		method, path string
		status       int
		message      string
	}{
		{http.MethodPost, addPath, 400, "Send a caption of at most 200 characters, in UTF-8."},
		{http.MethodPost, addPath, 403, "This token is limited to the Agent sessions of a Run, and " + otherSession + " is not one of them."},
		{http.MethodPost, addPath, 413, "An Artifact of type HTML is at most 8 MiB; this one has 9000000 bytes."},
		{http.MethodPost, addPath, 415, "An Artifact is a PNG, JPEG, WebP or GIF image."},
		{http.MethodPost, addPath, 500, "The Artifact could not be stored. Try again later."},
		{http.MethodPatch, changePath, 403, "Only the person who uploaded Artifact " + artifactID + " can change or delete it."},
		{http.MethodPatch, changePath, 409, "Another Artifact of this Agent session has the same file."},
		{http.MethodPatch, changePath, 410, "This Artifact is deleted, so it cannot change."},
		{http.MethodDelete, changePath, 404, "No Artifact " + artifactID + " in Acme."},
	}
	for _, c := range cases {
		t.Run(fmt.Sprintf("%s %d", c.method, c.status), func(t *testing.T) {
			r := serveArtifacts(t, nil)
			r.answer = func(w http.ResponseWriter, _ *http.Request, _ solidTraceCall) {
				answerWith(w, c.status, dispatcherapi.Problem{Error: c.message})
			}

			a := r.call(c.method, c.path, nil)

			if a.err != nil || a.status != c.status || problemOf(a.body) != c.message {
				t.Errorf("the agent got %s, want %d with %q", a, c.status, c.message)
			}
			r.one(t)
		})
	}
}

// The agent's CLI reads a 404 with no message as a SolidTrace that has no
// route for Artifacts.
func TestARefusalOfAnArtifactCallWithNoMessageReachesTheAgentWithNoMessage(t *testing.T) {
	r := serveArtifacts(t, nil)
	r.answer = func(w http.ResponseWriter, _ *http.Request, _ solidTraceCall) { http.NotFound(w, nil) }

	a := r.call(http.MethodPost, addPath, []byte("# Cart\n"))

	var problem map[string]string
	if a.err != nil || a.status != http.StatusNotFound || json.Unmarshal(a.body, &problem) != nil || problem["error"] != "" {
		t.Errorf("the agent got %s, want 404 with an empty message", a)
	}
	r.one(t)
}

func TestAnArtifactCallGoesAgainOneTimeWithANewTokenAfterA401(t *testing.T) {
	for _, c := range artifactCalls {
		t.Run(c.name, func(t *testing.T) {
			r := serveArtifacts(t, nil)
			r.answer = func(w http.ResponseWriter, _ *http.Request, call solidTraceCall) {
				if call.header.Get("Authorization") != "Bearer "+secondToken {
					answerWith(w, http.StatusUnauthorized, dispatcherapi.Problem{Error: "The token expired."})
					return
				}
				answerWith(w, http.StatusOK, storedArtifact(len(call.body)))
			}

			wantArtifact(t, "the call", r.call(c.method, c.path, c.body), storedArtifact(len(c.body)))

			if calls := r.got(); len(calls) != 2 || !bytes.Equal(calls[1].body, c.body) {
				t.Errorf("SolidTrace got %d calls, want 2 with the same body", len(calls))
			}
		})
	}
}

func TestAnArtifactCallThatFailsForTheWrappersOwnTokenOrNetworkIsA502(t *testing.T) {
	refuse := func(w http.ResponseWriter, _ *http.Request, _ solidTraceCall) {
		answerWith(w, http.StatusUnauthorized, dispatcherapi.Problem{Error: "Send an API token."})
	}
	cases := []struct {
		name string
		fail func(r *artifactRun)
		says string
	}{
		{"SolidTrace refuses the new token too", func(r *artifactRun) { r.answer = refuse },
			"SolidTrace does not accept the token of this Execution"},
		{"the Dispatcher gives no new token", func(r *artifactRun) {
			r.answer = refuse
			r.token = func() (int, any) {
				return http.StatusInternalServerError, dispatcherapi.Problem{Error: "no token now"}
			}
		}, "the wrapper could not send the Artifact to SolidTrace"},
		{"no network", func(r *artifactRun) { r.e.uploads.capturer.API.IngestURL = "http://127.0.0.1:1" },
			"the wrapper could not send the Artifact to SolidTrace"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			for _, call := range artifactCalls {
				r := serveArtifacts(t, nil)
				c.fail(r)

				a := r.call(call.method, call.path, call.body)

				if message := problemOf(a.body); a.err != nil || a.status != http.StatusBadGateway ||
					!strings.Contains(message, c.says) || strings.Contains(message, "solidtrace login") {
					t.Errorf("the %s: %s, want 502 with %q and no advice to sign in", call.name, a, c.says)
				}
			}
		})
	}
}

func TestNoAnswerAndNoLogLineOfAnArtifactCallHasATokenOfTheExecution(t *testing.T) {
	echo := firstToken + " and " + secondToken
	answers := map[string]struct {
		status int
		body   any
	}{
		"a success": {http.StatusCreated, agentapi.Artifact{ID: "id " + echo, URL: "https://x.example/" + echo, ContentType: echo}},
		"a refusal": {http.StatusForbidden, dispatcherapi.Problem{Error: "The token " + echo + " cannot do this."}},
		"a 401":     {http.StatusUnauthorized, dispatcherapi.Problem{Error: "The token " + echo + " expired."}},
	}
	want := map[string]int{"a success": 200, "a refusal": 403, "a 401": 502, "a refusal of the Dispatcher": 502}
	for name, status := range want {
		t.Run(name, func(t *testing.T) {
			for _, c := range artifactCalls {
				r := serveArtifacts(t, nil)
				r.answer = func(w http.ResponseWriter, _ *http.Request, call solidTraceCall) {
					w.Header().Set("X-Echo", echo)
					w.Header().Set(agentapi.VersionHeader, echo)
					answer, ok := answers[name]
					if !ok || call.header.Get("Authorization") == "Bearer "+firstToken {
						answer = answers["a 401"]
					}
					answerWith(w, answer.status, answer.body)
				}
				if _, ok := answers[name]; !ok {
					r.token = func() (int, any) {
						return http.StatusInternalServerError, dispatcherapi.Problem{Error: "The token " + firstToken + " is bad."}
					}
				}

				a := r.call(c.method, c.path, c.body)

				if a.err != nil || a.status != status {
					t.Errorf("the %s: %s, want %d", c.name, a, status)
				}
				seen := fmt.Sprint(a.header) + string(a.body)
				for _, token := range []string{firstToken, secondToken} {
					if strings.Contains(seen, token) {
						t.Errorf("the answer to the %s has the token %s: %s", c.name, token, seen)
					}
				}
			}
		})
	}
	t.Run("the log", func(t *testing.T) {
		r := serveArtifacts(t, nil)
		r.answer = func(w http.ResponseWriter, _ *http.Request, _ solidTraceCall) {
			answerWith(w, http.StatusForbidden, answers["a refusal"].body)
		}
		if a := r.call(http.MethodPost, addPath, []byte("# Cart\n")); a.status != http.StatusForbidden {
			t.Errorf("the add: %s, want 403", a)
		}
		if log := r.log.String(); strings.Contains(log, firstToken) || strings.Contains(log, secondToken) {
			t.Errorf("the wrapper's log has a token: %s", log)
		}
	})
}

// realFiles are an image or a video of each type that SolidTrace takes, each
// with the bytes of the Run secret in its metadata.
func realFiles(t *testing.T) map[string][]byte {
	t.Helper()
	picture := image.NewPaletted(image.Rect(0, 0, 8, 8), color.Palette{color.White, color.Black})
	for i := range 8 {
		picture.SetColorIndex(i, i, 1)
	}
	var pngFile, jpegFile, gifFile bytes.Buffer
	for _, err := range []error{png.Encode(&pngFile, picture), jpeg.Encode(&jpegFile, picture, nil),
		gif.Encode(&gifFile, picture, nil)} {
		if err != nil {
			t.Fatal(err)
		}
	}
	webp, err := base64.StdEncoding.DecodeString("UklGRhoAAABXRUJQVlA4TA0AAAAvAAAAEAcQERGIiP4HAA==")
	if err != nil {
		t.Fatal(err)
	}
	be32 := func(n int) []byte { return binary.BigEndian.AppendUint32(nil, uint32(n)) }
	le32 := func(n int) []byte { return binary.LittleEndian.AppendUint32(nil, uint32(n)) }
	secret := []byte(runSecret)

	const pngStart = 8 + 25 // the signature and the IHDR chunk
	text := slices.Concat([]byte("tEXtComment\x00"), secret)
	chunk := slices.Concat(be32(len(text)-4), text, be32(int(crc32.ChecksumIEEE(text))))
	jpegComment := slices.Concat([]byte{0xff, 0xfe, 0, byte(len(secret) + 2)}, secret)
	gifComment := slices.Concat([]byte{0x21, 0xfe, byte(len(secret))}, secret, []byte{0})
	xmp := slices.Concat([]byte("XMP "), le32(len(secret)), secret)
	return map[string][]byte{
		"PNG":  slices.Insert(pngFile.Bytes(), pngStart, chunk...),
		"JPEG": slices.Insert(jpegFile.Bytes(), 2, jpegComment...),
		"GIF":  slices.Insert(gifFile.Bytes(), gifFile.Len()-1, gifComment...),
		"WebP": slices.Concat(webp[:4], le32(len(webp)-8+len(xmp)), webp[8:], xmp),
		"MP4": slices.Concat(be32(24), []byte("ftypisom\x00\x00\x02\x00isommp42"),
			be32(8+len(secret)), []byte("free"), secret),
		"WebM": slices.Concat([]byte("\x1a\x45\xdf\xa3\x9f\x42\x86\x81\x01\x42\xf7\x81\x01\x42\xf2\x81\x04\x42\xf3\x81\x08"+
			"\x42\x82\x84webm\x42\x87\x81\x02\x42\x85\x81\x02"), []byte{0xec, 0x80 | byte(len(secret))}, secret),
	}
}

func TestTheSocketMasksTheRunSecretsInATextArtifactAndInTheCaption(t *testing.T) {
	texts := map[string]string{
		"HTML":     "<!doctype html>\n<title>Café</title>\n<p>key " + runSecret + ", again " + runSecret + "</p>\n",
		"Markdown": "# Café\n\nThe key is `" + runSecret + "`.\n",
	}
	for name, text := range texts {
		for _, c := range artifactCalls[:2] {
			t.Run(name+" "+c.name, func(t *testing.T) {
				r := serveArtifacts(t, nil)

				a := r.call(c.method, c.path+query("With "+runSecret), []byte(text))

				wantArtifact(t, "the call", a, storedArtifact(len(text)))
				got := r.one(t)
				if want := strings.ReplaceAll(text, runSecret, maskedSecret); string(got.body) != want {
					t.Errorf("SolidTrace got %q, want %q", got.body, want)
				}
				if caption := got.query.Get("caption"); caption != "With "+maskedSecret {
					t.Errorf("SolidTrace got the caption %q, want the secret masked", caption)
				}
			})
		}
	}
}

func TestTheSocketDoesNotChangeTheBytesOfAnImageOrAVideoArtifact(t *testing.T) {
	for name, file := range realFiles(t) {
		for _, c := range artifactCalls[:2] {
			t.Run(name+" "+c.name, func(t *testing.T) {
				r := serveArtifacts(t, nil)

				a := r.call(c.method, c.path, file)

				wantArtifact(t, "the call", a, storedArtifact(len(file)))
				if got := r.one(t); !bytes.Equal(got.body, file) {
					t.Errorf("SolidTrace got %q, want the bytes of the file %q", got.body, file)
				}
			})
		}
	}
}

// SolidTrace resolves an escaped slash and a dot segment in a path, so one
// such segment could name another call of the ingest API.
func TestAnArtifactPathWithASlashOrADotSegmentReachesNoCallOfSolidTrace(t *testing.T) {
	r := serveArtifacts(t, nil)
	segments := []string{"..%2Fother", "a%2fb", "..%2Fagent-sessions%2F" + runSession + "%2Ffiles", "a%5Cb",
		"..%5cother", "%2e%2e", "%2E"}
	for _, segment := range segments {
		for _, c := range artifactCalls {
			path := strings.NewReplacer(runSession, segment, artifactID, segment).Replace(c.path)
			a := r.call(c.method, path, c.body)
			if a.err != nil || a.status != http.StatusNotFound || a.header.Get(agentapi.VersionHeader) != version.Version {
				t.Errorf("%s %s: %s with the version %q, want the relay's 404 with the version %s", c.method, path, a,
					a.header.Get(agentapi.VersionHeader), version.Version)
			}
		}
	}
	if calls := r.got(); len(calls) != 0 {
		t.Errorf("SolidTrace got %d calls, the first %s %s, want none", len(calls), calls[0].method, calls[0].path)
	}
}

func TestTheSocketHasOnlyTheThreeArtifactCallsOfTheIngestAPI(t *testing.T) {
	r := serveArtifacts(t, nil)
	for _, c := range artifactCalls {
		wantArtifact(t, "the "+c.name, r.call(c.method, c.path, c.body), storedArtifact(len(c.body)))
	}
	relayed := len(r.got())
	sessionPath := strings.TrimSuffix(addPath, "/artifacts")
	others := [][2]string{
		{"GET", addPath}, {"PUT", addPath}, {"PATCH", addPath}, {"DELETE", addPath}, {"POST", addPath + "/more"},
		{"GET", changePath}, {"PUT", changePath}, {"POST", changePath}, {"GET", changePath + "/content"},
		{"DELETE", changePath + "/content"},
		{"GET", sessionPath + "/files"}, {"POST", sessionPath + "/files"}, {"GET", sessionPath + "/download"},
		{"GET", "/api/agent/v1/captured-repositories"}, {"POST", "/api/agent/v1/run-events"},
		{"GET", "/api/agent/v1/agent-session-totals"}, {"POST", "/mcp"},
	}
	for _, other := range others {
		if a := r.call(other[0], other[1], nil); a.err != nil || a.status != http.StatusNotFound {
			t.Errorf("%s %s: %s, want 404", other[0], other[1], a)
		}
	}
	if n := len(r.got()); n != relayed {
		t.Errorf("SolidTrace got %d calls of other routes, want none", n-relayed)
	}
}

func TestEachAnswerOfTheArtifactCallsHasTheWrappersVersion(t *testing.T) {
	refusal := func(status int) func(r *artifactRun) {
		return func(r *artifactRun) {
			r.answer = func(w http.ResponseWriter, _ *http.Request, _ solidTraceCall) {
				w.Header().Set(agentapi.VersionHeader, "v0.0.1-of-the-server")
				answerWith(w, status, dispatcherapi.Problem{Error: "refused"})
			}
		}
	}
	cases := []struct {
		name    string
		prepare func(r *artifactRun)
		status  int
	}{
		{"a success", func(*artifactRun) {}, http.StatusOK},
		{"a refusal", refusal(http.StatusNotFound), http.StatusNotFound},
		{"a refused token", refusal(http.StatusUnauthorized), http.StatusBadGateway},
		{"a marked Execution", func(r *artifactRun) { r.e.setMarker(dispatcherapi.EndPreempted) }, http.StatusConflict},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			for _, call := range artifactCalls {
				r := serveArtifacts(t, nil)
				c.prepare(r)
				a := r.call(call.method, call.path, call.body)
				if got := a.header.Values(agentapi.VersionHeader); a.status != c.status ||
					!slices.Equal(got, []string{version.Version}) {
					t.Errorf("the %s: %s with the versions %q, want %d with %s", call.name, a, got, c.status, version.Version)
				}
			}
		})
	}
}

// heldCalls holds each Artifact call of SolidTrace until release, or until
// the wrapper ends the call.
type heldCalls struct {
	arrived chan struct{}
	release func()
	running atomic.Int64
}

func (r *artifactRun) hold(t *testing.T) *heldCalls {
	t.Helper()
	released := make(chan struct{})
	h := &heldCalls{arrived: make(chan struct{}, 16), release: sync.OnceFunc(func() { close(released) })}
	t.Cleanup(h.release)
	r.answer = func(w http.ResponseWriter, req *http.Request, call solidTraceCall) {
		if !strings.Contains(call.path, "/artifacts") {
			answerWith(w, http.StatusOK, map[string]any{"files": []any{}, "stored": true, "end_offset": len(call.body)})
			return
		}
		h.running.Add(1)
		defer h.running.Add(-1)
		h.arrived <- struct{}{}
		select {
		case <-released:
			answerWith(w, http.StatusOK, storedArtifact(len(call.body)))
		case <-req.Context().Done():
		}
	}
	return h
}

func (r *artifactRun) start(n int, method, path string, body []byte) chan socketAnswer {
	answers := make(chan socketAnswer, n)
	for range n {
		go func() { answers <- r.call(method, path, body) }()
	}
	return answers
}

func (h *heldCalls) waitForOne(t *testing.T, answers chan socketAnswer) {
	t.Helper()
	select {
	case <-h.arrived:
	case a := <-answers:
		t.Fatalf("the call got its answer before SolidTrace got the call: %s", a)
	case <-time.After(answersWithin):
		t.Fatalf("SolidTrace got no call in %s", answersWithin)
	}
}

func nextAnswer(t *testing.T, what string, answers chan socketAnswer, within time.Duration) socketAnswer {
	t.Helper()
	select {
	case a := <-answers:
		return a
	case <-time.After(within):
		t.Fatalf("%s: no answer in %s", what, within)
		return socketAnswer{}
	}
}

func inTime(t *testing.T, what string, within time.Duration, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		f()
	}()
	select {
	case <-done:
	case <-time.After(within):
		t.Fatalf("%s took more than %s", what, within)
	}
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(answersWithin); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("after %s: %s", answersWithin, what)
		}
	}
}

func TestAHeldArtifactUploadBlocksNoOtherCallAndNoTranscript(t *testing.T) {
	r := newArtifactRun(t, func(cfg *config, _ *dispatcherapi.Task) { cfg.uploadEvery = 20 * time.Millisecond })
	e := r.e
	if err := e.uploads.prepare(runUser{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(e.uploads.close)
	prCheckout(t, e)
	e.workDir = e.checkout
	post := onSocket(t, e)
	held := r.hold(t)
	answers := r.start(1, http.MethodPost, addPath, []byte("# Cart\n"))
	held.waitForOne(t, answers)

	for _, c := range [][2]string{
		{"/stage", `{"stage":"build"}`},
		{"/check", `{"command":"true"}`},
		{"/pr", `{"title":"Fix the cart","description":"Fixed"}`},
		{"/report", `{"outcome":"done","summary":"Fixed"}`},
	} {
		inTime(t, "POST "+c[0]+" during the upload", answersWithin, func() {
			if status, body := post(c[0], c[1]); status != http.StatusOK {
				t.Errorf("POST %s during the upload: %d %s, want 200", c[0], status, body)
			}
		})
	}
	line := `{"type":"user","message":{"role":"user","content":"during the upload"}}` + "\n"
	if err := os.WriteFile(filepath.Join(e.cfg.projectDir(), runSession+".jsonl"), []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}
	e.uploads.start()
	t.Cleanup(e.uploads.stopLoop)
	eventually(t, "SolidTrace got no transcript during the upload", func() bool {
		return slices.ContainsFunc(r.got(), func(c solidTraceCall) bool {
			return c.method == http.MethodPost && strings.HasSuffix(c.path, "/files")
		})
	})

	if n := held.running.Load(); n != 1 {
		t.Fatalf("SolidTrace holds %d uploads after the other calls, want 1", n)
	}
	held.release()
	wantArtifact(t, "the upload", nextAnswer(t, "the upload", answers, answersWithin), storedArtifact(7))
}

var artifactEnds = []struct {
	name string
	end  func(e *execution)
	says string
}{
	{"marked", func(e *execution) { e.setMarker(dispatcherapi.EndPreempted) }, "the machine is being taken back"},
	{"ending", func(e *execution) { e.startEnd(dispatcherapi.EndReported, "") }, "the Execution is ending"},
}

func wantStopped(t *testing.T, what string, a socketAnswer, says string) {
	t.Helper()
	if a.err != nil || a.status != http.StatusConflict || !strings.Contains(problemOf(a.body), says) {
		t.Errorf("%s: %s, want 409 with %q", what, a, says)
	}
}

func TestTheMarkAndTheEndStopTheArtifactCallsThatRunOrWait(t *testing.T) {
	const calls = 4
	for _, end := range artifactEnds {
		for _, c := range artifactCalls {
			t.Run(end.name+" "+c.name, func(t *testing.T) {
				r := serveArtifacts(t, nil)
				held := r.hold(t)
				answers := r.start(calls, c.method, c.path, c.body)
				held.waitForOne(t, answers)

				inTime(t, "the end", stopsWithin, func() { end.end(r.e) })

				for range calls {
					wantStopped(t, "the "+c.name, nextAnswer(t, "the "+c.name+" after the end", answers, stopsWithin), end.says)
				}
				eventually(t, "a call of SolidTrace still runs", func() bool { return held.running.Load() == 0 })
				ctx, cancel := context.WithTimeout(context.Background(), answersWithin)
				defer cancel()
				if err := r.server.Shutdown(ctx); err != nil {
					t.Errorf("the socket's server does not stop after the end: %v", err)
				}
			})
		}
	}
}

func TestTheMarkAndTheEndStopAnArtifactUploadWhoseBodyDoesNotCome(t *testing.T) {
	const size = 2 << 20
	for _, end := range artifactEnds {
		for _, c := range artifactCalls[:2] {
			t.Run(end.name+" "+c.name, func(t *testing.T) {
				r := serveArtifacts(t, nil)
				conn, err := net.Dial("unix", r.e.cfg.socket())
				if err != nil {
					t.Fatal(err)
				}
				defer conn.Close()
				_ = conn.SetDeadline(time.Now().Add(2 * answersWithin))
				answers := make(chan socketAnswer, 1)
				go func() {
					resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
					if err != nil {
						answers <- socketAnswer{err: err}
						return
					}
					body, err := io.ReadAll(resp.Body)
					answers <- socketAnswer{status: resp.StatusCode, header: resp.Header, body: body, err: err}
				}()
				fmt.Fprintf(conn, "%s %s HTTP/1.1\r\nHost: agent-socket\r\nContent-Length: %d\r\n\r\n", c.method, c.path, size)
				// Half of the body is more than the socket can hold, so the
				// wrapper reads the body when this write ends.
				if _, err := conn.Write(make([]byte, size/2)); err != nil {
					t.Fatalf("the wrapper does not read the body: %v, and the answer is %s", err,
						nextAnswer(t, "the call", answers, answersWithin))
				}

				inTime(t, "the end", stopsWithin, func() { end.end(r.e) })

				wantStopped(t, "the "+c.name, nextAnswer(t, "the "+c.name+" after the end", answers, stopsWithin), end.says)
				if n := len(r.got()); n != 0 {
					t.Errorf("SolidTrace got %d calls, want none", n)
				}
			})
		}
	}
}

func TestAfterTheMarkOrTheEndANewArtifactCallGetsA409(t *testing.T) {
	large := tooLargeImage()[:4<<20]
	for _, end := range artifactEnds {
		t.Run(end.name, func(t *testing.T) {
			r := serveArtifacts(t, nil)
			end.end(r.e)

			for _, c := range artifactCalls {
				wantStopped(t, "the "+c.name, r.call(c.method, c.path, c.body), end.says)
			}
			wantStopped(t, "the add of 4 MiB", r.call(http.MethodPost, addPath, large), end.says)
			if n := len(r.got()); n != 0 {
				t.Errorf("SolidTrace got %d calls, want none", n)
			}
		})
	}
}

// notItselfBoundary does not start the wrapper's own program: here that is the
// test binary, which would run each test again.
type notItselfBoundary struct{ startBoundary }

func (b notItselfBoundary) Start(cmd *exec.Cmd) error {
	if own, err := ownProgram(); err != nil || cmd.Path == own {
		return fmt.Errorf("the test does not start %s", cmd.Path)
	}
	return b.startBoundary.Start(cmd)
}

func TestTheEndOfAHarnessThatExitsByItselfDoesNotWaitForAnArtifactUpload(t *testing.T) {
	root := t.TempDir()
	remote, _ := seedRemote(t, root)
	started, exit := filepath.Join(root, "started"), filepath.Join(root, "exit")
	harness := filepath.Join(root, "harness")
	script := "#!/bin/sh\ntouch " + started + "\nfor i in $(seq 500); do [ -e " + exit + " ] && exit 0; sleep 0.02; done\n"
	if err := os.WriteFile(harness, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	r := newArtifactRun(t, func(cfg *config, task *dispatcherapi.Task) {
		cfg.workspace, cfg.cache, cfg.harness = filepath.Join(root, "workspace"), filepath.Join(root, "cache"), harness
		cfg.clock, cfg.limitEvery, cfg.uploadEvery = time.Now, 20*time.Millisecond, time.Hour
		task.CloneURL, task.Branch, task.AccountToken = remote, dispatcherapi.RunBranch("r-1"), "account-token"
	})
	e := r.e
	e.boundary = notItselfBoundary{}
	e.memory = emptyMemory(t, e.cfg, io.Discard)
	t.Cleanup(e.uploads.close)
	held := r.hold(t)
	ended := make(chan dispatcherapi.ExecutionEnd, 1)
	go func() { ended <- e.work(context.Background(), os.Environ()) }()
	eventually(t, "the harness did not start", func() bool {
		select {
		case end := <-ended:
			t.Fatalf("the Execution ended before its harness started: %+v\n%s", end, r.log)
		default:
		}
		_, err := os.Stat(started)
		return err == nil
	})
	defer func() {
		_ = os.WriteFile(exit, nil, 0o600)
		held.release()
	}()
	answers := r.start(1, http.MethodPost, addPath, []byte("# Cart\n"))
	held.waitForOne(t, answers)

	if err := os.WriteFile(exit, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	select {
	case end := <-ended:
		if end.Reason != dispatcherapi.EndHarnessExited {
			t.Errorf("the Execution ended with %+v, want %s", end, dispatcherapi.EndHarnessExited)
		}
	case <-time.After(answersWithin):
		t.Fatalf("the Execution did not end in %s: it waits for the upload", answersWithin)
	}
	wantStopped(t, "the upload", nextAnswer(t, "the upload after the end", answers, stopsWithin), "the Execution is ending")
}

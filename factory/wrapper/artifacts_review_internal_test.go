package wrapper

import (
	"bytes"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
)

func TestAnArtifactUploadHidesEachValueThatTheRunLogsMask(t *testing.T) {
	const (
		account = "account-token-of-the-artifact-tests"
		forge   = "forge-token-of-the-artifact-tests"
		mcp     = "mcp-token-of-the-artifact-tests"
		dev     = "dev-environment-token-of-the-artifact-tests"
	)
	values := []string{runSecret, account, forge, mcp, dev}
	var pairs []string
	for _, v := range values {
		pairs = append(pairs, v, strings.Repeat("*", len(v)))
	}
	masked := strings.NewReplacer(pairs...).Replace
	serve := func(t *testing.T) *artifactRun {
		return serveArtifacts(t, func(_ *config, task *dispatcherapi.Task) {
			task.Secrets = []string{runSecret}
			task.AccountToken, task.ForgeToken = account, forge
			task.MCP = &dispatcherapi.MCPToken{Token: mcp}
			task.DevEnvironmentToken = &dispatcherapi.DevEnvironmentToken{Token: dev}
		})
	}
	text := "# env\n\n" + strings.Join(values, "\n") + "\n"
	caption := "With " + strings.Join(values, " and ")
	for _, c := range []struct {
		name, method, path, file string
	}{
		{"add", http.MethodPost, addPath, text},
		{"change", http.MethodPatch, changePath, text},
		{"change of the caption only", http.MethodPatch, changePath, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := serve(t)

			a := r.call(c.method, c.path+query(caption), []byte(c.file))

			wantArtifact(t, "the call", a, storedArtifact(len(c.file)))
			got := r.one(t)
			if want := masked(c.file); string(got.body) != want {
				t.Errorf("SolidTrace got the body %q, want %q", got.body, want)
			}
			if got, want := got.query.Get("caption"), masked(caption); got != want {
				t.Errorf("SolidTrace got the caption %q, want %q", got, want)
			}
		})
	}
	t.Run("an image keeps its bytes", func(t *testing.T) {
		r := serve(t)
		file := slices.Concat(realFiles(t)["PNG"], []byte(text))

		a := r.call(http.MethodPost, addPath, file)

		wantArtifact(t, "the add", a, storedArtifact(len(file)))
		if got := r.one(t); !bytes.Equal(got.body, file) {
			t.Errorf("SolidTrace got %q, want the bytes of the file %q", got.body, file)
		}
	})
}

func TestAnArtifactUploadOfAClientThatLeftBeforeItsTurnDoesNotReachSolidTrace(t *testing.T) {
	// The relay can see that a client left and still send its call, or not:
	// that depends on the scheduler. With 60 clients and 2 processors, some of
	// their calls reach SolidTrace in each run.
	const leavers = 60
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(2))
	r := serveArtifacts(t, nil)
	released := make(chan struct{})
	release := sync.OnceFunc(func() { close(released) })
	t.Cleanup(release)
	r.answer = func(w http.ResponseWriter, _ *http.Request, call solidTraceCall) {
		<-released
		answerWith(w, http.StatusOK, storedArtifact(len(call.body)))
	}
	var entered, returned atomic.Int32
	relay := r.server.Handler
	r.server.Handler = http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		entered.Add(1)
		defer returned.Add(1)
		relay.ServeHTTP(w, req)
	})
	slow := []byte("# A slow upload\n")
	running := r.start(artifactSlots, http.MethodPost, addPath, slow)
	eventually(t, "the slots did not fill", func() bool { return len(r.got()) == artifactSlots })
	stays := []byte("# The client stays\n")
	patient := r.start(1, http.MethodPost, addPath, stays)
	stale := []byte("# The client gave up\n")
	var conns []net.Conn
	for i := range leavers {
		c := artifactCalls[i%2]
		conn, _ := r.startOnConnection(t, c.method, c.path, len(stale))
		if _, err := conn.Write(stale); err != nil {
			t.Fatal(err)
		}
		conns = append(conns, conn)
	}
	const calls = artifactSlots + 1 + leavers
	eventually(t, "not each call is at the wrapper", func() bool { return entered.Load() == calls })
	if n := len(r.got()); n != artifactSlots {
		t.Fatalf("SolidTrace got %d calls while %d uploads run, want %d", n, artifactSlots, artifactSlots)
	}

	for _, conn := range conns {
		conn.Close()
	}
	// A wrapper that sees a client leave ends its call now. One that looks
	// only at the client's turn ends it after the release, so this wait fails
	// nothing.
	for deadline := time.Now().Add(time.Second); returned.Load() < leavers && time.Now().Before(deadline); {
		time.Sleep(5 * time.Millisecond)
	}
	release()

	wantArtifact(t, "the client that stays", nextAnswer(t, "the client that stays", patient, answersWithin),
		storedArtifact(len(stays)))
	for range artifactSlots {
		wantArtifact(t, "a slow upload", nextAnswer(t, "a slow upload", running, answersWithin), storedArtifact(len(slow)))
	}
	eventually(t, "not each call of the wrapper ended", func() bool { return returned.Load() == calls })
	// SolidTrace can record a call that the wrapper stopped after that call
	// ended in the wrapper.
	time.Sleep(200 * time.Millisecond)
	if n := len(r.got()) - artifactSlots - 1; n != 0 {
		t.Errorf("SolidTrace got %d calls of the %d clients that left before their turn, want 0", n, leavers)
	}
}

// Caddy in front of EventStore speaks HTTP/2, where all calls of one transport
// share the flow control of one connection.
func TestTheTranscriptGoesOnOverHTTP2WhileAnArtifactUploadIsHeld(t *testing.T) {
	const line = `{"type":"user","message":{"role":"user","content":"during the upload"}}` + "\n"
	held, transcripts := make(chan struct{}, 1), make(chan struct{}, 1)
	released := make(chan struct{})
	release := sync.OnceFunc(func() { close(released) })
	solidTrace := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if strings.HasSuffix(req.URL.Path, "/artifacts") {
			held <- struct{}{}
			// It does not read the body.
			select {
			case <-released:
				answerWith(w, http.StatusCreated, storedArtifact(0))
			case <-req.Context().Done():
			}
			return
		}
		if _, err := io.ReadAll(req.Body); err == nil && req.Method == http.MethodPost {
			select {
			case transcripts <- struct{}{}:
			default:
			}
		}
		answerWith(w, http.StatusOK, map[string]any{"files": []any{}, "stored": true, "end_offset": len(line)})
	}))
	solidTrace.EnableHTTP2 = true
	solidTrace.StartTLS()
	t.Cleanup(solidTrace.Close)
	r := newArtifactRun(t, func(cfg *config, task *dispatcherapi.Task) {
		cfg.uploadEvery, task.IngestURL = 20*time.Millisecond, solidTrace.URL
	})
	// Before the first call, so that a relay with its own clone of this
	// transport has the trust too.
	r.e.uploads.capturer.API.HTTP.Transport.(*http.Transport).TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
	if err := r.e.uploads.prepare(runUser{}); err != nil {
		t.Fatal(err)
	}
	server, err := r.e.serveSocket(os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { server.Close() })
	// More than the server takes of a body that it does not read.
	file := append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 4<<20)...)
	answers := r.start(1, http.MethodPost, addPath, file)
	select {
	case <-held:
	case a := <-answers:
		t.Fatalf("the add got its answer before SolidTrace got the call: %s", a)
	case <-time.After(answersWithin):
		t.Fatalf("SolidTrace got no Artifact in %s", answersWithin)
	}
	// The body of the Artifact takes all that the connection lets it send.
	time.Sleep(300 * time.Millisecond)
	if err := os.WriteFile(filepath.Join(r.e.cfg.projectDir(), runSession+".jsonl"), []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		release()
		r.e.uploads.stopLoop()
	})

	r.e.uploads.start()

	select {
	case <-transcripts:
	case <-time.After(3 * time.Second):
		t.Errorf("no transcript arrived in 3 s, while SolidTrace holds one Artifact")
	}
	release()
	nextAnswer(t, "the held add", answers, answersWithin)
}

// A wrapper that reads a small file before the wait holds it in its memory, so
// it must do that for a limited number of calls.
func TestAnArtifactUploadThatWaitsIsOneOfAtMost64WhoseSmallFileTheWrapperReads(t *testing.T) {
	const calls, limit = 100, 64
	r := serveArtifacts(t, nil)
	for range artifactSlots {
		r.e.artifactSlots <- struct{}{}
	}
	// The largest file that the wrapper reads before the wait, and more than
	// the socket and the server's buffer hold. So the write of a client ends
	// only when the wrapper reads the file.
	file := make([]byte, readBeforeWait)
	var written atomic.Int32
	var answers []chan socketAnswer
	for i := range calls {
		c := artifactCalls[i%2]
		conn, answer := r.startOnConnection(t, c.method, c.path, len(file))
		answers = append(answers, answer)
		go func() {
			if _, err := conn.Write(file); err == nil {
				written.Add(1)
			}
		}()
	}
	// A wrapper with no limit reads each file at once. One with a limit stops,
	// and this wait fails nothing.
	for deadline := time.Now().Add(time.Second); written.Load() <= limit && time.Now().Before(deadline); {
		time.Sleep(5 * time.Millisecond)
	}
	// The other writes of such a wrapper end too before the count.
	time.Sleep(200 * time.Millisecond)
	if n := written.Load(); n > limit {
		t.Errorf("the wrapper read the files of %d of %d calls that wait for a slot, want at most %d", n, calls, limit)
	}

	for range artifactSlots {
		<-r.e.artifactSlots
	}

	for _, answer := range answers {
		wantArtifact(t, "a call that waited", nextAnswer(t, "a call that waited", answer, answersWithin),
			storedArtifact(len(file)))
	}
}

// The test frees the slots at once after the mark or the end, so a call that
// waits can get a slot before the wrapper cancels its context. With 1
// processor, that occurs in many of the tries.
func TestAnArtifactUploadThatWaitsForASlotSendsNothingAfterTheMarkOrTheEnd(t *testing.T) {
	const tries, waiting = 40, 4
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1))
	file := []byte("# The file that waits\n")
	for _, end := range artifactEnds {
		t.Run(end.name, func(t *testing.T) {
			var runs []*artifactRun
			var wrong []string
			for range tries {
				r := serveArtifacts(t, nil)
				runs = append(runs, r)
				// Gives the wrapper a connection to SolidTrace, so that a
				// later send does not wait for one.
				wantArtifact(t, "the first add", r.call(http.MethodPost, addPath, file), storedArtifact(len(file)))
				for range artifactSlots {
					r.e.artifactSlots <- struct{}{}
				}
				answers := r.start(waiting, http.MethodPost, addPath, file)
				eventually(t, "not each call waits", func() bool { return len(r.e.earlyReads) == waiting })
				time.Sleep(2 * time.Millisecond)

				end.end(r.e)
				for range artifactSlots {
					<-r.e.artifactSlots
				}

				for range waiting {
					a := nextAnswer(t, "a call that waited", answers, stopsWithin)
					if a.err != nil || a.status != http.StatusConflict || !strings.Contains(problemOf(a.body), end.says) {
						wrong = append(wrong, a.String())
					}
				}
			}
			// SolidTrace can record a call after the wrapper stopped it.
			time.Sleep(200 * time.Millisecond)
			sent := -tries
			for _, r := range runs {
				sent += len(r.got())
			}
			if sent != 0 {
				t.Errorf("SolidTrace got %d calls in %d tries after the wrapper was %s, want none", sent, tries, end.name)
			}
			if len(wrong) != 0 {
				t.Errorf("%d of %d calls that waited got no 409 with %q, the first one: %s", len(wrong), tries*waiting,
					end.says, wrong[0])
			}
		})
	}
}

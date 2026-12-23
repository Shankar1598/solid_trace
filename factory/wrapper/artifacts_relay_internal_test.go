package wrapper

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"testing"
	"time"
)

// startOnConnection sends only the headers of a call, on a connection that the
// test writes and closes itself.
func (r *artifactRun) startOnConnection(t *testing.T, method, path string, size int) (net.Conn, chan socketAnswer) {
	t.Helper()
	conn, err := net.Dial("unix", r.e.cfg.socket())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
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
	fmt.Fprintf(conn, "%s %s HTTP/1.1\r\nHost: agent-socket\r\nContent-Length: %d\r\n\r\n", method, path, size)
	return conn, answers
}

func TestAnArtifactUploadThatWaitsForItsTurnStopsWithTheExecution(t *testing.T) {
	for _, end := range artifactEnds {
		for _, c := range artifactCalls[:2] {
			t.Run(end.name+" "+c.name, func(t *testing.T) {
				r := serveArtifacts(t, nil)
				for range artifactSlots {
					r.e.artifactSlots <- struct{}{}
				}
				_, noBody := r.startOnConnection(t, c.method, c.path, 100)
				waiting := map[string]chan socketAnswer{
					"with its body":                 r.start(1, c.method, c.path, c.body),
					"with a body that is not there": noBody,
				}
				time.Sleep(100 * time.Millisecond)
				for name, answers := range waiting {
					select {
					case a := <-answers:
						t.Fatalf("the %s %s did not wait: %s", c.name, name, a)
					default:
					}
				}

				inTime(t, "the end", stopsWithin, func() { end.end(r.e) })

				for name, answers := range waiting {
					wantStopped(t, "the "+c.name+" "+name, nextAnswer(t, c.name+" "+name, answers, stopsWithin), end.says)
				}
				if n := len(r.got()); n != 0 {
					t.Errorf("SolidTrace got %d calls, want none", n)
				}
			})
		}
	}
}

func TestAfterTheEndAnArtifactCallDoesNotWaitForItsBody(t *testing.T) {
	for _, end := range artifactEnds {
		for _, c := range artifactCalls {
			t.Run(end.name+" "+c.name, func(t *testing.T) {
				r := serveArtifacts(t, nil)
				end.end(r.e)

				_, answers := r.startOnConnection(t, c.method, c.path, 100)

				wantStopped(t, "the "+c.name, nextAnswer(t, "the "+c.name, answers, stopsWithin), end.says)
			})
		}
	}
}

func TestAChangeOfOnlyTheCaptionOfAnArtifactSendsNoBody(t *testing.T) {
	r := serveArtifacts(t, nil)

	wantArtifact(t, "the change", r.call(http.MethodPatch, changePath+query("The cart"), nil), storedArtifact(0))

	got := r.one(t)
	if kind, has := got.header["Content-Type"]; has || len(got.body) != 0 || got.header.Get("Transfer-Encoding") != "" {
		t.Errorf("SolidTrace got %d bytes with the type %q, want no body and no type", len(got.body), kind)
	}
}

func TestTheAgentThatGoesAwayEndsAnArtifactUploadAndFreesItsSlot(t *testing.T) {
	for _, c := range artifactCalls {
		t.Run(c.name, func(t *testing.T) {
			r := serveArtifacts(t, nil)
			held := r.hold(t)
			conn, answers := r.startOnConnection(t, c.method, c.path, len(c.body))
			if _, err := conn.Write(c.body); err != nil {
				t.Fatal(err)
			}
			held.waitForOne(t, answers)

			conn.Close()

			eventually(t, "the call of SolidTrace still runs", func() bool { return held.running.Load() == 0 })
			eventually(t, "the call still has its slot", func() bool { return len(r.e.artifactSlots) == 0 })
		})
	}
}

func TestAnArtifactUploadWaitsForASlotBeforeTheWrapperReadsItsFile(t *testing.T) {
	// More than the socket and the server's buffer hold.
	file := make([]byte, 8<<20)
	for _, c := range artifactCalls[:2] {
		t.Run(c.name, func(t *testing.T) {
			r := serveArtifacts(t, nil)
			held := r.hold(t)
			first := r.start(2, c.method, c.path, c.body)
			held.waitForOne(t, first)
			held.waitForOne(t, first)
			conn, third := r.startOnConnection(t, c.method, c.path, len(file))

			_ = conn.SetWriteDeadline(time.Now().Add(500 * time.Millisecond))
			sent, err := conn.Write(file)

			if !errors.Is(err, os.ErrDeadlineExceeded) {
				t.Fatalf("the third upload wrote %d of %d bytes with the error %v, want a write that waits", sent,
					len(file), err)
			}
			if n := len(r.got()); n != 2 {
				t.Fatalf("SolidTrace got %d calls while 2 uploads run, want 2", n)
			}
			held.release()
			_ = conn.SetWriteDeadline(time.Now().Add(answersWithin))
			if _, err := conn.Write(file[sent:]); err != nil {
				t.Fatalf("the wrapper does not read the third file after the release: %v", err)
			}
			wantArtifact(t, "the third upload", nextAnswer(t, "the third upload", third, answersWithin),
				storedArtifact(len(file)))
			for range 2 {
				wantArtifact(t, "a held upload", nextAnswer(t, "a held upload", first, answersWithin),
					storedArtifact(len(c.body)))
			}
		})
	}
}

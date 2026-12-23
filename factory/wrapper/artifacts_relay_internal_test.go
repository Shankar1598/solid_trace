package wrapper

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/http"
	"testing"
	"time"
)

// startWithNoBody starts a call that names a body of size bytes, and sends
// none of it.
func (r *artifactRun) startWithNoBody(t *testing.T, method, path string, size int) chan socketAnswer {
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
	return answers
}

func TestAnArtifactUploadThatWaitsForItsTurnStopsWithTheExecution(t *testing.T) {
	for _, end := range artifactEnds {
		for _, c := range artifactCalls[:2] {
			t.Run(end.name+" "+c.name, func(t *testing.T) {
				r := serveArtifacts(t, nil)
				for range artifactSlots {
					r.e.artifactSlots <- struct{}{}
				}
				waiting := map[string]chan socketAnswer{
					"with its body":                 r.start(1, c.method, c.path, c.body),
					"with a body that is not there": r.startWithNoBody(t, c.method, c.path, 100),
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

				answers := r.startWithNoBody(t, c.method, c.path, 100)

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

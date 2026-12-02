package wrapper

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
)

// The end of an idle take-over by the Dispatcher's answer to the idle
// call: a hand-back, an end with no hand-back when the Run does not
// continue, and no end when the Dispatcher is from before the idle call.
// With no answer, the wrapper calls again.
func TestAnIdleTakeOverEndsByTheDispatchersAnswerToTheIdleCall(t *testing.T) {
	why := "the take-over was idle for 30m0s (the idle limit)"
	for name, c := range map[string]struct {
		status       int
		done, ending bool
		reason, says string
	}{
		"handed back":               {status: http.StatusNoContent, done: true, ending: true, reason: dispatcherapi.EndHandedBack},
		"the Run does not continue": {status: http.StatusConflict, done: true, ending: true, reason: dispatcherapi.EndTimeout},
		"a Dispatcher from before":  {status: http.StatusNotFound, done: true, says: "does not know the idle call"},
		"no answer":                 {},
	} {
		t.Run(name, func(t *testing.T) {
			url := "http://127.0.0.1:1"
			if c.status != 0 {
				dispatcher := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.URL.Path != dispatcherapi.Path+"/executions/t-1/idle" {
						t.Errorf("the call went to %s", r.URL.Path)
					}
					w.WriteHeader(c.status)
				}))
				t.Cleanup(dispatcher.Close)
				url = dispatcher.URL
			}
			identity := filepath.Join(t.TempDir(), "identity")
			if err := os.WriteFile(identity, []byte("jwt"), 0o600); err != nil {
				t.Fatal(err)
			}
			var log bytes.Buffer
			e := &execution{log: &log, stopTerminal: func() {},
				client: newClient(config{dispatcherURL: url, execution: "t-1", identityFile: identity})}

			done := e.endIdle(30 * time.Minute)

			e.mu.Lock()
			defer e.mu.Unlock()
			if e.kill != nil {
				e.kill.Stop()
			}
			if done != c.done || e.ending != c.ending || e.endReason != c.reason {
				t.Errorf("endIdle gave %v with the end %v %q, want %v with %v %q", done, e.ending, e.endReason, c.done,
					c.ending, c.reason)
			}
			if c.ending && e.endError != why {
				t.Errorf("the end's error is %q, want %q", e.endError, why)
			}
			if !strings.Contains(log.String(), c.says) {
				t.Errorf("the log has no %q:\n%s", c.says, log.String())
			}
		})
	}
}

package wrapper

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
)

// idleExecution is a take-over Execution whose terminal runs, with the
// Dispatcher at url.
func idleExecution(t *testing.T, url string) (*execution, *bytes.Buffer) {
	t.Helper()
	identity := filepath.Join(t.TempDir(), "identity")
	if err := os.WriteFile(identity, []byte("jwt"), 0o600); err != nil {
		t.Fatal(err)
	}
	var log bytes.Buffer
	e := &execution{log: &log, stopTerminal: func() {},
		client: newClient(config{dispatcherURL: url, execution: "t-1", identityFile: identity})}
	t.Cleanup(func() {
		e.mu.Lock()
		defer e.mu.Unlock()
		if e.kill != nil {
			e.kill.Stop()
		}
	})
	return e, &log
}

// The Dispatcher's answer to the idle call: a hand-back (its command then
// ends the take-over), an end with no hand-back when the Run does not
// continue, and no end when the Dispatcher is from before the idle call.
// With no answer, or with one that is not final, the take-over does not
// end: the wrapper calls again.
func TestAnIdleTakeOverEndsByTheDispatchersAnswerToTheIdleCall(t *testing.T) {
	for name, c := range map[string]struct {
		status        int
		again, ending bool
		says          string
	}{
		"handed back":                 {status: http.StatusNoContent},
		"the Run does not continue":   {status: http.StatusConflict, ending: true, says: "answered the idle call with 409"},
		"a Dispatcher from before":    {status: http.StatusNotFound, says: "does not know the idle call"},
		"a Dispatcher that is down":   {status: http.StatusBadGateway, again: true},
		"a Dispatcher error":          {status: http.StatusInternalServerError, again: true},
		"an identity that is refused": {status: http.StatusUnauthorized, again: true},
		"no answer":                   {again: true},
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
			e, log := idleExecution(t, url)

			err := e.endIdle(30 * time.Minute)

			e.mu.Lock()
			defer e.mu.Unlock()
			if (err != nil) != c.again || e.ending != c.ending {
				t.Errorf("endIdle gave %v with the end %v, want a call again %v with the end %v", err, e.ending,
					c.again, c.ending)
			}
			if c.ending && (e.endReason != dispatcherapi.EndTimeout || e.endError != idleWhy(30*time.Minute)) {
				t.Errorf("the end is %q (%q), want a timeout at the idle limit", e.endReason, e.endError)
			}
			if !strings.Contains(log.String(), c.says) {
				t.Errorf("the log has no %q:\n%s", c.says, log.String())
			}
		})
	}
}

// Only the hand-back command of the idle call ends the take-over with the
// idle limit as its error. A person's hand-back has no such error, also
// when it comes while the idle call is open, or after an idle call that
// did not hand the Run back.
func TestOnlyTheIdleCallsHandBackEndsWithTheIdleLimit(t *testing.T) {
	why := idleWhy(dispatcherapi.DefaultIdleLimit)
	for name, c := range map[string]struct {
		// idle is the answer to the idle call (0: no answer). during: the
		// answer comes after the hand-back command.
		idle      int
		during    bool
		idleLimit bool
		want      string
	}{
		"the idle call's hand-back":                      {idle: http.StatusNoContent, during: true, idleLimit: true, want: why},
		"a person's hand-back during the idle call":      {idle: http.StatusNoContent, during: true},
		"a person's hand-back after an idle call of 404": {idle: http.StatusNotFound},
		"a person's hand-back after no answer":           {},
	} {
		t.Run(name, func(t *testing.T) {
			served := make(chan struct{})
			polls := 0
			mux := http.NewServeMux()
			mux.HandleFunc(dispatcherapi.Path+"/executions/t-1/commands", func(w http.ResponseWriter, r *http.Request) {
				if polls++; polls > 1 {
					w.WriteHeader(http.StatusConflict)
					return
				}
				json.NewEncoder(w).Encode(dispatcherapi.Commands{Commands: []dispatcherapi.Command{
					{Seq: 1, Kind: dispatcherapi.CommandHandBack, IdleLimit: c.idleLimit}}})
				close(served)
			})
			mux.HandleFunc(dispatcherapi.Path+"/executions/t-1/idle", func(w http.ResponseWriter, r *http.Request) {
				if c.during {
					<-served
				}
				if c.idle == 0 {
					panic(http.ErrAbortHandler)
				}
				w.WriteHeader(c.idle)
			})
			dispatcher := httptest.NewServer(mux)
			t.Cleanup(dispatcher.Close)
			e, _ := idleExecution(t, dispatcher.URL)

			idled := make(chan error, 1)
			go func() { idled <- e.endIdle(dispatcherapi.DefaultIdleLimit) }()
			if !c.during {
				<-idled
			}
			e.pollCommands(context.Background())
			if c.during {
				<-idled
			}

			e.mu.Lock()
			defer e.mu.Unlock()
			if e.endReason != dispatcherapi.EndHandedBack || e.endError != c.want {
				t.Errorf("the take-over ended with %q (%q), want handed back (%q)", e.endReason, e.endError, c.want)
			}
		})
	}
}

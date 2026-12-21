package wrapper

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
)

// relayStageCall serves one of the stage routes of the agent's socket: it
// sends the agent's body (decoded into body, or none when body is nil) to
// the Dispatcher's verb call, and gives the answer back. A 404 of the
// Dispatcher is an older Dispatcher: the agent's CLI tells it apart from
// an older wrapper, whose socket has no such route, with the same status.
func (e *execution) relayStageCall(verb, usage string, body func() any) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var send any = struct{}{}
		if body != nil {
			send = body()
			if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(send); err != nil {
				writeProblem(w, http.StatusBadRequest, usage)
				return
			}
		}
		ctx, stop := context.WithCancel(r.Context())
		defer stop()
		defer context.AfterFunc(e.marked, stop)()
		if e.isMarked() {
			writeProblem(w, http.StatusConflict, errMarked.Error()+": a "+verb+" call now does not count")
			return
		}
		e.mu.Lock()
		ending := e.ending
		e.mu.Unlock()
		if ending {
			writeProblem(w, http.StatusConflict, "the Execution is ending: a "+verb+" call now does not count")
			return
		}
		a, err := e.client.call(ctx, verb, send)
		switch {
		case err != nil && e.isMarked():
			writeProblem(w, http.StatusConflict, errMarked.Error()+": the "+verb+" call stopped")
		case err != nil:
			writeProblem(w, http.StatusBadGateway, "the wrapper could not send the call: "+err.Error())
		case a.status == http.StatusNotFound:
			writeProblem(w, http.StatusNotFound, "the Dispatcher does not know this call")
		case a.status/100 != 2:
			writeProblem(w, a.status, a.message)
		default:
			w.Header().Set("Content-Type", "application/json")
			w.Write(a.body)
		}
	}
}

// checkRecordWait is how long a check waits for the Dispatcher to record
// its result before it answers the agent.
const checkRecordWait = 10 * time.Second

// sendCheck gives the Dispatcher the result of a check, with no output, so
// that its rows hold the check before the agent's next call. The check's
// answer does not depend on it: a failure is only logged.
func (e *execution) sendCheck(ctx context.Context, result dispatcherapi.CheckResult) {
	ctx, cancel := context.WithTimeout(ctx, checkRecordWait)
	defer cancel()
	result.Output = ""
	a, err := e.client.call(ctx, "checks", result)
	if err == nil {
		err = a.err("checks")
	}
	if err != nil {
		fmt.Fprintf(e.log, "wrapper: the Dispatcher has no record of the check %q: %v\n", result.Command, err)
	}
}

// stamp gives the commit and the clean-tree flag of the work tree. A
// stamp is both or none: with no commit, the check has no stamp.
func (e *execution) stamp(ctx context.Context, environ []string) (head string, clean bool) {
	ctx, cancel := context.WithTimeout(ctx, stampWait)
	defer cancel()
	head, _, err := e.git(ctx, environ, e.workDir, "rev-parse", "HEAD")
	if err != nil {
		return "", false
	}
	changes, _, err := e.git(ctx, environ, e.workDir, "status", "--porcelain", "--untracked-files=normal")
	if err != nil {
		return "", false
	}
	return strings.TrimSpace(head), strings.TrimSpace(changes) == ""
}

const stampWait = 30 * time.Second

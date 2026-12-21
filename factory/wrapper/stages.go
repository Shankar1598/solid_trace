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

// relayStageCall sends the agent's call to the Dispatcher under verb and gives
// back its answer. command is the name that the agent ran, for the messages.
func (e *execution) relayStageCall(verb, command, usage string, body func() any) http.HandlerFunc {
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
			writeProblem(w, http.StatusConflict, errMarked.Error()+": a "+command+" call now does not count")
			return
		}
		e.mu.Lock()
		ending := e.ending
		e.mu.Unlock()
		if ending {
			writeProblem(w, http.StatusConflict, "the Execution is ending: a "+command+" call now does not count")
			return
		}
		a, err := e.client.call(ctx, verb, send)
		switch {
		case err != nil && e.isMarked():
			writeProblem(w, http.StatusConflict, errMarked.Error()+": the "+command+" call stopped")
		case err != nil:
			writeProblem(w, http.StatusBadGateway, "the wrapper could not send the call: "+err.Error())
		case a.status == http.StatusNotFound:
			// An older Dispatcher has no route for the verb. The agent's CLI
			// reads this 404 as it reads the 404 of an older wrapper, whose
			// socket has no such route: the factory does not know the call.
			writeProblem(w, http.StatusNotFound, "the Dispatcher does not know this call")
		case a.status/100 != 2:
			writeProblem(w, a.status, a.message)
		default:
			w.Header().Set("Content-Type", "application/json")
			w.Write(a.body)
		}
	}
}

const (
	// checkRecordWait is the time that a check's record gets at the Dispatcher.
	checkRecordWait = 10 * time.Second
	// stampWait is the time that the stamp's two git commands get together.
	stampWait = 30 * time.Second
)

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

// stamp gives the head commit of the work tree and whether the tree is clean.
// It is both or none: with no commit, the check has no stamp. git takes no
// optional lock, so its status does not write .git/index while the agent
// runs git.
func (e *execution) stamp(ctx context.Context, environ []string) (head string, clean bool) {
	ctx, cancel := context.WithTimeout(ctx, stampWait)
	defer cancel()
	head, _, err := e.git(ctx, environ, e.workDir, "rev-parse", "HEAD")
	if err != nil {
		return "", false
	}
	changes, _, err := e.git(ctx, environ, e.workDir, "--no-optional-locks", "status", "--porcelain", "--untracked-files=normal")
	if err != nil {
		return "", false
	}
	return strings.TrimSpace(head), strings.TrimSpace(changes) == ""
}

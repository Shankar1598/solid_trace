package wrapper

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"time"

	"github.com/solidtrace/cli/agentapi"
	"github.com/solidtrace/cli/dispatcherapi"
)

const restoreWait = 2 * time.Minute

const restoreTimeout = 10 * time.Minute

var errNoAgentSession = errors.New("SolidTrace has no Agent session")

func (u *uploads) restore(ctx context.Context, r runUser) (resumed bool, session string, err error) {
	session = u.task.SessionID
	found, resumed, err := u.download(ctx, r)
	if err != nil || resumed || !found {
		return resumed, session, err
	}
	if err := u.askFor(ctx, dispatcherapi.TokenRequest{NewSession: true}); err != nil {
		return false, "", fmt.Errorf("get a new Agent session id for the Run: %w", err)
	}
	u.mu.Lock()
	session = u.token.SessionID
	u.mu.Unlock()
	if !sessionIDShape(session) || session == u.task.SessionID {
		return false, "", fmt.Errorf("the Dispatcher gave %q as the new Agent session id", session)
	}
	fmt.Fprintf(u.log, "wrapper: restore: the new Agent session %s joins the Run\n", session)
	return false, session, nil
}

func (u *uploads) download(ctx context.Context, r runUser) (found, restored bool, err error) {
	if !sessionIDShape(u.task.SessionID) {
		return false, false, fmt.Errorf("%q is not an Agent session id", u.task.SessionID)
	}
	ctx, cancel := context.WithTimeout(ctx, restoreTimeout)
	defer cancel()
	hc := &http.Client{Transport: u.capturer.API.HTTP.Transport}
	deadline := time.Now().Add(restoreWait)
	for {
		download, err := u.capturer.API.DownloadAgentSession(ctx, hc, u.task.SessionID)
		var answer *agentapi.Error
		switch {
		case errors.As(err, &answer) && answer.Status == http.StatusNotFound:
			fmt.Fprintf(u.log, "wrapper: restore: %v %s: the harness starts it again\n", errNoAgentSession,
				u.task.SessionID)
			return false, false, nil
		case errors.As(err, &answer) && answer.Status == http.StatusServiceUnavailable && time.Now().Before(deadline):
			wait := time.Duration(max(answer.RetryAfter, 1)) * time.Second
			select {
			case <-ctx.Done():
				return false, false, ctx.Err()
			case <-time.After(wait):
			}
			continue
		case err != nil:
			return false, false, err
		}
		defer download.Archive.Close()
		files, err := agentapi.Extract(download.Archive, u.dir, "", func(name string) error { return r.giveIn(u.dir, name) })
		if err != nil {
			return false, false, err
		}
		transcript := false
		for _, f := range files {
			if f.Flags != "" {
				fmt.Fprintf(u.log, "wrapper: restore: %s is %s in SolidTrace: it is not restored\n", f.Name, f.Flags)
			} else if f.Name == u.task.SessionID+".jsonl" {
				transcript = true
			}
		}
		if !transcript {
			fmt.Fprintf(u.log, "wrapper: restore: SolidTrace has no complete transcript of the Agent session %s\n",
				u.task.SessionID)
			return true, false, nil
		}
		return true, true, nil
	}
}

func sessionIDShape(id string) bool { return sessionFile.MatchString(id + ".jsonl") }

func (r runUser) giveIn(root *os.Root, name string) error {
	if !r.changes() {
		return nil
	}
	return root.Lchown(name, r.uid, r.gid)
}

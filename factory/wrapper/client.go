package wrapper

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
)

// client calls the Dispatcher for one Execution, with the wrapper's
// workload identity JWT. Only the wrapper holds the JWT. The Runner
// renews the JWT in identityFile before it expires, so each call reads
// the file again.
type client struct {
	url, execution, identityFile string
	http                         *http.Client
	// prHTTP is for the pr call, which waits on the forge.
	prHTTP *http.Client
	// mask is the Run secrets' mask of each call's body, from the task.
	mask mask
}

// answer is one answer of the Dispatcher.
type answer struct {
	status  int
	message string
	body    []byte
}

// maxAnswer is the largest answer that a call reads. The two memory calls,
// the download (memory) and the save (saveMemory), read at most
// maxMemoryAnswer.
const maxAnswer = 8 << 20

func (c *client) call(ctx context.Context, verb string, body any) (answer, error) {
	return c.send(ctx, c.http, verb, body, maxAnswer)
}

// callPR is the pr call, with the longer limit of prHTTP.
func (c *client) callPR(ctx context.Context, text dispatcherapi.PRText) (answer, error) {
	return c.send(ctx, c.prHTTP, "pr", text, maxAnswer)
}

// send sends one call, and reads at most limit bytes of its answer.
func (c *client) send(ctx context.Context, h *http.Client, verb string, body any, limit int64) (answer, error) {
	identity, err := os.ReadFile(c.identityFile)
	if err != nil {
		return answer{}, fmt.Errorf("read the workload identity: %w", err)
	}
	// With no HTML escapes, a JSON string has a value of a Run secret as
	// the mask finds it.
	var payload bytes.Buffer
	enc := json.NewEncoder(&payload)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(body); err != nil {
		return answer{}, err
	}
	url := c.url + dispatcherapi.Path + "/executions/" + c.execution + "/" + verb
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(c.mask.bytes(payload.Bytes())))
	if err != nil {
		return answer{}, err
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(identity)))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "solidtrace-wrapper")
	resp, err := h.Do(req)
	if err != nil {
		return answer{}, fmt.Errorf("reach the Dispatcher: %w", err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, limit))
	if err != nil {
		return answer{}, err
	}
	a := answer{status: resp.StatusCode, body: b}
	if resp.StatusCode/100 != 2 {
		var problem dispatcherapi.Problem
		_ = json.Unmarshal(b, &problem)
		a.message = problem.Error
	}
	return a, nil
}

func (a answer) err(verb string) error {
	if a.status/100 == 2 {
		return nil
	}
	return fmt.Errorf("the Dispatcher answered the %s call with %d: %s", verb, a.status, a.message)
}

// task is the task and secrets call. place names the machine, and the
// command that attaches a person to a take-over there. It sends the call
// tries times at most: again when the Dispatcher cannot be reached or
// answers 5xx. A second task call of a started Execution changes nothing.
func (c *client) task(ctx context.Context, place dispatcherapi.TaskRequest, tries int) (dispatcherapi.Task, error) {
	var task dispatcherapi.Task
	a, err := c.callAgain(ctx, "task", place, tries)
	if err == nil {
		err = json.Unmarshal(a.body, &task)
	}
	return task, err
}

// endTries is how many times the wrapper sends its end call when the
// Dispatcher cannot be reached or fails. A take-over's task call goes as
// many times: it keeps the work of the Execution before it.
const endTries = 5

// end is the end call. It tries again when the Dispatcher cannot be
// reached or answers 5xx. It gives the take-over Execution that follows
// on this machine ("" is none).
func (c *client) end(ctx context.Context, end dispatcherapi.ExecutionEnd) (string, error) {
	a, err := c.callAgain(ctx, "end", end, endTries)
	if a.status == http.StatusBadRequest && (end.SaveFailed || end.Saved) {
		// A Dispatcher from before SaveFailed or Saved refuses a body with
		// them.
		end.SaveFailed, end.Saved = false, false
		a, err = c.callAgain(ctx, "end", end, endTries)
	}
	if err != nil {
		return "", err
	}
	var next dispatcherapi.EndAnswer
	if len(a.body) > 0 {
		if err := json.Unmarshal(a.body, &next); err != nil {
			return "", fmt.Errorf("read the end call's answer: %w", err)
		}
	}
	return next.TakeOver, nil
}

// recordSave is the saves call: it records the commit of a dev
// environment's save before its push (dispatcherapi.SaveRecord).
func (c *client) recordSave(ctx context.Context, commit string) error {
	_, err := c.callAgain(ctx, "saves", dispatcherapi.SaveRecord{Commit: commit}, 3)
	return err
}

// callAgain sends a call tries times at most, with a longer wait before
// each try: again when the Dispatcher cannot be reached or answers 5xx.
// It gives the first 2xx answer, or the error.
func (c *client) callAgain(ctx context.Context, verb string, body any, tries int) (answer, error) {
	return c.callAgainWithin(ctx, verb, body, tries, maxAnswer)
}

// callAgainWithin is callAgain, and reads at most limit bytes of each
// answer.
func (c *client) callAgainWithin(ctx context.Context, verb string, body any, tries int, limit int64) (answer, error) {
	var last error
	for try := 0; try < tries; try++ {
		if try > 0 {
			select {
			case <-ctx.Done():
				return answer{}, ctx.Err()
			case <-time.After(time.Duration(try) * time.Second):
			}
		}
		a, err := c.send(ctx, c.http, verb, body, limit)
		if err == nil && a.status/100 != 5 {
			return a, a.err(verb)
		}
		if err == nil {
			err = a.err(verb)
		}
		last = err
	}
	return answer{}, last
}

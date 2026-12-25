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
	prHTTP                       *http.Client
	mask                         mask
}

type answer struct {
	status  int
	message string
	body    []byte
}

const maxAnswer = 8 << 20

func (c *client) call(ctx context.Context, verb string, body any) (answer, error) {
	return c.send(ctx, c.http, verb, body, maxAnswer)
}

func (c *client) callPR(ctx context.Context, text dispatcherapi.PRText) (answer, error) {
	return c.send(ctx, c.prHTTP, "pr", text, maxAnswer)
}

// An older Dispatcher refuses a field that it does not know. review goes first,
// so one that knows head_commit still gets it. A 400 for another reason comes
// back from the last call.
func (c *client) callPRDroppingFieldsAfter400(ctx context.Context, text dispatcherapi.PRText) (answer, error) {
	a, err := c.callPR(ctx, text)
	if err == nil && a.status == http.StatusBadRequest && text.Review != nil {
		text.Review = nil
		a, err = c.callPR(ctx, text)
	}
	if err == nil && a.status == http.StatusBadRequest {
		text.HeadCommit = ""
		a, err = c.callPR(ctx, text)
	}
	return a, err
}

func (c *client) send(ctx context.Context, h *http.Client, verb string, body any, limit int64) (answer, error) {
	identity, err := os.ReadFile(c.identityFile)
	if err != nil {
		return answer{}, fmt.Errorf("read the workload identity: %w", err)
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return answer{}, err
	}
	url := c.url + dispatcherapi.Path + "/executions/" + c.execution + "/" + verb
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(c.mask.bytes(payload)))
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

func (c *client) task(ctx context.Context, place dispatcherapi.TaskRequest, tries int) (dispatcherapi.Task, error) {
	var task dispatcherapi.Task
	a, err := c.callAgain(ctx, "task", place, tries)
	if err == nil {
		err = json.Unmarshal(a.body, &task)
	}
	return task, err
}

const endTries = 5

func (c *client) end(ctx context.Context, end dispatcherapi.ExecutionEnd) (string, error) {
	a, err := c.callAgain(ctx, "end", end, endTries)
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

func (c *client) recordSave(ctx context.Context, commit string) error {
	_, err := c.callAgain(ctx, "saves", dispatcherapi.SaveRecord{Commit: commit}, 3)
	return err
}

func (c *client) callAgain(ctx context.Context, verb string, body any, tries int) (answer, error) {
	return c.callAgainWithin(ctx, verb, body, tries, maxAnswer)
}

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

// Package agentsocket is the agent's socket: the Unix socket on which the
// wrapper of an Execution serves 'solidtrace check', 'solidtrace report',
// 'solidtrace pr', 'solidtrace stage', 'solidtrace ticket',
// 'solidtrace status' and 'solidtrace artifact', and takes the events of the
// hooks of the harness's subagents. The agent holds no
// credential for the Dispatcher: the wrapper adds its own Run and Execution,
// and sends the call with its own identity. The wrapper sends the Artifact
// calls to SolidTrace with the token of the Execution, which the agent does
// not get.
//
// The protocol is HTTP over the socket, with JSON bodies. The Artifact calls
// are those of the agent ingest API: the body of an upload is the bytes of
// the file.
package agentsocket

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"time"

	"github.com/solidtrace/cli/agentapi"
	"github.com/solidtrace/cli/dispatcherapi"
	"github.com/solidtrace/cli/version"
)

// Env is the environment variable that holds the socket's path in the
// harness and its tools. It is set only inside a Run.
const Env = "SOLIDTRACE_AGENT_SOCKET"

// ArtifactsEnv is the environment variable that holds the path of the
// Run's artifacts/ directory in the harness and its tools. Files that the
// agent puts there upload with its Agent session, as artifacts/<name>.
const ArtifactsEnv = "SOLIDTRACE_ARTIFACTS_DIR"

// OrganizationURLEnv is the environment variable that holds the page of the
// Run's Organization in Console, in the harness and its tools. It is not set
// when the Dispatcher does not give the page.
const OrganizationURLEnv = "SOLIDTRACE_ORGANIZATION_URL"

// ReportPath is the path of a report on the socket.
const ReportPath = "/report"

// PRPath is the path of a pr call on the socket.
const PRPath = "/pr"

// CheckPath is the path of a check call on the socket.
const CheckPath = "/check"

// StagePath is the path of a stage call on the socket.
const StagePath = "/stage"

// TicketPath is the path of a ticket call on the socket.
const TicketPath = "/ticket"

// StatusPath is the path of a status call on the socket.
const StatusPath = "/status"

// SubagentPath is the path of the event of a subagent's hook on the socket.
const SubagentPath = "/subagent"

// The Artifact calls on the socket, as patterns of http.ServeMux. They are
// the calls of the agent ingest API, at the same paths.
const (
	AddArtifactRoute    = "POST " + agentapi.Path + "/agent-sessions/{session}/artifacts"
	ChangeArtifactRoute = "PATCH " + agentapi.Path + "/artifacts/{id}"
	DeleteArtifactRoute = "DELETE " + agentapi.Path + "/artifacts/{id}"
)

const baseURL = "http://agent-socket"

const prTimeout = 4 * time.Minute

// ErrNotInARun is the error when no socket is set.
var ErrNotInARun = errors.New("this command works only inside a Run: " + Env + " is not set")

// Error is the error of a call that the wrapper refused: the HTTP status
// and the message of the wrapper, or of the Dispatcher through it.
type Error struct {
	Status  int
	Message string
}

func (e Error) Error() string { return e.Message }

// Client returns an HTTP client that reaches the socket at path.
func Client(path string) *http.Client {
	return &http.Client{
		Timeout: 60 * time.Second,
		Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", path)
		}},
	}
}

// Report sends a report to the wrapper on the socket at path. The error
// of a refused report is the wrapper's or the Dispatcher's message.
func Report(ctx context.Context, path string, report dispatcherapi.Report) error {
	return call(ctx, Client(path), path, ReportPath, report, nil)
}

// PR sends a pr call to the wrapper on the socket at path, and gives the
// Run's PR. The error of a refused call is the wrapper's, the
// Dispatcher's or the forge's message.
func PR(ctx context.Context, path string, text dispatcherapi.PRText) (dispatcherapi.PR, error) {
	client := Client(path)
	client.Timeout = prTimeout
	var pr dispatcherapi.PR
	err := call(ctx, client, path, PRPath, text, &pr)
	return pr, err
}

// Check sends a check call to the wrapper on the socket at path, and
// gives the checks that the wrapper ran. The wrapper runs the commands,
// so the call has no time limit of its own: ctx ends it.
func Check(ctx context.Context, path string, run dispatcherapi.CheckRun) ([]dispatcherapi.CheckResult, error) {
	client := Client(path)
	client.Timeout = 0
	var answer dispatcherapi.CheckAnswer
	err := call(ctx, client, path, CheckPath, run, &answer)
	return answer.Checks, err
}

// Stage sends a stage call to the wrapper on the socket at path, and gives
// the Dispatcher's answer.
func Stage(ctx context.Context, path string, event dispatcherapi.StageEvent) (dispatcherapi.StageAnswer, error) {
	var answer dispatcherapi.StageAnswer
	err := call(ctx, Client(path), path, StagePath, event, &answer)
	return answer, err
}

// Ticket sends a ticket call to the wrapper on the socket at path, and gives
// the Dispatcher's answer.
func Ticket(ctx context.Context, path string, event dispatcherapi.TicketEvent) (dispatcherapi.StageAnswer, error) {
	var answer dispatcherapi.StageAnswer
	err := call(ctx, Client(path), path, TicketPath, event, &answer)
	return answer, err
}

// Status sends a status call to the wrapper on the socket at path, and gives
// the Run stage and the stage of each Build ticket.
func Status(ctx context.Context, path string) (dispatcherapi.Stages, error) {
	var stages dispatcherapi.Stages
	err := call(ctx, Client(path), path, StatusPath, struct{}{}, &stages)
	return stages, err
}

// Subagent gives the event of a subagent's hook to the wrapper on the socket
// at path. The wrapper answers at once, and sends it to the Dispatcher later.
func Subagent(ctx context.Context, path string, event dispatcherapi.SubagentEvent) error {
	return call(ctx, Client(path), path, SubagentPath, event, nil)
}

// Artifacts returns a client of the agent ingest API that makes the Artifact
// calls through the wrapper on the socket at path. The wrapper adds the token.
// A call has no time limit of its own: its context ends it.
func Artifacts(path string) *agentapi.Client {
	client := Client(path)
	client.Timeout = 0
	return &agentapi.Client{IngestURL: baseURL, HTTP: client, Version: version.Version}
}

func call(ctx context.Context, client *http.Client, path, route string, body, into any) error {
	if path == "" {
		return ErrNotInARun
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+route, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("reach the wrapper on %s: %w", path, err)
	}
	defer resp.Body.Close()
	answer, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode/100 != 2 {
		var problem dispatcherapi.Problem
		if json.Unmarshal(answer, &problem) == nil && problem.Error != "" {
			return Error{Status: resp.StatusCode, Message: problem.Error}
		}
		return Error{Status: resp.StatusCode, Message: fmt.Sprintf("the wrapper answered %d", resp.StatusCode)}
	}
	if into != nil {
		if err := json.Unmarshal(answer, into); err != nil {
			return fmt.Errorf("read the wrapper's answer: %w", err)
		}
	}
	return nil
}

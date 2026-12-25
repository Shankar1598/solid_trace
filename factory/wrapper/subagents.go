package wrapper

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/solidtrace/cli/agentsocket"
	"github.com/solidtrace/cli/dispatcherapi"
)

// SubagentHookCommand is the command of the wrapper's program that each hook
// of a subagent runs.
const SubagentHookCommand = "subagent-hook"

const (
	// subagentHookTimeout is the timeout of the hooks in the harness's
	// settings, in seconds. The hook's own limit is below it.
	subagentHookTimeout = 5
	subagentHookWork    = 3 * time.Second
	// A PostToolUse input has the whole answer of the subagent.
	maxSubagentHookInput = 64 << 20
	maxSubagentBody      = 64 << 10
	subagentQueueSize    = 1000
	maxSubagentRetryWait = 30 * time.Second
)

func addSubagentHooks(hooks map[string]any, program string) {
	// Exit code 2 of a PreToolUse hook refuses the spawn, and a Go program
	// that panics exits with 2: || : takes the exit code away.
	record := []any{map[string]any{"type": "command", "timeout": subagentHookTimeout,
		"command": shellQuote(program) + " " + SubagentHookCommand + " >/dev/null 2>&1 || :"}}
	for _, event := range []string{"PreToolUse", "PostToolUse", "PostToolUseFailure"} {
		hooks[event] = []any{map[string]any{"matcher": "Agent", "hooks": record}}
	}
	for _, event := range []string{"SubagentStart", "SubagentStop"} {
		hooks[event] = []any{map[string]any{"hooks": record}}
	}
}

// SubagentHook gives the wrapper the facts of one hook of a subagent. It
// writes nothing and fails for no input, and it returns after at most
// subagentHookWork: the agent sees and waits for what a hook does.
func SubagentHook(stdin io.Reader, getenv func(string) string) {
	at := time.Now().UTC()
	ctx, cancel := context.WithTimeout(context.Background(), subagentHookWork)
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		input, err := io.ReadAll(io.LimitReader(stdin, maxSubagentHookInput))
		if err != nil {
			return
		}
		if event, ok := subagentEvent(input); ok {
			event.At = at
			_ = agentsocket.Subagent(ctx, getenv(agentsocket.Env), event)
		}
	}()
	select {
	case <-done:
	case <-ctx.Done():
	}
}

// subagentEvent takes from a hook's input only what the record keeps: no
// prompt and no answer of the subagent.
func subagentEvent(input []byte) (dispatcherapi.SubagentEvent, bool) {
	var in struct {
		Event     string `json:"hook_event_name"`
		ToolUseID string `json:"tool_use_id"`
		AgentID   string `json:"agent_id"`
		AgentType string `json:"agent_type"`
		Model     string `json:"model"`
		ToolInput struct {
			Description  string `json:"description"`
			SubagentType string `json:"subagent_type"`
			Model        string `json:"model"`
		} `json:"tool_input"`
		ToolResponse struct {
			Status        string `json:"status"`
			AgentID       string `json:"agentId"`
			ResolvedModel string `json:"resolvedModel"`
		} `json:"tool_response"`
	}
	var event dispatcherapi.SubagentEvent
	if json.Unmarshal(input, &in) != nil {
		return event, false
	}
	switch in.Event {
	case "PreToolUse":
		event = dispatcherapi.SubagentEvent{Kind: dispatcherapi.SubagentStart, ToolUseID: in.ToolUseID,
			Description: in.ToolInput.Description, AgentType: in.ToolInput.SubagentType, AskedModel: in.ToolInput.Model}
	case "PostToolUse":
		// For a background subagent, this hook comes at its launch.
		kind := dispatcherapi.SubagentLink
		if in.ToolResponse.Status == "completed" {
			kind = dispatcherapi.SubagentStop
		}
		event = dispatcherapi.SubagentEvent{Kind: kind, ToolUseID: in.ToolUseID, AgentID: in.ToolResponse.AgentID,
			Model: in.ToolResponse.ResolvedModel}
	case "PostToolUseFailure":
		event = dispatcherapi.SubagentEvent{Kind: dispatcherapi.SubagentStop, ToolUseID: in.ToolUseID}
	case "SubagentStart":
		event = dispatcherapi.SubagentEvent{Kind: dispatcherapi.SubagentStart, AgentID: in.AgentID,
			AgentType: in.AgentType}
	case "SubagentStop":
		event = dispatcherapi.SubagentEvent{Kind: dispatcherapi.SubagentStop, AgentID: in.AgentID, Model: in.Model}
	}
	return event, event.ToolUseID != "" || event.AgentID != ""
}

// startSubagentQueue gives the socket's handler of the events of subagents,
// which answers at once, and starts the one goroutine that sends them to the
// Dispatcher. The caller calls stop at the end of the Execution. It waits for
// nothing: the events that are not sent are lost.
func (e *execution) startSubagentQueue() (handler http.HandlerFunc, stop context.CancelFunc) {
	ctx, stop := context.WithCancel(e.marked)
	events := make(chan dispatcherapi.SubagentEvent, subagentQueueSize)
	go e.sendSubagentEvents(ctx, events)
	return func(w http.ResponseWriter, r *http.Request) {
		var event dispatcherapi.SubagentEvent
		if err := json.NewDecoder(io.LimitReader(r.Body, maxSubagentBody)).Decode(&event); err != nil {
			writeProblem(w, http.StatusBadRequest, "the body must be a JSON object with kind and an id")
			return
		}
		select {
		case events <- event:
		default:
		}
		w.WriteHeader(http.StatusAccepted)
	}, stop
}

func (e *execution) sendSubagentEvents(ctx context.Context, events <-chan dispatcherapi.SubagentEvent) {
	for {
		var event dispatcherapi.SubagentEvent
		select {
		case <-ctx.Done():
			return
		case event = <-events:
		}
		for wait := time.Second; ; wait = min(2*wait, maxSubagentRetryWait) {
			a, err := e.client.call(ctx, "subagents", event)
			if err == nil && a.status == http.StatusNotFound {
				fmt.Fprintln(e.log, "wrapper: the Dispatcher does not record subagents, so the wrapper stops sending them")
				return
			}
			if err == nil && a.status/100 != 5 {
				if refused := a.err("subagents"); refused != nil {
					fmt.Fprintln(e.log, "wrapper: an event of a subagent is not recorded:", refused)
				}
				break
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(wait):
			}
		}
	}
}

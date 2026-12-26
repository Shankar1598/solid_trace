package wrapper_test

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
)

// hookStep plays the hooks of one event with this input.
func hookStep(event string, input map[string]any) string {
	b, _ := json.Marshal(map[string]any{"fake": "hook", "event": event, "input": input})
	return string(b)
}

type runSubagent struct {
	ExecutionID string     `json:"execution_id"`
	Description string     `json:"description"`
	AgentType   string     `json:"agent_type"`
	Model       string     `json:"model"`
	Ticket      string     `json:"ticket"`
	Role        string     `json:"role"`
	EndedAt     *time.Time `json:"ended_at"`
	Working     bool       `json:"working"`
}

func TestTheHooksOfASubagentMakeItsRecordInTheRun(t *testing.T) {
	const marker = "MARKER-of-a-prompt-or-an-answer"
	env, ana := newEnv(t)
	untilStopped, stop := gate(t)
	untilRead, end := gate(t)
	input := map[string]any{"description": "T2 verifier: check the cart", "prompt": marker,
		"subagent_type": "general-purpose", "model": "opus", "run_in_background": true}
	env.Runner.Agent(takeTask, initLine(t), shell("solidtrace ticket T2 add"),
		hookStep("PreToolUse", map[string]any{"tool_name": "Agent", "tool_use_id": "toolu_1", "tool_input": input}),
		hookStep("SubagentStart", map[string]any{"agent_id": "a1", "agent_type": "general-purpose"}),
		hookStep("PostToolUse", map[string]any{"tool_name": "Agent", "tool_use_id": "toolu_1", "tool_input": input,
			"tool_response": map[string]any{"status": "async_launched", "agentId": "a1", "prompt": marker,
				"resolvedModel": "claude-opus-5-5"}}),
		untilStopped,
		hookStep("SubagentStop", map[string]any{"agent_id": "a1", "model": "claude-opus-5-5",
			"last_assistant_message": marker}),
		untilRead,
		shell("solidtrace ticket T2 drop"), reportStep("--outcome", "done", "--summary", "Fixed"), reply, result, waitForEnd)
	id := start(t, env, ana, "Fix the cart")

	want := runSubagent{Description: "T2 verifier: check the cart", AgentType: "general-purpose",
		Model: "claude-opus-5-5", Ticket: "T2", Role: "verifier"}
	wait := func(when string, working bool) {
		t.Helper()
		var body string
		for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
			a := ana.API("GET", "/api/v1/runs/"+id, nil)
			if a.Status != http.StatusOK {
				t.Fatalf("get the Run: %d %s", a.Status, a.Body)
			}
			body = string(a.Body)
			var run struct {
				Subagents []runSubagent `json:"subagents"`
			}
			a.JSON(t, &run)
			if len(run.Subagents) != 1 || run.Subagents[0].Working != working {
				continue
			}
			got := run.Subagents[0]
			ended := got.EndedAt != nil
			got.ExecutionID, got.EndedAt, got.Working = "", nil, false
			if reflect.DeepEqual(got, want) && ended != working {
				if strings.Contains(body, marker) {
					t.Errorf("the Run has the prompt or the answer of the subagent: %s", body)
				}
				return
			}
		}
		t.Fatalf("%s, the Run is %s\nwant the subagent %+v with working %v\nDispatcher log:\n%s", when, body, want,
			working, env.Logs())
	}
	wait("after the launch", true)
	stop()
	wait("after the stop", false)
	end()
	waitFor(t, env, ana, id, dispatcherapi.StateDone)
}

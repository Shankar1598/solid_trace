package wrapper_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
	"github.com/solidtrace/factory/internal/factorytest"
)

// A Run's agent can give work to subagents in the background, and end its
// turn while it waits for them. When a subagent ends, Claude Code starts a
// turn by itself with the notification, as a probe of Claude Code 2.1.332
// showed: task_notification, background_tasks_changed, then an init event
// for no message of the wrapper, and a result whose origin is the
// notification.

// subagent is a background subagent in a background_tasks_changed event.
func subagent(id string) map[string]any {
	return map[string]any{"task_id": id, "task_type": "local_agent", "description": "a subagent"}
}

// backgroundCommand is a background command in a background_tasks_changed
// event: of the agent itself with no parent, else of the subagent parent.
func backgroundCommand(id, parent string) map[string]any {
	task := map[string]any{"task_id": id, "task_type": "local_bash", "description": "a long command"}
	if parent != "" {
		task["parent_task_id"] = parent
	}
	return task
}

// background is the harness's background_tasks_changed event with tasks.
func background(tasks ...map[string]any) string {
	if tasks == nil {
		tasks = []map[string]any{}
	}
	b, _ := json.Marshal(map[string]any{"type": "system", "subtype": "background_tasks_changed", "tasks": tasks,
		"session_id": "", "uuid": ""})
	return string(b)
}

// taskNotification is the harness's event when the background task id
// ended.
func taskNotification(id string) string {
	b, _ := json.Marshal(map[string]any{"type": "system", "subtype": "task_notification", "task_id": id,
		"status": "completed", "summary": "The subagent finished", "session_id": "", "uuid": ""})
	return string(b)
}

// notificationResult is the result of a turn that Claude Code started by
// itself with a notification.
const notificationResult = `{"type":"result","subtype":"success","is_error":false,"num_turns":1,"result":"Done.",` +
	`"stop_reason":"end_turn","session_id":"","uuid":"","total_cost_usd":0,"user_message_uuid":null,` +
	`"origin":{"kind":"task-notification","producer":"session-task"}}`

// stateOf is what a test reads of the run state file.
type stateOf struct {
	Turn            int `json:"turn"`
	BackgroundTasks int `json:"background_tasks"`
	AgentWork       int `json:"agent_work"`
}

// runState gives a step that tells the test where the run state file is,
// and a function that waits until the file has a state that ok accepts.
func runState(t *testing.T) (step string, await func(what string, ok func(stateOf) bool)) {
	kept := filepath.Join(t.TempDir(), "state-path")
	return shell(`printf '%s' "$SOLIDTRACE_RUN_STATE" > ` + kept), func(what string, ok func(stateOf) bool) {
		t.Helper()
		deadline := time.Now().Add(30 * time.Second)
		for {
			if path, _ := os.ReadFile(kept); len(path) > 0 {
				var s stateOf
				if b, err := os.ReadFile(string(path)); err == nil && json.Unmarshal(b, &s) == nil && ok(s) {
					return
				}
			}
			if time.Now().After(deadline) {
				t.Fatalf("the run state did not show %s in 30 s", what)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
}

// turnEnded is true when the wrapper took the first turn's result.
func turnEnded(s stateOf) bool { return s.Turn >= 1 }

// noRefusals fails the test when the Stop hook refused a stop.
func noRefusals(t *testing.T, env *factorytest.Env) {
	t.Helper()
	if got := kindsOf(t, feedback(t, env)); len(got) != 0 {
		t.Errorf("refusals %q, want none: a stop with no report while agent work runs is a wait", got)
	}
}

func TestAStopWithNoReportWhileASubagentRunsIsAWaitAndTheNotificationTurnReports(t *testing.T) {
	env, ana := newEnv(t)
	statePath, awaitState := runState(t)
	subagentEnds, endSubagent := gate(t)
	turnGoesOn, goOn := gate(t)
	env.Runner.Agent(takeTask, initLine(t), statePath, background(subagent("a1")), reply, stopStep(), result,
		subagentEnds, taskNotification("a1"), background(),
		initLine(t), background(backgroundCommand("b1", "")), turnGoesOn, background(),
		reportStep("--outcome", "done", "--summary", "Fixed"), reply, stopStep(), notificationResult, waitForEnd)

	id := start(t, env, ana, "Fix the cart")
	// The subagent ends after the wrapper took the turn's result.
	awaitState("the first result", turnEnded)
	endSubagent()
	// The notification turn is long: it goes on after the wait for it.
	awaitState("the notification turn", func(s stateOf) bool { return s.Turn >= 1 && s.BackgroundTasks == 1 && s.AgentWork == 0 })
	env.Clock.Advance(time.Minute)
	goOn()
	run := waitFor(t, env, ana, id, dispatcherapi.StateDone)

	noRefusals(t, env)
	if e := onlyExecution(t, run); e.EndReason != dispatcherapi.EndReported {
		t.Errorf("end reason %q, want %q", e.EndReason, dispatcherapi.EndReported)
	}
}

func TestWhenTheAgentWorkEndsAndNoTurnStartsTheExecutionEndsWithNoReport(t *testing.T) {
	env, ana := newEnv(t)
	statePath, awaitState := runState(t)
	subagentEnds, endSubagent := gate(t)
	env.Runner.Agent(takeTask, initLine(t), statePath, background(subagent("a1")), reply, stopStep(), result,
		subagentEnds, taskNotification("a1"), background(), waitForEnd)

	id := start(t, env, ana, "Fix the cart")
	awaitState("the first result", turnEnded)
	endSubagent()
	awaitState("the end of the agent work", func(s stateOf) bool { return s.Turn >= 1 && s.AgentWork == 0 })
	// The clock has not moved: the wait for the notification turn goes on.
	if run := getRun(t, ana, id); run.State != dispatcherapi.StateRunning {
		t.Fatalf("the Run is %s (%s) when the agent work ended; want it to wait for the notification turn", run.State,
			run.Reason)
	}
	env.Clock.Advance(time.Minute)
	run := waitFor(t, env, ana, id, dispatcherapi.StateFailed)

	noRefusals(t, env)
	if e := onlyExecution(t, run); e.EndReason != dispatcherapi.EndNoReport {
		t.Errorf("end reason %q, want %q", e.EndReason, dispatcherapi.EndNoReport)
	}
}

// A subagent that resumes (its background command ended) leaves the list
// of background tasks with no task for some milliseconds. That is not the
// end of the agent work.
func TestASubagentThatResumesAtOnceDoesNotEndTheExecution(t *testing.T) {
	env, ana := newEnv(t)
	statePath, awaitState := runState(t)
	resumes, resume := gate(t)
	subagentEnds, endSubagent := gate(t)
	env.Runner.Agent(takeTask, initLine(t), statePath, background(subagent("a1"), backgroundCommand("b1", "a1")), reply,
		stopStep(), result,
		resumes, taskNotification("b1"), background(), background(subagent("a1"), backgroundCommand("b2", "")),
		subagentEnds, taskNotification("a1"), background(),
		initLine(t), reportStep("--outcome", "done", "--summary", "Fixed"), reply, stopStep(), notificationResult,
		waitForEnd)

	id := start(t, env, ana, "Fix the cart")
	awaitState("the first result", turnEnded)
	resume()
	awaitState("the resumed subagent", func(s stateOf) bool { return s.Turn >= 1 && s.BackgroundTasks == 2 })
	env.Clock.Advance(time.Minute)
	endSubagent()
	run := waitFor(t, env, ana, id, dispatcherapi.StateDone)

	noRefusals(t, env)
	if e := onlyExecution(t, run); e.EndReason != dispatcherapi.EndReported {
		t.Errorf("end reason %q, want %q", e.EndReason, dispatcherapi.EndReported)
	}
}

// A background command that a subagent started is agent work too: a
// notification turn that ends with no report while it runs is a wait.
func TestANotificationTurnWithNoReportWaitsForTheCommandOfASubagent(t *testing.T) {
	env, ana := newEnv(t)
	statePath, awaitState := runState(t)
	subagentEnds, endSubagent := gate(t)
	commandEnds, endCommand := gate(t)
	env.Runner.Agent(takeTask, initLine(t), statePath, background(subagent("a1"), backgroundCommand("b1", "a1")), reply,
		stopStep(), result,
		subagentEnds, taskNotification("a1"), background(backgroundCommand("b1", "a1")),
		initLine(t), reply, stopStep(), notificationResult,
		commandEnds, taskNotification("b1"), background(),
		initLine(t), reportStep("--outcome", "done", "--summary", "Fixed"), reply, stopStep(), notificationResult,
		waitForEnd)

	id := start(t, env, ana, "Fix the cart")
	awaitState("the first result", turnEnded)
	endSubagent()
	awaitState("the second result", func(s stateOf) bool { return s.Turn >= 2 })
	endCommand()
	waitFor(t, env, ana, id, dispatcherapi.StateDone)

	noRefusals(t, env)
}

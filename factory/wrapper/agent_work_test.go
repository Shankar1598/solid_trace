package wrapper_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
	"github.com/solidtrace/factory/internal/factorytest"
	"github.com/solidtrace/factory/internal/fakeharness"
)

var recordedSubagent = sync.OnceValue(func() []map[string]any {
	stream, err := fakeharness.Stream("background-subagent")
	if err != nil {
		panic(err)
	}
	var events []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(string(stream)), "\n") {
		var ev map[string]any
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			panic(err)
		}
		if ev["fake"] == nil {
			events = append(events, ev)
		}
	}
	return events
})

func recordedEvent(what string, match func(map[string]any) bool) map[string]any {
	return recordedCopy(what, false, match)
}

func recordedTask(what string, match func(map[string]any) bool) map[string]any {
	return recordedCopy(what, true, match)
}

func recordedCopy(what string, task bool, match func(map[string]any) bool) map[string]any {
	for _, ev := range recordedSubagent() {
		candidates := []any{ev}
		if task {
			candidates = nil
			if ev["subtype"] == "background_tasks_changed" {
				candidates, _ = ev["tasks"].([]any)
			}
		}
		for _, c := range candidates {
			if c, _ := c.(map[string]any); match(c) {
				b, _ := json.Marshal(c)
				var out map[string]any
				json.Unmarshal(b, &out)
				return out
			}
		}
	}
	panic("the recorded stream background-subagent has no " + what)
}

func subagent(id string) map[string]any {
	task := recordedTask("subagent", func(x map[string]any) bool { return x["task_type"] == "local_agent" })
	task["task_id"] = id
	return task
}

func backgroundCommand(id, parent string) map[string]any {
	task := recordedTask("command of a subagent", func(x map[string]any) bool { return x["parent_task_id"] != nil })
	task["task_id"] = id
	if parent == "" {
		delete(task, "parent_task_id")
	} else {
		task["parent_task_id"] = parent
	}
	return task
}

func background(tasks ...map[string]any) string {
	ev := recordedEvent("background_tasks_changed event", func(x map[string]any) bool {
		return x["subtype"] == "background_tasks_changed"
	})
	ev["tasks"] = append([]map[string]any{}, tasks...)
	b, _ := json.Marshal(ev)
	return string(b)
}

func taskNotification(id string) string {
	ev := recordedEvent("task_notification event", func(x map[string]any) bool { return x["subtype"] == "task_notification" })
	ev["task_id"] = id
	b, _ := json.Marshal(ev)
	return string(b)
}

func notificationResult() string {
	ev := recordedEvent("result of a notification turn", func(x map[string]any) bool {
		origin, _ := x["origin"].(map[string]any)
		return x["type"] == "result" && origin["kind"] == "task-notification"
	})
	b, _ := json.Marshal(ev)
	return string(b)
}

func agentWorkIs(n int) string {
	return shell(fmt.Sprintf(`until grep -Eq '"agent_work":%d[,}]' "$SOLIDTRACE_RUN_STATE"; do sleep 0.01; done`, n))
}

func backgroundTasksAre(n int) string {
	return shell(fmt.Sprintf(`until grep -Eq '"background_tasks":%d,' "$SOLIDTRACE_RUN_STATE"; do sleep 0.01; done`, n))
}

type stateOf struct {
	Turn            int `json:"turn"`
	BackgroundTasks int `json:"background_tasks"`
	AgentWork       int `json:"agent_work"`
}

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

func turnEnded(s stateOf) bool { return s.Turn >= 1 }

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
	env.Runner.Agent(takeTask, initLine(t), statePath, background(subagent("a1")), agentWorkIs(1), reply, stopStep(), result,
		subagentEnds, taskNotification("a1"), background(),
		initLine(t), background(backgroundCommand("b1", "")), turnGoesOn, background(),
		reportStep("--outcome", "done", "--summary", "Fixed"), reply, stopStep(), notificationResult(), waitForEnd)

	id := start(t, env, ana, "Fix the cart")
	awaitState("the first result", turnEnded)
	endSubagent()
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
	env.Runner.Agent(takeTask, initLine(t), statePath, background(subagent("a1")), agentWorkIs(1), reply, stopStep(), result,
		subagentEnds, taskNotification("a1"), background(), waitForEnd)

	id := start(t, env, ana, "Fix the cart")
	awaitState("the first result", turnEnded)
	endSubagent()
	awaitState("the end of the agent work", func(s stateOf) bool { return s.Turn >= 1 && s.AgentWork == 0 })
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

func TestASubagentThatResumesAtOnceDoesNotEndTheExecution(t *testing.T) {
	env, ana := newEnv(t)
	statePath, awaitState := runState(t)
	resumes, resume := gate(t)
	subagentEnds, endSubagent := gate(t)
	env.Runner.Agent(takeTask, initLine(t), statePath, background(subagent("a1"), backgroundCommand("b1", "a1")),
		agentWorkIs(1), reply, stopStep(), result,
		resumes, taskNotification("b1"), background(), background(subagent("a1")),
		subagentEnds, taskNotification("a1"), background(),
		initLine(t), reportStep("--outcome", "done", "--summary", "Fixed"), reply, stopStep(), notificationResult(),
		waitForEnd)

	id := start(t, env, ana, "Fix the cart")
	awaitState("the first result", turnEnded)
	resume()
	awaitState("the resumed subagent", func(s stateOf) bool { return s.BackgroundTasks == 1 && s.AgentWork == 1 })
	env.Clock.Advance(time.Minute)
	endSubagent()
	run := waitFor(t, env, ana, id, dispatcherapi.StateDone)

	noRefusals(t, env)
	if e := onlyExecution(t, run); e.EndReason != dispatcherapi.EndReported {
		t.Errorf("end reason %q, want %q", e.EndReason, dispatcherapi.EndReported)
	}
}

func TestACommandThatASubagentLeftRunningIsABackgroundTaskAndNoWait(t *testing.T) {
	env, ana := newEnv(t)
	statePath, awaitState := runState(t)
	subagentEnds, endSubagent := gate(t)
	env.Runner.Agent(takeTask, initLine(t), statePath, background(subagent("a1"), backgroundCommand("b1", "a1")),
		backgroundTasksAre(2), reply, stopStep(), result,
		subagentEnds, taskNotification("a1"), background(backgroundCommand("b1", "a1")),
		initLine(t), backgroundTasksAre(1), reply, stopStep([]string{reply}), notificationResult(), waitForEnd)

	id := start(t, env, ana, "Fix the cart")
	awaitState("the first result", turnEnded)
	endSubagent()
	run := waitFor(t, env, ana, id, dispatcherapi.StateFailed)

	if got := kindsOf(t, feedback(t, env)); strings.Join(got, ", ") != "background tasks, no report, no report" {
		t.Errorf("refusals %q, want the background refusal, then the two \"no report\" refusals", got)
	}
	if e := onlyExecution(t, run); e.EndReason != dispatcherapi.EndNoReport {
		t.Errorf("end reason %q, want %q", e.EndReason, dispatcherapi.EndNoReport)
	}
}

func TestAWaitDoesNotUseTheNoReportRefusals(t *testing.T) {
	env, ana := newEnv(t)
	statePath, awaitState := runState(t)
	firstEnds, endFirst := gate(t)
	secondEnds, endSecond := gate(t)
	env.Runner.Agent(takeTask, initLine(t), statePath, background(subagent("a1"), subagent("a2")), agentWorkIs(2), reply,
		stopStep(), result,
		firstEnds, taskNotification("a1"), background(subagent("a2")),
		initLine(t), agentWorkIs(1), reply, stopStep(), notificationResult(),
		secondEnds, taskNotification("a2"), background(),
		initLine(t), agentWorkIs(0), reply, stopStep([]string{reportStep("--outcome", "done", "--summary", "Fixed"), reply}),
		notificationResult(), waitForEnd)

	id := start(t, env, ana, "Fix the cart")
	awaitState("the first result", turnEnded)
	endFirst()
	awaitState("the second result", func(s stateOf) bool { return s.Turn >= 2 })
	endSecond()
	run := waitFor(t, env, ana, id, dispatcherapi.StateDone)

	texts := feedback(t, env)
	if got := kindsOf(t, texts); len(got) != 1 || got[0] != "no report" || !strings.Contains(texts[0], "refusal 1 of 2") {
		t.Errorf("refusals %q, want the first \"no report\" refusal only", texts)
	}
	if e := onlyExecution(t, run); e.EndReason != dispatcherapi.EndReported {
		t.Errorf("end reason %q, want %q", e.EndReason, dispatcherapi.EndReported)
	}
}

func TestTheEndOfASecondSubagentInANotificationTurnDoesNotEndTheExecution(t *testing.T) {
	env, ana := newEnv(t)
	statePath, awaitState := runState(t)
	firstEnds, endFirst := gate(t)
	turnGoesOn, goOn := gate(t)
	env.Runner.Agent(takeTask, initLine(t), statePath, background(subagent("a1"), subagent("a2")), agentWorkIs(2), reply,
		stopStep(), result,
		firstEnds, taskNotification("a1"), background(subagent("a2")),
		initLine(t), taskNotification("a2"), background(), turnGoesOn,
		reportStep("--outcome", "done", "--summary", "Fixed"), reply, stopStep(), notificationResult(), waitForEnd)

	id := start(t, env, ana, "Fix the cart")
	awaitState("the first result", turnEnded)
	endFirst()
	awaitState("the end of the second subagent", func(s stateOf) bool { return s.Turn >= 1 && s.AgentWork == 0 })
	env.Clock.Advance(time.Minute)
	goOn()
	run := waitFor(t, env, ana, id, dispatcherapi.StateDone)

	noRefusals(t, env)
	if e := onlyExecution(t, run); e.EndReason != dispatcherapi.EndReported {
		t.Errorf("end reason %q, want %q", e.EndReason, dispatcherapi.EndReported)
	}
}

func TestASubagentThatEndsDuringATurnHoldsTheResultOfThatTurn(t *testing.T) {
	env, ana := newEnv(t)
	env.Runner.Agent(takeTask, initLine(t), background(subagent("a1")), reply, taskNotification("a1"), background(),
		result,
		initLine(t), reportStep("--outcome", "done", "--summary", "Fixed"), reply, notificationResult(), waitForEnd)

	id := start(t, env, ana, "Fix the cart")
	run := waitFor(t, env, ana, id, dispatcherapi.StateDone)

	if e := onlyExecution(t, run); e.EndReason != dispatcherapi.EndReported {
		t.Errorf("end reason %q, want %q", e.EndReason, dispatcherapi.EndReported)
	}
}

func TestTheRecordedBackgroundSubagentReportsInItsNotificationTurn(t *testing.T) {
	env, ana := newEnv(t)
	stream, err := fakeharness.Stream("background-subagent")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(stream)), "\n")
	var inits []int
	turnEnd := -1
	for i, line := range lines {
		var ev map[string]any
		if json.Unmarshal([]byte(line), &ev) != nil {
			continue
		}
		if ev["type"] == "system" && ev["subtype"] == "init" {
			inits = append(inits, i)
		}
		if len(inits) == 2 && ev["type"] == "result" && turnEnd < 0 {
			turnEnd = i
		}
	}
	if turnEnd < 0 {
		t.Fatal("the recorded stream has no notification turn")
	}
	script := append(append([]string{}, lines[:inits[1]+1]...), reportStep("--outcome", "done", "--summary", "Fixed"))
	script = append(append(script, lines[inits[1]+1:turnEnd+1]...), waitForEnd)
	env.Runner.Agent(script...)

	id := start(t, env, ana, "Fix the cart")
	run := waitFor(t, env, ana, id, dispatcherapi.StateDone)

	if e := onlyExecution(t, run); e.EndReason != dispatcherapi.EndReported {
		t.Errorf("end reason %q, want %q", e.EndReason, dispatcherapi.EndReported)
	}
}

func TestAWaitForASubagentThatWorksOnAMessageAfterAReportHoldsTheEnd(t *testing.T) {
	env, ana := newEnv(t)
	statePath, awaitState := runState(t)
	here, reached := marker(t)
	written, goOn := gate(t)
	subagentEnds, endSubagent := gate(t)
	env.Runner.Agent(takeTask, initLine(t), statePath, reportStep("--outcome", "done", "--summary", "Fixed the cart"),
		here, written, reply, result,
		takeTask, initLine(t), background(subagent("a1")), agentWorkIs(1), reply, stopStep([]string{reply}), result,
		subagentEnds, taskNotification("a1"), background(),
		initLine(t), reportStep("--outcome", "done", "--summary", "Fixed the tax"), reply, stopStep(), notificationResult(),
		waitForEnd)

	id := start(t, env, ana, "Fix the cart")
	reached()
	message := send(t, env, ana, id, "Also fix the tax")
	waitForMessageEvent(t, env, id, message, "message_written")
	goOn()
	awaitState("the result of the message's turn", func(s stateOf) bool { return s.Turn >= 2 })
	if run := getRun(t, ana, id); run.State != dispatcherapi.StateRunning {
		t.Fatalf("the Run is %s (%s) while the subagent works on the message; want it to wait", run.State, run.Reason)
	}
	endSubagent()
	run := waitFor(t, env, ana, id, dispatcherapi.StateDone)

	noRefusals(t, env)
	if run.Summary != "Fixed the tax" {
		t.Errorf("summary %q, want the report after the message", run.Summary)
	}
	if e := onlyExecution(t, run); e.EndReason != dispatcherapi.EndReported {
		t.Errorf("end reason %q, want %q", e.EndReason, dispatcherapi.EndReported)
	}
}

package dispatcher

import (
	"fmt"
	"net/http"
	"testing"
)

// nextSubagentExecution loses the machine of e-r-1 and starts e-next.
func nextSubagentExecution(t *testing.T, w *stagesWorld) {
	t.Helper()
	// With no loop, no dispatch of the Dispatcher takes the queued Run before
	// the test adds the next Execution.
	w.d.stop()
	w.d.loops.Wait()
	if lost, err := w.d.store.loseMachine("e-r-1", subagentAt(60)); !lost || err != nil {
		t.Fatalf("lose the machine: %v %v", lost, err)
	}
	startStagesExecution(t, w.d.store, "r-1", "e-next", subagentAt(90))
}

// wantOneWorkingSubagentOfTheNextExecution checks the read of r-1.
func wantOneWorkingSubagentOfTheNextExecution(t *testing.T, w *stagesWorld, when string) {
	t.Helper()
	got := w.subagentsOf(t, "r-1")
	if len(got) != 1 || got[0].ExecutionID != "e-next" || !got[0].Working || got[0].EndedAt != nil {
		t.Errorf("%s, the subagents are %v, want one that works in the Execution e-next", when, got)
	}
}

func TestASubagentThatStoppedAndThatTheNextExecutionResumesWorksWithAClockOneHourBehind(t *testing.T) {
	const hour = 3600
	w := newStagesWorld(t, "r-1")
	w.sendSubagent(t, "e-r-1", spawned("toolu_1", "Find it", 0), subagentStarted("a1", 1),
		subagentLaunched("toolu_1", "a1", 2), subagentStopped("a1", 3))
	nextSubagentExecution(t, w)

	w.sendSubagent(t, "e-next", subagentStarted("a1", 100-hour))

	wantOneWorkingSubagentOfTheNextExecution(t, w, "after the resume")
}

func TestASubagentEventOfAnExecutionThatIsNotRunningIsRefusedAndChangesNothing(t *testing.T) {
	w := newStagesWorld(t, "r-1")
	w.sendSubagent(t, "e-r-1", spawned("toolu_1", "Find it", 0), subagentStarted("a1", 1),
		subagentLaunched("toolu_1", "a1", 2))
	nextSubagentExecution(t, w)
	w.sendSubagent(t, "e-next", subagentStarted("a1", 100))

	rec := w.post(t, "e-r-1", "subagents", subagentStopped("a1", 50))

	if rec.Code != http.StatusConflict {
		t.Errorf("the late event: %d %s, want 409", rec.Code, rec.Body)
	}
	wantOneWorkingSubagentOfTheNextExecution(t, w, "after the late event")
}

func TestARunKeepsExactly1000SubagentsWhenItHasMore(t *testing.T) {
	w := newStagesWorld(t, "r-1")

	for n := range maxSubagentRecords + 1 {
		w.sendSubagent(t, "e-r-1", spawned(fmt.Sprintf("toolu_%d", n), "Find it", n))
	}

	if got := len(w.subagentsOf(t, "r-1")); got != maxSubagentRecords {
		t.Errorf("the Run has %d subagents, want %d", got, maxSubagentRecords)
	}
}

func TestTheRowOfAForegroundSubagentTakesTheTypeAndTheModelOfItsSecondRow(t *testing.T) {
	w := newStagesWorld(t, "r-1")
	spawn := spawned("toolu_1", "Find it", 0)
	delete(spawn, "agent_type")
	delete(spawn, "asked_model")

	w.sendSubagent(t, "e-r-1", spawn, subagentStarted("a1", 1), subagentStopped("a1", 2))

	w.wantSubagents(t, "before the PostToolUse", "r-1", wantSubagent("r-1", "Find it", "", "", 0, 2))
}

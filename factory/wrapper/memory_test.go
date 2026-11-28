package wrapper_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/solidtrace/cli/dispatcherapi"
	"github.com/solidtrace/factory/internal/factorytest"
	"github.com/solidtrace/factory/internal/fakeharness"
)

// The Factory memory through the real Dispatcher and the real wrapper:
// what one Run saves, the next Run of the Project reads.

// dbMemory is the memory file that a Run's agent saves.
const dbMemory = "---\nname: db\ndescription: the tests need make dbz first\n---\nRun make dbz before the tests.\n"

// saveMemoryStep is a step in which the agent writes a memory file into
// the memory folder that the harness's settings name.
func saveMemoryStep(name, text string) string {
	return shell(`printf '%s' '` + text + `' > "$` + fakeharness.EnvMemoryDir + `/` + name + `"`)
}

// showMemoryStep is a step in which the agent shows its memory folder in
// the wrapper's log.
var showMemoryStep = shell(`cd "$` + fakeharness.EnvMemoryDir + `" && for f in *; do echo "== $f"; cat "$f"; done >&2`)

func TestWhatARunSavesTheNextRunOfTheProjectReads(t *testing.T) {
	env, ana := newEnv(t)
	env.Runner.Agent(takeTask, initLine(t), saveMemoryStep("db.md", dbMemory),
		reportStep("--outcome", "done", "--summary", "Saved"), reply, result, waitForEnd)
	first := start(t, env, ana, "Find how the tests run")
	a := onlyExecution(t, waitFor(t, env, ana, first, dispatcherapi.StateDone))

	env.Runner.Agent(takeTask, initLine(t), showMemoryStep, reportStep("--outcome", "done", "--summary", "Read"),
		reply, result, waitForEnd)
	second := start(t, env, ana, "Run the tests")
	b := onlyExecution(t, waitFor(t, env, ana, second, dispatcherapi.StateDone))

	out := env.Runner.Fake.Output(b.ID)
	if !strings.Contains(out, "== db.md\n"+dbMemory) {
		t.Errorf("the second Run's agent did not find db.md:\n%s", out)
	}
	if !strings.Contains(out, "== MEMORY.md\n- [db](db.md) — the tests need make dbz first\n") {
		t.Errorf("the second Run's agent did not find the MEMORY.md line of db.md:\n%s", out)
	}
	got := ana.API("GET", "/api/v1/projects/shop/memory/db.md", nil)
	var memory dispatcherapi.Memory
	if got.Status != 200 || json.Unmarshal([]byte(got.Body), &memory) != nil {
		t.Fatalf("the read of db.md: %d %s", got.Status, got.Body)
	}
	if len(memory.History) != 1 || memory.History[0].Version != 1 || memory.History[0].Writer.RunID != first ||
		memory.History[0].Writer.ExecutionID != a.ID {
		t.Errorf("the history of db.md is %+v, want version 1 by the first Run's Execution %s", memory.History, a.ID)
	}
	if ended := awaitEvent(t, env, first, "execution_ended"); ended["execution.memory"] != nil {
		t.Errorf("the first Run's end event has the memory problems %v", ended["execution.memory"])
	}
}

func TestAFileThatTheWrapperDoesNotSaveIsInTheEndEvent(t *testing.T) {
	env, ana := newEnv(t)
	env.Runner.Agent(takeTask, initLine(t), saveMemoryStep("notes.txt", "not markdown"),
		saveMemoryStep("ok.md", "ok"), reportStep("--outcome", "done", "--summary", "Saved"), reply, result, waitForEnd)
	id := start(t, env, ana, "Find how the tests run")
	waitFor(t, env, ana, id, dispatcherapi.StateDone)

	problems, _ := awaitEvent(t, env, id, "execution_ended")["execution.memory"].([]any)
	if len(problems) != 1 || problems[0] != "notes.txt: not saved: a memory file is a .md file" {
		t.Errorf("the end event's memory problems are %v", problems)
	}
	if got := memoryText(t, ana, "ok.md"); got != "ok" {
		t.Errorf("ok.md is %q, want it saved", got)
	}
}

// memoryText is the current text of the Project shop's memory file name
// ("" with none).
func memoryText(t *testing.T, p *factorytest.Person, name string) string {
	t.Helper()
	got := p.API("GET", "/api/v1/projects/shop/memory/"+name, nil)
	var memory dispatcherapi.Memory
	if got.Status != 200 || json.Unmarshal([]byte(got.Body), &memory) != nil || memory.Current == nil {
		return ""
	}
	return memory.History[0].Text
}

// Each end that is not the usual one saves the memory before its end
// call: after the end call, the Dispatcher refuses the memory calls of
// the Execution.
func TestAStopAndAPreemptionSaveTheMemoryBeforeTheEndCall(t *testing.T) {
	t.Run("stop", func(t *testing.T) {
		env, ana := newEnv(t)
		here, reached := marker(t)
		// The agent writes the file after the stop's interrupt: only the
		// last save sends it.
		env.Runner.Agent(takeTask, initLine(t), here, inToolCall, saveMemoryStep("db.md", dbMemory), interrupted, thenEOF)
		id := start(t, env, ana, "Fix the cart")
		reached()

		if got := ana.CLI("stop", "--dispatcher", env.URL(), id); got.Code != 0 {
			t.Fatalf("solidtrace stop: exit %d: %s", got.Code, got.Stderr)
		}
		waitFor(t, env, ana, id, dispatcherapi.StateStopped)

		if got := memoryText(t, ana, "db.md"); got != dbMemory {
			t.Errorf("after the stop, db.md is %q", got)
		}
	})
	t.Run("preemption", func(t *testing.T) {
		env, ana := newEnv(t)
		step, working := ready(t)
		env.Runner.Agent(takeTask, initLine(t), saveMemoryStep("db.md", dbMemory), step, reply, awaitInterrupt,
			interruptLine, errorResult, exitWhenStdinCloses)
		id := start(t, env, ana, "Fix the cart")
		working()

		env.Runner.HoldMachines()
		env.Runner.Preempt(getRun(t, ana, id).Executions[0].ID)
		waitForRestart(t, env, ana, id)

		if got := memoryText(t, ana, "db.md"); got != dbMemory {
			t.Errorf("after the preemption, db.md is %q", got)
		}
	})
}

// A take-over gets the memory folder in its settings, and the Project's
// current memory: what the headless Execution saved, and what a person
// added since. Its own changes are saved at its end.
func TestATakeOverRestoresTheCurrentMemoryAndSavesItsChanges(t *testing.T) {
	env, ana := newEnv(t)
	here, reached := marker(t)
	env.Runner.Agent(takeTask, initLine(t), saveMemoryStep("db.md", dbMemory), here, inToolCall, interrupted, thenEOF)
	id := start(t, env, ana, "Fix the cart")
	reached()
	if got := ana.API("POST", "/api/v1/projects/shop/memory", map[string]string{"name": "person.md",
		"text": "Ask Ben about the tax.\n"}); got.Status != 201 {
		t.Fatalf("a person's new memory file: %d %s", got.Status, got.Body)
	}

	takeOverCLI(t, env, ana, id)
	_, terminal := takeOverTerminal(t, env, ana, id)
	screen := typeLine(t, env, terminal, `!cd "$`+fakeharness.EnvMemoryDir+`" && cat db.md person.md && echo shown`, "shown")
	if !strings.Contains(screen, "Run make dbz before the tests.") || !strings.Contains(screen, "Ask Ben about the tax.") {
		t.Errorf("the take-over's memory folder does not have db.md and person.md:\n%s", screen)
	}
	typeLine(t, env, terminal, `!printf 'Ben says 7 percent.' > "$`+fakeharness.EnvMemoryDir+`/person.md" && `+
		`solidtrace report --outcome done --summary Asked && echo reported`, "reported")
	leave(t, env, terminal)
	waitFor(t, env, ana, id, dispatcherapi.StateDone)

	if got := memoryText(t, ana, "person.md"); got != "Ben says 7 percent." {
		t.Errorf("after the take-over, person.md is %q", got)
	}
}

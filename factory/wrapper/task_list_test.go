package wrapper_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
	"github.com/solidtrace/factory/internal/factorytest"
)

// setTaskList saves the Factory settings of the Project shop with the
// task list on or off, as an Admin. The save keeps the routes.
func setTaskList(t *testing.T, env *factorytest.Env, on bool) {
	t.Helper()
	a := env.Admin().API("PUT", "/api/v1/projects/shop/settings", dispatcherapi.SaveFactorySettings{
		Repository: "bitbucket.org/example/shop", Connection: factorytest.ForgeConnection, TaskList: &on})
	if a.Status != http.StatusOK {
		t.Fatalf("save the task list %v: %d %s", on, a.Status, a.Body)
	}
}

// startsWithNote is true when the transcript has a message whose content
// starts with the factory's note in the form of taskList.
func startsWithNote(transcript []byte, taskList bool) bool {
	note, _ := json.Marshal(dispatcherapi.CommandsNote(taskList))
	return bytes.Contains(transcript, append([]byte(`"content":`), note[:len(note)-1]...))
}

// wantNote fails the test unless the Run's first message starts with the
// note in the form of taskList, and has the instruction only with it.
func wantNote(t *testing.T, env *factorytest.Env, taskList bool) {
	t.Helper()
	transcript := uploadedTranscript(t, env)
	if !startsWithNote(transcript, taskList) ||
		bytes.Contains(transcript, []byte("Keep a task list")) != taskList {
		t.Errorf("the first message does not have the note with the task list %v:\n%.3000s", taskList, transcript)
	}
}

// runStarts are the ways to start a Run of the Project shop, other than an
// Issue or a Monitor. Each gives the Run's id.
var runStarts = map[string]func(t *testing.T, env *factorytest.Env, ana *factorytest.Person) string{
	"a person": func(t *testing.T, env *factorytest.Env, ana *factorytest.Person) string {
		return start(t, env, ana, "Fix the cart total")
	},
	"a sender": func(t *testing.T, env *factorytest.Env, _ *factorytest.Person) string {
		sender, path := env.Sender("Alerts")
		return deliver(t, env, path, sender.Secret, "d-1", "issue-1").RunID
	},
	"a tracker ticket": func(t *testing.T, env *factorytest.Env, ana *factorytest.Person) string {
		boardPath = env.TrackerConnection("board", trackerSecret)
		routes := []dispatcherapi.Route{{Connection: "board", Match: ""}}
		a := env.Admin().API("PUT", "/api/v1/projects/shop/settings", dispatcherapi.SaveFactorySettings{
			Repository: "bitbucket.org/example/shop", Connection: factorytest.ForgeConnection, Routes: &routes})
		if a.Status != http.StatusOK {
			t.Fatalf("save the route: %d %s", a.Status, a.Body)
		}
		return ticketRun(t, env, ana)
	},
	"a schedule": func(t *testing.T, env *factorytest.Env, ana *factorytest.Person) string {
		a := ana.API("POST", "/api/v1/schedules", dispatcherapi.SaveSchedule{Project: "shop", Name: "Daily",
			Cron: "0 10 * * *", TimeZone: "UTC", Prompt: "Update the dependencies"})
		if a.Status != http.StatusCreated {
			t.Fatalf("make the schedule: %d %s", a.Status, a.Body)
		}
		env.Clock.Advance(time.Hour)
		env.CheckSchedules()
		var list dispatcherapi.Runs
		ana.API("GET", "/api/v1/runs", nil).JSON(t, &list)
		if len(list.Runs) != 1 {
			t.Fatalf("the schedule started %d Runs, want 1", len(list.Runs))
		}
		return list.Runs[0].ID
	},
}

// Each way that starts a Run copies the Project's task list onto it: the
// first message of its Agent session tells the agent to keep a list of
// its Agent tasks only when the Project has it on. It is off by default.
func TestTheFirstMessageTellsTheAgentToKeepATaskListOnlyWhenTheProjectHasItOn(t *testing.T) {
	agent := func(env *factorytest.Env) {
		env.Runner.Agent(takeTask, initLine(t), reportStep("--outcome", "done", "--summary", "Fixed"), reply, result,
			waitForEnd)
	}
	for name, startRun := range runStarts {
		t.Run(name, func(t *testing.T) {
			env, ana := newEnv(t)
			setTaskList(t, env, true)
			agent(env)
			waitFor(t, env, ana, startRun(t, env, ana), dispatcherapi.StateDone)
			wantNote(t, env, true)
		})
	}
	t.Run("a person, with the task list off", func(t *testing.T) {
		env, ana := newEnv(t)
		agent(env)
		waitFor(t, env, ana, start(t, env, ana, "Fix the cart total"), dispatcherapi.StateDone)
		wantNote(t, env, false)
	})
}

// A take-over that starts the Agent session gives the agent the same first
// message as a headless Execution, with the instruction when the Project
// has the task list on. The started event's hash is of that text, so the
// Agent session page says that the factory said it.
func TestAnInteractiveStartGivesTheTaskListInstructionWhenTheProjectHasItOn(t *testing.T) {
	env, ana := newEnv(t)
	setTaskList(t, env, true)

	got := ana.CLI("start", "--dispatcher", env.URL(), "--project", "shop", "--interactive", "Fix the cart total")
	m := startedInATerminalLine.FindStringSubmatch(got.Stdout)
	if got.Code != 0 || m == nil {
		t.Fatalf("solidtrace start --interactive: exit %d\n%s%s", got.Code, got.Stdout, got.Stderr)
	}
	id := m[1]
	terminal, err := env.Runner.TakeOver.WaitForTerminal(1, 30*time.Second)
	if err == nil {
		_, err = env.Runner.TakeOver.WaitForScreen(terminal, "Done.", 30*time.Second)
	}
	if err != nil {
		t.Fatalf("the agent did not answer the prompt: %v", err)
	}
	leave(t, env, terminal)
	waitFor(t, env, ana, id, dispatcherapi.StateWaitingOnPerson)

	text := dispatcherapi.CommandsNote(true) + "Fix the cart total"
	transcript := env.SolidTrace.Stored(sessionOf(t, env, id), sessionOf(t, env, id)+".jsonl")
	content, _ := json.Marshal(text)
	if !bytes.Contains(transcript, append([]byte(`"content":`), content...)) {
		t.Errorf("the first message is not the note with the task list and the prompt:\n%.3000s", transcript)
	}
	checkFields(t, eventsOf(env, id, "execution_started")[0], map[string]any{
		"message.sha256": dispatcherapi.TextSHA256(text)})
}

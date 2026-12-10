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

func setTaskList(t *testing.T, env *factorytest.Env, on bool) {
	t.Helper()
	a := env.Admin().API("PUT", "/api/v1/projects/shop/settings", dispatcherapi.SaveFactorySettings{
		Repository: "bitbucket.org/example/shop", Connection: factorytest.ForgeConnection, TaskList: &on})
	if a.Status != http.StatusOK {
		t.Fatalf("save the task list %v: %d %s", on, a.Status, a.Body)
	}
}

func startsWithNote(transcript []byte, taskList bool) bool {
	note, _ := json.Marshal(dispatcherapi.CommandsNote(taskList))
	return bytes.Contains(transcript, append([]byte(`"content":`), note[:len(note)-1]...))
}

func wantNote(t *testing.T, env *factorytest.Env, taskList bool) {
	t.Helper()
	transcript := uploadedTranscript(t, env)
	if !startsWithNote(transcript, taskList) ||
		bytes.Contains(transcript, []byte("Keep a task list")) != taskList {
		t.Errorf("the first message does not have the note with the task list %v:\n%.3000s", taskList, transcript)
	}
}

func TestTheFirstMessageTellsTheAgentToKeepATaskListOnlyWhenTheProjectHasItOn(t *testing.T) {
	agent := func(env *factorytest.Env) {
		env.Runner.Agent(takeTask, initLine(t), reportStep("--outcome", "done", "--summary", "Fixed"), reply, result,
			waitForEnd)
	}
	starts := map[string]func(t *testing.T, env *factorytest.Env, ana *factorytest.Person) string{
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
	for name, startRun := range starts {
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

package wrapper_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"path/filepath"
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

func wantNote(t *testing.T, env *factorytest.Env, args string, taskList bool, prompt string) {
	t.Helper()
	if got := flagValue(readArgs(t, args), "--append-system-prompt"); got != dispatcherapi.CommandsNote(taskList) {
		t.Errorf("the harness got --append-system-prompt %q, want the note with the task list %v", got, taskList)
	}
	transcript := uploadedTranscript(t, env)
	if !bytes.Contains(transcript, []byte(`"content":`+quoteJSON(prompt))) || bytes.Contains(transcript, []byte("SolidTrace factory Run")) {
		t.Errorf("the first message is not the prompt %q as it is:\n%.3000s", prompt, transcript)
	}
}

func flagValue(args []string, flag string) string {
	for i, a := range args {
		if a == flag && i+1 < len(args) {
			return args[i+1]
		}
	}
	return ""
}

func quoteJSON(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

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

func TestTheSystemPromptTellsTheAgentToKeepATaskListOnlyWhenTheProjectHasItOn(t *testing.T) {
	agent := func(t *testing.T, env *factorytest.Env) string {
		args := filepath.Join(t.TempDir(), "args")
		env.Runner.Agent(takeTask, keepArgs(args), initLine(t),
			reportStep("--outcome", "done", "--summary", "Fixed"), reply, result, waitForEnd)
		return args
	}
	for name, startRun := range runStarts {
		t.Run(name, func(t *testing.T) {
			env, ana := newEnv(t)
			setTaskList(t, env, true)
			args := agent(t, env)
			id := startRun(t, env, ana)
			run := waitFor(t, env, ana, id, dispatcherapi.StateDone)
			wantNote(t, env, args, true, run.Prompt)
		})
	}
	t.Run("a person, with the task list off", func(t *testing.T) {
		env, ana := newEnv(t)
		args := agent(t, env)
		waitFor(t, env, ana, start(t, env, ana, "Fix the cart total"), dispatcherapi.StateDone)
		wantNote(t, env, args, false, "Fix the cart total")
	})
}

func TestAnInteractiveStartGivesTheTaskListInstructionAndTheModelAndTheEffortOfTheFactoryFile(t *testing.T) {
	env, ana := newEnv(t)
	setTaskList(t, env, true)
	env.Forge.Push("example/shop", "main", map[string]string{factoryFile(""): "model = \"opus\"\neffort = \"high\"\n"},
		"Name the model")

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
	init, _ := screenInit(t, env.Runner.TakeOver.Screen(terminal))["fake_flags"].(map[string]any)
	if got := init["append_system_prompt"]; got != dispatcherapi.CommandsNote(true) {
		t.Errorf("the take-over's harness got --append-system-prompt %q, want the note with the task list", got)
	}
	if init["model"] != "opus" || init["effort"] != "high" {
		t.Errorf("the take-over's harness got --model %q and --effort %q, want opus and high", init["model"], init["effort"])
	}
	leave(t, env, terminal)
	waitFor(t, env, ana, id, dispatcherapi.StateWaitingOnPerson)

	transcript := env.SolidTrace.Stored(sessionOf(t, env, id), sessionOf(t, env, id)+".jsonl")
	if !bytes.Contains(transcript, []byte(`"content":`+quoteJSON("Fix the cart total"))) {
		t.Errorf("the first message is not the prompt as it is:\n%.3000s", transcript)
	}
	checkFields(t, eventsOf(env, id, "execution_started")[0], map[string]any{
		"message.sha256": dispatcherapi.TextSHA256("Fix the cart total")})
}

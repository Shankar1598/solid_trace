package wrapper_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
	"github.com/solidtrace/factory/internal/factorytest"
)

func keepArgs(path string) string { return shell(`cat /proc/$PPID/cmdline >` + path) }

func readArgs(t *testing.T, path string) []string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("the agent kept no arguments of the harness: %v", err)
	}
	return strings.Split(strings.TrimSuffix(string(b), "\x00"), "\x00")
}

func harnessArgs(t *testing.T, env *factorytest.Env, ana *factorytest.Person, prompt string) ([]string, string) {
	t.Helper()
	args := filepath.Join(t.TempDir(), "args")
	env.Runner.Agent(takeTask, keepArgs(args),
		reportStep("--outcome", "done", "--summary", "Done"), reply, result, waitForEnd)
	id := start(t, env, ana, prompt)
	waitFor(t, env, ana, id, dispatcherapi.StateDone)
	return readArgs(t, args), firstUserText(t, uploadedTranscript(t, env))
}

func TestTheHarnessGetsTheNoteInItsSystemPromptAndTheModelAndTheEffortOfTheFactoryFile(t *testing.T) {
	env, ana := newEnv(t)
	env.Forge.Push("example/shop", "main", map[string]string{factoryFile(""): "model = \"opus\"\neffort = \"xhigh\"\n"},
		"Name the model")
	prompt := "/solidtrace:autobuild Fix the cart total"
	args, first := harnessArgs(t, env, ana, prompt)
	for flag, want := range map[string]string{"--append-system-prompt": dispatcherapi.CommandsNote(false),
		"--model": "opus", "--effort": "xhigh"} {
		if got := flagValue(args, flag); got != want {
			t.Errorf("the harness got %s %q, want %q", flag, got, want)
		}
	}
	if first != prompt {
		t.Errorf("the first message is %q, want the prompt as it is, so that its slash command runs", first)
	}
}

func TestWithNoModelAndNoEffortInTheFactoryFileTheHarnessGetsNeitherFlag(t *testing.T) {
	env, ana := newEnv(t)
	args, _ := harnessArgs(t, env, ana, "Fix the cart total")
	if slices.Contains(args, "--model") || slices.Contains(args, "--effort") {
		t.Errorf("the harness got %q, want no --model and no --effort: the account's default", args)
	}
	if got := flagValue(args, "--append-system-prompt"); got != dispatcherapi.CommandsNote(false) {
		t.Errorf("the harness got --append-system-prompt %q, want the note", got)
	}
}

func firstUserText(t *testing.T, transcript []byte) string {
	t.Helper()
	for line := range strings.SplitSeq(string(transcript), "\n") {
		var l struct {
			Type    string `json:"type"`
			Message struct {
				Content any `json:"content"`
			} `json:"message"`
		}
		if json.Unmarshal([]byte(line), &l) == nil && l.Type == "user" {
			text, _ := l.Message.Content.(string)
			return text
		}
	}
	t.Fatalf("the transcript has no user message:\n%.2000s", transcript)
	return ""
}

func TestTheRunRecordsWhatTheHarnessLoadedOnceForEachExecution(t *testing.T) {
	env, ana := newEnv(t)
	mkt := teamMarketplace(t, env)
	env.Forge.Push("example/shop", "main", map[string]string{
		factoryFile(""):         "model = \"opus\"\neffort = \"high\"\n",
		".claude/settings.json": pluginSettings(t, mkt, map[string]bool{"hello@team-mkt": true}),
	}, "Name the model and a plugin")
	env.Runner.Agent(takeTask, initLine(t), initLine(t), reportStep("--outcome", "done", "--summary", "Done"), reply,
		result, waitForEnd)
	id := start(t, env, ana, "Fix the cart")
	waitFor(t, env, ana, id, dispatcherapi.StateDone)
	loaded := eventsOf(env, id, "harness_loaded")
	if len(loaded) != 1 {
		t.Fatalf("want one harness_loaded event for two init events, got %v", loaded)
	}
	checkFields(t, loaded[0], map[string]any{"harness.model": "opus", "harness.effort": "high",
		"harness.plugins": "hello", "harness.skills": "hello:greet"})
	if agents, _ := loaded[0]["harness.agents"].(string); agents == "" {
		t.Errorf("the event has no agents: %v", loaded[0])
	}
}

func TestAPreemptionSoonAfterTheInitEventKeepsTheHarnessLoadedEventOfARetriedCall(t *testing.T) {
	env, ana := newEnv(t)
	env.Runner.UploadsEvery(time.Hour)
	env.FailExecutionCalls("harness", 503, 503)
	step, working := ready(t)
	env.Runner.Agent(takeTask, initLine(t), step, reply, awaitInterrupt, interruptLine, errorResult,
		exitWhenStdinCloses)
	id := start(t, env, ana, "Fix the cart")
	working()
	waitUntil(t, "the first try of the harness call", func() bool { return env.FailingCalls("harness") < 2 })
	first := getRun(t, ana, id).Executions[0].ID

	env.Runner.HoldMachines()
	env.Runner.Preempt(first)
	waitForRestart(t, env, ana, id)
	if loaded := eventsOf(env, id, "harness_loaded"); len(loaded) != 1 || loaded[0]["execution.id"] != first {
		t.Errorf("want 1 harness_loaded event of %s, whose harness read the init event, got %v", first, loaded)
	}
}

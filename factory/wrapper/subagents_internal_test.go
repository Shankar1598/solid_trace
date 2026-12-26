package wrapper

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/solidtrace/cli/agentsocket"
	"github.com/solidtrace/cli/dispatcherapi"
)

const (
	// subagentHookLimit is the longest time that a hook of a subagent takes.
	subagentHookLimit = 5 * time.Second

	// subagentMarker is in each prompt and each answer of the hook inputs.
	subagentMarker = "MARKER-of-a-prompt-or-an-answer"
)

var subagentHookEvents = []string{"PreToolUse", "PostToolUse", "PostToolUseFailure", "SubagentStart", "SubagentStop"}

// wrapperProgram is a wrapper program: a link to this test binary, which runs
// as the wrapper under this name (factorytest.MainIfAsked).
func wrapperProgram(t *testing.T) string {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "factory-wrapper")
	if err := os.Symlink(self, path); err != nil {
		t.Fatal(err)
	}
	return path
}

// ranHook is one hook that ran as a process.
type ranHook struct {
	exit           int
	stdout, stderr string
	took           time.Duration
}

// quiet says what the agent could see of the hook: "" when it is nothing.
func (r ranHook) quiet() string {
	if r.exit != 0 || r.stdout != "" || r.stderr != "" || r.took >= subagentHookLimit {
		return fmt.Sprintf("exit %d after %s, stdout %q, stderr %q; want exit 0 in less than %s and no output", r.exit,
			r.took, r.stdout, r.stderr, subagentHookLimit)
	}
	return ""
}

// runSubagentHook runs the program with only the variables of a hook that the
// test gives, so that it never reaches the socket of a real Run.
func runSubagentHook(t *testing.T, stdin []byte, environ []string, program string, args ...string) ranHook {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 4*subagentHookLimit)
	defer cancel()
	cmd := exec.CommandContext(ctx, program, args...)
	// A program with the race detector sleeps for one second at its exit.
	cmd.Env = append([]string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir(), "GORACE=atexit_sleep_ms=0"}, environ...)
	cmd.Stdin = bytes.NewReader(stdin)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	start := time.Now()
	err := cmd.Run()
	r := ranHook{stdout: stdout.String(), stderr: stderr.String(), took: time.Since(start)}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		r.exit = exit.ExitCode()
	} else if err != nil && !errors.Is(err, io.ErrClosedPipe) && !strings.Contains(err.Error(), "broken pipe") {
		t.Fatalf("run %s: %v", program, err)
	}
	return r
}

type hookGroup struct {
	Matcher string `json:"matcher"`
	Hooks   []struct {
		Type    string `json:"type"`
		Command string `json:"command"`
		Timeout int    `json:"timeout"`
	} `json:"hooks"`
}

// settingsHooks installs the hooks of a wrapper at the path program, and
// reads them from the harness's settings.
func settingsHooks(t *testing.T, e *execution, program string) map[string][]hookGroup {
	t.Helper()
	before := os.Args[0]
	os.Args[0] = program
	defer func() { os.Args[0] = before }()
	if err := e.installStopHook(); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(e.cfg.harnessSettings())
	if err != nil {
		t.Fatal(err)
	}
	var settings struct {
		Hooks map[string][]hookGroup `json:"hooks"`
	}
	if err := json.Unmarshal(b, &settings); err != nil {
		t.Fatalf("the settings %s: %v", b, err)
	}
	return settings.Hooks
}

// playHooks runs the commands of an event as Claude Code does: with sh, the
// input on stdin, and only when the matcher names the tool.
func playHooks(t *testing.T, e *execution, hooks map[string][]hookGroup, event string, input map[string]any) []ranHook {
	t.Helper()
	in := map[string]any{"session_id": "5e551011-0000-4000-8000-00000000c0de", "cwd": "/workspace",
		"transcript_path": "/home/agent/.claude/projects/p/s.jsonl", "permission_mode": "bypassPermissions",
		"hook_event_name": event}
	for k, v := range input {
		in[k] = v
	}
	stdin, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	var ran []ranHook
	for _, group := range hooks[event] {
		tool, _ := input["tool_name"].(string)
		if group.Matcher != "" && group.Matcher != "*" &&
			!regexp.MustCompile("^(?:"+group.Matcher+")$").MatchString(tool) {
			continue
		}
		for _, hook := range group.Hooks {
			ran = append(ran, runSubagentHook(t, stdin, []string{agentsocket.Env + "=" + e.cfg.socket()},
				"sh", "-c", hook.Command))
		}
	}
	return ran
}

func waitForSubagentCalls(t *testing.T, d *scriptedDispatcher, n int) [][]byte {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		calls := d.got("subagents")
		if len(calls) >= n {
			return calls
		}
		if time.Now().After(deadline) {
			t.Fatalf("the Dispatcher got %d subagents calls in 20 s, want %d: %s", len(calls), n, calls)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func okDispatcher(string, []byte) (int, any) { return http.StatusOK, struct{}{} }

func agentToolInput(model string) map[string]any {
	input := map[string]any{"description": "T2 verifier: check the cart", "prompt": "Check it. " + subagentMarker,
		"subagent_type": "general-purpose", "run_in_background": true}
	if model != "" {
		input["model"] = model
	}
	return input
}

func TestEachHookOfASubagentSendsItsFactsAndNoPromptAndNoAnswer(t *testing.T) {
	e, d := executionWithScript(t, &fakeBoundary{emptyAfter: 1}, okDispatcher)
	onSocket(t, e)
	hooks := settingsHooks(t, e, wrapperProgram(t))
	answer := []any{map[string]any{"type": "text", "text": "It works. " + subagentMarker}}
	big := []any{map[string]any{"type": "text", "text": strings.Repeat(subagentMarker+" ", 5<<20/len(subagentMarker))}}
	post := func(tool, agent, status string, content any) map[string]any {
		response := map[string]any{"status": status, "agentId": agent, "resolvedModel": "claude-opus-5-5",
			"description": "T2 verifier: check the cart", "prompt": "Check it. " + subagentMarker}
		if content != nil {
			response["content"] = content
		}
		return map[string]any{"tool_name": "Agent", "tool_use_id": tool, "tool_input": agentToolInput("opus"),
			"tool_response": response}
	}
	sent := 0
	for _, c := range []struct {
		name  string
		event string
		input map[string]any
		want  map[string]any // nil: the hook sends nothing
	}{
		{"a spawn", "PreToolUse", map[string]any{"tool_name": "Agent", "tool_use_id": "toolu_1",
			"tool_input": agentToolInput("opus")},
			map[string]any{"kind": "start", "tool_use_id": "toolu_1", "description": "T2 verifier: check the cart",
				"agent_type": "general-purpose", "asked_model": "opus"}},
		{"a call of another tool", "PreToolUse", map[string]any{"tool_name": "Bash", "tool_use_id": "toolu_b",
			"tool_input": map[string]any{"command": "true", "description": "T2 verifier: no subagent"}}, nil},
		{"a spawn with no model", "PreToolUse", map[string]any{"tool_name": "Agent", "tool_use_id": "toolu_2",
			"tool_input": agentToolInput("")},
			map[string]any{"kind": "start", "tool_use_id": "toolu_2", "description": "T2 verifier: check the cart",
				"agent_type": "general-purpose"}},
		{"a start", "SubagentStart", map[string]any{"agent_id": "a1", "agent_type": "general-purpose"},
			map[string]any{"kind": "start", "agent_id": "a1", "agent_type": "general-purpose"}},
		{"a launch in the background", "PostToolUse", post("toolu_1", "a1", "async_launched", nil),
			map[string]any{"kind": "link", "tool_use_id": "toolu_1", "agent_id": "a1", "model": "claude-opus-5-5"}},
		{"the end in the foreground", "PostToolUse", post("toolu_2", "a2", "completed", answer),
			map[string]any{"kind": "stop", "tool_use_id": "toolu_2", "agent_id": "a2", "model": "claude-opus-5-5"}},
		{"the end with an answer of 5 MB", "PostToolUse", post("toolu_3", "a3", "completed", big),
			map[string]any{"kind": "stop", "tool_use_id": "toolu_3", "agent_id": "a3", "model": "claude-opus-5-5"}},
		{"a spawn that failed, with no id", "PostToolUseFailure", map[string]any{"tool_name": "Agent",
			"tool_input": agentToolInput("opus"), "error": "no such agent " + subagentMarker}, nil},
		{"a spawn that failed", "PostToolUseFailure", map[string]any{"tool_name": "Agent", "tool_use_id": "toolu_4",
			"tool_input": agentToolInput("opus"), "error": "no such agent " + subagentMarker},
			map[string]any{"kind": "stop", "tool_use_id": "toolu_4"}},
		{"a stop", "SubagentStop", map[string]any{"agent_id": "a1", "model": "claude-opus-5-5",
			"last_assistant_message": "It works. " + subagentMarker},
			map[string]any{"kind": "stop", "agent_id": "a1", "model": "claude-opus-5-5"}},
	} {
		before := time.Now()
		ran := playHooks(t, e, hooks, c.event, c.input)
		after := time.Now()

		for _, r := range ran {
			if problem := r.quiet(); problem != "" {
				t.Errorf("%s: %s", c.name, problem)
			}
		}
		if c.want == nil {
			continue // a call that it made shows as the next one
		}
		if len(ran) == 0 {
			t.Fatalf("%s: the settings have no hook for %s", c.name, c.event)
		}
		sent++
		calls := waitForSubagentCalls(t, d, sent)
		var got map[string]any
		if err := json.Unmarshal(calls[sent-1], &got); err != nil {
			t.Fatalf("%s: the call %s: %v", c.name, calls[sent-1], err)
		}
		text, _ := got["at"].(string)
		if at, err := time.Parse(time.RFC3339Nano, text); err != nil || at.Before(before.Add(-time.Millisecond)) ||
			at.After(after) {
			t.Errorf("%s: at is %q, want the start of the hook, from %s to %s", c.name, text, before, after)
		}
		delete(got, "at")
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: the Dispatcher got %v, want %v", c.name, got, c.want)
		}
	}
	calls := d.got("subagents")
	if len(calls) != sent {
		t.Errorf("the Dispatcher got %d subagents calls, want %d: %s", len(calls), sent, calls)
	}
	if all := bytes.Join(calls, nil); bytes.Contains(all, []byte(subagentMarker)) {
		t.Errorf("a prompt or an answer of a subagent reached the Dispatcher: %.2000s", all)
	}
}

func TestTheSubagentHooksAreBesideTheStopHookAndHaveAShortTimeout(t *testing.T) {
	e, _ := executionWithScript(t, &fakeBoundary{emptyAfter: 1}, okDispatcher)
	program := wrapperProgram(t)
	hooks := settingsHooks(t, e, program)

	stop := hooks["Stop"]
	if len(stop) != 1 || len(stop[0].Hooks) != 1 || stop[0].Hooks[0].Command != "'"+program+"' stop-hook" ||
		stop[0].Hooks[0].Timeout != 30 {
		t.Errorf("the Stop hook is %+v, want the one of today", stop)
	}
	for _, event := range subagentHookEvents {
		var n int
		for _, group := range hooks[event] {
			for _, hook := range group.Hooks {
				n++
				if hook.Type != "command" || hook.Timeout < 1 || hook.Timeout > int(subagentHookLimit/time.Second) {
					t.Errorf("the hook of %s is %+v, want a command with a timeout of at most %s", event, hook, subagentHookLimit)
				}
			}
		}
		if n != 1 {
			t.Errorf("%s has %d hooks, want 1: %+v", event, n, hooks[event])
		}
	}
}

// Exit code 2 of a PreToolUse hook refuses the spawn, and a Go program that
// panics exits with 2.
func TestASubagentHookWhoseProgramFailsRefusesNothing(t *testing.T) {
	dir := t.TempDir()
	crashes := filepath.Join(dir, "it's a wrapper")
	if err := os.WriteFile(crashes, []byte("#!/bin/sh\necho out\necho 'panic: no' >&2\nexit 2\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, program := range map[string]string{
		"the program crashes":      crashes,
		"the program is not there": filepath.Join(dir, "no-wrapper"),
	} {
		t.Run(name, func(t *testing.T) {
			e, _ := executionWithScript(t, &fakeBoundary{emptyAfter: 1}, okDispatcher)
			hooks := settingsHooks(t, e, program)
			for _, event := range subagentHookEvents {
				ran := playHooks(t, e, hooks, event, map[string]any{"tool_name": "Agent", "tool_use_id": "toolu_1",
					"agent_id": "a1", "tool_input": agentToolInput("opus")})
				if len(ran) == 0 {
					t.Errorf("%s has no hook", event)
				}
				for _, r := range ran {
					if problem := r.quiet(); problem != "" {
						t.Errorf("%s: %s", event, problem)
					}
				}
			}
		})
	}
}

// silentSocket is a socket that takes each call and never answers.
func silentSocket(t *testing.T, path string) {
	t.Helper()
	listener, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				_, _ = io.Copy(io.Discard, conn)
			}()
		}
	}()
}

func TestTheSubagentHookProcessAlwaysEndsWellInTimeAndSaysNothing(t *testing.T) {
	dir, err := os.MkdirTemp("", "sh-") // the path of a socket must be short
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	silent, unserved := filepath.Join(dir, "silent.sock"), filepath.Join(dir, "unserved.sock")
	silentSocket(t, silent)
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: unserved, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	listener.SetUnlinkOnClose(false)
	listener.Close()
	spawn, err := json.Marshal(map[string]any{"hook_event_name": "PreToolUse", "tool_name": "Agent",
		"tool_use_id": "toolu_1", "tool_input": agentToolInput("opus")})
	if err != nil {
		t.Fatal(err)
	}
	big, err := json.Marshal(map[string]any{"hook_event_name": "PostToolUse", "tool_name": "Agent",
		"tool_use_id": "toolu_1", "tool_input": agentToolInput("opus"), "tool_response": map[string]any{
			"status": "completed", "agentId": "a1", "content": strings.Repeat("x", 5<<20)}})
	if err != nil {
		t.Fatal(err)
	}
	program := wrapperProgram(t)
	on := func(path string) []string { return []string{agentsocket.Env + "=" + path} }
	for _, c := range []struct {
		name    string
		environ []string
		stdin   []byte
	}{
		{"no socket variable", nil, spawn},
		{"an empty socket variable", on(""), spawn},
		{"no socket at the path", on(filepath.Join(dir, "none.sock")), spawn},
		{"a socket that nobody serves", on(unserved), spawn},
		{"a socket that never answers", on(silent), spawn},
		{"an answer of 5 MB and a socket that never answers", on(silent), big},
		{"stdin that is not JSON", on(silent), []byte("not JSON")},
		{"an empty stdin", on(silent), nil},
		{"JSON that is not an object", on(silent), []byte(`[1]`)},
	} {
		t.Run(c.name, func(t *testing.T) {
			if problem := runSubagentHook(t, c.stdin, c.environ, program, "subagent-hook").quiet(); problem != "" {
				t.Error(problem)
			}
		})
	}
}

// subagentAttempts is a Dispatcher's answer to the subagents calls. It keeps
// the tool_use_id of each try, also of one with no answer.
type subagentAttempts struct {
	mu     sync.Mutex
	ids    []string
	answer func(try int) int // the status, or 0 to break the connection
}

func (a *subagentAttempts) dispatch(_ string, body []byte) (int, any) {
	var event struct {
		ToolUseID string `json:"tool_use_id"`
	}
	_ = json.Unmarshal(body, &event)
	a.mu.Lock()
	a.ids = append(a.ids, event.ToolUseID)
	status := a.answer(len(a.ids))
	a.mu.Unlock()
	if status == 0 {
		panic(http.ErrAbortHandler)
	}
	return status, struct{}{}
}

func (a *subagentAttempts) got() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.ids)
}

func (a *subagentAttempts) wait(t *testing.T, want ...string) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for !slices.Equal(a.got(), want) {
		if time.Now().After(deadline) {
			t.Fatalf("the Dispatcher got the events %v in 20 s, want %v", a.got(), want)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// sendSubagentEvents posts a start of each id on the socket, as the hook does.
func sendSubagentEvents(t *testing.T, post func(route, body string) (int, []byte), ids ...string) {
	t.Helper()
	for _, id := range ids {
		status, body := post("/subagent", `{"kind":"start","tool_use_id":"`+id+`","at":"2026-12-22T10:00:00Z"}`)
		if status != http.StatusAccepted {
			t.Fatalf("POST /subagent of %s: %d %s, want 202", id, status, body)
		}
	}
}

func TestTheSubagentQueueSendsEachEventInOrderAfterTheDispatcherFails(t *testing.T) {
	for name, failure := range map[string]int{"a 500": http.StatusInternalServerError, "no answer": 0} {
		t.Run(name, func(t *testing.T) {
			a := &subagentAttempts{answer: func(try int) int {
				if try <= 2 {
					return failure
				}
				return http.StatusOK
			}}
			e, _ := executionWithScript(t, &fakeBoundary{emptyAfter: 1}, a.dispatch)

			sendSubagentEvents(t, onSocket(t, e), "t1", "t2", "t3")

			a.wait(t, "t1", "t1", "t1", "t2", "t3")
		})
	}
}

func TestTheSubagentQueueDropsAnEventThatTheDispatcherRefusesAndSendsTheNext(t *testing.T) {
	a := &subagentAttempts{answer: func(try int) int {
		if try == 1 {
			return http.StatusBadRequest
		}
		return http.StatusOK
	}}
	e, _ := executionWithScript(t, &fakeBoundary{emptyAfter: 1}, a.dispatch)

	sendSubagentEvents(t, onSocket(t, e), "t1", "t2")

	a.wait(t, "t1", "t2")
}

func TestTheSubagentQueueStopsWhenTheDispatcherDoesNotKnowTheCall(t *testing.T) {
	a := &subagentAttempts{answer: func(int) int { return http.StatusNotFound }}
	e, _ := executionWithScript(t, &fakeBoundary{emptyAfter: 1}, a.dispatch)
	post := onSocket(t, e)
	sendSubagentEvents(t, post, "t1")
	a.wait(t, "t1")

	sendSubagentEvents(t, post, "t2", "t3")

	time.Sleep(1500 * time.Millisecond) // more than the first wait of a retry
	a.wait(t, "t1")
}

func TestTheSubagentHandlerAnswersAtOnceWhileTheDispatcherHangs(t *testing.T) {
	const more = 1100 // more events than the queue holds
	release := make(chan struct{})
	e, _ := executionWithScript(t, &fakeBoundary{emptyAfter: 1}, func(string, []byte) (int, any) {
		<-release
		return http.StatusOK, dispatcherapi.StageAnswer{}
	})
	t.Cleanup(func() { close(release) })
	post := onSocket(t, e)

	start := time.Now()
	for i := range more {
		sendSubagentEvents(t, post, fmt.Sprintf("t%d", i))
	}
	if took := time.Since(start); took > 20*time.Second {
		t.Errorf("%d events took %s on the socket, want no wait for the Dispatcher", more, took)
	}
}

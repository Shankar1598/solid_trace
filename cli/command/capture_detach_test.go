package command_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/solidtrace/cli/command"
)

// detachHook runs `capture --detach` as the plugin's hook does, with a
// Detach that keeps the input that it was given.
func (s *agentSession) detachHook(event string, extra map[string]any, detach func([]byte) error) int {
	s.w.t.Helper()
	input := map[string]any{
		"session_id":      s.id,
		"transcript_path": s.file(""),
		"cwd":             s.cwd,
		"hook_event_name": event,
	}
	for k, v := range extra {
		input[k] = v
	}
	data, _ := json.Marshal(input)
	env := s.w.env()
	env.Stdin = bytes.NewReader(data)
	env.Detach = detach
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return command.Run(ctx, []string{"capture", "--detach"}, env)
}

func TestTheHookStartsCaptureInTheBackgroundAndThatCaptureUploads(t *testing.T) {
	w := newWorld(t, acme)
	w.signIn()
	repo := w.gitRepo("origin=https://bitbucket.org/acme/shop.git")
	s := w.session(repo)
	s.write("", "{\"n\":1}\n")

	before := w.stdout.String() + w.stderr.String()
	var started [][]byte
	code := s.detachHook("Stop", map[string]any{"last_assistant_message": strings.Repeat("x", 200_000)},
		func(input []byte) error { started = append(started, input); return nil })

	if code != 0 {
		t.Fatalf("exit %d, want 0", code)
	}
	if out := strings.TrimPrefix(w.stdout.String()+w.stderr.String(), before); out != "" {
		t.Fatalf("the hook wrote %q; Claude Code shows or reads a hook's output", out)
	}
	if len(started) != 1 {
		t.Fatalf("background captures started: %d, want 1", len(started))
	}
	if len(w.agent.AllRequests()) != 0 {
		t.Fatal("the hook sent a request itself: it must return at once and leave the network to the background capture")
	}
	if len(started[0]) > 4096 {
		t.Fatalf("the background capture gets %d bytes; it needs only the four fields", len(started[0]))
	}

	// The background process is `solidtrace capture` with that input.
	env := w.env()
	env.Stdin = bytes.NewReader(started[0])
	if code := command.Run(context.Background(), []string{"capture"}, env); code != 0 {
		t.Fatalf("background capture exit %d", code)
	}
	if got := s.stored(s.main()); got != "{\"n\":1}\n" {
		t.Fatalf("server has %q", got)
	}
}

func TestTheHookLogsWhenTheBackgroundCaptureDoesNotStart(t *testing.T) {
	w := newWorld(t, acme)
	w.signIn()
	s := w.session(w.gitRepo("origin=https://bitbucket.org/acme/shop.git"))

	code := s.detachHook("SessionEnd", nil, func([]byte) error { return errors.New("fork: no memory") })

	if code != 0 {
		t.Fatalf("exit %d, want 0: a hook never fails to Claude Code", code)
	}
	if log := w.captureLog(); !strings.Contains(log, "fork: no memory") {
		t.Fatalf("capture.log = %q", log)
	}
}

func TestTheHookStartsNothingForInputThatIsNotJSON(t *testing.T) {
	w := newWorld(t, acme)
	env := w.env()
	env.Stdin = strings.NewReader("not json")
	started := 0
	env.Detach = func([]byte) error { started++; return nil }

	if code := command.Run(context.Background(), []string{"capture", "--detach"}, env); code != 0 {
		t.Fatalf("exit %d, want 0", code)
	}
	if started != 0 {
		t.Fatal("a background capture started for input that is not JSON")
	}
	if log := w.captureLog(); !strings.Contains(log, "not JSON") {
		t.Fatalf("capture.log = %q", log)
	}
}

// toolUse runs the plugin's hook after a tool call, and tells whether it
// started a capture.
func (s *agentSession) toolUse() bool {
	s.w.t.Helper()
	return s.starts("PostToolUse", map[string]any{"tool_name": "Bash"})
}

func (s *agentSession) starts(event string, extra map[string]any) bool {
	s.w.t.Helper()
	started := false
	code := s.detachHook(event, extra, func([]byte) error { started = true; return nil })
	if code != 0 {
		s.w.t.Fatalf("exit %d, want 0", code)
	}
	return started
}

func TestPostToolUseStartsOneCaptureIn30SecondsForEachAgentSession(t *testing.T) {
	w := newWorld(t, acme)
	repo := w.gitRepo("origin=https://bitbucket.org/acme/shop.git")
	s := w.sessionWithID(crashedID, repo)
	other := w.sessionWithID(otherID, repo)

	if !s.toolUse() {
		t.Fatal("the first tool call started no capture")
	}
	w.clock.Add(29 * time.Second)
	if s.toolUse() {
		t.Error("a second capture started in 30 seconds")
	}
	if !other.toolUse() {
		t.Error("another Agent session started no capture")
	}
	if s.toolUse() {
		t.Error("a capture of another Agent session ended the limit of this one")
	}
	for _, event := range []string{"Stop", "SubagentStop", "SessionEnd", "SessionStart"} {
		if !s.starts(event, nil) {
			t.Errorf("%s started no capture", event)
		}
	}
	w.clock.Add(time.Second)
	if !s.toolUse() {
		t.Error("no capture started after 30 seconds")
	}
	// A clock that went back must not stop the captures.
	w.clock.Add(-time.Hour)
	if !s.toolUse() {
		t.Error("no capture started after the clock went back")
	}
}

func TestPostToolUseReplacesABrokenTimeStampAndRemovesOldOnes(t *testing.T) {
	w := newWorld(t, acme)
	repo := w.gitRepo("origin=https://bitbucket.org/acme/shop.git")
	s := w.sessionWithID(crashedID, repo)
	other := w.sessionWithID(otherID, repo)
	stamp := filepath.Join(w.dir, "capture", "tool-use", s.id)

	other.toolUse()
	w.clock.Add(time.Minute)
	if err := os.WriteFile(stamp, []byte("2026-"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !s.toolUse() || s.toolUse() {
		t.Error("want one capture after a broken time stamp, and none after that")
	}
	if entries, err := os.ReadDir(filepath.Dir(stamp)); err != nil || len(entries) != 1 || entries[0].Name() != s.id {
		t.Errorf("time stamps: %v, %v; want only the one that limits", entries, err)
	}
}

func TestPostToolUseStartsACaptureWhenItCannotKeepTheTimeStamp(t *testing.T) {
	w := newWorld(t, acme)
	s := w.session(w.gitRepo("origin=https://bitbucket.org/acme/shop.git"))
	dir := filepath.Join(w.dir, "capture")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "tool-use"), nil, 0o600); err != nil {
		t.Fatal(err)
	}

	if !s.toolUse() {
		t.Error("no capture started")
	}
	if log := w.captureLog(); !strings.Contains(log, s.id) {
		t.Errorf("log: %q", log)
	}
}

func TestPostToolUseDoesNotWaitForAnotherCallThatStartsACapture(t *testing.T) {
	w := newWorld(t, acme)
	s := w.session(w.gitRepo("origin=https://bitbucket.org/acme/shop.git"))

	release := w.holdLock("tool-use")
	start := time.Now()
	if s.toolUse() {
		t.Error("a capture started while another call held the lock")
	}
	if d := time.Since(start); d > 10*time.Second {
		t.Errorf("the hook waited %s for the other call", d)
	}

	release()
	if !s.toolUse() {
		t.Error("no capture started after the lock was free")
	}
}

func TestToolCallsAtTheSameTimeStartOneCapture(t *testing.T) {
	w := newWorld(t, acme)
	s := w.session(w.gitRepo("origin=https://bitbucket.org/acme/shop.git"))

	var started atomic.Int32
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			s.detachHook("PostToolUse", nil, func([]byte) error { started.Add(1); return nil })
		})
	}
	wg.Wait()
	if n := started.Load(); n != 1 {
		t.Errorf("captures started: %d, want 1", n)
	}
}

func TestPostToolUseWithALargeToolResultStartsACapture(t *testing.T) {
	w := newWorld(t, acme)
	s := w.session(w.gitRepo("origin=https://bitbucket.org/acme/shop.git"))

	if !s.starts("PostToolUse", map[string]any{"tool_response": strings.Repeat("x", 8<<20)}) {
		t.Errorf("no capture started; log: %s", w.captureLog())
	}
}

// hookInput is a hook input with its fields in the order that is given.
func hookInput(fields ...string) string { return "{" + strings.Join(fields, ",") + "}" }

// countingReader counts the bytes that were read.
type countingReader struct {
	r io.Reader
	n int
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += n
	return n, err
}

func TestTheHookFindsItsFieldsInAnyOrderAndReadsAllOfItsInput(t *testing.T) {
	w := newWorld(t, acme)
	s := w.session(w.gitRepo("origin=https://bitbucket.org/acme/shop.git"))
	id, path := `"session_id":"`+s.id+`"`, `"transcript_path":"`+s.file("")+`"`
	cwd, event := `"cwd":"`+s.cwd+`"`, `"hook_event_name":"Stop"`
	result := `"tool_response":{"cwd":"/other","file":["` + strings.Repeat("x", 1<<20) + `"]}`
	want := hookInput(id, path, cwd, event)
	for name, input := range map[string]string{
		"the result last":          hookInput(id, path, cwd, event, result),
		"the result first":         hookInput(result, event, cwd, path, id),
		"the result in the middle": hookInput(id, path, cwd, result, event),
		// The writer must get no broken pipe, whatever the rest is.
		"a rest that is not JSON": strings.TrimSuffix(want, "}") + strings.Repeat("x", 1<<20),
	} {
		stdin := &countingReader{r: strings.NewReader(input)}
		env := w.env()
		env.Stdin = stdin
		var started []string
		env.Detach = func(in []byte) error { started = append(started, string(in)); return nil }
		command.Run(context.Background(), []string{"capture", "--detach"}, env)
		if len(started) != 1 || started[0] != want {
			t.Errorf("%s: started %q, want one capture with %q", name, started, want)
		}
		if stdin.n != len(input) {
			t.Errorf("%s: read %d of %d bytes", name, stdin.n, len(input))
		}
	}
}

func TestTheHookStartsNothingForInputThatIsCut(t *testing.T) {
	w := newWorld(t, acme)
	s := w.session(w.gitRepo("origin=https://bitbucket.org/acme/shop.git"))
	for _, input := range []string{"", `["x"]`, `{"session_id":"` + s.id + `"`, `{"session_id":"` + s.id + `","tool_response":"x`} {
		env := w.env()
		env.Stdin = strings.NewReader(input)
		env.Detach = func([]byte) error { t.Errorf("%q started a capture", input); return nil }
		command.Run(context.Background(), []string{"capture", "--detach"}, env)
		if log := w.captureLog(); !strings.Contains(log, "not JSON") {
			t.Errorf("%q: log %q", input, log)
		}
	}
}

// Claude Code writes the lines that end a turn after the hooks of Stop
// return.
func TestTheCaptureOfStopWaitsForTheLinesThatEndTheTurn(t *testing.T) {
	w := newWorld(t, acme)
	w.signIn()
	s := w.session(w.gitRepo("origin=https://bitbucket.org/acme/shop.git"))
	s.write("", "{\"n\":1}\n")
	input := []byte(hookInput(`"session_id":"`+s.id+`"`, `"transcript_path":"`+s.file("")+`"`, `"cwd":"`+s.cwd+`"`, `"hook_event_name":"Stop"`))

	env := w.env()
	env.Stdin = bytes.NewReader(input)
	env.Sleep = func(context.Context, time.Duration) error {
		t.Error("the hook itself waited")
		return nil
	}
	env.Detach = func([]byte) error { return nil }
	command.Run(context.Background(), []string{"capture", "--detach"}, env)

	env.Stdin = bytes.NewReader(input)
	var slept []time.Duration
	env.Sleep = func(_ context.Context, d time.Duration) error {
		slept = append(slept, d)
		s.add("", "{\"type\":\"system\",\"subtype\":\"turn_duration\"}\n")
		return nil
	}
	command.Run(context.Background(), []string{"capture"}, env)
	if got, want := s.stored(s.main()), "{\"n\":1}\n{\"type\":\"system\",\"subtype\":\"turn_duration\"}\n"; got != want {
		t.Errorf("stored %q, want %q; log: %s", got, want, w.captureLog())
	}
	if len(slept) != 1 || slept[0] != 500*time.Millisecond {
		t.Errorf("waits: %v, want one of 500 ms", slept)
	}
}

func TestOnlyTheCaptureOfStopWaits(t *testing.T) {
	w := newWorld(t, acme)
	w.signIn()
	s := w.session(w.gitRepo("origin=https://bitbucket.org/acme/shop.git"))
	s.write("", "{\"n\":1}\n")
	w.slept = nil
	for _, event := range []string{"PostToolUse", "SubagentStop", "SessionEnd", "SessionStart"} {
		s.hook(event)
	}
	if len(w.slept) != 0 {
		t.Errorf("waits: %v, want none", w.slept)
	}
}

func TestACaptureOfPostToolUseDoesNotDisturbACaptureThatHoldsTheLock(t *testing.T) {
	w := newWorld(t, acme)
	w.signIn()
	s := w.session(w.gitRepo("origin=https://bitbucket.org/acme/shop.git"))
	s.write("", "{\"n\":1}\n")

	release := w.holdLock(s.id)
	start := time.Now()
	s.hook("PostToolUse")
	if d := time.Since(start); d > 10*time.Second {
		t.Errorf("the capture waited %s for the other capture", d)
	}
	if n := len(w.agent.AllRequests()); n != 0 {
		t.Errorf("the capture sent %d requests", n)
	}

	release()
	s.hook("PostToolUse")
	if got := s.stored(s.main()); got != "{\"n\":1}\n" {
		t.Errorf("stored after the lock was free: %q\nlog: %s", got, w.captureLog())
	}
}

func TestPostToolUseOutsideACapturedRepositoryWritesNoLogLine(t *testing.T) {
	w := newWorld(t, acme)
	w.signIn()
	s := w.session(w.gitRepo("origin=https://github.com/someone/private.git"))
	s.write("", "{\"secret\":1}\n")

	s.hook("PostToolUse")
	if requests := w.agent.AllRequests(); len(requests) != 0 {
		t.Errorf("capture sent %d requests for an Agent session that is not captured", len(requests))
	}
	if log := w.captureLog(); log != "" {
		t.Errorf("log: %s", log)
	}
}

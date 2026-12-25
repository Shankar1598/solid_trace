package fakeharness_test

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/solidtrace/factory/internal/fakeharness"
)

func TestMain(m *testing.M) {
	fakeharness.MainIfAsked()
	os.Exit(m.Run())
}

type session struct {
	t      *testing.T
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	events chan map[string]any
	stderr strings.Builder
	config string
	cwd    string
}

var headless = []string{"-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose",
	"--replay-user-messages", "--permission-mode", "bypassPermissions", "--disallowedTools", "AskUserQuestion"}

func start(t *testing.T, stream, config string, args ...string) *session {
	t.Helper()
	program, env := fakeharness.Command(stream)
	s := &session{t: t, config: config, cwd: t.TempDir(), events: make(chan map[string]any, 100)}
	s.cmd = exec.Command(program, append(append([]string{}, headless...), args...)...)
	s.cmd.Dir = s.cwd
	s.cmd.Env = append(os.Environ(), append(env, "CLAUDE_CONFIG_DIR="+config, "CLAUDE_CODE_PROJECT_DIR_NAME=-workspace-repo")...)
	s.cmd.Stderr = &s.stderr
	s.stdin, _ = s.cmd.StdinPipe()
	stdout, _ := s.cmd.StdoutPipe()
	if err := s.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.cmd.Process.Kill(); s.cmd.Wait() })
	go func() {
		sc := bufio.NewScanner(stdout)
		for sc.Scan() {
			var e map[string]any
			if err := json.Unmarshal(sc.Bytes(), &e); err != nil {
				t.Errorf("a stdout line is not JSON: %q", sc.Text())
			}
			s.events <- e
		}
		close(s.events)
	}()
	return s
}

func (s *session) send(v map[string]any) {
	s.t.Helper()
	b, _ := json.Marshal(v)
	if _, err := s.stdin.Write(append(b, '\n')); err != nil {
		s.t.Fatal(err)
	}
}

func (s *session) message(uuid, text string) {
	s.send(map[string]any{"type": "user", "uuid": uuid, "message": map[string]any{"role": "user", "content": text}})
}

func (s *session) until(match func(map[string]any) bool) []map[string]any {
	s.t.Helper()
	var seen []map[string]any
	deadline := time.After(10 * time.Second)
	for {
		select {
		case e, ok := <-s.events:
			if !ok {
				s.t.Fatalf("stdout closed before the event; read %v; stderr %q", types(seen), s.stderr.String())
			}
			seen = append(seen, e)
			if match(e) {
				return seen
			}
		case <-deadline:
			s.t.Fatalf("no such event in 10 s; read %v", types(seen))
		}
	}
}

func (s *session) end() int {
	s.t.Helper()
	s.stdin.Close()
	for range s.events {
	}
	err := s.cmd.Wait()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return exit.ExitCode()
	}
	if err != nil {
		s.t.Fatal(err)
	}
	return 0
}

func (s *session) transcript(sessionID string) []map[string]any {
	s.t.Helper()
	b, err := os.ReadFile(filepath.Join(s.config, "projects", "-workspace-repo", sessionID+".jsonl"))
	if err != nil {
		s.t.Fatal(err)
	}
	var lines []map[string]any
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		var o map[string]any
		if err := json.Unmarshal([]byte(l), &o); err != nil {
			s.t.Fatalf("a transcript line is not JSON: %q", l)
		}
		lines = append(lines, o)
	}
	return lines
}

func is(typ, subtype string) func(map[string]any) bool {
	return func(e map[string]any) bool { return e["type"] == typ && (subtype == "" || e["subtype"] == subtype) }
}

func echoOf(uuid string) func(map[string]any) bool {
	return func(e map[string]any) bool { return e["type"] == "user" && e["uuid"] == uuid }
}

func toolUse(e map[string]any) bool {
	if e["type"] != "assistant" {
		return false
	}
	content, _ := e["message"].(map[string]any)["content"].([]any)
	for _, c := range content {
		if c.(map[string]any)["type"] == "tool_use" {
			return true
		}
	}
	return false
}

func types(events []map[string]any) []string {
	var out []string
	for _, e := range events {
		t, _ := e["type"].(string)
		if st, ok := e["subtype"].(string); ok {
			t += "/" + st
		}
		out = append(out, t)
	}
	return out
}

const first = "a1b2c3d4-0000-4000-8000-000000000001"
const second = "a1b2c3d4-0000-4000-8000-000000000002"
const sessionID = "5e551011-0000-4000-8000-00000000c0de"

func TestReplayEchoCarriesTheUUIDOfTheMessage(t *testing.T) {
	s := start(t, "turn-with-tool-call", t.TempDir(), "--session-id", sessionID)
	s.message(first, "Show the status.")
	echo := s.until(echoOf(first))
	e := echo[len(echo)-1]
	if e["isReplay"] != true || e["session_id"] != sessionID {
		t.Fatalf("echo = %v; want isReplay true and the session id", e)
	}
	if got := strings.Join(types(echo), " "); !strings.HasSuffix(got, "system/init user") || echo[0]["command_uuid"] != first {
		t.Fatalf("events before the echo %s (first %v); want the lifecycle events with the uuid, then init", got, echo[0])
	}
	s.until(is("result", "success"))
	if code := s.end(); code != 0 {
		t.Fatalf("exit code %d after stdin closed; want 0", code)
	}
	lines := s.transcript(sessionID)
	if lines[0]["type"] != "user" || lines[0]["uuid"] != first {
		t.Fatalf("first transcript line %v; want the user line with the wrapper's uuid", lines[0])
	}
	if last := lines[len(lines)-1]; last["type"] != "assistant" || last["sessionId"] != sessionID {
		t.Fatalf("last transcript line %v; want the agent's reply", last)
	}
	checkParentChain(t, lines)
}

func TestMessageAfterTheLastTurnGetsADefaultTurn(t *testing.T) {
	s := start(t, "turn-with-tool-call", t.TempDir(), "--session-id", sessionID)
	s.message(first, "Show the status.")
	s.until(is("result", "success"))
	for _, id := range []string{second, "a1b2c3d4-0000-4000-8000-000000000003"} {
		s.message(id, "And now?")
		s.until(echoOf(id))
		turn := s.until(is("result", "success"))
		got := types(turn)
		if got[0] != "system/init" || got[len(got)-2] != "assistant" {
			t.Fatalf("turn for %s = %v; want init, an assistant reply and a success result after the echo", id, got)
		}
		if r := turn[len(turn)-1]; r["session_id"] != sessionID || r["is_error"] != false {
			t.Fatalf("result = %v", r)
		}
	}
	if code := s.end(); code != 0 {
		t.Fatalf("exit code %d after stdin closed; want 0", code)
	}
	lines := s.transcript(sessionID)
	if last := lines[len(lines)-1]; last["type"] != "assistant" {
		t.Fatalf("last transcript line %v; want the default turn's reply", last)
	}
}

func TestNoEchoWithoutReplayUserMessages(t *testing.T) {
	program, env := fakeharness.Command("turn-with-tool-call")
	cmd := exec.Command(program, "-p", "--input-format", "stream-json", "--output-format", "stream-json")
	cmd.Env = append(os.Environ(), append(env, "CLAUDE_CONFIG_DIR="+t.TempDir())...)
	cmd.Dir = t.TempDir()
	cmd.Stdin = strings.NewReader(`{"type":"user","uuid":"` + first + `","message":{"role":"user","content":"hi"}}` + "\n")
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		var e map[string]any
		json.Unmarshal([]byte(l), &e)
		if e["type"] == "user" && (e["isReplay"] == true || e["uuid"] == first) {
			t.Fatalf("stdout has the echo with no --replay-user-messages: %s", l)
		}
	}
}

func TestMessageDuringAToolCallIsEchoedWhenTheToolCallEnds(t *testing.T) {
	s := start(t, "message-during-tool-call", t.TempDir(), "--session-id", sessionID)
	s.message(first, "Run the sleep.")
	s.until(toolUse)
	s.message(second, "Also reply with the word BANANA.")
	events := s.until(echoOf(second))
	if events[len(events)-1]["isReplay"] != true {
		t.Fatalf("echo %v; want isReplay true", events[len(events)-1])
	}
	rest := s.until(is("result", ""))
	var synthetic int
	for _, e := range rest {
		if e["isSynthetic"] == true {
			synthetic++
		}
		if e["type"] == "user" && e["uuid"] == second {
			t.Fatalf("a second echo of the message")
		}
	}
	if synthetic != 1 {
		t.Fatalf("%d Stop hook feedback events; want 1", synthetic)
	}
	if code := s.end(); code != 0 {
		t.Fatalf("exit code %d; want 0", code)
	}
	var removed bool
	for _, l := range s.transcript(sessionID) {
		if l["type"] == "user" && l["uuid"] == second {
			t.Fatalf("the mid-turn message is a plain user line in the transcript")
		}
		if l["type"] == "queue-operation" && l["operation"] == "remove" && l["commandUuid"] == second {
			removed = l["reason"] == "absorbed_mid_turn"
		}
	}
	if !removed {
		t.Fatalf("no queue-operation remove line with the wrapper's uuid")
	}
}

func TestInterruptGivesAnErrorResultAndExitCodeOne(t *testing.T) {
	s := start(t, "interrupt", t.TempDir())
	s.message(first, "Run the loop.")
	s.until(toolUse)
	s.send(map[string]any{"type": "control_request", "request_id": "int-1", "request": map[string]any{"subtype": "interrupt"}})
	resp := s.until(is("control_response", ""))
	r := resp[len(resp)-1]["response"].(map[string]any)
	if r["subtype"] != "success" || r["request_id"] != "int-1" {
		t.Fatalf("control response %v; want success for int-1", r)
	}
	s.until(is("result", "error_during_execution"))
	if code := s.end(); code != 1 {
		t.Fatalf("exit code %d; want 1", code)
	}
}

func TestBackgroundTaskRunsAfterTheResult(t *testing.T) {
	s := start(t, "background-task", t.TempDir())
	s.message(first, "Wait 300 seconds.")
	before := s.until(is("result", ""))
	if got := strings.Join(types(before), " "); !strings.Contains(got, "system/task_started") || !strings.Contains(got, "system/background_tasks_changed") {
		t.Fatalf("events before the result %s; want task_started and background_tasks_changed", got)
	}
	s.until(is("system", "task_notification"))
	if code := s.end(); code != 0 {
		t.Fatalf("exit code %d; want 0", code)
	}
}

func TestUsageLimitGivesAnErrorResult(t *testing.T) {
	s := start(t, "usage-limit", t.TempDir())
	s.message(first, "Start.")
	r := s.until(is("result", ""))
	res := r[len(r)-1]
	if res["is_error"] != true || !strings.Contains(res["result"].(string), "usage limit") {
		t.Fatalf("result %v; want an error that names the usage limit", res)
	}
	if code := s.end(); code != 1 {
		t.Fatalf("exit code %d; want 1", code)
	}
}

func TestHarnessThatExitsMidTurnLeavesTheToolUseLast(t *testing.T) {
	s := start(t, "harness-exits-mid-turn", t.TempDir(), "--session-id", sessionID)
	s.message(first, "Run the tests.")
	s.until(toolUse)
	if code := s.end(); code != 1 {
		t.Fatalf("exit code %d; want 1", code)
	}
	lines := s.transcript(sessionID)
	if !toolUse(lines[len(lines)-1]) {
		t.Fatalf("last transcript line %v; want the assistant tool_use", lines[len(lines)-1])
	}
}

func TestStopHookStreamHasTwoTurns(t *testing.T) {
	s := start(t, "stop-hook-refuses-once", t.TempDir())
	s.message(first, "Reply APPLE.")
	s.until(is("result", "success"))
	s.message(second, "Reply CHERRY.")
	s.until(echoOf(second))
	s.until(is("result", "success"))
	if code := s.end(); code != 0 {
		t.Fatalf("exit code %d; want 0", code)
	}
}

func TestDisallowedToolIsNotInTheInitEvent(t *testing.T) {
	script := filepath.Join(t.TempDir(), "script.jsonl")
	os.WriteFile(script, []byte(`{"type":"system","subtype":"init","cwd":"","session_id":"","permissionMode":"","tools":["AskUserQuestion","Bash","Read"],"uuid":""}`+"\n"), 0o600)
	t.Setenv("FAKE_HARNESS_SCRIPT", script)
	s := start(t, "", t.TempDir())
	init := s.until(is("system", "init"))
	e := init[len(init)-1]
	if got := fmt.Sprint(e["tools"]); got != "[Bash Read]" || e["permissionMode"] != "bypassPermissions" || e["cwd"] != s.cwd {
		t.Fatalf("init has tools %s, mode %v, cwd %v; want [Bash Read], bypassPermissions, %s", got, e["permissionMode"], e["cwd"], s.cwd)
	}
}

func TestRecordedInitHasNoAskUserQuestion(t *testing.T) {
	for _, name := range fakeharness.Names() {
		b, _ := fakeharness.Stream(name)
		if strings.Contains(string(b), `"AskUserQuestion"`) {
			t.Errorf("stream %s lists AskUserQuestion", name)
		}
	}
}

func TestResumeContinuesTheSameTranscript(t *testing.T) {
	config := t.TempDir()
	s := start(t, "turn-with-tool-call", config, "--session-id", sessionID)
	s.message(first, "One.")
	s.until(is("result", ""))
	s.end()
	n := len(s.transcript(sessionID))

	r := start(t, "turn-with-tool-call", config, "--resume", sessionID)
	r.message(second, "Two.")
	if e := r.until(echoOf(second)); e[len(e)-1]["session_id"] != sessionID {
		t.Fatalf("echo session id %v; want %s", e[len(e)-1]["session_id"], sessionID)
	}
	r.until(is("result", ""))
	r.end()
	lines := r.transcript(sessionID)
	if len(lines) <= n {
		t.Fatalf("transcript has %d lines after the resume, %d before; want more", len(lines), n)
	}
	checkParentChain(t, lines)
}

func checkParentChain(t *testing.T, lines []map[string]any) {
	t.Helper()
	var previous any
	n := 0
	for i, l := range lines {
		id, ok := l["uuid"]
		if !ok {
			continue
		}
		if parent, ok := l["parentUuid"]; !ok || parent != previous {
			t.Fatalf("line %d: parentUuid %v; want %v", i, l["parentUuid"], previous)
		}
		previous = id
		n++
	}
	if n < 2 {
		t.Fatalf("transcript has %d lines with a uuid; want a chain of 2 or more", n)
	}
}

func TestStartWithASessionIDThatIsInUseFails(t *testing.T) {
	config := t.TempDir()
	s := start(t, "turn-with-tool-call", config, "--session-id", sessionID)
	s.message(first, "One.")
	s.until(is("result", ""))
	s.end()
	before, _ := os.ReadFile(filepath.Join(config, "projects", "-workspace-repo", sessionID+".jsonl"))

	again := start(t, "turn-with-tool-call", config, "--session-id", sessionID)
	if code := again.end(); code != 1 || !strings.Contains(again.stderr.String(), "Session ID "+sessionID+" is already in use.") {
		t.Fatalf("exit %d, stderr %q; want 1 and session ID already in use", code, again.stderr.String())
	}
	after, _ := os.ReadFile(filepath.Join(config, "projects", "-workspace-repo", sessionID+".jsonl"))
	if !bytes.Equal(before, after) {
		t.Fatalf("the transcript changed:\n%s\nwant:\n%s", after, before)
	}
}

func TestResumeOfAnAbsentSessionFails(t *testing.T) {
	s := start(t, "turn-with-tool-call", t.TempDir(), "--resume", sessionID)
	if code := s.end(); code != 1 || !strings.Contains(s.stderr.String(), "No conversation found with session ID: "+sessionID) {
		t.Fatalf("exit %d, stderr %q; want 1 and no conversation found", code, s.stderr.String())
	}
}

func TestStreamChosenByName(t *testing.T) {
	for _, name := range fakeharness.Names() {
		b, err := fakeharness.Stream(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fakeharness.ParseScript(b); err != nil {
			t.Errorf("stream %s: %v", name, err)
		}
	}
	_, err := fakeharness.Stream("no-such-stream")
	if err == nil || !strings.Contains(err.Error(), `no recorded stream named "no-such-stream"`) || !strings.Contains(err.Error(), "turn-with-tool-call") {
		t.Fatalf("error %v; want one that names the stream and the streams that there are", err)
	}
	s := start(t, "no-such-stream", t.TempDir())
	if code := s.end(); code != 2 || !strings.Contains(s.stderr.String(), `no recorded stream named "no-such-stream"`) {
		t.Fatalf("exit %d, stderr %q; want 2 and the clear error", code, s.stderr.String())
	}
}

func TestScriptFromATestFile(t *testing.T) {
	script := filepath.Join(t.TempDir(), "script.jsonl")
	os.WriteFile(script, []byte(`{"type":"system","subtype":"init","session_id":""}`+"\n"+`{"fake":"exit","code":7}`+"\n"), 0o600)
	cmd := exec.Command(os.Args[0], headless...)
	cmd.Env = append(os.Environ(), "FAKE_HARNESS=1", "FAKE_HARNESS_SCRIPT="+script, "CLAUDE_CONFIG_DIR="+t.TempDir())
	cmd.Dir = t.TempDir()
	out, _ := cmd.Output()
	if cmd.ProcessState.ExitCode() != 7 || !strings.Contains(string(out), `"init"`) {
		t.Fatalf("exit %d, stdout %q; want 7 after the init event", cmd.ProcessState.ExitCode(), out)
	}
}

func TestMessageNamedBeforeItsDelivery(t *testing.T) {
	script := filepath.Join(t.TempDir(), "script.jsonl")
	os.WriteFile(script, []byte(strings.Join([]string{
		`{"fake":"await_message","echo":false}`,
		`{"type":"command_lifecycle","command_uuid":"$message:0","state":"queued","session_id":"","uuid":""}`,
		`{"type":"system","subtype":"init","session_id":"","user_message_uuids":["$message:0"],"uuid":""}`,
		`{"fake":"deliver","message":0}`,
		`{"type":"result","subtype":"success","session_id":"","uuid":""}`,
		`{"fake":"await_message","eof_code":0}`,
	}, "\n")+"\n"), 0o600)
	t.Setenv("FAKE_HARNESS_SCRIPT", script)
	s := start(t, "", t.TempDir(), "--session-id", sessionID)
	s.message(first, "Go.")
	seen := s.until(echoOf(first))
	if got := strings.Join(types(seen), " "); got != "command_lifecycle system/init user" {
		t.Fatalf("events %s; want the lifecycle event and init before the echo", got)
	}
	if seen[0]["command_uuid"] != first || seen[1]["user_message_uuids"].([]any)[0] != first {
		t.Fatalf("events %v; want the wrapper's uuid in place of $message:0", seen[:2])
	}
	s.until(is("result", "success"))
	if code := s.end(); code != 0 {
		t.Fatalf("exit %d; want 0", code)
	}
	if lines := s.transcript(sessionID); lines[0]["uuid"] != first {
		t.Fatalf("first transcript line %v; want the user line at the deliver step", lines[0])
	}
}

func TestStreamsHoldNoPrivateData(t *testing.T) {
	forbidden := []*regexp.Regexp{
		regexp.MustCompile(`/home/|/Users/|/root/`),
		regexp.MustCompile(`(?i)bitbucket\.org|github\.com|gitlab\.com|@[a-z0-9-]+\.(com|io|net|org)`),
		regexp.MustCompile(`\b\d{1,3}\.\d{1,3}\.\d{1,3}\.\d{1,3}\b`),
		regexp.MustCompile(`sk-ant-|stk_|ghp_|xox[bp]-|AKIA[0-9A-Z]{16}|-----BEGIN|(?i)bearer\s`),
		regexp.MustCompile(`"signature"`),
	}
	forbidden = append(forbidden, localPatterns(t)...)
	for _, name := range fakeharness.Names() {
		b, _ := fakeharness.Stream(name)
		for _, re := range forbidden {
			if loc := re.FindIndex(b); loc != nil {
				t.Errorf("stream %s has %q, which matches %s", name, b[loc[0]:loc[1]], re)
			}
		}
	}
}

func localPatterns(t *testing.T) []*regexp.Regexp {
	out, err := exec.Command("git", "rev-parse", "--git-common-dir").Output()
	if err != nil {
		t.Log("no git directory: the local list of private names is not checked")
		return nil
	}
	b, err := os.ReadFile(filepath.Join(strings.TrimSpace(string(out)), "info", "forbidden-patterns"))
	if err != nil {
		t.Log("no info/forbidden-patterns: the local list of private names is not checked")
		return nil
	}
	var res []*regexp.Regexp
	for _, line := range strings.Split(string(b), "\n") {
		if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, "#") {
			res = append(res, regexp.MustCompile("(?i)"+line))
		}
	}
	return res
}

func withStopHook(t *testing.T, hook string, lines ...string) *session {
	t.Helper()
	dir := t.TempDir()
	script := filepath.Join(dir, "script.jsonl")
	if err := os.WriteFile(script, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	settings, _ := json.Marshal(map[string]any{"hooks": map[string]any{"Stop": []any{map[string]any{
		"hooks": []any{map[string]any{"type": "command", "command": hook}}}}}})
	path := filepath.Join(dir, "settings.json")
	if err := os.WriteFile(path, settings, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_HARNESS_SCRIPT", script)
	return start(t, "", t.TempDir(), "--session-id", sessionID, "--settings", path)
}

func textReply(text string) string {
	return `{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"` + text +
		`"}]},"session_id":"","uuid":""}`
}

const successResult = `{"type":"result","subtype":"success","session_id":"","uuid":""}`

func firstText(e map[string]any) string {
	content, _ := e["message"].(map[string]any)["content"].([]any)
	if len(content) == 0 {
		return ""
	}
	text, _ := content[0].(map[string]any)["text"].(string)
	return text
}

func TestTheStopStepRunsTheStopHookUntilItAllowsTheStop(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "inputs.log")
	count := filepath.Join(dir, "count")
	hook := `n=$(( $(cat ` + count + ` 2>/dev/null || echo 0) + 1 )); echo $n > ` + count + `; cat >> ` + log + `; echo >> ` + log + `
case $n in
1) echo '{"decision":"block","reason":"Report first."}' ;;
2) echo 'Still no report.' >&2; exit 2 ;;
esac`
	s := withStopHook(t, hook, `{"fake":"await_message"}`, textReply("First."),
		`{"fake":"stop","replies":[[`+textReply("After one.")+`],[`+textReply("After two.")+`]]}`, successResult)
	s.message(first, "Fix it.")
	events := s.until(is("result", ""))
	if code := s.end(); code != 0 {
		t.Fatalf("exit %d; stderr %q", code, s.stderr.String())
	}

	var got []string
	for _, e := range events {
		if e["type"] == "assistant" || e["type"] == "user" && e["isSynthetic"] == true {
			got = append(got, firstText(e))
		}
	}
	want := []string{"First.", "Stop hook feedback:\nReport first.", "After one.", "Stop hook feedback:\nStill no report.", "After two."}
	if fmt.Sprintf("%q", got) != fmt.Sprintf("%q", want) {
		t.Errorf("replies and feedback %q; want %q", got, want)
	}
	b, _ := os.ReadFile(log)
	inputs := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(inputs) != 3 {
		t.Fatalf("the hook ran %d times; want 3: %q", len(inputs), inputs)
	}
	for i, in := range inputs {
		var input map[string]any
		if err := json.Unmarshal([]byte(in), &input); err != nil {
			t.Fatalf("hook input %q: %v", in, err)
		}
		if input["hook_event_name"] != "Stop" || input["session_id"] != sessionID || input["stop_hook_active"] != (i > 0) {
			t.Errorf("hook input %d: %v", i, input)
		}
	}
	var meta int
	for _, line := range s.transcript(sessionID) {
		if line["isMeta"] == true && strings.HasPrefix(firstText(line), "Stop hook feedback:") {
			meta++
		}
	}
	if meta != 2 {
		t.Errorf("%d Stop hook feedback lines with isMeta in the transcript; want 2", meta)
	}
}

func TestAwaitEOFGoesOnWhenStdinCloses(t *testing.T) {
	s := withStopHook(t, `true`, `{"fake":"await_message"}`, successResult, `{"fake":"await_eof"}`,
		textReply("After the close."), `{"fake":"exit","code":4}`)
	s.message(first, "Fix it.")
	s.until(is("result", ""))
	s.message(second, "Not delivered.")
	s.stdin.Close()
	events := s.until(is("assistant", ""))
	if text := firstText(events[len(events)-1]); text != "After the close." {
		t.Errorf("reply %q", text)
	}
	if code := s.end(); code != 4 {
		t.Errorf("exit %d; want 4", code)
	}
}

func TestAStopHookThatAlwaysRefusesEndsTheHarness(t *testing.T) {
	s := withStopHook(t, `echo '{"decision":"block","reason":"No."}'`,
		`{"fake":"await_message"}`, `{"fake":"stop"}`, successResult)
	s.message(first, "Fix it.")
	if code := s.end(); code != 3 || !strings.Contains(s.stderr.String(), "the Stop hook refused 10 times") {
		t.Fatalf("exit %d, stderr %q; want 3 and the reason", code, s.stderr.String())
	}
}

func TestAStopHookThatFailsAllowsTheStop(t *testing.T) {
	s := withStopHook(t, `echo broken >&2; exit 1`, `{"fake":"await_message"}`, `{"fake":"stop"}`, successResult)
	s.message(first, "Fix it.")
	for _, e := range s.until(is("result", "")) {
		if e["isSynthetic"] == true {
			t.Errorf("feedback for a hook that failed: %v", e)
		}
	}
	s.end()
}

func TestTheHookStepRunsTheHooksOfOneEventAsForASubagent(t *testing.T) {
	dir := t.TempDir()
	keep := func(name string) map[string]any {
		return map[string]any{"type": "command", "command": "cat >> " + filepath.Join(dir, name) + "; echo >> " +
			filepath.Join(dir, name)}
	}
	settings, _ := json.Marshal(map[string]any{"hooks": map[string]any{
		"PreToolUse": []any{
			map[string]any{"matcher": "Agent", "hooks": []any{keep("agent")}},
			map[string]any{"matcher": "Bash", "hooks": []any{keep("bash")}}},
		"SubagentStart": []any{map[string]any{"hooks": []any{keep("start"),
			map[string]any{"type": "command", "command": "echo broken >&2; exit 1"}}}},
	}})
	path, script := filepath.Join(dir, "settings.json"), filepath.Join(dir, "script.jsonl")
	lines := []string{`{"fake":"await_message"}`,
		`{"fake":"hook","event":"PreToolUse","input":{"tool_name":"Agent","tool_use_id":"toolu_1","tool_input":{"description":"T2 verifier: x"}}}`,
		`{"fake":"hook","event":"SubagentStart","input":{"agent_id":"a1","agent_type":"general-purpose"}}`,
		`{"fake":"hook","event":"SubagentStop","input":{"agent_id":"a1"}}`, successResult}
	for file, text := range map[string]string{path: string(settings), script: strings.Join(lines, "\n") + "\n"} {
		if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("FAKE_HARNESS_SCRIPT", script)
	s := start(t, "", t.TempDir(), "--session-id", sessionID, "--settings", path)
	s.message(first, "Fix it.")
	s.until(is("result", ""))
	if code := s.end(); code != 0 {
		t.Fatalf("exit %d; stderr %q", code, s.stderr.String())
	}

	for name, want := range map[string]map[string]any{
		"agent": {"hook_event_name": "PreToolUse", "tool_name": "Agent", "tool_use_id": "toolu_1",
			"tool_input": map[string]any{"description": "T2 verifier: x"}},
		"start": {"hook_event_name": "SubagentStart", "agent_id": "a1", "agent_type": "general-purpose"},
	} {
		b, _ := os.ReadFile(filepath.Join(dir, name))
		var got map[string]any
		if err := json.Unmarshal(b, &got); err != nil {
			t.Errorf("the hook %s got the input %q, want one JSON object", name, b)
			continue
		}
		want["session_id"] = sessionID
		for key, value := range want {
			if !reflect.DeepEqual(got[key], value) {
				t.Errorf("the hook %s got %s %v, want %v", name, key, got[key], value)
			}
		}
	}
	if b, err := os.ReadFile(filepath.Join(dir, "bash")); err == nil {
		t.Errorf("the hook with the matcher Bash ran for the tool Agent: %s", b)
	}
}

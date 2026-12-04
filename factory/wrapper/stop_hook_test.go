package wrapper_test

import (
	"cmp"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
	"github.com/solidtrace/factory/internal/factorytest"
	"github.com/solidtrace/factory/wrapper"
)

// stopStep ends the agent's turn: the harness runs the wrapper's Stop
// hook, and after the n-th refusal it plays replies[n] (the last one again
// after more refusals).
func stopStep(replies ...[]string) string {
	var rs [][]json.RawMessage
	for _, r := range replies {
		var lines []json.RawMessage
		for _, l := range r {
			lines = append(lines, json.RawMessage(l))
		}
		rs = append(rs, lines)
	}
	b, _ := json.Marshal(map[string]any{"fake": "stop", "replies": rs})
	return string(b)
}

// feedback is the Stop hook feedback that the agent got, from the Run's
// transcript as SolidTrace stores it: one text for each refusal.
func feedback(t *testing.T, env *factorytest.Env) []string {
	t.Helper()
	session := firstToken(t, env).AgentSessionIDs[0]
	var texts []string
	for _, line := range strings.Split(string(env.SolidTrace.Stored(session, session+".jsonl")), "\n") {
		var l struct {
			IsMeta  bool `json:"isMeta"`
			Message struct {
				Content []struct{ Text string } `json:"content"`
			} `json:"message"`
		}
		if json.Unmarshal([]byte(line), &l) == nil && l.IsMeta && len(l.Message.Content) > 0 {
			texts = append(texts, strings.TrimPrefix(l.Message.Content[0].Text, "Stop hook feedback:\n"))
		}
	}
	return texts
}

// kindsOf names each refusal: "background tasks", "no report" or "tasks in
// progress".
func kindsOf(t *testing.T, texts []string) []string {
	t.Helper()
	var kinds []string
	for _, text := range texts {
		switch {
		case strings.Contains(text, "in progress in your task list"):
			kinds = append(kinds, "tasks in progress")
		case strings.Contains(text, "background task"):
			kinds = append(kinds, "background tasks")
		case strings.Contains(text, "solidtrace report"):
			kinds = append(kinds, "no report")
		default:
			t.Errorf("a refusal that is not one of the checks: %q", text)
		}
	}
	return kinds
}

func TestNoReportIsRefusedTwoTimesAndThenTheRunFailsWithTheReasonNoReport(t *testing.T) {
	cases := []struct {
		name    string
		replies [][]string
		state   string
		reason  string
		refused []string
	}{
		{"the agent never reports", [][]string{{reply}},
			dispatcherapi.StateFailed, "no report", []string{"no report", "no report"}},
		{"the agent reports after the first refusal", [][]string{{reportStep("--outcome", "done", "--summary", "Fixed"), reply}},
			dispatcherapi.StateDone, "", []string{"no report"}},
		{"the agent reports after the second refusal", [][]string{{reply}, {reportStep("--outcome", "done", "--summary", "Fixed"), reply}},
			dispatcherapi.StateDone, "", []string{"no report", "no report"}},
		{"the agent reports after the third stop", [][]string{{reply}, {reply}, {reportStep("--outcome", "done", "--summary", "Late")}},
			dispatcherapi.StateFailed, "no report", []string{"no report", "no report"}},
		{"a report that the Dispatcher refuses is no report", [][]string{{reportStep("--outcome", "done"), reply}},
			dispatcherapi.StateFailed, "no report", []string{"no report", "no report"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			env, ana := newEnv(t)
			env.Runner.Agent(takeTask, initLine(t), reply, stopStep(c.replies...), result, waitForEnd)

			id := start(t, env, ana, "Fix the cart")
			run := waitFor(t, env, ana, id, c.state)

			if run.Reason != c.reason {
				t.Errorf("reason %q, want %q", run.Reason, c.reason)
			}
			if got := kindsOf(t, feedback(t, env)); strings.Join(got, ", ") != strings.Join(c.refused, ", ") {
				t.Errorf("refusals %q, want %q", got, c.refused)
			}
			if c.state == dispatcherapi.StateFailed {
				if e := onlyExecution(t, run); e.EndReason != dispatcherapi.EndNoReport {
					t.Errorf("end reason %q", e.EndReason)
				}
			}
		})
	}
}

func TestAReportStopsAtOnceWithNoRefusal(t *testing.T) {
	env, ana := newEnv(t)
	env.Runner.Agent(takeTask, initLine(t), reportStep("--outcome", "done", "--summary", "Fixed"), reply,
		stopStep(), result, waitForEnd)

	id := start(t, env, ana, "Fix the cart")
	waitFor(t, env, ana, id, dispatcherapi.StateDone)

	if got := feedback(t, env); len(got) != 0 {
		t.Errorf("refusals %q, want none", got)
	}
}

func TestBackgroundTasksThatStillRunRefuseOneTimeInATurnAndThatRefusalIsNotANoReportRefusal(t *testing.T) {
	report := reportStep("--outcome", "done", "--summary", "Fixed")
	cases := []struct {
		name    string
		before  []string
		replies [][]string
		state   string
		refused []string
	}{
		{"with a report: one refusal, then the stop", []string{backgroundTasks(2), report}, nil,
			dispatcherapi.StateDone, []string{"background tasks"}},
		{"with a report, a subagent that runs too: one refusal, then the stop",
			[]string{background(subagent("a1")), report}, nil, dispatcherapi.StateDone, []string{"background tasks"}},
		{"with no report and only a command of the agent: one refusal for the tasks, then two for no report",
			[]string{backgroundTasks(1)}, [][]string{{reply}},
			dispatcherapi.StateFailed, []string{"background tasks", "no report", "no report"}},
		{"the agent reports after the refusal for the tasks", []string{backgroundTasks(1)}, [][]string{{report, reply}},
			dispatcherapi.StateDone, []string{"background tasks"}},
		{"the tasks end before the stop", []string{backgroundTasks(1), backgroundTasks(0), report}, nil,
			dispatcherapi.StateDone, nil},
		{"the tasks end after the refusal, and the agent reports late", []string{backgroundTasks(3)},
			[][]string{{backgroundTasks(0), reply}, {reply}, {report, reply}},
			dispatcherapi.StateDone, []string{"background tasks", "no report", "no report"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			env, ana := newEnv(t)
			lines := append(append([]string{takeTask, initLine(t)}, c.before...), reply, stopStep(c.replies...), result, waitForEnd)
			env.Runner.Agent(lines...)

			id := start(t, env, ana, "Fix the cart")
			run := waitFor(t, env, ana, id, c.state)

			texts := feedback(t, env)
			if got := kindsOf(t, texts); strings.Join(got, ", ") != strings.Join(c.refused, ", ") {
				t.Errorf("refusals %q, want %q", got, c.refused)
			}
			if c.state == dispatcherapi.StateFailed && run.Reason != "no report" {
				t.Errorf("reason %q", run.Reason)
			}
		})
	}
}

func TestTheRefusalForBackgroundTasksNamesHowManyRun(t *testing.T) {
	env, ana := newEnv(t)
	env.Runner.Agent(takeTask, initLine(t), backgroundTasks(3), reportStep("--outcome", "done", "--summary", "Fixed"),
		reply, stopStep(), result, waitForEnd)

	id := start(t, env, ana, "Fix the cart")
	waitFor(t, env, ana, id, dispatcherapi.StateDone)

	texts := feedback(t, env)
	if len(texts) != 1 || !strings.HasPrefix(texts[0], "3 background tasks still run.") {
		t.Errorf("refusals %q", texts)
	}
}

// A new turn can refuse again for background tasks: here a turn that the
// harness starts by itself after the first result, while the wrapper ends.
func TestANewTurnRefusesAgainForBackgroundTasks(t *testing.T) {
	env, ana := newEnv(t)
	env.Runner.Agent(takeTask, initLine(t), backgroundTasks(1), reportStep("--outcome", "done", "--summary", "Fixed"),
		reply, stopStep(), result,
		`{"fake":"await_eof"}`, initLine(t), reply, stopStep(), result)

	id := start(t, env, ana, "Fix the cart")
	waitFor(t, env, ana, id, dispatcherapi.StateDone)

	if got := kindsOf(t, feedback(t, env)); strings.Join(got, ", ") != "background tasks, background tasks" {
		t.Errorf("refusals %q, want one for each turn", got)
	}
}

// A hook that has no run state allows the stop and refuses nothing: with
// no file, a refusal could not be counted, and so never end. The outcome
// still comes only from the report.
func TestTheStopHookAllowsTheStopWhenItHasNoRunState(t *testing.T) {
	dir := t.TempDir()
	broken := filepath.Join(dir, "broken.json")
	if err := os.WriteFile(broken, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name, path string
		code       int
	}{
		{"no environment variable", "", 0},
		{"no file", filepath.Join(dir, "absent.json"), 1},
		{"a file that is not a run state", broken, 1},
		{"a folder", dir, 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var stdout, stderr strings.Builder
			code := wrapper.StopHook(strings.NewReader(`{"hook_event_name":"Stop"}`), &stdout, &stderr,
				func(name string) string {
					if name == wrapper.EnvRunState {
						return c.path
					}
					return ""
				})
			if code != c.code || stdout.Len() != 0 || !strings.Contains(stderr.String(), "allowed") {
				t.Errorf("exit %d, stdout %q, stderr %q; want exit %d, no decision and the reason", code, stdout.String(),
					stderr.String(), c.code)
			}
		})
	}
	if b, _ := os.ReadFile(broken); string(b) != "{not json" {
		t.Errorf("the hook changed a file that is not a run state: %q", b)
	}
}

func TestTheRunStateFileIsOutsideTheCheckout(t *testing.T) {
	env, ana := newEnv(t)
	kept := filepath.Join(t.TempDir(), "state-path")
	env.Runner.Agent(takeTask, initLine(t),
		shell(`printf '%s\n%s\n' "$SOLIDTRACE_RUN_STATE" "$(pwd -P)" > `+kept),
		reportStep("--outcome", "done", "--summary", "Fixed"), reply, stopStep(), result, waitForEnd)

	id := start(t, env, ana, "Fix the cart")
	run := waitFor(t, env, ana, id, dispatcherapi.StateDone)

	b, err := os.ReadFile(kept)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(lines) != 2 || !filepath.IsAbs(lines[0]) {
		t.Fatalf("the agent got the state file path %q", b)
	}
	state, cwd := lines[0], lines[1]
	workspace, _ := filepath.EvalSymlinks(env.Runner.Workspace(onlyExecution(t, run).ID))
	for _, dir := range []string{cwd, workspace, env.Runner.Workspace(onlyExecution(t, run).ID)} {
		if dir != "" && (state == dir || strings.HasPrefix(state, dir+"/")) {
			t.Errorf("the state file %s is in %s", state, dir)
		}
	}
}

// The agent can lock the run state file. A lock that it holds does not
// hold the report's answer for long, and the Execution still ends at a
// stop.
func TestALockOnTheRunStateDoesNotHoldTheEndOfTheExecution(t *testing.T) {
	env, ana := newEnv(t)
	ben := env.Member("Ben")
	dir := t.TempDir()
	kept, locked := filepath.Join(dir, "state-path"), filepath.Join(dir, "locked")
	env.Runner.Agent(takeTask, initLine(t),
		shell(`printf '%s' "$SOLIDTRACE_RUN_STATE" > `+kept+`; while [ ! -e `+locked+` ]; do sleep 0.01; done`),
		reportStep("--outcome", "done", "--summary", "Fixed"), inToolCall, interrupted, thenEOF)
	id := start(t, env, ana, "Fix the cart")

	// The test holds the lock (as the agent's own process could), until
	// the test ends: the cgroup kill does not free it.
	deadline := time.Now().Add(30 * time.Second)
	var path []byte
	for len(path) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("the agent did not give the run state path in 30 s")
		}
		time.Sleep(10 * time.Millisecond)
		path, _ = os.ReadFile(kept)
	}
	f, err := os.OpenFile(string(path), os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(locked, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	waitForEvent(t, env, id, "report")
	if got := ben.CLI("stop", "--dispatcher", env.URL(), id); got.Code != 0 {
		t.Fatalf("solidtrace stop: exit %d: %s", got.Code, got.Stderr)
	}
	run := waitFor(t, env, ana, id, dispatcherapi.StateStopped)
	if e := onlyExecution(t, run); e.EndReason != dispatcherapi.EndStopped || e.ExitCode == nil ||
		*e.ExitCode != interruptedCode {
		t.Errorf("the end reason is %q and the exit code %v; want %q and the interrupt's code %d", e.EndReason,
			e.ExitCode, dispatcherapi.EndStopped, interruptedCode)
	}
}

// taskStep is a step that runs 'solidtrace task' with args.
func taskStep(args ...string) string {
	b, _ := json.Marshal(map[string]any{"fake": "run", "args": append([]string{"solidtrace", "task"}, args...)})
	return string(b)
}

func TestADoneReportWithAnAgentTaskInProgressIsRefusedOneTimeForEachReport(t *testing.T) {
	report := reportStep("--outcome", "done", "--summary", "Fixed")
	started := taskStep("add", "Write the tests", "--start")
	cases := []struct {
		name    string
		before  []string
		replies [][]string
		state   string
		refused []string
	}{
		{"the agent stops again: one refusal", []string{started, report}, nil,
			dispatcherapi.StateDone, []string{"tasks in progress"}},
		{"the agent ends the task after the refusal", []string{started, report}, [][]string{{taskStep("done", "t1"), reply}},
			dispatcherapi.StateDone, []string{"tasks in progress"}},
		{"the agent reports done again: one more refusal", []string{started, report}, [][]string{{report, reply}, {reply}},
			dispatcherapi.StateDone, []string{"tasks in progress", "tasks in progress"}},
		{"the task is done before the report", []string{started, taskStep("done", "t1"), report}, nil,
			dispatcherapi.StateDone, nil},
		{"a task that is queued only", []string{taskStep("add", "Write the tests"), report}, nil,
			dispatcherapi.StateDone, nil},
		{"needs a person", []string{started,
			reportStep("--outcome", "needs-a-person", "--summary", "Two fixes", "--question", "Which one?")}, nil,
			dispatcherapi.StateWaitingOnPerson, nil},
		{"failed", []string{started, reportStep("--outcome", "failed", "--summary", "No fix")}, nil,
			dispatcherapi.StateFailed, nil},
		{"done, then failed", []string{started, report, reportStep("--outcome", "failed", "--summary", "No fix")}, nil,
			dispatcherapi.StateFailed, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			env, ana := newEnv(t)
			lines := append(append([]string{takeTask, initLine(t)}, c.before...), reply, stopStep(c.replies...), result, waitForEnd)
			env.Runner.Agent(lines...)

			id := start(t, env, ana, "Fix the cart")
			waitFor(t, env, ana, id, c.state)

			texts := feedback(t, env)
			if got := kindsOf(t, texts); strings.Join(got, ", ") != strings.Join(c.refused, ", ") {
				t.Errorf("refusals %q, want %q", got, c.refused)
			}
			if len(c.refused) > 0 && len(texts) > 0 && !strings.Contains(texts[0], "t1 Write the tests") {
				t.Errorf("the refusal does not name the task: %q", texts[0])
			}
		})
	}
}

// The hook names at most 3 Agent tasks, and allows the stop when it cannot
// read the list.
func TestTheStopHookReadsTheAgentTasksOfItsInput(t *testing.T) {
	const session = "6f1c2a7e-3b4d-4e5f-8a9b-0c1d2e3f4a5b"
	task := func(n int, state string) string {
		return fmt.Sprintf(`{"id":"t%d","title":"Step %d","state":%q,"added_at":"2026-12-02T09:00:00Z"}`, n, n, state)
	}
	list := func(tasks ...string) string {
		return fmt.Sprintf(`{"version":1,"next":%d,"tasks":[%s]}`+"\n", len(tasks)+1, strings.Join(tasks, ","))
	}
	five := list(task(1, "in_progress"), task(2, "done"), task(3, "in_progress"), task(4, "in_progress"),
		task(5, "in_progress"))
	inProgress := func(p string) error { return os.WriteFile(p, []byte(list(task(1, "in_progress"))), 0o600) }
	cases := []struct {
		name string
		file func(path string) error
		want string
		// session is the session_id of the input ("" is the session), and
		// relative makes the transcript_path relative to the hook's cwd.
		session  string
		relative bool
	}{
		{"no list", func(string) error { return nil }, "", "", false},
		{"no task in progress", func(p string) error { return os.WriteFile(p, []byte(list(task(1, "done"))), 0o600) }, "", "", false},
		{"a list that is not JSON", func(p string) error { return os.WriteFile(p, []byte("{not json"), 0o600) }, "", "", false},
		{"a list of another version", func(p string) error {
			return os.WriteFile(p, []byte(strings.Replace(list(task(1, "in_progress")), `"version":1`, `"version":2`, 1)), 0o600)
		}, "", "", false},
		{"a list over 64 KiB", func(p string) error {
			return os.WriteFile(p, []byte(list(task(1, "in_progress"))+strings.Repeat(" ", 64<<10)), 0o600)
		}, "", "", false},
		{"a symbolic link to a list", func(p string) error {
			target := filepath.Join(filepath.Dir(p), "other.json")
			if err := os.WriteFile(target, []byte(list(task(1, "in_progress"))), 0o600); err != nil {
				return err
			}
			return os.Symlink(target, p)
		}, "", "", false},
		{"four tasks in progress", func(p string) error { return os.WriteFile(p, []byte(five), 0o600) },
			"You reported done, but 4 Agent tasks are in progress in your task list: t1 Step 1; t3 Step 3; t4 Step 4; " +
				"and 1 more. Run 'solidtrace task done ID' for each task that is finished, and 'solidtrace task drop ID' " +
				"for each task that is not needed. If work remains, do it and report again.", "", false},
		{"a session_id with a path part", inProgress, "", "../x", false},
		{"a relative transcript_path", inProgress, "", "", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			id := cmp.Or(c.session, session)
			transcript := filepath.Join(dir, "projects", "-repo", session+".jsonl")
			tasks := filepath.Join(filepath.Dir(transcript), id, "solidtrace", "tasks.json")
			if err := os.MkdirAll(filepath.Dir(tasks), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := c.file(tasks); err != nil {
				t.Fatal(err)
			}
			state := filepath.Join(dir, "run-state.json")
			if err := os.WriteFile(state, []byte(`{"reports":1,"report_done":true}`), 0o600); err != nil {
				t.Fatal(err)
			}
			if c.relative {
				t.Chdir(dir)
				transcript, _ = filepath.Rel(dir, transcript)
			}
			input, _ := json.Marshal(map[string]any{"session_id": id, "transcript_path": transcript,
				"hook_event_name": "Stop"})
			stop := func() string {
				var stdout, stderr strings.Builder
				code := wrapper.StopHook(strings.NewReader(string(input)), &stdout, &stderr, func(name string) string {
					if name == wrapper.EnvRunState {
						return state
					}
					return ""
				})
				if code != 0 {
					t.Fatalf("exit %d: %s", code, stderr.String())
				}
				var decision struct{ Decision, Reason string }
				if stdout.Len() > 0 {
					if err := json.Unmarshal([]byte(stdout.String()), &decision); err != nil {
						t.Fatalf("stdout %q: %v", stdout.String(), err)
					}
				}
				return decision.Reason
			}

			if got := stop(); got != c.want {
				t.Errorf("the first stop: %q, want %q", got, c.want)
			}
			if got := stop(); got != "" {
				t.Errorf("the second stop after the same report: %q, want it allowed", got)
			}
		})
	}
}

package wrapper

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/solidtrace/cli/agenttask"
)

// The Stop hook. The wrapper installs it in the harness (a --settings
// file outside the checkout), and Claude Code runs it each time that the
// agent ends its turn. The hook is the wrapper's own program with the
// argument StopHookCommand. It reads the run state file, which the
// wrapper and the hook share, and refuses the stop or allows it. Its
// checks, in order:
//
//  1. The agent owes a report (no report, or a message delivered after
//     the last report), and agent work runs (background subagents): allow
//     the stop. It is a wait, not a refusal and not a "no report" stop.
//     When the agent work ends, Claude Code starts a turn by itself with
//     its notification. The wrapper waits notificationTurnWait for that
//     turn, and ends the Execution when none starts (agentWait).
//  2. A message arrived after the last report: refuse, one time for each
//     new message (R6).
//  3. Background tasks still run, such as a command that the agent or a
//     subagent started: refuse one time in a turn.
//  4. No report: refuse. After maxNoReportRefusals such refusals the hook
//     allows the stop, and the wrapper ends the Execution with the reason
//     "no report" at the turn's result. A refusal of check 2 or 3 does not
//     count as a "no report" refusal.
//  5. The last report has the outcome done, and the Agent session's list
//     of Agent tasks has a task in progress: refuse, one time for each
//     report. The hook finds the list from its input (session_id and
//     transcript_path). With no list, or one that it cannot read, it
//     allows the stop.
//
// The run state file is not a secret and not a security boundary: the
// agent can write it. A hook that cannot read or write the file allows the
// stop. The outcome then still comes only from the report.

// EnvRunState names the run state file in the harness's environment: the
// Stop hook and the agent's solidtrace commands get its path from it.
const EnvRunState = "SOLIDTRACE_RUN_STATE"

// StopHookCommand is the argument of the wrapper's program that runs it
// as the Stop hook.
const StopHookCommand = "stop-hook"

// maxNoReportRefusals is how many times the hook refuses a stop with no
// report in an Execution.
const maxNoReportRefusals = 2

// messageAfterReport is the refusal of check 2 (R6).
const messageAfterReport = "a message arrived after your report; act on it and report again"

// stopHookTimeout is the Stop hook's limit in seconds, in the settings.
const stopHookTimeout = 30

// runState is the content of the run state file.
type runState struct {
	// The wrapper writes these. Turn is the count of results so far: the
	// current turn's number. BackgroundTasks is the count of background
	// tasks that run, from the last background_tasks_changed event, and
	// AgentWork the count of them that are agent work (countAgentWork).
	// Reports is the count of the reports that the Dispatcher took in
	// this Execution, and ReportDone tells that the last one has the
	// outcome done.
	Turn            int  `json:"turn"`
	BackgroundTasks int  `json:"background_tasks"`
	AgentWork       int  `json:"agent_work"`
	Reports         int  `json:"reports"`
	ReportDone      bool `json:"report_done"`
	// Delivered is the count of the wrapper's messages (the task among
	// them) whose replay echo came: only an echo with isReplay and a uuid
	// that the wrapper wrote, never an isSynthetic event. ReportDelivered
	// is the count that the last report sent.
	Delivered       int `json:"delivered"`
	ReportDelivered int `json:"report_delivered"`
	// The Stop hook writes these. BackgroundRefused is Turn + 1 of the
	// last refusal for background tasks (0: none yet). MessageRefused is
	// Delivered at the last refusal for a message after the report.
	// TasksRefused is Reports at the last refusal for Agent tasks in
	// progress.
	BackgroundRefused int `json:"background_refused"`
	NoReportRefusals  int `json:"no_report_refusals"`
	MessageRefused    int `json:"message_refused"`
	TasksRefused      int `json:"tasks_refused"`
}

// lockWait is the longest time that changeRunState waits for the lock.
// The agent can lock the file too: a lock that it holds must not hold the
// wrapper. A change that is not written only makes the hook allow a stop
// that it could refuse, or refuse a stop that it could allow.
const lockWait = 2 * time.Second

// lockWithin takes an exclusive lock on f, and waits at most wait for it.
func lockWithin(f *os.File, wait time.Duration) error {
	deadline := time.Now().Add(wait)
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			return err
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("another process holds the lock after %s", wait)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// changeRunState applies change to the run state file under an exclusive
// lock, and writes the file when the state changed. With create, an
// absent file is a zero state; without it, an absent file is an error.
func changeRunState(path string, create bool, change func(*runState)) error {
	flags := os.O_RDWR
	if create {
		flags |= os.O_CREATE
	}
	f, err := os.OpenFile(path, flags, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	// The lock goes with the close. The file is never replaced (a rename
	// would make a second inode, with a lock of its own).
	if err := lockWithin(f, lockWait); err != nil {
		return fmt.Errorf("lock %s: %w", path, err)
	}
	b, err := io.ReadAll(f)
	if err != nil {
		return err
	}
	var s runState
	if len(bytes.TrimSpace(b)) > 0 {
		if err := json.Unmarshal(b, &s); err != nil {
			return fmt.Errorf("%s is not a run state: %w", path, err)
		}
	}
	before := s
	change(&s)
	if s == before && len(b) > 0 {
		return nil
	}
	out, _ := json.Marshal(s)
	if err := f.Truncate(0); err != nil {
		return err
	}
	_, err = f.WriteAt(append(out, '\n'), 0)
	return err
}

// maxTasksNamed is how many Agent tasks in progress a refusal names.
const maxTasksNamed = 3

// stopDecision gives the reason to refuse the stop ("" allows it), and
// records the refusal in s. inProgress gives the Agent tasks in progress.
func stopDecision(s *runState, inProgress func() []agenttask.Task) string {
	messageAfter := s.Reports > 0 && s.Delivered > s.ReportDelivered
	if (s.Reports == 0 || messageAfter) && s.AgentWork > 0 {
		return ""
	}
	// One refusal for each new message: an agent that does not report
	// again does not loop on it.
	if messageAfter && s.MessageRefused != s.Delivered {
		s.MessageRefused = s.Delivered
		return messageAfterReport
	}
	if s.BackgroundTasks > 0 && s.BackgroundRefused != s.Turn+1 {
		s.BackgroundRefused = s.Turn + 1
		if s.BackgroundTasks == 1 {
			return "1 background task still runs. If your report depends on its result, wait for it and report again. " +
				"If not, stop it or stop now."
		}
		return fmt.Sprintf("%d background tasks still run. If your report depends on their result, wait for it and "+
			"report again. If not, stop them or stop now.", s.BackgroundTasks)
	}
	if s.Reports == 0 && s.NoReportRefusals < maxNoReportRefusals {
		s.NoReportRefusals++
		return fmt.Sprintf("You did not report. Before you stop, run: solidtrace report --outcome "+
			"done|needs-a-person|failed --summary \"<what you did, or why it failed>\" (with needs-a-person, also "+
			"--question \"<your question>\"). This is refusal %d of %d: after it, a stop with no report fails the Run "+
			"with the reason \"no report\".", s.NoReportRefusals, maxNoReportRefusals)
	}
	if s.ReportDone && s.TasksRefused != s.Reports {
		if tasks := inProgress(); len(tasks) > 0 {
			s.TasksRefused = s.Reports
			return tasksInProgress(tasks)
		}
	}
	return ""
}

// tasksInProgress is the refusal of check 5.
func tasksInProgress(tasks []agenttask.Task) string {
	var named []string
	for _, t := range tasks[:min(len(tasks), maxTasksNamed)] {
		named = append(named, t.ID+" "+t.Title)
	}
	list := strings.Join(named, "; ")
	if more := len(tasks) - maxTasksNamed; more > 0 {
		list += fmt.Sprintf("; and %d more", more)
	}
	count := "1 Agent task is"
	if len(tasks) > 1 {
		count = fmt.Sprintf("%d Agent tasks are", len(tasks))
	}
	return fmt.Sprintf("You reported done, but %s in progress in your task list: %s. Run 'solidtrace task done ID' "+
		"for each task that is finished, and 'solidtrace task drop ID' for each task that is not needed. If work "+
		"remains, do it and report again.", count, list)
}

// readTasksInProgress gives the Agent tasks in progress of the Agent session of
// the hook input: none when the list is absent or cannot be read.
func readTasksInProgress(input hookInput) []agenttask.Task {
	id := input.SessionID
	if id == "" || filepath.Base(id) != id || id == "." || id == ".." || !filepath.IsAbs(input.TranscriptPath) {
		return nil
	}
	list, err := agenttask.Read(agenttask.File(input.TranscriptPath, id))
	if err != nil {
		return nil
	}
	var tasks []agenttask.Task
	for _, t := range list.Tasks {
		if t.State == agenttask.InProgress {
			tasks = append(tasks, t)
		}
	}
	return tasks
}

// hookInput is what the Stop hook reads of its input.
type hookInput struct {
	SessionID      string `json:"session_id"`
	TranscriptPath string `json:"transcript_path"`
}

// StopHook is the Stop hook program. It reads the hook input on stdin,
// and writes the decision to refuse the stop on stdout. Exit code 1 (an
// error, which does not refuse the stop) when the run state file cannot
// be read or written.
func StopHook(stdin io.Reader, stdout, stderr io.Writer, getenv func(string) string) int {
	var input hookInput
	_ = json.NewDecoder(io.LimitReader(stdin, 1<<20)).Decode(&input)
	_, _ = io.Copy(io.Discard, io.LimitReader(stdin, 1<<20))
	path := getenv(EnvRunState)
	if path == "" {
		fmt.Fprintln(stderr, "wrapper stop-hook: "+EnvRunState+" is not set, so the stop is allowed")
		return 0
	}
	var reason string
	err := changeRunState(path, false, func(s *runState) {
		reason = stopDecision(s, func() []agenttask.Task { return readTasksInProgress(input) })
	})
	if err != nil {
		fmt.Fprintln(stderr, "wrapper stop-hook: the stop is allowed, because the run state is not available:", err)
		return 1
	}
	if reason == "" {
		return 0
	}
	_ = json.NewEncoder(stdout).Encode(map[string]string{"decision": "block", "reason": reason})
	return 0
}

// installStopHook writes the harness's settings (writeSettings) with the
// Stop hook, and a new run state file. Both are outside the checkout, in
// the Execution's directory (root's). The hook runs as the run user: it
// reads the settings (0440) and changes the run state file (0660), both
// root's in the run user's group. The run user cannot put another file in
// their place. The run state is not a secret, and the hook is the agent's
// own guard, so a change of it by the agent gives it nothing.
func (e *execution) installStopHook() error {
	program, err := ownProgram()
	if err != nil {
		return fmt.Errorf("find the wrapper's program for the Stop hook: %w", err)
	}
	hooks := map[string]any{"Stop": []any{map[string]any{"hooks": []any{map[string]any{"type": "command",
		"command": shellQuote(program) + " " + StopHookCommand, "timeout": stopHookTimeout}}}}}
	if err := e.writeSettings(hooks); err != nil {
		return err
	}
	if err := os.Remove(e.cfg.runState()); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove the old run state: %w", err)
	}
	if err := changeRunState(e.cfg.runState(), true, func(*runState) {}); err != nil {
		return fmt.Errorf("write the run state: %w", err)
	}
	if err := e.runUser.share(e.cfg.runState(), 0o660); err != nil {
		return fmt.Errorf("write the run state: %w", err)
	}
	return nil
}

// writeSettings writes the harness's settings file: the hooks (nil for
// none), and the folder of the Factory memory. The file is root's, and
// the run user reads it (0440).
func (e *execution) writeSettings(hooks map[string]any) error {
	settings := map[string]any{"autoMemoryDirectory": e.cfg.memoryDir()}
	if hooks != nil {
		settings["hooks"] = hooks
	}
	b, _ := json.Marshal(settings)
	// The file of the Execution before (a take-over) is 0440.
	if err := os.Remove(e.cfg.harnessSettings()); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("write the harness's settings: %w", err)
	}
	if err := os.WriteFile(e.cfg.harnessSettings(), b, 0o600); err != nil {
		return fmt.Errorf("write the harness's settings: %w", err)
	}
	if err := e.runUser.share(e.cfg.harnessSettings(), 0o440); err != nil {
		return fmt.Errorf("write the harness's settings: %w", err)
	}
	return nil
}

// setRunState changes the run state file. A failure is logged: the hook
// then allows a stop that it could refuse, and the outcome still comes
// from the report.
func (e *execution) setRunState(change func(*runState)) {
	if err := changeRunState(e.cfg.runState(), false, change); err != nil {
		fmt.Fprintln(e.log, "wrapper: the run state of the Stop hook:", err)
	}
}

// ownProgram is the absolute path of the program that runs: the name that
// started it (os.Args[0]), not the target of a link, so that a program
// with several names keeps this one.
func ownProgram() (string, error) {
	program := os.Args[0]
	if !strings.Contains(program, "/") {
		found, err := exec.LookPath(program)
		if err != nil {
			return "", err
		}
		program = found
	}
	return filepath.Abs(program)
}

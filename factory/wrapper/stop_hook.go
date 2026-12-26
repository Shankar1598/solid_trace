package wrapper

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/solidtrace/cli/agentsocket"
	"github.com/solidtrace/cli/agenttask"
	"github.com/solidtrace/cli/dispatcherapi"
)

const EnvRunState = "SOLIDTRACE_RUN_STATE"

const StopHookCommand = "stop-hook"

const maxNoReportRefusals = 2

const messageAfterReport = "a message arrived after your report; act on it and report again"

const stopHookTimeout = 30

const ticketsWait = 5 * time.Second

type runState struct {
	Turn            int  `json:"turn"`
	BackgroundTasks int  `json:"background_tasks"`
	AgentWork       int  `json:"agent_work"`
	Reports         int  `json:"reports"`
	ReportDone      bool `json:"report_done"`
	// Delivered is the count of the wrapper's messages (the task among
	// them) whose replay echo came: only an echo with isReplay and a uuid
	// that the wrapper wrote, never an isSynthetic event. ReportDelivered
	// is the count that the last report sent.
	Delivered         int `json:"delivered"`
	ReportDelivered   int `json:"report_delivered"`
	BackgroundRefused int `json:"background_refused"`
	NoReportRefusals  int `json:"no_report_refusals"`
	MessageRefused    int `json:"message_refused"`
	TasksRefused      int `json:"tasks_refused"`
	TicketsRefused    int `json:"tickets_refused"`
}

const lockWait = 2 * time.Second

var errLockHeld = errors.New("another process holds the lock")

func lockWithin(ctx context.Context, f *os.File) error {
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			return err
		}
		select {
		case <-ctx.Done():
			return errLockHeld
		case <-time.After(10 * time.Millisecond):
		}
	}
}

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
	ctx, cancel := context.WithTimeout(context.Background(), lockWait)
	defer cancel()
	if err := lockWithin(ctx, f); err != nil {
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

const maxNamed = 3

func (s runState) messageSinceReport() bool {
	return s.Reports > 0 && s.Delivered > s.ReportDelivered
}

// waitsForSubagents is true while the agent owes a report and its subagents run.
func (s runState) waitsForSubagents() bool {
	return (s.Reports == 0 || s.messageSinceReport()) && s.AgentWork > 0
}

func stopDecision(s *runState, inProgress func() []agenttask.Task) string {
	if s.waitsForSubagents() {
		return ""
	}
	if s.messageSinceReport() && s.MessageRefused != s.Delivered {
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

func tasksInProgress(tasks []agenttask.Task) string {
	named := make([]string, len(tasks))
	for i, t := range tasks {
		named[i] = t.ID + " " + t.Title
	}
	count := "1 Agent task is"
	if len(tasks) > 1 {
		count = fmt.Sprintf("%d Agent tasks are", len(tasks))
	}
	return fmt.Sprintf("You reported done, but %s in progress in your task list: %s. Run 'solidtrace task done ID' "+
		"for each task that is finished, and 'solidtrace task drop ID' for each task that is not needed. If work "+
		"remains, do it and report again.", count, nameList(named))
}

func nameList(items []string) string {
	list := strings.Join(items[:min(len(items), maxNamed)], "; ")
	if more := len(items) - maxNamed; more > 0 {
		list += fmt.Sprintf("; and %d more", more)
	}
	return list
}

// openBuildTickets gives the Run's Build tickets that are not done or dropped.
func openBuildTickets(socket string) ([]dispatcherapi.BuildTicket, error) {
	ctx, cancel := context.WithTimeout(context.Background(), ticketsWait)
	defer cancel()
	stages, err := agentsocket.Status(ctx, socket)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(stages.Tickets, func(t dispatcherapi.BuildTicket) bool {
		return t.Stage == dispatcherapi.TicketDone || t.Stage == dispatcherapi.TicketDropped
	}), nil
}

func ticketsOpen(tickets []dispatcherapi.BuildTicket) string {
	named := make([]string, len(tickets))
	for i, t := range tickets {
		named[i] = fmt.Sprintf("%s (%s)", t.ID, t.Stage)
	}
	count := "1 Build ticket is"
	if len(tickets) > 1 {
		count = fmt.Sprintf("%d Build tickets are", len(tickets))
	}
	return fmt.Sprintf("You reported done, but %s not done or dropped: %s. Finish each ticket and report again, or "+
		"run 'solidtrace ticket ID drop' for a ticket that is not needed.", count, nameList(named))
}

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

type hookInput struct {
	SessionID      string `json:"session_id"`
	TranscriptPath string `json:"transcript_path"`
}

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
	var ticketsOfReport int // the report whose Build tickets to read, or 0
	err := changeRunState(path, false, func(s *runState) {
		reason = stopDecision(s, func() []agenttask.Task { return readTasksInProgress(input) })
		if reason == "" && !s.waitsForSubagents() && s.ReportDone && s.TicketsRefused != s.Reports {
			ticketsOfReport = s.Reports
		}
	})
	// The read is outside the lock: the wrapper waits only lockWait for it.
	if err == nil && ticketsOfReport > 0 {
		open, readErr := openBuildTickets(getenv(agentsocket.Env))
		if readErr != nil {
			fmt.Fprintln(stderr, "wrapper stop-hook: the stop is allowed, because the Build tickets are not available:",
				readErr)
		} else if len(open) > 0 {
			reason = ticketsOpen(open)
			err = changeRunState(path, false, func(s *runState) { s.TicketsRefused = ticketsOfReport })
		}
	}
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

// installStopHook writes the harness's settings with the Stop hook and the
// hooks that record the subagents, and starts the run state of the Stop hook.
func (e *execution) installStopHook() error {
	program, err := ownProgram()
	if err != nil {
		return fmt.Errorf("find the wrapper's program for the Stop hook and the subagent hooks: %w", err)
	}
	hooks := map[string]any{"Stop": []any{map[string]any{"hooks": []any{map[string]any{"type": "command",
		"command": shellQuote(program) + " " + StopHookCommand, "timeout": stopHookTimeout}}}}}
	addSubagentHooks(hooks, program)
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

func (e *execution) writeSettings(hooks map[string]any) error {
	settings := map[string]any{"autoMemoryDirectory": e.cfg.memoryDir()}
	if hooks != nil {
		settings["hooks"] = hooks
	}
	b, _ := json.Marshal(settings)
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

func (e *execution) setRunState(change func(*runState)) {
	if err := changeRunState(e.cfg.runState(), false, change); err != nil {
		fmt.Fprintln(e.log, "wrapper: the run state of the Stop hook:", err)
	}
}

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

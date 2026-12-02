package command

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/solidtrace/cli/capture"
)

// The states of an Agent task.
const (
	taskQueued     = "queued"
	taskInProgress = "in_progress"
	taskDone       = "done"
	taskDropped    = "dropped"
)

const (
	maxTaskTitle = 200
	// taskFileLimit is the most bytes of tasks.json.
	taskFileLimit = 64 << 10
)

// taskList is tasks.json, the Agent tasks of one Agent session. The file is
// compact JSON on one line with a newline at the end, so that EventStore can
// read all of it as one raw line.
type taskList struct {
	Version int `json:"version"`
	// Next is the number of the next task.
	Next  int         `json:"next"`
	Tasks []agentTask `json:"tasks"`
}

type agentTask struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	State     string    `json:"state"`
	AddedAt   time.Time `json:"added_at"`
	StartedAt time.Time `json:"started_at,omitzero"`
	EndedAt   time.Time `json:"ended_at,omitzero"`
}

func (t agentTask) String() string { return t.ID + " " + t.State + " " + t.Title }

func taskCommand(args []string, env Env) int {
	if len(args) > 0 {
		switch args[0] {
		case "add":
			return taskAdd(args[1:], env)
		case "start":
			return taskMove("start", taskInProgress, args[1:], env)
		case "done":
			return taskMove("done", taskDone, args[1:], env)
		case "drop":
			return taskMove("drop", taskDropped, args[1:], env)
		case "list":
			return taskListing(args[1:], env)
		}
	}
	fmt.Fprintln(env.Stderr, "solidtrace task: give add, start, done, drop or list")
	return 2
}

func taskAdd(args []string, env Env) int {
	flags := flag.NewFlagSet("task add", flag.ContinueOnError)
	flags.SetOutput(env.Stderr)
	session := sessionFlag(flags)
	start := flags.Bool("start", false, "start the task")
	positional, ok := parseInterspersed(flags, args)
	if !ok {
		return 2
	}
	if len(positional) != 1 {
		fmt.Fprintln(env.Stderr, "solidtrace task add: give one title in quotes: task add TITLE [--start] [--session ID]")
		return 2
	}
	title, err := taskTitle(positional[0])
	if err != nil {
		fmt.Fprintf(env.Stderr, "solidtrace task add: %v\n", err)
		return 1
	}
	return changeTasks("task add", *session, env, func(l *taskList, now time.Time) (*agentTask, bool, error) {
		t, changed := l.add(title, now)
		if *start && t.move(taskInProgress, now) {
			changed = true
		}
		return t, changed, nil
	})
}

func taskMove(verb, state string, args []string, env Env) int {
	flags := flag.NewFlagSet("task "+verb, flag.ContinueOnError)
	flags.SetOutput(env.Stderr)
	session := sessionFlag(flags)
	positional, ok := parseInterspersed(flags, args)
	if !ok {
		return 2
	}
	if len(positional) != 1 {
		fmt.Fprintf(env.Stderr, "solidtrace task %s: give one task: task %s ID [--session ID]\n", verb, verb)
		return 2
	}
	return changeTasks("task "+verb, *session, env, func(l *taskList, now time.Time) (*agentTask, bool, error) {
		for i := range l.Tasks {
			if t := &l.Tasks[i]; t.ID == positional[0] {
				return t, t.move(state, now), nil
			}
		}
		return nil, false, fmt.Errorf("no task %q: solidtrace task list gives the ids", positional[0])
	})
}

func taskListing(args []string, env Env) int {
	flags := flag.NewFlagSet("task list", flag.ContinueOnError)
	flags.SetOutput(env.Stderr)
	session := sessionFlag(flags)
	asJSON := flags.Bool("json", false, "print the list as JSON")
	positional, ok := parseInterspersed(flags, args)
	if !ok {
		return 2
	}
	if len(positional) > 0 {
		fmt.Fprintln(env.Stderr, "solidtrace task list: it takes no argument: task list [--json] [--session ID]")
		return 2
	}
	transcript, sessionID, err := taskSession(*session, env)
	var list taskList
	if err == nil {
		list, err = readTasks(taskFile(transcript, sessionID))
	}
	if err != nil {
		fmt.Fprintf(env.Stderr, "solidtrace task list: %v\n", err)
		return 1
	}
	if *asJSON {
		return printJSON(env, "task list", list)
	}
	if len(list.Tasks) == 0 {
		fmt.Fprintln(env.Stdout, "no tasks")
	}
	for _, t := range list.Tasks {
		fmt.Fprintln(env.Stdout, t)
	}
	return 0
}

// taskSession is the Agent session of a task command and its transcript.
func taskSession(flagValue string, env Env) (transcript, sessionID string, err error) {
	sessionID, ok := agentSessionID(flagValue, env)
	if !ok {
		return "", "", errors.New(noAgentSession)
	}
	transcript, err = newestTranscript(env.ClaudeProjectsDir, sessionID)
	return transcript, sessionID, err
}

func taskFile(transcript, sessionID string) string {
	return filepath.Join(filepath.Dir(transcript), sessionID, capture.WrittenWholeFolder, "tasks.json")
}

// changeTasks runs change on the list of the Agent session, and writes the
// list when change changed it. Then it prints the task and, outside a Run,
// starts the background capture. In a Run, the wrapper uploads the file.
func changeTasks(verb, session string, env Env, change func(*taskList, time.Time) (*agentTask, bool, error)) int {
	fail := func(err error) int {
		fmt.Fprintf(env.Stderr, "solidtrace %s: %v\n", verb, err)
		return 1
	}
	transcript, sessionID, err := taskSession(session, env)
	if err != nil {
		return fail(err)
	}
	projectFolder, path := filepath.Dir(transcript), taskFile(transcript, sessionID)
	if err := makeFolders(projectFolder, filepath.Dir(path)); err != nil {
		return fail(err)
	}
	// The lock is on the folder: a lock file in it would upload with the
	// Agent session.
	unlock, err := lockFolder(filepath.Dir(path))
	if err != nil {
		return fail(err)
	}
	defer unlock()
	list, err := readTasks(path)
	if err != nil {
		return fail(err)
	}
	task, changed, err := change(&list, env.Now().UTC().Truncate(time.Millisecond))
	if err != nil {
		return fail(err)
	}
	if changed {
		data, err := json.Marshal(list)
		if err != nil {
			return fail(err)
		}
		data = append(data, '\n')
		if len(data) > taskFileLimit {
			return fail(fmt.Errorf("%s would be %d bytes, and the limit is %d: nothing changed", path, len(data), taskFileLimit))
		}
		if err := writeWhole(projectFolder, path, data); err != nil {
			return fail(err)
		}
		if env.AgentSocket == "" {
			captureTasks(env, sessionID, transcript)
		}
	}
	fmt.Fprintln(env.Stdout, task)
	return 0
}

// captureTasks starts the background capture of the Agent session. The input
// names no hook event: PostToolUse does not wait for a capture that runs now,
// Stop waits for the end of the turn, SessionStart is a sweep, and SessionEnd
// sends files that can still change.
func captureTasks(env Env, sessionID, transcript string) {
	cwd := env.Dir
	if cwd == "" {
		cwd, _ = os.Getwd()
	}
	if err := detachCapture(env, capture.Input{SessionID: sessionID, TranscriptPath: transcript, Cwd: cwd}); err != nil {
		log := &localLog{path: filepath.Join(env.ConfigDir, LogFile), now: env}
		log.Printf("%v", err)
	}
}

// lockFolder waits for the exclusive lock of the folder at path.
func lockFolder(path string) (unlock func(), err error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	for {
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX)
		if !errors.Is(err, syscall.EINTR) {
			break
		}
	}
	if err != nil {
		f.Close()
		return nil, fmt.Errorf("lock %s: %w", path, err)
	}
	return func() { f.Close() }, nil
}

// readTasks reads the list at path; no file is an empty list.
func readTasks(path string) (taskList, error) {
	list := taskList{Version: 1, Next: 1, Tasks: []agentTask{}}
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return list, nil
	}
	if err != nil {
		return list, err
	}
	if !info.Mode().IsRegular() {
		return list, fmt.Errorf("%s is a symbolic link or not a file: the capture does not upload it", path)
	}
	bad := func(err error) (taskList, error) {
		return taskList{}, fmt.Errorf("%s is not a task list of version 1: %w", path, err)
	}
	if info.Size() > taskFileLimit {
		return bad(fmt.Errorf("it is more than %d bytes", taskFileLimit))
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return list, err
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	list = taskList{}
	if err := dec.Decode(&list); err != nil {
		return bad(err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return bad(errors.New("text after the list"))
	}
	if err := list.check(); err != nil {
		return bad(err)
	}
	return list, nil
}

func (l taskList) check() error {
	if l.Version != 1 {
		return fmt.Errorf("its version is %d", l.Version)
	}
	if l.Tasks == nil {
		return errors.New("it has no tasks")
	}
	seen := map[string]bool{}
	for _, t := range l.Tasks {
		var n int
		_, err := fmt.Sscanf(t.ID, "t%d", &n)
		if err != nil || t.ID != taskID(n) || n < 1 || n >= l.Next || seen[t.ID] {
			return fmt.Errorf("the task id %q is not valid", t.ID)
		}
		seen[t.ID] = true
		switch t.State {
		case taskQueued, taskInProgress, taskDone, taskDropped:
		default:
			return fmt.Errorf("the state %q of %s is not known", t.State, t.ID)
		}
		title, err := taskTitle(t.Title)
		if err == nil && title != t.Title {
			err = errors.New("a title is one line")
		}
		if err != nil {
			return fmt.Errorf("%s: %w", t.ID, err)
		}
		if t.AddedAt.IsZero() {
			return fmt.Errorf("%s has no added_at", t.ID)
		}
	}
	if l.Next < 1 {
		return fmt.Errorf("next is %d", l.Next)
	}
	return nil
}

func taskID(n int) string { return fmt.Sprintf("t%d", n) }

// taskTitle is text as a title: one line, with white space collapsed.
func taskTitle(text string) (string, error) {
	title := strings.Join(strings.Fields(text), " ")
	switch {
	case title == "":
		return "", errors.New("the title is empty")
	case !utf8.ValidString(title):
		return "", errors.New("the title is not UTF-8")
	case strings.ContainsFunc(title, unicode.IsControl):
		return "", errors.New("the title has a control character")
	}
	if n := utf8.RuneCountInString(title); n > maxTaskTitle {
		return "", fmt.Errorf("the title has %d characters, and the limit is %d", n, maxTaskTitle)
	}
	return title, nil
}

// add gives the task with title that is queued or in progress, else it adds
// one; true when it added it.
func (l *taskList) add(title string, now time.Time) (*agentTask, bool) {
	for i := range l.Tasks {
		if t := &l.Tasks[i]; t.Title == title && (t.State == taskQueued || t.State == taskInProgress) {
			return t, false
		}
	}
	l.Tasks = append(l.Tasks, agentTask{ID: taskID(l.Next), Title: title, State: taskQueued, AddedAt: now})
	l.Next++
	return &l.Tasks[len(l.Tasks)-1], true
}

// move sets the state of t; false when t has that state.
func (t *agentTask) move(state string, now time.Time) bool {
	if t.State == state {
		return false
	}
	t.State = state
	if state == taskInProgress {
		t.StartedAt, t.EndedAt = now, time.Time{}
	} else {
		t.EndedAt = now
	}
	return true
}

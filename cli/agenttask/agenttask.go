// Package agenttask is the list of the Agent tasks of one Agent session:
// the file that `solidtrace task` keeps, and the instruction that tells an
// agent to keep it. The wrapper's Stop hook reads the same file.
package agenttask

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/solidtrace/cli/capture"
)

// Instruction tells an agent to keep its Agent tasks, where an Admin turned
// on the task list. A Run's agent gets it in the factory's note
// (CommandsNote in cli/dispatcherapi), when the Project's Factory settings
// turn on the Agent task list. An engineer's agent gets it from the
// plugin's SessionStart hook, in a captured repository whose task list is
// on in Settings → Agent sessions → Task lists.
const Instruction = "Keep a task list, so that a person can see your work at each time:\n" +
	"- 'solidtrace task add TITLE' adds a task ('--start' also starts it). 'solidtrace task start ID', " +
	"'solidtrace task done ID' and 'solidtrace task drop ID' change one, and 'solidtrace task list' shows the list.\n" +
	"- Add one task for each step of the work before you start it.\n" +
	"- The list must be true at each time: each task that you or a subagent works on now is in progress, and the " +
	"other tasks are not. Start a task before its first step, and mark it done as soon as it is done.\n" +
	"- Subagents share your list, but they do not get this instruction. Start a task before you give it to a " +
	"subagent, and mark it done when the subagent's work is done.\n" +
	"- When the direction changes, change the list first: add the new tasks and drop the tasks that are not needed.\n" +
	"- After a compaction of the context, run 'solidtrace task list' before you continue.\n"

// The states of an Agent task.
const (
	Queued     = "queued"
	InProgress = "in_progress"
	Done       = "done"
	Dropped    = "dropped"
)

const (
	// MaxTitle is the most characters of a title.
	MaxTitle = 200
	// FileLimit is the most bytes of tasks.json.
	FileLimit = 64 << 10
)

// List is tasks.json, the Agent tasks of one Agent session. The file is
// compact JSON on one line with a newline at the end, so that EventStore can
// read all of it as one raw line.
type List struct {
	Version int `json:"version"`
	// Next is the number of the next task.
	Next  int    `json:"next"`
	Tasks []Task `json:"tasks"`
}

// Task is one Agent task.
type Task struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	State     string    `json:"state"`
	AddedAt   time.Time `json:"added_at"`
	StartedAt time.Time `json:"started_at,omitzero"`
	EndedAt   time.Time `json:"ended_at,omitzero"`
}

func (t Task) String() string { return t.ID + " " + t.State + " " + t.Title }

// File is the path of the list of the Agent session sessionID, whose
// transcript is at transcript.
func File(transcript, sessionID string) string {
	return filepath.Join(filepath.Dir(transcript), sessionID, capture.WrittenWholeFolder, "tasks.json")
}

// Read reads the list at path; no file is an empty list.
func Read(path string) (List, error) {
	list := List{Version: 1, Next: 1, Tasks: []Task{}}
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
	bad := func(err error) (List, error) {
		return List{}, fmt.Errorf("%s is not a task list of version 1: %w", path, err)
	}
	if info.Size() > FileLimit {
		return bad(fmt.Errorf("it is more than %d bytes", FileLimit))
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return list, err
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	list = List{}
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

func (l List) check() error {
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
		case Queued, InProgress, Done, Dropped:
		default:
			return fmt.Errorf("the state %q of %s is not known", t.State, t.ID)
		}
		title, err := Title(t.Title)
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

// Title is text as a title: one line, with white space collapsed.
func Title(text string) (string, error) {
	title := strings.Join(strings.Fields(text), " ")
	switch {
	case title == "":
		return "", errors.New("the title is empty")
	case !utf8.ValidString(title):
		return "", errors.New("the title is not UTF-8")
	case strings.ContainsFunc(title, unicode.IsControl):
		return "", errors.New("the title has a control character")
	}
	if n := utf8.RuneCountInString(title); n > MaxTitle {
		return "", fmt.Errorf("the title has %d characters, and the limit is %d", n, MaxTitle)
	}
	return title, nil
}

// Add gives the task with title that is queued or in progress, else it adds
// one; true when it added it.
func (l *List) Add(title string, now time.Time) (*Task, bool) {
	for i := range l.Tasks {
		if t := &l.Tasks[i]; t.Title == title && (t.State == Queued || t.State == InProgress) {
			return t, false
		}
	}
	l.Tasks = append(l.Tasks, Task{ID: taskID(l.Next), Title: title, State: Queued, AddedAt: now})
	l.Next++
	return &l.Tasks[len(l.Tasks)-1], true
}

// longestTime is a time with the longest JSON that a change writes: UTC to
// the millisecond, with no zero at the end of the fraction.
var longestTime = time.Date(9999, 12, 31, 23, 59, 59, 999e6, time.UTC)

// Longest is l with each task in its longest form: dropped, with started_at
// and ended_at. A move of a task does not make the file longer than this
// form, so a list whose longest form fits keeps room for each later move.
func (l List) Longest() List {
	tasks := make([]Task, len(l.Tasks))
	for i, t := range l.Tasks {
		t.State, t.StartedAt, t.EndedAt = Dropped, longestTime, longestTime
		tasks[i] = t
	}
	l.Tasks = tasks
	return l
}

// Move sets the state of t; false when t has that state.
func (t *Task) Move(state string, now time.Time) bool {
	if t.State == state {
		return false
	}
	t.State = state
	if state == InProgress {
		t.StartedAt, t.EndedAt = now, time.Time{}
	} else {
		t.EndedAt = now
	}
	return true
}

package command

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/solidtrace/cli/agenttask"
	"github.com/solidtrace/cli/internal/axi"
)

func taskCommand(args []string, env Env) int {
	if len(args) > 0 {
		switch args[0] {
		case "add":
			return taskAdd(args[1:], env)
		case "start":
			return taskMove("start", agenttask.InProgress, args[1:], env)
		case "done":
			return taskMove("done", agenttask.Done, args[1:], env)
		case "drop":
			return taskMove("drop", agenttask.Dropped, args[1:], env)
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
	title, err := agenttask.Title(positional[0])
	if err != nil {
		fmt.Fprintf(env.Stderr, "solidtrace task add: %v\n", err)
		return 1
	}
	return changeTasks("task add", *session, env, func(l *agenttask.List, now time.Time) (*agenttask.Task, bool, error) {
		t, changed := l.Add(title, now)
		if *start && t.Move(agenttask.InProgress, now) {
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
	return changeTasks("task "+verb, *session, env, func(l *agenttask.List, now time.Time) (*agenttask.Task, bool, error) {
		for i := range l.Tasks {
			if t := &l.Tasks[i]; t.ID == positional[0] {
				return t, t.Move(state, now), nil
			}
		}
		return nil, false, fmt.Errorf("no Agent task %q: solidtrace task list gives the ids", positional[0])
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
	var list agenttask.List
	if err == nil {
		list, err = agenttask.Read(agenttask.File(transcript, sessionID))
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
		axi.Help(env.Stdout, taskAddHelp)
		return 0
	}
	writeTasks(env.Stdout, list.Tasks)
	axi.Help(env.Stdout, "Run `solidtrace task start <id>`, `task done <id>` or `task drop <id>` to change one", taskAddHelp)
	return 0
}

// taskAddHelp is the next step that adds an Agent task.
const taskAddHelp = "Run `solidtrace task add <title>` to add an Agent task"

// writeTasks writes the Agent tasks as the table "tasks".
func writeTasks(w io.Writer, tasks []agenttask.Task) {
	rows := make([][]string, len(tasks))
	for i, t := range tasks {
		rows[i] = []string{t.ID, t.State, t.Title}
	}
	axi.Table(w, "tasks", []string{"id", "state", "title"}, rows)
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

// changeTasks runs change on the list of the Agent session, writes the list
// when change changed it, and prints the Agent task. It starts no upload:
// outside a Run, the PostToolUse hook of the same Bash call does, and in a
// Run, the wrapper does.
func changeTasks(verb, session string, env Env, change func(*agenttask.List, time.Time) (*agenttask.Task, bool, error)) int {
	fail := func(err error) int {
		fmt.Fprintf(env.Stderr, "solidtrace %s: %v\n", verb, err)
		return 1
	}
	transcript, sessionID, err := taskSession(session, env)
	if err != nil {
		return fail(err)
	}
	projectFolder, path := filepath.Dir(transcript), agenttask.File(transcript, sessionID)
	if err := makeFolders(projectFolder, filepath.Dir(path)); err != nil {
		return fail(err)
	}
	// The lock is on the folder, so it must be there first: a lock file in it
	// would upload with the Agent session.
	unlock, err := lockFolder(filepath.Dir(path))
	if err != nil {
		return fail(err)
	}
	defer unlock()
	list, err := agenttask.Read(path)
	if err != nil {
		return fail(err)
	}
	tasks := len(list.Tasks)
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
		size := len(data)
		// Only an added task can be refused: the file keeps room for the
		// moves of each task, so that a start, done or drop always fits.
		if len(list.Tasks) > tasks {
			longest, err := json.Marshal(list.Longest())
			if err != nil {
				return fail(err)
			}
			size = max(size, len(longest)+1)
		}
		if size > agenttask.FileLimit {
			return fail(fmt.Errorf("%s would be %d bytes, and the limit is %d: nothing changed", path, size, agenttask.FileLimit))
		}
		if err := writeWhole(projectFolder, path, data); err != nil {
			return fail(err)
		}
	}
	fmt.Fprintln(env.Stdout, task)
	return 0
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

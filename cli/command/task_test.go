package command_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/solidtrace/cli/command"
)

// taskWorld is the Agent session finalSession, with a clock that a test sets
// and the inputs of the background captures that the commands started.
type taskWorld struct {
	t        *testing.T
	project  string
	env      command.Env
	now      time.Time
	captures []string
}

func newTaskWorld(t *testing.T) *taskWorld {
	t.Helper()
	projects, project := finalProjects(t)
	w := &taskWorld{t: t, project: project, now: time.Date(2026, 12, 2, 9, 0, 0, 0, time.FixedZone("", 3600))}
	w.env = command.Env{ClaudeProjectsDir: projects, ClaudeSessionID: finalSession, ConfigDir: t.TempDir(), Dir: "/home/ann/shop",
		Now:    func() time.Time { return w.now },
		Detach: func(input []byte) error { w.captures = append(w.captures, string(input)); return nil }}
	return w
}

func (w *taskWorld) run(args ...string) (int, string, string) {
	w.t.Helper()
	var stdout, stderr bytes.Buffer
	env := w.env
	env.Stdout, env.Stderr = &stdout, &stderr
	code := command.Run(context.Background(), append([]string{"task"}, args...), env)
	return code, stdout.String(), stderr.String()
}

// must runs a command that must print want.
func (w *taskWorld) must(want string, args ...string) {
	w.t.Helper()
	if code, out, stderr := w.run(args...); code != 0 || out != want+"\n" || stderr != "" {
		w.t.Fatalf("task %v: exit %d\nstdout: %s\nstderr: %s\nwant: %s", args, code, out, stderr, want)
	}
}

// refused runs a command that must exit with code and say want.
func (w *taskWorld) refused(code int, want string, args ...string) {
	w.t.Helper()
	if got, out, stderr := w.run(args...); got != code || out != "" || !strings.Contains(stderr, want) {
		w.t.Fatalf("task %v: exit %d\nstdout: %s\nstderr: %s\nwant exit %d: %s", args, got, out, stderr, code, want)
	}
}

func (w *taskWorld) file() string {
	return filepath.Join(w.project, finalSession, "solidtrace", "tasks.json")
}

func TestTaskCommandsKeepTheListInOneLineOfAFileOfTheAgentSession(t *testing.T) {
	w := newTaskWorld(t)

	w.must("no tasks", "list")
	w.must("t1 in_progress Read the <code>", "add", " Read  the\n<code>", "--start")
	w.must("t2 queued Write the tests", "add", "Write the tests")
	w.must("t3 queued Ask a person", "add", "Ask a person")
	w.now = w.now.Add(time.Minute)
	w.must("t2 in_progress Write the tests", "start", "t2")
	w.must("t1 done Read the <code>", "done", "t1")
	w.must("t3 dropped Ask a person", "drop", "t3")

	w.must("t1 done Read the <code>\nt2 in_progress Write the tests\nt3 dropped Ask a person", "list")
	want := `{"version":1,"next":4,"tasks":[` +
		`{"id":"t1","title":"Read the \u003ccode\u003e","state":"done","added_at":"2026-12-02T08:00:00Z","started_at":"2026-12-02T08:00:00Z","ended_at":"2026-12-02T08:01:00Z"},` +
		`{"id":"t2","title":"Write the tests","state":"in_progress","added_at":"2026-12-02T08:00:00Z","started_at":"2026-12-02T08:01:00Z"},` +
		`{"id":"t3","title":"Ask a person","state":"dropped","added_at":"2026-12-02T08:00:00Z","ended_at":"2026-12-02T08:01:00Z"}]}` + "\n"
	if got := readFile(t, w.file()); got != want {
		t.Errorf("the file has\n%s\nwant\n%s", got, want)
	}
	if entries, _ := os.ReadDir(filepath.Dir(w.file())); len(entries) != 1 {
		t.Errorf("Expected only tasks.json in the folder that uploads, got %v", entries)
	}

	w.must("t1 in_progress Read the <code>", "start", "t1")
	if got := readFile(t, w.file()); !strings.Contains(got, `"state":"in_progress","added_at":"2026-12-02T08:00:00Z","started_at":"2026-12-02T08:01:00Z"},{"id":"t2"`) {
		t.Errorf("Expected the reopened task with no end, got\n%s", got)
	}
}

func TestTaskListGivesTheObjectOfTheFileAsJSON(t *testing.T) {
	w := newTaskWorld(t)
	w.must("{\n  \"version\": 1,\n  \"next\": 1,\n  \"tasks\": []\n}", "list", "--json")
	w.must("t1 queued A <b>", "add", "A <b>")
	w.must(`{
  "version": 1,
  "next": 2,
  "tasks": [
    {
      "id": "t1",
      "title": "A <b>",
      "state": "queued",
      "added_at": "2026-12-02T08:00:00Z"
    }
  ]
}`, "list", "--json")
}

func TestATaskCommandRunTwoTimesGivesOneResultAndOneCapture(t *testing.T) {
	for _, c := range []struct {
		name   string
		before [][]string
		args   []string
		want   string
	}{
		{"add", nil, []string{"add", "A"}, "t1 queued A"},
		{"add --start", nil, []string{"add", "A", "--start"}, "t1 in_progress A"},
		{"add --start of a queued task", [][]string{{"add", "A"}}, []string{"add", "A", "--start"}, "t1 in_progress A"},
		{"add of the title of a done task", [][]string{{"add", "A"}, {"done", "t1"}}, []string{"add", "A"}, "t2 queued A"},
		{"start", [][]string{{"add", "A"}}, []string{"start", "t1"}, "t1 in_progress A"},
		{"start of a done task", [][]string{{"add", "A"}, {"done", "t1"}}, []string{"start", "t1"}, "t1 in_progress A"},
		{"start of a dropped task", [][]string{{"add", "A"}, {"drop", "t1"}}, []string{"start", "t1"}, "t1 in_progress A"},
		{"done", [][]string{{"add", "A", "--start"}}, []string{"done", "t1"}, "t1 done A"},
		{"drop", [][]string{{"add", "A"}}, []string{"drop", "t1"}, "t1 dropped A"},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newTaskWorld(t)
			for _, args := range c.before {
				w.run(args...)
			}
			w.captures = nil

			w.must(c.want, c.args...)
			first := readFile(t, w.file())
			w.now = w.now.Add(time.Minute)
			w.must(c.want, c.args...)

			if got := readFile(t, w.file()); got != first {
				t.Errorf("the second call changed the file from\n%s\nto\n%s", first, got)
			}
			if len(w.captures) != 1 {
				t.Errorf("Expected a capture for the change only, got %v", w.captures)
			}
		})
	}
}

func TestAddOfATaskInProgressLeavesItInProgress(t *testing.T) {
	w := newTaskWorld(t)
	w.must("t1 in_progress A", "add", "A", "--start")
	w.must("t1 in_progress A", "add", "A")
	w.must("t2 in_progress B", "add", "B", "--start")
	w.must("t1 in_progress A\nt2 in_progress B", "list")
}

func TestATaskChangeOutsideARunStartsACaptureThatUploadsTheFile(t *testing.T) {
	w := newWorld(t, acme)
	w.signIn()
	s := w.session(w.gitRepo("origin=https://bitbucket.org/acme/shop.git"))
	s.write("", "{\"n\":1}\n")
	w.claudeSession, w.cwd = s.id, s.cwd
	for _, title := range []string{"A", "B"} {
		var input []byte
		env := w.env()
		env.Detach = func(in []byte) error { input = in; return nil }
		if code := command.Run(context.Background(), []string{"task", "add", title}, env); code != 0 {
			t.Fatalf("exit %d: %s", code, w.stderr)
		}
		env = w.env()
		env.Stdin = bytes.NewReader(input)
		command.Run(context.Background(), []string{"capture"}, env)

		if got, want := s.stored(s.id+"/solidtrace/tasks.json"), readFile(t, s.file("solidtrace/tasks.json")); got != want {
			t.Fatalf("after %s the server has %q, want %q\ncapture.log: %s", title, got, want, w.captureLog())
		}
	}
	if len(w.slept) != 0 {
		t.Errorf("the capture waited %v", w.slept)
	}
}

func TestATaskCommandStartsNoCaptureInARunOrForAList(t *testing.T) {
	w := newTaskWorld(t)
	w.run("list")
	w.env.AgentSocket = "/run/agent.sock"
	w.must("t1 queued A", "add", "A")
	if len(w.captures) != 0 {
		t.Errorf("Expected no capture, got %v", w.captures)
	}
}

func TestATaskCommandPassesWhenTheCaptureDoesNotStart(t *testing.T) {
	w := newTaskWorld(t)
	w.env.Detach = func([]byte) error { return errors.New("fork: no memory") }
	w.must("t1 queued A", "add", "A")
	if log := readFile(t, filepath.Join(w.env.ConfigDir, "capture.log")); !strings.Contains(log, "fork: no memory") {
		t.Errorf("Expected the failure in the local log, got %q", log)
	}
}

func TestATaskTitleIsOneLineOfAtMost200Characters(t *testing.T) {
	w := newTaskWorld(t)
	long := strings.Repeat("é", 200)
	w.must("t1 queued "+long, "add", long)
	w.refused(1, "201 characters, and the limit is 200", "add", long+"x")
	w.refused(1, "the title is empty", "add", " \n ")
	w.refused(1, "control character", "add", "a\x1b[31mb")
	w.refused(1, "not UTF-8", "add", "a\xff")
	w.must("t1 queued "+long, "list")
}

func TestATaskCommandRefusesAWrongCall(t *testing.T) {
	w := newTaskWorld(t)
	for _, args := range [][]string{{}, {"wait"}, {"add"}, {"add", "two", "words"}, {"add", "A", "--json"}, {"start"}, {"done", "t1", "t2"}, {"drop"}, {"list", "t1"}} {
		w.refused(2, "", args...)
	}
	w.refused(1, `no task "t1"`, "start", "t1")
	if _, err := os.Stat(w.file()); !os.IsNotExist(err) {
		t.Errorf("Expected no file, got %v", err)
	}
}

func TestATaskCommandNeedsAnAgentSession(t *testing.T) {
	w := newTaskWorld(t)
	w.env.ClaudeSessionID = ""
	for _, args := range [][]string{{"add", "A"}, {"start", "t1"}, {"done", "t1"}, {"drop", "t1"}, {"list"}} {
		w.refused(1, "no Agent session: run this from Claude Code, or give --session", args...)
	}
	w.must("t1 queued A", "add", "A", "--session", finalSession)
	other := "0b6c2f1e-6a51-4c8e-9a3d-0f6d1c2b3a41"
	w.refused(1, "no transcript of the Agent session "+other, "list", "--session", other)
}

func TestATaskThatWouldPassTheLimitOfTheFileIsRefusedAndTheOldFileStays(t *testing.T) {
	w := newTaskWorld(t)
	title := func(i int) string { return fmt.Sprintf("%03d %s", i, strings.Repeat("x", 190)) }
	var code int
	var out, stderr, old string
	for i := 0; code == 0; i++ {
		if i > 400 {
			t.Fatal("no task was refused")
		}
		if i > 0 {
			old = readFile(t, w.file())
		}
		code, out, stderr = w.run("add", title(i))
	}
	if code != 1 || out != "" || !strings.Contains(stderr, "the limit is 65536") {
		t.Fatalf("exit %d\nstdout: %s\nstderr: %s", code, out, stderr)
	}
	if got := readFile(t, w.file()); got != old || len(got) < 65000 || len(got) > 65536 {
		t.Errorf("Expected the old file, got %d bytes, and it had %d", len(got), len(old))
	}
}

func TestAFileThatIsNotAListOfVersion1IsNotOverwritten(t *testing.T) {
	const task = `{"id":"t1","title":"A","state":"queued","added_at":"2026-12-02T08:00:00Z"}`
	list := func(next int, tasks string) string {
		return fmt.Sprintf(`{"version":1,"next":%d,"tasks":[%s]}`, next, tasks)
	}
	for name, text := range map[string]string{
		"an empty file":   "",
		"half a list":     list(2, task)[:40],
		"two lists":       list(2, task) + list(2, task),
		"version 2":       strings.Replace(list(2, task), `"version":1`, `"version":2`, 1),
		"an array":        "[]",
		"no tasks":        `{"version":1,"next":1}`,
		"no next":         `{"version":1,"tasks":[]}`,
		"another field":   list(2, strings.Replace(task, `"state"`, `"note":"n","state"`, 1)),
		"a used id":       list(1, task),
		"one id twice":    list(2, task+","+task),
		"a bad id":        list(2, strings.Replace(task, "t1", "t01", 1)),
		"a bad state":     list(2, strings.Replace(task, "queued", "open", 1)),
		"a bad title":     list(2, strings.Replace(task, `"A"`, `"A\nB"`, 1)),
		"a bad time":      list(2, strings.Replace(task, "2026-12-02T08", "2 Dec 08", 1)),
		"no added_at":     list(2, strings.Replace(task, `,"added_at":"2026-12-02T08:00:00Z"`, "", 1)),
		"over the limit":  list(2, task) + strings.Repeat(" ", 65536),
		"text at the end": list(2, task) + "x",
	} {
		t.Run(name, func(t *testing.T) {
			w := newTaskWorld(t)
			writeFile(t, w.file(), text)

			w.refused(1, "is not a task list of version 1", "add", "B")
			w.refused(1, "is not a task list of version 1", "list")

			if got := readFile(t, w.file()); got != text {
				t.Errorf("the file changed to %s", got)
			}
		})
	}
	w := newTaskWorld(t)
	writeFile(t, w.file(), list(2, task))
	w.must("t2 queued B", "add", "B")
}

func TestATaskCommandRefusesASymbolicLinkInThePath(t *testing.T) {
	for _, link := range []string{"", "solidtrace", "solidtrace/tasks.json"} {
		t.Run("<id>/"+link, func(t *testing.T) {
			w := newTaskWorld(t)
			target := t.TempDir()
			at := filepath.Join(w.project, finalSession, link)
			if err := os.MkdirAll(filepath.Dir(at), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, at); err != nil {
				t.Fatal(err)
			}

			w.refused(1, at+" is a symbolic link", "add", "A")

			if entries, err := os.ReadDir(target); err != nil || len(entries) != 0 {
				t.Errorf("Expected nothing in the link's target, got %v, %v", entries, err)
			}
		})
	}
}

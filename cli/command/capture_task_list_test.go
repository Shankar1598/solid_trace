package command_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/solidtrace/cli/agenttask"
	"github.com/solidtrace/cli/capture"
	"github.com/solidtrace/cli/command"
	"github.com/solidtrace/cli/credentials"
	"github.com/solidtrace/cli/internal/fake"
)

// hookOutput runs the plugin's hook as Claude Code does for the event (with
// the source of a SessionStart), and gives what it printed and whether it
// started the background capture. inRun sets the agent's socket, as the
// wrapper does in a Run.
func (s *agentSession) hookOutput(event, source string, inRun bool) (out string, detached bool) {
	s.w.t.Helper()
	input, _ := json.Marshal(map[string]any{"session_id": s.id, "transcript_path": s.file(""), "cwd": s.cwd,
		"hook_event_name": event, "source": source})
	env := s.w.env()
	env.Stdin = bytes.NewReader(input)
	env.Detach = func([]byte) error { detached = true; return nil }
	if inRun {
		env.AgentSocket = filepath.Join(s.w.t.TempDir(), "agent.sock")
	}
	before := s.w.stdout.String()
	requests := len(s.w.agent.AllRequests())
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if code := command.Run(ctx, []string{"capture", "--detach"}, env); code != 0 {
		s.w.t.Fatalf("exit %d, want 0", code)
	}
	if n := len(s.w.agent.AllRequests()); n != requests {
		s.w.t.Fatalf("the hook sent %d requests; it must send none", n-requests)
	}
	return strings.TrimPrefix(s.w.stdout.String(), before), detached
}

// keepList makes the machine keep the captured repositories list: a
// capture of the Agent session fetches it.
func (s *agentSession) keepList() {
	s.w.t.Helper()
	s.write("", "{\"n\":1}\n")
	s.stop()
}

// hookContext is the additionalContext of the one JSON object that the
// SessionStart hook printed.
func hookContext(t *testing.T, out string) string {
	t.Helper()
	var hook struct {
		HookSpecificOutput struct {
			HookEventName     string `json:"hookEventName"`
			AdditionalContext string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal([]byte(out), &hook); err != nil {
		t.Fatalf("the hook printed %q: %v", out, err)
	}
	if hook.HookSpecificOutput.HookEventName != "SessionStart" {
		t.Errorf("hookEventName %q", hook.HookSpecificOutput.HookEventName)
	}
	return hook.HookSpecificOutput.AdditionalContext
}

// mustHave fails when text does not have each of want.
func mustHave(t *testing.T, text string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(text, w) {
			t.Errorf("no %q in\n%s", w, text)
		}
	}
}

func TestSessionStartGivesTheHomeViewAndTheInstructionWhereTheTaskListIsOn(t *testing.T) {
	for _, entry := range []string{"bitbucket.org/acme/shop", "bitbucket.org/acme/*"} {
		t.Run(entry, func(t *testing.T) {
			org := fake.Organization{Name: "Acme", Slug: "acme", Repositories: []string{"bitbucket.org/acme/*"},
				TaskLists: []string{entry}}
			w := newWorld(t, org)
			w.signIn()
			s := w.session(w.gitRepo("origin=git@bitbucket.org:acme/shop.git"))
			s.keepList()

			for _, source := range []string{"startup", "resume", "clear", "compact"} {
				out, detached := s.hookOutput("SessionStart", source, false)
				got := hookContext(t, out)
				mustHave(t, got, "\nsigned_in: \""+w.oauth.URL()+" (acme)\"\n",
					"\nrepository: \"bitbucket.org/acme/shop, captured, task list on\"\n",
					"\ntasks[0]:\n", "Run `solidtrace task add <title>` to add an Agent task\n")
				if !strings.HasPrefix(got, agenttask.Instruction+"\nbin: ") {
					t.Errorf("source %s: the context does not start with the instruction:\n%s", source, got)
				}
				if strings.Contains(got, "uploads") {
					t.Errorf("source %s: the context has the upload counts:\n%s", source, got)
				}
				if !detached {
					t.Errorf("source %s: the hook did not start the background capture", source)
				}
			}
			if out, _ := s.hookOutput("Stop", "", false); out != "" {
				t.Errorf("Stop printed %q", out)
			}
		})
	}
}

// After a compaction, the agent gets its Agent tasks back in the context.
func TestSessionStartGivesTheAgentTasksOfTheAgentSession(t *testing.T) {
	org := acme
	org.TaskLists = []string{"bitbucket.org/acme/shop"}
	w := newWorld(t, org)
	w.signIn()
	s := w.session(w.gitRepo("origin=https://bitbucket.org/acme/shop.git"))
	s.keepList()
	w.claudeSession = s.id
	for _, args := range [][]string{{"add", "Read the parser"}, {"add", "Write the home view, then the tests", "--start"}, {"done", "t1"}} {
		if code := w.run(append([]string{"task"}, args...)...); code != 0 {
			t.Fatalf("task %v: exit %d: %s", args, code, w.stderr)
		}
	}

	// The hook finds the Agent session in its input, not in the environment.
	w.claudeSession = ""
	out, _ := s.hookOutput("SessionStart", "compact", false)
	mustHave(t, hookContext(t, out), "\ntasks[1]{id,state,title}:\n"+
		"  t2,in_progress,\"Write the home view, then the tests\"\ntasks_closed: \"1 done, 0 dropped\"\nhelp[",
		"\n  Run `solidtrace task list` to list all the Agent tasks\n")
}

// A long Agent session keeps the context small: the instruction comes
// first, and the closed Agent tasks are only a count.
func TestSessionStartGivesOnlyTheOpenAgentTasksAndACountOfTheClosedOnes(t *testing.T) {
	org := acme
	org.TaskLists = []string{"bitbucket.org/acme/shop"}
	w := newWorld(t, org)
	w.signIn()
	s := w.session(w.gitRepo("origin=https://bitbucket.org/acme/shop.git"))
	s.keepList()
	w.claudeSession = s.id
	const n = 120
	for i := 1; i <= n; i++ {
		title := fmt.Sprintf("Step %d: read the parser module and write the tests for the tokenizer edge cases", i)
		if code := w.run("task", "add", title); code != 0 {
			t.Fatalf("task add: exit %d: %s", code, w.stderr)
		}
		if i < n {
			if code := w.run("task", "done", fmt.Sprintf("t%d", i)); code != 0 {
				t.Fatalf("task done: exit %d: %s", code, w.stderr)
			}
		}
	}
	w.claudeSession = ""

	out, _ := s.hookOutput("SessionStart", "compact", false)
	got := hookContext(t, out)
	if !strings.HasPrefix(got, agenttask.Instruction) {
		t.Errorf("the context does not start with the instruction:\n%s", got)
	}
	mustHave(t, got, "\ntasks[1]{id,state,title}:\n  t120,queued,", "\ntasks_closed: \"119 done, 0 dropped\"\n")
	if len(got) > 2000 {
		t.Errorf("the context has %d characters, want at most 2000:\n%s", len(got), got)
	}
}

func TestSessionStartGivesTheHomeViewWithNoInstructionWhereTheTaskListIsOff(t *testing.T) {
	cases := []struct {
		name, taskList, remote, repository string
		change                             func(w *world)
	}{
		{"the setting is off", "", "origin=https://bitbucket.org/acme/shop.git", "bitbucket.org/acme/shop", nil},
		{"another captured repository", "bitbucket.org/acme/shop", "origin=https://bitbucket.org/acme-tools/build.git",
			"bitbucket.org/acme-tools/build", nil},
		{"a list that an older CLI kept", "bitbucket.org/acme/shop", "origin=https://bitbucket.org/acme/shop.git",
			"bitbucket.org/acme/shop", func(w *world) {
				path := filepath.Join(w.dir, "captured-repositories.json")
				data, err := os.ReadFile(path)
				if err != nil {
					w.t.Fatal(err)
				}
				var list map[string]any
				if err := json.Unmarshal(data, &list); err != nil {
					w.t.Fatal(err)
				}
				delete(list, "task_list_repositories")
				data, _ = json.Marshal(list)
				if err := os.WriteFile(path, data, 0o600); err != nil {
					w.t.Fatal(err)
				}
			}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			org := acme
			if c.taskList != "" {
				org.TaskLists = []string{c.taskList}
			}
			w := newWorld(t, org)
			w.signIn()
			s := w.session(w.gitRepo(c.remote))
			s.keepList()
			if c.change != nil {
				c.change(w)
			}

			out, _ := s.hookOutput("SessionStart", "startup", false)
			got := hookContext(t, out)
			mustHave(t, got, "\nrepository: \""+c.repository+", captured, task list off\"\n")
			if strings.Contains(got, "Keep a task list") || strings.Contains(got, "tasks") {
				t.Errorf("the context has the task list:\n%s", got)
			}
		})
	}
}

func TestSessionStartGivesNoContextOutsideACapturedRepository(t *testing.T) {
	cases := []struct {
		name   string
		remote string
		inRun  bool
		change func(w *world)
	}{
		{"a repository that is not captured", "origin=https://github.com/acme/shop.git", false, nil},
		{"in a Run", "origin=https://bitbucket.org/acme/shop.git", true, nil},
		{"no list kept", "origin=https://bitbucket.org/acme/shop.git", false,
			func(w *world) { os.Remove(filepath.Join(w.dir, "captured-repositories.json")) }},
		{"a list that is not JSON", "origin=https://bitbucket.org/acme/shop.git", false,
			func(w *world) {
				if err := os.WriteFile(filepath.Join(w.dir, "captured-repositories.json"), []byte("{"), 0o600); err != nil {
					w.t.Fatal(err)
				}
			}},
		{"no sign-in", "origin=https://bitbucket.org/acme/shop.git", false,
			func(w *world) { os.Remove(filepath.Join(w.dir, credentials.FileName)) }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			org := acme
			org.TaskLists = []string{"bitbucket.org/acme/shop"}
			w := newWorld(t, org)
			w.signIn()
			s := w.session(w.gitRepo(c.remote))
			s.keepList()
			if c.change != nil {
				c.change(w)
			}

			if out, _ := s.hookOutput("SessionStart", "startup", c.inRun); out != "" {
				t.Errorf("the hook printed %q, want nothing", out)
			}
		})
	}
}

// The hook reads the kept list also when it is too old for a capture: it
// sends no request, and a capture gets the list again.
func TestSessionStartGivesTheContextFromAKeptListThatIsOld(t *testing.T) {
	org := acme
	org.TaskLists = []string{"bitbucket.org/acme/shop"}
	w := newWorld(t, org)
	w.signIn()
	s := w.session(w.gitRepo("origin=https://bitbucket.org/acme/shop.git"))
	s.keepList()
	w.clock.Add(capture.ListLasts + time.Minute)

	out, _ := s.hookOutput("SessionStart", "startup", false)
	if got := hookContext(t, out); !strings.HasPrefix(got, agenttask.Instruction) {
		t.Errorf("the context %q", got)
	}
}

// fakeGit puts a git first on PATH that writes a marker file and fails. It
// gives the path of the marker.
func fakeGit(t *testing.T) string {
	t.Helper()
	bin := t.TempDir()
	marker := filepath.Join(t.TempDir(), "git-ran")
	script := "#!/bin/sh\ntouch '" + marker + "'\nexit 1\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return marker
}

func TestSessionStartRunsGitOnlyWhenTheMachineKeepsAListForItsSignIn(t *testing.T) {
	for _, c := range []struct {
		name   string
		change func(w *world)
		ran    bool
	}{
		{"a kept list", nil, true},
		{"no sign-in", func(w *world) { os.Remove(filepath.Join(w.dir, credentials.FileName)) }, false},
		{"no list kept", func(w *world) { os.Remove(filepath.Join(w.dir, "captured-repositories.json")) }, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newWorld(t, acme)
			w.signIn()
			s := w.session(w.gitRepo("origin=https://bitbucket.org/acme/shop.git"))
			s.keepList()
			if c.change != nil {
				c.change(w)
			}
			marker := fakeGit(t)

			if out, _ := s.hookOutput("SessionStart", "startup", false); out != "" {
				t.Errorf("the hook printed %q with a git that fails", out)
			}
			if _, err := os.Stat(marker); (err == nil) != c.ran {
				t.Errorf("git ran: %v, want %v", err == nil, c.ran)
			}
		})
	}
}

func TestCaptureStatusShowsTheTaskListsOnOneLine(t *testing.T) {
	for _, c := range []struct {
		name      string
		taskLists []string
		want      string
	}{
		{"none", nil, "Task lists: none\n"},
		{"two", []string{"bitbucket.org/acme/shop", "bitbucket.org/acme-tools/*"},
			"Task lists: bitbucket.org/acme/shop, bitbucket.org/acme-tools/*\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			org := acme
			org.TaskLists = c.taskLists
			w := newWorld(t, org)
			w.signIn()

			if out := w.status(); !strings.Contains(out, c.want) {
				t.Errorf("status has no %q:\n%s", c.want, out)
			}
		})
	}
}

// After a cd, the hook's cwd can be in another repository. The context is
// that of the repository where the capture finds the Agent session.
func TestSessionStartGivesTheContextOfTheRepositoryOfTheAgentSessionAfterACd(t *testing.T) {
	for _, c := range []struct{ name, start, cd string }{
		{"from the repository with the task list", "shop", "cart"},
		{"into the repository with the task list", "cart", "shop"},
	} {
		t.Run(c.name, func(t *testing.T) {
			org := fake.Organization{Name: "Acme", Slug: "acme", Repositories: []string{"bitbucket.org/acme/*"},
				TaskLists: []string{"bitbucket.org/acme/shop"}}
			w := newWorld(t, org)
			w.signIn()
			s := w.session(w.gitRepo("origin=https://bitbucket.org/acme/" + c.start + ".git"))
			s.write("", s.started("{\"n\":1}\n"))
			s.stop()
			s.cwd = w.gitRepo("origin=https://bitbucket.org/acme/" + c.cd + ".git")

			out, _ := s.hookOutput("SessionStart", "compact", false)
			got := hookContext(t, out)
			if c.start == "shop" {
				mustHave(t, got, "\nrepository: \"bitbucket.org/acme/shop, captured, task list on\"\n", agenttask.Instruction)
			} else {
				mustHave(t, got, "\nrepository: \"bitbucket.org/acme/cart, captured, task list off\"\n")
				if strings.Contains(got, agenttask.Instruction) {
					t.Errorf("the context has the instruction:\n%s", got)
				}
			}
		})
	}
}

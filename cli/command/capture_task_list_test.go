package command_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/solidtrace/cli/agenttask"
	"github.com/solidtrace/cli/command"
	"github.com/solidtrace/cli/credentials"
	"github.com/solidtrace/cli/internal/fake"
)

// hookOutput runs the plugin's hook as Claude Code does for the event (with
// the source of a SessionStart), and gives what it printed. inRun sets the
// agent's socket, as the wrapper does in a Run.
func (s *agentSession) hookOutput(event, source string, inRun bool) string {
	s.w.t.Helper()
	input, _ := json.Marshal(map[string]any{"session_id": s.id, "transcript_path": s.file(""), "cwd": s.cwd,
		"hook_event_name": event, "source": source})
	env := s.w.env()
	env.Stdin = bytes.NewReader(input)
	env.Detach = func([]byte) error { return nil }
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
	return strings.TrimPrefix(s.w.stdout.String(), before)
}

// keepList makes the machine keep the captured repositories list: a
// capture of the Agent session fetches it.
func (s *agentSession) keepList() {
	s.w.t.Helper()
	s.write("", "{\"n\":1}\n")
	s.stop()
}

func instructionContext(t *testing.T, out string) string {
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

func TestSessionStartTellsTheAgentToKeepItsAgentTasksWhereTheTaskListIsOn(t *testing.T) {
	for _, entry := range []string{"bitbucket.org/acme/shop", "bitbucket.org/acme/*"} {
		t.Run(entry, func(t *testing.T) {
			org := fake.Organization{Name: "Acme", Slug: "acme", Repositories: []string{"bitbucket.org/acme/*"},
				TaskLists: []string{entry}}
			w := newWorld(t, org)
			w.signIn()
			s := w.session(w.gitRepo("origin=git@bitbucket.org:acme/shop.git"))
			s.keepList()

			for _, source := range []string{"startup", "resume", "clear", "compact"} {
				if got := instructionContext(t, s.hookOutput("SessionStart", source, false)); got != agenttask.Instruction {
					t.Errorf("source %s: the context %q", source, got)
				}
			}
			if out := s.hookOutput("Stop", "", false); out != "" {
				t.Errorf("Stop printed %q", out)
			}
		})
	}
}

func TestSessionStartGivesNoContextWhereTheTaskListIsNotOn(t *testing.T) {
	cases := []struct {
		name      string
		taskLists []string
		remote    string
		inRun     bool
		change    func(w *world)
	}{
		{"the setting is off", nil, "origin=https://bitbucket.org/acme/shop.git", false, nil},
		{"another captured repository", []string{"bitbucket.org/acme/shop"},
			"origin=https://bitbucket.org/acme-tools/build.git", false, nil},
		{"a repository that is not captured", []string{"bitbucket.org/acme/shop"},
			"origin=https://github.com/acme/shop.git", false, nil},
		{"in a Run", []string{"bitbucket.org/acme/shop"}, "origin=https://bitbucket.org/acme/shop.git", true, nil},
		{"a list that an older CLI kept", []string{"bitbucket.org/acme/shop"},
			"origin=https://bitbucket.org/acme/shop.git", false, func(w *world) {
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
		{"no list kept", []string{"bitbucket.org/acme/shop"}, "origin=https://bitbucket.org/acme/shop.git", false,
			func(w *world) { os.Remove(filepath.Join(w.dir, "captured-repositories.json")) }},
		{"a list that is not JSON", []string{"bitbucket.org/acme/shop"}, "origin=https://bitbucket.org/acme/shop.git", false,
			func(w *world) {
				if err := os.WriteFile(filepath.Join(w.dir, "captured-repositories.json"), []byte("{"), 0o600); err != nil {
					w.t.Fatal(err)
				}
			}},
		{"no sign-in", []string{"bitbucket.org/acme/shop"}, "origin=https://bitbucket.org/acme/shop.git", false,
			func(w *world) { os.Remove(filepath.Join(w.dir, credentials.FileName)) }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			org := acme
			org.TaskLists = c.taskLists
			w := newWorld(t, org)
			w.signIn()
			s := w.session(w.gitRepo(c.remote))
			s.keepList()
			if c.change != nil {
				c.change(w)
			}

			if out := s.hookOutput("SessionStart", "startup", c.inRun); out != "" {
				t.Errorf("the hook printed %q, want nothing", out)
			}
		})
	}
}

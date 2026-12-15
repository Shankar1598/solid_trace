package command_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/solidtrace/cli/internal/fake"
)

func (w *world) home() string {
	w.t.Helper()
	before, stderr, requests := w.stdout.String(), w.stderr.String(), len(w.agent.AllRequests())
	if code := w.run(); code != 0 {
		w.t.Fatalf("exit %d", code)
	}
	if got := w.stderr.String(); got != stderr {
		w.t.Fatalf("stderr: %s", strings.TrimPrefix(got, stderr))
	}
	if n := len(w.agent.AllRequests()); n != requests {
		w.t.Fatalf("the home view sent %d requests; it must send none", n-requests)
	}
	bin, rest, _ := strings.Cut(strings.TrimPrefix(w.stdout.String(), before), "\n")
	if !strings.HasPrefix(bin, "bin: ") {
		w.t.Fatalf("the first line is %q, want the bin", bin)
	}
	return rest
}

const description = "description: SolidTrace agent CLI. Captures Agent sessions and steers factory Runs.\n"

func TestTheHomeViewSignedOutTellsHowToSignIn(t *testing.T) {
	w := newWorld(t, acme)
	w.cwd = w.gitRepo("origin=https://bitbucket.org/acme/shop.git")

	want := description +
		"signed_in: no\n" +
		"repository: bitbucket.org/acme/shop\n" +
		"uploads: \"0 uploaded, 0 failed, 0 not captured\"\n" +
		"help[2]:\n" +
		"  Run the `solidtrace login` command that Console gives in Settings → Agent sessions → Capture setup\n" +
		"  Run `solidtrace --help` for the commands, and `solidtrace <command> --help` for one\n"
	if got := w.home(); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

func TestTheHomeViewOfARepositoryThatIsNotCapturedTellsWhereAnAdminAddsIt(t *testing.T) {
	w := newWorld(t, acme)
	w.signIn()
	w.session(w.gitRepo("origin=https://bitbucket.org/acme/shop.git")).keepList()
	w.cwd = w.gitRepo("origin=https://github.com/acme/site.git")

	got := w.home()
	mustHave(t, got, "\nrepository: \"github.com/acme/site, not captured\"\n",
		"\n  Ask an Admin to add github.com/acme/site in Console: Settings → Agent sessions, to capture its Agent sessions\n")
}

func TestTheHomeViewSaysWhatItDoesNotKnow(t *testing.T) {
	w := newWorld(t, acme)
	w.signIn()
	w.cwd = w.gitRepo("origin=https://bitbucket.org/acme/shop.git")
	if err := os.WriteFile(filepath.Join(w.dir, "dispatcher.json"), []byte(`{"url":"https://factory.example.com"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	got := w.home()
	mustHave(t, got, "\nrepository: \"bitbucket.org/acme/shop, not checked yet (no captured repositories list on this machine)\"\n")
	if strings.Contains(got, "dispatcher") {
		t.Errorf("the home view with no captured repositories list has a Dispatcher line:\n%s", got)
	}

	w.cwd = t.TempDir()
	mustHave(t, w.home(), "\nrepository: none (this folder is not in a git repository with a remote)\n")
}

func TestTheHomeViewOfAnAgentSessionInACapturedRepositoryGivesItsAgentTasks(t *testing.T) {
	org := acme
	org.TaskLists = []string{"bitbucket.org/acme/shop"}
	org.DispatcherURL = "https://factory.example.com"
	w := newWorld(t, org)
	w.signIn()
	repo := w.gitRepo("origin=https://bitbucket.org/acme/shop.git")
	s := w.session(repo)
	s.keepList()
	w.claudeSession = s.id
	w.cwd = repo
	for _, args := range [][]string{{"add", "Write the home view", "--start"}, {"add", "Add help lines"}} {
		if code := w.run(append([]string{"task"}, args...)...); code != 0 {
			t.Fatalf("task %v: exit %d: %s", args, code, w.stderr)
		}
	}
	want := description +
		"signed_in[1]{organization,console,default,state}:\n  acme,\"" + w.oauth.URL() + "\",yes,signed in\n" +
		"repository: \"bitbucket.org/acme/shop, captured, task list on\"\n" +
		"uploads: \"1 uploaded, 0 failed, 0 not captured\"\n" +
		"tasks[2]{id,state,title}:\n" +
		"  t1,in_progress,Write the home view\n" +
		"  t2,queued,Add help lines\n" +
		"dispatcher: \"https://factory.example.com\"\n" +
		"help[3]:\n" +
		"  Run `solidtrace task add <title>` to add an Agent task\n" +
		"  Run `solidtrace runs list` to list the Runs of your Organization\n" +
		"  Run `solidtrace --help` for the commands, and `solidtrace <command> --help` for one\n"
	if got := w.home(); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

func TestTheHomeViewListsAtMostTwentyOpenAgentTasksAndCountsTheOthers(t *testing.T) {
	w := newWorld(t, acme)
	w.signIn()
	repo := w.gitRepo("origin=https://bitbucket.org/acme/shop.git")
	s := w.session(repo)
	s.keepList()
	w.claudeSession = s.id
	w.cwd = repo
	for i := 1; i <= 25; i++ {
		if code := w.run("task", "add", fmt.Sprintf("Step %d", i)); code != 0 {
			t.Fatalf("task add: exit %d: %s", code, w.stderr)
		}
	}
	for _, args := range [][]string{{"done", "t1"}, {"done", "t2"}, {"drop", "t3"}} {
		if code := w.run(append([]string{"task"}, args...)...); code != 0 {
			t.Fatalf("task %v: exit %d: %s", args, code, w.stderr)
		}
	}

	got := w.home()
	mustHave(t, got, "\ntasks[20]{id,state,title}:\n  t4,queued,Step 4\n", "\n  t23,queued,Step 23\n"+
		"tasks_not_listed: 2 open\ntasks_closed: \"2 done, 1 dropped\"\n",
		"\n  Run `solidtrace task list` to list all the Agent tasks\n")
	if strings.Contains(got, "t24,") {
		t.Errorf("the home view lists more than 20 open Agent tasks:\n%s", got)
	}
}

func TestTheHomeViewCountsTheFailedUploadsAndTellsWhereToSeeWhy(t *testing.T) {
	w := newWorld(t, acme)
	w.signIn()
	repo := w.gitRepo("origin=https://bitbucket.org/acme/shop.git")
	w.session(repo).keepList()
	w.agent.Set(func(f *fake.AgentAPI) { f.UploadsDown = true })
	failed := w.sessionWithID(otherID, repo)
	failed.write("", "{\"n\":1}\n")
	failed.stop()
	w.cwd = repo

	mustHave(t, w.home(), "\nuploads: \"1 uploaded, 1 failed, 0 not captured\"\n",
		"\n  Run `solidtrace capture status` to see why 1 Agent sessions failed\n")
}

func TestTheHomeViewSaysWhyItCannotCountTheUploads(t *testing.T) {
	w := newWorld(t, acme)
	w.cwd = t.TempDir()
	if err := os.MkdirAll(filepath.Dir(w.projectsDir()), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(w.projectsDir(), nil, 0o600); err != nil {
		t.Fatal(err)
	}

	got := w.home()
	mustHave(t, got, "\nuploads: \"not known: ", "not a directory\"\n")
	if strings.Contains(got, "capture status") {
		t.Errorf("the home view tells to see failed uploads:\n%s", got)
	}
}

func TestTheHomeViewGivesTheAgentTasksWhereTheTaskListIsOff(t *testing.T) {
	w := newWorld(t, acme)
	w.signIn()
	repo := w.gitRepo("origin=https://bitbucket.org/acme/shop.git")
	s := w.session(repo)
	s.keepList()
	w.claudeSession = s.id
	w.cwd = repo
	if code := w.run("task", "add", "Read the parser"); code != 0 {
		t.Fatalf("task add: exit %d: %s", code, w.stderr)
	}

	mustHave(t, w.home(), "\nrepository: \"bitbucket.org/acme/shop, captured, task list off\"\n",
		"\ntasks[1]{id,state,title}:\n  t1,queued,Read the parser\n",
		"\n  Run `solidtrace task add <title>` to add an Agent task\n")
}

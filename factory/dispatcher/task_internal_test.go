package dispatcher

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/solidtrace/cli/dispatcherapi"
)

// An Admin can change the Factory settings while a Run waits. The task
// call of a later Execution then names the Run's own repository, folder
// and base branch, as its start kept them: never the repository of one
// settings version and the folder of another.
func TestTheTaskNamesTheRunsRepositoryAndFolderAfterTheSettingsChange(t *testing.T) {
	w := newAdminWorld(t)
	d, now := w.d, w.clock()
	run := storedRun{Run: dispatcherapi.Run{ID: "r1", Organization: "example", Project: "shop", Prompt: "Fix the cart",
		State: dispatcherapi.StateQueued, CreatedAt: now}, organizationID: "7", projectID: "42",
		repository: "bitbucket.org/example/mono", folder: "apps/shop", baseBranch: "develop"}
	if err := d.store.insertRun(run); err != nil {
		t.Fatal(err)
	}
	if err := d.store.saveSettings("7", "42", "shop", dispatcherapi.SaveFactorySettings{
		Repository: "bitbucket.org/example/shop2", BaseBranch: "main"}, "", nil, person{id: "1", email: "ana@example.com"}, now); err != nil {
		t.Fatal(err)
	}
	if ok, err := d.store.addExecution(run.ID, "e-1", now); !ok || err != nil {
		t.Fatalf("add the Execution: %v %v", ok, err)
	}
	e, err := d.store.execution("e-1")
	if err != nil {
		t.Fatal(err)
	}

	rec := httptest.NewRecorder()
	d.task(rec, httptest.NewRequest("POST", "/task", nil), e)
	if rec.Code != http.StatusOK {
		t.Fatalf("the task call: %d %s", rec.Code, rec.Body)
	}
	var task dispatcherapi.Task
	if err := json.Unmarshal(rec.Body.Bytes(), &task); err != nil {
		t.Fatal(err)
	}
	if task.Repository != "bitbucket.org/example/mono" || task.CloneURL != "https://bitbucket.org/example/mono.git" ||
		task.Folder != "apps/shop" || task.BaseBranch != "develop" {
		t.Errorf("the task: repository %q, clone URL %q, folder %q, base branch %q; want the Run's",
			task.Repository, task.CloneURL, task.Folder, task.BaseBranch)
	}
}

// The task gives the Run's task list as its start kept it: an Admin's
// change of the Factory settings after the start applies to the next Runs
// only.
func TestTheTaskGivesTheRunsTaskListAfterTheSettingsChange(t *testing.T) {
	for _, taskList := range []bool{true, false} {
		w := newAdminWorld(t)
		d, now := w.d, w.clock()
		run := storedRun{Run: dispatcherapi.Run{ID: "r1", Organization: "example", Project: "shop", Prompt: "Fix the cart",
			State: dispatcherapi.StateQueued, CreatedAt: now}, organizationID: "7", projectID: "42",
			repository: "bitbucket.org/example/shop", taskList: taskList}
		if err := d.store.insertRun(run); err != nil {
			t.Fatal(err)
		}
		changed := !taskList
		if err := d.store.saveSettings("7", "42", "shop", dispatcherapi.SaveFactorySettings{
			Repository: "bitbucket.org/example/shop", TaskList: &changed}, "", nil, person{id: "1", name: "Ana"}, now); err != nil {
			t.Fatal(err)
		}
		if ok, err := d.store.addExecution(run.ID, "e-1", now); !ok || err != nil {
			t.Fatalf("add the Execution: %v %v", ok, err)
		}
		e, err := d.store.execution("e-1")
		if err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()
		d.task(rec, httptest.NewRequest("POST", "/task", nil), e)
		var task dispatcherapi.Task
		if err := json.Unmarshal(rec.Body.Bytes(), &task); rec.Code != http.StatusOK || err != nil {
			t.Fatalf("the task call: %d %s", rec.Code, rec.Body)
		}
		if task.TaskList != taskList {
			t.Errorf("the task list of a Run that started with %v, after a save of %v: %v", taskList, changed, task.TaskList)
		}
	}
}

// The started event of a take-over that starts the Agent session has the
// hash of the text that its wrapper gives the harness: the factory's note
// in the form of the Run's task list, and the task. A wrapper that gives
// no version (from before v0.28.0) gives the task alone.
func TestTheTakeOverHashIsOfTheNoteInTheFormOfTheRunsTaskList(t *testing.T) {
	for _, c := range []struct {
		name     string
		taskList bool
		version  string
		want     string
	}{
		{"the task list on", true, "v0.28.0", dispatcherapi.CommandsNote(true) + "Fix the cart"},
		{"the task list off", false, "dev", dispatcherapi.CommandsNote(false) + "Fix the cart"},
		{"a wrapper with no version", true, "", "Fix the cart"},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newAdminWorld(t)
			s, now := w.d.store, w.clock()
			run := storedRun{Run: dispatcherapi.Run{ID: "r-1", Organization: "example", Project: "shop",
				Prompt: "Fix the cart", State: dispatcherapi.StateQueued, CreatedAt: now}, organizationID: "7",
				projectID: "42", taskList: c.taskList, takeOverBy: actor{kind: actorPerson, id: "1", name: "Ana"}}
			if err := s.insertRun(run); err != nil {
				t.Fatal(err)
			}
			if ok, err := s.addExecution(run.ID, "t-1", now); !ok || err != nil {
				t.Fatalf("add the Execution: %v %v", ok, err)
			}
			if err := s.setPlace("t-1", dispatcherapi.TaskRequest{Version: c.version}); err != nil {
				t.Fatal(err)
			}
			if _, err := s.startExecution("t-1", now, defaultLimits); err != nil {
				t.Fatal(err)
			}
			var body string
			if err := s.db.QueryRow(`SELECT body FROM outbox WHERE body LIKE '%"event.kind":"execution_started"%'`).
				Scan(&body); err != nil {
				t.Fatal(err)
			}
			var event map[string]any
			if err := json.Unmarshal([]byte(body), &event); err != nil {
				t.Fatal(err)
			}
			if event["actor.name"] != "Ana" {
				t.Fatalf("the started event is not of Ana's take-over: %v", event)
			}
			if got := event["message.sha256"]; got != dispatcherapi.TextSHA256(c.want) {
				t.Errorf("the hash is %v, want that of %q", got, c.want)
			}
		})
	}
}

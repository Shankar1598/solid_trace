package dispatcher

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/solidtrace/cli/dispatcherapi"
)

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
	d.task(rec, httptest.NewRequest("POST", "/task", strings.NewReader("{}")), e)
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
		d.task(rec, httptest.NewRequest("POST", "/task", strings.NewReader("{}")), e)
		var task dispatcherapi.Task
		if err := json.Unmarshal(rec.Body.Bytes(), &task); rec.Code != http.StatusOK || err != nil {
			t.Fatalf("the task call: %d %s", rec.Code, rec.Body)
		}
		if task.TaskList != taskList {
			t.Errorf("the task list of a Run that started with %v, after a save of %v: %v", taskList, changed, task.TaskList)
		}
	}
}

func TestTheTaskGivesTheOrganizationURLOfTheRun(t *testing.T) {
	for _, c := range []struct {
		name, slug string
		takeOver   actor
	}{
		{"a headless Execution", "example", actor{}},
		{"a take-over", "example", actor{kind: actorPerson, id: "1", name: "Ana"}},
		{"a Run with no slug", "", actor{}},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newAdminWorld(t)
			saveShopSettings(t, w)
			if err := w.d.store.insertRun(storedRun{Run: dispatcherapi.Run{ID: "r1", Organization: c.slug, Project: "shop",
				Prompt: "Fix the cart", State: dispatcherapi.StateQueued, CreatedAt: w.clock()}, organizationID: "7",
				projectID: "42", takeOverBy: c.takeOver}); err != nil {
				t.Fatal(err)
			}
			if ok, err := w.d.store.addExecution("r1", "e-1", w.clock()); !ok || err != nil {
				t.Fatalf("add the Execution: %v %v", ok, err)
			}

			rec := callTask(t, w.d, "e-1")

			var task map[string]any
			if err := json.Unmarshal(rec.Body.Bytes(), &task); rec.Code != http.StatusOK || err != nil {
				t.Fatalf("the task call: %d %s", rec.Code, rec.Body)
			}
			var want any
			if c.slug != "" {
				want = w.solidTrace.URL() + "/" + c.slug
			}
			if got, has := task["organization_url"]; got != want || has != (want != nil) {
				t.Errorf("the task has the organization_url %v (%v), want %v", got, has, want)
			}
		})
	}
}

func TestTheTakeOverHashIsOfThePromptAsItIsWithTheTaskListOnOrOff(t *testing.T) {
	for _, c := range []struct {
		name     string
		taskList bool
		want     string
	}{
		{"the task list on", true, "Fix the cart"},
		{"the task list off", false, "Fix the cart"},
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
			if _, err := s.startExecution("t-1", now, defaultLimits, logsStart{}); err != nil {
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

func TestATaskEndsTheExecutionWhenItsConnectionIsNoLongerOfTheRepositorysForgeKind(t *testing.T) {
	w := newAdminWorld(t)
	d := w.d
	ana := person{id: "1", email: "ana@example.com"}
	if _, err := d.store.saveConnection("7", "shop", connection{kind: dispatcherapi.ForgeBitbucket, token: "t"}, ana, w.clock()); err != nil {
		t.Fatal(err)
	}
	id, _, err := d.store.connectionKind("7", "shop")
	if err != nil {
		t.Fatal(err)
	}
	if err := d.store.saveSettings("7", "42", "shop", dispatcherapi.SaveFactorySettings{
		Repository: "bitbucket.org/example/shop"}, id, nil, ana, w.clock()); err != nil {
		t.Fatal(err)
	}
	if _, err := d.store.saveConnection("7", "shop", connection{kind: NotionKind, token: "t"}, ana, w.clock()); err != nil {
		t.Fatal(err)
	}
	addMCPExecution(t, w, "r1", nil)

	rec := callTask(t, d, "r1-e")
	want := `the connection shop is of the kind "notion", which this Dispatcher does not know as a forge`
	var problem dispatcherapi.Problem
	if err := json.Unmarshal(rec.Body.Bytes(), &problem); rec.Code != http.StatusConflict || err != nil || problem.Error != want {
		t.Fatalf("the task call: %d %s, want 409 %q", rec.Code, rec.Body, want)
	}
	if run := runState(t, d.store, "r1"); run.State != dispatcherapi.StateFailed || run.Reason != want {
		t.Errorf("the Run is %s with %q, want failed with %q", run.State, run.Reason, want)
	}
}

func choiceRun(t *testing.T, w *adminWorld, model, effort string, file factoryFile) {
	t.Helper()
	s, now := w.d.store, w.clock()
	if err := s.insertRun(storedRun{Run: dispatcherapi.Run{ID: "r1", Organization: "example", Project: "shop",
		Prompt: "Fix the cart", State: dispatcherapi.StateQueued, CreatedAt: now, Model: model, Effort: effort},
		organizationID: "7", projectID: "42"}); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.addExecution("r1", "e-1", now); !ok || err != nil {
		t.Fatalf("add the Execution: %v %v", ok, err)
	}
	setFile(t, s, "e-1", file)
}

func setFile(t *testing.T, s *store, execution string, file factoryFile) {
	t.Helper()
	encoded, err := encodeFactoryFile(file)
	if err == nil {
		err = s.setFactoryFile(execution, encoded)
	}
	if err != nil {
		t.Fatal(err)
	}
}

func modelAndEffort(t *testing.T, d *Dispatcher, execution string) (string, string) {
	t.Helper()
	rec := callTaskAs(t, d, execution, "{}")
	var task dispatcherapi.Task
	if err := json.Unmarshal(rec.Body.Bytes(), &task); rec.Code != http.StatusOK || err != nil {
		t.Fatalf("the task call of %s: %d %s", execution, rec.Code, rec.Body)
	}
	return task.Model, task.Effort
}

func TestEachChoiceOfTheRunHasPriorityOverTheFactoryFileSeparately(t *testing.T) {
	for _, c := range []struct {
		name                  string
		model, effort         string
		file                  factoryFile
		wantModel, wantEffort string
	}{
		{"both chosen", "sonnet", "high", factoryFile{Model: "opus", Effort: "xhigh"}, "sonnet", "high"},
		{"only the model chosen", "sonnet", "", factoryFile{Model: "opus", Effort: "xhigh"}, "sonnet", "xhigh"},
		{"only the effort chosen", "", "low", factoryFile{Model: "opus"}, "opus", "low"},
		{"no choice and none in the file", "", "", factoryFile{}, "", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newAdminWorld(t)
			saveShopSettings(t, w)
			choiceRun(t, w, c.model, c.effort, c.file)
			if model, effort := modelAndEffort(t, w.d, "e-1"); model != c.wantModel || effort != c.wantEffort {
				t.Errorf("the task gives the model %q and the effort %q, want %q and %q", model, effort,
					c.wantModel, c.wantEffort)
			}
		})
	}
}

func TestATakeOverAndTheExecutionAfterAHandBackGetTheRunsChoice(t *testing.T) {
	w := newAdminWorld(t)
	handBackPeople(w)
	saveShopSettings(t, w)
	s := w.d.store
	choiceRun(t, w, "sonnet", "", factoryFile{Model: "opus", Effort: "xhigh"})
	if model, effort := modelAndEffort(t, w.d, "e-1"); model != "sonnet" || effort != "xhigh" {
		t.Fatalf("the first Execution gets %q and %q, want sonnet and xhigh", model, effort)
	}
	if _, err := s.db.Exec(`UPDATE executions SET workload = 'w-1' WHERE id = 'e-1'`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.takeOver("7", "r1", ana, "t-1", w.clock()); err != nil {
		t.Fatal(err)
	}
	if err := s.endExecution("e-1", dispatcherapi.ExecutionEnd{Reason: dispatcherapi.EndTakenOver}, w.clock()); err != nil {
		t.Fatal(err)
	}
	if model, effort := modelAndEffort(t, w.d, "t-1"); model != "sonnet" || effort != "xhigh" {
		t.Errorf("the take-over gets %q and %q, want sonnet and xhigh", model, effort)
	}

	if rec := handBackCall(w, "stk_ana", "r1", ""); rec.Code != http.StatusOK {
		t.Fatalf("the hand-back: %d %s", rec.Code, rec.Body)
	}
	if err := s.endExecution("t-1", dispatcherapi.ExecutionEnd{Reason: dispatcherapi.EndHandedBack}, w.clock()); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.addExecution("r1", "e-2", w.clock()); !ok || err != nil {
		t.Fatalf("add the Execution after the hand-back: %v %v", ok, err)
	}
	setFile(t, s, "e-2", factoryFile{Model: "haiku", Effort: "low"})
	if model, effort := modelAndEffort(t, w.d, "e-2"); model != "sonnet" || effort != "low" {
		t.Errorf("the Execution after the hand-back gets %q and %q, want sonnet and the new file's low", model, effort)
	}
}

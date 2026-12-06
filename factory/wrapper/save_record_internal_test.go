package wrapper

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/solidtrace/cli/dispatcherapi"
)

// recordingClient is a client of a fake Dispatcher that keeps the commit
// of each save that a dev environment's wrapper records (the saves
// call). A GET of the saves call gives them (recordedSaves).
func recordingClient(t *testing.T, execution string) *client {
	t.Helper()
	var mu sync.Mutex
	var commits []string
	path := dispatcherapi.Path + "/executions/" + execution + "/saves"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		var save dispatcherapi.SaveRecord
		switch {
		case r.URL.Path != path:
			http.Error(w, "unknown call", http.StatusNotFound)
		case r.Method == http.MethodGet:
			_ = json.NewEncoder(w).Encode(commits)
		case json.NewDecoder(r.Body).Decode(&save) != nil:
			http.Error(w, "bad body", http.StatusBadRequest)
		default:
			commits = append(commits, save.Commit)
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	t.Cleanup(server.Close)
	identity := filepath.Join(t.TempDir(), "identity")
	if err := os.WriteFile(identity, []byte("jwt"), 0o600); err != nil {
		t.Fatal(err)
	}
	return newClient(config{dispatcherURL: server.URL, execution: execution, identityFile: identity})
}

// The wrapper of a dev environment records the commit of each save
// before it pushes it, and pushes no commit that it could not record: a
// restore takes only a recorded commit, so the WIP ref keeps the save
// before. A task Run's wrapper records nothing.
func TestADevEnvironmentPushesOnlyASaveThatItRecorded(t *testing.T) {
	ctx := context.Background()
	e, remote := savingExecution(t, map[string]string{"app.txt": "one\n"}, asEnvironment)
	writeFiles(t, e.checkout, map[string]string{"app.txt": "two\n"})
	saved, err := e.saver.save(ctx, dispatcherapi.EndPreempted)
	if err != nil {
		t.Fatal(err)
	}
	ref := "refs/agent-wip/" + saveRunID
	if got := recordedSaves(t, e); !slices.Equal(got, []string{saved.Commit}) {
		t.Fatalf("the wrapper recorded %q, want the save %s", got, saved.Commit)
	}

	recorder := e.client
	e.client = newClient(config{dispatcherURL: "http://127.0.0.1:1", execution: "ex1",
		identityFile: recorder.identityFile})
	writeFiles(t, e.checkout, map[string]string{"app.txt": "three\n"})
	if _, err := e.saver.save(ctx, dispatcherapi.EndPreempted); err == nil ||
		!strings.Contains(err.Error(), "record the save in the Dispatcher") {
		t.Errorf("the save with no record: %v, want the failure of the record", err)
	}
	if got := gitRun(t, "--git-dir", remote, "rev-parse", ref); got != saved.Commit {
		t.Errorf("%s is at %s after a save that was not recorded, want the recorded save %s", ref, got, saved.Commit)
	}

	task, _ := savingExecution(t, map[string]string{"app.txt": "one\n"}, nil)
	writeFiles(t, task.checkout, map[string]string{"app.txt": "two\n"})
	if _, err := task.saver.save(ctx, dispatcherapi.EndPreempted); err != nil {
		t.Fatal(err)
	}
	if got := recordedSaves(t, task); len(got) != 0 {
		t.Errorf("the wrapper of a task Run recorded %q", got)
	}
}

// recordedSaves are the commits that the wrapper of e recorded.
func recordedSaves(t *testing.T, e *execution) []string {
	t.Helper()
	resp, err := http.Get(e.client.url + dispatcherapi.Path + "/executions/" + e.client.execution + "/saves")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var commits []string
	if err := json.NewDecoder(resp.Body).Decode(&commits); err != nil {
		t.Fatal(err)
	}
	return commits
}

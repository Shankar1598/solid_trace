package command_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/solidtrace/cli/dispatcherapi"
)

func TestProjectsSetWithOnlyThePRGateAndAnOlderDispatcherSavesNothingAndSaysToUpgrade(t *testing.T) {
	settings := shopGateSettings()
	delete(settings, "pr_gate")
	saves := 0
	older := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPut {
			saves++
			w.WriteHeader(http.StatusBadRequest)
			json.NewEncoder(w).Encode(dispatcherapi.Problem{
				Error: "the body must be a JSON object with repository, folder, base_branch and connection"})
			return
		}
		json.NewEncoder(w).Encode(settings)
	}

	code, out, stderr := dispatcherCLI(t, older, "projects", "set", "shop", "--pr-gate", "enforce")

	if code == 0 || out != "" || saves != 0 {
		t.Errorf("exit %d, %d saves\nstdout: %s\nstderr: %s\nwant a failure and no save", code, saves, out, stderr)
	}
	for _, part := range []string{"Dispatcher", "PR gate", "upgrade"} {
		if !strings.Contains(stderr, part) {
			t.Errorf("stderr has no %q: %s", part, stderr)
		}
	}
}

package wrapper

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
)

// The Seam 3 Dispatcher listens on loopback, which Go never sends through
// a proxy, so the proxy test cannot see a Dispatcher client that uses the
// proxy of the environment. On an agent machine the Dispatcher's private
// listener is not loopback, and the image sets HTTPS_PROXY.
func TestTheDispatcherClientUsesNoProxy(t *testing.T) {
	c := newClient(config{dispatcherURL: "http://10.100.0.3:8090"})
	for _, h := range []*http.Client{c.http, c.prHTTP} {
		transport, ok := h.Transport.(*http.Transport)
		if !ok {
			t.Fatalf("the Dispatcher client's transport is %T", h.Transport)
		}
		if transport.Proxy != nil {
			t.Error("the Dispatcher client can send its calls through the proxy of the wrapper's environment")
		}
	}
}

// The Dispatcher gives the forge up to PRBudget for a pr call. The
// wrapper waits longer for the answer, or a slow forge can open a PR
// that the agent is told failed.
func TestThePRCallWaitsLongerThanTheDispatchersForgeBudget(t *testing.T) {
	c := newClient(config{dispatcherURL: "http://10.100.0.3:8090"})
	if c.prHTTP.Timeout <= dispatcherapi.PRBudget {
		t.Errorf("the pr call's limit %s is not longer than the forge budget %s", c.prHTTP.Timeout, dispatcherapi.PRBudget)
	}
	if c.prHTTP.Timeout >= 4*time.Minute {
		t.Errorf("the pr call's limit %s is not inside the agent's 4-minute pr call", c.prHTTP.Timeout)
	}
}

// A Dispatcher from before SaveFailed or Saved refuses an end call with
// them. The end call then goes with neither, so that the Execution still
// ends.
func TestTheEndCallGoesWithNoSaveFailedToADispatcherThatDoesNotKnowIt(t *testing.T) {
	var got []bool
	dispatcher := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var end dispatcherapi.ExecutionEnd
		if err := json.NewDecoder(r.Body).Decode(&end); err != nil {
			t.Error(err)
		}
		got = append(got, end.SaveFailed || end.Saved)
		if end.SaveFailed || end.Saved {
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer dispatcher.Close()
	identity := filepath.Join(t.TempDir(), "jwt")
	if err := os.WriteFile(identity, []byte("jwt"), 0o600); err != nil {
		t.Fatal(err)
	}
	c := newClient(config{dispatcherURL: dispatcher.URL, execution: "ex1", identityFile: identity})

	for _, end := range []dispatcherapi.ExecutionEnd{{Reason: dispatcherapi.EndHandedBack, SaveFailed: true},
		{Reason: dispatcherapi.EndStopped, Saved: true}} {
		got = nil
		if _, err := c.end(context.Background(), end); err != nil {
			t.Errorf("the end call: %v", err)
		}
		if !slices.Equal(got, []bool{true, false}) {
			t.Errorf("the end calls of %+v had SaveFailed or Saved %v, want true, then false", end, got)
		}
	}
}

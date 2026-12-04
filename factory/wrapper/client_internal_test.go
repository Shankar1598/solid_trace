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

func TestThePRCallWaitsLongerThanTheDispatchersForgeBudget(t *testing.T) {
	c := newClient(config{dispatcherURL: "http://10.100.0.3:8090"})
	if c.prHTTP.Timeout <= dispatcherapi.PRBudget {
		t.Errorf("the pr call's limit %s is not longer than the forge budget %s", c.prHTTP.Timeout, dispatcherapi.PRBudget)
	}
	if c.prHTTP.Timeout >= 4*time.Minute {
		t.Errorf("the pr call's limit %s is not inside the agent's 4-minute pr call", c.prHTTP.Timeout)
	}
}

func TestTheEndCallGoesWithNoSaveFailedToADispatcherThatDoesNotKnowIt(t *testing.T) {
	var got []bool
	dispatcher := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var end dispatcherapi.ExecutionEnd
		if err := json.NewDecoder(r.Body).Decode(&end); err != nil {
			t.Error(err)
		}
		got = append(got, end.SaveFailed)
		if end.SaveFailed {
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer dispatcher.Close()
	identity := filepath.Join(t.TempDir(), "jwt")
	if err := os.WriteFile(identity, []byte("jwt"), 0o600); err != nil {
		t.Fatal(err)
	}
	c := newClient(config{dispatcherURL: dispatcher.URL, execution: "ex1", identityFile: identity})

	if _, err := c.end(context.Background(), dispatcherapi.ExecutionEnd{Reason: dispatcherapi.EndHandedBack,
		SaveFailed: true}); err != nil {
		t.Errorf("the end call: %v", err)
	}
	if !slices.Equal(got, []bool{true, false}) {
		t.Errorf("the end calls had SaveFailed %v, want true, then false", got)
	}
}

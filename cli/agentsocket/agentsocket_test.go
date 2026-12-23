package agentsocket_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/solidtrace/cli/agentapi"
	"github.com/solidtrace/cli/agentsocket"
	"github.com/solidtrace/cli/dispatcherapi"
)

func TestTheSocketPathsOfTheStageCalls(t *testing.T) {
	paths := map[string]string{agentsocket.StagePath: "/stage", agentsocket.TicketPath: "/ticket",
		agentsocket.StatusPath: "/status"}
	for got, want := range paths {
		if got != want {
			t.Errorf("a socket path is %q, want %q", got, want)
		}
	}
}

func serveOnSocket(t *testing.T, handler http.HandlerFunc) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "agentsocket-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	path := filepath.Join(dir, "agent.sock")
	listener, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: handler}
	go server.Serve(listener)
	t.Cleanup(func() { server.Close() })
	return path
}

func TestARefusedCallGivesAnErrorWithTheStatusAndTheMessage(t *testing.T) {
	path := serveOnSocket(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		json.NewEncoder(w).Encode(dispatcherapi.Problem{Error: "the agent's socket has no POST " + r.URL.Path})
	})

	err := agentsocket.Report(context.Background(), path, dispatcherapi.Report{Outcome: dispatcherapi.OutcomeDone})

	var refused agentsocket.Error
	if !errors.As(err, &refused) {
		t.Fatalf("the error %v (%T) is not an agentsocket.Error", err, err)
	}
	want := agentsocket.Error{Status: http.StatusNotFound, Message: "the agent's socket has no POST /report"}
	if refused != want {
		t.Errorf("the error is %+v, want %+v", refused, want)
	}
	if err.Error() != want.Message {
		t.Errorf("the error's text is %q, want the wrapper's message %q", err.Error(), want.Message)
	}
}

func TestACallOutsideARunIsNotAnAgentsocketError(t *testing.T) {
	err := agentsocket.Report(context.Background(), "", dispatcherapi.Report{Outcome: dispatcherapi.OutcomeDone})

	var refused agentsocket.Error
	if !errors.Is(err, agentsocket.ErrNotInARun) || errors.As(err, &refused) {
		t.Errorf("the error outside a Run is %v (%T), want ErrNotInARun", err, err)
	}
}

func TestTheIngestAPIsClientMakesTheArtifactCallsOnTheSocketWithNoToken(t *testing.T) {
	type call struct{ request, body, authorization string }
	var calls []call
	path := serveOnSocket(t, func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		calls = append(calls, call{r.Method + " " + r.RequestURI, string(body), r.Header.Get("Authorization")})
		if r.Method == http.MethodDelete {
			w.WriteHeader(http.StatusConflict)
			json.NewEncoder(w).Encode(dispatcherapi.Problem{Error: "the Execution is ending"})
			return
		}
		json.NewEncoder(w).Encode(agentapi.Artifact{ID: "a-1", ByteSize: int64(len(body))})
	})
	defer func() {
		if p := recover(); p != nil {
			t.Fatalf("a client with no Tokens panics: %v", p)
		}
	}()
	client := &agentapi.Client{IngestURL: "http://agent-socket", HTTP: agentsocket.Client(path), Version: "v1"}
	ctx, removed := context.Background(), ""

	added, addErr := client.AddArtifact(ctx, "s-1", "The cart", []byte("# Cart"))
	changed, changeErr := client.ChangeArtifact(ctx, "a-1", &removed, nil)
	_, deleteErr := client.DeleteArtifact(ctx, "a-1")

	if want := (agentapi.Artifact{ID: "a-1", ByteSize: 6}); addErr != nil || added != want {
		t.Errorf("the add gives %+v and %v, want %+v", added, addErr, want)
	}
	if want := (agentapi.Artifact{ID: "a-1"}); changeErr != nil || changed != want {
		t.Errorf("the change gives %+v and %v, want %+v", changed, changeErr, want)
	}
	var refused *agentapi.Error
	if !errors.As(deleteErr, &refused) || refused.Status != http.StatusConflict || refused.Message != "the Execution is ending" {
		t.Errorf("the delete gives %v, want the wrapper's 409 with its message", deleteErr)
	}
	want := []call{
		{request: "POST /api/agent/v1/agent-sessions/s-1/artifacts?caption=The+cart", body: "# Cart"},
		{request: "PATCH /api/agent/v1/artifacts/a-1?caption="},
		{request: "DELETE /api/agent/v1/artifacts/a-1"},
	}
	if !reflect.DeepEqual(calls, want) {
		t.Errorf("the socket got %+v, want %+v", calls, want)
	}
}

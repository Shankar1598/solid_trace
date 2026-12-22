package agentsocket_test

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"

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

func TestARefusedCallGivesAnErrorWithTheStatusAndTheMessage(t *testing.T) {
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
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		json.NewEncoder(w).Encode(dispatcherapi.Problem{Error: "the agent's socket has no POST " + r.URL.Path})
	})}
	go server.Serve(listener)
	t.Cleanup(func() { server.Close() })

	err = agentsocket.Report(context.Background(), path, dispatcherapi.Report{Outcome: dispatcherapi.OutcomeDone})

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

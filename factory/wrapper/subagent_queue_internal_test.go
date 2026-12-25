package wrapper

import (
	"context"
	"net/http"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/solidtrace/cli/agentsocket"
	"github.com/solidtrace/cli/dispatcherapi"
)

func subagentSenders() int {
	stacks := make([]byte, 1<<22)
	stacks = stacks[:runtime.Stack(stacks, true)]
	return strings.Count(string(stacks), ").sendSubagentEvents(")
}

func waitForSubagentSenders(t *testing.T, want int) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for subagentSenders() != want {
		if time.Now().After(deadline) {
			t.Fatalf("%d goroutines send the events of subagents after 10 s, want %d", subagentSenders(), want)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestTheEndOfAnExecutionStopsTheSubagentQueueWithNoWait(t *testing.T) {
	shutdown := func(t *testing.T, _ *execution, server *http.Server) {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := server.Shutdown(ctx); err != nil {
			t.Fatal(err)
		}
	}
	marker := func(_ *testing.T, e *execution, _ *http.Server) { e.setMarker(dispatcherapi.EndPreempted) }
	for name, c := range map[string]struct {
		// hangs is a Dispatcher that does not answer. Else it answers 500,
		// and the queue waits for its next try.
		hangs bool
		end   func(*testing.T, *execution, *http.Server)
	}{
		"the server's stop during a call":     {true, shutdown},
		"the server's stop between two tries": {false, shutdown},
		"the marker of a preemption":          {true, marker},
	} {
		t.Run(name, func(t *testing.T) {
			release := make(chan struct{})
			e, _ := executionWithScript(t, &fakeBoundary{emptyAfter: 1}, func(string, []byte) (int, any) {
				if c.hangs {
					<-release
				}
				return http.StatusInternalServerError, struct{}{}
			})
			t.Cleanup(func() { close(release) })
			// The other tests of the package leave their senders.
			before := subagentSenders()
			server, err := e.serveSocket(nil)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { server.Close() })
			waitForSubagentSenders(t, before+1)
			err = agentsocket.Subagent(context.Background(), e.cfg.socket(),
				dispatcherapi.SubagentEvent{Kind: dispatcherapi.SubagentStart, ToolUseID: "t1"})
			if err != nil {
				t.Fatal(err)
			}
			time.Sleep(100 * time.Millisecond) // the first call is on its way

			c.end(t, e, server)

			waitForSubagentSenders(t, before)
		})
	}
}

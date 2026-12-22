package wrapper

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
)

const prCallBody = `{"title":"Fix the cart","description":"Fixed"}`

// Which answers of the Dispatcher make the wrapper send the pr call again
// without head_commit: a 400 only. A 409 or a 502 is not about the field,
// and the forge may have the PR already.
func TestOnlyA400ToAPRCallWithTheHeadCommitGivesTheCallAgainWithoutIt(t *testing.T) {
	tests := []struct {
		name         string
		first        int
		wantCalls    int
		wantStatus   int
		wantMessage  string
		secondStatus int
	}{
		{name: "409", first: http.StatusConflict, wantCalls: 1, wantStatus: http.StatusConflict, wantMessage: "the PR is open"},
		{name: "502", first: http.StatusBadGateway, wantCalls: 1, wantStatus: http.StatusBadGateway, wantMessage: "the forge is down"},
		{name: "400 and then 200", first: http.StatusBadRequest, wantCalls: 2, wantStatus: http.StatusOK, secondStatus: http.StatusOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e, d := executionWithScript(t, &fakeBoundary{emptyAfter: 1}, func(_ string, body []byte) (int, any) {
				if strings.Contains(string(body), `"head_commit"`) {
					return tt.first, dispatcherapi.Problem{Error: tt.wantMessage}
				}
				return tt.secondStatus, openedPR
			})
			tip := prCheckout(t, e)
			post := onSocket(t, e)

			status, body := post("/pr", prCallBody)

			if status != tt.wantStatus {
				t.Errorf("the agent got %d %s, want %d", status, body, tt.wantStatus)
			}
			if tt.wantMessage != "" && problemOf(body) != tt.wantMessage {
				t.Errorf("the agent got the message %q, want %q", problemOf(body), tt.wantMessage)
			}
			got := prBodies(t, d)
			if len(got) != tt.wantCalls {
				t.Fatalf("the Dispatcher got %d pr calls %+v, want %d", len(got), got, tt.wantCalls)
			}
			if got[0].HeadCommit != tip {
				t.Errorf("the first pr call has head_commit %q, want the tip %q", got[0].HeadCommit, tip)
			}
			if tt.wantCalls == 2 && got[1].HeadCommit != "" {
				t.Errorf("the second pr call has head_commit %q, want none", got[1].HeadCommit)
			}
		})
	}
}

// A 400 that is about the text (a bad title) comes again on the second call.
// The agent must get that 400 with its message, to correct the title.
func TestA400ThatTheSecondPRCallGetsAlsoGoesToTheAgentWithItsMessage(t *testing.T) {
	const message = "the title must not be empty"
	e, d := executionWithScript(t, &fakeBoundary{emptyAfter: 1}, func(string, []byte) (int, any) {
		return http.StatusBadRequest, dispatcherapi.Problem{Error: message}
	})
	prCheckout(t, e)
	post := onSocket(t, e)

	status, body := post("/pr", `{"title":"","description":"Fixed"}`)

	if status != http.StatusBadRequest || problemOf(body) != message {
		t.Errorf("the agent got %d %s, want 400 with the message %q", status, body, message)
	}
	if n := len(prBodies(t, d)); n != 2 {
		t.Errorf("the Dispatcher got %d pr calls, want 2: one with head_commit, one without", n)
	}
}

// The wrapper cannot reach the Dispatcher: the agent must get an error that
// is not 404, because its CLI reads a 404 as "the factory does not know the
// call".
func TestAStageCallThatCannotReachTheDispatcherGivesAnErrorThatIsNot404(t *testing.T) {
	e, _ := executionWithScript(t, &fakeBoundary{emptyAfter: 1}, func(string, []byte) (int, any) {
		return http.StatusOK, dispatcherapi.StageAnswer{Applied: true}
	})
	gone := httptest.NewServer(http.NotFoundHandler())
	e.client.url = gone.URL
	gone.Close()
	post := onSocket(t, e)

	for _, r := range stageRoutes {
		status, body := post(r.route, r.body)

		if status != http.StatusBadGateway {
			t.Errorf("POST %s: %d %s, want 502", r.route, status, body)
		}
		if message := problemOf(body); !strings.Contains(message, "the wrapper could not send the call") ||
			strings.Contains(message, "does not know") {
			t.Errorf("POST %s: the message is %q, want \"the wrapper could not send the call\"", r.route, message)
		}
	}
}

// The marker comes while the call is at the Dispatcher: the call stops, and
// the agent gets a 409 that names the command that it ran.
func TestAStageCallThatTheMarkerStopsGivesA409ThatNamesTheCommand(t *testing.T) {
	commands := map[string]string{"/stage": "stage", "/ticket": "ticket", "/status": "status"}
	for _, r := range stageRoutes {
		t.Run(r.route, func(t *testing.T) {
			release := make(chan struct{})
			var e *execution
			e, _ = executionWithScript(t, &fakeBoundary{emptyAfter: 1}, func(string, []byte) (int, any) {
				e.setMarker(dispatcherapi.EndPreempted)
				select {
				case <-release:
				case <-time.After(10 * time.Second):
				}
				return http.StatusOK, dispatcherapi.StageAnswer{Applied: true}
			})
			t.Cleanup(func() { close(release) })
			post := onSocket(t, e)

			status, body := post(r.route, r.body)

			if status != http.StatusConflict {
				t.Fatalf("POST %s: %d %s, want 409", r.route, status, body)
			}
			if message := problemOf(body); !strings.Contains(message, "the "+commands[r.route]+" call stopped") {
				t.Errorf("POST %s: the message is %q, want it to name the %s call", r.route, message, commands[r.route])
			}
		})
	}
}

// The refusal of a call that comes while the Execution ends also names the
// command that the agent ran: status, not the Dispatcher's verb "stages".
func TestARefusedStatusCallNamesTheStatusCommand(t *testing.T) {
	e, _ := executionWithScript(t, &fakeBoundary{emptyAfter: 1}, func(string, []byte) (int, any) {
		return http.StatusOK, dispatcherapi.Stages{}
	})
	e.mu.Lock()
	e.ending = true
	e.mu.Unlock()
	post := onSocket(t, e)

	status, body := post("/status", `{}`)

	if message := problemOf(body); status != http.StatusConflict || !strings.Contains(message, "a status call") ||
		strings.Contains(message, "stages") {
		t.Errorf("POST /status: %d %q, want 409 with \"a status call\" and no \"stages\"", status, message)
	}
}

// A body that is not JSON gets a 400 with the usage, and no call goes to
// the Dispatcher.
func TestAStageCallWithABodyThatIsNotJSONGets400WithTheUsage(t *testing.T) {
	e, d := executionWithScript(t, &fakeBoundary{emptyAfter: 1}, func(string, []byte) (int, any) {
		return http.StatusOK, dispatcherapi.StageAnswer{Applied: true}
	})
	post := onSocket(t, e)

	for _, r := range stageRoutes[:2] {
		status, body := post(r.route, "this is not JSON")

		if status != http.StatusBadRequest || !strings.Contains(problemOf(body), "the body must be a JSON object") {
			t.Errorf("POST %s: %d %s, want 400 with \"the body must be a JSON object\"", r.route, status, body)
		}
		if n := len(d.got(r.verb)); n != 0 {
			t.Errorf("POST %s: the Dispatcher got %d %s calls, want none", r.route, n, r.verb)
		}
	}
}

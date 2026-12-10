package dispatcher

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
)

func startStepsOfGet(t *testing.T, w *adminWorld, id string) string {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, dispatcherapi.Path+"/runs/"+id, nil)
	req.Header.Set("Authorization", "Bearer stk_ana")
	rec := httptest.NewRecorder()
	w.d.Handler().ServeHTTP(rec, req)
	var run map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &run); rec.Code != http.StatusOK || err != nil {
		t.Fatalf("get the Run %s: %d %s", id, rec.Code, rec.Body)
	}
	return string(run["start_steps"])
}

func stepsWorld(t *testing.T) *adminWorld {
	t.Helper()
	w := newAdminWorld(t)
	w.person("stk_ana", "member")
	return w
}

func wantSteps(t *testing.T, w *adminWorld, id, when, want string) {
	t.Helper()
	if got := startStepsOfGet(t, w, id); got != want {
		t.Errorf("%s: start_steps is\n%s\nwant\n%s", when, got, want)
	}
}

func TestADevEnvironmentGivesEachStartStepWithTheTimeThatItReachedIt(t *testing.T) {
	w := stepsWorld(t)
	s := w.d.store
	newEnvironment(t, s, "r1", w.clock())
	w.advance(time.Second)
	if ok, err := s.addExecution("r1", "e1", w.clock()); !ok || err != nil {
		t.Fatalf("add the Execution: %v %v", ok, err)
	}
	wantSteps(t, w, "r1", "queued, with no VM", `[{"step":"queued","at":"2026-11-14T09:00:00Z"},`+
		`{"step":"VM created"},{"step":"placed"},{"step":"started"},{"step":"cloned"},{"step":"setup returned"},`+
		`{"step":"shell ready"}]`)

	w.advance(9 * time.Second)
	if err := s.recordVMCommand(vmCommand{op: vmCreate, run: "r1", vm: environmentVM("r1"),
		machineKind: "dev-us-east1"}, nil, w.clock()); err != nil {
		t.Fatal(err)
	}
	wantSteps(t, w, "r1", "queued, with a VM and no placement", `[{"step":"queued","at":"2026-11-14T09:00:00Z"},`+
		`{"step":"VM created","at":"2026-11-14T09:00:10Z"},{"step":"placed"},{"step":"started"},{"step":"cloned"},`+
		`{"step":"setup returned"},{"step":"shell ready"}]`)

	w.advance(54 * time.Second)
	if err := s.markPlaced("e1", w.clock()); err != nil {
		t.Fatal(err)
	}
	w.advance(5 * time.Second)
	if _, err := s.startExecution("e1", w.clock(), defaultLimits, logsStart{}); err != nil {
		t.Fatal(err)
	}
	for _, step := range []string{dispatcherapi.StepCloned, dispatcherapi.StepSetup, dispatcherapi.StepReady} {
		w.advance(10 * time.Second)
		if err := s.recordStartStep("e1", dispatcherapi.StartStep{Step: step, At: w.clock()}, w.clock()); err != nil {
			t.Fatal(err)
		}
	}
	wantSteps(t, w, "r1", "at shell ready", `[{"step":"queued","at":"2026-11-14T09:00:00Z"},`+
		`{"step":"VM created","at":"2026-11-14T09:00:10Z"},{"step":"placed","at":"2026-11-14T09:01:04Z"},`+
		`{"step":"started","at":"2026-11-14T09:01:09Z"},{"step":"cloned","at":"2026-11-14T09:01:19Z"},`+
		`{"step":"setup returned","at":"2026-11-14T09:01:29Z"},{"step":"shell ready","at":"2026-11-14T09:01:39Z"}]`)

	if err := s.stopRun("7", "r1", ana, "stopped by "+ana.name, w.clock()); err != nil {
		t.Fatal(err)
	}
	wantSteps(t, w, "r1", "stopped, with its Execution not yet ended", "")
	if err := s.endExecution("e1", dispatcherapi.ExecutionEnd{Reason: dispatcherapi.EndStopped}, w.clock()); err != nil {
		t.Fatal(err)
	}
	wantSteps(t, w, "r1", "stopped", "")
}

func TestATakeOverOfARunningRunHasNoVMAndNoPlacement(t *testing.T) {
	w := stepsWorld(t)
	s := w.d.store
	startedExecution(t, w)
	wantSteps(t, w, "r-1", "headless", "")

	if err := s.setWorkload("e-1", "w-1"); err != nil {
		t.Fatal(err)
	}
	w.advance(time.Minute)
	if _, err := s.takeOver("7", "r-1", ana, "t-1", w.clock(), DefaultTakeOverAttach); err != nil {
		t.Fatal(err)
	}
	wantSteps(t, w, "r-1", "asked", `[{"step":"queued","at":"2026-11-14T09:01:00Z"},{"step":"started"},`+
		`{"step":"shell ready"}]`)

	w.advance(3 * time.Second)
	if _, err := s.startExecution("t-1", w.clock(), defaultLimits, logsStart{}); err != nil {
		t.Fatal(err)
	}
	w.advance(2 * time.Second)
	readyShell(t, s, "t-1", w.clock())
	wantSteps(t, w, "r-1", "at shell ready", `[{"step":"queued","at":"2026-11-14T09:01:00Z"},`+
		`{"step":"started","at":"2026-11-14T09:01:03Z"},{"step":"shell ready","at":"2026-11-14T09:01:05Z"}]`)

	if err := s.endExecution("t-1", dispatcherapi.ExecutionEnd{Reason: dispatcherapi.EndHandedBack},
		w.clock()); err != nil {
		t.Fatal(err)
	}
	wantSteps(t, w, "r-1", "after the take-over ended", "")
}

func TestAQueuedTakeOverStartsItsStepsWhenThePersonAskedForIt(t *testing.T) {
	w := stepsWorld(t)
	s := w.d.store
	startedExecution(t, w)
	if err := s.endExecution("e-1", dispatcherapi.ExecutionEnd{Reason: dispatcherapi.EndHarnessExited},
		w.clock()); err != nil {
		t.Fatal(err)
	}
	setState(t, s, "r-1", dispatcherapi.StateWaitingOnPerson)
	wantSteps(t, w, "r-1", "waiting on a person", "")

	w.advance(time.Hour)
	if queued, err := s.takeOver("7", "r-1", ana, "unused", w.clock(), DefaultTakeOverAttach); !queued || err != nil {
		t.Fatalf("the take-over: queued %v, %v", queued, err)
	}
	w.advance(time.Minute)
	if ok, err := s.addExecution("r-1", "t-1", w.clock()); !ok || err != nil {
		t.Fatalf("add the Execution: %v %v", ok, err)
	}
	wantSteps(t, w, "r-1", "queued", `[{"step":"queued","at":"2026-11-14T10:00:00Z"},{"step":"placed"},`+
		`{"step":"started"},{"step":"shell ready"}]`)
}

func TestAStartInATerminalHasNoStepsOfTheWrapperBeforeShellReady(t *testing.T) {
	w := stepsWorld(t)
	s := w.d.store
	run := storedRun{Run: dispatcherapi.Run{ID: "r-1", Organization: "example", Project: "shop", Prompt: "Fix the cart",
		State: dispatcherapi.StateQueued, CreatedAt: w.clock()}, organizationID: "7", projectID: "42", takeOverBy: ana}
	if err := s.insertRun(run); err != nil {
		t.Fatal(err)
	}
	wantSteps(t, w, "r-1", "with no Execution", `[{"step":"queued","at":"2026-11-14T09:00:00Z"},{"step":"placed"},`+
		`{"step":"started"},{"step":"shell ready"}]`)

	if ok, err := s.addExecution("r-1", "e-1", w.clock()); !ok || err != nil {
		t.Fatalf("add the Execution: %v %v", ok, err)
	}
	w.advance(30 * time.Second)
	if err := s.markPlaced("e-1", w.clock()); err != nil {
		t.Fatal(err)
	}
	wantSteps(t, w, "r-1", "placed", `[{"step":"queued","at":"2026-11-14T09:00:00Z"},`+
		`{"step":"placed","at":"2026-11-14T09:00:30Z"},{"step":"started"},{"step":"shell ready"}]`)
}

func TestALostVMQueuesANewStartOnlyAfterTheWrapperStarted(t *testing.T) {
	for _, c := range []struct {
		name    string
		started bool
		want    string
	}{
		{"after the wrapper started", true, `[{"step":"queued","at":"2026-11-14T10:00:00Z"},{"step":"placed"},` +
			`{"step":"started"},{"step":"cloned"},{"step":"setup returned"},{"step":"shell ready"}]`},
		{"before the wrapper started", false, `[{"step":"queued","at":"2026-11-14T09:00:00Z"},` +
			`{"step":"VM created","at":"2026-11-14T09:00:00Z"},{"step":"placed"},{"step":"started"},` +
			`{"step":"cloned"},{"step":"setup returned"},{"step":"shell ready"}]`},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := stepsWorld(t)
			s := w.d.store
			environmentRun(t, s, w.clock(), c.started)
			if err := s.recordVMCommand(vmCommand{op: vmCreate, run: "r1", vm: environmentVM("r1"),
				machineKind: "dev-us-east1"}, nil, w.clock()); err != nil {
				t.Fatal(err)
			}
			w.advance(time.Hour)
			if _, err := s.loseMachine("e1", w.clock()); err != nil {
				t.Fatal(err)
			}
			wantSteps(t, w, "r1", "waiting for the VM", c.want)
		})
	}
}

func TestARunThatEndedBeforeShellReadyGivesTheStepsOfItsLastStart(t *testing.T) {
	w := stepsWorld(t)
	s := w.d.store
	newEnvironment(t, s, "r1", w.clock())
	if ok, err := s.addExecution("r1", "e1", w.clock()); !ok || err != nil {
		t.Fatalf("add the Execution: %v %v", ok, err)
	}
	w.advance(10 * time.Second)
	if err := s.recordVMCommand(vmCommand{op: vmCreate, run: "r1", vm: environmentVM("r1"),
		machineKind: "dev-us-east1"}, nil, w.clock()); err != nil {
		t.Fatal(err)
	}
	w.advance(10 * time.Second)
	if err := s.markPlaced("e1", w.clock()); err != nil {
		t.Fatal(err)
	}
	w.advance(10 * time.Second)
	if _, err := s.startExecution("e1", w.clock(), defaultLimits, logsStart{}); err != nil {
		t.Fatal(err)
	}
	w.advance(10 * time.Second)
	if err := s.recordStartStep("e1", dispatcherapi.StartStep{Step: dispatcherapi.StepCloned, At: w.clock()},
		w.clock()); err != nil {
		t.Fatal(err)
	}
	if err := s.endExecution("e1", dispatcherapi.ExecutionEnd{Reason: dispatcherapi.EndSetupFailed,
		Error: "the setup command failed: exit status 7"}, w.clock()); err != nil {
		t.Fatal(err)
	}
	if got := runState(t, s, "r1"); !slices.Contains(endedStates, got.State) {
		t.Fatalf("the Run is %s after its setup failed, want an ended state", got.State)
	}
	wantSteps(t, w, "r1", "ended at the setup", `[{"step":"queued","at":"2026-11-14T09:00:00Z"},`+
		`{"step":"VM created","at":"2026-11-14T09:00:10Z"},{"step":"placed","at":"2026-11-14T09:00:20Z"},`+
		`{"step":"started","at":"2026-11-14T09:00:30Z"},{"step":"cloned","at":"2026-11-14T09:00:40Z"},`+
		`{"step":"setup returned"},{"step":"shell ready"}]`)
}

func TestAnEndedHeadlessRunGivesNoStartSteps(t *testing.T) {
	w := stepsWorld(t)
	s := w.d.store
	startedExecution(t, w)
	if err := s.endExecution("e-1", dispatcherapi.ExecutionEnd{Reason: dispatcherapi.EndSetupFailed,
		Error: "the task has no account token"}, w.clock()); err != nil {
		t.Fatal(err)
	}
	setState(t, s, "r-1", dispatcherapi.StateFailed)
	wantSteps(t, w, "r-1", "failed", "")
}

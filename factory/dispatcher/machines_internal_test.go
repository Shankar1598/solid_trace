package dispatcher

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
)

func TestTheStateOfAMachine(t *testing.T) {
	for _, c := range []struct {
		name  string
		facts machineFacts
		want  dispatcherapi.MachineState
	}{
		{"a create that failed", machineFacts{environment: true, createError: "no capacity"}, dispatcherapi.MachineStateFailed},
		{"a create that waits", machineFacts{environment: true, createError: "waiting for a data disk"}, dispatcherapi.MachineStateStarting},
		{"a delete that failed", machineFacts{environment: true, leaving: true, deleteError: "no permission", node: RunnerMachineReady}, dispatcherapi.MachineStateFailed},
		{"a delete that failed after a create that waited", machineFacts{environment: true, leaving: true,
			createError: "waiting for a data disk", deleteError: "no permission"}, dispatcherapi.MachineStateFailed},
		{"an ended dev environment", machineFacts{environment: true, leaving: true, node: RunnerMachineReady}, dispatcherapi.MachineStateDeleting},
		{"an ended dev environment with a down node", machineFacts{environment: true, leaving: true, node: RunnerMachineDown}, dispatcherapi.MachineStateDeleting},
		{"a dev environment that waits for its VM", machineFacts{environment: true, awaited: true}, dispatcherapi.MachineStateLost},
		{"a dev environment with a down node", machineFacts{environment: true, node: RunnerMachineDown}, dispatcherapi.MachineStateLost},
		{"an Execution on a down node", machineFacts{inUse: true, node: RunnerMachineDown}, dispatcherapi.MachineStateLost},
		{"a dev environment with no node yet", machineFacts{environment: true}, dispatcherapi.MachineStateStarting},
		{"a dev environment with a node and no Execution", machineFacts{environment: true, node: RunnerMachineReady}, dispatcherapi.MachineStateStarting},
		{"a dev environment in use", machineFacts{environment: true, inUse: true, node: RunnerMachineReady}, dispatcherapi.MachineStateInUse},
		{"a factory VM in use", machineFacts{inUse: true, node: RunnerMachineReady}, dispatcherapi.MachineStateInUse},
		{"a VM in use that the Runner did not name", machineFacts{inUse: true}, dispatcherapi.MachineStateInUse},
		{"a node that starts", machineFacts{node: RunnerMachineStarting}, dispatcherapi.MachineStateStarting},
		{"a ready node that nothing uses", machineFacts{node: RunnerMachineReady}, dispatcherapi.MachineStateIdle},
		{"a down node that nothing uses", machineFacts{node: RunnerMachineDown}, ""},
	} {
		if got, shown := c.facts.state(); got != c.want || shown != (c.want != "") {
			t.Errorf("%s: %q, %v; want %q", c.name, got, shown, c.want)
		}
	}
}

type machinesRunner struct {
	jwtRunner
	machines func(context.Context) ([]RunnerMachine, error)
}

func (r machinesRunner) Machines(ctx context.Context) ([]RunnerMachine, error) {
	return r.machines(ctx)
}

type machinesWorld struct{ *adminWorld }

func newMachinesWorld(t *testing.T, nodes ...RunnerMachine) machinesWorld {
	t.Helper()
	w := machinesWorld{emptyListWorld(t)}
	w.d.config.MachineKinds = []MachineKind{{Name: "standard"}, {Name: "dev", Purpose: PurposeEnvironment, Max: 9}}
	w.runner(func(context.Context) ([]RunnerMachine, error) { return nodes, nil })
	return w
}

func (w machinesWorld) runner(machines func(context.Context) ([]RunnerMachine, error)) {
	w.d.runner = machinesRunner{machines: machines}
}

func (w machinesWorld) environment(id, vm, set string) {
	w.t.Helper()
	w.listed(id, w.ago(time.Hour), w.ago(time.Hour), `kind = 'environment', title = 'Dev environment', machine_kind = 'dev',
		state = 'taken_over', vm = '`+vm+`'`)
	w.exec(`INSERT INTO vms (name, run_id, machine_kind, created_at) VALUES (?, ?, 'dev', ?)`, vm, id,
		w.ago(50*time.Minute).UnixMicro())
	if set != "" {
		w.exec(`UPDATE vms SET `+set+` WHERE name = ?`, vm)
	}
}

func (w machinesWorld) execution(run, state, vm string) {
	w.t.Helper()
	w.exec(`INSERT INTO executions (id, run_id, state, dispatched_at, vm, zone, factory_file)
		VALUES (?, ?, ?, ?, ?, 'zone-b', '{"machine_kind":"standard"}')`, "e-"+run+state, run, state,
		w.ago(time.Hour).UnixMicro(), vm)
}

func (w machinesWorld) get(token string) dispatcherapi.Machines {
	w.t.Helper()
	req := httptest.NewRequest(http.MethodGet, dispatcherapi.Path+"/machines", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	w.d.Handler().ServeHTTP(rec, req)
	var answer dispatcherapi.Machines
	if err := json.Unmarshal(rec.Body.Bytes(), &answer); err != nil || rec.Code != http.StatusOK {
		w.t.Fatalf("GET /machines: %d %s, want 200", rec.Code, rec.Body)
	}
	return answer
}

// summary has "vm state run" for each machine, in the order of the answer.
func summary(answer dispatcherapi.Machines) []string {
	lines := []string{}
	for _, m := range answer.Machines {
		run := "-"
		if m.Run != nil {
			run = m.Run.ID
		}
		lines = append(lines, strings.Join([]string{m.VM, string(m.State), run}, " "))
	}
	return lines
}

func wantMachines(t *testing.T, answer dispatcherapi.Machines, want ...string) {
	t.Helper()
	if got := summary(answer); !reflect.DeepEqual(got, want) {
		t.Errorf("the machines are %q, want %q", got, want)
	}
}

func TestTheMachinesJoinTheNodesOfTheRunnerWithTheRuns(t *testing.T) {
	w := newMachinesWorld(t,
		RunnerMachine{VM: "env-ana", MachineKind: "dev", Status: RunnerMachineReady},
		RunnerMachine{VM: "env-gone", MachineKind: "dev", Status: RunnerMachineDown},
		RunnerMachine{VM: "env-going", MachineKind: "dev", Status: RunnerMachineReady},
		RunnerMachine{VM: "env-leaked", MachineKind: "dev", Status: RunnerMachineReady},
		RunnerMachine{VM: "agent-1", MachineKind: "standard", Status: RunnerMachineReady},
		RunnerMachine{VM: "agent-2", MachineKind: "standard", Status: RunnerMachineReady},
		RunnerMachine{VM: "agent-old", MachineKind: "standard", Status: RunnerMachineDown})
	w.environment("env", "env-ana", "")
	w.execution("env", "ended", "env-ana")
	w.execution("env", "running", "env-ana")
	w.environment("gone", "env-gone", "deleted_at = 1")
	w.environment("going", "env-going", "deleted_at = 1")
	w.environment("bad", "env-failed", "created_at = NULL, create_error = 'no capacity'")
	w.environment("moved", "env-moved", "")
	w.exec(`INSERT INTO vms (name, run_id, machine_kind) VALUES ('env-moved-2', 'moved', 'dev')`)
	w.exec(`UPDATE runs SET vm = 'env-moved-2' WHERE id = 'moved'`)
	w.environment("stopped", "env-stopped", "")
	w.exec(`UPDATE runs SET state = 'stopped' WHERE id = 'stopped'`)
	w.environment("lost", "env-lost", "")
	w.exec(`UPDATE runs SET state = 'queued', vm_lost_at = 1 WHERE id = 'lost'`)
	w.listed("task", w.ago(time.Hour), w.ago(time.Hour), "state = 'running'")
	w.execution("task", "running", "agent-1")
	w.listed("old", w.ago(time.Hour), w.ago(time.Hour), "state = 'done'")
	w.execution("old", "ended", "agent-2")

	answer := w.get(listReaderToken)

	if answer.RunnerError != "" {
		t.Errorf("the Runner error is %q, want none", answer.RunnerError)
	}
	wantMachines(t, answer, "env-ana in_use env", "env-failed failed bad", "env-going deleting going",
		"env-leaked idle -", "env-lost lost lost", "env-moved deleting moved", "env-moved-2 starting moved",
		"env-stopped deleting stopped", "agent-1 in_use task", "agent-2 idle -")

	created := w.ago(50 * time.Minute)
	person := dispatcherapi.Person{Kind: "person", ID: ana.id, Name: ana.name}
	if got, want := answer.Machines[0], (dispatcherapi.Machine{VM: "env-ana", MachineKind: "dev", Zone: "zone-b",
		Purpose: dispatcherapi.MachinePurposeEnvironment, State: dispatcherapi.MachineStateInUse, CreatedAt: &created,
		Run: &dispatcherapi.MachineRun{ID: "env", Title: "Dev environment", Kind: dispatcherapi.RunEnvironment,
			State: "taken_over", StartedBy: person, Project: "shop", BaseBranch: "main",
			StartedAt: w.ago(time.Hour)}}); !reflect.DeepEqual(got, want) {
		t.Errorf("the VM of the dev environment is %+v with the Run %+v, want %+v with %+v", got, got.Run, want, want.Run)
	}
	if got := answer.Machines[1].Error; got != "no capacity" {
		t.Errorf("the error of the failed VM is %q, want no capacity", got)
	}
	if got, want := answer.Machines[8], (dispatcherapi.Machine{VM: "agent-1", MachineKind: "standard", Zone: "zone-b",
		Purpose: dispatcherapi.MachinePurposeAgent, State: dispatcherapi.MachineStateInUse,
		Run: &dispatcherapi.MachineRun{ID: "task", Title: "Fix the cart total", Kind: dispatcherapi.RunTask,
			State: "running", StartedBy: person, Project: "shop", BaseBranch: "main",
			StartedAt: w.ago(time.Hour)}}); !reflect.DeepEqual(got, want) {
		t.Errorf("the factory VM is %+v with the Run %+v, want %+v with %+v", got, got.Run, want, want.Run)
	}
}

func TestAPersonSeesNoRunAndNoDevEnvironmentOfAnotherOrganization(t *testing.T) {
	w := newMachinesWorld(t,
		RunnerMachine{VM: "env-ana", MachineKind: "dev", Status: RunnerMachineReady},
		RunnerMachine{VM: "env-deleted", MachineKind: "dev", Status: RunnerMachineReady},
		RunnerMachine{VM: "agent-1", MachineKind: "standard", Status: RunnerMachineReady})
	w.environment("env", "env-ana", "")
	w.execution("env", "running", "env-ana")
	w.environment("deleted", "env-deleted", "deleted_at = 1")
	w.environment("unmade", "env-unmade", "created_at = NULL, create_error = 'no capacity'")
	w.listed("task", w.ago(time.Hour), w.ago(time.Hour), "state = 'running'")
	w.execution("task", "running", "agent-1")

	wantMachines(t, w.get(listReaderToken), "env-ana in_use env", "env-deleted deleting deleted",
		"env-unmade failed unmade", "agent-1 in_use task")

	w.exec(`UPDATE runs SET organization_id = '8'`)
	answer := w.get(listReaderToken)
	wantMachines(t, answer, "agent-1 in_use -")
	if text, _ := json.Marshal(answer); strings.Contains(string(text), "ana") {
		t.Errorf("the answer names the person or the VM of the other Organization: %s", text)
	}

	w.exec(`UPDATE executions SET state = 'ended' WHERE run_id = 'task'`)
	wantMachines(t, w.get(listReaderToken), "agent-1 idle -")
}

func TestTheMachinesOfTheDatabaseStayWhenTheRunnerDoesNotAnswer(t *testing.T) {
	w := newMachinesWorld(t)
	w.environment("env", "env-ana", "")
	w.execution("env", "running", "env-ana")
	w.listed("task", w.ago(time.Hour), w.ago(time.Hour), "state = 'running'")
	w.execution("task", "running", "agent-1")
	want := []string{"env-ana in_use env", "agent-1 in_use task"}

	w.runner(func(context.Context) ([]RunnerMachine, error) { return nil, errors.New("connection refused") })
	answer := w.get(listReaderToken)
	wantMachines(t, answer, want...)
	if answer.RunnerError != "connection refused" {
		t.Errorf("the Runner error is %q, want connection refused", answer.RunnerError)
	}
	if kind := answer.Machines[1].MachineKind; kind != "standard" {
		t.Errorf("the machine kind of the factory VM is %q, want the one of its Execution, standard", kind)
	}

	w.runner(func(ctx context.Context) ([]RunnerMachine, error) {
		deadline, ok := ctx.Deadline()
		if left := time.Until(deadline); !ok || left > runnerMachinesWait {
			t.Errorf("the read of the Runner has the time %v (%v), want at most %v", left, ok, runnerMachinesWait)
		}
		return nil, context.DeadlineExceeded
	})
	answer = w.get(listReaderToken)
	wantMachines(t, answer, want...)
	if answer.RunnerError == "" {
		t.Error("a Runner that does not answer in time gives no Runner error")
	}
}

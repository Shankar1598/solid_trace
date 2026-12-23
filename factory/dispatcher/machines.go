package dispatcher

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
)

// runnerMachinesWait is less than the read limit of a Console page (3 s): the page gets the machines of the
// database when the Runner is slow.
const runnerMachinesWait = 2 * time.Second

type machineFacts struct {
	// node is "" when the Runner did not name the machine.
	node RunnerMachineStatus
	// environment is true for a VM that the Dispatcher makes for one dev environment.
	environment              bool
	createError, deleteError string
	// leaving is true when the dev environment does not use the VM again.
	leaving bool
	// awaited is true while the dev environment waits for its lost VM.
	awaited bool
	inUse   bool
}

// state gives false for a machine that is not there: Nomad keeps the node of a deleted VM for a time.
func (f machineFacts) state() (dispatcherapi.MachineState, bool) {
	switch {
	case f.failure() != "":
		return dispatcherapi.MachineStateFailed, true
	case f.leaving:
		return dispatcherapi.MachineStateDeleting, true
	case f.awaited, f.node == RunnerMachineDown && (f.environment || f.inUse):
		return dispatcherapi.MachineStateLost, true
	case f.inUse:
		return dispatcherapi.MachineStateInUse, true
	case f.environment, f.node == RunnerMachineStarting:
		return dispatcherapi.MachineStateStarting, true
	case f.node == RunnerMachineReady:
		return dispatcherapi.MachineStateIdle, true
	}
	return "", false
}

func (f machineFacts) failure() string {
	if f.deleteError == "" && isCreateWait(f.createError) {
		return ""
	}
	return cmp.Or(f.deleteError, f.createError)
}

func (d *Dispatcher) listMachines(w http.ResponseWriter, r *http.Request, p person) {
	// The Runner comes first: a VM gets its row before it gets a node, so a new VM never looks like one that no
	// dev environment owns.
	nodes, runnerErr := d.runnerMachines(r.Context())
	used, err := d.store.usedMachines(nodes)
	if err != nil {
		d.serverError(w, "list the machines", err)
		return
	}
	answer := dispatcherapi.Machines{Machines: joinMachines(nodes, used, d.config, p.organization.id)}
	if runnerErr != nil {
		d.log.Warn("could not read the machines of the Runner", "error", runnerErr)
		answer.RunnerError = runnerErr.Error()
	}
	writeJSON(w, http.StatusOK, answer)
}

func (d *Dispatcher) runnerMachines(ctx context.Context) ([]RunnerMachine, error) {
	if d.runner == nil {
		return nil, errors.New("the Dispatcher has no Runner")
	}
	ctx, cancel := context.WithTimeout(ctx, runnerMachinesWait)
	defer cancel()
	return d.runner.Machines(ctx)
}

// usedMachine is a machine that the database knows, with the Run that has it.
type usedMachine struct {
	machine      dispatcherapi.Machine
	facts        machineFacts
	organization string
}

func joinMachines(nodes []RunnerMachine, used []usedMachine, config Config, organization string) []dispatcherapi.Machine {
	byVM := map[string]usedMachine{}
	for _, u := range used {
		byVM[u.machine.VM] = u
	}
	for _, n := range nodes {
		u, ok := byVM[n.VM]
		if !ok {
			u.machine = dispatcherapi.Machine{VM: n.VM, Purpose: dispatcherapi.MachinePurposeAgent}
			if k, ok := config.MachineKind(n.MachineKind); ok && k.Purpose == PurposeEnvironment {
				u.machine.Purpose = dispatcherapi.MachinePurposeEnvironment
			}
		}
		u.machine.MachineKind, u.facts.node = n.MachineKind, n.Status
		byVM[n.VM] = u
	}
	machines := []dispatcherapi.Machine{}
	for _, u := range byVM {
		state, ok := u.facts.state()
		if !ok {
			continue
		}
		m := u.machine
		m.State, m.Error = state, u.facts.failure()
		if m.Run != nil && u.organization != organization {
			if m.Purpose == dispatcherapi.MachinePurposeEnvironment {
				continue
			}
			m.Run = nil
		}
		machines = append(machines, m)
	}
	slices.SortFunc(machines, func(a, b dispatcherapi.Machine) int {
		return cmp.Or(strings.Compare(string(b.Purpose), string(a.Purpose)),
			strings.Compare(a.MachineKind, b.MachineKind), strings.Compare(a.VM, b.VM))
	})
	return machines
}

const machineRunSQL = `r.organization_id, r.id, r.title, CASE r.title WHEN '' THEN r.prompt ELSE '' END, r.kind,
	r.state, r.started_by_kind, r.started_by_id, r.started_by_name, r.project, r.base_branch, r.created_at`

// usedMachines gives the VMs of each Organization: a node that is another Organization's VM must not look
// like one with no owner. The VM of a dev environment that is deleted is in it only while its node is up.
func (s *store) usedMachines(nodes []RunnerMachine) ([]usedMachine, error) {
	var up []string
	for _, n := range nodes {
		if n.Status != RunnerMachineDown {
			up = append(up, n.VM)
		}
	}
	environments, err := s.queryMachines(dispatcherapi.MachinePurposeEnvironment, `SELECT v.name, v.machine_kind,
		COALESCE((SELECT e.zone FROM executions e WHERE e.run_id = r.id AND e.vm = v.name AND e.zone != ''
			ORDER BY e.dispatched_at DESC LIMIT 1), ''),
		v.created_at, v.create_error, v.delete_error,
		v.deleted_at IS NOT NULL OR v.name != r.vm OR `+vmRunEndedSQL+`,
		r.vm_lost_at IS NOT NULL,
		EXISTS (SELECT 1 FROM executions e WHERE e.run_id = r.id AND e.vm = v.name AND e.state != ?),
		`+machineRunSQL+`
		FROM vms v JOIN runs r ON r.id = v.run_id WHERE v.deleted_at IS NULL OR v.name IN `+inList(len(up)),
		slices.Concat(vmRunEndedArgs(), []any{dispatcherapi.ExecutionEnded}, anys(up))...)
	if err != nil {
		return nil, err
	}
	agents, err := s.queryMachines(dispatcherapi.MachinePurposeAgent, `SELECT e.vm,
		CASE WHEN json_valid(e.factory_file) THEN COALESCE(e.factory_file ->> 'machine_kind', '') ELSE '' END,
		e.zone, NULL, '', '', FALSE, FALSE, TRUE, `+machineRunSQL+`
		FROM executions e JOIN runs r ON r.id = e.run_id WHERE e.state != ? AND e.vm != '' AND r.kind != ?
		ORDER BY e.dispatched_at, e.rowid`, dispatcherapi.ExecutionEnded, dispatcherapi.RunEnvironment)
	return append(environments, agents...), err
}

func (s *store) queryMachines(purpose dispatcherapi.MachinePurpose, query string, args ...any) ([]usedMachine, error) {
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var machines []usedMachine
	for rows.Next() {
		u := usedMachine{machine: dispatcherapi.Machine{Purpose: purpose, Run: &dispatcherapi.MachineRun{}},
			facts: machineFacts{environment: purpose == dispatcherapi.MachinePurposeEnvironment}}
		m, f, run := &u.machine, &u.facts, u.machine.Run
		var created sql.NullInt64
		var started int64
		var prompt string
		if err := rows.Scan(&m.VM, &m.MachineKind, &m.Zone, &created, &f.createError, &f.deleteError, &f.leaving,
			&f.awaited, &f.inUse, &u.organization, &run.ID, &run.Title, &prompt, &run.Kind, &run.State,
			&run.StartedBy.Kind, &run.StartedBy.ID, &run.StartedBy.Name, &run.Project, &run.BaseBranch,
			&started); err != nil {
			return nil, err
		}
		if created.Valid {
			at := time.UnixMicro(created.Int64).UTC()
			m.CreatedAt = &at
		}
		if run.Title == "" {
			run.Title = title(prompt)
		}
		run.StartedBy.Kind = cmp.Or(run.StartedBy.Kind, actorPerson)
		run.StartedAt = time.UnixMicro(started).UTC()
		machines = append(machines, u)
	}
	return machines, rows.Err()
}

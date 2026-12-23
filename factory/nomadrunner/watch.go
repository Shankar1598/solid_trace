package nomadrunner

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/hashicorp/nomad/api"
	"github.com/solidtrace/factory/dispatcher"
)

const waitTime = 5 * time.Minute

const retryAfter = 2 * time.Second

func (r *Runner) watchAllocations(ctx context.Context) {
	r.watch(ctx, "allocations", func(index uint64) (uint64, error) {
		q := &api.QueryOptions{Filter: r.allocationFilter(), WaitIndex: index, WaitTime: waitTime}
		allocs, meta, err := r.client.Allocations().List(q.WithContext(ctx))
		if err != nil {
			return 0, err
		}
		for _, a := range allocs {
			if err := r.observe(ctx, a); err != nil {
				return 0, err
			}
		}
		return meta.LastIndex, nil
	})
}

func (r *Runner) watchNodes(ctx context.Context) {
	r.watch(ctx, "nodes", func(index uint64) (uint64, error) {
		q := &api.QueryOptions{WaitIndex: index, WaitTime: waitTime}
		nodes, meta, err := r.client.Nodes().List(q.WithContext(ctx))
		if err != nil {
			return 0, err
		}
		for _, n := range nodes {
			if n.Status == api.NodeStatusDown {
				r.nodeDown(ctx, n.ID)
			}
		}
		return meta.LastIndex, nil
	})
}

func (r *Runner) watch(ctx context.Context, what string, query func(index uint64) (uint64, error)) {
	var index uint64
	for ctx.Err() == nil {
		last, err := query(index)
		if err != nil {
			if ctx.Err() == nil {
				r.log.Warn("could not read Nomad's "+what, "error", err)
			}
			select {
			case <-ctx.Done():
			case <-time.After(retryAfter):
			}
			continue
		}
		// Nomad's index can go back (a new leader); then start again.
		if last < index {
			last = 0
		}
		index = last
	}
}

func (r *Runner) allocationFilter() string {
	jobs := make([]string, len(r.cfg.Kinds))
	for i, k := range r.cfg.Kinds {
		jobs[i] = r.JobID(k.Name)
	}
	return fmt.Sprintf(`JobID matches "^(%s)/(dispatch-|%s)"`, strings.Join(jobs, "|"), executionJobMark)
}

func (r *Runner) observe(ctx context.Context, a *api.AllocationListStub) error {
	if a.Namespace != r.cfg.Namespace || !r.ours(a.JobID) {
		return nil
	}
	execution, err := r.execution(ctx, a.JobID)
	if err != nil || execution == "" {
		return err
	}
	ev := dispatcher.RunnerEvent{Execution: execution}
	switch a.ClientStatus {
	case api.AllocClientStatusPending:
		ev.State = dispatcher.RunnerPending
	case api.AllocClientStatusRunning:
		ev.State = dispatcher.RunnerRunning
	case api.AllocClientStatusComplete:
		ev.State, ev.Ended, ev.ExitCode = dispatcher.RunnerComplete, true, exitCode(a)
	case api.AllocClientStatusFailed:
		ev.State, ev.Ended, ev.ExitCode = dispatcher.RunnerFailed, true, exitCode(a)
	case api.AllocClientStatusLost:
		ev.State, ev.Ended, ev.Lost = dispatcher.RunnerLost, true, true
	default:
		// "unknown": the client is disconnected; its node's state tells.
		return nil
	}
	r.mu.Lock()
	t := r.tracked[execution]
	if t == nil {
		t = &tracked{}
		r.tracked[execution] = t
	}
	t.node, t.job = a.NodeID, a.JobID
	again := t.ended && t.state == dispatcher.RunnerLost && !ev.Ended
	if t.ended || t.state == ev.State {
		r.mu.Unlock()
		if again {
			r.stopLost(ctx, a.JobID)
		}
		return nil
	}
	t.state, t.ended = ev.State, ev.Ended
	r.record(ev)
	r.mu.Unlock()
	if ev.Lost {
		r.stopLost(ctx, a.JobID)
	}
	return nil
}

// stopLost stops the dispatched job of a lost Execution. Nomad does not
// replace a lost allocation, but with disconnect.replace false it keeps
// the allocation for the time that its machine is away, and the task
// continues when the machine comes back; and Nomad can place a new
// allocation of the job. Each one would work on a Run that the Dispatcher
// restores in a new Execution. A stopped job has no allocation that runs.
func (r *Runner) stopLost(ctx context.Context, job string) {
	if _, _, err := r.client.Jobs().Deregister(job, false, (&api.WriteOptions{}).WithContext(ctx)); err != nil && ctx.Err() == nil {
		r.log.Warn("could not stop the Nomad job of a lost Execution", "job", job, "error", err)
	}
}

func (r *Runner) execution(ctx context.Context, jobID string) (string, error) {
	r.mu.Lock()
	execution, ok := r.executions[jobID]
	r.mu.Unlock()
	if ok {
		return execution, nil
	}
	job, _, err := r.client.Jobs().Info(jobID, (&api.QueryOptions{}).WithContext(ctx))
	if notFound(err) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read the Nomad job %s: %w", jobID, err)
	}
	execution = job.Meta[MetaExecution]
	r.mu.Lock()
	r.executions[jobID] = execution
	r.mu.Unlock()
	return execution, nil
}

func (r *Runner) nodeDown(ctx context.Context, node string) {
	var lost []string
	r.mu.Lock()
	for execution, t := range r.tracked {
		if t.ended || t.node != node {
			continue
		}
		t.state, t.ended = dispatcher.RunnerLost, true
		r.record(dispatcher.RunnerEvent{Execution: execution, State: dispatcher.RunnerLost, Ended: true, Lost: true})
		lost = append(lost, t.job)
	}
	r.mu.Unlock()
	for _, job := range lost {
		r.stopLost(ctx, job)
	}
}

func (r *Runner) record(ev dispatcher.RunnerEvent) {
	r.events = append(r.events, ev)
	r.changed.Broadcast()
}

func exitCode(a *api.AllocationListStub) int {
	state := a.TaskStates[TaskName]
	if state == nil {
		return -1
	}
	for i := len(state.Events) - 1; i >= 0; i-- {
		if state.Events[i].Type == api.TaskTerminated {
			return state.Events[i].ExitCode
		}
	}
	return -1
}

var machineStatuses = map[string]dispatcher.RunnerMachineStatus{
	api.NodeStatusInit:         dispatcher.RunnerMachineStarting,
	api.NodeStatusReady:        dispatcher.RunnerMachineReady,
	api.NodeStatusDown:         dispatcher.RunnerMachineDown,
	api.NodeStatusDisconnected: dispatcher.RunnerMachineDown,
}

func (r *Runner) Machines(ctx context.Context) ([]dispatcher.RunnerMachine, error) {
	nodes, _, err := r.client.Nodes().List((&api.QueryOptions{}).WithContext(ctx))
	if err != nil {
		return nil, fmt.Errorf("read the Nomad nodes: %w", err)
	}
	var machines []dispatcher.RunnerMachine
	at := map[string]int{}
	for _, n := range nodes {
		if !slices.ContainsFunc(r.cfg.Kinds, func(k dispatcher.MachineKind) bool { return k.Name == n.NodePool }) {
			continue
		}
		m := dispatcher.RunnerMachine{VM: n.Name, MachineKind: n.NodePool, Status: machineStatuses[n.Status]}
		i, known := at[m.VM]
		switch {
		case !known:
			at[m.VM] = len(machines)
			machines = append(machines, m)
		// A VM that is made again with its name gets a new node, and Nomad keeps the old one for a time.
		case machines[i].Status == dispatcher.RunnerMachineDown:
			machines[i] = m
		}
	}
	return machines, nil
}

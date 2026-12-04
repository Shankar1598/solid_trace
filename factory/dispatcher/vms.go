package dispatcher

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
)

// The VM loop runs the operator's commands on the VMs of the dev
// environments (environment.go has the VM's name and the commands'
// template).

// runVM is the VM of a dev environment, as the store keeps it on the Run.
type runVM struct {
	run, vm, machineKind string
	// ended is true when the Run ended and no Execution of it is live:
	// the wrapper's end (the WIP save) is done.
	ended bool
	// created is true after the create command exited 0.
	created bool
	// createError and deleteError are the last failure of each command
	// ("" is none).
	createError, deleteError string
}

// vmOp is a command of the operator on a VM.
type vmOp string

const (
	vmCreate vmOp = "create"
	vmDelete vmOp = "delete"
)

// vmCommand is a command to run on the VM of a dev environment.
type vmCommand struct {
	op                   vmOp
	run, vm, machineKind string
	// failed is true when the same command failed before.
	failed bool
}

// vmCommands are the commands that bring the VMs that are not deleted to
// what their Runs need: a create for a Run that has not ended and has no
// VM, and a delete for a Run that ended. A Run that ends before its
// create gets no create: the delete comes first, and a delete of a VM
// that does not exist is done. A command that failed is in the list
// again only with retry, so that the Dispatcher tries it again at the
// next retry pass, not at each wake.
func vmCommands(vms []runVM, retry bool) []vmCommand {
	var commands []vmCommand
	for _, v := range vms {
		c := vmCommand{run: v.run, vm: v.vm, machineKind: v.machineKind}
		switch {
		case v.ended:
			c.op, c.failed = vmDelete, v.deleteError != ""
		case !v.created:
			c.op, c.failed = vmCreate, v.createError != ""
		default:
			continue
		}
		if !c.failed || retry {
			commands = append(commands, c)
		}
	}
	return commands
}

// vmRetryEvery is how often the VM loop tries again each command that
// failed. Each pass also runs a command that no wake ran, such as the
// delete of a Run that ended while the Dispatcher was stopped.
const vmRetryEvery = time.Minute

// vmCommandWait is the longest time of one command. Then the Dispatcher
// kills it, and tries it again at the next retry pass.
const vmCommandWait = 10 * time.Minute

// maxVMError is the longest error of a command that the Run keeps.
const maxVMError = 2000

func (s *store) wakeVMs() {
	select {
	case s.vmWake <- struct{}{}:
	default:
	}
}

// vmLoop runs vmCommands at each wake, and with retry at the start and
// at each tick of every. It runs the commands of different VMs at the
// same time, and one command at a time for each VM: so a delete that
// follows a create that has not ended waits for it.
func (d *Dispatcher) vmLoop(ctx context.Context, every time.Duration) {
	var running sync.WaitGroup
	defer running.Wait()
	var mu sync.Mutex
	busy := map[string]bool{}
	tick := time.NewTicker(every)
	defer tick.Stop()
	for retry := true; ; {
		vms, err := d.store.runVMs()
		if err != nil {
			d.log.Error("could not read the VMs of the dev environments", "error", err)
		}
		for _, c := range vmCommands(vms, retry) {
			mu.Lock()
			if busy[c.run] {
				mu.Unlock()
				continue
			}
			busy[c.run] = true
			mu.Unlock()
			running.Add(1)
			go func() {
				defer running.Done()
				d.runVMCommand(ctx, c)
				mu.Lock()
				delete(busy, c.run)
				mu.Unlock()
				d.store.wakeVMs()
			}()
		}
		select {
		case <-ctx.Done():
			return
		case <-d.store.vmWake:
			retry = false
		case <-tick.C:
			retry = true
		}
	}
}

// runVMCommand runs c and keeps its result on the Run. Before a delete,
// it stops the Run's workloads on the Runner: a job that waits for the
// VM's node would wait for ever. A command that the Dispatcher's stop
// killed keeps no result: the next start runs it again.
func (d *Dispatcher) runVMCommand(ctx context.Context, c vmCommand) {
	if c.op == vmDelete {
		d.stopWorkloads(ctx, c.run)
	}
	line, err := d.config.environmentCommand(c.op, c.vm, c.machineKind)
	if err == nil {
		err = runShell(ctx, line)
	}
	if ctx.Err() != nil {
		return
	}
	if err := d.store.recordVMCommand(c, err, d.now()); err != nil {
		d.log.Error("could not keep the result of a VM command", "run", c.run, "vm", c.vm, "error", err)
	}
	switch {
	case err == nil:
		d.log.Info("the VM command is done", "command", string(c.op), "run", c.run, "vm", c.vm, "machine_kind", c.machineKind)
	case c.failed:
		d.log.Warn("the VM command failed again", "command", string(c.op), "run", c.run, "vm", c.vm, "error", err)
	default:
		d.warn("the "+string(c.op)+" command of a dev environment's VM failed: the Dispatcher tries it again "+
			"each minute", "factory.run", c.run, "factory.vm", c.vm, "factory.machine_kind", c.machineKind,
			"error", err.Error())
	}
}

// stopWorkloads stops each workload of the Run's Executions on the
// Runner. A stop of a workload that ended does nothing.
func (d *Dispatcher) stopWorkloads(ctx context.Context, runID string) {
	workloads, err := d.store.workloadsOfRun(runID)
	if err != nil {
		d.log.Error("could not read the workloads of a Run", "run", runID, "error", err)
		return
	}
	for _, w := range workloads {
		if err := d.runner.Stop(ctx, w); err != nil {
			d.log.Warn("could not stop the workload of a dev environment before its VM's delete", "run", runID,
				"workload", w, "error", err)
		}
	}
}

// runShell runs line with sh -c. Its error has the command's output.
func runShell(ctx context.Context, line string) error {
	ctx, cancel := context.WithTimeout(ctx, vmCommandWait)
	defer cancel()
	cmd := exec.CommandContext(ctx, "sh", "-c", line)
	cmd.WaitDelay = time.Second
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s: %v: %s", line, err, strings.TrimSpace(string(out)))
	}
	return nil
}

// runVMs are the VMs of dev environments that are not deleted.
func (s *store) runVMs() ([]runVM, error) {
	rows, err := s.db.Query(`SELECT r.id, r.vm, r.machine_kind,
		r.state IN `+inList(len(endedStates))+` AND NOT EXISTS (SELECT 1 FROM executions e WHERE e.run_id = r.id
			AND e.state != ?),
		r.vm_created_at IS NOT NULL, r.vm_create_error, r.vm_delete_error
		FROM runs r WHERE r.vm != '' AND r.vm_deleted_at IS NULL ORDER BY r.created_at, r.id`,
		append(anys(endedStates), dispatcherapi.ExecutionEnded)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var vms []runVM
	for rows.Next() {
		var v runVM
		if err := rows.Scan(&v.run, &v.vm, &v.machineKind, &v.ended, &v.created, &v.createError, &v.deleteError); err != nil {
			return nil, err
		}
		vms = append(vms, v)
	}
	return vms, rows.Err()
}

// recordVMCommand keeps the result of c on its Run: the time of a
// command that is done, or the error of one that failed.
func (s *store) recordVMCommand(c vmCommand, result error, at time.Time) error {
	done, failed := "vm_created_at", "vm_create_error"
	if c.op == vmDelete {
		done, failed = "vm_deleted_at", "vm_delete_error"
	}
	if result != nil {
		why := result.Error()
		if len(why) > maxVMError {
			why = why[:maxVMError]
		}
		_, err := s.db.Exec(`UPDATE runs SET `+failed+` = ? WHERE id = ?`, why, c.run)
		return err
	}
	_, err := s.db.Exec(`UPDATE runs SET `+done+` = ?, `+failed+` = '' WHERE id = ?`, at.UnixMicro(), c.run)
	return err
}

// workloadsOfRun are the workloads of the Run's Executions.
func (s *store) workloadsOfRun(runID string) ([]string, error) {
	rows, err := s.db.Query(`SELECT DISTINCT workload FROM executions WHERE run_id = ? AND workload != ''
		ORDER BY workload`, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var workloads []string
	for rows.Next() {
		var w string
		if err := rows.Scan(&w); err != nil {
			return nil, err
		}
		workloads = append(workloads, w)
	}
	return workloads, rows.Err()
}

package dispatcher

import (
	"cmp"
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

// runVM is a VM of a dev environment, as the store keeps it (vms).
type runVM struct {
	run, vm, machineKind string
	// ended is true when the Run ended and no Execution of it is live:
	// the wrapper's end (the WIP save) is done.
	ended bool
	// replaced is true when the VM is not the Run's current VM: it did
	// not come back in the wait limit, and a new VM replaced it.
	replaced bool
	// created is true after the create command exited 0.
	created bool
	// createError and deleteError are the last failure of each command
	// ("" is none).
	createError, deleteError string
}

// vmOp is a command of the operator: on the VM of a dev environment, or
// on a kept disk (disks.go).
type vmOp string

const (
	vmCreate   vmOp = "create"
	vmDelete   vmOp = "delete"
	diskDelete vmOp = "disk delete"
)

// vmCommand is a command of the operator: on the VM vm of the dev
// environment run, or (diskDelete) on the kept disk disk of a VM of run.
type vmCommand struct {
	op                   vmOp
	run, vm, machineKind string
	disk                 string
	// failed is true when the same command failed before.
	failed bool
	// replaced is runVM.replaced.
	replaced bool
}

// vmOpSpec is what is different for each vmOp.
type vmOpSpec struct {
	// setting is the Config setting of the command's template, template
	// gives its value, and word is the word in it that becomes the name of
	// the command's target.
	setting, word string
	template      func(Config) string
	// noun names the target in an error and in a key, and attribute names
	// it in a Log.
	noun, attribute string
	// record keeps the result of the command.
	record func(*store, vmCommand, error, time.Time) error
}

var vmOps = map[vmOp]vmOpSpec{
	vmCreate: {setting: EnvEnvironmentCreate, word: "{vm}", template: func(c Config) string { return c.EnvironmentCreate },
		noun: "VM", attribute: "factory.vm", record: (*store).recordVMCommand},
	vmDelete: {setting: EnvEnvironmentDelete, word: "{vm}", template: func(c Config) string { return c.EnvironmentDelete },
		noun: "VM", attribute: "factory.vm", record: (*store).recordVMCommand},
	diskDelete: {setting: EnvEnvironmentDiskDelete, word: "{disk}",
		template: func(c Config) string { return c.EnvironmentDiskDelete }, noun: "disk", attribute: "factory.disk",
		record: (*store).recordDiskDelete},
}

// target is the name of what c works on: its disk or its VM.
func (c vmCommand) target() string { return cmp.Or(c.disk, c.vm) }

// key is what c works on, so that one command at a time runs on each: the
// create and the delete of a VM have the same key, and the delete of its
// disk has another one.
func (c vmCommand) key() string { return vmOps[c.op].noun + " " + c.target() }

// vmCommands are the commands that bring the VMs that are not deleted to
// what their Runs need: a create for the current VM of a Run that has
// not ended, and a delete for a VM of a Run that ended and for a VM that
// a new VM replaced. A Run that ends before its create gets no create:
// the delete comes first, and a delete of a VM that does not exist is
// done. A command that failed is in the list again only with retry, so
// that the Dispatcher tries it again at the next retry pass, not at each
// wake.
func vmCommands(vms []runVM, retry bool) []vmCommand {
	var commands []vmCommand
	for _, v := range vms {
		c := vmCommand{run: v.run, vm: v.vm, machineKind: v.machineKind, replaced: v.replaced}
		switch {
		case v.ended || v.replaced:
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
// same time, also two VMs of one Run (the delete of a replaced VM and
// the create of the new one), and one command at a time for each VM: so
// a delete that follows a create that has not ended waits for it. The
// read and the start of the commands hold mu: a command that ends records
// its result before it frees its VM, so the loop never reads a VM as
// before a command that ended, and runs the command again.
func (d *Dispatcher) vmLoop(ctx context.Context, every time.Duration) {
	var running sync.WaitGroup
	defer running.Wait()
	var mu sync.Mutex
	busy := map[string]bool{}
	tick := time.NewTicker(every)
	defer tick.Stop()
	for retry := true; ; {
		mu.Lock()
		vms, err := d.store.runVMs()
		if err != nil {
			d.log.Error("could not read the VMs of the dev environments", "error", err)
		}
		disks, err := d.store.disksToDelete(d.now().Add(-d.store.keep()))
		if err != nil {
			d.log.Error("could not read the kept disks of the dev VMs", "error", err)
		}
		for _, c := range append(vmCommands(vms, retry), diskCommands(disks, retry)...) {
			key := c.key()
			if busy[key] {
				continue
			}
			busy[key] = true
			running.Add(1)
			go func() {
				defer running.Done()
				ran := d.runVMCommand(ctx, c)
				mu.Lock()
				delete(busy, key)
				mu.Unlock()
				// A create that waits for a disk wakes nothing: the wake
				// would run it again at once.
				if ran {
					d.store.wakeVMs()
				}
			}()
		}
		mu.Unlock()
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

// runVMCommand runs c and keeps its result. Before the delete of a Run's
// current VM, it stops the Run's workloads on the Runner: a job that
// waits for the VM's node would wait for ever. The delete of a replaced
// VM stops none: the Execution that waited for it ended at the
// replacement, and the Run's next Execution waits for the new VM. A
// command that the Dispatcher's stop killed keeps no result: the next
// start runs it again. A create does not run while it waits for the kept
// disk that its VM mounts (prepareCreate). It tells if it ran the command.
func (d *Dispatcher) runVMCommand(ctx context.Context, c vmCommand) bool {
	if c.op == vmDelete && !c.replaced {
		d.stopWorkloads(ctx, c.run)
	}
	var previous, line string
	var err error
	if c.op == vmCreate {
		var wait bool
		if previous, wait, err = d.prepareCreate(ctx, c); wait {
			return false
		}
	}
	if err == nil {
		line, err = d.config.environmentCommand(c, previous)
	}
	if err == nil {
		err = runShell(ctx, line)
	}
	if ctx.Err() != nil {
		return true
	}
	op := vmOps[c.op]
	if err := op.record(d.store, c, err, d.now()); err != nil {
		d.log.Error("could not keep the result of a VM command", "run", c.run, op.attribute, c.target(), "error", err)
	}
	switch {
	case err == nil:
		d.log.Info("the VM command is done", "command", string(c.op), "run", c.run, op.attribute, c.target(),
			"machine_kind", c.machineKind)
	case c.failed:
		d.log.Warn("the VM command failed again", "command", string(c.op), "run", c.run, op.attribute, c.target(),
			"error", err)
	default:
		d.warn("the "+string(c.op)+" command of a dev environment's VM failed: the Dispatcher tries it again "+
			"each minute", "factory.run", c.run, op.attribute, c.target(), "factory.machine_kind", c.machineKind,
			"error", err.Error())
	}
	return true
}

// prepareCreate is the kept disk that the create c gives its VM
// (choosePreviousDisk), and wait is true when the create must wait for
// that disk. The disk is of the same base branch. A dev environment that
// names no base branch is of the repository's default branch, which the
// Dispatcher keeps at the dispatch, after the create: it keeps it now.
func (d *Dispatcher) prepareCreate(ctx context.Context, c vmCommand) (previous string, wait bool, err error) {
	if run, err := d.store.runCheckout(c.run); err == nil && run.baseBranch == "" && d.branchReads.due(c.run, d.now()) {
		d.keepDefaultBranch(ctx, c.run, run)
	}
	return d.store.choosePreviousDisk(c.vm, d.now())
}

// branchReads is when prepareCreate last read the repository's default
// branch for each dev environment that names no base branch. While a
// create waits for a disk, the VM loop runs it at each pass: a forge that
// fails, or that does not answer for a minute, is read once each
// vmRetryEvery for a Run, not at each pass.
type branchReads struct {
	mu   sync.Mutex
	runs map[string]time.Time
}

// due tells if the read for the Run runID can run at now, and then
// records it. It forgets the reads that are vmRetryEvery old.
func (b *branchReads) due(runID string, now time.Time) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if last, ok := b.runs[runID]; ok && now.Sub(last) < vmRetryEvery {
		return false
	}
	for run, last := range b.runs {
		if now.Sub(last) >= vmRetryEvery {
			delete(b.runs, run)
		}
	}
	if b.runs == nil {
		b.runs = map[string]time.Time{}
	}
	b.runs[runID] = now
	return true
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
		if err := d.stopWorkload(ctx, w); err != nil {
			d.log.Warn("could not stop the workload of a dev environment before its VM's delete", "run", runID,
				"workload", w, "error", err)
		}
	}
}

// stopWorkload stops the workload w on the Runner, for at most
// runnerStopWait: a Runner that does not answer does not hold the VM
// loop or the dispatch loop.
func (d *Dispatcher) stopWorkload(ctx context.Context, w string) error {
	ctx, cancel := context.WithTimeout(ctx, runnerStopWait)
	defer cancel()
	return d.runner.Stop(ctx, w)
}

// runShell runs line with sh -c. Its error has the exit status and the
// command's output, not line: the Run's reason and the warning Log, which
// each member sees, name the operation with the error, and the
// operator's command can have a secret.
func runShell(ctx context.Context, line string) error {
	ctx, cancel := context.WithTimeout(ctx, vmCommandWait)
	defer cancel()
	cmd := exec.CommandContext(ctx, "sh", "-c", line)
	cmd.WaitDelay = time.Second
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// runVMs are the VMs of dev environments that are not deleted.
func (s *store) runVMs() ([]runVM, error) {
	rows, err := s.db.Query(`SELECT r.id, v.name, v.machine_kind,
		r.state IN `+inList(len(endedStates))+` AND NOT EXISTS (SELECT 1 FROM executions e WHERE e.run_id = r.id
			AND e.state != ?),
		v.name != r.vm, v.created_at IS NOT NULL, v.create_error, v.delete_error
		FROM vms v JOIN runs r ON r.id = v.run_id WHERE v.deleted_at IS NULL ORDER BY r.created_at, r.id, v.rowid`,
		append(anys(endedStates), dispatcherapi.ExecutionEnded)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var vms []runVM
	for rows.Next() {
		var v runVM
		if err := rows.Scan(&v.run, &v.vm, &v.machineKind, &v.ended, &v.replaced, &v.created, &v.createError,
			&v.deleteError); err != nil {
			return nil, err
		}
		vms = append(vms, v)
	}
	return vms, rows.Err()
}

// recordVMCommand keeps the result of c on its VM: the time of a
// command that is done, or the error of one that failed. A create also
// sets the reason of the Run that waits for the VM (vmWaitReason), so
// that get_run and the CLI show why no VM comes. A delete that is done
// keeps the VM's disk (keepDisk).
func (s *store) recordVMCommand(c vmCommand, result error, at time.Time) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	done, failed := "created_at", "create_error"
	if c.op == vmDelete {
		done, failed = "deleted_at", "delete_error"
	}
	if result != nil {
		why := result.Error()
		if len(why) > maxVMError {
			why = why[:maxVMError]
		}
		// A failed create with a kept disk counts toward
		// maxCreatesWithDisk, and its error is why the VM does not mount the
		// disk. A failed delete does not count. SQLite reads the old row in
		// each expression of the SET.
		withDisk := fmt.Sprintf(`(%t AND COALESCE(previous_disk, '') != '' AND previous_failures < %d)`,
			c.op == vmCreate, maxCreatesWithDisk)
		_, err = tx.Exec(`UPDATE vms SET `+failed+` = ?, previous_failures = previous_failures + `+withDisk+`,
			previous_error = CASE WHEN `+withDisk+` THEN ? ELSE previous_error END WHERE name = ?`, why, why, c.vm)
	} else {
		_, err = tx.Exec(`UPDATE vms SET `+done+` = ?, `+failed+` = '' WHERE name = ?`, at.UnixMicro(), c.vm)
	}
	if err != nil {
		return err
	}
	switch {
	case c.op == vmCreate:
		err = setVMWaitReason(tx, c.vm, at)
	case result == nil:
		err = keepDisk(tx, c.vm, s.keep(), at)
	}
	if err != nil {
		return err
	}
	return s.commit(tx)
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

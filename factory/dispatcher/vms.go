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

type runVM struct {
	run, vm, machineKind     string
	ended                    bool
	replaced                 bool
	created                  bool
	createError, deleteError string
}

type vmOp string

const (
	vmCreate   vmOp = "create"
	vmDelete   vmOp = "delete"
	diskDelete vmOp = "disk delete"
)

type vmCommand struct {
	op                   vmOp
	run, vm, machineKind string
	disk                 string
	failed               bool
	replaced             bool
}

type vmOpSpec struct {
	setting, word   string
	template        func(Config) string
	noun, attribute string
	record          func(*store, vmCommand, error, time.Time) error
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

func (c vmCommand) target() string { return cmp.Or(c.disk, c.vm) }

func (c vmCommand) key() string { return vmOps[c.op].noun + " " + c.target() }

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

const vmRetryEvery = time.Minute

const vmCommandWait = 10 * time.Minute

const maxVMError = 2000

func (s *store) wakeVMs() {
	select {
	case s.vmWake <- struct{}{}:
	default:
	}
}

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
			d.log.Error("could not read the kept disks", "error", err)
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

func (d *Dispatcher) prepareCreate(ctx context.Context, c vmCommand) (previous string, wait bool, err error) {
	if run, err := d.store.runCheckout(c.run); err == nil && run.baseBranch == "" && d.branchReads.due(c.run, d.now()) {
		d.keepDefaultBranch(ctx, c.run, run)
	}
	return d.store.choosePreviousDisk(c.vm, d.now())
}

type branchReads struct {
	mu   sync.Mutex
	runs map[string]time.Time
}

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

func (d *Dispatcher) stopWorkload(ctx context.Context, w string) error {
	ctx, cancel := context.WithTimeout(ctx, runnerStopWait)
	defer cancel()
	return d.runner.Stop(ctx, w)
}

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

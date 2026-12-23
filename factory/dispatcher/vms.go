package dispatcher

import (
	"cmp"
	"context"
	"errors"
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
	diskOnOtherVM            bool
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
	disk, dataDisk       string
	failed, waited       bool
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
		case !v.created && !v.diskOnOtherVM:
			c.op, c.failed, c.waited = vmCreate, v.createError != "", isCreateWait(v.createError)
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
			d.log.Error("could not read the data disks to delete", "error", err)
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
				d.runVMCommand(ctx, c)
				mu.Lock()
				delete(busy, key)
				mu.Unlock()
				d.store.wakeVMs()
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

func (d *Dispatcher) runVMCommand(ctx context.Context, c vmCommand) {
	if c.op == vmDelete && !c.replaced {
		d.stopWorkloads(ctx, c.run)
	}
	var err error
	if c.op == vmCreate {
		c.dataDisk, err = d.prepareCreate(ctx, c)
	}
	var line string
	if err == nil {
		line, err = d.config.environmentCommand(c)
	}
	if err == nil {
		err = runShell(ctx, line)
	}
	if ctx.Err() != nil {
		return
	}
	op := vmOps[c.op]
	if err := op.record(d.store, c, err, d.now()); err != nil {
		d.log.Error("could not keep the result of a VM command", "run", c.run, op.attribute, c.target(), "error", err)
	}
	switch {
	case err == nil:
		d.log.Info("the VM command is done", "command", string(c.op), "run", c.run, op.attribute, c.target(),
			"machine_kind", c.machineKind, "data_disk", c.dataDisk)
	case c.op == vmCreate && isCreateWait(err.Error()):
		d.log.Info("the create of a dev environment's VM waits", "run", c.run, op.attribute, c.target(),
			"reason", err.Error())
	case c.failed && !c.waited:
		d.log.Warn("the VM command failed again", "command", string(c.op), "run", c.run, op.attribute, c.target(),
			"error", err)
	default:
		d.warn("the "+string(c.op)+" command of a dev environment's VM failed: the Dispatcher tries it again "+
			"each minute", "factory.run", c.run, op.attribute, c.target(), "factory.machine_kind", c.machineKind,
			"error", err.Error())
	}
}

func (d *Dispatcher) prepareCreate(ctx context.Context, c vmCommand) (string, error) {
	run, err := d.store.runCheckout(c.run)
	if err != nil {
		return "", err
	}
	if run.baseBranch == "" {
		if err := d.keepDefaultBranch(ctx, c.run, run); err != nil {
			return "", err
		}
	}
	return d.store.chooseDataDisk(c.vm, d.now())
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
	if err == nil {
		return nil
	}
	// The output of a command that exits with a code says why; a command
	// that a signal stopped keeps the signal.
	var exit *exec.ExitError
	switch text := strings.TrimSpace(string(out)); {
	case text == "":
		return err
	case errors.As(err, &exit) && exit.ExitCode() > 0:
		return errors.New(text)
	default:
		return fmt.Errorf("%w: %s", err, text)
	}
}

// vmWorkLeft says whether the VM loop has work with no environment kind: a
// VM that is not deleted, or, when disks is true, a data disk that is not
// deleted.
func (s *store) vmWorkLeft(disks bool) (bool, error) {
	var left bool
	err := s.db.QueryRow(`SELECT EXISTS (SELECT 1 FROM vms WHERE deleted_at IS NULL)
		OR (? AND EXISTS (SELECT 1 FROM disks WHERE deleted_at IS NULL))`, disks).Scan(&left)
	return left, err
}

// vmRunEndedSQL says whether the Run r of a VM ended: then the VM's delete starts.
var vmRunEndedSQL = `(r.state IN ` + inList(len(endedStates)) + ` AND NOT EXISTS (SELECT 1 FROM executions e
	WHERE e.run_id = r.id AND e.state != ?))`

func vmRunEndedArgs() []any { return append(anys(endedStates), dispatcherapi.ExecutionEnded) }

func (s *store) runVMs() ([]runVM, error) {
	rows, err := s.db.Query(`SELECT r.id, v.name, v.machine_kind, `+vmRunEndedSQL+`,
		v.name != r.vm, v.created_at IS NOT NULL, v.create_error, v.delete_error,
		v.data_disk != '' AND EXISTS (SELECT 1 FROM vms o WHERE o.data_disk = v.data_disk AND o.name != v.name
			AND o.deleted_at IS NULL)
		FROM vms v JOIN runs r ON r.id = v.run_id WHERE v.deleted_at IS NULL ORDER BY r.created_at, r.id, v.rowid`,
		vmRunEndedArgs()...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var vms []runVM
	for rows.Next() {
		var v runVM
		if err := rows.Scan(&v.run, &v.vm, &v.machineKind, &v.ended, &v.replaced, &v.created, &v.createError,
			&v.deleteError, &v.diskOnOtherVM); err != nil {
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
		_, err = tx.Exec(`UPDATE vms SET `+failed+` = ? WHERE name = ?`, why, c.vm)
	} else {
		_, err = tx.Exec(`UPDATE vms SET `+done+` = ?, `+failed+` = '' WHERE name = ?`, at.UnixMicro(), c.vm)
	}
	if err != nil {
		return err
	}
	switch {
	case c.op == vmCreate:
		err = setVMWaitReason(tx, c.vm, at)
		if err == nil && result == nil {
			err = recordDiskAttach(tx, c.vm, at)
		}
	case result == nil:
		err = freeDataDisk(tx, c.vm, at)
		if err == nil {
			err = setDiskWaitReason(tx, c.vm, at)
		}
	default:
		err = setDiskWaitReason(tx, c.vm, at)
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

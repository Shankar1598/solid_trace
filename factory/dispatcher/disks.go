package dispatcher

import (
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// The kept disks of the dev VMs. The delete of a dev VM keeps its boot
// disk: on Google Cloud, the stateful policy of the dev pool's group keeps
// it (auto-delete NEVER). A person can have files on the VM that the WIP
// save does not keep: files that git ignores, large files, the home, and
// the work after the last checkpoint. The Dispatcher records each kept
// disk with the VM's name and Run, and so with the Run's Organization,
// Project, person and base branch.

// DefaultEnvironmentDiskKeep is how long the Dispatcher keeps the disk of
// a dev VM after the VM's delete, when the operator sets no other time.
const DefaultEnvironmentDiskKeep = 7 * 24 * time.Hour

// eventDiskKept is the run event of a kept disk: disk.name, and
// disk.deletes_at, when the keep time ends.
const eventDiskKept = "disk_kept"

// keep is how long the Dispatcher keeps the disk of a dev VM.
func (s *store) keep() time.Duration {
	if s.diskKeep > 0 {
		return s.diskKeep
	}
	return DefaultEnvironmentDiskKeep
}

// keepDisk records the disk of the VM vm, whose delete was done at at, in
// tx, with the run event of its Run. A VM with no create that exited 0
// and no create that failed has no disk. A create that failed can have
// made the VM and its disk, so its disk is recorded too: the disk delete
// command of a disk that does not exist exits 0. A second record of the
// same disk changes nothing.
func keepDisk(tx *sql.Tx, vm string, keep time.Duration, at time.Time) error {
	var runID string
	err := tx.QueryRow(`INSERT INTO disks (name, run_id, machine_kind, kept_at)
		SELECT name, run_id, machine_kind, ? FROM vms WHERE name = ? AND (created_at IS NOT NULL OR create_error != '')
		ON CONFLICT (name) DO NOTHING RETURNING run_id`, at.UnixMicro(), vm).Scan(&runID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return recordEvent(tx, at, runID, eventDiskKept, map[string]any{"disk.name": vm,
		"disk.deletes_at": at.Add(keep).UTC().Format(time.RFC3339)})
}

// eventDiskDeleted is the run event of a kept disk that the disk delete
// command deleted: disk.name.
const eventDiskDeleted = "disk_deleted"

// maxCreatesWithDisk is how many creates of a dev VM with a kept disk can
// fail before the Dispatcher makes the VM with no disk. A zonal disk
// forces the VM into the disk's zone, which can have no Spot capacity.
const maxCreatesWithDisk = 2

// keptDisk is a kept disk that is to delete: its keep time ended, and no
// VM that is not deleted mounts it.
type keptDisk struct {
	name, run, machineKind string
	// deleteError is the last failure of its delete ("" is none).
	deleteError string
}

// diskCommands are the deletes of the disks. A delete that failed is in
// the list again only with retry, as in vmCommands.
func diskCommands(disks []keptDisk, retry bool) []vmCommand {
	var commands []vmCommand
	for _, k := range disks {
		c := vmCommand{op: diskDelete, run: k.run, vm: k.name, machineKind: k.machineKind, failed: k.deleteError != ""}
		if !c.failed || retry {
			commands = append(commands, c)
		}
	}
	return commands
}

// mountedSQL is true when a VM that is not deleted mounts the disk d, or
// is to be made with it (vms.previous_disk). A VM whose creates with the
// disk failed maxCreatesWithDisk times is made with no disk.
var mountedSQL = fmt.Sprintf(`EXISTS (SELECT 1 FROM vms m WHERE m.previous_disk = d.name AND m.deleted_at IS NULL
	AND m.previous_failures < %d)`, maxCreatesWithDisk)

// disksToDelete are the kept disks that are not deleted, that were kept
// at or before cutoff, and that no VM mounts. The keep time of a disk
// that a VM mounted does not start again: the disk goes after that VM.
func (s *store) disksToDelete(cutoff time.Time) ([]keptDisk, error) {
	rows, err := s.db.Query(`SELECT d.name, d.run_id, d.machine_kind, d.delete_error FROM disks d
		WHERE d.deleted_at IS NULL AND d.kept_at <= ? AND NOT `+mountedSQL+` ORDER BY d.kept_at, d.name`,
		cutoff.UnixMicro())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var disks []keptDisk
	for rows.Next() {
		var k keptDisk
		if err := rows.Scan(&k.name, &k.run, &k.machineKind, &k.deleteError); err != nil {
			return nil, err
		}
		disks = append(disks, k)
	}
	return disks, rows.Err()
}

// recordDiskDelete keeps the result of the delete c of a kept disk: the
// time of a delete that is done, with the run event of the disk's Run, or
// the error of one that failed.
func (s *store) recordDiskDelete(c vmCommand, result error, at time.Time) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if result != nil {
		why := result.Error()
		if len(why) > maxVMError {
			why = why[:maxVMError]
		}
		if _, err := tx.Exec(`UPDATE disks SET delete_error = ? WHERE name = ?`, why, c.vm); err != nil {
			return err
		}
		return s.commit(tx)
	}
	var runID string
	err = tx.QueryRow(`UPDATE disks SET deleted_at = ?, delete_error = '' WHERE name = ? AND deleted_at IS NULL
		RETURNING run_id`, at.UnixMicro(), c.vm).Scan(&runID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := recordEvent(tx, at, runID, eventDiskDeleted, map[string]any{"disk.name": c.vm}); err != nil {
		return err
	}
	return s.commit(tx)
}

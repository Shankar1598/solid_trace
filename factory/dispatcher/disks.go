package dispatcher

import (
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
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

// The disk that a new dev VM mounts. The create of a dev VM gives it the
// newest kept disk of the same Organization, Project, person and base
// branch (the restore key of environmentRestore), read only. For a VM that
// replaces a lost VM of the same Run, that is the lost VM's disk. A fresh
// dev environment mounts no disk of another Run. A disk is on one VM at a
// time, and a disk whose keep time ended is not chosen.

// sameKeySQL joins the Run r to the Run me when the two have the same
// Organization, Project, kind, person and base branch.
const sameKeySQL = `r.organization_id = me.organization_id AND r.project_id = me.project_id AND r.kind = me.kind
	AND r.started_by_kind = me.started_by_kind AND r.started_by_id = me.started_by_id
	AND r.base_branch = me.base_branch`

// previousDiskWait is the longest time, from the start of a dev
// environment, that the create of its first VM waits for the delete of the
// VM of an earlier dev environment of the same key: that VM's wrapper
// saves at the end (endSaveWait), and then the VM loop deletes it.
const previousDiskWait = 10 * time.Minute

// previousDisk is the kept disk that the create of the dev VM vm gives it
// ("": none). The first create chooses it, and each later create of the VM
// gives the same disk, until maxCreatesWithDisk of them failed: then none.
// wait is true when the create must wait for the delete of a VM whose disk
// is to be the newest. That is the Run's own VM that the VM vm replaces,
// unless its delete failed, and the VM of an ended dev environment of the
// same key, for at most previousDiskWait from the start of the Run.
func (s *store) previousDisk(vm string, at time.Time) (disk string, wait bool, err error) {
	tx, err := s.db.Begin()
	if err != nil {
		return "", false, err
	}
	defer tx.Rollback()
	var chosen sql.NullString
	var failures int
	if err := tx.QueryRow(`SELECT previous_disk, previous_failures FROM vms WHERE name = ?`, vm).
		Scan(&chosen, &failures); err != nil {
		return "", false, err
	}
	if chosen.Valid {
		if failures >= maxCreatesWithDisk {
			return "", false, nil
		}
		return chosen.String, false, nil
	}
	if err := tx.QueryRow(`SELECT EXISTS (SELECT 1 FROM vms v JOIN runs me ON me.id = v.run_id
		JOIN runs r ON `+sameKeySQL+` JOIN vms w ON w.run_id = r.id
		WHERE v.name = ? AND w.name != v.name AND w.deleted_at IS NULL AND w.delete_error = ''
			AND w.created_at IS NOT NULL AND (r.id = me.id OR (NOT me.fresh AND r.state IN `+
		inList(len(endedStates))+` AND me.created_at > ?)))`,
		append(append([]any{vm}, anys(endedStates)...), at.Add(-previousDiskWait).UnixMicro())...).
		Scan(&wait); err != nil || wait {
		return "", wait, err
	}
	err = tx.QueryRow(`SELECT d.name FROM vms v JOIN runs me ON me.id = v.run_id
		JOIN runs r ON `+sameKeySQL+` JOIN disks d ON d.run_id = r.id JOIN vms dv ON dv.name = d.name
		WHERE v.name = ? AND d.deleted_at IS NULL AND d.kept_at > ? AND dv.created_at IS NOT NULL
			AND (r.id = me.id OR NOT me.fresh)
			AND NOT EXISTS (SELECT 1 FROM vms m WHERE m.previous_disk = d.name AND m.name != v.name
				AND m.deleted_at IS NULL AND m.previous_failures < ?)
		ORDER BY d.kept_at DESC, d.name DESC LIMIT 1`, vm, at.Add(-s.keep()).UnixMicro(), maxCreatesWithDisk).
		Scan(&disk)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", false, err
	}
	if _, err := tx.Exec(`UPDATE vms SET previous_disk = ? WHERE name = ?`, disk, vm); err != nil {
		return "", false, err
	}
	return disk, false, s.commit(tx)
}

// previousDiskOf is the kept disk of the current VM of the dev environment
// runID, as the Execution's task gives it (nil: none).
func previousDiskOf(tx *sql.Tx, runID string, keep time.Duration) (*dispatcherapi.PreviousDisk, error) {
	var p dispatcherapi.PreviousDisk
	var failures int
	var keptAt int64
	err := tx.QueryRow(`SELECT d.name, d.run_id, d.kept_at, v.previous_failures FROM runs r
		JOIN vms v ON v.name = r.vm JOIN disks d ON d.name = v.previous_disk WHERE r.id = ?`, runID).
		Scan(&p.Disk, &p.Run, &keptAt, &failures)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	p.KeptUntil = time.UnixMicro(keptAt).Add(keep).UTC()
	if failures >= maxCreatesWithDisk {
		p.NotMounted = fmt.Sprintf("%d creates of this VM with the disk failed (the disk's zone can have no "+
			"capacity), so this VM was made with no disk", maxCreatesWithDisk)
	}
	return &p, nil
}

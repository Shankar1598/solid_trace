package dispatcher

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
)

// The kept disks of the VMs of the dev environments. The delete of such a
// VM keeps its boot disk: on Google Cloud, the stateful policy of the dev
// pool's group keeps it (auto-delete NEVER). A person can have files on the VM that the WIP
// save does not keep: files that git ignores, large files, the home, and
// the work after the last checkpoint. The Dispatcher records each kept
// disk with the VM's name and Run, and so with the Run's Organization,
// Project, person and base branch.

// DefaultEnvironmentDiskKeep is how long the Dispatcher keeps the disk of
// a dev environment's VM after the VM's delete, when the operator sets no other time.
const DefaultEnvironmentDiskKeep = 7 * 24 * time.Hour

// eventDiskKept is the run event of a kept disk: disk.name, and
// disk.deletes_at, when the keep time ends.
const eventDiskKept = "disk_kept"

// keep is how long the Dispatcher keeps the disk of a dev environment's VM.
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

// maxCreatesWithDisk is how many creates of a dev environment's VM with a kept disk can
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
		c := vmCommand{op: diskDelete, run: k.run, disk: k.name, machineKind: k.machineKind,
			failed: k.deleteError != ""}
		if !c.failed || retry {
			commands = append(commands, c)
		}
	}
	return commands
}

// mountedSQL is the SQL condition that a VM that is not deleted, other
// than the VM except, mounts the disk disk, or is to be made with it
// (vms.previous_disk). disk and except are SQL expressions. A VM whose
// creates with the disk failed maxCreatesWithDisk times is made with no
// disk.
func mountedSQL(disk, except string) string {
	return fmt.Sprintf(`EXISTS (SELECT 1 FROM vms m WHERE m.previous_disk = %s AND m.name != %s
		AND m.deleted_at IS NULL AND m.previous_failures < %d)`, disk, except, maxCreatesWithDisk)
}

// disksToDelete are the kept disks that are not deleted, that were kept
// at or before cutoff, and that no VM mounts. The keep time of a disk
// that a VM mounted does not start again: the disk goes after that VM.
func (s *store) disksToDelete(cutoff time.Time) ([]keptDisk, error) {
	rows, err := s.db.Query(`SELECT d.name, d.run_id, d.machine_kind, d.delete_error FROM disks d
		WHERE d.deleted_at IS NULL AND d.kept_at <= ? AND NOT `+mountedSQL("d.name", "''")+`
		ORDER BY d.kept_at, d.name`, cutoff.UnixMicro())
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
		if _, err := tx.Exec(`UPDATE disks SET delete_error = ? WHERE name = ?`, why, c.disk); err != nil {
			return err
		}
		return s.commit(tx)
	}
	var runID string
	err = tx.QueryRow(`UPDATE disks SET deleted_at = ?, delete_error = '' WHERE name = ? AND deleted_at IS NULL
		RETURNING run_id`, at.UnixMicro(), c.disk).Scan(&runID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := recordEvent(tx, at, runID, eventDiskDeleted, map[string]any{"disk.name": c.disk}); err != nil {
		return err
	}
	return s.commit(tx)
}

// The disk that a new VM of a dev environment mounts. Its create gives it the
// newest kept disk of the same Organization, Project, person and base
// branch (the restore key of environmentRestore), read only. For a VM that
// replaces a lost VM of the same Run, that is the lost VM's disk. A fresh
// dev environment mounts no disk of another Run. A disk is on one VM at a
// time, and a disk whose keep time ended is not chosen.

// previousDiskWait is the longest time that the create of a VM waits
// for the delete of a VM whose disk it is to mount (choosePreviousDisk).
// The wrapper of an ended dev environment saves at the end (endSaveWait),
// and then the VM loop deletes its VM. A delete that fails is tried again
// each minute.
const previousDiskWait = 10 * time.Minute

// choosePreviousDisk is the kept disk that the create of the VM vm
// gives it ("": none). The first create chooses it, and each later create
// of the VM gives the same disk, until maxCreatesWithDisk of them failed:
// then none. wait is true when the create must wait for the delete of a VM
// whose disk is to be the newest (vmsToWaitFor). The create waits for at
// most previousDiskWait from its first wait, also while the delete fails.
// Then it chooses from the disks that are kept, and the VM's first shell
// says which disk it does not mount, and why (previous_skipped).
func (s *store) choosePreviousDisk(vm string, at time.Time) (disk string, wait bool, err error) {
	tx, err := s.db.Begin()
	if err != nil {
		return "", false, err
	}
	defer tx.Rollback()
	var chosen sql.NullString
	var failures int
	var since sql.NullInt64
	if err := tx.QueryRow(`SELECT previous_disk, previous_failures, previous_wait_since FROM vms WHERE name = ?`,
		vm).Scan(&chosen, &failures, &since); err != nil {
		return "", false, err
	}
	if chosen.Valid {
		if failures >= maxCreatesWithDisk {
			return "", false, nil
		}
		return chosen.String, false, nil
	}
	waits, err := vmsToWaitFor(tx, vm)
	if err != nil {
		return "", false, err
	}
	var skipped []string
	switch {
	case len(waits) > 0 && !since.Valid:
		if _, err := tx.Exec(`UPDATE vms SET previous_wait_since = ? WHERE name = ?`, at.UnixMicro(), vm); err != nil {
			return "", false, err
		}
		return "", true, s.commit(tx)
	case len(waits) > 0 && at.Before(time.UnixMicro(since.Int64).Add(previousDiskWait)):
		return "", true, nil
	}
	for _, w := range waits {
		skipped = append(skipped, w.skipped())
	}
	// The Run's own disk comes first: a VM that replaces a lost VM mounts
	// the lost VM's disk.
	err = tx.QueryRow(`SELECT d.name FROM vms v JOIN runs me ON me.id = v.run_id
		JOIN runs r ON `+sameKeySQL+` JOIN disks d ON d.run_id = r.id JOIN vms dv ON dv.name = d.name
		WHERE v.name = ? AND d.deleted_at IS NULL AND d.kept_at > ? AND dv.created_at IS NOT NULL
			AND (r.id = me.id OR NOT me.fresh) AND NOT `+mountedSQL("d.name", "v.name")+`
		ORDER BY r.id = me.id DESC, d.kept_at DESC, d.name DESC LIMIT 1`, vm, at.Add(-s.keep()).UnixMicro()).
		Scan(&disk)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", false, err
	}
	if _, err := tx.Exec(`UPDATE vms SET previous_disk = ?, previous_skipped = ? WHERE name = ?`, disk,
		strings.Join(skipped, "; "), vm); err != nil {
		return "", false, err
	}
	return disk, false, s.commit(tx)
}

// waitedVM is a VM that is not deleted, whose disk a new VM is to mount
// after its delete.
type waitedVM struct {
	name, run string
	// deleteError is the last failure of its delete ("" is none).
	deleteError string
}

// skipped is what the first shell of the new VM says when the wait for the
// delete of w ended before the delete.
func (w waitedVM) skipped() string {
	why := "its delete did not end"
	if w.deleteError != "" {
		why = "its delete failed: " + shellText(w.deleteError)
	}
	return fmt.Sprintf("the files of %s's VM %s are not at ~/previous, because that VM is not deleted after %d "+
		"minutes (%s). A disk is mounted only after the delete of its VM", w.run, w.name,
		int(previousDiskWait.Minutes()), why)
}

// vmsToWaitFor are the VMs that are not deleted whose delete the create of
// the VM vm waits for: the Run's own VMs that the VM vm replaces, and,
// for the first VM of a dev environment that is not fresh, the VMs of the
// ended dev environments of the same key. A VM with no create that exited
// 0 has no disk to wait for.
func vmsToWaitFor(tx *sql.Tx, vm string) ([]waitedVM, error) {
	rows, err := tx.Query(`SELECT w.name, r.id, w.delete_error FROM vms v JOIN runs me ON me.id = v.run_id
		JOIN runs r ON `+sameKeySQL+` JOIN vms w ON w.run_id = r.id
		WHERE v.name = ? AND w.name != v.name AND w.deleted_at IS NULL AND w.created_at IS NOT NULL
			AND (r.id = me.id OR (NOT me.fresh AND r.state IN `+inList(len(endedStates))+`
				AND NOT EXISTS (SELECT 1 FROM vms o WHERE o.run_id = me.id AND o.name != v.name)))
		ORDER BY r.id = me.id DESC, w.name`, append([]any{vm}, anys(endedStates)...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var waits []waitedVM
	for rows.Next() {
		var w waitedVM
		if err := rows.Scan(&w.name, &w.run, &w.deleteError); err != nil {
			return nil, err
		}
		waits = append(waits, w)
	}
	return waits, rows.Err()
}

// previousDiskOf is the kept disk of the current VM of the dev environment
// runID, as the Execution's task gives it (nil: none, and no disk that
// the VM does not mount after a wait).
func previousDiskOf(tx *sql.Tx, runID string, keep time.Duration) (*dispatcherapi.PreviousDisk, error) {
	var p dispatcherapi.PreviousDisk
	var failures int
	var lastError string
	var diskRun sql.NullString
	var keptAt sql.NullInt64
	err := tx.QueryRow(`SELECT COALESCE(d.name, ''), d.run_id, d.kept_at, v.previous_failures, v.previous_error,
		v.previous_skipped FROM runs r JOIN vms v ON v.name = r.vm LEFT JOIN disks d ON d.name = v.previous_disk
		WHERE r.id = ?`, runID).Scan(&p.Disk, &diskRun, &keptAt, &failures, &lastError, &p.Skipped)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !diskRun.Valid {
		if p.Skipped == "" {
			return nil, nil
		}
		return &dispatcherapi.PreviousDisk{Skipped: p.Skipped}, nil
	}
	p.Run = diskRun.String
	p.KeptUntil = time.UnixMicro(keptAt.Int64).Add(keep).UTC()
	if failures >= maxCreatesWithDisk {
		p.NotMounted = fmt.Sprintf("%d creates of this VM with the disk failed, so this VM was made with no disk. "+
			"The last error: %s", maxCreatesWithDisk, shellText(lastError))
	}
	return &p, nil
}

// maxShellText is the longest error that a shell line of a dev
// environment shows.
const maxShellText = 300

// shellText is the error why on one line, of at most maxShellText bytes,
// for a shell line.
func shellText(why string) string {
	why = strings.Join(strings.Fields(why), " ")
	if len(why) > maxShellText {
		why = strings.ToValidUTF8(why[:maxShellText], "") + "..."
	}
	return why
}

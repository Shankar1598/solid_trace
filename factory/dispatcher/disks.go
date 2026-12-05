package dispatcher

import (
	"database/sql"
	"errors"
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

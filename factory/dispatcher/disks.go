package dispatcher

import (
	"database/sql"
	"errors"
	"time"
)

const DefaultEnvironmentDiskKeep = 7 * 24 * time.Hour

const eventDiskKept = "disk_kept"

func (s *store) keep() time.Duration {
	if s.diskKeep > 0 {
		return s.diskKeep
	}
	return DefaultEnvironmentDiskKeep
}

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

const eventDiskDeleted = "disk_deleted"

type keptDisk struct {
	name, run, machineKind string
	deleteError            string
}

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

func (s *store) disksToDelete(cutoff time.Time) ([]keptDisk, error) {
	rows, err := s.db.Query(`SELECT d.name, d.run_id, d.machine_kind, d.delete_error FROM disks d
		WHERE d.deleted_at IS NULL AND d.kept_at <= ? ORDER BY d.kept_at, d.name`, cutoff.UnixMicro())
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

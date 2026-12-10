package dispatcher

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
)

const DefaultEnvironmentDiskKeep = 30 * 24 * time.Hour

const (
	eventDiskCreated  = "disk_created"
	eventDiskAttached = "disk_attached"
	eventDiskDeleted  = "disk_deleted"
)

func (s *store) keep() time.Duration {
	if s.diskKeep > 0 {
		return s.diskKeep
	}
	return DefaultEnvironmentDiskKeep
}

var errNoBaseBranch = errors.New("the default branch of the Project is not known yet")

func dataDiskName(runID string, n int) string {
	name := instanceName("data-", runID)
	if n > 1 {
		name = fmt.Sprintf("%s-%d", name, n)
	}
	return name
}

// chooseDataDisk gives the VM vm its data disk: the disk that it has (a
// create that runs again, or a replacement VM, which has its Run's disk),
// else the free disk of its key that was used last (not for a fresh Run),
// else a new disk. A free disk at the end of its keep time is not chosen:
// the VM loop can be deleting it. While the Run's base branch is not
// known, no disk has its key: the VM gets no disk.
func (s *store) chooseDataDisk(vm string, at time.Time) (string, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	var disk, runID, branch string
	var fresh bool
	if err := tx.QueryRow(`SELECT v.data_disk, r.id, r.fresh, r.base_branch FROM vms v JOIN runs r ON r.id = v.run_id
		WHERE v.name = ?`, vm).Scan(&disk, &runID, &fresh, &branch); err != nil {
		return "", err
	}
	if disk != "" {
		return disk, nil
	}
	if branch == "" {
		return "", errNoBaseBranch
	}
	if !fresh {
		err := tx.QueryRow(`SELECT d.name FROM vms v JOIN runs r ON r.id = v.run_id
			JOIN disks d ON `+sameEnvironmentKey("d", "r")+` AND d.machine_kind = v.machine_kind
			WHERE v.name = ? AND d.vm = '' AND d.deleted_at IS NULL AND d.attached_at IS NOT NULL
				AND d.last_used_at > ?
			ORDER BY d.last_used_at DESC, d.name DESC LIMIT 1`, vm, at.Add(-s.keep()).UnixMicro()).Scan(&disk)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return "", err
		}
	}
	if disk == "" {
		var n int
		if err := tx.QueryRow(`SELECT count(*) FROM disks WHERE run_id = ? AND organization_id IS NOT NULL`, runID).
			Scan(&n); err != nil {
			return "", err
		}
		disk = dataDiskName(runID, n+1)
		if _, err := tx.Exec(`INSERT INTO disks (name, run_id, machine_kind, last_used_at, `+
			strings.Join(environmentKey, ", ")+`)
			SELECT ?, r.id, v.machine_kind, ?, r.`+strings.Join(environmentKey, ", r.")+`
			FROM vms v JOIN runs r ON r.id = v.run_id WHERE v.name = ?`, disk, at.UnixMicro(), vm); err != nil {
			return "", err
		}
	}
	if _, err := tx.Exec(`UPDATE disks SET vm = ? WHERE name = ?`, vm, disk); err != nil {
		return "", err
	}
	if _, err := tx.Exec(`UPDATE vms SET data_disk = ? WHERE name = ?`, disk, vm); err != nil {
		return "", err
	}
	return disk, s.commit(tx)
}

// moveDataDisk gives the data disk of the VM from to the VM to, which
// replaces it. The create of to waits for the delete of from.
func moveDataDisk(tx *sql.Tx, from, to string) error {
	if _, err := tx.Exec(`UPDATE disks SET vm = ? WHERE vm = ?`, to, from); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE vms SET data_disk = COALESCE((SELECT name FROM disks WHERE vm = ?), '')
		WHERE name = ?`, to, to); err != nil {
		return err
	}
	return recordDiskWait(tx, from)
}

// recordDiskWait keeps in the create error of the VM that waits for the
// delete of the VM old, which has its data disk, why its create does not
// run. When old is deleted, it clears it, so that the create runs at once.
func recordDiskWait(tx *sql.Tx, old string) error {
	var disk, deleteError string
	var deleted bool
	err := tx.QueryRow(`SELECT data_disk, deleted_at IS NOT NULL, delete_error FROM vms WHERE name = ?`, old).
		Scan(&disk, &deleted, &deleteError)
	if errors.Is(err, sql.ErrNoRows) || disk == "" {
		return nil
	}
	if err != nil {
		return err
	}
	why := ""
	if !deleted {
		why = fmt.Sprintf("waiting for the delete of %s, which has the data disk %s", old, disk)
		if deleteError != "" {
			why += ": its delete failed, and the Dispatcher tries it again each minute: " + deleteError
		}
	}
	_, err = tx.Exec(`UPDATE vms SET create_error = ? WHERE data_disk = ? AND name != ? AND created_at IS NULL
		AND deleted_at IS NULL AND run_id = (SELECT run_id FROM vms WHERE name = ?)`, why, disk, old, old)
	return err
}

func recordDiskAttach(tx *sql.Tx, vm string, at time.Time) error {
	var name, madeBy, runID string
	var attached sql.NullInt64
	err := tx.QueryRow(`SELECT d.name, d.run_id, d.attached_at, v.run_id FROM disks d JOIN vms v ON v.name = d.vm
		WHERE d.vm = ?`, vm).Scan(&name, &madeBy, &attached, &runID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	kind := eventDiskAttached
	if !attached.Valid {
		kind = eventDiskCreated
		if _, err := tx.Exec(`UPDATE disks SET attached_at = ? WHERE name = ?`, at.UnixMicro(), name); err != nil {
			return err
		}
	}
	return recordEvent(tx, at, runID, kind, map[string]any{"disk.name": name, "disk.run": madeBy, "disk.vm": vm})
}

func freeDataDisk(tx *sql.Tx, vm string, at time.Time) error {
	_, err := tx.Exec(`UPDATE disks SET vm = '', last_used_at = ? WHERE vm = ?`, at.UnixMicro(), vm)
	return err
}

func dataDiskOf(ctx context.Context, conn *sql.Conn, runID string, keep time.Duration) (*dispatcherapi.DataDisk,
	error) {
	var d dispatcherapi.DataDisk
	var vm string
	var lastUsed int64
	var deleted sql.NullInt64
	err := conn.QueryRowContext(ctx, `SELECT d.name, d.run_id, d.vm, d.last_used_at, d.deleted_at FROM vms v
		JOIN disks d ON d.name = v.data_disk WHERE v.run_id = ? ORDER BY v.rowid DESC LIMIT 1`, runID).
		Scan(&d.Name, &d.Run, &vm, &lastUsed, &deleted)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	d.New = d.Run == runID
	switch {
	case deleted.Valid:
		at := time.UnixMicro(deleted.Int64).UTC()
		d.DeletedAt = &at
	case vm == "":
		at := time.UnixMicro(lastUsed).Add(keep).UTC()
		d.DeletesAt = &at
	}
	return &d, nil
}

type diskToDelete struct {
	name, run, machineKind string
	deleteError            string
}

func diskCommands(disks []diskToDelete, retry bool) []vmCommand {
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

func (s *store) disksToDelete(cutoff time.Time) ([]diskToDelete, error) {
	rows, err := s.db.Query(`SELECT d.name, d.run_id, d.machine_kind, d.delete_error FROM disks d
		WHERE d.deleted_at IS NULL AND d.vm = '' AND d.last_used_at <= ? ORDER BY d.last_used_at, d.name`,
		cutoff.UnixMicro())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var disks []diskToDelete
	for rows.Next() {
		var k diskToDelete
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
		RETURNING COALESCE((SELECT v.run_id FROM vms v WHERE v.data_disk = disks.name ORDER BY v.rowid DESC LIMIT 1),
			run_id)`, at.UnixMicro(), c.disk).Scan(&runID)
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

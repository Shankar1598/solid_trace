package dispatcher

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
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

var errDefaultBranchWait = createWait("the default branch of the Project's repository")

func dataDiskName(runID string, n int) string {
	name := instanceName("data-", runID)
	if n > 1 {
		name = fmt.Sprintf("%s-%d", name, n)
	}
	return name
}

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
		return "", errDefaultBranchWait
	}
	if !fresh {
		var holder string
		disk, holder, err = nextDataDisk(context.Background(), tx, runID, at, s.keep())
		if err != nil {
			return "", err
		}
		if holder != "" {
			return "", holderWait(tx, holder, disk)
		}
	}
	if disk == "" {
		var n int
		if err := tx.QueryRow(`SELECT count(*) FROM disks WHERE run_id = ?`, runID).Scan(&n); err != nil {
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

// diskHolder is the SQL of the Run whose VM has the data disk d: a VM that
// is not deleted and has d in vms.data_disk. It is NULL for a free disk.
func diskHolder(d string) string {
	return `(SELECT o.run_id FROM vms o WHERE o.data_disk = ` + d + `.name AND o.deleted_at IS NULL
		ORDER BY o.rowid DESC LIMIT 1)`
}

type rowQuerier interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// nextDataDisk is the data disk that the next dev environment of the key of
// runID gets: the disk of the key that was used last, and no other. A free
// disk was used last at the delete of its last VM, a disk that a Run which
// ended still has at the end of that Run, and a disk that an active Run has
// now. When an active Run has that disk, the next dev environment gets a new
// disk, and disk is empty. When a Run which ended has it, holder is that
// Run, and the next dev environment waits for it. At the same time of use, a
// disk that a Run which ended has comes first, then a free disk.
func nextDataDisk(ctx context.Context, q rowQuerier, runID string, at time.Time, keep time.Duration) (disk,
	holder string, err error) {
	var active bool
	err = q.QueryRowContext(ctx, `SELECT name, COALESCE(holder, ''), holder IS NOT NULL AND NOT ended FROM (
			SELECT d.name, d.attached_at, d.last_used_at, h.id AS holder, h.state IN `+inList(len(endedStates))+` AS ended,
				MAX(h.created_at, COALESCE((SELECT MAX(COALESCE(e.ended_at, ?)) FROM executions e WHERE e.run_id = h.id),
					0)) AS end_at
			FROM runs me
			JOIN disks d ON `+sameEnvironmentKey("d", "me")+` AND d.machine_kind = me.machine_kind
			LEFT JOIN runs h ON h.id = `+diskHolder("d")+`
			WHERE me.id = ? AND d.deleted_at IS NULL)
		WHERE CASE WHEN holder IS NULL THEN attached_at IS NOT NULL AND last_used_at > ?
			WHEN ended THEN attached_at IS NOT NULL ELSE 1 END
		ORDER BY CASE WHEN holder IS NULL THEN last_used_at WHEN ended THEN end_at ELSE ? END DESC,
			CASE WHEN holder IS NULL THEN 1 WHEN ended THEN 2 ELSE 0 END DESC, name DESC LIMIT 1`,
		slices.Concat(anys(endedStates), []any{at.UnixMicro(), runID, at.Add(-keep).UnixMicro(), at.UnixMicro()})...).
		Scan(&disk, &holder, &active)
	if errors.Is(err, sql.ErrNoRows) || active {
		return "", "", nil
	}
	return disk, holder, err
}

func moveDataDisk(tx *sql.Tx, from, to string, at time.Time) error {
	if _, err := tx.Exec(`UPDATE disks SET vm = ? WHERE vm = ?`, to, from); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE vms SET data_disk = COALESCE((SELECT name FROM disks WHERE vm = ?), '')
		WHERE name = ?`, to, to); err != nil {
		return err
	}
	return setDiskWaitReason(tx, from, at)
}

const freshStartHint = "to start at once on a new data disk, stop this dev environment and start one with --fresh"

// holderWait is the wait of a create for the data disk that the ended Run
// holder still has, with the error of its VM's delete when that failed.
func holderWait(tx *sql.Tx, holder, disk string) error {
	var vm, deleteError string
	err := tx.QueryRow(`SELECT name, delete_error FROM vms WHERE data_disk = ? AND deleted_at IS NULL
		AND delete_error != '' ORDER BY rowid DESC LIMIT 1`, disk).Scan(&vm, &deleteError)
	if errors.Is(err, sql.ErrNoRows) {
		return createWait(fmt.Sprintf("the end of %s, which has the data disk %s; %s", holder, disk, freshStartHint))
	}
	if err != nil {
		return err
	}
	return createWait(fmt.Sprintf("the delete of %s, the VM of %s that has the data disk %s; %s; the delete failed, "+
		"and the Dispatcher tries it again each minute: %s", vm, holder, disk, freshStartHint, deleteError))
}

// setDiskWaitReason sets the create error of the VM that waits for the delete
// of old, which has its data disk, and the reason of its Run.
func setDiskWaitReason(tx *sql.Tx, old string, at time.Time) error {
	var disk, deleteError string
	var deleted bool
	err := tx.QueryRow(`SELECT data_disk, deleted_at IS NOT NULL, delete_error FROM vms WHERE name = ?`, old).
		Scan(&disk, &deleted, &deleteError)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if disk == "" {
		return nil
	}
	why := ""
	if !deleted {
		why = createWaitPrefix + fmt.Sprintf("the delete of %s, which has the data disk %s", old, disk)
		if deleteError != "" {
			why += ": its delete failed, and the Dispatcher tries it again each minute: " + deleteError
		}
	}
	if _, err := tx.Exec(`UPDATE vms SET create_error = ? WHERE data_disk = ? AND name != ? AND created_at IS NULL
		AND deleted_at IS NULL AND run_id = (SELECT run_id FROM vms WHERE name = ?)`, why, disk, old, old); err != nil {
		return err
	}
	var current string
	if err := tx.QueryRow(`SELECT r.vm FROM runs r JOIN vms v ON v.run_id = r.id WHERE v.name = ?`, old).
		Scan(&current); err != nil {
		return err
	}
	return setVMWaitReason(tx, current, at)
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
	_, err := tx.Exec(`UPDATE disks SET vm = '', last_used_at = ? WHERE name = (SELECT data_disk FROM vms WHERE name = ?)
		AND `+diskHolder("disks")+` IS NULL`, at.UnixMicro(), vm)
	return err
}

func dataDiskOf(ctx context.Context, conn *sql.Conn, runID string, at time.Time, keep time.Duration) (
	*dispatcherapi.DataDisk, error) {
	var d dispatcherapi.DataDisk
	var free bool
	var lastUsed int64
	var deleted sql.NullInt64
	err := conn.QueryRowContext(ctx, `SELECT d.name, d.run_id, d.attached_at IS NOT NULL, `+diskHolder("d")+` IS NULL,
		d.last_used_at, d.deleted_at FROM vms v JOIN disks d ON d.name = v.data_disk WHERE v.run_id = ?
		ORDER BY v.rowid DESC LIMIT 1`, runID).Scan(&d.Name, &d.Run, &d.Used, &free, &lastUsed, &deleted)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	d.New = d.Run == runID
	if deleted.Valid {
		deletedAt := time.UnixMicro(deleted.Int64).UTC()
		d.DeletedAt = &deletedAt
		return &d, nil
	}
	if free {
		deletesAt := time.UnixMicro(lastUsed).UTC()
		if d.Used {
			deletesAt = deletesAt.Add(keep)
		}
		d.DeletesAt = &deletesAt
	}
	next, _, err := nextDataDisk(ctx, conn, runID, at, keep)
	d.Next = next == d.Name
	return &d, err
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
		WHERE d.deleted_at IS NULL AND `+diskHolder("d")+` IS NULL AND (d.last_used_at <= ? OR d.attached_at IS NULL)
		ORDER BY d.last_used_at, d.name`,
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

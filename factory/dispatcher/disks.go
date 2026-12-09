package dispatcher

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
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

// maxCreatesWithDisk is how many creates of a dev environment's VM with a kept disk can
// fail before the Dispatcher makes the VM with no disk. A zonal disk
// forces the VM into the disk's zone, which can have no Spot capacity.
const maxCreatesWithDisk = 2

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

func mountedSQL(disk, except string) string {
	return fmt.Sprintf(`EXISTS (SELECT 1 FROM vms m WHERE m.previous_disk = %s AND m.name != %s
		AND m.deleted_at IS NULL AND m.previous_failures < %d)`, disk, except, maxCreatesWithDisk)
}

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

const previousDiskWait = 10 * time.Minute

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

type waitedVM struct {
	name, run   string
	deleteError string
}

func (w waitedVM) skipped() string {
	why := "its delete did not end"
	if w.deleteError != "" {
		why = "its delete failed: " + shellText(w.deleteError)
	}
	return fmt.Sprintf("the files of %s's VM %s are not at ~/previous, because that VM is not deleted after %d "+
		"minutes (%s). A disk is mounted only after the delete of its VM", w.run, w.name,
		int(previousDiskWait.Minutes()), why)
}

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

const maxShellText = 300

func shellText(why string) string {
	why = strings.Join(strings.Fields(why), " ")
	if len(why) > maxShellText {
		why = strings.ToValidUTF8(why[:maxShellText], "") + "..."
	}
	return why
}

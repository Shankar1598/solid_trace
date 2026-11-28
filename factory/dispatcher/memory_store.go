package dispatcher

import (
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
)

// The Factory memory in SQLite: each version of each memory file is one
// row of memory_versions, and no row changes. The current version of a
// file is its highest version. The rules of a write are in memory.go.

// memoryHead is a version of one memory file: the highest version, or
// the version that a write adds.
type memoryHead struct {
	version, base int
	hash          string
	// twoWriters is the mark of two writers (see decideMemoryWrite).
	twoWriters bool
}

func (h memoryHead) deleted() bool { return h.hash == "" }

// errMemoryExists refuses a person's new file when the file has a
// current version.
var errMemoryExists = errors.New("the memory file exists")

// errNoSettings refuses a write to a Project with no Factory settings.
var errNoSettings = errors.New("the Project has no Factory settings")

// saveMemory applies the writes to the memory of the Organization's
// Project in one transaction: the deletes first, then the other writes,
// each in its order. Thus a delete makes room for an add of the same save
// at the limit of files. Each write gets its result at its index, or the
// refusal of the write. It also gives the number of current files of the
// Project after the writes. The writes have one writer and one write of
// each name. Only a database error or a Project with no Factory settings
// refuses all of them.
func (s *store) saveMemory(organizationID, projectID string, writes []memoryWrite, at time.Time) ([]memoryResult, int, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, 0, err
	}
	defer tx.Rollback()
	var found int
	err = tx.QueryRow(`SELECT 1 FROM factory_settings WHERE organization_id = ? AND project_id = ?`,
		organizationID, projectID).Scan(&found)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, 0, errNoSettings
	}
	if err != nil {
		return nil, 0, err
	}
	var files int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM memory_versions m JOIN (SELECT name, MAX(version) AS version
		FROM memory_versions WHERE project_id = ? GROUP BY name) c USING (name, version)
		WHERE m.project_id = ? AND m.hash != ''`, projectID, projectID).Scan(&files); err != nil {
		return nil, 0, err
	}
	// written is the number of versions that the writer wrote: the Run of
	// a Run's writer in all, a person in the Project in the last day. A
	// person's delete adds no text, so it does not count.
	var written int
	if len(writes) > 0 {
		var err error
		switch w := writes[0].writer; {
		case w.RunID != "":
			err = tx.QueryRow(`SELECT COUNT(*) FROM memory_versions WHERE writer_run = ?`, w.RunID).Scan(&written)
		case w.Person != nil:
			err = tx.QueryRow(`SELECT COUNT(*) FROM memory_versions WHERE project_id = ? AND writer_user_id = ?
				AND written_at > ? AND hash != ''`, projectID, w.Person.ID, at.Add(-24*time.Hour).UnixMicro()).Scan(&written)
		}
		if err != nil {
			return nil, 0, err
		}
	}
	order := make([]int, 0, len(writes))
	for _, deletes := range []bool{true, false} {
		for i, write := range writes {
			if write.delete == deletes {
				order = append(order, i)
			}
		}
	}
	results := make([]memoryResult, len(writes))
	for _, i := range order {
		write := writes[i]
		head, err := memoryHeadOf(tx, projectID, write.name)
		if err != nil {
			return nil, 0, err
		}
		hash := write.hash()
		repeat, err := memoryRepeat(tx, projectID, write, hash)
		if err != nil {
			return nil, 0, err
		}
		next, result := decideMemoryWrite(head, write, hash, repeat, files, written)
		results[i] = result
		if next == nil {
			continue
		}
		var text *string
		if !next.deleted() {
			text = &write.text
		}
		if _, err := tx.Exec(`INSERT INTO memory_versions (project_id, name, version, text, hash, written_at,
			base_version, two_writers, `+writerColumns("")+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			append([]any{projectID, write.name, next.version, text, next.hash, at.UnixMicro(), next.base,
				next.twoWriters}, writerArgs(write.writer)...)...); err != nil {
			return nil, 0, err
		}
		written++
		switch {
		case next.deleted():
			files--
		case head == nil || head.deleted():
			files++
		}
	}
	return results, files, tx.Commit()
}

// memoryHeadOf reads the highest version of the file name (nil when the
// file has no version).
func memoryHeadOf(tx *sql.Tx, projectID, name string) (*memoryHead, error) {
	var h memoryHead
	err := tx.QueryRow(`SELECT version, base_version, hash, two_writers FROM memory_versions
		WHERE project_id = ? AND name = ? ORDER BY version DESC LIMIT 1`, projectID, name).
		Scan(&h.version, &h.base, &h.hash, &h.twoWriters)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &h, err
}

// memoryRepeat finds the version that the write repeats (0 for none):
// the newest version that the writer wrote of the file, when it has the
// base and the hash of the write. A Run's writer is its Execution. A
// person's write repeats only when it gives the version that the person
// opened, which is the base of the version that it made. Thus a retry
// after a lost answer gets the stored version, also when another writer
// wrote after it. A new write after a later write of the same writer,
// such as an add again after a delete, is not a repeat.
func memoryRepeat(tx *sql.Tx, projectID string, w memoryWrite, hash string) (int, error) {
	column, writer, base := "writer_execution", w.writer.ExecutionID, w.base
	if w.byPerson() {
		if w.opened == nil || w.writer.Person == nil {
			return 0, nil
		}
		column, writer, base = "writer_user_id", w.writer.Person.ID, *w.opened
	}
	if writer == "" {
		return 0, nil
	}
	var version, storedBase int
	var storedHash string
	err := tx.QueryRow(`SELECT version, base_version, hash FROM memory_versions WHERE project_id = ? AND name = ?
		AND writer_kind = ? AND `+column+` = ? ORDER BY version DESC LIMIT 1`,
		projectID, w.name, w.writer.Kind, writer).Scan(&version, &storedBase, &storedHash)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return 0, nil
	case err != nil:
		return 0, err
	case storedBase != base || storedHash != hash:
		return 0, nil
	}
	return version, nil
}

// writerFields are the columns of a version's writer, in the order of
// writerArgs and writerRow.dest.
var writerFields = []string{"writer_kind", "writer_run", "writer_execution", "writer_user_id", "writer_user_name"}

// writerColumns lists the writer's columns of the table ("" for no
// table name).
func writerColumns(table string) string {
	if table == "" {
		return strings.Join(writerFields, ", ")
	}
	return table + "." + strings.Join(writerFields, ", "+table+".")
}

func writerArgs(w dispatcherapi.MemoryWriter) []any {
	var writerPersonID, writerPersonName string
	if w.Person != nil {
		writerPersonID, writerPersonName = w.Person.ID, w.Person.Name
	}
	return []any{w.Kind, w.RunID, w.ExecutionID, writerPersonID, writerPersonName}
}

// writerRow is a writer as its columns keep it.
type writerRow struct{ kind, run, execution, userID, userName string }

// dest gives the scan targets of the writer's columns.
func (r *writerRow) dest() []any {
	return []any{&r.kind, &r.run, &r.execution, &r.userID, &r.userName}
}

func (r writerRow) writer() dispatcherapi.MemoryWriter {
	w := dispatcherapi.MemoryWriter{Kind: r.kind, RunID: r.run, ExecutionID: r.execution}
	if r.kind == dispatcherapi.MemoryWriterPerson {
		w.Person = &dispatcherapi.Person{ID: r.userID, Name: r.userName}
	}
	return w
}

// memoryFiles reads the current memory files of the Organization, of its
// Project projectID ("" is each Project), and of the file name ("" is
// each file), with their text, by Project and name. A file whose highest
// version is a delete is not current.
func (s *store) memoryFiles(organizationID, projectID, name string) ([]dispatcherapi.MemoryFile, error) {
	rows, err := s.db.Query(`WITH cur AS (SELECT m.project_id, m.name, MAX(m.version) AS version
			FROM memory_versions m JOIN factory_settings fs ON fs.project_id = m.project_id
			WHERE fs.organization_id = ? AND (? = '' OR m.project_id = ?) AND (? = '' OR m.name = ?)
			GROUP BY m.project_id, m.name)
		SELECT fs.project_slug, c.project_id, c.name, c.version, c.text, c.hash, c.written_at, c.two_writers,
			`+writerColumns("c")+`, a.written_at, `+writerColumns("a")+`
		FROM cur JOIN memory_versions c ON c.project_id = cur.project_id AND c.name = cur.name
			AND c.version = cur.version
		JOIN factory_settings fs ON fs.project_id = c.project_id
		JOIN memory_versions a ON a.project_id = c.project_id AND a.name = c.name AND a.version =
			(SELECT COALESCE(MAX(d.version), 0) + 1 FROM memory_versions d
			WHERE d.project_id = c.project_id AND d.name = c.name AND d.hash = '')
		WHERE c.hash != '' ORDER BY fs.project_slug, c.name`,
		organizationID, projectID, projectID, name, name)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	files := []dispatcherapi.MemoryFile{}
	for rows.Next() {
		var f dispatcherapi.MemoryFile
		var changed, added int64
		var changedBy, addedBy writerRow
		dest := append([]any{&f.Project, &f.ProjectID, &f.Name, &f.Version, &f.Text, &f.Hash, &changed, &f.TwoWriters},
			changedBy.dest()...)
		dest = append(append(dest, &added), addedBy.dest()...)
		if err := rows.Scan(dest...); err != nil {
			return nil, err
		}
		f.ChangedAt, f.AddedAt = time.UnixMicro(changed).UTC(), time.UnixMicro(added).UTC()
		f.ChangedBy, f.AddedBy = changedBy.writer(), addedBy.writer()
		_, f.Description = describeMemory(f.Name, f.Text)
		files = append(files, f)
	}
	return files, rows.Err()
}

// memoryHistory reads the newest versions of the file name of the
// Organization's Project, at most dispatcherapi.MaxMemoryHistory, with their text,
// newest first. older is true when the file has older versions.
func (s *store) memoryHistory(organizationID, projectID, name string) (versions []dispatcherapi.MemoryVersion, older bool, err error) {
	versions, err = s.memoryVersions(`fs.organization_id = ? AND m.project_id = ? AND m.name = ? ORDER BY m.version DESC
		LIMIT ?`, true, organizationID, projectID, name, dispatcherapi.MaxMemoryHistory+1)
	if len(versions) > dispatcherapi.MaxMemoryHistory {
		return versions[:dispatcherapi.MaxMemoryHistory], true, err
	}
	return versions, false, err
}

// runMemory reads the versions that the Run wrote, with no text, oldest
// first.
func (s *store) runMemory(runID string) ([]dispatcherapi.MemoryVersion, error) {
	return s.memoryVersions(`m.writer_run = ? ORDER BY m.written_at, fs.project_slug, m.name, m.version`,
		false, runID)
}

func (s *store) memoryVersions(where string, withText bool, args ...any) ([]dispatcherapi.MemoryVersion, error) {
	text := `''`
	if withText {
		text = `COALESCE(m.text, '')`
	}
	rows, err := s.db.Query(`SELECT fs.project_slug, m.name, m.version, `+text+`, m.hash, m.written_at,
		m.base_version, `+writerColumns("m")+` FROM memory_versions m
		JOIN factory_settings fs ON fs.project_id = m.project_id WHERE `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	versions := []dispatcherapi.MemoryVersion{}
	for rows.Next() {
		var v dispatcherapi.MemoryVersion
		var written int64
		var writer writerRow
		if err := rows.Scan(append([]any{&v.Project, &v.Name, &v.Version, &v.Text, &v.Hash, &written,
			&v.BaseVersion}, writer.dest()...)...); err != nil {
			return nil, err
		}
		v.Deleted = v.Hash == ""
		v.WrittenAt = time.UnixMicro(written).UTC()
		v.Writer = writer.writer()
		versions = append(versions, v)
	}
	return versions, rows.Err()
}

package dispatcher

import (
	"database/sql"
	"errors"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
)

// The Factory memory in SQLite: each version of each memory file is one
// row of memory_versions, and no row changes. The current version of a
// file is its highest version. The rules of a write are in memory.go.

// memoryHead is the highest version of one memory file.
type memoryHead struct {
	version, base int
	hash          string
	// afterDelete is true when the version before it is a delete.
	afterDelete bool
}

func (h memoryHead) deleted() bool { return h.hash == "" }

// errMemoryExists refuses a person's new file when the file has a
// current version.
var errMemoryExists = errors.New("the memory file exists")

// errNoSettings refuses a write to a Project with no Factory settings.
var errNoSettings = errors.New("the Project has no Factory settings")

// saveMemory applies the writes to the memory of the Organization's
// Project in one transaction, in order. Each write gets its result, or
// a problem that refuses it. Only a database error refuses all of them.
func (s *store) saveMemory(organizationID, projectID string, writes []memoryWrite, at time.Time) ([]memoryResult, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var found int
	err = tx.QueryRow(`SELECT 1 FROM factory_settings WHERE organization_id = ? AND project_id = ?`,
		organizationID, projectID).Scan(&found)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errNoSettings
	}
	if err != nil {
		return nil, err
	}
	var files int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM memory_versions m JOIN (SELECT name, MAX(version) AS version
		FROM memory_versions WHERE project_id = ? GROUP BY name) c USING (name, version)
		WHERE m.project_id = ? AND m.hash != ''`, projectID, projectID).Scan(&files); err != nil {
		return nil, err
	}
	results := make([]memoryResult, len(writes))
	for i, write := range writes {
		head, err := memoryHeadOf(tx, projectID, write.name)
		if err != nil {
			return nil, err
		}
		next, result := decideMemoryWrite(head, write, files)
		results[i] = result
		if next == nil {
			continue
		}
		var text *string
		if !next.deleted() {
			text = &write.text
		}
		w := write.writer
		if _, err := tx.Exec(`INSERT INTO memory_versions (project_id, name, version, text, hash, written_at,
			writer_kind, writer_run, writer_execution, writer_user_id, writer_user_name, base_version)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, projectID, write.name, next.version, text, next.hash,
			at.UnixMicro(), w.Kind, w.RunID, w.ExecutionID, personID(w), personName(w), next.base); err != nil {
			return nil, err
		}
		switch {
		case next.deleted():
			files--
		case head == nil || head.deleted():
			files++
		}
	}
	return results, tx.Commit()
}

// memoryHeadOf reads the highest version of the file name (nil when the
// file has no version).
func memoryHeadOf(tx *sql.Tx, projectID, name string) (*memoryHead, error) {
	var h memoryHead
	err := tx.QueryRow(`SELECT c.version, c.base_version, c.hash, COALESCE(p.hash = '', 0) FROM memory_versions c
		LEFT JOIN memory_versions p ON p.project_id = c.project_id AND p.name = c.name AND p.version = c.version - 1
		WHERE c.project_id = ? AND c.name = ? ORDER BY c.version DESC LIMIT 1`, projectID, name).
		Scan(&h.version, &h.base, &h.hash, &h.afterDelete)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &h, err
}

func personID(w dispatcherapi.MemoryWriter) string {
	if w.Person == nil {
		return ""
	}
	return w.Person.ID
}

func personName(w dispatcherapi.MemoryWriter) string {
	if w.Person == nil {
		return ""
	}
	return w.Person.Name
}

func scanWriter(kind, run, execution, userID, userName string) dispatcherapi.MemoryWriter {
	w := dispatcherapi.MemoryWriter{Kind: kind, RunID: run, ExecutionID: execution}
	if kind == dispatcherapi.MemoryWriterPerson {
		w.Person = &dispatcherapi.Person{ID: userID, Name: userName}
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
		SELECT fs.project_slug, c.name, c.version, c.text, c.hash, c.written_at, c.base_version,
			COALESCE(p.hash = '', 0), `+writerColumns("c")+`, a.written_at, `+writerColumns("a")+`
		FROM cur JOIN memory_versions c ON c.project_id = cur.project_id AND c.name = cur.name
			AND c.version = cur.version
		JOIN factory_settings fs ON fs.project_id = c.project_id
		LEFT JOIN memory_versions p ON p.project_id = c.project_id AND p.name = c.name AND p.version = c.version - 1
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
		var base int
		var afterDelete bool
		var c, a [5]string
		if err := rows.Scan(&f.Project, &f.Name, &f.Version, &f.Text, &f.Hash, &changed, &base, &afterDelete,
			&c[0], &c[1], &c[2], &c[3], &c[4], &added, &a[0], &a[1], &a[2], &a[3], &a[4]); err != nil {
			return nil, err
		}
		f.ChangedAt, f.AddedAt = time.UnixMicro(changed).UTC(), time.UnixMicro(added).UTC()
		f.ChangedBy, f.AddedBy = scanWriter(c[0], c[1], c[2], c[3], c[4]), scanWriter(a[0], a[1], a[2], a[3], a[4])
		f.TwoWriters = twoWriters(memoryHead{version: f.Version, base: base, hash: f.Hash, afterDelete: afterDelete})
		_, f.Description = describeMemory(f.Name, f.Text)
		files = append(files, f)
	}
	return files, rows.Err()
}

func writerColumns(table string) string {
	return table + ".writer_kind, " + table + ".writer_run, " + table + ".writer_execution, " + table +
		".writer_user_id, " + table + ".writer_user_name"
}

// memoryHistory reads each version of the file name of the
// Organization's Project, with its text, newest first.
func (s *store) memoryHistory(organizationID, projectID, name string) ([]dispatcherapi.MemoryVersion, error) {
	return s.memoryVersions(`fs.organization_id = ? AND m.project_id = ? AND m.name = ? ORDER BY m.version DESC`,
		true, organizationID, projectID, name)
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
		var w [5]string
		if err := rows.Scan(&v.Project, &v.Name, &v.Version, &v.Text, &v.Hash, &written, &v.BaseVersion,
			&w[0], &w[1], &w[2], &w[3], &w[4]); err != nil {
			return nil, err
		}
		v.Deleted = v.Hash == ""
		v.WrittenAt = time.UnixMicro(written).UTC()
		v.Writer = scanWriter(w[0], w[1], w[2], w[3], w[4])
		versions = append(versions, v)
	}
	return versions, rows.Err()
}

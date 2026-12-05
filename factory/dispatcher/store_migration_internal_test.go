package dispatcher

import (
	"database/sql"
	"encoding/base64"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/solidtrace/cli/dispatcherapi"
)

// databaseBefore is a database of the schema steps before the step that
// has text, and the index of that step.
func databaseBefore(t *testing.T, text string) (*sql.DB, string, int) {
	t.Helper()
	step := -1
	for i, m := range migrations {
		if strings.Contains(m, text) {
			step = i
		}
	}
	if step < 0 {
		t.Fatalf("no schema step has %q", text)
	}
	path := filepath.Join(t.TempDir(), "d.sqlite3")
	db, err := sql.Open("sqlite3", "file:"+path+"?_foreign_keys=on")
	if err != nil {
		t.Fatal(err)
	}
	for i := range step {
		if _, err := db.Exec(migrations[i]); err != nil {
			t.Fatalf("schema step %d: %v", i+1, err)
		}
	}
	if _, err := db.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, step)); err != nil {
		t.Fatal(err)
	}
	return db, path, step
}

// The execution_saves schema step runs on a database with a dev
// environment whose Execution ended with a save. No save of it is
// recorded after the step, so its next dev environment gets a Restore
// with no recorded save: the wrapper restores no commit of its WIP ref.
func TestTheExecutionSavesStepRecordsNoSaveOfAnEarlierExecution(t *testing.T) {
	db, path, _ := databaseBefore(t, "CREATE TABLE execution_saves")
	for _, id := range []string{"r-old", "r-next"} {
		if _, err := db.Exec(`INSERT INTO runs (id, organization_id, organization_slug, project, project_id, prompt,
			state, started_by_id, started_by_name, created_at, kind, machine_kind, base_branch) VALUES (?, '7',
			'example', 'shop', '42', '', ?, ?, ?, 1, 'environment', 'dev-us-east1', 'main')`, id,
			dispatcherapi.StateStopped, ana.id, ana.name); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(`INSERT INTO executions (id, run_id, state, dispatched_at, started_at, ended_at, end_reason,
		form, ready_at, saved) VALUES ('x-old', 'r-old', ?, 1, 1, 2, ?, ?, 1, 1)`, dispatcherapi.ExecutionEnded,
		dispatcherapi.EndStopped, dispatcherapi.FormInteractive); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	key, _ := base64.StdEncoding.DecodeString(testEncryptionKey)
	s, err := openStore(path, key)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.close() })
	if n := count(t, s, `SELECT count(*) FROM execution_saves`); n != 0 {
		t.Errorf("%d saves are recorded after the step, want none", n)
	}
	tx, err := s.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	got, err := restoreOf(tx, "r-next", "new")
	if err != nil || got == nil || got.Run != "r-old" || len(got.Saves) != 0 {
		t.Errorf("the Restore of r-next is %+v, %v: want r-old with no recorded save", got, err)
	}
}

// The vms schema step moves the VM columns of runs to vms, on a database
// of the step before with Runs: a row for the VM of each dev environment,
// with the state of its create and its delete, and no row for a task Run.
// Then runVMs gives the VMs that are not deleted, and no Run waits for a
// lost VM.
func TestTheVMsStepMovesTheVMOfEachDevEnvironment(t *testing.T) {
	step := -1
	for i, m := range migrations {
		if strings.Contains(m, "CREATE TABLE vms") {
			step = i
		}
	}
	if step < 0 {
		t.Fatal("no schema step makes the vms table")
	}
	path := filepath.Join(t.TempDir(), "d.sqlite3")
	db, err := sql.Open("sqlite3", "file:"+path+"?_foreign_keys=on")
	if err != nil {
		t.Fatal(err)
	}
	for i := range step {
		if _, err := db.Exec(migrations[i]); err != nil {
			t.Fatalf("schema step %d: %v", i+1, err)
		}
	}
	if _, err := db.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, step)); err != nil {
		t.Fatal(err)
	}
	for _, r := range []struct {
		id, state, kind, vm, createError string
		created, deleted                 any
	}{
		{"r-live", dispatcherapi.StateTakenOver, "environment", "env-r-live", "", 10, nil},
		{"r-deleted", dispatcherapi.StateStopped, "environment", "env-r-deleted", "", 20, 30},
		{"r-failed", dispatcherapi.StateQueued, "environment", "env-r-failed", "no capacity in the zone", nil, nil},
		{"r-task", dispatcherapi.StateRunning, "task", "", "", nil, nil},
	} {
		machineKind := ""
		if r.kind == "environment" {
			machineKind = "dev-us-east1"
		}
		if _, err := db.Exec(`INSERT INTO runs (id, organization_id, organization_slug, project, prompt, state,
			started_by_id, started_by_name, created_at, kind, machine_kind, vm, vm_created_at, vm_create_error,
			vm_deleted_at) VALUES (?, '7', 'example', 'shop', '', ?, ?, ?, 1, ?, ?, ?, ?, ?, ?)`, r.id, r.state, ana.id,
			ana.name, r.kind, machineKind, r.vm, r.created, r.createError, r.deleted); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	key, _ := base64.StdEncoding.DecodeString(testEncryptionKey)
	s, err := openStore(path, key)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.close() })
	type vmRow struct {
		name, run, machineKind, createError, deleteError string
		created, deleted                                 sql.NullInt64
	}
	rows, err := s.db.Query(`SELECT name, run_id, machine_kind, create_error, delete_error, created_at, deleted_at
		FROM vms ORDER BY name`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []vmRow
	for rows.Next() {
		var v vmRow
		if err := rows.Scan(&v.name, &v.run, &v.machineKind, &v.createError, &v.deleteError, &v.created,
			&v.deleted); err != nil {
			t.Fatal(err)
		}
		got = append(got, v)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	set := func(n int64) sql.NullInt64 { return sql.NullInt64{Int64: n, Valid: true} }
	want := []vmRow{
		{name: "env-r-deleted", run: "r-deleted", machineKind: "dev-us-east1", created: set(20), deleted: set(30)},
		{name: "env-r-failed", run: "r-failed", machineKind: "dev-us-east1", createError: "no capacity in the zone"},
		{name: "env-r-live", run: "r-live", machineKind: "dev-us-east1", created: set(10)},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("the vms rows are %+v, want %+v", got, want)
	}
	vms, err := s.runVMs()
	if err != nil {
		t.Fatal(err)
	}
	wantVMs := []runVM{
		{run: "r-failed", vm: "env-r-failed", machineKind: "dev-us-east1", createError: "no capacity in the zone"},
		{run: "r-live", vm: "env-r-live", machineKind: "dev-us-east1", created: true},
	}
	if !reflect.DeepEqual(vms, wantVMs) {
		t.Errorf("runVMs gives %+v, want %+v", vms, wantVMs)
	}
	if n := count(t, s, `SELECT count(*) FROM runs WHERE vm_lost_at IS NOT NULL`); n != 0 {
		t.Errorf("%d Runs wait for a lost VM after the step, want none", n)
	}
}

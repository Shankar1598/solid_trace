package dispatcher

import (
	"database/sql"
	"encoding/base64"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
)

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

func TestTheDisksStepKeepsNoDiskOfAVMThatIsDeleted(t *testing.T) {
	db, path, _ := databaseBefore(t, "CREATE TABLE disks")
	for _, r := range []struct {
		id, state string
		deleted   any
	}{{"r-live", dispatcherapi.StateTakenOver, nil}, {"r-ended", dispatcherapi.StateStopped, 30}} {
		if _, err := db.Exec(`INSERT INTO runs (id, organization_id, organization_slug, project, project_id, prompt,
			state, started_by_id, started_by_name, created_at, kind, machine_kind, base_branch, vm) VALUES (?, '7',
			'example', 'shop', '42', '', ?, ?, ?, 1, 'environment', 'dev-us-east1', 'main', ?)`, r.id, r.state, ana.id,
			ana.name, "env-"+r.id); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`INSERT INTO vms (name, run_id, machine_kind, created_at, deleted_at)
			VALUES (?, ?, 'dev-us-east1', 10, ?)`, "env-"+r.id, r.id, r.deleted); err != nil {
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
	if n := count(t, s, `SELECT count(*) FROM disks`); n != 0 {
		t.Errorf("%d disks after the step, want none", n)
	}
	vms, err := s.runVMs()
	if err != nil || len(vms) != 1 || vms[0].vm != "env-r-live" {
		t.Fatalf("runVMs gives %+v (%v), want the live VM", vms, err)
	}
}

func TestTheDataDiskStepKeepsNoDiskWithNoKeyAndEachVM(t *testing.T) {
	db, path, _ := databaseBefore(t, "CREATE UNIQUE INDEX disks_by_vm")
	if _, err := db.Exec(`INSERT INTO runs (id, organization_id, organization_slug, project, project_id, prompt,
		state, started_by_id, started_by_name, created_at, kind, machine_kind, base_branch, vm) VALUES
		('r-old', '7', 'example', 'shop', '42', '', ?, ?, ?, 1, 'environment', 'dev-us-east1', 'main', 'env-r-old'),
		('r-new', '7', 'example', 'shop', '42', '', ?, ?, ?, 2, 'environment', 'dev-us-east1', 'main', 'env-r-new')`,
		dispatcherapi.StateStopped, ana.id, ana.name, dispatcherapi.StateQueued, ana.id, ana.name); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO vms (name, run_id, machine_kind, created_at, deleted_at) VALUES
		('env-r-old', 'r-old', 'dev-us-east1', 10, 20), ('env-r-new', 'r-new', 'dev-us-east1', NULL, NULL)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO disks (name, run_id, machine_kind, kept_at, deleted_at) VALUES
		('env-r-old', 'r-old', 'dev-us-east1', 20, NULL), ('env-r-gone', 'r-old', 'dev-us-east1', 5, 6)`); err != nil {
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
	if n := count(t, s, `SELECT count(*) FROM disks`); n != 0 {
		t.Errorf("%d disks after the step, want none: a disk from before the step has no key", n)
	}
	if disks, err := s.disksToDelete(time.UnixMicro(20).Add(DefaultEnvironmentDiskKeep)); err != nil || len(disks) != 0 {
		t.Errorf("the disks to delete are %+v (%v), want none", disks, err)
	}
	for _, column := range environmentKey {
		_, err := s.db.Exec(`INSERT INTO disks (name, run_id, machine_kind, last_used_at, `+
			strings.Join(environmentKey, ", ")+`) VALUES ('d', 'r-new', 'dev-us-east1', 1, '7', '42', '', ?, 'main')`, ana.id)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.db.Exec(`UPDATE disks SET ` + column + ` = NULL WHERE name = 'd'`); err == nil {
			t.Errorf("a disk can have no %s, want each column of the key NOT NULL", column)
		}
		if _, err := s.db.Exec(`DELETE FROM disks WHERE name = 'd'`); err != nil {
			t.Fatal(err)
		}
	}
	vms, err := s.runVMs()
	if err != nil || len(vms) != 1 || vms[0].vm != "env-r-new" {
		t.Errorf("runVMs gives %+v (%v), want the VM env-r-new that waits for its create", vms, err)
	}
	if got := choose(t, s, "env-r-new", time.UnixMicro(30)); got != "data-r-new" {
		t.Errorf("the data disk of the next dev environment of the same person and branch is %s, want the new "+
			"disk data-r-new", got)
	}
}

func TestTheRunUserStepClearsTheAttachCommandsThatWrappersSent(t *testing.T) {
	db, path, _ := databaseBefore(t, "ADD COLUMN run_user")
	for _, run := range []struct{ id, kind string }{{"r-task", "task"}, {"r-env", "environment"}} {
		if _, err := db.Exec(`INSERT INTO runs (id, organization_id, organization_slug, project, project_id, prompt,
			state, started_by_id, started_by_name, created_at, kind, machine_kind, base_branch) VALUES (?, '7',
			'example', 'shop', '42', '', ?, ?, ?, 1, ?, '', 'main')`, run.id, dispatcherapi.StateTakenOver, ana.id,
			ana.name, run.kind); err != nil {
			t.Fatal(err)
		}
	}
	for _, e := range []struct{ id, run, form string }{{"x-take-over", "r-task", dispatcherapi.FormInteractive},
		{"x-env", "r-env", ""}} {
		if _, err := db.Exec(`INSERT INTO executions (id, run_id, state, dispatched_at, started_at, form, vm, attach)
			VALUES (?, ?, ?, 1, 1, ?, 'vm-1', 'ssh vm-1 sudo -u agent hc connect')`, e.id, e.run,
			dispatcherapi.ExecutionRunning, e.form); err != nil {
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
	for _, run := range []string{"r-task", "r-env"} {
		executions, err := s.executionsOf(run)
		if err != nil || len(executions) != 1 || executions[0].VM != "vm-1" || executions[0].Attach != "" ||
			executions[0].Terminal != "" {
			t.Errorf("after the step the Executions of %s are %+v (%v), want the VM, no attach command and no terminal",
				run, executions, err)
		}
	}
}

func TestTheStepThatDropsTheColumnsOfTheOldDiskChoiceKeepsEachVM(t *testing.T) {
	db, path, _ := databaseBefore(t, "DROP COLUMN previous_wait_since")
	for _, id := range []string{"r-old", "r-live"} {
		if _, err := db.Exec(`INSERT INTO runs (id, organization_id, organization_slug, project, project_id, prompt,
			state, started_by_id, started_by_name, created_at, kind, machine_kind, base_branch, vm) VALUES (?, '7',
			'example', 'shop', '42', '', ?, ?, ?, 1, 'environment', 'dev-us-east1', 'main', ?)`, id,
			dispatcherapi.StateTakenOver, ana.id, ana.name, "env-"+id); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(`INSERT INTO vms (name, run_id, machine_kind, created_at, deleted_at) VALUES
		('env-r-old', 'r-old', 'dev-us-east1', 10, 20)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO vms (name, run_id, machine_kind, created_at, previous_failures,
		previous_wait_since, previous_error, previous_skipped) VALUES ('env-r-live', 'r-live', 'dev-us-east1', 30,
		1, 25, 'no capacity', 'not deleted')`); err != nil {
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
	if n := count(t, s, `SELECT count(*) FROM pragma_table_info('vms') WHERE name LIKE 'previous%'`); n != 0 {
		t.Errorf("the VMs have %d columns of the old disk choice after the step, want none", n)
	}
	vms, err := s.runVMs()
	if err != nil || len(vms) != 1 || vms[0].vm != "env-r-live" || !vms[0].created {
		t.Errorf("runVMs gives %+v (%v), want the live VM, made", vms, err)
	}
}

func TestThePersonCommittersStepKeepsEachCommitterAndToken(t *testing.T) {
	db, path, _ := databaseBefore(t, "CREATE TABLE person_committers")
	key, _ := base64.StdEncoding.DecodeString(testEncryptionKey)
	sealer, err := newSealer(key)
	if err != nil {
		t.Fatal(err)
	}
	sealed := sealer.seal("person forge token 7/1", []byte("ATATT-ana"))
	if _, err := db.Exec(`INSERT INTO person_forge_tokens (organization_id, person_id, token, commit_name, commit_email,
		set_at) VALUES ('7', '1', ?, 'Ana Lima', 'ana@example.com', 1)`, sealed); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	s := testStore(t, path)
	insertStartedRun(t, s, "r1", dispatcherapi.RunEnvironment, time.Now())
	if token, err := s.starterToken(forgeToken, "r1"); err != nil || token != "ATATT-ana" {
		t.Errorf("Ana's token after the step: %q %v", token, err)
	}
	if c, err := s.starterCommitter("r1"); err != nil || c != (dispatcherapi.Committer{Name: "Ana Lima", Email: "ana@example.com"}) {
		t.Errorf("Ana's committer after the step: %+v %v", c, err)
	}
}

func TestTheStepThatDropsThePersonalClaudeTokensKeepsTheSignInTokens(t *testing.T) {
	db, path, _ := databaseBefore(t, "DROP TABLE person_claude_tokens")
	for _, table := range []string{"person_claude_tokens", "person_sign_in_tokens"} {
		if _, err := db.Exec(`INSERT INTO ` + table + ` (organization_id, person_id, token, set_at)
			VALUES ('7', '1', x'00', 1)`); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	s := testStore(t, path)
	var n int
	if err := s.db.QueryRow(`SELECT count(*) FROM sqlite_schema WHERE name = 'person_claude_tokens'`).Scan(&n); err != nil ||
		n != 0 {
		t.Errorf("the database still has the table of the Personal Claude tokens: %d %v", n, err)
	}
	if err := s.db.QueryRow(`SELECT count(*) FROM person_sign_in_tokens`).Scan(&n); err != nil || n != 1 {
		t.Errorf("the sign-in tokens after the step: %d %v, want the one from before", n, err)
	}
}

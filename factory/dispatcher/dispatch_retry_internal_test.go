package dispatcher

import (
	"context"
	"encoding/base64"
	"errors"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
	"github.com/solidtrace/factory/internal/recorder"
)

// flakyRunner is a jwtRunner whose Dispatch fails while fail is true.
type flakyRunner struct {
	jwtRunner
	fail atomic.Bool
}

func (r *flakyRunner) Dispatch(context.Context, RunnerExecution) (string, error) {
	if r.fail.Load() {
		return "", errors.New("the Nomad API is down")
	}
	return "w-next", nil
}

// retryWorld is a Dispatcher with a flakyRunner that fails, no forge
// that answers, and the dev environment r1 of Ana: its Execution e1 kept
// a factory file and lost its machine, so r1 waits for its VM. now is
// the Dispatcher's clock, in Unix microseconds.
type retryWorld struct {
	d      *Dispatcher
	s      *store
	runner *flakyRunner
	now    atomic.Int64
	at     time.Time
	file   string
}

func newRetryWorld(t *testing.T) *retryWorld {
	t.Helper()
	w := &retryWorld{at: time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)}
	w.now.Store(w.at.UnixMicro())
	solidTrace := recorder.New(adminCallerToken)
	t.Cleanup(solidTrace.Close)
	solidTrace.Token(adminCallerToken, recorder.Answer{Sub: "1", Scope: "run_events:write",
		Organizations: []recorder.Organization{{ID: 7, Slug: "example", Name: "Example", Role: "admin"}}})
	path := filepath.Join(t.TempDir(), "dispatcher.sqlite3")
	key, _ := base64.StdEncoding.DecodeString(testEncryptionKey)
	s, err := openStore(path, key)
	if err != nil {
		t.Fatal(err)
	}
	environmentRun(t, s, w.at, true)
	if w.file, err = encodeFactoryFile(factoryFile{Path: FactoryFileName,
		Environment: environmentFile{Setup: "make up"}}); err != nil {
		t.Fatal(err)
	}
	if err := s.setFactoryFile("e1", w.file); err != nil {
		t.Fatal(err)
	}
	if err := s.recordVMCommand(vmCommand{op: vmCreate, run: "r1", vm: "env-r1"}, nil, w.at); err != nil {
		t.Fatal(err)
	}
	readyShell(t, s, "e1", w.at)
	if _, err := s.loseMachine("e1", w.at); err != nil {
		t.Fatal(err)
	}
	s.close()
	_, srv := newTestJWKS(t)
	w.runner = &flakyRunner{jwtRunner: jwtRunner{jwks: srv.URL}}
	w.runner.fail.Store(true)
	d, err := Open(Config{SolidTraceURL: solidTrace.URL(), SolidTraceToken: adminCallerToken, Database: path,
		EncryptionKey: testEncryptionKey, BitbucketAPIURL: "http://127.0.0.1:1",
		MachineKinds: []MachineKind{{Name: "dev-us-east1", MemoryMB: 1024, Purpose: PurposeEnvironment, Max: 15}},
		EnvironmentCreate: "true", EnvironmentDelete: "true", EnvironmentDiskDelete: "true"},
		Options{Now: func() time.Time { return time.UnixMicro(w.now.Load()).UTC() }, Runner: w.runner,
			DispatchEvery: 10 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	w.d, w.s = d, d.store
	return w
}

// advance moves the Dispatcher's clock by d, and wakes the dispatch loop.
func (w *retryWorld) advance(d time.Duration) {
	w.now.Add(d.Microseconds())
	w.d.wakeDispatch()
}

// waitFor waits until query counts at least one row, or fails after 5 s.
func (w *retryWorld) waitFor(t *testing.T, what, query string, args ...any) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); count(t, w.s, query, args...) == 0; time.Sleep(10 *
		time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("no %s", what)
		}
	}
}

// A forge or a Runner error at a later dispatch of a dev environment
// does not end it: its VM, or its last save, holds the person's work. The
// Run stays queued, its VM stays, and the Dispatcher tries again after
// dispatchRetryEvery. The later dispatch uses the factory file of the
// first, with no read from the forge. Only failures in a row for the
// return wait end the Run.
func TestALaterDispatchOfADevEnvironmentThatFailsIsTriedAgain(t *testing.T) {
	w := newRetryWorld(t)
	w.waitFor(t, "end of the dispatch that failed", `SELECT count(*) FROM executions WHERE id != 'e1' AND state = ?
		AND end_reason LIKE '%the Nomad API is down%'`, dispatcherapi.ExecutionEnded)
	got := runState(t, w.s, "r1")
	if got.State != dispatcherapi.StateQueued || !strings.Contains(got.Reason, "the Dispatcher tries again") {
		t.Fatalf("after a failed dispatch, the dev environment is %s (%q), want queued for a new try", got.State,
			got.Reason)
	}
	if n := count(t, w.s, `SELECT count(*) FROM executions WHERE id != 'e1' AND factory_file = ?`, w.file); n != 1 {
		t.Errorf("%d later Executions have the factory file of e1, want 1: the forge does not answer", n)
	}
	if cmds := vmCommands([]runVM{vmOf(t, w.s)}, true); len(cmds) != 0 {
		t.Errorf("the VM commands are %+v, want none: the VM of a queued dev environment stays", cmds)
	}
	// No new try before dispatchRetryEvery.
	w.advance(dispatchRetryEvery - time.Second)
	time.Sleep(100 * time.Millisecond)
	if n := count(t, w.s, `SELECT count(*) FROM executions`); n != 2 {
		t.Errorf("the dev environment has %d Executions before dispatchRetryEvery, want 2", n)
	}
	w.runner.fail.Store(false)
	w.advance(time.Second)
	w.waitFor(t, "new try after dispatchRetryEvery", `SELECT count(*) FROM executions WHERE workload = 'w-next'
		AND state = ?`, dispatcherapi.ExecutionDispatched)
	if got := runState(t, w.s, "r1"); got.State != dispatcherapi.StateQueued {
		t.Errorf("after the new try, the dev environment is %s (%q), want queued for its VM", got.State, got.Reason)
	}

	// The VM is lost again, and the Runner fails for the return wait in a
	// row: the Run ends.
	var next string
	if err := w.s.db.QueryRow(`SELECT id FROM executions WHERE workload = 'w-next'`).Scan(&next); err != nil {
		t.Fatal(err)
	}
	w.runner.fail.Store(true)
	if _, err := w.s.loseMachine(next, time.UnixMicro(w.now.Load())); err != nil {
		t.Fatal(err)
	}
	w.d.wakeDispatch()
	w.waitFor(t, "failed dispatch after the second loss", `SELECT count(*) FROM executions WHERE state = ?
		AND end_reason LIKE '%the Nomad API is down%' AND rowid > (SELECT rowid FROM executions WHERE id = ?)`,
		dispatcherapi.ExecutionEnded, next)
	if got := runState(t, w.s, "r1"); got.State != dispatcherapi.StateQueued {
		t.Fatalf("after the first failure in a new row, the dev environment is %s (%q), want queued", got.State,
			got.Reason)
	}
	w.advance(DefaultEnvironmentReturnWait)
	w.waitFor(t, "end of the dev environment", `SELECT count(*) FROM runs WHERE id = 'r1' AND state = ?`,
		dispatcherapi.StateStopped)
	if got := runState(t, w.s, "r1"); !strings.Contains(got.Reason, "failed for 15m0s in a row") {
		t.Errorf("the reason of the ended dev environment is %q, want the failures in a row", got.Reason)
	}
}

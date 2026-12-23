package dispatcher

import (
	"context"
	"errors"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
	"github.com/solidtrace/factory/forge"
)

// refuse makes SQLite refuse one kind of change, as a fault of the database.
func (w *outcomeWorld) refuse(change, when string) (allow func()) {
	w.t.Helper()
	w.exec(`CREATE TRIGGER fault BEFORE ` + change + ` WHEN ` + when + ` BEGIN SELECT RAISE(ABORT, 'the database has a fault'); END`)
	return func() { w.exec(`DROP TRIGGER fault`) }
}

func TestAnOutcomeRowThatCannotBeMadeStopsNoClose(t *testing.T) {
	w := newOutcomeWorld(t)
	byCheck, byWebhook := w.run(onBitbucket, "r-1"), w.run(onBitbucket, "r-2")
	w.step(time.Hour)
	allow := w.refuse(`INSERT ON pr_outcomes`, `1`)
	w.f.Merge(outcomeRepo, byWebhook)
	w.webhook("{req-1}", "pullrequest:fulfilled", byWebhook)
	w.waitClosed("r-2")
	w.mustBeClosed("r-2", w.clock())
	w.f.SetState(outcomeRepo, byCheck, "DECLINED")
	w.step(prCheckEvery)
	w.mustBeClosed("r-1", w.clock())
	allow()
	w.step(prCheckEvery)

	for id, want := range map[string]string{"r-1": dispatcherapi.PRDeclined, "r-2": dispatcherapi.PRMerged} {
		run, detail := w.detailed(id)
		if run.PROutcome != want || detail.Outcome != nil {
			t.Errorf("%s has the PR outcome %q and the outcome row %+v, want %s and no row", id, run.PROutcome, detail.Outcome, want)
		}
		if n := len(w.events(id, eventPROutcome)); n != 1 {
			t.Errorf("%s has %d pr_outcome events, want 1", id, n)
		}
	}
	if log := w.log.String(); !strings.Contains(log, "could not make the outcome row") || !strings.Contains(log, "the database has a fault") {
		t.Errorf("the log does not say that a row was not made:\n%s", log)
	}
}

func TestAnOutcomeRowAndItsEventAreSavedTogether(t *testing.T) {
	w := newOutcomeWorld(t)
	pr := w.run(onBitbucket, "r-1")
	w.step(time.Hour)
	allow := w.refuse(`INSERT ON outbox`, `NEW.body LIKE '%"event.kind":"outcome_row"%'`)
	w.f.Merge(outcomeRepo, pr)
	w.step(prCheckEvery)
	if o := w.outcome("r-1"); o.Final || o.OpenedAt != nil {
		t.Errorf("without its event, the outcome row is %+v, want no change", o)
	}
	w.mustBeClosed("r-1", w.clock())
	allow()
	w.settle()

	w.mustHaveOneOutcome("r-1")
}

func (w *outcomeWorld) dueRow(at time.Time) outcomeRow {
	w.t.Helper()
	rows, err := w.d.store.dueOutcomes(at)
	if err != nil || len(rows) != 1 {
		w.t.Fatalf("%d outcome rows are due (%v), want 1", len(rows), err)
	}
	return rows[0]
}

// Two Dispatchers can have the same database for some seconds, in an upgrade.
func TestOfTwoWorkersThatReadTheSameOutcomeRowOneChangesIt(t *testing.T) {
	w := newOutcomeWorld(t)
	w.merged(onBitbucket, "r-1")
	next := w.clock().Add(revertSearchEvery)
	read := w.dueRow(next)
	first := read.afterSearch(next, &forge.Commit{Hash: strings.Repeat("a", 40), At: next}, nil)
	for name, second := range map[string]outcomeRow{
		"another revert": read.afterSearch(next, &forge.Commit{Hash: strings.Repeat("b", 40), At: next}, nil),
		"a failure":      read.afterSearch(next, nil, errors.New("the forge is down")),
	} {
		for _, o := range []outcomeRow{first, second} {
			if err := w.d.store.saveOutcome(read, o, next); err != nil {
				t.Fatal(err)
			}
		}
		if o := w.outcome("r-1"); o.Revert.State != dispatcherapi.RevertFound || o.Revert.Commit != first.revertCommit {
			t.Errorf("%s: the revert is %+v, want that of the first worker", name, o.Revert)
		}
		w.mustHaveEventsOf("r-1", "watching", "found")
	}
}

// The next failure of this row is its last one, so a stop must not count as one.
func TestAStopDuringARequestOfTheOutcomeIsNoFailureOfTheForge(t *testing.T) {
	w := newOutcomeWorld(t)
	pr := w.run(onBitbucket, "r-1")
	w.step(time.Hour)
	w.f.FailPath("/commit", http.StatusServiceUnavailable, "The commits are down")
	w.f.Merge(outcomeRepo, pr)
	w.step(prCheckEvery)
	w.f.FailPath("/commit", 0, "")
	reached, release := w.f.HangPath("/commit")
	w.advance(factsFor)
	w.reached(reached)
	w.shut()
	release()
	w.open()
	w.settle()

	if o := w.outcome("r-1"); !o.Final || !o.OpenSeconds.Known || !o.PeopleCommits.Known {
		t.Errorf("after the restart, the outcome row is %+v, want each value known", o)
	}
	w.mustHaveOneOutcome("r-1")
}

// deadForge is an API that closes each connection with no answer.
func deadForge(t *testing.T) (url string, connections *atomic.Int64) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	connections = &atomic.Int64{}
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			connections.Add(1)
			c.Close()
		}
	}()
	return "http://" + l.Addr().String() + "/2.0", connections
}

func TestAForgeThatDoesNotAnswerDelaysNoRowOfTheOtherForge(t *testing.T) {
	w := newOutcomeWorld(t)
	onDead := []string{"r-1", "r-2", "r-3"}
	for _, id := range onDead {
		w.f.SetState(outcomeRepo, w.run(onBitbucket, id), "DECLINED")
	}
	w.f.SetState(outcomeRepo, w.run(onGitHub, "r-4"), "DECLINED")
	w.shut()
	// The two loops have one pass, and the next one is in an hour of real time.
	closes, outcomes := make(chan struct{}, 1), make(chan struct{}, 1)
	d, err := Open(Config{SolidTraceURL: w.solidTrace.URL(), SolidTraceToken: adminCallerToken, Database: w.database,
		EncryptionKey: testEncryptionKey, BitbucketAPIURL: w.f.APIURL(), GitHubAPIURL: w.f.GitHubAPIURL()},
		Options{Now: w.clock, CloseEvery: time.Hour, CloseChecked: func(time.Time) { closes <- struct{}{} },
			OutcomesChecked: func(time.Time) { outcomes <- struct{}{} }})
	if err != nil {
		t.Fatal(err)
	}
	w.d = d
	<-closes
	<-outcomes
	w.exec(`UPDATE pr_outcomes SET facts_final = 0, next_at = recorded_at`)
	url, connections := deadForge(t)
	d.config.BitbucketAPIURL = url
	nextTry := func(id string) (at int64) {
		if err := d.store.db.QueryRow(`SELECT next_at FROM pr_outcomes WHERE run_id = ?`, id).Scan(&at); err != nil {
			t.Fatal(err)
		}
		return at
	}

	tries := map[string]int{}
	for pass := range onDead {
		// Each row that failed before is due again.
		w.advance(factsRetryEvery)
		requests, before := connections.Load(), map[string]int64{}
		for _, id := range onDead {
			before[id] = nextTry(id)
		}
		d.checkOutcomes(context.Background(), w.clock())
		if n := connections.Load() - requests; n != 1 {
			t.Errorf("in pass %d, the forge that does not answer got %d requests, want 1", pass, n)
		}
		if o := w.outcome("r-4"); !o.Final {
			t.Errorf("after pass %d, the row of the other forge is %+v, want it final", pass, o)
		}
		for _, id := range onDead {
			if nextTry(id) != before[id] {
				tries[id]++
			}
		}
	}
	for _, id := range onDead {
		if tries[id] != 1 {
			t.Errorf("in %d passes, the rows had the tries %v, want one for each", len(onDead), tries)
		}
	}
}

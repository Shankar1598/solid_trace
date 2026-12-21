package dispatcher

import (
	"testing"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
)

func TestTheHeadCommitOfTheBoardComesFromACheckWhenNoPRCallWasMade(t *testing.T) {
	const checked = "0123456789abcdef0123456789abcdef01234567"
	w := newStagesWorld(t, "r-1")
	w.stage(t, "e-r-1", "build")
	w.call(t, "e-r-1", "ticket", map[string]any{"ticket": "T1", "event": "add", "title": "Dispatcher",
		"test_commands": []string{"go test ./dispatcher/"}})
	w.call(t, "e-r-1", "ticket", map[string]any{"ticket": "T2", "event": "add", "title": "CLI",
		"test_commands": []string{"go test ./command/"}})
	w.check(t, "e-r-1", checkOf("go test ./dispatcher/", checked, true, true))
	w.check(t, "e-r-1", checkOf("go test ./command/", checked, false, true))

	_, run := w.readRun(t, "r-1")

	if run.HeadCommit != checked {
		t.Errorf("head_commit is %q, want %q, the head of the only check", run.HeadCommit, checked)
	}
	if len(run.WouldRefuse) != 0 {
		t.Fatalf("would_refuse is %+v, want none: the Run made no PR call", run.WouldRefuse)
	}
	if len(run.Tickets) != 2 {
		t.Fatalf("the tickets are %+v, want T1 and T2", run.Tickets)
	}
	for i, wantPassed := range []bool{true, false} {
		last := run.Tickets[i].LastCheck
		if last == nil || last.HeadCommit != checked || last.Passed != wantPassed {
			t.Errorf("the last_check of %s is %+v, want its check at %s with passed %v", run.Tickets[i].ID, last, checked,
				wantPassed)
		}
	}
}

func TestACheckAtANewerHeadAfterAWouldRefuseRowMovesTheHeadCommitOfTheBoard(t *testing.T) {
	const newer = "fedcba9876543210fedcba9876543210fedcba98"
	w := newStagesWorld(t, "r-1")
	w.stage(t, "e-r-1", "build")
	w.call(t, "e-r-1", "ticket", map[string]any{"ticket": "T1", "event": "add", "title": "Dispatcher",
		"test_commands": []string{"go test ./dispatcher/"}})
	refused := w.push(t, "r-1")
	w.pr(t, "e-r-1", prCallBody("Build it", refused))
	if _, run := w.readRun(t, "r-1"); run.HeadCommit != refused || len(run.WouldRefuse) != 1 {
		t.Fatalf("head_commit is %q with %d would-refuse rows, want %s with 1", run.HeadCommit, len(run.WouldRefuse), refused)
	}

	w.check(t, "e-r-1", checkOf("go test ./dispatcher/", newer, true, true))

	_, run := w.readRun(t, "r-1")
	if run.HeadCommit != newer {
		t.Errorf("head_commit is %q, want %q, the head of the check that came after the would-refuse row", run.HeadCommit, newer)
	}
	if last := run.Tickets[0].LastCheck; last == nil || last.HeadCommit != newer {
		t.Errorf("the last_check of T1 is %+v, want its check at %s", last, newer)
	}
}

func TestARunIsActiveForATakeOverAndForAnOpenPRAndNotForAnEndedRunWithAClosedPR(t *testing.T) {
	w := newStagesWorld(t, "r-taken", "r-open-pr", "r-closed")
	db := w.d.store.db
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`UPDATE runs SET state = ? WHERE id = 'r-taken'`, dispatcherapi.StateTakenOver)
	exec(`UPDATE runs SET state = ?, pr_id = 5 WHERE id = 'r-open-pr'`, dispatcherapi.StateDone)
	exec(`UPDATE runs SET state = ?, pr_id = 6, closed_at = ? WHERE id = 'r-closed'`, dispatcherapi.StateDone,
		time.Now().UnixMicro())

	for id, want := range map[string]bool{"r-taken": true, "r-open-pr": true, "r-closed": false} {
		if _, run := w.readRun(t, id); run.Active != want {
			t.Errorf("active of %s is %v, want %v", id, run.Active, want)
		}
	}
}

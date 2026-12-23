package dispatcher

import (
	"fmt"
	"net/http"
	"reflect"
	"testing"

	"github.com/solidtrace/cli/dispatcherapi"
	"github.com/solidtrace/factory/internal/fakeforge"
)

// closedIdle makes a Run that closes for no activity with its PR open.
func (w *outcomeWorld) closedIdle(h outcomeHost, id string) (pr int) {
	w.t.Helper()
	pr = w.run(h, id)
	w.step(31 * day)
	w.mustBeClosed(id, w.clock())
	w.mustHaveNoOutcome(id)
	return pr
}

func (w *outcomeWorld) mustHaveNoOutcome(id string) {
	w.t.Helper()
	_, detail := w.detailed(id)
	if n := len(w.events(id, "outcome_row")); detail.Outcome != nil || n != 0 {
		w.t.Errorf("the Run %s has the outcome row %+v and %d outcome_row events, want none", id, detail.Outcome, n)
	}
}

// mustGetOnlyAnOutcomeRow runs decide, lets 24 hours pass, and fails unless the
// only change of the Run is its outcome row and the event of the row.
func (w *outcomeWorld) mustGetOnlyAnOutcomeRow(id string, decide func()) dispatcherapi.PROutcome {
	w.t.Helper()
	run, events := w.rawRun(id, ""), w.outboxOf(id)

	decide()
	w.step(day)

	o := w.outcome(id)
	if got := w.rawRun(id, ""); !reflect.DeepEqual(got, run) {
		w.t.Errorf("the Run is\n%v\nwant it as before\n%v", got, run)
	}
	after := w.outboxOf(id)
	if len(after) != len(events)+1 || !reflect.DeepEqual(after[:len(events)], events) || after[len(events)]["event.kind"] != "outcome_row" {
		w.t.Errorf("the events of the Run are\n%v\nwant those before and one outcome_row\n%v", after, events)
	}
	return o
}

func TestAPRThatIsMergedAfterTheIdleCloseGivesAnOutcomeRow(t *testing.T) {
	eachOutcomeForge(t, func(t *testing.T, w *outcomeWorld, h outcomeHost) {
		opened := w.clock()
		pr := w.closedIdle(h, "r-1")
		w.step(2 * day)
		var merge string
		merged := w.clock()

		o := w.mustGetOnlyAnOutcomeRow("r-1", func() { merge = w.f.Merge(outcomeRepo, pr) })

		open := dispatcherapi.KnownCount{Known: true, N: int64(merged.Sub(opened).Seconds())}
		if o.PRID != pr || o.Outcome != dispatcherapi.PRMerged || !o.Final || !o.RecordedAt.Equal(w.clock()) ||
			o.OpenedAt == nil || !o.OpenedAt.Equal(opened) || o.DecidedAt == nil || !o.DecidedAt.Equal(merged) ||
			o.OpenSeconds != open || o.PeopleCommits != (dispatcherapi.KnownCount{Known: true}) || o.Revert.State != "watching" {
			t.Errorf("the outcome is %+v, want merged, final, opened at %s, decided at %s, 0 people commits and watching", o, opened, merged)
		}

		revert := w.commit("main", "This reverts commit "+merge+".")
		w.step(nextSearch)
		if o := w.outcome("r-1"); o.Revert.State != "found" || o.Revert.Commit != revert {
			t.Errorf("the revert is %+v, want %s found", o.Revert, revert)
		}
	})
}

func TestAPRThatIsDeclinedAfterTheIdleCloseGivesAnOutcomeRow(t *testing.T) {
	w := newOutcomeWorld(t)
	pr := w.closedIdle(onBitbucket, "r-1")
	declined := w.clock()

	o := w.mustGetOnlyAnOutcomeRow("r-1", func() { w.f.SetState(outcomeRepo, pr, "DECLINED") })

	if o.Outcome != dispatcherapi.PRDeclined || !o.Final || o.DecidedAt == nil || !o.DecidedAt.Equal(declined) ||
		!o.OpenSeconds.Known || o.Revert.State != "not_merged" {
		t.Errorf("the outcome is %+v, want declined, final, decided at %s and not_merged", o, declined)
	}
}

func TestAPRThatIsMergedWhileTheDispatcherIsStoppedGivesItsRowAtTheStart(t *testing.T) {
	w := newOutcomeWorld(t)
	pr := w.closedIdle(onBitbucket, "r-1")
	w.shut()
	w.f.Merge(outcomeRepo, pr)

	w.open()
	w.settle()

	if o := w.outcome("r-1"); o.Outcome != dispatcherapi.PRMerged || !o.Final {
		t.Errorf("after the start, the outcome is %+v, want merged and final", o)
	}
}

func TestAPRThatStaysOpenAfterTheIdleCloseIsReadOneTimeEach24Hours(t *testing.T) {
	eachOutcomeForge(t, func(t *testing.T, w *outcomeWorld, h outcomeHost) {
		w.closedIdle(h, "r-1")

		var asked []string
		last := -4
		for i := range 20 {
			before := w.f.APICalls()
			w.step(day / 4)
			switch n := w.f.APICalls() - before; {
			case n > 1 || (n == 1 && i-last < 4):
				t.Fatalf("%d requests at hour %d, after those at %v: want at most one each 24 hours", n, 6*(i+1), asked)
			case n == 1:
				asked, last = append(asked, fmt.Sprintf("hour %d", 6*(i+1))), i
			}
		}

		if len(asked) < 4 {
			t.Errorf("in 5 days the forge was asked at %v, want one request each 24 hours", asked)
		}
		w.mustHaveNoOutcome("r-1")
	})
}

func TestAPRIsStillReadJustBefore180DaysAfterTheClose(t *testing.T) {
	w := newOutcomeWorld(t)
	pr := w.closedIdle(onBitbucket, "r-1")
	w.shut()
	w.advance(179 * day)
	w.f.Merge(outcomeRepo, pr)

	w.open()
	w.settle()

	if o := w.outcome("r-1"); o.Outcome != dispatcherapi.PRMerged {
		t.Errorf("179 days after the close, the outcome is %+v, want merged", o)
	}
}

func TestAPRIsNotReadMoreThan180DaysAfterTheClose(t *testing.T) {
	w := newOutcomeWorld(t)
	pr := w.closedIdle(onBitbucket, "r-1")
	w.shut()
	w.advance(181 * day)
	w.f.Merge(outcomeRepo, pr)
	before := w.f.APICalls()

	w.open()
	w.settle()
	w.step(day)
	w.step(day)

	if n := w.f.APICalls() - before; n != 0 {
		t.Errorf("more than 180 days after the close, the forge got %d requests, want none", n)
	}
	w.mustHaveNoOutcome("r-1")
}

func TestAReadOfAClosedRunsPRThatHangsOrFailsDelaysNoCloseAndIsTriedAgain(t *testing.T) {
	w := newOutcomeWorld(t)
	pr := w.closedIdle(onBitbucket, "r-1")
	w.f.Merge(outcomeRepo, pr)
	path := fmt.Sprintf("/pullrequests/%d", pr)
	reached, release := w.f.HangPath(path)
	w.advance(day)
	w.reached(reached)

	other := w.runOn(onBitbucket, "r-2", "main", fakeforge.Commit{Email: agentEmail, Message: "Fix the tax"})
	w.f.Merge(outcomeRepo, other)
	w.advance(prCheckEvery)
	w.settleCloses()
	w.mustBeClosed("r-2", w.clock())

	w.f.FailPath(path, http.StatusServiceUnavailable, "The PR is down")
	release()
	w.settle()
	w.mustHaveNoOutcome("r-1")

	w.f.FailPath(path, 0, "")
	w.step(day)
	if o := w.outcome("r-1"); o.Outcome != dispatcherapi.PRMerged || !o.Final {
		t.Errorf("at the next daily check, the outcome is %+v, want merged and final", o)
	}
}

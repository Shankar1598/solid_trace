package wrapper

import (
	"net/http"
	"os"
	"testing"
)

func TestTheStopHookNamesTheTicketsForAReportThatArrivesWhileItReadsThem(t *testing.T) {
	w := newStopHookWorld(t, reportedDone)
	reported := false
	w.serve(t, func(rw http.ResponseWriter, r *http.Request) {
		if !reported {
			reported = true
			if err := changeRunState(w.state, false, func(s *runState) { s.Reports++ }); err != nil {
				t.Error(err)
			}
		}
		ticketsAnswer("T2 verify")(rw, r)
	})

	checkTicketRefusal(t, w.stop(t), []string{"T2 verify"}, nil)
	checkTicketRefusal(t, w.stop(t), []string{"T2 verify"}, nil)
	if got := w.stop(t); got != "" {
		t.Errorf("the second stop after the new report: %q, want it allowed", got)
	}
}

func TestTheStopHookAllowsTheStopWhenItCannotRecordTheTicketRefusal(t *testing.T) {
	w := newStopHookWorld(t, reportedDone)
	calls := w.serve(t, func(rw http.ResponseWriter, r *http.Request) {
		if err := os.WriteFile(w.state, []byte("not a run state"), 0o600); err != nil {
			t.Error(err)
		}
		ticketsAnswer("T2 verify")(rw, r)
	})

	_, stdout, stderr := w.run()

	if calls.Load() != 1 {
		t.Fatalf("the hook asked for the Build tickets %d times, want 1: %s", calls.Load(), stderr)
	}
	if stdout != "" {
		t.Errorf("the Stop hook wrote %q, want the stop allowed, because the refusal is not recorded", stdout)
	}
}

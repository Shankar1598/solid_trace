package dispatcher

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
)

func TestTheActiveRunsAreThoseThatThePersonStartedOrTookOver(t *testing.T) {
	w := newAdminWorld(t)
	handBackPeople(w)
	takenOverRun(t, w) // Ana holds the take-over of r-1.
	s := w.d.store
	// Ben started r-1, but Ana holds its take-over: it is not one of Ben's.
	if _, err := s.db.Exec(`UPDATE runs SET started_by_id = '202' WHERE id = 'r-1'`); err != nil {
		t.Fatal(err)
	}
	for _, r := range []struct {
		id, state, by string
		sql           string
	}{
		{"r-2", dispatcherapi.StateQueued, ana.id, ""},
		{"r-3", dispatcherapi.StateRunning, "202", ""},
		{"r-4", dispatcherapi.StateDone, ana.id, ""},
		{"r-5", dispatcherapi.StateDone, ana.id, `UPDATE runs SET pr_id = 5 WHERE id = 'r-5'`},
		{"r-6", dispatcherapi.StateWaitingOnPerson, ana.id, `UPDATE runs SET closed_at = 1 WHERE id = 'r-6'`},
		{"r-7", dispatcherapi.StateWaitingOnPerson, ana.id, ""},
		{"r-8", dispatcherapi.StateRunning, ana.id, `UPDATE runs SET started_by_kind = 'schedule' WHERE id = 'r-8'`},
		// Ana's Run in another Organization.
		{"r-9", dispatcherapi.StateRunning, ana.id, `UPDATE runs SET organization_id = '8' WHERE id = 'r-9'`},
	} {
		w.advance(time.Minute)
		insertActiveRun(t, s, r.id, r.state, r.by, w.clock())
		if r.sql != "" {
			if _, err := s.db.Exec(r.sql); err != nil {
				t.Fatal(err)
			}
		}
	}

	for _, c := range []struct {
		token string
		want  []string
	}{{"stk_ana", []string{"r-7", "r-5", "r-2", "r-1"}}, {"stk_ben", []string{"r-3"}}, {"stk_dana", nil}} {
		if got := activeRunIDs(t, w, c.token); !slices.Equal(got, c.want) {
			t.Errorf("%s's Active Runs: %v, want %v", c.token, got, c.want)
		}
	}
}

func TestARunWhoseTakeOverEndedIsNotAnActiveRunOfTheTaker(t *testing.T) {
	w := newAdminWorld(t)
	handBackPeople(w)
	takenOverRun(t, w)
	if got := activeRunIDs(t, w, "stk_ana"); !slices.Equal(got, []string{"r-1"}) {
		t.Fatalf("Ana's Active Runs during the take-over: %v, want [r-1]", got)
	}

	if err := w.d.store.endExecution("t-1", dispatcherapi.ExecutionEnd{Reason: dispatcherapi.EndHandedBack},
		w.clock()); err != nil {
		t.Fatal(err)
	}

	if got := activeRunIDs(t, w, "stk_ana"); len(got) != 0 {
		t.Errorf("Ana's Active Runs after the take-over ended: %v, want none", got)
	}
}

func insertActiveRun(t *testing.T, s *store, id, state, by string, at time.Time) {
	t.Helper()
	run := storedRun{Run: dispatcherapi.Run{ID: id, Organization: "example", Project: "shop", Prompt: "Fix it",
		State: state, StartedBy: dispatcherapi.Person{ID: by}, CreatedAt: at}, organizationID: "7", projectID: "42"}
	if err := s.insertRun(run); err != nil {
		t.Fatal(err)
	}
}

func activeRunIDs(t *testing.T, w *adminWorld, token string) []string {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, dispatcherapi.Path+"/active-runs", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	w.d.Handler().ServeHTTP(rec, req)
	var list dispatcherapi.Runs
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("%s: %d %s", token, rec.Code, rec.Body)
	}
	var ids []string
	for _, r := range list.Runs {
		ids = append(ids, r.ID)
	}
	return ids
}

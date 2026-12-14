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
	takenOverRun(t, w) // r-1 has no person as its starter, and Ana took it over.
	s := w.d.store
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
	} {
		w.advance(time.Minute)
		run := storedRun{Run: dispatcherapi.Run{ID: r.id, Organization: "example", Project: "shop", Prompt: "Fix it",
			State: r.state, StartedBy: dispatcherapi.Person{ID: r.by}, CreatedAt: w.clock()}, organizationID: "7",
			projectID: "42"}
		if err := s.insertRun(run); err != nil {
			t.Fatal(err)
		}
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
		req := httptest.NewRequest(http.MethodGet, dispatcherapi.Path+"/active-runs", nil)
		req.Header.Set("Authorization", "Bearer "+c.token)
		rec := httptest.NewRecorder()
		w.d.Handler().ServeHTTP(rec, req)
		var list dispatcherapi.Runs
		if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
			t.Fatalf("%s: %d %s", c.token, rec.Code, rec.Body)
		}
		var ids []string
		for _, r := range list.Runs {
			ids = append(ids, r.ID)
		}
		if rec.Code != http.StatusOK || !slices.Equal(ids, c.want) {
			t.Errorf("%s's Active Runs: %d %v, want %v", c.token, rec.Code, ids, c.want)
		}
	}
}

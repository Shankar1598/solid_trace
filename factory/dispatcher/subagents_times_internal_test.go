package dispatcher

import (
	"encoding/json"
	"testing"
	"time"
)

// An agent can send any time on the socket of its Run.
func TestASubagentWithATimeOutOfRangeHasTheDispatchersTimeAndEachReadAnswers(t *testing.T) {
	for _, c := range []struct{ name, at string }{
		{"in the year 9999 with a negative offset", "9999-12-31T23:59:59-01:00"},
		{"before the year 2000", "1999-12-31T23:59:59Z"},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newStagesWorld(t, "r-1")
			before := time.Now().Add(-time.Minute)

			w.sendSubagent(t, "e-r-1", subagentEvent{"kind": "start", "agent_id": "a", "at": c.at})

			after := time.Now().Add(time.Minute)
			for _, path := range []string{"/runs?limit=100", "/runs?active=1&limit=100", "/runs/r-1"} {
				type run struct {
					Subagents []gotSubagent `json:"subagents"`
				}
				var got struct {
					run
					Runs []run `json:"runs"`
				}
				body := w.get(t, path)
				if err := json.Unmarshal(body, &got); err != nil {
					t.Errorf("GET %s answers %d bytes that are no JSON object: %v", path, len(body), err)
					continue
				}
				subagents := got.Subagents
				if len(got.Runs) == 1 {
					subagents = got.Runs[0].Subagents
				}
				if len(subagents) != 1 {
					t.Errorf("GET %s gives the subagents %v, want one", path, subagents)
					continue
				}
				if at := subagents[0].StartedAt; at.Before(before) || at.After(after) {
					t.Errorf("GET %s: the subagent started at %v, want the Dispatcher's time, about %v", path, at,
						time.Now().UTC())
				}
			}
		})
	}
}

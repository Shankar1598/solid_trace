package dispatcher

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/solidtrace/cli/dispatcherapi"
)

// subagentFailed is the event of a PostToolUseFailure, which has no agent id.
func subagentFailed(tool string, at int) subagentEvent {
	return subagentEvent{"kind": "stop", "tool_use_id": tool, "at": subagentAt(at)}
}

// wantNoListedSubagent says that no Run of the list has a subagent that works.
func (w *stagesWorld) wantNoListedSubagent(t *testing.T, when string) {
	t.Helper()
	var list struct {
		Runs []struct {
			ID        string        `json:"id"`
			Subagents []gotSubagent `json:"subagents"`
		} `json:"runs"`
	}
	if err := json.Unmarshal(w.get(t, "/runs?limit=50"), &list); err != nil {
		t.Fatal(err)
	}
	for _, run := range list.Runs {
		if len(run.Subagents) != 0 {
			t.Errorf("%s, the list gives %s the subagents %v that work, want none", when, run.ID, run.Subagents)
		}
	}
}

func TestAForegroundSubagentThatWorksWhenTheExecutionEndsIsOneEndedRow(t *testing.T) {
	const description = "T2 verifier: check the cart"
	for name, end := range map[string]func(s *store, executionID string) error{
		"the wrapper's end call": func(s *store, executionID string) error {
			return s.endExecution(executionID, dispatcherapi.ExecutionEnd{Reason: dispatcherapi.EndHarnessExited},
				subagentAt(60))
		},
		"a lost machine": func(s *store, executionID string) error {
			lost, err := s.loseMachine(executionID, subagentAt(60))
			if err == nil && !lost {
				return fmt.Errorf("the Execution had ended")
			}
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			w, orders := newOrdersWorld(t, []subagentEvent{spawned("toolu_1", description, 0),
				subagentStarted("a1", 1)})
			for runID, order := range orders {
				w.sendSubagent(t, "e-"+runID, order...)

				if err := end(w.d.store, "e-"+runID); err != nil {
					t.Fatal(err)
				}

				want := wantSubagent(runID, description, "T2", "verifier", 0, 60)
				want.Model = "opus"
				w.wantSubagents(t, fmt.Sprintf("after the events %v and the end", order), runID, want)
			}
		})
	}
}

func TestAForegroundSubagentThatStoppedBeforeItsPostToolUseIsOneRowThatEndedAtItsStop(t *testing.T) {
	const description = "T2 verifier: check the cart"
	w, orders := newOrdersWorld(t, []subagentEvent{spawned("toolu_1", description, 0), subagentStarted("a1", 1),
		subagentStopped("a1", 2)})
	wantOne := func(when, runID string) {
		t.Helper()
		got := w.subagentsOf(t, runID)
		want := wantSubagent(runID, description, "T2", "verifier", 0, 2)
		if len(got) == 1 {
			want.Model = got[0].Model // the two rows have a model each
		}
		w.wantSubagents(t, when, runID, want)
	}

	for runID, order := range orders {
		w.sendSubagent(t, "e-"+runID, order...)

		wantOne(fmt.Sprintf("after the events %v", order), runID)
	}
	w.wantNoListedSubagent(t, "after the SubagentStop")

	for runID, order := range orders {
		if err := w.d.store.endExecution("e-"+runID,
			dispatcherapi.ExecutionEnd{Reason: dispatcherapi.EndHarnessExited}, subagentAt(60)); err != nil {
			t.Fatal(err)
		}

		wantOne(fmt.Sprintf("after the events %v and the end", order), runID)
	}
}

// The spawn of the tax has no agent type, which is equal to each type.
func TestEachSpawnOfASubagentHidesAtMostOneSecondRowAfterTheExecutionEnds(t *testing.T) {
	const cart, tax = "T1 implementer: the cart", "T2 implementer: the tax"
	w := newStagesWorld(t, "r-1")
	putBuildTicket(t, w.d.store, "r-1", "T1", "build", 0)
	putBuildTicket(t, w.d.store, "r-1", "T2", "build", 0)
	spawnTax := spawned("toolu_tax", tax, 2)
	delete(spawnTax, "agent_type")
	otherType := subagentStarted("a-explore", 5)
	otherType["agent_type"] = "Explore"
	w.sendSubagent(t, "e-r-1", subagentStarted("a-early", 0), spawned("toolu_cart", cart, 1), spawnTax,
		subagentStarted("a-cart", 3), subagentStarted("a-tax", 4), otherType, subagentStarted("a-third", 6))

	if err := w.d.store.endExecution("e-r-1",
		dispatcherapi.ExecutionEnd{Reason: dispatcherapi.EndHarnessExited}, subagentAt(60)); err != nil {
		t.Fatal(err)
	}

	type row struct{ description, ticket, started string }
	var got []row
	for _, s := range w.subagentsOf(t, "r-1") {
		got = append(got, row{s.Description, s.Ticket, s.StartedAt.Format("05")})
		if s.Working || s.EndedAt == nil || !s.EndedAt.Equal(subagentAt(60)) {
			t.Errorf("the subagent is %v, want one that ended at %s", s, subagentAt(60))
		}
	}
	want := []row{
		{"", "", "00"}, // it started before each spawn
		{cart, "T1", "01"},
		{tax, "T2", "02"},
		{"", "", "05"}, // of another type than the spawn of the cart
		{"", "", "06"}, // each spawn has its row already
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("the description, ticket and start second of each row are\n%q\nwant\n%q", got, want)
	}
}

func TestAForegroundSubagentCallThatFailsAfterItsStartIsOneEndedRow(t *testing.T) {
	const description = "T2 verifier: check the cart"
	events := []subagentEvent{spawned("toolu_1", description, 0), subagentStarted("a1", 1),
		subagentFailed("toolu_1", 2)}
	for name, events := range map[string][]subagentEvent{
		"with no SubagentStop": events,
		"with a SubagentStop":  append(events[:3:3], subagentStopped("a1", 3)),
	} {
		t.Run(name, func(t *testing.T) {
			w, orders := newOrdersWorld(t, events)
			for runID, order := range orders {
				w.sendSubagent(t, "e-"+runID, order...)

				got := w.subagentsOf(t, runID)
				want := wantSubagent(runID, description, "T2", "verifier", 0, 2)
				want.Model = "opus"
				if len(got) == 1 && len(order) == 4 {
					want.Model = got[0].Model // the SubagentStop gives the hidden row a model
				}
				w.wantSubagents(t, fmt.Sprintf("after the events %v", order), runID, want)
			}
			w.wantNoListedSubagent(t, "after the call failed")
		})
	}
}

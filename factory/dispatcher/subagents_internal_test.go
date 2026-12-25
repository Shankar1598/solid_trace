package dispatcher

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/solidtrace/cli/dispatcherapi"
)

// maxSubagentRecords is how many subagents a Run keeps.
const maxSubagentRecords = 1000

// gotSubagent is the JSON of one subagent of a Run.
type gotSubagent struct {
	ExecutionID string     `json:"execution_id"`
	Description string     `json:"description"`
	AgentType   string     `json:"agent_type"`
	Model       string     `json:"model"`
	Ticket      string     `json:"ticket"`
	Role        string     `json:"role"`
	StartedAt   time.Time  `json:"started_at"`
	EndedAt     *time.Time `json:"ended_at"`
	Working     bool       `json:"working"`
}

func (s gotSubagent) String() string {
	b, _ := json.Marshal(s)
	return string(b)
}

// subagentAt is the time n seconds after the first event of a test.
func subagentAt(n int) time.Time {
	return time.Date(2026, 12, 22, 10, 0, n, 0, time.UTC)
}

type subagentEvent map[string]any

// The events that the hooks of one subagent send, as the design's table of
// the hooks gives them.
func spawned(tool, description string, at int) subagentEvent {
	return subagentEvent{"kind": "start", "tool_use_id": tool, "description": description,
		"agent_type": "general-purpose", "asked_model": "opus", "at": subagentAt(at)}
}

func subagentStarted(agent string, at int) subagentEvent {
	return subagentEvent{"kind": "start", "agent_id": agent, "agent_type": "general-purpose", "at": subagentAt(at)}
}

func subagentLaunched(tool, agent string, at int) subagentEvent {
	return subagentEvent{"kind": "link", "tool_use_id": tool, "agent_id": agent, "model": "claude-opus-5-5",
		"at": subagentAt(at)}
}

func subagentCompleted(tool, agent string, at int) subagentEvent {
	return subagentEvent{"kind": "stop", "tool_use_id": tool, "agent_id": agent, "model": "claude-opus-5-5",
		"at": subagentAt(at)}
}

func subagentStopped(agent string, at int) subagentEvent {
	return subagentEvent{"kind": "stop", "agent_id": agent, "model": "claude-opus-5-5", "at": subagentAt(at)}
}

// sendSubagent sends the events of an Execution, in this order.
func (w *stagesWorld) sendSubagent(t *testing.T, executionID string, events ...subagentEvent) {
	t.Helper()
	for _, e := range events {
		if rec := w.post(t, executionID, "subagents", e); rec.Code/100 != 2 {
			t.Fatalf("POST subagents %v: %d %s, want 2xx", e, rec.Code, rec.Body)
		}
	}
}

func (w *stagesWorld) subagentsOf(t *testing.T, runID string) []gotSubagent {
	t.Helper()
	var run struct {
		Subagents []gotSubagent `json:"subagents"`
	}
	if err := json.Unmarshal(w.get(t, "/runs/"+runID), &run); err != nil {
		t.Fatal(err)
	}
	return run.Subagents
}

// wantSubagent is the row of a subagent of Execution e-<runID>. An ended
// below 0 is a subagent that works.
func wantSubagent(runID, description, ticket, role string, started, ended int) gotSubagent {
	s := gotSubagent{ExecutionID: "e-" + runID, Description: description, AgentType: "general-purpose",
		Model: "claude-opus-5-5", Ticket: ticket, Role: role, StartedAt: subagentAt(started), Working: ended < 0}
	if ended >= 0 {
		at := subagentAt(ended)
		s.EndedAt = &at
	}
	return s
}

func (w *stagesWorld) wantSubagents(t *testing.T, when, runID string, want ...gotSubagent) {
	t.Helper()
	if got := w.subagentsOf(t, runID); !reflect.DeepEqual(got, want) {
		t.Fatalf("%s, the subagents of %s are\n%v\nwant\n%v", when, runID, got, want)
	}
}

// newOrdersWorld is a stagesWorld with one Run for each order of the events.
// The Runs are there before the Dispatcher opens: its first dispatch would
// take a queued Run that the test adds later.
func newOrdersWorld(t *testing.T, events []subagentEvent) (w *stagesWorld, orders map[string][]subagentEvent) {
	t.Helper()
	orders = map[string][]subagentEvent{}
	var runIDs []string
	for i, order := range eachOrder(events) {
		runID := fmt.Sprintf("r-%d", i)
		orders[runID] = order
		runIDs = append(runIDs, runID)
	}
	w = newStagesWorld(t, runIDs...)
	for _, runID := range runIDs {
		putBuildTicket(t, w.d.store, runID, "T2", "build", 0)
	}
	return w, orders
}

func eachOrder(events []subagentEvent) [][]subagentEvent {
	if len(events) == 0 {
		return [][]subagentEvent{nil}
	}
	var orders [][]subagentEvent
	for i, first := range events {
		rest := slices.Concat(events[:i], events[i+1:])
		for _, order := range eachOrder(rest) {
			orders = append(orders, append([]subagentEvent{first}, order...))
		}
	}
	return orders
}

// Each order has a Run of its own with the same ids, so the test also shows
// that an id counts only in its Run.
func TestTheEventsOfASubagentGiveTheSameRowInEachOrder(t *testing.T) {
	const description = "T2 verifier: check the cart"
	for _, c := range []struct {
		name   string
		events []subagentEvent
		ended  int
	}{
		{"a background subagent that works", []subagentEvent{spawned("toolu_1", description, 0),
			subagentStarted("a1", 1), subagentLaunched("toolu_1", "a1", 2)}, -1},
		{"a background subagent that ended", []subagentEvent{spawned("toolu_1", description, 0),
			subagentStarted("a1", 1), subagentLaunched("toolu_1", "a1", 2), subagentStopped("a1", 3),
			subagentStopped("a1", 4)}, 4},
		{"a foreground subagent that ended", []subagentEvent{spawned("toolu_1", description, 0),
			subagentStarted("a1", 1), subagentStopped("a1", 2), subagentStopped("a1", 3),
			subagentCompleted("toolu_1", "a1", 4)}, 4},
	} {
		t.Run(c.name, func(t *testing.T) {
			w, orders := newOrdersWorld(t, c.events)
			for runID, order := range orders {
				w.sendSubagent(t, "e-"+runID, order...)

				w.wantSubagents(t, fmt.Sprintf("after the events %v", order), runID,
					wantSubagent(runID, description, "T2", "verifier", 0, c.ended))
			}
		})
	}
}

func TestAForegroundSubagentThatWorksIsOneRow(t *testing.T) {
	w, orders := newOrdersWorld(t, []subagentEvent{spawned("toolu_1", "T2 verifier: check the cart", 0),
		subagentStarted("a1", 1)})
	for runID, order := range orders {
		w.sendSubagent(t, "e-"+runID, order...)

		want := wantSubagent(runID, "T2 verifier: check the cart", "T2", "verifier", 0, -1)
		want.Model = "opus" // its PostToolUse, with the full name, comes only at its end
		w.wantSubagents(t, fmt.Sprintf("after the events %v", order), runID, want)
	}
}

func TestTwoSubagentsOfOneTypeThatStartTogetherKeepTheirOwnDescriptions(t *testing.T) {
	const cart, tax = "T1 implementer: the cart", "T2 implementer: the tax"
	world := func(t *testing.T) *stagesWorld {
		w := newStagesWorld(t, "r-1")
		putBuildTicket(t, w.d.store, "r-1", "T1", "build", 0)
		putBuildTicket(t, w.d.store, "r-1", "T2", "build", 0)
		w.sendSubagent(t, "e-r-1", spawned("toolu_cart", cart, 0), spawned("toolu_tax", tax, 1),
			subagentStarted("a-cart", 2), subagentStarted("a-tax", 3))
		return w
	}
	row := func(description, ticket string, started, ended int) gotSubagent {
		return wantSubagent("r-1", description, ticket, "implementer", started, ended)
	}

	t.Run("in the background", func(t *testing.T) {
		w := world(t)
		w.sendSubagent(t, "e-r-1", subagentLaunched("toolu_tax", "a-tax", 4), subagentLaunched("toolu_cart", "a-cart", 5))
		w.wantSubagents(t, "after the two launches", "r-1", row(cart, "T1", 0, -1), row(tax, "T2", 1, -1))

		w.sendSubagent(t, "e-r-1", subagentStopped("a-cart", 6))
		w.wantSubagents(t, "after the first one stopped", "r-1", row(cart, "T1", 0, 6), row(tax, "T2", 1, -1))
	})

	t.Run("in the foreground", func(t *testing.T) {
		w := world(t)
		cartWorks := row(cart, "T1", 0, -1)
		cartWorks.Model = "opus"

		w.sendSubagent(t, "e-r-1", subagentStopped("a-tax", 4), subagentCompleted("toolu_tax", "a-tax", 5))
		w.wantSubagents(t, "after the second one completed", "r-1", cartWorks, row(tax, "T2", 1, 5))

		w.sendSubagent(t, "e-r-1", subagentStopped("a-cart", 6), subagentCompleted("toolu_cart", "a-cart", 7))
		w.wantSubagents(t, "after the two completed", "r-1", row(cart, "T1", 0, 7), row(tax, "T2", 1, 5))
	})
}

func TestAResumedSubagentWorksAgainInTheSameRow(t *testing.T) {
	const description = "T2 verifier: check the cart"
	w := newStagesWorld(t, "r-1")
	putBuildTicket(t, w.d.store, "r-1", "T2", "verify", 0)
	row := func(ended int) gotSubagent { return wantSubagent("r-1", description, "T2", "verifier", 0, ended) }

	w.sendSubagent(t, "e-r-1", spawned("toolu_1", description, 0), subagentStarted("a1", 1),
		subagentLaunched("toolu_1", "a1", 2), subagentStopped("a1", 3))
	w.wantSubagents(t, "after the first turn", "r-1", row(3))

	w.sendSubagent(t, "e-r-1", subagentStarted("a1", 10))
	w.wantSubagents(t, "after the resume", "r-1", row(-1))

	w.sendSubagent(t, "e-r-1", subagentStopped("a1", 4))
	w.wantSubagents(t, "after a late stop of the first turn", "r-1", row(-1))

	w.sendSubagent(t, "e-r-1", subagentStopped("a1", 12))
	w.wantSubagents(t, "after the second turn", "r-1", row(12))
}

func TestTheEndOfAnExecutionEndsItsSubagentsThatWork(t *testing.T) {
	const works, ended, resumed = "T2 verifier: works", "T2 verifier: ended", "T2 verifier: resumed"
	for name, end := range map[string]func(s *store, at time.Time) error{
		"the wrapper's end call": func(s *store, at time.Time) error {
			return s.endExecution("e-r-1", dispatcherapi.ExecutionEnd{Reason: dispatcherapi.EndHarnessExited}, at)
		},
		"a lost machine": func(s *store, at time.Time) error {
			lost, err := s.loseMachine("e-r-1", at)
			if err == nil && !lost {
				return fmt.Errorf("the Execution had ended")
			}
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			w := newStagesWorld(t, "r-1")
			putBuildTicket(t, w.d.store, "r-1", "T2", "verify", 0)
			w.sendSubagent(t, "e-r-1",
				spawned("toolu_1", works, 0), subagentStarted("a1", 1), subagentLaunched("toolu_1", "a1", 2),
				spawned("toolu_2", ended, 3), subagentStarted("a2", 4), subagentLaunched("toolu_2", "a2", 5),
				subagentStopped("a2", 6),
				spawned("toolu_3", resumed, 7), subagentStarted("a3", 8), subagentLaunched("toolu_3", "a3", 9),
				subagentStopped("a3", 10), subagentStarted("a3", 11))

			if err := end(w.d.store, subagentAt(60)); err != nil {
				t.Fatal(err)
			}

			row := func(description string, started, ended int) gotSubagent {
				return wantSubagent("r-1", description, "T2", "verifier", started, ended)
			}
			w.wantSubagents(t, "after the end of the Execution", "r-1", row(works, 0, 60), row(ended, 3, 6),
				row(resumed, 7, 60))
		})
	}
}

func TestASubagentThatTheNextExecutionResumesWorksAgainInTheSameRowWithAClockOneHourBehind(t *testing.T) {
	const description = "T2 verifier: check the cart"
	const hour = 3600
	w := newStagesWorld(t, "r-1")
	putBuildTicket(t, w.d.store, "r-1", "T2", "verify", 0)
	w.sendSubagent(t, "e-r-1", spawned("toolu_1", description, 0), subagentStarted("a1", 1),
		subagentLaunched("toolu_1", "a1", 2))
	// A lost machine queues the Run again. With no loop, no dispatch of the
	// Dispatcher takes it before the test adds the next Execution.
	w.d.stop()
	w.d.loops.Wait()
	if lost, err := w.d.store.loseMachine("e-r-1", subagentAt(60)); !lost || err != nil {
		t.Fatalf("lose the machine: %v %v", lost, err)
	}
	startStagesExecution(t, w.d.store, "r-1", "e-next", subagentAt(90))

	only := func(when string) gotSubagent {
		t.Helper()
		got := w.subagentsOf(t, "r-1")
		if len(got) != 1 || got[0].Description != description || got[0].Ticket != "T2" || got[0].Role != "verifier" ||
			got[0].ExecutionID != "e-next" {
			t.Fatalf("%s, the subagents are %v, want one row of %q in the Execution e-next", when, got, description)
		}
		return got[0]
	}

	w.sendSubagent(t, "e-next", subagentStarted("a1", 100-hour))
	if s := only("after the resume"); !s.Working || s.EndedAt != nil {
		t.Errorf("after the resume, the subagent is %v, want one that works", s)
	}

	w.sendSubagent(t, "e-next", subagentStopped("a1", 110-hour))
	if s := only("after its stop"); s.Working || s.EndedAt == nil || !s.EndedAt.Equal(subagentAt(110-hour)) {
		t.Errorf("after its stop, the subagent is %v, want one that ended at %s", s, subagentAt(110-hour))
	}
}

func TestTheTicketAndTheRoleOfASubagentComeFromItsDescription(t *testing.T) {
	w := newStagesWorld(t, "r-1")
	putBuildTicket(t, w.d.store, "r-1", "T2", "verify", 0)
	cases := []struct{ description, ticket, role string }{
		{"T2 verifier: check the cart", "T2", "verifier"},
		{"branch designer: the cart", "branch", "designer"},
		{"Fix bug: the total is wrong", "", ""},
		{"T9 verifier: a ticket that the Run does not have", "", ""},
		{"T2: check the cart", "", ""},
		{"Find the price rules", "", ""},
		{"", "", ""},
	}
	var want []gotSubagent
	for i, c := range cases {
		e := spawned(fmt.Sprintf("toolu_%d", i), c.description, i)
		if c.description == "" {
			delete(e, "description")
		}
		w.sendSubagent(t, "e-r-1", e)
		row := wantSubagent("r-1", c.description, c.ticket, c.role, i, -1)
		row.Model = "opus"
		want = append(want, row)
	}

	w.wantSubagents(t, "with each form of description", "r-1", want...)
}

func TestTheModelOfASubagentIsTheAskedOneUntilTheRealOneComes(t *testing.T) {
	w := newStagesWorld(t, "r-1")
	model := func(when, want string) {
		t.Helper()
		got := w.subagentsOf(t, "r-1")
		if len(got) != 1 || got[0].Model != want {
			t.Errorf("%s, the subagents are %v, want one with the model %q", when, got, want)
		}
	}

	w.sendSubagent(t, "e-r-1", spawned("toolu_1", "Find it", 0))
	model("after the spawn", "opus")

	w.sendSubagent(t, "e-r-1", subagentLaunched("toolu_1", "a1", 1))
	model("after the launch", "claude-opus-5-5")

	stop := subagentStopped("a1", 2)
	stop["model"] = "claude-haiku-5-5"
	w.sendSubagent(t, "e-r-1", stop)
	model("after a stop with another model", "claude-haiku-5-5")

	stop = subagentStopped("a1", 3)
	delete(stop, "model")
	w.sendSubagent(t, "e-r-1", stop)
	model("after a stop with no model", "claude-haiku-5-5")
}

func TestATextOfASubagentThatIsTooLongIsCutToOneLineAndNotRefused(t *testing.T) {
	const maxText = 200
	w := newStagesWorld(t, "r-1")
	putBuildTicket(t, w.d.store, "r-1", "T2", "verify", 0)
	long := strings.Repeat("é", 3*maxText)
	e := spawned("toolu_1", "T2 verifier: line one\nline two "+long, 0)
	e["agent_type"], e["asked_model"] = "type "+long, "model "+long

	w.sendSubagent(t, "e-r-1", e)

	got := w.subagentsOf(t, "r-1")
	if len(got) != 1 {
		t.Fatalf("the subagents are %v, want one", got)
	}
	for _, text := range []struct{ name, got, start string }{
		{"description", got[0].Description, "T2 verifier: line one"},
		{"agent_type", got[0].AgentType, "type éé"},
		{"model", got[0].Model, "model éé"},
	} {
		if n := utf8.RuneCountInString(text.got); n > maxText || strings.ContainsAny(text.got, "\r\n") ||
			!strings.HasPrefix(text.got, text.start) || !utf8.ValidString(text.got) {
			t.Errorf("the %s has %d characters: %q; want one line of at most %d that starts with %q", text.name, n,
				text.got, maxText, text.start)
		}
	}
	if got[0].Ticket != "T2" || got[0].Role != "verifier" {
		t.Errorf("the ticket is %q and the role %q, want T2 and verifier", got[0].Ticket, got[0].Role)
	}
}

func TestASubagentsCallWithNoKnownKindOrNoIDIsRefusedAndRecordsNothing(t *testing.T) {
	w := newStagesWorld(t, "r-1")
	for name, body := range map[string]any{
		"no kind":            map[string]any{"tool_use_id": "toolu_1", "at": subagentAt(0)},
		"an unknown kind":    map[string]any{"kind": "pause", "tool_use_id": "toolu_1", "at": subagentAt(0)},
		"a start with no id": map[string]any{"kind": "start", "description": "T2 verifier: x", "at": subagentAt(0)},
		"a link with no id":  map[string]any{"kind": "link", "model": "opus", "at": subagentAt(0)},
		"a stop with no id":  map[string]any{"kind": "stop", "at": subagentAt(0)},
		"no JSON":            "start",
	} {
		if rec := w.post(t, "e-r-1", "subagents", body); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: %d %s, want 400", name, rec.Code, rec.Body)
		}
	}
	if got := w.subagentsOf(t, "r-1"); len(got) != 0 {
		t.Errorf("the refused calls recorded %v, want nothing", got)
	}
}

func TestTheListOfRunsGivesOnlyTheSubagentsThatWork(t *testing.T) {
	w := newStagesWorld(t, "r-works", "r-ended", "r-none")
	putBuildTicket(t, w.d.store, "r-works", "T2", "build", 0)
	w.sendSubagent(t, "e-r-works", spawned("toolu_1", "T2 verifier: ended", 0), subagentCompleted("toolu_1", "a1", 1),
		spawned("toolu_2", "T2 fixer: works", 2), subagentLaunched("toolu_2", "a2", 3))
	w.sendSubagent(t, "e-r-ended", spawned("toolu_1", "Find it", 0), subagentCompleted("toolu_1", "a1", 1))

	var list struct {
		Runs []struct {
			ID        string         `json:"id"`
			Subagents *[]gotSubagent `json:"subagents"`
		} `json:"runs"`
	}
	if err := json.Unmarshal(w.get(t, "/runs?limit=10"), &list); err != nil {
		t.Fatal(err)
	}

	if len(list.Runs) != 3 {
		t.Fatalf("the list has the Runs %+v, want 3", list.Runs)
	}
	for _, run := range list.Runs {
		if run.ID != "r-works" {
			if run.Subagents != nil {
				t.Errorf("%s has the subagents %v in the list, want no such key", run.ID, *run.Subagents)
			}
			continue
		}
		want := []gotSubagent{wantSubagent("r-works", "T2 fixer: works", "T2", "fixer", 2, -1)}
		if run.Subagents == nil || !reflect.DeepEqual(*run.Subagents, want) {
			t.Errorf("r-works has the subagents %v in the list, want %v", run.Subagents, want)
		}
	}
	if got := w.subagentsOf(t, "r-works"); len(got) != 2 {
		t.Errorf("the read of r-works has the subagents %v, want the two", got)
	}
	if strings.Contains(string(w.get(t, "/runs/r-none")), `"subagents"`) {
		t.Error("the read of a Run with no subagent has the key subagents")
	}
}

func TestARunKeepsAtMost1000SubagentsAndDropsTheOldestThatDoNotWorkFirst(t *testing.T) {
	w := newStagesWorld(t, "r-1", "r-2")
	w.sendSubagent(t, "e-r-2", spawned("toolu_1", "Of the other Run", 0), subagentCompleted("toolu_1", "a1", 1))
	w.sendSubagent(t, "e-r-1", spawned("toolu_works", "The oldest, which works", 0))

	for n := 1; n <= maxSubagentRecords+1; n++ {
		tool, agent := fmt.Sprintf("toolu_%d", n), fmt.Sprintf("a%d", n)
		w.sendSubagent(t, "e-r-1", spawned(tool, tool, n), subagentCompleted(tool, agent, n))
	}

	got := w.subagentsOf(t, "r-1")
	if len(got) > maxSubagentRecords || len(got) < 2 {
		t.Fatalf("the Run has %d subagents, want at most %d", len(got), maxSubagentRecords)
	}
	if first := got[0]; !first.Working || first.Description != "The oldest, which works" {
		t.Errorf("the first subagent is %v, want the oldest, which works", first)
	}
	if last, want := got[len(got)-1].Description, fmt.Sprintf("toolu_%d", maxSubagentRecords+1); last != want {
		t.Errorf("the last subagent is %s, want the newest, %s", last, want)
	}
	for _, s := range got {
		if s.Description == "toolu_1" {
			t.Errorf("the Run still has %v, the oldest that does not work", s)
		}
	}
	if other := w.subagentsOf(t, "r-2"); len(other) != 1 {
		t.Errorf("the other Run has the subagents %v, want its one", other)
	}
}

func TestAMemberSeesNoSubagentAndNoGateRowOfAnotherOrganization(t *testing.T) {
	const secret = "the secret of the other Organization"
	w := newStagesWorld(t, "r-ours", "r-theirs")
	head := w.push(t, "r-theirs")
	w.pr(t, "e-r-theirs", gatePRBody(head, gateFacts(head, 1, map[string]any{"id": "1.F1", "title": secret})))
	w.sendSubagent(t, "e-r-theirs", spawned("toolu_1", secret, 0))
	w.sendSubagent(t, "e-r-ours", spawned("toolu_1", "Ours", 0))
	before := string(w.get(t, "/runs/r-theirs"))
	if rows, subagents := w.gateRows(t, "r-theirs"), w.subagentsOf(t, "r-theirs"); len(rows) != 1 ||
		len(subagents) != 1 || strings.Count(before, secret) < 2 {
		t.Fatalf("before the Run is of the other Organization, a member reads %s, want its gate row and its subagent", before)
	}
	if _, err := w.d.store.db.Exec(`UPDATE runs SET organization_id = '8', organization_slug = 'other'
		WHERE id = 'r-theirs'`); err != nil {
		t.Fatal(err)
	}

	for _, path := range []string{"/runs/r-theirs", "/runs/r-theirs?detail=1"} {
		req := httptest.NewRequest(http.MethodGet, dispatcherapi.Path+path, nil)
		req.Header.Set("Authorization", "Bearer "+stagesReaderToken)
		rec := httptest.NewRecorder()
		w.d.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound || strings.Contains(rec.Body.String(), secret) {
			t.Errorf("GET %s: %d %s, want 404 with no text of the Run", path, rec.Code, rec.Body)
		}
	}
	for _, path := range []string{"/runs", "/runs?limit=10", "/runs?active=1&limit=10", "/runs/r-ours", "/runs/r-ours?detail=1"} {
		body := string(w.get(t, path))
		if strings.Contains(body, secret) || strings.Contains(body, "r-theirs") {
			t.Errorf("GET %s gives a text of the other Organization's Run: %s", path, body)
		}
		if !strings.Contains(body, "r-ours") {
			t.Errorf("GET %s has no r-ours: %s", path, body)
		}
	}
	if got := w.subagentsOf(t, "r-ours"); len(got) != 1 || got[0].Description != "Ours" {
		t.Errorf("our Run has the subagents %v, want its own", got)
	}
}

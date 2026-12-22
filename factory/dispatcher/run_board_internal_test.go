package dispatcher

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/solidtrace/cli/dispatcherapi"
)

// stagesReaderToken is a member's token of the stagesWorld's Organization.
const stagesReaderToken = "stk_ana"

// boardKeys are the keys that only the read of one Run gives for its stages.
var boardKeys = []string{"stage", "tickets", "not_applied", "would_refuse", "head_commit", "active"}

// get reads a path of the Dispatcher's API as a member.
func (w *stagesWorld) get(t *testing.T, path string) []byte {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, dispatcherapi.Path+path, nil)
	req.Header.Set("Authorization", "Bearer "+stagesReaderToken)
	rec := httptest.NewRecorder()
	w.d.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s: %d %s, want 200", path, rec.Code, rec.Body)
	}
	return rec.Body.Bytes()
}

func (w *stagesWorld) readRun(t *testing.T, runID string) (keys map[string]json.RawMessage, run boardRun) {
	t.Helper()
	body := w.get(t, "/runs/"+runID)
	if err := json.Unmarshal(body, &keys); err != nil {
		t.Fatalf("the Run %s is not a JSON object: %v: %s", runID, err, body)
	}
	if err := json.Unmarshal(body, &run); err != nil {
		t.Fatalf("the Run %s: %v: %s", runID, err, body)
	}
	return keys, run
}

// boardRun is the JSON of the stage fields of the read of one Run.
type boardRun struct {
	Stage       string         `json:"stage"`
	HeadCommit  string         `json:"head_commit"`
	Active      bool           `json:"active"`
	Tickets     []boardTicket  `json:"tickets"`
	NotApplied  []boardChange  `json:"not_applied"`
	WouldRefuse []boardRefusal `json:"would_refuse"`
}

type boardTicket struct {
	ID              string      `json:"id"`
	Title           string      `json:"title"`
	Stage           string      `json:"stage"`
	FailCount       int         `json:"fail_count"`
	ContractCommits []string    `json:"contract_commits"`
	TestCommands    []string    `json:"test_commands"`
	LastCheck       *boardCheck `json:"last_check"`
}

type boardCheck struct {
	Command    string `json:"command"`
	ExitStatus int    `json:"exit_status"`
	Passed     bool   `json:"passed"`
	HeadCommit string `json:"head_commit"`
	Clean      bool   `json:"clean"`
}

type boardChange struct {
	Ticket  string `json:"ticket"`
	Event   string `json:"event"`
	From    string `json:"from"`
	To      string `json:"to"`
	Applied bool   `json:"applied"`
	Reason  string `json:"reason"`
	Actor   struct {
		Kind string `json:"kind"`
		ID   string `json:"id"`
	} `json:"actor"`
}

type boardRefusal struct {
	ExecutionID   string              `json:"execution_id"`
	HeadCommit    string              `json:"head_commit"`
	OpenTickets   []map[string]string `json:"open_tickets"`
	NoCheckPassed bool                `json:"no_check_passed"`
	Refuses       bool                `json:"refuses"`
}

func checkOf(command, head string, passed, clean bool) map[string]any {
	body := checkCallBody(head, passed, clean)
	body["command"] = command
	return body
}

func TestTheRunReadGivesTheRunStageTheTicketsWithTheirLastCheckAtTheHeadCommitAndTheRows(t *testing.T) {
	const older = "0123456789abcdef0123456789abcdef01234567"
	w := newStagesWorld(t, "r-1")
	s := w.d.store
	w.stage(t, "e-r-1", "build")
	w.call(t, "e-r-1", "ticket", map[string]any{"ticket": "T1", "event": "add", "title": "Dispatcher",
		"test_commands": []string{"go test ./dispatcher/"}})
	w.call(t, "e-r-1", "ticket", map[string]any{"ticket": "T2", "event": "add", "title": "CLI",
		"test_commands": []string{"go test ./command/"}, "contract_commits": []string{"9abcdef"}})
	w.ticket(t, "e-r-1", "T1", "red")
	w.ticket(t, "e-r-1", "T1", "guard")
	w.ticket(t, "e-r-1", "T2", "guard")
	w.ticket(t, "e-r-1", "T9", "red")
	w.stage(t, "e-r-1", "criteria")
	head := w.push(t, "r-1")
	w.check(t, "e-r-1", checkOf("go test ./dispatcher/", older, true, true))
	w.check(t, "e-r-1", checkOf("go test ./command/", older, true, true))
	w.check(t, "e-r-1", checkOf("go test ./dispatcher/", head, true, true))
	w.check(t, "e-r-1", checkOf(" go test ./dispatcher/ ", head, false, true))
	w.check(t, "e-r-1", checkOf("make lint", head, true, true))
	w.pr(t, "e-r-1", prCallBody("Build it", head))

	keys, run := w.readRun(t, "r-1")
	for _, key := range boardKeys {
		if _, ok := keys[key]; !ok {
			t.Errorf("the read of a Run with tickets, checks and rows has no %q", key)
		}
	}
	if run.Stage != "pr" || run.HeadCommit != head || !run.Active {
		t.Errorf("stage %q, head_commit %q, active %v; want pr, %s, true", run.Stage, run.HeadCommit, run.Active, head)
	}

	if len(run.Tickets) != 2 {
		t.Fatalf("the tickets are %+v, want T1 and T2", run.Tickets)
	}
	t1, t2 := run.Tickets[0], run.Tickets[1]
	if t1.ID != "T1" || t1.Title != "Dispatcher" || t1.Stage != "verify" || t1.FailCount != 0 ||
		!reflect.DeepEqual(t1.TestCommands, []string{"go test ./dispatcher/"}) {
		t.Errorf("the first ticket is %+v, want T1 Dispatcher in verify with its test command", t1)
	}
	want := boardCheck{Command: " go test ./dispatcher/ ", ExitStatus: 1, Passed: false, HeadCommit: head, Clean: true}
	if t1.LastCheck == nil || *t1.LastCheck != want {
		t.Errorf("T1's last_check is %+v, want the newest check of its test command at the head commit, %+v",
			t1.LastCheck, want)
	}
	if t2.ID != "T2" || t2.Stage != "contract" || !reflect.DeepEqual(t2.ContractCommits, []string{"9abcdef"}) {
		t.Errorf("the second ticket is %+v, want T2 in contract with its contract commit", t2)
	}
	if t2.LastCheck != nil {
		t.Errorf("T2's last_check is %+v, want none: its test command ran only at another commit", t2.LastCheck)
	}

	var wantRows []boardChange
	for _, r := range gotStageRows(t, s, "r-1") {
		if r.applied {
			continue
		}
		c := boardChange{Ticket: r.ticket, Event: r.event, From: r.from, To: r.to, Reason: r.reason}
		c.Actor.Kind, c.Actor.ID = r.actorKind, r.actorID
		wantRows = append(wantRows, c)
	}
	if len(wantRows) != 3 {
		t.Fatalf("stage_changes has the not-applied rows %+v, want 3 (T2 guard, T9 red, criteria)", wantRows)
	}
	if !reflect.DeepEqual(run.NotApplied, wantRows) {
		t.Errorf("not_applied is\n%+v\nwant each not-applied row of the Run, oldest first\n%+v", run.NotApplied, wantRows)
	}

	wantRefusal := []boardRefusal{{ExecutionID: "e-r-1", HeadCommit: head, NoCheckPassed: false, Refuses: true,
		OpenTickets: []map[string]string{{"id": "T1", "stage": "verify"}, {"id": "T2", "stage": "contract"}}}}
	if !reflect.DeepEqual(run.WouldRefuse, wantRefusal) {
		t.Errorf("would_refuse is %+v, want %+v", run.WouldRefuse, wantRefusal)
	}
}

func TestTheRunReadOfARunWithNoStageRecordsHasNoNewKeyButActive(t *testing.T) {
	w := newStagesWorld(t, "r-quiet", "r-ended")
	s := w.d.store
	if _, err := s.db.Exec(`UPDATE executions SET state = ? WHERE run_id = 'r-ended'`,
		dispatcherapi.ExecutionEnded); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE runs SET state = ? WHERE id = 'r-ended'`, dispatcherapi.StateDone); err != nil {
		t.Fatal(err)
	}

	keys, run := w.readRun(t, "r-ended")
	for _, key := range boardKeys {
		if v, ok := keys[key]; ok {
			t.Errorf("the read of a done Run with no stage records has %q: %s", key, v)
		}
	}

	keys, run = w.readRun(t, "r-quiet")
	if !run.Active {
		t.Errorf("the read of a running Run with no stage records has active %s, want true", keys["active"])
	}
	for _, key := range boardKeys {
		if v, ok := keys[key]; ok && key != "active" {
			t.Errorf("the read of a running Run with no stage records has %q: %s", key, v)
		}
	}
}

func TestOnlyTheReadOfOneRunGivesTheStageFields(t *testing.T) {
	w := newStagesWorld(t, "r-1")
	w.stage(t, "e-r-1", "build")
	w.ticket(t, "e-r-1", "T1", "add")
	w.ticket(t, "e-r-1", "T1", "guard")
	head := w.push(t, "r-1")
	w.check(t, "e-r-1", checkOf("go test ./...", head, true, true))
	w.pr(t, "e-r-1", prCallBody("Build it", head))
	if keys, _ := w.readRun(t, "r-1"); keys["tickets"] == nil {
		t.Fatalf("the read of the Run has no tickets: %v", keys)
	}

	var list struct {
		Runs []map[string]json.RawMessage `json:"runs"`
	}
	if err := json.Unmarshal(w.get(t, "/runs"), &list); err != nil || len(list.Runs) != 1 {
		t.Fatalf("the list of Runs is %+v (%v), want r-1", list, err)
	}
	for _, key := range boardKeys {
		if v, ok := list.Runs[0][key]; ok {
			t.Errorf("the list of Runs gives %q: %s", key, v)
		}
	}
}

func TestTheRunReadGivesTheLast200NotAppliedRowsAndTheLast20WouldRefuseRowsOldestFirst(t *testing.T) {
	w := newStagesWorld(t, "r-1")
	for i := range 205 {
		w.ticket(t, "e-r-1", fmt.Sprintf("N%d", i), "red")
	}
	w.push(t, "r-1")
	heads := make([]string, 22)
	for i := range heads {
		heads[i] = fmt.Sprintf("%040x", i+1)
		w.pr(t, "e-r-1", prCallBody("Build it", heads[i]))
	}

	_, run := w.readRun(t, "r-1")
	if n := len(run.NotApplied); n != 200 {
		t.Fatalf("not_applied has %d rows, want the last 200", n)
	}
	if first, last := run.NotApplied[0].Ticket, run.NotApplied[199].Ticket; first != "N5" || last != "N204" {
		t.Errorf("not_applied runs from %s to %s, want N5 to N204", first, last)
	}
	if n := len(run.WouldRefuse); n != 20 {
		t.Fatalf("would_refuse has %d rows, want the last 20", n)
	}
	var got []string
	for _, r := range run.WouldRefuse {
		got = append(got, r.HeadCommit)
	}
	if !reflect.DeepEqual(got, heads[2:]) {
		t.Errorf("would_refuse has the heads\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(heads[2:], "\n"))
	}
	if run.HeadCommit != heads[21] {
		t.Errorf("head_commit is %q, want the head of the newest would-refuse row %s", run.HeadCommit, heads[21])
	}
}

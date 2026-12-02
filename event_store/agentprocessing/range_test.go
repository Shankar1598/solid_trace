package agentprocessing

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/solidtrace/event_store/models"
	"github.com/solidtrace/event_store/storage"
)

// An upload can end between any two lines: the Logs of a transcript are the
// same wherever the ranges of the parse end.

func toolCall(id, name string) string {
	return fmt.Sprintf(`{"type":"assistant","uuid":"a-%s","timestamp":"2026-11-20T10:00:05Z","message":{"id":"m-%s","role":"assistant","model":"claude-opus-5-5","content":[{"type":"tool_use","id":%q,"name":%q,"input":{}}]}}`, id, id, id, name)
}

func toolResult(id string) string {
	return fmt.Sprintf(`{"type":"user","uuid":"r-%s","timestamp":"2026-11-20T10:02:01Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":%q,"content":"ok"}]}}`, id, id)
}

// midTurn is a message that Claude Code delivered in the middle of a turn:
// its remove line, and then its attachment with the time that the person
// wrote it.
var midTurn = []string{
	`{"type":"queue-operation","operation":"remove","reason":"absorbed_mid_turn","commandUuid":"q1","timestamp":"2026-11-20T10:02:00Z"}`,
	`{"type":"attachment","uuid":"q","timestamp":"2026-11-20T10:00:07Z","attachment":{"type":"queued_command","prompt":"Also the docs","source_uuid":"q1"}}`,
}

// logsOf parses the lines with a range that ends after each of cuts lines.
// The state goes through its stored form between the ranges, as in Pebble,
// and each range is parsed two times, as after a crash.
func logsOf(t *testing.T, lines []string, cuts ...int) []models.Log {
	t.Helper()
	var logs []models.Log
	var encoded []byte
	offset, start := uint64(0), 0
	for _, end := range append(cuts, len(lines)) {
		unit := unitOf("session.jsonl", offset, lines[start:end]...)
		offset, start = offset+uint64(len(unit.Bytes)), end
		state, err := decodeParseState(encoded)
		if err != nil {
			t.Fatal(err)
		}
		first, _, _, next := parseUnits([]storage.AgentFileUnit{unit}, 30, state)
		again, _, _, nextAgain := parseUnits([]storage.AgentFileUnit{unit}, 30, state)
		if !reflect.DeepEqual(first, again) || !reflect.DeepEqual(next, nextAgain) {
			t.Errorf("Expected a range parsed again to give the same Logs and state, got %+v and %+v", first, again)
		}
		if encoded, err = next.encode(); err != nil {
			t.Fatal(err)
		}
		logs = append(logs, first[0]...)
	}
	return logs
}

func TestTheLogsAreTheSameWhereverARangeEnds(t *testing.T) {
	lines := append([]string{person("Fix the cart"), toolCall("A", "Read"), toolCall("B", "Bash"), toolResult("A")}, midTurn...)
	lines = append(lines, toolResult("B"))
	whole := logsOf(t, lines)
	var names []string
	for _, log := range whole {
		if log.Attributes.String["agent.role"] == "tool" {
			names = append(names, log.Attributes.String["agent.tool_name"])
		}
	}
	if !reflect.DeepEqual(names, []string{"Read", "Bash"}) {
		t.Fatalf("Expected the tools Read and Bash of the results, got %q", names)
	}
	if at := whole[5].Time.UTC().Format("15:04:05"); at != "10:02:00" {
		t.Fatalf("Expected the message at its delivery, 10:02:00, got %s", at)
	}
	for cut := 1; cut < len(lines); cut++ {
		if got := logsOf(t, lines, cut); !reflect.DeepEqual(got, whole) {
			t.Errorf("A range that ends after line %d: expected the Logs of one range, %+v, got %+v", cut, whole, got)
		}
	}
	if got := logsOf(t, lines, 1, 2, 3, 4, 5, 6); !reflect.DeepEqual(got, whole) {
		t.Errorf("A range for each line: expected the Logs of one range, %+v, got %+v", whole, got)
	}
}

func TestTheStateOfAFinishedTurnIsEmpty(t *testing.T) {
	lines := append([]string{toolCall("A", "Read"), toolResult("A")}, midTurn...)
	_, _, _, state := parseUnits([]storage.AgentFileUnit{unitOf("session.jsonl", 0, lines...)}, 30, parseState{})
	if encoded, err := state.encode(); err != nil || encoded != nil {
		t.Errorf("Expected no state, got %s, %v", encoded, err)
	}
}

func TestTheStateKeepsTheLatestOpenCallsOfAFile(t *testing.T) {
	var lines []string
	for i := range maxOpenCalls + 1 {
		lines = append(lines, toolCall(fmt.Sprint("c", i), "Bash"))
	}
	lines = append(lines, toolResult("c0"), toolResult("c1"))
	logs := logsOf(t, lines, maxOpenCalls+1)
	for i, want := range []string{"", "Bash"} {
		if got := logs[maxOpenCalls+1+i].Attributes.String["agent.tool_name"]; got != want {
			t.Errorf("The result of call %d: expected the tool %q, got %q", i, want, got)
		}
	}
}

func TestTheStateKeepsTheLatestDeliveriesOfAnAgentSession(t *testing.T) {
	removed := func(uuid, at string) string {
		return fmt.Sprintf(`{"type":"queue-operation","operation":"remove","reason":"absorbed_mid_turn","commandUuid":%q,"timestamp":%q}`, uuid, at)
	}
	lines := []string{removed(strings.Repeat("x", maxKeptText+1), "2026-11-20T11:00:00Z"), removed("long", strings.Repeat("2", maxKeptText+1))}
	for i := range maxDeliveries + 1 {
		lines = append(lines, removed(fmt.Sprint("d", i), fmt.Sprintf("2026-11-20T10:%02d:%02dZ", i/60, i%60)))
	}
	_, _, _, state := parseUnits([]storage.AgentFileUnit{unitOf("session.jsonl", 0, lines...)}, 30, parseState{})
	if len(state.Deliveries) != maxDeliveries {
		t.Errorf("Expected %d deliveries, got %d", maxDeliveries, len(state.Deliveries))
	}
	for message := range state.Deliveries {
		if strings.HasSuffix(message, "/d0") || strings.HasSuffix(message, "/long") || len(message) > maxKeptText {
			t.Errorf("Expected no delivery %.40q", message)
		}
	}
}

func TestTheStateKeepsNoLongToolNameOrCallID(t *testing.T) {
	long := strings.Repeat("x", maxKeptText+1)
	_, _, _, state := parseUnits([]storage.AgentFileUnit{unitOf("session.jsonl", 0,
		toolCall("ok", "Bash"), toolCall("a", long), toolCall(long, "Bash"))}, 30, parseState{})
	for _, calls := range state.Calls {
		if len(calls.Calls) != 1 || calls.Calls[0].ID != "ok" {
			t.Errorf("Expected only the call ok, got %d calls", len(calls.Calls))
		}
	}
	if len(state.Calls) != 1 {
		t.Errorf("Expected the calls of one file, got %d", len(state.Calls))
	}
}

func TestAStateStoredBeforeTheOpenCallsIsRead(t *testing.T) {
	state, err := decodeParseState([]byte(`{"replies":{"f":{"message_id":"m","input":1,"output":2,"cache_read":0,"cache_write":0,"cost":0,"has_cost":false,"stored_at":"2026-11-20T10:00:00Z"}}}`))
	if err != nil || state.Replies["f"].Output != 2 {
		t.Fatalf("Expected the reply, got %+v, %v", state, err)
	}
	_, _, _, state = parseUnits([]storage.AgentFileUnit{unitOf("session.jsonl", 0, toolCall("A", "Read"))}, 30, state)
	encoded, err := state.encode()
	if err != nil || !strings.Contains(string(encoded), `"replies":{"f":`) {
		t.Errorf("Expected the reply to stay, got %s, %v", encoded, err)
	}
}

// A queued prompt with an image is an array of blocks.
func TestAQueuedMessageWithAnImageHasItsText(t *testing.T) {
	queued := `{"type":"attachment","uuid":"q","timestamp":"2026-11-20T10:01:00Z","attachment":{"type":"queued_command","prompt":[` +
		textBlock("Stop, do the checkout instead") + `,{"type":"image","source":{"type":"base64","media_type":"image/png","data":"AAAA"}}],"source_uuid":"q1"}}`
	unit := unitOf("session.jsonl", 0, person("Fix the cart"), queued)
	if got, want := stepOf(t, unit).PersonMessage, "Stop, do the checkout instead [image]"; got != want {
		t.Errorf("Expected the person message %q, got %q", want, got)
	}
	logs, _, _, _ := parseUnits([]storage.AgentFileUnit{unit}, 30, parseState{})
	if got, want := logs[0][1].Message, "Stop, do the checkout instead\n[image]"; got != want {
		t.Errorf("Expected the Log's message %q, got %q", want, got)
	}
}

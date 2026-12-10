package agentprocessing

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"
)

func TestTheParseStateKeepsItsStoredJSONNames(t *testing.T) {
	at := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	state := parseState{
		Replies: map[string]openReply{"s/1/a.jsonl": {MessageID: "msg_1", Input: 1, Output: 2, CacheRead: 3,
			CacheWrite: 4, Cost: 0.5, HasCost: true, StoredAt: at}},
		Calls:      map[string]openCalls{"s/1/a.jsonl": {Calls: []openCall{{ID: "toolu_1", Name: "Bash"}}, StoredAt: at}},
		Deliveries: map[string]delivery{"s/u1": {At: json.RawMessage(`"2026-03-04T05:06:07Z"`), StoredAt: at}},
	}
	const want = `{"replies":{"s/1/a.jsonl":{"message_id":"msg_1","input":1,"output":2,"cache_read":3,"cache_write":4,` +
		`"cost":0.5,"has_cost":true,"stored_at":"2026-03-04T05:06:07Z"}},` +
		`"calls":{"s/1/a.jsonl":{"calls":[{"id":"toolu_1","name":"Bash"}],"stored_at":"2026-03-04T05:06:07Z"}},` +
		`"deliveries":{"s/u1":{"at":"2026-03-04T05:06:07Z","stored_at":"2026-03-04T05:06:07Z"}}}`

	got, err := state.encode()
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Fatalf("the stored parse state changed: Pebble keeps the state that an older EventStore wrote, so keep "+
			"the JSON names.\ngot  %s\nwant %s", got, want)
	}
	decoded, err := decodeParseState([]byte(want))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(decoded, state) {
		t.Fatalf("the stored parse state decodes to\n%#v\nwant\n%#v", decoded, state)
	}
}

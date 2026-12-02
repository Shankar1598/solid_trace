package agentprocessing

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
)

// parseState is what the parse keeps of a Project from one range to the
// next: for each .jsonl file, by Agent session, version and path, its last
// reply and the tokens that its Logs have had, and its tool calls with no
// result yet; and by Agent session and uuid, each message delivered in the
// middle of a turn whose attachment is not parsed yet. Pebble keeps it with
// the parse cursor, so a range parsed again after a crash reads the same
// state and makes the same Logs. The JSON names are the stored format.
type parseState struct {
	Replies    map[string]openReply `json:"replies,omitempty"`
	Calls      map[string]openCalls `json:"calls,omitempty"`
	Deliveries map[string]delivery  `json:"deliveries,omitempty"`
}

type openReply struct {
	MessageID  string    `json:"message_id"`
	Input      int64     `json:"input"`
	Output     int64     `json:"output"`
	CacheRead  int64     `json:"cache_read"`
	CacheWrite int64     `json:"cache_write"`
	Cost       float64   `json:"cost"`
	HasCost    bool      `json:"has_cost"`
	StoredAt   time.Time `json:"stored_at"`
}

// openCalls are the tool calls of a file with no result yet, the oldest
// first.
type openCalls struct {
	Calls    []openCall `json:"calls"`
	StoredAt time.Time  `json:"stored_at"`
}

type openCall struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// maxOpenCalls is the most open calls of a file that the state keeps: a
// call that a crash stopped never has a result. The calls of one reply that
// run at the same time are some tens at most.
const maxOpenCalls = 100

// maxDeliveries is the most deliveries with no attachment that the state
// keeps for an Agent session: one that a crash stopped never has one.
// maxKeptText is the most bytes of a call's id or tool name, or of a
// delivery's uuid or time, that the state keeps. Both bound what an upload
// adds to the calls and the deliveries of the state, which each range
// decodes.
const (
	maxDeliveries = 100
	maxKeptText   = 256
)

// add notes a call, in place of the oldest one when there are maxOpenCalls.
func (c *openCalls) add(id, name string) {
	if len(c.Calls) == maxOpenCalls {
		c.Calls = slices.Delete(c.Calls, 0, 1)
	}
	c.Calls = append(c.Calls, openCall{ID: id, Name: name})
}

// take is the name of the call that a result is of, "" when it is not
// noted. The call has its result then, so it goes.
func (c *openCalls) take(id string) string {
	i := slices.IndexFunc(c.Calls, func(call openCall) bool { return call.ID == id })
	if i < 0 {
		return ""
	}
	name := c.Calls[i].Name
	c.Calls = slices.Delete(c.Calls, i, i+1)
	return name
}

// delivery is the time of the remove line of a message delivered in the
// middle of a turn, as a JSON string.
type delivery struct {
	At       json.RawMessage `json:"at"`
	StoredAt time.Time       `json:"stored_at"`
}

// keptFor is how long the state keeps what it has of a file, or a delivery,
// after the server stored its unit. The lines that belong together come
// seconds apart, and a tool's result when the tool ends.
const keptFor = 24 * time.Hour

func decodeParseState(encoded []byte) (parseState, error) {
	var s parseState
	if len(encoded) == 0 {
		return s, nil
	}
	if err := json.Unmarshal(encoded, &s); err != nil {
		return s, fmt.Errorf("decode the parse state: %w", err)
	}
	return s, nil
}

// encode is the stored state, nil when it is empty.
func (s parseState) encode() ([]byte, error) {
	if len(s.Replies) == 0 && len(s.Calls) == 0 && len(s.Deliveries) == 0 {
		return nil, nil
	}
	encoded, err := json.Marshal(s)
	if err != nil {
		return nil, fmt.Errorf("encode the parse state: %w", err)
	}
	return encoded, nil
}

func (s parseState) clone() parseState {
	calls := maps.Clone(s.Calls)
	for file, c := range calls {
		c.Calls = slices.Clone(c.Calls)
		calls[file] = c
	}
	return parseState{Replies: maps.Clone(s.Replies), Calls: calls, Deliveries: maps.Clone(s.Deliveries)}
}

// setCalls keeps the open calls of a file after a unit of it.
func (s *parseState) setCalls(file string, calls openCalls, storedAt time.Time) {
	calls.Calls = slices.DeleteFunc(calls.Calls, func(c openCall) bool { return len(c.ID) > maxKeptText || len(c.Name) > maxKeptText })
	if len(calls.Calls) == 0 {
		delete(s.Calls, file)
		return
	}
	if s.Calls == nil {
		s.Calls = map[string]openCalls{}
	}
	calls.StoredAt = storedAt.UTC()
	s.Calls[file] = calls
}

// addDelivery keeps the delivery of a message until its attachment.
// message is the Agent session and the message's uuid.
func (s *parseState) addDelivery(message string, at json.RawMessage, storedAt time.Time) {
	if len(message) > maxKeptText || len(at) > maxKeptText {
		return
	}
	if s.Deliveries == nil {
		s.Deliveries = map[string]delivery{}
	}
	s.Deliveries[message] = delivery{At: at, StoredAt: storedAt.UTC()}
}

// addReply adds to the Log of the last line in the range of a reply the
// tokens and the cost that the reply's Logs did not have yet, and keeps
// the reply as the file's last reply. A reply that has had all its tokens
// gets none on this line.
func (s *parseState) addReply(object map[string]json.RawMessage, file string, f lineFacts, storedAt time.Time) {
	t := f.usage.tokens()
	cost, hasCost := estimatedCost(f.model, t)
	reply := openReply{
		MessageID: f.messageID, Input: t.input, Output: t.output, CacheRead: t.cacheRead,
		CacheWrite: t.cacheWrite5m + t.cacheWrite1h, Cost: cost, HasCost: hasCost, StoredAt: storedAt.UTC(),
	}
	if s.Replies == nil {
		s.Replies = map[string]openReply{}
	}
	before, seen := s.Replies[file]
	s.Replies[file] = reply
	if !seen || before.MessageID != f.messageID {
		addTokens(object, t, cost, hasCost)
		return
	}
	more := tokens{
		input: reply.Input - before.Input, output: reply.Output - before.Output,
		cacheRead: reply.CacheRead - before.CacheRead, cacheWrite5m: reply.CacheWrite - before.CacheWrite,
	}
	moreCost := reply.Cost - before.Cost
	if more == (tokens{}) && moreCost == 0 {
		return
	}
	addTokens(object, more, moreCost, hasCost)
}

// dropOld drops what the server stored more than keptFor before the newest
// in the state, and the oldest deliveries of an Agent session that has more
// than maxDeliveries.
func (s *parseState) dropOld() {
	var newest time.Time
	see := func(storedAt time.Time) {
		if storedAt.After(newest) {
			newest = storedAt
		}
	}
	for _, r := range s.Replies {
		see(r.StoredAt)
	}
	for _, c := range s.Calls {
		see(c.StoredAt)
	}
	for _, d := range s.Deliveries {
		see(d.StoredAt)
	}
	old := func(storedAt time.Time) bool { return newest.Sub(storedAt) > keptFor }
	maps.DeleteFunc(s.Replies, func(_ string, r openReply) bool { return old(r.StoredAt) })
	maps.DeleteFunc(s.Calls, func(_ string, c openCalls) bool { return old(c.StoredAt) })
	maps.DeleteFunc(s.Deliveries, func(_ string, d delivery) bool { return old(d.StoredAt) })

	ofSession := map[string][]string{}
	for message := range s.Deliveries {
		session, _, _ := strings.Cut(message, "/")
		ofSession[session] = append(ofSession[session], message)
	}
	for _, messages := range ofSession {
		if len(messages) <= maxDeliveries {
			continue
		}
		slices.SortFunc(messages, func(a, b string) int {
			da, db := s.Deliveries[a], s.Deliveries[b]
			return cmp.Or(da.StoredAt.Compare(db.StoredAt), strings.Compare(string(da.At), string(db.At)), strings.Compare(a, b))
		})
		for _, message := range messages[:len(messages)-maxDeliveries] {
			delete(s.Deliveries, message)
		}
	}
}

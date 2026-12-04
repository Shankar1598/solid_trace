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

type openCalls struct {
	Calls    []openCall `json:"calls"`
	StoredAt time.Time  `json:"stored_at"`
}

type openCall struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

const maxOpenCalls = 100

const (
	maxDeliveries = 100
	maxKeptText   = 256
)

func (c *openCalls) add(id, name string) {
	if len(c.Calls) == maxOpenCalls {
		c.Calls = slices.Delete(c.Calls, 0, 1)
	}
	c.Calls = append(c.Calls, openCall{ID: id, Name: name})
}

func (c *openCalls) take(id string) string {
	i := slices.IndexFunc(c.Calls, func(call openCall) bool { return call.ID == id })
	if i < 0 {
		return ""
	}
	name := c.Calls[i].Name
	c.Calls = slices.Delete(c.Calls, i, i+1)
	return name
}

type delivery struct {
	At       json.RawMessage `json:"at"`
	StoredAt time.Time       `json:"stored_at"`
}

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

func (s *parseState) addDelivery(message string, at json.RawMessage, storedAt time.Time) {
	if len(message) > maxKeptText || len(at) > maxKeptText {
		return
	}
	if s.Deliveries == nil {
		s.Deliveries = map[string]delivery{}
	}
	s.Deliveries[message] = delivery{At: at, StoredAt: storedAt.UTC()}
}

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

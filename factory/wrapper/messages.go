package wrapper

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
)

const giveBackWait = 30 * time.Second

const compareTries = 3

const eventTries = 3

type message struct {
	id, text    string
	writtenAt   *time.Time
	deliveredAt *time.Time
}

type inbox struct {
	mu         sync.Mutex
	seen       int64
	byID       map[string]*message
	all        []*message
	open       bool
	queue      []*message
	held       bool
	interrupts map[int64]bool
	events     chan dispatcherapi.MessageEvent
}

func newInbox() *inbox {
	return &inbox{byID: map[string]*message{}, interrupts: map[int64]bool{},
		events: make(chan dispatcherapi.MessageEvent, 256)}
}

func (e *execution) takeMessage(m dispatcherapi.Message, seq int64) {
	in := e.inbox
	in.mu.Lock()
	in.seen = max(in.seen, seq)
	if _, ok := in.byID[m.ID]; ok || m.ID == "" {
		in.mu.Unlock()
		return
	}
	msg := &message{id: m.ID, text: m.Text}
	in.byID[m.ID] = msg
	in.all = append(in.all, msg)
	if !in.open || in.held {
		in.queue = append(in.queue, msg)
		in.mu.Unlock()
		return
	}
	in.mu.Unlock()
	e.writeMessage(msg)
}

func (e *execution) openInbox() {
	in := e.inbox
	e.writing.Lock()
	in.mu.Lock()
	in.open = true
	var queue []*message
	if !in.held {
		queue, in.queue = in.queue, nil
	}
	in.mu.Unlock()
	for _, msg := range queue {
		e.writeLocked(msg)
	}
	e.writing.Unlock()
}

func (e *execution) writeMessage(msg *message) {
	e.writing.Lock()
	defer e.writing.Unlock()
	e.writeLocked(msg)
}

func (e *execution) writeLocked(msg *message) {
	e.mu.Lock()
	started, ending := e.stdin != nil, e.ending
	e.mu.Unlock()
	if ending || !started || e.mayWrite(e.isMarked) != nil {
		return
	}
	line, _ := json.Marshal(map[string]any{"type": "user", "uuid": msg.id, "session_id": "",
		"parent_tool_use_id": nil, "message": map[string]any{"role": "user", "content": msg.text}})
	// Written before the write: the harness can echo the message before
	// Write returns.
	now := time.Now().UTC()
	e.inbox.mu.Lock()
	msg.writtenAt = &now
	e.inbox.mu.Unlock()
	e.sendEvent(dispatcherapi.MessageEvent{ID: msg.id, Event: dispatcherapi.MessageWritten, At: now})
	if err := e.writeStdinLocked(line, e.isMarked); err != nil {
		fmt.Fprintln(e.log, "wrapper: write a message:", err)
		e.inbox.mu.Lock()
		if msg.deliveredAt == nil {
			msg.writtenAt = nil
		}
		e.inbox.mu.Unlock()
	}
}

func (e *execution) echo(id string) bool {
	in := e.inbox
	in.mu.Lock()
	msg, ok := in.byID[id]
	if !ok || msg.deliveredAt != nil {
		in.mu.Unlock()
		return false
	}
	now := time.Now().UTC()
	msg.deliveredAt = &now
	in.mu.Unlock()
	e.countDelivered()
	e.sendEvent(dispatcherapi.MessageEvent{ID: id, Event: dispatcherapi.MessageDelivered, At: now})
	return true
}

func (e *execution) countDelivered() {
	n := int(e.delivered.Add(1))
	e.setRunState(func(s *runState) { s.Delivered = max(s.Delivered, n) })
}

func (e *execution) undelivered() (n int, seen int64) {
	in := e.inbox
	in.mu.Lock()
	defer in.mu.Unlock()
	for _, msg := range in.all {
		if msg.deliveredAt == nil {
			n++
		}
	}
	return n, in.seen
}

func (e *execution) messageStates() []dispatcherapi.MessageState {
	in := e.inbox
	in.mu.Lock()
	defer in.mu.Unlock()
	var states []dispatcherapi.MessageState
	for _, msg := range in.all {
		if msg.writtenAt != nil || msg.deliveredAt != nil {
			states = append(states, dispatcherapi.MessageState{ID: msg.id, WrittenAt: msg.writtenAt,
				DeliveredAt: msg.deliveredAt})
		}
	}
	return states
}

func (e *execution) sendEvent(ev dispatcherapi.MessageEvent) {
	select {
	case e.inbox.events <- ev:
	default:
	}
}

func (e *execution) sendEvents(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case ev := <-e.inbox.events:
			for try := 0; try < eventTries; try++ {
				a, err := e.client.call(ctx, "message", ev)
				if ctx.Err() != nil {
					return
				}
				if err == nil && a.status/100 != 5 {
					if err := a.err("message"); err != nil {
						fmt.Fprintln(e.log, "wrapper:", err)
					}
					break
				}
				select {
				case <-ctx.Done():
					return
				case <-time.After(pollRetry):
				}
			}
		}
	}
}

type compared struct {
	answer dispatcherapi.CompareEndAnswer
	err    error
}

func (e *execution) compareEnd(ctx context.Context, seen int64, done chan<- compared) {
	var last error
	for try := 0; try < compareTries; try++ {
		if try > 0 {
			select {
			case <-ctx.Done():
				done <- compared{err: ctx.Err()}
				return
			case <-time.After(pollRetry):
			}
		}
		a, err := e.client.call(ctx, "compare-end", dispatcherapi.CompareEnd{After: seen})
		if err == nil {
			err = a.err("compare-end")
		}
		var answer dispatcherapi.CompareEndAnswer
		if err == nil {
			err = json.Unmarshal(a.body, &answer)
		}
		if err == nil {
			done <- compared{answer: answer}
			return
		}
		last = err
		if a.status/100 == 4 {
			break
		}
	}
	done <- compared{err: last}
}

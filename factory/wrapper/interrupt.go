package wrapper

import (
	"fmt"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
)

const interruptWait = 10 * time.Second

func (e *execution) takeInterrupt(c dispatcherapi.Command) {
	e.mu.Lock()
	started := e.stdin != nil
	e.mu.Unlock()
	in := e.inbox
	in.mu.Lock()
	in.seen = max(in.seen, c.Seq)
	if in.interrupts[c.Seq] {
		in.mu.Unlock()
		return
	}
	in.interrupts[c.Seq] = true
	if !started {
		in.mu.Unlock()
		if c.Message != nil {
			e.takeMessage(*c.Message, c.Seq)
		} else {
			e.beginEnd(dispatcherapi.EndInterrupted, "", true)
		}
		return
	}
	in.held = true
	if m := c.Message; m != nil && m.ID != "" && in.byID[m.ID] == nil {
		msg := &message{id: m.ID, text: m.Text}
		in.byID[m.ID] = msg
		in.all = append(in.all, msg)
		in.queue = append(in.queue, msg)
	}
	in.mu.Unlock()
	select {
	case e.interrupts <- struct{}{}:
	default:
	}
}

func (e *execution) writeInterrupt() {
	e.mu.Lock()
	started, ending := e.stdin != nil, e.ending
	e.mu.Unlock()
	if ending || !started {
		return
	}
	if err := e.writeStdin(interruptRequest(), e.isMarked); err != nil {
		fmt.Fprintln(e.log, "wrapper: write the interrupt:", err)
	}
}

func (in *inbox) holds() bool {
	in.mu.Lock()
	defer in.mu.Unlock()
	return in.held
}

func (e *execution) releaseHeld() int {
	in := e.inbox
	e.writing.Lock()
	defer e.writing.Unlock()
	in.mu.Lock()
	in.held = false
	var queue []*message
	if in.open {
		queue, in.queue = in.queue, nil
	}
	in.mu.Unlock()
	for _, msg := range queue {
		e.writeLocked(msg)
	}
	return len(queue)
}

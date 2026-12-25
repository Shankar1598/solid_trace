package wrapper

import (
	"net/http"
	"testing"
	"time"
)

func TestTheSubagentQueueWaitsLongerBeforeEachNewTry(t *testing.T) {
	// The clock of a timer and the clock of this test can differ a little.
	const slack = 100 * time.Millisecond
	var tries []time.Time
	a := &subagentAttempts{answer: func(try int) int {
		tries = append(tries, time.Now())
		if try <= 2 {
			return http.StatusInternalServerError
		}
		return http.StatusOK
	}}
	e, _ := executionWithScript(t, &fakeBoundary{emptyAfter: 1}, a.dispatch)

	sendSubagentEvents(t, onSocket(t, e), "t1")
	a.wait(t, "t1", "t1", "t1")

	a.mu.Lock()
	defer a.mu.Unlock()
	for i, want := range []time.Duration{time.Second, 2 * time.Second} {
		if waited := tries[i+1].Sub(tries[i]); waited < want-slack {
			t.Errorf("try %d came %s after the one before, want at least %s", i+2, waited, want)
		}
	}
}

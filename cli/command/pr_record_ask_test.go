package command_test

import (
	"reflect"
	"testing"
)

func TestPRWithARecordKeepsAnAskDecidedAfterALaterEventThatIsNotATriage(t *testing.T) {
	const (
		verified = `{"type": "verify", "verdict": "CONFIRMED", "pushed_back": true, "source": "block", "evidence": ["u1"]}`
		person   = `{"type": "person", "what": "the person asked about it", "source": "session", "evidence": ["u1"]}`
	)
	dir := recordDirWith(t, gateRecord("", gateRun(1, "null"),
		gateFinding("1.F1", `"An ask, then a verify"`, "open", gateTriage("ask"), verified),
		gateFinding("1.F2", `"An ask, then a person"`, "open", gateTriage("ask"), person),
		gateFinding("1.F3", `"A fix, then a verify"`, "open", gateTriage("fix"), verified)))

	sent, _ := prOnSocket(t, "--record", dir)

	if want := []sentFinding{{"1.F3", "A fix, then a verify"}}; sent.Review == nil ||
		!reflect.DeepEqual(sent.Review.Undecided, want) {
		t.Errorf("the pr call has the review facts %+v, want the undecided findings %+v", sent.Review, want)
	}
}

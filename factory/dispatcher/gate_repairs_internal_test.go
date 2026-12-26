package dispatcher

import (
	"regexp"
	"strings"
	"testing"
)

// repairOf gives the repair of one item of a refusal.
func repairOf(t *testing.T, refusal, item string) string {
	t.Helper()
	for _, line := range strings.Split(refusal, "\n") {
		if strings.HasPrefix(line, "- "+item+": ") {
			if _, repair, ok := strings.Cut(line, ". Repair: "); ok {
				return repair
			}
		}
	}
	t.Fatalf("the refusal has no repair of %s:\n%s", item, refusal)
	return ""
}

// gateWorldAtPush is a Run of an enforcing Project with a clean check at its
// pushed commit.
func gateWorldAtPush(t *testing.T) (*stagesWorld, string) {
	t.Helper()
	w := newStagesWorld(t, "r-1")
	w.setPRGate(t, "enforce")
	head := w.push(t, "r-1")
	w.check(t, "e-r-1", checkCallBody(head, true, true))
	return w, head
}

// F37: a ticket record that was lost in an outage leaves the ticket behind.
// The repair names the events that are legal from its stage, in their order.
func TestTheRepairOfAnOpenTicketNamesTheEventsFromItsStageToDone(t *testing.T) {
	w, head := gateWorldAtPush(t)
	putBuildTicket(t, w.d.store, "r-1", "T2", "build", 0)
	putBuildTicket(t, w.d.store, "r-1", "T3", "clean_up", 0)

	repair := repairOf(t, w.refusedPR(t, "r-1", gatePRBody(head, gateFacts(head, 1))), "open_tickets")

	after := func(id string, events ...string) string {
		t.Helper()
		_, of, ok := strings.Cut(repair, id)
		if !ok {
			t.Fatalf("the repair does not name %s: %q", id, repair)
		}
		rest := of
		for _, event := range events {
			at := regexp.MustCompile(`\b` + event + `\b`).FindStringIndex(rest)
			if at == nil {
				t.Fatalf("the repair of %s does not name %v in this order: %q", id, events, repair)
			}
			rest = rest[at[1]:]
		}
		return of
	}
	after("T2", "guard", "verified", "cleaned", "done")
	if of := after("T3", "cleaned", "done"); strings.Contains(of, "verified") {
		t.Errorf("the repair of T3, in clean_up, names verified, which is not legal there: %q", repair)
	}
	if !strings.Contains(repair, "drop") {
		t.Errorf("the repair does not name drop: %q", repair)
	}
}

// F40: review block refuses an id that is not of the form F<n>, so only the
// record writer can take the decision.
func TestTheRepairOfAnUndecidedFindingFromOutsideTheReviewsNamesTheRecordWriter(t *testing.T) {
	w, head := gateWorldAtPush(t)

	repair := repairOf(t, w.refusedPR(t, "r-1", gatePRBody(head, gateFacts(head, 1,
		map[string]any{"id": "P1", "title": "The cap has no test"},
		map[string]any{"id": "T4-1", "title": "No cap"}))), "undecided")

	if !strings.Contains(repair, "record writer") {
		t.Errorf("the repair of the findings P1 and T4-1 does not name the record writer: %q", repair)
	}
}

// F41: record start needs DIR/sessions-used.json, and record finish with no
// --no-notes needs a record-writer subagent.
func TestTheRepairOfTheReviewRecordNamesCommandsThatRunAsWritten(t *testing.T) {
	w, head := gateWorldAtPush(t)
	cases := []struct {
		item   string
		review map[string]any
	}{
		{"no_record", nil},
		{"record_commit", gateFacts(strings.Repeat("0", 40), 1)},
	}
	for _, c := range cases {
		repair := repairOf(t, w.refusedPR(t, "r-1", gatePRBody(head, c.review)), c.item)
		for _, part := range []string{"sessions-used.json", "--no-notes"} {
			if !strings.Contains(repair, part) {
				t.Errorf("the repair of %s does not name %s: %q", c.item, part, repair)
			}
		}
	}
}

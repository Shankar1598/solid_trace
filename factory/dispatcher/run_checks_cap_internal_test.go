package dispatcher

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

const maxRunChecksRows = 1000

func TestTheChecksCallRefusesACommandOver4096BytesAndRecordsNothing(t *testing.T) {
	w := newStagesWorld(t, "r-1")
	s := w.d.store
	head := strings.Repeat("a", 40)

	body := checkCallBody(head, true, true)
	body["command"] = strings.Repeat("c", 4097)
	if rec := w.post(t, "e-r-1", "checks", body); rec.Code != http.StatusBadRequest {
		t.Errorf("a command of 4097 bytes: %d %s, want 400", rec.Code, rec.Body)
	}
	if n := count(t, s, `SELECT count(*) FROM run_checks`); n != 0 {
		t.Errorf("the refused check made %d rows, want none", n)
	}

	body["command"] = strings.Repeat("c", 4096)
	if rec := w.post(t, "e-r-1", "checks", body); rec.Code/100 != 2 {
		t.Errorf("a command of 4096 bytes: %d %s, want 2xx", rec.Code, rec.Body)
	}
	if n := count(t, s, `SELECT count(*) FROM run_checks`); n != 1 {
		t.Errorf("the accepted check made %d rows, want 1", n)
	}
}

func TestARunKeepsAtMost1000ChecksRowsAndDropsTheOldestFirst(t *testing.T) {
	w := newStagesWorld(t, "r-1", "r-2")
	s := w.d.store
	head := strings.Repeat("a", 40)
	checkOfRun := func(executionID string, n int) {
		t.Helper()
		body := checkCallBody(head, true, true)
		body["command"] = fmt.Sprintf("check-%04d", n)
		w.check(t, executionID, body)
	}
	for n := 1; n <= 3; n++ {
		checkOfRun("e-r-2", n)
	}

	for n := 1; n <= maxRunChecksRows+1; n++ {
		checkOfRun("e-r-1", n)
	}

	if n := count(t, s, `SELECT count(*) FROM run_checks WHERE run_id = 'r-1'`); n > maxRunChecksRows {
		t.Errorf("after %d checks calls the Run has %d run_checks rows, want at most %d", maxRunChecksRows+1, n, maxRunChecksRows)
	}
	newest := fmt.Sprintf("check-%04d", maxRunChecksRows+1)
	if n := count(t, s, `SELECT count(*) FROM run_checks WHERE run_id = 'r-1' AND command = '`+newest+`'`); n != 1 {
		t.Errorf("the newest check %s has %d rows, want 1", newest, n)
	}
	if n := count(t, s, `SELECT count(*) FROM run_checks WHERE run_id = 'r-1' AND command = 'check-0001'`); n != 0 {
		t.Errorf("the oldest check check-0001 has %d rows, want none", n)
	}
	if n := count(t, s, `SELECT count(*) FROM run_checks WHERE run_id = 'r-2'`); n != 3 {
		t.Errorf("the rows of the other Run: %d, want 3 (the cap of one Run touches no other Run)", n)
	}
}

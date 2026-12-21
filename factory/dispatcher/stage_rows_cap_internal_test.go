package dispatcher

import (
	"fmt"
	"testing"
)

const (
	maxNotAppliedStageRows = 1000
	maxAppliedStageRows    = 1000
	maxWouldRefuseRows     = 100
)

func seqOf(t *testing.T, s *store, query string, args ...any) []int64 {
	t.Helper()
	rows, err := s.db.Query(query, args...)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var seq int64
		if err := rows.Scan(&seq); err != nil {
			t.Fatal(err)
		}
		out = append(out, seq)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestARunKeepsAtMost1000NotAppliedStageRowsAndDropsTheOldestFirst(t *testing.T) {
	w := newStagesWorld(t, "r-1", "r-2")
	s := w.d.store
	if got := w.ticket(t, "e-r-2", "T9", "unknown-other"); got.Applied {
		t.Fatalf("a refused call of the other Run answered applied")
	}

	for n := 1; n <= maxNotAppliedStageRows+1; n++ {
		if got := w.ticket(t, "e-r-1", "T1", fmt.Sprintf("unknown-%04d", n)); got.Applied {
			t.Fatalf("refused call %d answered applied=true, want false", n)
		}
	}

	if n := count(t, s, `SELECT count(*) FROM stage_changes WHERE run_id = 'r-1' AND applied = 0`); n > maxNotAppliedStageRows {
		t.Errorf("after %d refused calls the Run has %d not-applied rows, want at most %d",
			maxNotAppliedStageRows+1, n, maxNotAppliedStageRows)
	}
	newest := fmt.Sprintf("unknown-%04d", maxNotAppliedStageRows+1)
	if n := count(t, s, `SELECT count(*) FROM stage_changes WHERE run_id = 'r-1' AND event = '`+newest+`'`); n != 1 {
		t.Errorf("the newest refused call %s has %d rows, want 1", newest, n)
	}
	if n := count(t, s, `SELECT count(*) FROM stage_changes WHERE run_id = 'r-1' AND event = 'unknown-0001'`); n != 0 {
		t.Errorf("the oldest refused call unknown-0001 has %d rows, want none", n)
	}
	if n := count(t, s, `SELECT count(*) FROM stage_changes WHERE run_id = 'r-2' AND applied = 0`); n != 1 {
		t.Errorf("the not-applied rows of the other Run: %d, want 1 (the cap of one Run touches no other Run)", n)
	}
}

func TestARunKeepsAtMost1000AppliedStageRowsAndDropsTheOldestFirst(t *testing.T) {
	w := newStagesWorld(t, "r-1", "r-2")
	s := w.d.store
	putBuildTicket(t, s, "r-1", "T1", "review", 0)
	putBuildTicket(t, s, "r-2", "T1", "review", 0)
	if got := w.ticket(t, "e-r-2", "T1", "guard"); !got.Applied {
		t.Fatalf("a guard in review of the other Run answered applied=false: %s", got.Change.Reason)
	}
	guardRows := `SELECT seq FROM stage_changes WHERE run_id = 'r-1' AND applied = 1 AND event = 'guard' ORDER BY seq`

	var oldest, beforeLast int64
	for n := 1; n <= maxAppliedStageRows+1; n++ {
		if got := w.ticket(t, "e-r-1", "T1", "guard"); !got.Applied {
			t.Fatalf("guard %d answered applied=false (%s), want true", n, got.Change.Reason)
		}
		switch n {
		case 1:
			oldest = seqOf(t, s, guardRows)[0]
		case maxAppliedStageRows:
			seqs := seqOf(t, s, guardRows)
			beforeLast = seqs[len(seqs)-1]
		}
	}

	seqs := seqOf(t, s, guardRows)
	if len(seqs) > maxAppliedStageRows {
		t.Errorf("after %d guard calls the Run has %d applied rows, want at most %d",
			maxAppliedStageRows+1, len(seqs), maxAppliedStageRows)
	}
	if n := count(t, s, fmt.Sprintf(`SELECT count(*) FROM stage_changes WHERE seq = %d`, oldest)); n != 0 {
		t.Errorf("the oldest applied row (seq %d) has %d rows, want none", oldest, n)
	}
	if len(seqs) == 0 || seqs[len(seqs)-1] <= beforeLast {
		t.Errorf("the newest guard row is missing: seqs end at %v, the 1000th call was seq %d", seqs[max(0, len(seqs)-1):], beforeLast)
	}
	if n := count(t, s, fmt.Sprintf(`SELECT count(*) FROM stage_changes WHERE seq = %d`, beforeLast)); n != 1 {
		t.Errorf("the 1000th applied row (seq %d) has %d rows, want 1", beforeLast, n)
	}
	if n := count(t, s, `SELECT count(*) FROM stage_changes WHERE run_id = 'r-2' AND applied = 1`); n != 1 {
		t.Errorf("the applied rows of the other Run: %d, want 1 (the cap of one Run touches no other Run)", n)
	}
}

func TestARunKeepsAtMost100WouldRefuseRowsAndDropsTheOldestFirst(t *testing.T) {
	w := newStagesWorld(t, "r-1", "r-2")
	s := w.d.store
	head := w.push(t, "r-1")
	headOther := w.push(t, "r-2")
	w.pr(t, "e-r-2", prCallBody("Other", headOther))
	rows := `SELECT seq FROM would_refuse WHERE run_id = 'r-1' ORDER BY seq`

	var oldest, beforeLast int64
	for n := 1; n <= maxWouldRefuseRows+1; n++ {
		w.pr(t, "e-r-1", prCallBody(fmt.Sprintf("Build it %d", n), head))
		switch n {
		case 1:
			oldest = seqOf(t, s, rows)[0]
		case maxWouldRefuseRows:
			seqs := seqOf(t, s, rows)
			beforeLast = seqs[len(seqs)-1]
		}
	}

	seqs := seqOf(t, s, rows)
	if len(seqs) > maxWouldRefuseRows {
		t.Errorf("after %d pr calls the Run has %d would_refuse rows, want at most %d",
			maxWouldRefuseRows+1, len(seqs), maxWouldRefuseRows)
	}
	if n := count(t, s, fmt.Sprintf(`SELECT count(*) FROM would_refuse WHERE seq = %d`, oldest)); n != 0 {
		t.Errorf("the oldest would_refuse row (seq %d) has %d rows, want none", oldest, n)
	}
	if len(seqs) == 0 || seqs[len(seqs)-1] <= beforeLast {
		t.Errorf("the newest would_refuse row is missing: seqs end at %v, the 100th call was seq %d", seqs[max(0, len(seqs)-1):], beforeLast)
	}
	if n := count(t, s, fmt.Sprintf(`SELECT count(*) FROM would_refuse WHERE seq = %d`, beforeLast)); n != 1 {
		t.Errorf("the 100th would_refuse row (seq %d) has %d rows, want 1", beforeLast, n)
	}
	if n := count(t, s, `SELECT count(*) FROM would_refuse WHERE run_id = 'r-2'`); n != 1 {
		t.Errorf("the would_refuse rows of the other Run: %d, want 1 (the cap of one Run touches no other Run)", n)
	}
}

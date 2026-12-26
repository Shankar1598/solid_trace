package dispatcher

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

const gateOtherCommit = "0123456789abcdef0123456789abcdef01234567"

// gateRow is the JSON of what a would-refuse row says that is missing.
type gateRow struct {
	HeadCommit string `json:"head_commit"`
	Missing    []struct {
		Item   string `json:"item"`
		Text   string `json:"text"`
		Repair string `json:"repair"`
	} `json:"missing"`
	Refuses bool `json:"refuses"`
}

func (r gateRow) items() []string {
	items := []string{}
	for _, m := range r.Missing {
		items = append(items, m.Item)
	}
	return items
}

func (w *stagesWorld) gateRows(t *testing.T, runID string) []gateRow {
	t.Helper()
	var run struct {
		WouldRefuse []gateRow `json:"would_refuse"`
	}
	if err := json.Unmarshal(w.get(t, "/runs/"+runID), &run); err != nil {
		t.Fatal(err)
	}
	return run.WouldRefuse
}

func gateFacts(head string, runs int, undecided ...map[string]any) map[string]any {
	if undecided == nil {
		undecided = []map[string]any{}
	}
	return map[string]any{"head_commit": head, "runs": runs, "undecided": undecided}
}

func gatePRBody(head string, review map[string]any) map[string]any {
	body := prCallBody("Build it", head)
	if review != nil {
		body["review"] = review
	}
	return body
}

func TestTheWouldRefuseRowNamesEachMissingItemInOrderAndThePROpens(t *testing.T) {
	longTitle := "The cap " + strings.Repeat("x", 140)
	undecided := []map[string]any{{"id": "1.F1", "title": "No cap"}, {"id": "2.F3", "title": longTitle}}
	cases := []struct {
		name    string
		review  func(head string) map[string]any // nil: no record came
		noCheck bool
		open    bool
		want    []string
	}{
		{name: "none missing", review: func(h string) map[string]any { return gateFacts(h, 1) }, want: []string{}},
		{name: "no record", want: []string{"no_record"}},
		{name: "no review run", review: func(h string) map[string]any { return gateFacts(h, 0) }, want: []string{"no_review"}},
		{name: "a record of another commit", review: func(string) map[string]any { return gateFacts(gateOtherCommit, 1) },
			want: []string{"record_commit"}},
		{name: "a record with no head commit", review: func(string) map[string]any { return gateFacts("", 1) },
			want: []string{"record_commit"}},
		{name: "undecided findings", review: func(h string) map[string]any { return gateFacts(h, 1, undecided...) },
			want: []string{"undecided"}},
		{name: "no check", review: func(h string) map[string]any { return gateFacts(h, 1) }, noCheck: true,
			want: []string{"no_check"}},
		{name: "open tickets", review: func(h string) map[string]any { return gateFacts(h, 1) }, open: true,
			want: []string{"open_tickets"}},
		{name: "all with a record", review: func(string) map[string]any { return gateFacts(gateOtherCommit, 0, undecided...) },
			noCheck: true, open: true, want: []string{"no_review", "record_commit", "undecided", "no_check", "open_tickets"}},
		{name: "all with no record", noCheck: true, open: true, want: []string{"no_record", "no_check", "open_tickets"}},
	}
	texts := map[string][]string{"undecided": {"1.F1", "No cap", "2.F3", longTitle[:90]}, "open_tickets": {"T3", "review"}}
	repairs := map[string][]string{
		"no_record":     {"solidtrace review record start", "--record", "image"},
		"no_review":     {"solidtrace:code-review"},
		"record_commit": {"solidtrace review record start", "--record"},
		"undecided":     {"solidtrace review block", "solidtrace review fixed"},
		"no_check":      {"solidtrace check"},
		"open_tickets":  {"solidtrace ticket"},
	}
	var runIDs []string
	for i := range cases {
		runIDs = append(runIDs, fmt.Sprintf("r-%d", i))
	}
	w := newStagesWorld(t, runIDs...)
	for i, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			runID := runIDs[i]
			head := w.push(t, runID)
			if !c.noCheck {
				w.check(t, "e-"+runID, checkCallBody(head, true, true))
			}
			if c.open {
				putBuildTicket(t, w.d.store, runID, "T1", "done", 0)
				putBuildTicket(t, w.d.store, runID, "T2", "dropped", 0)
				putBuildTicket(t, w.d.store, runID, "T3", "review", 0)
			}
			var review map[string]any
			if c.review != nil {
				review = c.review(head)
			}

			w.pr(t, "e-"+runID, gatePRBody(head, review))

			if prs := w.prsOf(runID); len(prs) != 1 {
				t.Errorf("the forge has the PRs %+v, want one", prs)
			}
			rows := w.gateRows(t, runID)
			if len(rows) != 1 || rows[0].HeadCommit != head {
				t.Fatalf("the would-refuse rows are %+v, want one at %s", rows, head)
			}
			row := rows[0]
			if row.Missing == nil || !slices.Equal(row.items(), c.want) || row.Refuses != (len(c.want) > 0) {
				t.Fatalf("the row has missing %+v and refuses %v, want the items %v and refuses %v", row.Missing, row.Refuses,
					c.want, len(c.want) > 0)
			}
			for _, m := range row.Missing {
				if strings.TrimSpace(m.Text) == "" {
					t.Errorf("%s has no text", m.Item)
				}
				for _, part := range texts[m.Item] {
					if !strings.Contains(m.Text, part) {
						t.Errorf("the text of %s has no %q: %s", m.Item, part, m.Text)
					}
				}
				for _, part := range repairs[m.Item] {
					if !strings.Contains(m.Repair, part) {
						t.Errorf("the repair of %s has no %q: %s", m.Item, part, m.Repair)
					}
				}
				if strings.Contains(m.Text, longTitle[:110]) {
					t.Errorf("the text of %s has more than 100 characters of a title: %s", m.Item, m.Text)
				}
				if m.Item == "open_tickets" && (strings.Contains(m.Text, "T1") || strings.Contains(m.Text, "T2")) {
					t.Errorf("the text of open_tickets names a done or a dropped ticket: %s", m.Text)
				}
			}
		})
	}
}

// Such a row was written before the Dispatcher knew the review facts.
func TestARowFromBeforeTheReviewFactsGetsOnlyTheTwoItemsOfThatTime(t *testing.T) {
	w := newStagesWorld(t, "r-1")
	if _, err := w.d.store.db.Exec(`INSERT INTO would_refuse (run_id, execution_id, head_commit, open_tickets,
		no_check_passed, at) VALUES ('r-1', 'e-r-1', ?, '[{"id":"T3","stage":"build"}]', 1, ?)`, gateOtherCommit,
		time.Now().UnixMicro()); err != nil {
		t.Fatal(err)
	}

	rows := w.gateRows(t, "r-1")

	if len(rows) != 1 || !slices.Equal(rows[0].items(), []string{"no_check", "open_tickets"}) || !rows[0].Refuses {
		t.Errorf("the rows are %+v, want one that refuses with no_check and open_tickets", rows)
	}
}

func TestNoValueOfTheReviewFactsStopsAPRCall(t *testing.T) {
	var many []map[string]any
	for i := range 200 {
		many = append(many, map[string]any{"id": fmt.Sprintf("9.F%03d", i+1), "title": "A finding"})
	}
	w := newStagesWorld(t, "r-many", "r-head", "r-none")

	head := w.push(t, "r-many")
	if rec := w.post(t, "e-r-many", "pr", gatePRBody(head, gateFacts(head, 1, many...))); rec.Code != http.StatusOK {
		t.Errorf("a pr with 200 findings: %d %s, want 200", rec.Code, rec.Body)
	} else if rows := w.gateRows(t, "r-many"); len(rows) != 1 || !slices.Contains(rows[0].items(), "undecided") {
		t.Errorf("the rows are %+v, want one with undecided", rows)
	} else {
		text := rows[0].Missing[slices.Index(rows[0].items(), "undecided")].Text
		if !strings.Contains(text, "9.F001") || !strings.Contains(text, "9.F100") || strings.Contains(text, "9.F101") {
			t.Errorf("the text of undecided is %q, want the first 100 findings", text)
		}
	}

	head = w.push(t, "r-head")
	if rec := w.post(t, "e-r-head", "pr", gatePRBody(head, gateFacts("not a commit", 1))); rec.Code != http.StatusOK {
		t.Errorf("a pr with a record head that is not a commit: %d %s, want 200", rec.Code, rec.Body)
	} else if rows := w.gateRows(t, "r-head"); len(rows) != 1 || !slices.Contains(rows[0].items(), "record_commit") {
		t.Errorf("the rows are %+v, want one with record_commit", rows)
	}

	w.push(t, "r-none")
	if rec := w.post(t, "e-r-none", "pr", gatePRBody("", gateFacts(gateOtherCommit, 1))); rec.Code != http.StatusOK {
		t.Errorf("a pr with review facts and no head commit: %d %s, want 200", rec.Code, rec.Body)
	} else if rows := w.gateRows(t, "r-none"); len(rows) != 0 {
		t.Errorf("a pr with no head commit wrote the rows %+v, want none", rows)
	}

	for _, runID := range []string{"r-many", "r-head", "r-none"} {
		if prs := w.prsOf(runID); len(prs) != 1 {
			t.Errorf("the forge has the PRs %+v of %s, want one", prs, runID)
		}
	}
}

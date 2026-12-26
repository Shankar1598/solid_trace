package dispatcher

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/solidtrace/cli/dispatcherapi"
)

func TestTheDispatcherCutsEachLongTextOfTheReviewFactsBeforeItStoresIt(t *testing.T) {
	long := strings.Repeat("é", 5000)
	first := func(n int) string { return string([]rune(long)[:n]) }
	longHead := strings.Repeat("a", 5000)
	w := newStagesWorld(t, "r-1")
	head := w.push(t, "r-1")

	rec := w.post(t, "e-r-1", "pr", gatePRBody(head, gateFacts(longHead, 1,
		map[string]any{"id": long, "title": long},
		map[string]any{"id": first(100), "title": first(200)})))

	if rec.Code != http.StatusOK {
		t.Fatalf("a pr with long review texts: %d %s, want 200", rec.Code, rec.Body)
	}
	if prs := w.prsOf("r-1"); len(prs) != 1 {
		t.Errorf("the forge has the PRs %+v, want one", prs)
	}
	var stored string
	if err := w.d.store.db.QueryRow(`SELECT review FROM would_refuse WHERE run_id = 'r-1'`).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	var facts dispatcherapi.ReviewFacts
	if err := json.Unmarshal([]byte(stored), &facts); err != nil {
		t.Fatal(err)
	}
	if len(facts.Undecided) != 2 {
		t.Fatalf("the row keeps %d undecided findings, want 2", len(facts.Undecided))
	}
	cutTo := func(name, got, want string) {
		t.Helper()
		if got != want && got != want+"…" {
			t.Errorf("the row keeps a %s of %d characters, want it cut to %d", name, len([]rune(got)), len([]rune(want)))
		}
	}
	cutTo("head commit", facts.HeadCommit, longHead[:64])
	cutTo("finding id", facts.Undecided[0].ID, first(100))
	cutTo("finding title", facts.Undecided[0].Title, first(200))
	if atLimit := facts.Undecided[1]; atLimit.ID != first(100) || atLimit.Title != first(200) {
		t.Errorf("an id of 100 characters and a title of 200 characters did not stay whole: %+v", atLimit)
	}
}

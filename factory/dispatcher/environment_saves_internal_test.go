package dispatcher

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/solidtrace/cli/dispatcherapi"
)

// The commits of the saves that the wrapper of a dev environment records
// (the saves call), and that the restore of a dev environment accepts.

// The Restore of a dev environment names, for each Run, the commits of
// the saves that the wrapper of its Executions recorded: the wrapper
// restores only one of them. A commit of another Execution is not named.
func TestTheRestoreNamesTheSavesThatTheWrapperRecorded(t *testing.T) {
	w := newRestoreWorld(t)
	w.add(mine("old"))
	w.add(mine("newest"))
	w.ended("old", "x-old", 10, true)
	w.ended("newest", "x-newest", 30, true)
	commit := func(c string) string { return strings.Repeat(c, 40) }
	for _, r := range []struct{ execution, commit string }{
		{"x-old", commit("a")}, {"x-newest", commit("b")}, {"x-newest", commit("c")}, {"x-newest", commit("b")},
		{"x-other", commit("d")},
	} {
		if err := w.s.recordSave(r.execution, r.commit); err != nil {
			t.Fatal(err)
		}
	}
	w.add(mine("next"))

	got := w.restoreOf("next")
	if got == nil || got.Run != "newest" || !slices.Equal(got.Saves, []string{commit("b"), commit("c")}) ||
		len(got.Older) != 1 || !slices.Equal(got.Older[0].Saves, []string{commit("a")}) {
		t.Fatalf("the Restore is %+v, want the saves b and c of newest, then a of old", got)
	}
}

// The saves call records the commit of a dev environment's save. It
// refuses the wrapper of a task Run, and a body that is not a commit id.
func TestTheSavesCallRecordsOnlyTheSaveOfADevEnvironment(t *testing.T) {
	d := &Dispatcher{store: testStore(t, filepath.Join(t.TempDir(), "d.sqlite3"))}
	commit := strings.Repeat("e", 40)
	for _, c := range []struct {
		name string
		kind dispatcherapi.RunKind
		body string
		want int
	}{
		{"a task Run", dispatcherapi.RunTask, `{"commit": "` + commit + `"}`, http.StatusConflict},
		{"not a commit id", dispatcherapi.RunEnvironment, `{"commit": "main"}`, http.StatusBadRequest},
		{"a dev environment", dispatcherapi.RunEnvironment, `{"commit": "` + commit + `"}`, http.StatusNoContent},
		{"the same save again", dispatcherapi.RunEnvironment, `{"commit": "` + commit + `"}`, http.StatusNoContent},
	} {
		rec := httptest.NewRecorder()
		d.recordSave(rec, httptest.NewRequest("POST", "/", strings.NewReader(c.body)),
			storedExecution{id: "x-" + string(c.kind), kind: c.kind})
		if rec.Code != c.want {
			t.Errorf("%s: the saves call answered %d %s, want %d", c.name, rec.Code, rec.Body, c.want)
		}
	}
	if n := count(t, d.store, `SELECT count(*) FROM execution_saves`); n != 1 {
		t.Errorf("%d saves are recorded, want the one of the dev environment", n)
	}
}

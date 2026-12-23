package dispatcher

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
)

// lateWorld is an outcomeWorld whose Bitbucket API, while late is true, does
// not give the merge commit of a PR and does not have a decline in the
// activity of a PR. It gives no error.
func lateWorld(t *testing.T) (w *outcomeWorld, late *atomic.Bool) {
	t.Helper()
	w, late = outcomeWorldOn(t, filepath.Join(t.TempDir(), "dispatcher.sqlite3")), &atomic.Bool{}
	target, err := url.Parse(w.f.URL())
	if err != nil {
		t.Fatal(err)
	}
	onePR, activity := regexp.MustCompile(`/pullrequests/\d+$`), regexp.MustCompile(`/pullrequests/\d+/activity$`)
	proxy := httputil.NewSingleHostReverseProxy(target)
	proxy.ModifyResponse = func(r *http.Response) error {
		path := r.Request.URL.Path
		if !late.Load() || r.StatusCode != http.StatusOK || !(onePR.MatchString(path) || activity.MatchString(path)) {
			return nil
		}
		var answer map[string]any
		if err := json.NewDecoder(r.Body).Decode(&answer); err != nil {
			return err
		}
		r.Body.Close()
		if onePR.MatchString(path) {
			answer["merge_commit"] = nil
		} else {
			answer["values"] = slices.DeleteFunc(answer["values"].([]any), func(value any) bool {
				update, _ := value.(map[string]any)["update"].(map[string]any)
				return update["state"] == "DECLINED"
			})
		}
		body, err := json.Marshal(answer)
		if err != nil {
			return err
		}
		r.Body, r.ContentLength = io.NopCloser(bytes.NewReader(body)), int64(len(body))
		r.Header.Set("Content-Length", strconv.Itoa(len(body)))
		return nil
	}
	srv := httptest.NewServer(proxy)
	t.Cleanup(srv.Close)
	w.bitbucketAPI = srv.URL + "/2.0"
	w.open()
	w.connect()
	return w, late
}

func TestADeclineThatIsLateInTheActivityGivesItsTime(t *testing.T) {
	w, late := lateWorld(t)
	pr := w.run(onBitbucket, "r-1")
	w.step(2 * time.Hour)
	late.Store(true)
	w.f.SetState(outcomeRepo, pr, "DECLINED")
	declined := w.clock()
	w.step(prCheckEvery)
	recorded := w.outcome("r-1").RecordedAt

	late.Store(false)
	w.step(10 * time.Minute)

	o := w.outcome("r-1")
	if !o.Final || o.DecidedAt == nil || !o.DecidedAt.Equal(declined) || o.OpenSeconds != (dispatcherapi.KnownCount{Known: true, N: 7200}) {
		t.Errorf("10 minutes after the first read, the outcome is %+v, want final, declined at %s, and open for 7200 s", o, declined)
	}
	if o.Revert.State != "not_merged" || !o.RecordedAt.Equal(recorded) {
		t.Errorf("the outcome is %+v, want not_merged, and recorded at %s", o, recorded)
	}
	events := w.events("r-1", "outcome_row")
	if len(events) != 1 || events[0]["outcome.open_seconds"] != 7200.0 {
		t.Errorf("the outcome_row events are %v, want one with outcome.open_seconds 7200", events)
	}
}

func TestAMergeCommitThatComesLateIsUsedForTheSearchForARevert(t *testing.T) {
	w, late := lateWorld(t)
	pr := w.run(onBitbucket, "r-1")
	w.step(time.Hour)
	late.Store(true)
	merge := w.f.Merge(outcomeRepo, pr)
	merged := w.clock()
	w.step(prCheckEvery)

	late.Store(false)
	w.step(10 * time.Minute)

	o := w.outcome("r-1")
	if !o.Final || o.Revert.State != "watching" || o.DecidedAt == nil || !o.DecidedAt.Equal(merged.Truncate(time.Second)) {
		t.Fatalf("10 minutes after the first read, the outcome is %+v, want final, watching, and merged at %s", o, merged)
	}

	revert := w.commit("main", "This reverts commit "+merge+".")
	w.step(nextSearch)
	if o := w.outcome("r-1"); o.Revert.State != "found" || o.Revert.Commit != revert {
		t.Errorf("the revert is %+v, want %s found", o.Revert, revert)
	}
}

func TestADecisionTimeThatNeverComesIsUnknownAndFinalAfter1Hour(t *testing.T) {
	w, late := lateWorld(t)
	pr := w.run(onBitbucket, "r-1")
	w.step(2 * time.Hour)
	late.Store(true)
	w.f.SetState(outcomeRepo, pr, "DECLINED")
	w.step(prCheckEvery)

	for after := time.Duration(0); after <= 55*time.Minute; after += 5 * time.Minute {
		if after > 0 {
			before := w.f.APICalls()
			w.step(5 * time.Minute)
			if w.f.APICalls() == before {
				t.Fatalf("%s after the row was recorded, the forge got no request in 5 minutes, want one more read", after)
			}
		}
		if o := w.outcome("r-1"); o.Final {
			t.Fatalf("%s after the row was recorded, the outcome is %+v, want not final", after, o)
		}
	}
	if n := len(w.events("r-1", "outcome_row")); n != 0 {
		t.Errorf("there are %d outcome_row events before the row is final, want none", n)
	}

	w.step(5 * time.Minute)
	w.step(5 * time.Minute)

	got := w.rawOutcome("r-1")
	if got["final"] != true || got["decided_at"] != nil || got["open_seconds"] != unknown || got["people_commits"] != 0.0 {
		t.Errorf("65 minutes after the row was recorded, the outcome is %v, want final, decided_at null, and open_seconds unknown", got)
	}
	events := w.events("r-1", "outcome_row")
	if len(events) != 1 || events[0]["outcome.open_seconds"] != unknown {
		t.Errorf("the outcome_row events are %v, want one with outcome.open_seconds unknown", events)
	}
	w.quiet(2*time.Hour, "after the row is final")
}

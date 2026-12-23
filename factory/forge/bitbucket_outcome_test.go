package forge_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/solidtrace/factory/forge"
)

// bitbucketAnswers is an API that gives the body for the end of the path.
func bitbucketAnswers(t *testing.T, bodies map[string]string) *forge.Bitbucket {
	t.Helper()
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for end, body := range bodies {
			if strings.HasSuffix(r.URL.Path, end) {
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprint(w, body)
				return
			}
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(api.Close)
	return &forge.Bitbucket{APIURL: api.URL}
}

func TestAChangeOfADeclinedPRDoesNotMoveTheTimeOfItsDecline(t *testing.T) {
	b := bitbucketAnswers(t, map[string]string{
		"/pullrequests/4": `{"state": "DECLINED", "created_on": "2026-12-01T09:00:00Z"}`,
		"/pullrequests/4/activity": `{"values": [
			{"update": {"state": "DECLINED", "date": "2026-12-03T09:00:00Z", "changes": {"title": {"new": "Fix it"}}}},
			{"comment": {"id": 7}},
			{"update": {"state": "DECLINED", "date": "2026-12-02T09:00:00+01:00"}},
			{"update": {"state": "OPEN", "date": "2026-12-01T09:00:00Z"}}]}`,
	})

	got, err := b.PRFacts(context.Background(), repository, 4)

	if err != nil || got.Decided == nil || got.Decided.Format("2006-01-02 15:04") != "2026-12-02 08:00" {
		t.Errorf("the PR is decided at %v (%v), want the decline, 2026-12-02 08:00 UTC", got.Decided, err)
	}
}

// A fast-forward merge has no commit of its own: Bitbucket gives the PR's last
// commit, which is older than the merge.
func TestAFastForwardMergeKeepsThePRsLastCommitAndHasNoTime(t *testing.T) {
	last, first := strings.Repeat("b", 40), strings.Repeat("a", 40)
	b := bitbucketAnswers(t, map[string]string{
		"/pullrequests/4": `{"state": "MERGED", "created_on": "2026-12-01T09:00:00Z",
			"merge_commit": {"hash": "bbbbbbbbbbbb"}, "source": {"commit": {"hash": "bbbbbbbbbbbb"}}}`,
		"/pullrequests/4/commits": fmt.Sprintf(`{"values": [{"hash": %q}, {"hash": %q}]}`, last, first),
		"/commit/bbbbbbbbbbbb":    fmt.Sprintf(`{"hash": %q, "date": "2026-11-30T09:00:00Z"}`, last),
	})

	facts, err := b.PRFacts(context.Background(), repository, 4)
	if err != nil || facts.Decided != nil || facts.MergeCommit != last {
		t.Errorf("the facts are %+v (%v), want no time of the decision and the merge commit %s", facts, err, last)
	}
	commits, complete, err := b.PRCommits(context.Background(), repository, 4)
	if err != nil || !complete || len(commits) != 2 || commits[1].Hash != last {
		t.Errorf("the commits are %+v (complete %v, %v), want the two commits of the PR", commits, complete, err)
	}
}

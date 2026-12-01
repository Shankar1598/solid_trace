package forge_test

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/solidtrace/cli/forge"
)

// fakeForge answers each request URI (path and query) with its body, and
// 404 for any other. {base} in a body is the server's URL. It keeps the
// Authorization header of each request.
type fakeForge struct {
	t       *testing.T
	answers map[string]string
	status  map[string]int
	auth    []string
	server  *httptest.Server
}

func newFakeForge(t *testing.T, answers map[string]string) *fakeForge {
	f := &fakeForge{t: t, answers: answers, status: map[string]int{}}
	f.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.auth = append(f.auth, r.Header.Get("Authorization"))
		body, ok := f.answers[r.URL.RequestURI()]
		if !ok {
			t.Logf("No answer for %s", r.URL.RequestURI())
			w.WriteHeader(404)
			return
		}
		if link, ok := f.answers["Link "+r.URL.RequestURI()]; ok {
			w.Header().Set("Link", strings.ReplaceAll(link, "{base}", f.server.URL))
		}
		if status := f.status[r.URL.RequestURI()]; status != 0 {
			w.WriteHeader(status)
		}
		fmt.Fprint(w, strings.ReplaceAll(body, "{base}", f.server.URL))
	}))
	t.Cleanup(f.server.Close)
	return f
}

func TestForRemoteKnowsTheFormsOfGitHubAndBitbucketRemotes(t *testing.T) {
	for _, c := range []struct{ remote, prefix string }{
		{"git@ssh.bitbucket.org:acme/shop.git", "https://bitbucket.org/acme/shop/pull-requests/"},
		{"git@bitbucket.org:acme/shop.git", "https://bitbucket.org/acme/shop/pull-requests/"},
		{"https://bitbucket.org/acme/shop", "https://bitbucket.org/acme/shop/pull-requests/"},
		{"git@ssh.github.com:acme/shop.git", "https://github.com/acme/shop/pull/"},
		{"git@github.com:acme/shop.git", "https://github.com/acme/shop/pull/"},
		{"https://github.com/acme/shop", "https://github.com/acme/shop/pull/"},
	} {
		_, prefix, err := forge.ForRemote(c.remote, forge.Config{})
		if err != nil || prefix != c.prefix {
			t.Errorf("Expected %s for %s, got %q, %v", c.prefix, c.remote, prefix, err)
		}
	}
	_, _, err := forge.ForRemote("git@gitlab.com:acme/shop.git", forge.Config{})
	if err == nil || !strings.Contains(err.Error(), "github.com and bitbucket.org") {
		t.Errorf("Expected an error that names the known forges, got %v", err)
	}
}

const bitbucketRepo = "/repositories/acme/shop"

// mergedBitbucketPR is PR 268 as Bitbucket gives it: merged, with 12
// characters of each hash. Its commits are the merge commit, then one
// commit on a second page.
var mergedBitbucketPR = map[string]string{
	bitbucketRepo + "/pullrequests/268": `{"type":"pullrequest","id":268,"title":"Fix the backtrack of list events","state":"MERGED",
		"merge_commit":{"hash":"bad7b945bf0e","type":"commit"},"created_on":"2026-11-27T10:00:04.318921+00:00",
		"destination":{"branch":{"name":"release/v2026.21"},"commit":{"hash":"21507c884704","type":"commit"}},
		"source":{"branch":{"name":"fix/backtrack"},"commit":{"hash":"7d4fb0d43b45","type":"commit"}},
		"links":{"html":{"href":"https://bitbucket.org/acme/shop/pull-requests/268"}}}`,
	bitbucketRepo + "/commit/bad7b945bf0e": `{"type":"commit","hash":"bad7b945bf0eb5ce0a4a1669c1e17b385c5ab332",
		"date":"2026-11-27T10:38:12+00:00","message":"Merged in fix/backtrack (pull request #268)\n\nFix the backtrack\n",
		"parents":[{"hash":"21507c884704aa3954849f70ee7fe73a0b045467","type":"commit"},{"hash":"7d4fb0d43b452612b8010a4510c6cfa8ca208e46","type":"commit"}]}`,
	bitbucketRepo + "/pullrequests/268/commits?pagelen=100": `{"pagelen":1,
		"values":[{"hash":"bad7b945bf0eb5ce0a4a1669c1e17b385c5ab332","date":"2026-11-27T10:38:12+00:00",
			"message":"Merged in fix/backtrack (pull request #268)\n","parents":[{"hash":"21507c884704aa3954849f70ee7fe73a0b045467"},{"hash":"7d4fb0d43b452612b8010a4510c6cfa8ca208e46"}]}],
		"next":"{base}/repositories/acme/shop/pullrequests/268/commits?pagelen=100&page=2"}`,
	bitbucketRepo + "/pullrequests/268/commits?pagelen=100&page=2": `{"pagelen":1,
		"values":[{"hash":"7d4fb0d43b452612b8010a4510c6cfa8ca208e46","date":"2026-11-27T09:56:43+00:00",
			"message":"Fix the backtrack of list events\n\nWith the preference on, ...\n","parents":[{"hash":"21507c884704aa3954849f70ee7fe73a0b045467"}]}]}`,
}

func bitbucketForge(t *testing.T, answers map[string]string, cfg forge.Config) (forge.Forge, *fakeForge) {
	t.Helper()
	f := newFakeForge(t, answers)
	cfg.BitbucketAPI = f.server.URL
	fg, _, err := forge.ForRemote("git@ssh.bitbucket.org:acme/shop.git", cfg)
	if err != nil {
		t.Fatal(err)
	}
	return fg, f
}

func TestBitbucketPRGivesTheFullHashAndTimeOfTheMergeCommit(t *testing.T) {
	fg, f := bitbucketForge(t, mergedBitbucketPR, forge.Config{BitbucketEmail: "dev@acme.test", BitbucketToken: "bb-secret"})
	pr, err := fg.PR(context.Background(), 268)
	if err != nil {
		t.Fatal(err)
	}
	if pr.State != "merged" || pr.Base != "release/v2026.21" || pr.Head != "7d4fb0d43b45" ||
		pr.URL != "https://bitbucket.org/acme/shop/pull-requests/268" || pr.Title != "Fix the backtrack of list events" {
		t.Errorf("Expected the merged PR into release/v2026.21, got %+v", pr)
	}
	if pr.Merge == nil || pr.Merge.Hash != "bad7b945bf0eb5ce0a4a1669c1e17b385c5ab332" ||
		!pr.Merge.At.Equal(time.Date(2026, 11, 27, 10, 38, 12, 0, time.UTC)) {
		t.Errorf("Expected the merge commit's full hash and time, got %+v", pr.Merge)
	}
	basic := "Basic " + base64.StdEncoding.EncodeToString([]byte("dev@acme.test:bb-secret"))
	if f.auth[0] != basic {
		t.Errorf("Expected Basic auth with the email, got %q", f.auth[0])
	}
}

func TestBitbucketPRCommitsLeaveOutTheMergeCommitAndFollowThePages(t *testing.T) {
	fg, f := bitbucketForge(t, mergedBitbucketPR, forge.Config{BitbucketToken: "bb-access"})
	commits, err := fg.PRCommits(context.Background(), 268)
	if err != nil {
		t.Fatal(err)
	}
	if len(commits) != 1 || commits[0].Hash != "7d4fb0d43b452612b8010a4510c6cfa8ca208e46" ||
		commits[0].Subject != "Fix the backtrack of list events" ||
		!commits[0].At.Equal(time.Date(2026, 11, 27, 9, 56, 43, 0, time.UTC)) {
		t.Errorf("Expected only the PR's own commit, got %+v", commits)
	}
	if f.auth[0] != "Bearer bb-access" {
		t.Errorf("Expected Bearer auth with no email, got %q", f.auth[0])
	}
}

func TestBitbucketCommitsAfterExcludeTheMergeAndComeOldestFirst(t *testing.T) {
	merge := "bad7b945bf0eb5ce0a4a1669c1e17b385c5ab332"
	fg, _ := bitbucketForge(t, map[string]string{
		// Bitbucket gives newest first. bbbb is from a branch merged into
		// cccc, so it comes after cccc, with its older date.
		bitbucketRepo + "/commits/release%2Fv2026.21?exclude=" + merge + "&pagelen=100": `{"pagelen":2,"values":[
			{"hash":"dddd","date":"2026-11-30T13:11:30+00:00","message":"Fourth\n","parents":[{"hash":"cccc"}]},
			{"hash":"cccc","date":"2026-11-28T10:00:00+00:00","message":"Third\n","parents":[{"hash":"aaaa"},{"hash":"bbbb"}]}],
			"next":"{base}/repositories/acme/shop/commits/release%2Fv2026.21?exclude=` + merge + `&pagelen=100&page=2"}`,
		bitbucketRepo + "/commits/release%2Fv2026.21?exclude=" + merge + "&pagelen=100&page=2": `{"pagelen":2,"values":[
			{"hash":"bbbb","date":"2026-11-20T09:00:00+00:00","message":"Second\n","parents":[{"hash":"0000"}]},
			{"hash":"aaaa","date":"2026-11-27T10:40:00+00:00","message":"First\n","parents":[{"hash":"` + merge + `"}]}]}`,
	}, forge.Config{})
	commits, err := fg.CommitsAfter(context.Background(), "release/v2026.21", merge, 30)
	if err != nil {
		t.Fatal(err)
	}
	if got := hashes(commits); got != "aaaa bbbb cccc dddd" || commits[0].Parents[0] != merge {
		t.Errorf("Expected aaaa bbbb cccc dddd, oldest first, got %s", got)
	}
	// With more than max, the newest max are not the commits after the
	// merge, so they are an error.
	_, err = fg.CommitsAfter(context.Background(), "release/v2026.21", merge, 3)
	if err == nil || !strings.Contains(err.Error(), "release/v2026.21 has more than 3 commits after the merge commit") {
		t.Errorf("Expected an error for more than 3 commits, got %v", err)
	}
}

func TestGitHubCommitsAfterReadTheCompareOfTheMergeWithTheBranch(t *testing.T) {
	merge := "0b1d792bc7d8da083204213b349fbe474cae3123"
	fg, _ := gitHubForge(t, map[string]string{
		gitHubRepo + "/compare/" + merge + "...release%2Fv2?per_page=250": `{"status":"ahead","ahead_by":3,"commits":[
			{"sha":"aaaa","commit":{"message":"One","committer":{"date":"2026-11-30T21:00:00Z"}},"parents":[{"sha":"` + merge + `"}]},
			{"sha":"bbbb","commit":{"message":"Two\n\nBody","committer":{"date":"2026-11-30T22:00:00Z"}},"parents":[{"sha":"aaaa"}]},
			{"sha":"cccc","commit":{"message":"Three","committer":{"date":"2026-11-30T23:00:00Z"}},"parents":[{"sha":"bbbb"}]}]}`,
	})
	commits, err := fg.CommitsAfter(context.Background(), "release/v2", merge, 250)
	if err != nil {
		t.Fatal(err)
	}
	if got := hashes(commits); got != "aaaa bbbb cccc" || commits[1].Subject != "Two" || commits[0].Parents[0] != merge {
		t.Errorf("Expected aaaa bbbb cccc, oldest first, got %s", got)
	}
	commits, _ = fg.CommitsAfter(context.Background(), "release/v2", merge, 2)
	if got := hashes(commits); got != "aaaa bbbb" {
		t.Errorf("Expected the oldest 2, got %s", got)
	}
}

func hashes(commits []forge.Commit) string {
	var out []string
	for _, c := range commits {
		out = append(out, c.Hash)
	}
	return strings.Join(out, " ")
}

func checkList(checks []forge.Check) string {
	var out []string
	for _, c := range checks {
		out = append(out, c.Name+"="+c.State.String())
	}
	return strings.Join(out, " ")
}

func TestBitbucketChecksMapTheBuildStatuses(t *testing.T) {
	fg, _ := bitbucketForge(t, map[string]string{
		bitbucketRepo + "/commit/aaaa/statuses?pagelen=100": `{"pagelen":10,"size":4,"page":1,"values":[
			{"type":"build","key":"build","name":"Build","state":"SUCCESSFUL","url":"https://ci.acme.test/1"},
			{"type":"build","key":"test","name":"Test","state":"FAILED","url":"https://ci.acme.test/2"},
			{"type":"build","key":"deploy","name":"","state":"INPROGRESS","url":"https://ci.acme.test/3"},
			{"type":"build","key":"lint","name":"Lint","state":"STOPPED","url":"https://ci.acme.test/4"}]}`,
	}, forge.Config{})
	checks, err := fg.Checks(context.Background(), "aaaa")
	if err != nil {
		t.Fatal(err)
	}
	if got := checkList(checks); got != "Build=green Test=red deploy=running" {
		t.Errorf("Expected Build green, Test red, deploy running and Lint dropped, got %s", got)
	}
}

func TestBitbucket403NamesTheCallTheStatusAndTheRequiredScope(t *testing.T) {
	f := map[string]string{
		bitbucketRepo + "/commit/aaaa/statuses?pagelen=100": `{"type":"error","error":{"message":"Your credentials lack one or more required privilege scopes.",
			"detail":{"granted":["read:account"],"required":["read:repository:bitbucket"]}}}`,
	}
	fg, fake := bitbucketForge(t, f, forge.Config{BitbucketToken: "bb-secret"})
	fake.status[bitbucketRepo+"/commit/aaaa/statuses?pagelen=100"] = 403
	_, err := fg.Checks(context.Background(), "aaaa")
	var status *forge.StatusError
	if !errors.As(err, &status) || status.Status != 403 {
		t.Fatalf("Expected a 403 StatusError, got %v", err)
	}
	text := err.Error()
	if !strings.Contains(text, "read the checks of aaaa") || !strings.Contains(text, "403") ||
		!strings.Contains(text, "read:repository:bitbucket") || strings.Contains(text, "privilege") || strings.Contains(text, "bb-secret") {
		t.Errorf("Expected the call, 403 and the scope, and no body or token, got %q", text)
	}
}

const gitHubRepo = "/repos/acme/shop"

func gitHubForge(t *testing.T, answers map[string]string) (forge.Forge, *fakeForge) {
	t.Helper()
	f := newFakeForge(t, answers)
	fg, prefix, err := forge.ForRemote("https://github.com/acme/shop.git", forge.Config{GitHubAPI: f.server.URL,
		GitHubToken: func() string { return "gh-secret" }})
	if err != nil || prefix != "https://github.com/acme/shop/pull/" {
		t.Fatal(prefix, err)
	}
	return fg, f
}

func TestGitHubPRAndItsCommitsNewestFirst(t *testing.T) {
	fg, f := gitHubForge(t, map[string]string{
		gitHubRepo + "/pulls/37": `{"number":37,"state":"closed","title":"Page the Evidence files",
			"html_url":"https://github.com/acme/shop/pull/37","created_at":"2026-11-30T18:38:19Z",
			"merged_at":"2026-11-30T19:12:27Z","merge_commit_sha":"a0644b7fb395f6072e4ecf3a2f49d11b5b5d9304",
			"head":{"ref":"feature/evidence","sha":"ebaf4e894dc3371102a5d5aed24d72744e9ef035"},"base":{"ref":"main","sha":"4299fe5b"}}`,
		gitHubRepo + "/pulls/37/commits?per_page=100":           `[{"sha":"1111","commit":{"message":"One\n\nBody","committer":{"date":"2026-11-30T18:00:00Z"}},"parents":[{"sha":"0000"}]}]`,
		"Link " + gitHubRepo + "/pulls/37/commits?per_page=100": `<{base}/repos/acme/shop/pulls/37/commits?per_page=100&page=2>; rel="next", <{base}/repos/acme/shop/pulls/37/commits?per_page=100&page=2>; rel="last"`,
		gitHubRepo + "/pulls/37/commits?per_page=100&page=2":    `[{"sha":"ebaf4e894dc3371102a5d5aed24d72744e9ef035","commit":{"message":"Two","committer":{"date":"2026-11-30T19:00:00Z"}},"parents":[{"sha":"1111"}]}]`,
	})
	pr, err := fg.PR(context.Background(), 37)
	if err != nil {
		t.Fatal(err)
	}
	if pr.State != "merged" || pr.Base != "main" || pr.Merge == nil || pr.Merge.Hash != "a0644b7fb395f6072e4ecf3a2f49d11b5b5d9304" ||
		!pr.Merge.At.Equal(time.Date(2026, 11, 30, 19, 12, 27, 0, time.UTC)) {
		t.Errorf("Expected PR 37 merged into main, got %+v %+v", pr, pr.Merge)
	}
	commits, err := fg.PRCommits(context.Background(), 37)
	if err != nil {
		t.Fatal(err)
	}
	if got := hashes(commits); got != "ebaf4e894dc3371102a5d5aed24d72744e9ef035 1111" || commits[1].Subject != "One" {
		t.Errorf("Expected both pages, newest first, got %s", got)
	}
	if f.auth[0] != "Bearer gh-secret" {
		t.Errorf("Expected the GitHub token as Bearer, got %q", f.auth[0])
	}
}

func TestGitHubChecksAreTheCheckRunsAndTheStatuses(t *testing.T) {
	fg, _ := gitHubForge(t, map[string]string{
		gitHubRepo + "/commits/f5aa/check-runs?per_page=100": `{"total_count":8,"check_runs":[
			{"name":"Go","status":"completed","conclusion":"success","html_url":"https://github.com/acme/shop/runs/1"},
			{"name":"Lint","status":"completed","conclusion":"neutral"},
			{"name":"Docs","status":"completed","conclusion":"skipped"},
			{"name":"CLI","status":"completed","conclusion":"failure","html_url":"https://github.com/acme/shop/runs/2"},
			{"name":"Slow","status":"completed","conclusion":"timed_out"},
			{"name":"Old","status":"completed","conclusion":"cancelled"},
			{"name":"Stale","status":"completed","conclusion":"stale"},
			{"name":"Playwright","status":"in_progress","conclusion":null}]}`,
		gitHubRepo + "/commits/f5aa/status?per_page=100": `{"state":"failure","statuses":[
			{"context":"ci/external","state":"error","target_url":"https://ci.acme.test/9"},
			{"context":"ci/deploy","state":"pending","target_url":""}]}`,
	})
	checks, err := fg.Checks(context.Background(), "f5aa")
	if err != nil {
		t.Fatal(err)
	}
	want := "Go=green Lint=green Docs=green CLI=red Slow=red Playwright=running ci/external=red ci/deploy=running"
	if got := checkList(checks); got != want {
		t.Errorf("Expected %s, got %s", want, got)
	}
}

func TestGitHubCombinedStatusWithNoStatusesGivesNoCheck(t *testing.T) {
	fg, _ := gitHubForge(t, map[string]string{
		gitHubRepo + "/commits/abcd/check-runs?per_page=100": `{"total_count":0,"check_runs":[]}`,
		gitHubRepo + "/commits/abcd/status?per_page=100":     `{"state":"pending","statuses":[],"total_count":0}`,
	})
	checks, err := fg.Checks(context.Background(), "abcd")
	if err != nil || len(checks) != 0 {
		t.Errorf("Expected no check, got %+v, %v", checks, err)
	}
}

func TestANextPageOnAnotherHostIsAnError(t *testing.T) {
	fg, f := bitbucketForge(t, map[string]string{
		bitbucketRepo + "/pullrequests/9/commits?pagelen=100": `{"values":[],"next":"https://elsewhere.test/steal"}`,
		bitbucketRepo + "/pullrequests/9":                     `{"state":"OPEN","title":"x"}`,
	}, forge.Config{BitbucketToken: "bb-secret"})
	_, err := fg.PRCommits(context.Background(), 9)
	if err == nil || !strings.Contains(err.Error(), "not on") {
		t.Errorf("Expected an error for a page on another host, got %v", err)
	}
	if len(f.auth) != 2 {
		t.Errorf("Expected no request to the other host, got %d requests", len(f.auth))
	}
}

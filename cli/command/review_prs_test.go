package command_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/solidtrace/cli/forge"
	"github.com/solidtrace/cli/internal/fake"
)

// sha is a full hash that starts with name, so that its 12 characters in
// the text output show the name.
func sha(name string) string {
	return name + strings.Repeat("0", 40-len(name))
}

// gitHubCommitJSON is a commit as GitHub's commit lists give it.
func gitHubCommitJSON(name, at, message string, parents ...string) string {
	var ps []string
	for _, p := range parents {
		ps = append(ps, fmt.Sprintf(`{"sha":%q}`, sha(p)))
	}
	text, _ := json.Marshal(message)
	return fmt.Sprintf(`{"sha":%q,"commit":{"message":%s,"committer":{"date":%q}},"parents":[%s]}`,
		sha(name), text, at, strings.Join(ps, ","))
}

func gitHubPRJSON(number int, title, state, base, mergedAt, merge string) string {
	merged := "null"
	if mergedAt != "" {
		merged = fmt.Sprintf("%q", mergedAt)
	}
	return fmt.Sprintf(`{"number":%d,"title":%q,"state":%q,"html_url":"https://github.com/acme/shop/pull/%d",
		"created_at":"2026-11-08T09:00:00Z","merged_at":%s,"merge_commit_sha":%q,
		"head":{"sha":"ffff"},"base":{"ref":%q}}`, number, title, state, number, merged, sha(merge), base)
}

func checkRunsJSON(runs ...string) string {
	return `{"total_count":` + fmt.Sprint(len(runs)) + `,"check_runs":[` + strings.Join(runs, ",") + `]}`
}

func checkRun(name, status, conclusion string) string {
	return fmt.Sprintf(`{"name":%q,"status":%q,"conclusion":%q,"html_url":"https://github.com/acme/shop/runs/%s"}`,
		name, status, conclusion, name)
}

// shopOnGitHub is a fake GitHub API of github.com/acme/shop. It answers
// by path; a path that it does not have gets 404, and a path of refuse
// gets 403.
func shopOnGitHub(t *testing.T) *httptest.Server {
	repo := "/repos/acme/shop"
	noChecks := checkRunsJSON()
	answers := map[string]string{
		// PR 7: merged as m7, reviewed at c2, with c3 and c4 after it.
		repo + "/pulls/7": gitHubPRJSON(7, "Fix the cart", "closed", "main", "2026-11-10T10:00:00Z", "m7"),
		repo + "/pulls/7/commits": "[" + strings.Join([]string{
			gitHubCommitJSON("c1", "2026-11-09T11:00:00Z", "Start the cart fix", "b0"),
			gitHubCommitJSON("c2", "2026-11-09T13:00:00Z", "Fix the cart", "c1"),
			gitHubCommitJSON("c3", "2026-11-09T15:00:00Z", "Change the cache key\n\nBody", "c2"),
			gitHubCommitJSON("c4", "2026-11-09T16:00:00Z", "Fix the test", "c3"),
		}, ",") + "]",
		// PR 8: open, with a record of an older CLI that has no head.
		repo + "/pulls/8": gitHubPRJSON(8, "Add the coupon", "open", "main", "", ""),
		repo + "/pulls/8/commits": "[" + gitHubCommitJSON("g1", "2026-11-10T08:00:00Z", "Add the coupon", "b0") + "," +
			gitHubCommitJSON("g2", "2026-11-10T09:30:00Z", "Check the coupon's date", "g1") + "]",
		// PR 9: open and rebased, so the reviewed head r0 is gone.
		repo + "/pulls/9": gitHubPRJSON(9, "Move the tax", "open", "main", "", ""),
		repo + "/pulls/9/commits": "[" + gitHubCommitJSON("r1", "2026-11-10T08:30:00Z", "Move the tax", "b0") + "," +
			gitHubCommitJSON("r2", "2026-11-10T09:10:00Z", "Round the tax", "r1") + "]",
		// PR 10: merged as m10, with no CI status after it.
		repo + "/pulls/10":         gitHubPRJSON(10, "Rename the order", "closed", "main", "2026-11-11T10:00:00Z", "m10"),
		repo + "/pulls/10/commits": "[" + gitHubCommitJSON("d1", "2026-11-11T09:00:00Z", "Rename the order", "b0") + "]",
		// PR 11: merged into release as m11, whose checks GitHub refuses.
		repo + "/pulls/11":         gitHubPRJSON(11, "Drop the cookie", "closed", "release", "2026-11-12T10:00:00Z", "m11"),
		repo + "/pulls/11/commits": "[" + gitHubCommitJSON("e1", "2026-11-12T09:00:00Z", "Drop the cookie", "b0") + "]",
		repo + "/commits?sha=release": "[" + gitHubCommitJSON("m11", "2026-11-12T10:00:00Z", "Merge PR 11", "v9", "e1") + "," +
			gitHubCommitJSON("v9", "2026-11-05T10:00:00Z", "Release 9", "b0") + "]",
		// main, newest first. f1 is a commit of a branch that does not
		// hold m7, so its red check does not count.
		repo + "/commits?sha=main": "[" + strings.Join([]string{
			gitHubCommitJSON("x5", "2026-11-11T12:00:00Z", "Five", "x4"),
			gitHubCommitJSON("x4", "2026-11-11T11:00:00Z", "Four", "m10"),
			gitHubCommitJSON("m10", "2026-11-11T10:00:00Z", "Merge PR 10", "x3", "d1"),
			gitHubCommitJSON("x3", "2026-11-10T14:00:00Z", "Three", "x2"),
			gitHubCommitJSON("x2", "2026-11-10T13:00:00Z", "Two", "x1"),
			gitHubCommitJSON("x1", "2026-11-10T12:00:00Z", "One", "m7"),
			gitHubCommitJSON("f1", "2026-11-10T11:00:00Z", "Feature", "b0"),
			gitHubCommitJSON("m7", "2026-11-10T10:00:00Z", "Merge PR 7", "b0", "c4"),
		}, ",") + "]",
		repo + "/commits/" + sha("m7") + "/check-runs": checkRunsJSON(checkRun("Go", "completed", "success"),
			checkRun("CLI", "completed", "failure"), checkRun("Old", "completed", "cancelled")),
		repo + "/commits/" + sha("f1") + "/check-runs": checkRunsJSON(checkRun("Feature", "completed", "failure")),
		repo + "/commits/" + sha("x2") + "/check-runs": checkRunsJSON(checkRun("Go", "completed", "success"),
			checkRun("CLI", "in_progress", "")),
		repo + "/commits/" + sha("x3") + "/check-runs": checkRunsJSON(checkRun("Go", "completed", "success"),
			checkRun("CLI", "completed", "success")),
	}
	refuse := map[string]bool{repo + "/commits/" + sha("m11") + "/check-runs": true}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer gh-secret" {
			w.WriteHeader(401)
			return
		}
		if refuse[r.URL.Path] {
			w.WriteHeader(403)
			fmt.Fprint(w, `{"message":"Resource not accessible by integration"}`)
			return
		}
		key := r.URL.Path
		if key == repo+"/commits" {
			key += "?sha=" + r.URL.Query().Get("sha")
		}
		body, ok := answers[key]
		switch {
		case ok:
		case strings.HasSuffix(r.URL.Path, "/check-runs"):
			body = noChecks
		case strings.HasSuffix(r.URL.Path, "/status"):
			body = `{"state":"pending","statuses":[]}`
		default:
			w.WriteHeader(404)
			return
		}
		fmt.Fprint(w, body)
	}))
	t.Cleanup(server.Close)
	return server
}

func reviewJSON(start string, head string) map[string]any {
	review := map[string]any{"run": 1, "start": start, "head": nil}
	if head != "" {
		review["head"] = sha(head)
	}
	return review
}

func shopRecord(number, round int, storedAt string, reviews ...map[string]any) map[string]any {
	pr := fmt.Sprintf("https://github.com/acme/shop/pull/%d", number)
	return map[string]any{"pr": pr, "title": "Record title", "round": round, "stored_at": storedAt,
		"findings": 7, "fixed": 5, "missed": 1, "confirmations_not_given": 4,
		"record": map[string]any{"version": 2, "pr": pr, "round": round, "reviews": reviews}}
}

// shopWorld is a signed-in machine in a checkout of github.com/acme/shop,
// with the fake GitHub, and the Review records of PRs 7 to 13 on the
// server.
func shopWorld(t *testing.T) *world {
	t.Helper()
	w := newWorld(t, acme)
	w.signIn()
	w.stdout, w.stderr = &syncBuffer{}, &syncBuffer{}
	w.cwd = t.TempDir()
	git(t, w.cwd, "init", "-q")
	git(t, w.cwd, "remote", "add", "origin", "git@github.com:acme/shop.git")
	w.forges = forge.Config{GitHubAPI: shopOnGitHub(t).URL, GitHubToken: func() string { return "gh-secret" }}
	w.agent.Set(func(a *fake.AgentAPI) {
		a.ReviewRecords = []map[string]any{
			shopRecord(7, 2, "2026-11-09T17:00:00Z", reviewJSON("2026-11-09T12:00:00Z", "c1"),
				reviewJSON("2026-11-09T14:00:00Z", "c2"), reviewJSON("2026-11-09T14:30:00Z", "")),
			shopRecord(8, 1, "2026-11-10T09:00:00Z", reviewJSON("2026-11-10T08:30:00Z", "")),
			shopRecord(9, 1, "2026-11-10T09:00:00Z", reviewJSON("2026-11-10T08:40:00Z", "r0")),
			shopRecord(10, 1, "2026-11-11T09:30:00Z", reviewJSON("2026-11-11T09:10:00Z", "d1")),
			shopRecord(11, 1, "2026-11-12T09:30:00Z", reviewJSON("2026-11-12T09:10:00Z", "e1")),
			// GitHub has no PR 12.
			shopRecord(12, 1, "2026-11-12T09:30:00Z"),
			// Older than 30 days on the machine's clock (2026-11-14).
			shopRecord(13, 1, "2026-10-01T09:00:00Z"),
			{"pr": "https://github.com/acme/other/pull/1", "round": 1, "stored_at": "2026-11-12T09:30:00Z"},
		}
	})
	return w
}

func (w *world) recordLinkOf(number int) string {
	return w.oauth.URL() + "/acme/review_records/record?key=" +
		url.QueryEscape(fmt.Sprintf("https://github.com/acme/shop/pull/%d", number))
}

func TestReviewPRsShowsWhatHappenedToEachPRAfterItsLastReview(t *testing.T) {
	w := shopWorld(t)
	if code := w.run("review", "prs"); code != 1 {
		t.Fatalf("Expected exit 1 for PR 12, got %d\nstderr: %s", code, w.stderr)
	}
	want := `github.com/acme/shop: 6 PRs with a Review record in the last 30 days

PR 7 · Fix the cart · merged
  Review record: round 2, 7 findings, 5 fixed, 1 missed, 4 confirmations not given
    ` + w.recordLinkOf(7) + `
  Merged into main as m70000000000 on 2026-11-10 10:00 UTC
  After the last review: 2 commits that no review saw
    c30000000000 2026-11-09 15:00 UTC Change the cache key
    c40000000000 2026-11-09 16:00 UTC Fix the test
  CI on main after the merge: red at m70000000000 on 2026-11-10 10:00 UTC: CLI
    Green again at x30000000000 on 2026-11-10 14:00 UTC

PR 8 · Add the coupon · open
  Review record: round 1, 7 findings, 5 fixed, 1 missed, 4 confirmations not given
    ` + w.recordLinkOf(8) + `
  After the last review: 1 commit that no review saw (by time: the Review record has no reviewed head)
    g20000000000 2026-11-10 09:30 UTC Check the coupon's date

PR 9 · Move the tax · open
  Review record: round 1, 7 findings, 5 fixed, 1 missed, 4 confirmations not given
    ` + w.recordLinkOf(9) + `
  After the last review: 1 commit that no review saw (by time: the PR no longer has the reviewed head, after a rebase or a force-push)
    r20000000000 2026-11-10 09:10 UTC Round the tax

PR 10 · Rename the order · merged
  Review record: round 1, 7 findings, 5 fixed, 1 missed, 4 confirmations not given
    ` + w.recordLinkOf(10) + `
  Merged into main as m10000000000 on 2026-11-11 10:00 UTC
  After the last review: no new commits
  CI on main after the merge: no CI status

PR 11 · Drop the cookie · merged
  Review record: round 1, 7 findings, 5 fixed, 1 missed, 4 confirmations not given
    ` + w.recordLinkOf(11) + `
  Merged into release as m11000000000 on 2026-11-12 10:00 UTC
  After the last review: no new commits
  CI on release after the merge: unknown: read the checks of m11000000000: GitHub answered 403 (the token cannot read this: set GH_TOKEN, or sign in with gh auth login)

PR 12 · Record title
  Review record: round 1, 7 findings, 5 fixed, 1 missed, 4 confirmations not given
    ` + w.recordLinkOf(12) + `
  Error: read PR 12: GitHub answered 404 (not found, or the token cannot read the repository: set GH_TOKEN, or sign in with gh auth login)
`
	if got := w.stdout.String(); got != want {
		t.Errorf("Expected\n%s\ngot\n%s", want, got)
	}
	if strings.Contains(w.stdout.String()+w.stderr.String(), "gh-secret") {
		t.Error("Expected no token in the output")
	}
}

func TestReviewPRsJSONGivesTheSameFacts(t *testing.T) {
	w := shopWorld(t)
	if code := w.run("review", "prs", "--json", "--days", "3"); code != 1 {
		t.Fatalf("Expected exit 1 for PR 12, got %d\nstderr: %s", code, w.stderr)
	}
	var got []struct {
		PR     string `json:"pr"`
		Number int    `json:"number"`
		State  string `json:"state"`
		Base   string `json:"base"`
		Merge  *struct {
			Commit string `json:"commit"`
		} `json:"merge"`
		Record struct {
			Round            int     `json:"round"`
			Link             string  `json:"link"`
			LastReviewedHead *string `json:"last_reviewed_head"`
		} `json:"record"`
		AfterReview *struct {
			By               string `json:"by"`
			ReviewedHeadInPR *bool  `json:"reviewed_head_in_pr"`
			Commits          []struct {
				Commit string `json:"commit"`
			} `json:"commits"`
		} `json:"after_review"`
		CI *struct {
			Result string `json:"result"`
			Branch string `json:"branch"`
			At     *struct {
				Commit string `json:"commit"`
			} `json:"at"`
			Checks []struct {
				Name, URL, State string
			} `json:"checks"`
			GreenAgainAt *struct {
				Commit string `json:"commit"`
			} `json:"green_again_at"`
			Reason string `json:"reason"`
		} `json:"ci"`
		Error string `json:"error"`
	}
	if err := json.Unmarshal([]byte(w.stdout.String()), &got); err != nil {
		t.Fatalf("Expected one JSON array, got %v\n%s", err, w.stdout)
	}
	// --days 3 from 2026-11-14 10:00 keeps the records from 2026-11-11 10:00.
	var prs []int
	for _, p := range got {
		prs = append(prs, p.Number)
	}
	if fmt.Sprint(prs) != "[11 12]" {
		t.Fatalf("Expected PRs 11 and 12 in the last 3 days, got %v", prs)
	}
	pr11, pr12 := got[0], got[1]
	if pr11.State != "merged" || pr11.Base != "release" || pr11.Merge == nil || pr11.Merge.Commit != sha("m11") ||
		pr11.Record.Link != w.recordLinkOf(11) || pr11.Record.LastReviewedHead == nil || *pr11.Record.LastReviewedHead != sha("e1") {
		t.Errorf("Expected PR 11 merged as m11 with its record, got %s", w.stdout)
	}
	if a := pr11.AfterReview; a == nil || a.By != "head" || a.ReviewedHeadInPR == nil || !*a.ReviewedHeadInPR || len(a.Commits) != 0 {
		t.Errorf("Expected no commit after the reviewed head, got %+v", pr11.AfterReview)
	}
	if ci := pr11.CI; ci == nil || ci.Result != "unknown" || !strings.Contains(ci.Reason, "403") || ci.At != nil {
		t.Errorf("Expected unknown CI with the 403, got %+v", pr11.CI)
	}
	if pr12.Error == "" || pr12.AfterReview != nil || pr12.CI != nil || pr12.Record.Round != 1 {
		t.Errorf("Expected PR 12 with an error and its record only, got %+v", pr12)
	}

	w.stdout = &syncBuffer{}
	w.run("review", "prs", "--json", "--days", "6")
	if err := json.Unmarshal([]byte(w.stdout.String()), &got); err != nil {
		t.Fatal(err)
	}
	pr7 := got[0]
	ci := pr7.CI
	if pr7.Number != 7 || ci == nil || ci.Result != "red" || ci.At.Commit != sha("m7") || ci.GreenAgainAt == nil ||
		ci.GreenAgainAt.Commit != sha("x3") || len(ci.Checks) != 1 || ci.Checks[0].Name != "CLI" || ci.Checks[0].State != "red" ||
		ci.Checks[0].URL != "https://github.com/acme/shop/runs/CLI" {
		t.Errorf("Expected PR 7 red at m7 with CLI, and green again at x3, got %+v", ci)
	}
	if a := pr7.AfterReview; a.By != "head" || len(a.Commits) != 2 || a.Commits[0].Commit != sha("c3") {
		t.Errorf("Expected c3 and c4 after the reviewed head, got %+v", a)
	}
}

func TestReviewPRsSaysThatAnOlderServerMustBeUpgraded(t *testing.T) {
	w := shopWorld(t)
	w.agent.Set(func(a *fake.AgentAPI) { a.NoReviewRecords = true })
	if code := w.run("review", "prs"); code != 1 {
		t.Fatalf("Expected exit 1, got %d", code)
	}
	if !strings.Contains(w.stderr.String(), "the SolidTrace server is older than this command") {
		t.Errorf("Expected the upgrade text, got %q", w.stderr)
	}
}

func TestReviewPRsNeedsASignIn(t *testing.T) {
	w := newWorld(t, acme)
	w.cwd = t.TempDir()
	if code := w.run("review", "prs"); code != 1 || !strings.Contains(w.stderr.String(), "not signed in") {
		t.Errorf("Expected exit 1 that says not signed in, got %d: %q", code, w.stderr)
	}
}

func TestReviewPRsRefusesARemoteOnAnotherForge(t *testing.T) {
	w := shopWorld(t)
	git(t, w.cwd, "remote", "set-url", "origin", "git@gitlab.com:acme/shop.git")
	if code := w.run("review", "prs"); code != 1 || !strings.Contains(w.stderr.String(), "github.com and bitbucket.org") {
		t.Errorf("Expected exit 1 that names the known forges, got %d: %q", code, w.stderr)
	}
}

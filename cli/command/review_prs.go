package command

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/solidtrace/cli/agentapi"
	"github.com/solidtrace/cli/capture"
	"github.com/solidtrace/cli/credentials"
	"github.com/solidtrace/cli/forge"
)

// The read of the target branch's commits, to find the merge commit's
// line: at most branchCommitsLimit commits, from branchCommitsMargin before
// the merge. The merge commit's own date can be before the time of the
// merge: GitHub dated one merge commit 1 s before its merged_at, and a
// merge that was made on a machine and pushed later is older still.
const (
	branchCommitsLimit  = 500
	branchCommitsMargin = 24 * time.Hour
)

// reviewPRs shows what happened to each PR of the current repository that
// has a Review record, after its last review: the merge, the commits that
// no review saw, and the CI of the target branch after the merge. It reads
// the forge on this machine, and stores nothing.
func reviewPRs(ctx context.Context, args []string, env Env) int {
	flags := flag.NewFlagSet("review prs", flag.ContinueOnError)
	flags.SetOutput(env.Stderr)
	days := flags.Int("days", 30, "show the PRs whose newest round is from the last N days")
	asJSON := flags.Bool("json", false, "print one JSON array, with one object for each PR")
	flags.Usage = func() {
		fmt.Fprintln(env.Stderr, "Usage: solidtrace review prs [--days N] [--json]\n\n"+
			"Show what happened to each PR of this repository that has a Review record, after its last review.")
		flags.PrintDefaults()
	}
	positional, ok := parseInterspersed(flags, args)
	if !ok {
		return 2
	}
	if len(positional) > 0 || *days < 1 {
		flags.Usage()
		return 2
	}
	fail := func(format string, a ...any) int {
		fmt.Fprintf(env.Stderr, "solidtrace review prs: "+format+"\n", a...)
		return 1
	}

	source := env.Source()
	creds, err := source.Credentials()
	if err != nil {
		return fail("%v", err)
	}
	remote, err := gitOutput(ctx, env.Dir, "remote", "get-url", "origin")
	if err != nil {
		return fail("find the repository: %v", err)
	}
	cfg := env.Forges
	if cfg.HTTP == nil {
		cfg.HTTP = env.HTTP
	}
	fg, prefix, err := forge.ForRemote(remote, cfg)
	if err != nil {
		return fail("%v", err)
	}
	api := &agentapi.Client{IngestURL: creds.IngestURL, HTTP: env.HTTP, Tokens: source, Version: env.Version, Warnings: env.Stderr}
	answer, err := api.ReviewRecords(ctx, prefix)
	if apiErr := (*agentapi.Error)(nil); errors.As(err, &apiErr) && apiErr.Status == http.StatusNotFound {
		return fail("the SolidTrace server is older than this command. Upgrade the server to use it.")
	}
	if err != nil {
		return fail("read the Review records: %v", err)
	}

	since := env.Now().Add(-time.Duration(*days) * 24 * time.Hour)
	results := []prResult{}
	failed := false
	for _, r := range answer.ReviewRecords {
		if r.StoredAt.Before(since) {
			continue
		}
		result := prFacts(ctx, fg, prefix, creds, r)
		failed = failed || result.Error != ""
		results = append(results, result)
	}
	if *asJSON {
		if code := printJSON(env, "review prs", results); code != 0 {
			return code
		}
	} else {
		name, _ := capture.Normalise(remote)
		printPRs(env, name, *days, answer.More, results)
	}
	if failed {
		return 1
	}
	return 0
}

type (
	// prResult is what review prs gives of one PR. --json prints it.
	prResult struct {
		PR          string           `json:"pr"`
		Number      int              `json:"number"`
		Title       string           `json:"title"`
		State       string           `json:"state"`
		Base        string           `json:"base"`
		Merge       *commitResult    `json:"merge"`
		Record      recordResult     `json:"record"`
		AfterReview *afterReviewJSON `json:"after_review"`
		// CI is null for a PR that is not merged.
		CI    *ciResult `json:"ci"`
		Error string    `json:"error,omitempty"`
	}
	commitResult struct {
		Commit  string    `json:"commit"`
		At      time.Time `json:"at"`
		Subject string    `json:"subject,omitempty"`
	}
	recordResult struct {
		Round                 int       `json:"round"`
		StoredAt              time.Time `json:"stored_at"`
		Findings              int       `json:"findings"`
		Fixed                 int       `json:"fixed"`
		Missed                int       `json:"missed"`
		ConfirmationsNotGiven int       `json:"confirmations_not_given"`
		Link                  string    `json:"link"`
		// LastReviewedHead is null for a record of an older CLI.
		LastReviewedHead *string `json:"last_reviewed_head"`
	}
	afterReviewJSON struct {
		By               string         `json:"by"`
		ReviewedHeadInPR *bool          `json:"reviewed_head_in_pr"`
		Commits          []commitResult `json:"commits"`
	}
	ciResult struct {
		Result string `json:"result"`
		Branch string `json:"branch"`
		// At is the commit of the result.
		At           *commitResult `json:"at"`
		Checks       []checkResult `json:"checks"`
		GreenAgainAt *commitResult `json:"green_again_at"`
		Reason       string        `json:"reason,omitempty"`
	}
	checkResult struct {
		Name  string `json:"name"`
		URL   string `json:"url"`
		State string `json:"state"`
	}
)

func commitResultOf(c *forge.Commit) *commitResult {
	if c == nil {
		return nil
	}
	return &commitResult{Commit: c.Hash, At: c.At.UTC(), Subject: c.Subject}
}

// prFacts asks the forge about the PR of one Review record, and joins the
// answers with the record.
func prFacts(ctx context.Context, fg forge.Forge, prefix string, creds credentials.Credentials, r agentapi.ReviewRecord) prResult {
	result := prResult{PR: r.PR, Title: r.Title, Record: recordResult{Round: r.Round, StoredAt: r.StoredAt.UTC(),
		Findings: r.Findings, Fixed: r.Fixed, Missed: r.Missed, ConfirmationsNotGiven: r.ConfirmationsNotGiven,
		Link: recordPage(creds, r.PR)}}
	reviews := reviewsOf(r.Record)
	if head := lastReviewedHead(reviews); head != "" {
		result.Record.LastReviewedHead = &head
	}
	number, err := prNumber(r.PR, prefix)
	if err != nil {
		result.Error = err.Error()
		return result
	}
	result.Number = number
	pr, err := fg.PR(ctx, number)
	if err != nil {
		result.Error = err.Error()
		return result
	}
	result.Title, result.State, result.Base, result.Merge = pr.Title, pr.State, pr.Base, commitResultOf(pr.Merge)
	commits, err := fg.PRCommits(ctx, number)
	if err != nil {
		result.Error = err.Error()
		return result
	}
	after := afterReview(commits, reviews, r.StoredAt)
	result.AfterReview = &afterReviewJSON{By: after.By, ReviewedHeadInPR: after.ReviewedHeadInPR, Commits: []commitResult{}}
	for _, c := range after.Commits {
		result.AfterReview.Commits = append(result.AfterReview.Commits, *commitResultOf(&c))
	}
	if pr.Merge == nil {
		return result
	}
	var ci ciFacts
	branch, err := fg.BranchCommitsSince(ctx, pr.Base, pr.Merge.At.Add(-branchCommitsMargin), branchCommitsLimit)
	if err != nil {
		ci = ciFacts{Result: ciUnknown, Reason: err.Error()}
	} else {
		ci = ciAfterMerge(*pr.Merge, pr.Base, branch, func(hash string) ([]forge.Check, error) { return fg.Checks(ctx, hash) })
	}
	result.CI = &ciResult{Result: ci.Result, Branch: pr.Base, At: commitResultOf(ci.At), Checks: []checkResult{},
		GreenAgainAt: commitResultOf(ci.GreenAgainAt), Reason: ci.Reason}
	for _, c := range ci.Checks {
		result.CI.Checks = append(result.CI.Checks, checkResult{Name: c.Name, URL: c.URL, State: c.State.String()})
	}
	return result
}

// prNumber is the number of the PR at url, which starts with prefix (the
// case does not matter).
func prNumber(url, prefix string) (int, error) {
	if len(url) < len(prefix) || !strings.EqualFold(url[:len(prefix)], prefix) {
		return 0, fmt.Errorf("%s is not a PR of this repository", url)
	}
	text, _, _ := strings.Cut(url[len(prefix):], "/")
	number, err := strconv.Atoi(text)
	if err != nil || number < 1 {
		return 0, fmt.Errorf("%s does not end with a PR number", url)
	}
	return number, nil
}

func utc(t time.Time) string {
	return t.UTC().Format("2006-01-02 15:04 UTC")
}

// printPRs prints the results as text, one block for each PR.
func printPRs(env Env, repository string, days int, more bool, results []prResult) {
	out := env.Stdout
	fmt.Fprintf(out, "%s: %s with a Review record in the last %d days\n", repository,
		plural(len(results), "PR", "PRs"), days)
	if more {
		fmt.Fprintln(out, "The server has more PRs with a Review record. This shows the 100 that it stored last.")
	}
	for _, r := range results {
		fmt.Fprintln(out)
		header := "PR " + strconv.Itoa(r.Number)
		if r.Number == 0 {
			header = r.PR
		}
		fmt.Fprintf(out, "%s · %s", header, r.Title)
		if r.State != "" {
			fmt.Fprintf(out, " · %s", r.State)
		}
		fmt.Fprintln(out)
		rec := r.Record
		fmt.Fprintf(out, "  Review record: round %d, %s, %d fixed, %d missed, %s not given\n", rec.Round,
			plural(rec.Findings, "finding", "findings"), rec.Fixed, rec.Missed,
			plural(rec.ConfirmationsNotGiven, "confirmation", "confirmations"))
		if rec.Link != "" {
			fmt.Fprintf(out, "    %s\n", rec.Link)
		}
		if r.Error != "" {
			fmt.Fprintf(out, "  Error: %s\n", r.Error)
			continue
		}
		if r.Merge != nil {
			fmt.Fprintf(out, "  Merged into %s as %s on %s\n", r.Base, forge.Short(r.Merge.Commit), utc(r.Merge.At))
		}
		printAfterReview(env, r.AfterReview)
		if r.CI != nil {
			printCI(env, r.CI)
		}
	}
}

func printAfterReview(env Env, after *afterReviewJSON) {
	out := env.Stdout
	note := ""
	switch {
	case after.ReviewedHeadInPR == nil:
		note = " (by time: the Review record has no reviewed head)"
	case !*after.ReviewedHeadInPR:
		note = " (by time: the PR no longer has the reviewed head, after a rebase or a force-push)"
	}
	if len(after.Commits) == 0 {
		fmt.Fprintf(out, "  After the last review: no new commits%s\n", note)
		return
	}
	fmt.Fprintf(out, "  After the last review: %s that no review saw%s\n",
		plural(len(after.Commits), "commit", "commits"), note)
	for _, c := range after.Commits {
		fmt.Fprintf(out, "    %s %s %s\n", forge.Short(c.Commit), utc(c.At), c.Subject)
	}
}

func printCI(env Env, ci *ciResult) {
	out := env.Stdout
	fmt.Fprintf(out, "  CI on %s after the merge: ", ci.Branch)
	switch ci.Result {
	case ciNone:
		fmt.Fprintln(out, "no CI status")
	case ciUnknown:
		fmt.Fprintf(out, "unknown: %s\n", ci.Reason)
	case ciGreen, ciRunning:
		fmt.Fprintf(out, "%s at %s on %s\n", ci.Result, forge.Short(ci.At.Commit), utc(ci.At.At))
	case ciRed:
		var names []string
		for _, c := range ci.Checks {
			names = append(names, c.Name)
		}
		fmt.Fprintf(out, "red at %s on %s: %s\n", forge.Short(ci.At.Commit), utc(ci.At.At), strings.Join(names, ", "))
		switch {
		case ci.GreenAgainAt != nil:
			fmt.Fprintf(out, "    Green again at %s on %s\n", forge.Short(ci.GreenAgainAt.Commit), utc(ci.GreenAgainAt.At))
		case ci.Reason != "":
			fmt.Fprintf(out, "    Green again: not found (%s)\n", ci.Reason)
		default:
			fmt.Fprintln(out, "    Not green again yet")
		}
	}
}

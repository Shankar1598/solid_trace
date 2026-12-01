package forge

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"time"
)

// gitHub reads a repository on github.com with the REST API.
type gitHub struct {
	api
	// repo is the API URL of the repository: <base>/repos/<owner>/<name>.
	repo string
}

func (g *gitHub) PR(ctx context.Context, number int) (PR, error) {
	var pr struct {
		Title          string     `json:"title"`
		HTMLURL        string     `json:"html_url"`
		State          string     `json:"state"`
		MergedAt       *time.Time `json:"merged_at"`
		MergeCommitSHA string     `json:"merge_commit_sha"`
		CreatedAt      time.Time  `json:"created_at"`
		Head           struct {
			SHA string `json:"sha"`
		} `json:"head"`
		Base struct {
			Ref string `json:"ref"`
		} `json:"base"`
	}
	if _, err := g.get(ctx, fmt.Sprintf("read PR %d", number), fmt.Sprintf("%s/pulls/%d", g.repo, number), &pr); err != nil {
		return PR{}, err
	}
	out := PR{Number: number, Title: pr.Title, URL: pr.HTMLURL, State: "open", Base: pr.Base.Ref, Head: pr.Head.SHA,
		Opened: pr.CreatedAt.UTC()}
	switch {
	case pr.MergedAt != nil:
		out.State = "merged"
		out.Merge = &Commit{Hash: pr.MergeCommitSHA, At: pr.MergedAt.UTC()}
	case pr.State == "closed":
		out.State = "closed"
	}
	return out, nil
}

// gitHubCommit is a commit as the commits calls give it.
type gitHubCommit struct {
	SHA    string `json:"sha"`
	Commit struct {
		Message   string `json:"message"`
		Committer struct {
			Date time.Time `json:"date"`
		} `json:"committer"`
	} `json:"commit"`
	Parents []struct {
		SHA string `json:"sha"`
	} `json:"parents"`
}

func (c gitHubCommit) commit() Commit {
	out := Commit{Hash: c.SHA, At: c.Commit.Committer.Date.UTC(), Subject: subject(c.Commit.Message)}
	for _, p := range c.Parents {
		out.Parents = append(out.Parents, p.SHA)
	}
	return out
}

// gitHubPages reads each page of a list from url, at most max items (0: no
// limit), and gives them in the order of the API.
func gitHubPages[T any](ctx context.Context, g *gitHub, call, url string, max int) ([]T, error) {
	var all []T
	for url != "" {
		var page []T
		header, err := g.get(ctx, call, url, &page)
		if err != nil {
			return nil, err
		}
		all = append(all, page...)
		if max > 0 && len(all) >= max {
			return all[:max], nil
		}
		url = nextLink(header.Get("Link"))
	}
	return all, nil
}

var nextLinkPattern = regexp.MustCompile(`<([^>]+)>;\s*rel="next"`)

// nextLink is the next page of a Link header, "" for none.
func nextLink(link string) string {
	if m := nextLinkPattern.FindStringSubmatch(link); m != nil {
		return m[1]
	}
	return ""
}

func (g *gitHub) PRCommits(ctx context.Context, number int) ([]Commit, error) {
	commits, err := gitHubPages[gitHubCommit](ctx, g, fmt.Sprintf("read the commits of PR %d", number),
		fmt.Sprintf("%s/pulls/%d/commits?per_page=100", g.repo, number), 0)
	if err != nil {
		return nil, err
	}
	// GitHub gives the oldest first.
	out := make([]Commit, len(commits))
	for i, c := range commits {
		out[len(commits)-1-i] = c.commit()
	}
	return out, nil
}

// CommitsAfter reads the compare of merge with branch. Its commits are the
// oldest 250 that branch has and merge does not, oldest first.
func (g *gitHub) CommitsAfter(ctx context.Context, branch, merge string, max int) ([]Commit, error) {
	var compare struct {
		Commits []gitHubCommit `json:"commits"`
	}
	if _, err := g.get(ctx, "read the commits of "+branch+" after "+Short(merge),
		fmt.Sprintf("%s/compare/%s...%s?per_page=250", g.repo, url.PathEscape(merge), url.PathEscape(branch)), &compare); err != nil {
		return nil, err
	}
	var out []Commit
	for _, c := range compare.Commits[:min(len(compare.Commits), max)] {
		out = append(out, c.commit())
	}
	return out, nil
}

func (g *gitHub) Checks(ctx context.Context, hash string) ([]Check, error) {
	call := "read the checks of " + Short(hash)
	var checks []Check
	next := fmt.Sprintf("%s/commits/%s/check-runs?per_page=100", g.repo, url.PathEscape(hash))
	for next != "" {
		var runs struct {
			CheckRuns []struct {
				Name       string `json:"name"`
				HTMLURL    string `json:"html_url"`
				Status     string `json:"status"`
				Conclusion string `json:"conclusion"`
			} `json:"check_runs"`
		}
		header, err := g.get(ctx, call, next, &runs)
		if err != nil {
			return nil, err
		}
		for _, r := range runs.CheckRuns {
			if state, ok := gitHubRunState(r.Status, r.Conclusion); ok {
				checks = append(checks, Check{Name: r.Name, URL: r.HTMLURL, State: state})
			}
		}
		next = nextLink(header.Get("Link"))
	}
	// The combined status's own state is pending when the commit has no
	// status at all, so only its statuses count.
	var combined struct {
		Statuses []struct {
			Context   string `json:"context"`
			TargetURL string `json:"target_url"`
			State     string `json:"state"`
		} `json:"statuses"`
	}
	if _, err := g.get(ctx, call, fmt.Sprintf("%s/commits/%s/status?per_page=100", g.repo, url.PathEscape(hash)), &combined); err != nil {
		return nil, err
	}
	for _, s := range combined.Statuses {
		if state, ok := gitHubStatusStates[s.State]; ok {
			checks = append(checks, Check{Name: s.Context, URL: s.TargetURL, State: state})
		}
	}
	return checks, nil
}

var gitHubConclusions = map[string]CheckState{
	"success": Green, "neutral": Green, "skipped": Green,
	"failure": Red, "timed_out": Red, "action_required": Red, "startup_failure": Red,
}

// gitHubRunState is the state of a check run. A run that has not
// completed is Running. cancelled, stale and an unknown conclusion are
// not a state.
func gitHubRunState(status, conclusion string) (CheckState, bool) {
	if status != "completed" {
		return Running, true
	}
	state, ok := gitHubConclusions[conclusion]
	return state, ok
}

var gitHubStatusStates = map[string]CheckState{"success": Green, "failure": Red, "error": Red, "pending": Running}

// Short is the first 12 characters of a hash.
func Short(hash string) string {
	return hash[:min(12, len(hash))]
}

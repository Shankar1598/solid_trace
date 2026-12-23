package forge

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type githubPRFacts struct {
	CreatedAt      string `json:"created_at"`
	MergedAt       string `json:"merged_at"`
	ClosedAt       string `json:"closed_at"`
	MergeCommitSHA string `json:"merge_commit_sha"`
	Commits        *int   `json:"commits"`
	Base           struct {
		Ref string `json:"ref"`
	} `json:"base"`
}

type githubCommit struct {
	SHA    string `json:"sha"`
	Commit struct {
		Message string `json:"message"`
		Author  struct {
			Email string `json:"email"`
		} `json:"author"`
		Committer struct {
			Date string `json:"date"`
		} `json:"committer"`
	} `json:"commit"`
	Author struct {
		Type string `json:"type"`
	} `json:"author"`
}

func (c githubCommit) commit() Commit {
	return Commit{Hash: c.SHA, AuthorEmail: c.Commit.Author.Email, Message: c.Commit.Message,
		At: timeOrZero(timeIn(c.Commit.Committer.Date)), Bot: c.Author.Type == "Bot"}
}

func (g *GitHub) readPR(ctx context.Context, action, repository string, id int) (githubPRFacts, error) {
	var pr githubPRFacts
	err := g.call(ctx, action, repository, http.MethodGet, fmt.Sprintf("/pulls/%d", id), nil, &pr)
	return pr, err
}

func (g *GitHub) PRFacts(ctx context.Context, repository string, id int) (PRFacts, error) {
	pr, err := g.readPR(ctx, "read the facts of the PR", repository, id)
	if err != nil {
		return PRFacts{}, err
	}
	facts := PRFacts{Opened: timeIn(pr.CreatedAt), Base: pr.Base.Ref}
	if pr.MergedAt == "" {
		// The merge commit of a PR that is not merged is only GitHub's test merge.
		facts.Decided = timeIn(pr.ClosedAt)
	} else {
		facts.Decided, facts.MergeCommit = timeIn(pr.MergedAt), pr.MergeCommitSHA
	}
	facts.Incomplete = facts.Decided == nil
	return facts, nil
}

// commits reads the pages by number: a page that is not full is the last one.
func (g *GitHub) commits(ctx context.Context, action, repository, path string) ([]Commit, error) {
	separator := "?"
	if strings.Contains(path, "?") {
		separator = "&"
	}
	var commits []Commit
	for page := 1; page <= maxCommitPages; page++ {
		var out []githubCommit
		if err := g.call(ctx, action, repository, http.MethodGet,
			fmt.Sprintf("%s%sper_page=%d&page=%d", path, separator, commitsPerPage, page), nil, &out); err != nil {
			return nil, err
		}
		for _, c := range out {
			commits = append(commits, c.commit())
		}
		if len(out) < commitsPerPage {
			return commits, nil
		}
	}
	return nil, githubError(action, repository, 0, fmt.Sprintf("there are %d or more pages of commits", maxCommitPages), "")
}

// PRCommits is not complete when the PR has more commits than GitHub gives for
// one PR, which is 250.
func (g *GitHub) PRCommits(ctx context.Context, repository string, id int) ([]Commit, bool, error) {
	const action = "read the commits of the PR"
	pr, err := g.readPR(ctx, action, repository, id)
	if err != nil {
		return nil, false, err
	}
	commits, err := g.commits(ctx, action, repository, fmt.Sprintf("/pulls/%d/commits", id))
	if err != nil {
		return nil, false, err
	}
	return commits, pr.Commits != nil && len(commits) >= *pr.Commits, nil
}

func (g *GitHub) CommitsAfter(ctx context.Context, repository, branch, _ string, since time.Time) ([]Commit, error) {
	return g.commits(ctx, "read the commits after the merge", repository,
		"/commits?sha="+url.QueryEscape(branch)+"&since="+since.UTC().Format(time.RFC3339))
}

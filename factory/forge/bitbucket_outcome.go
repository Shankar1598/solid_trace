package forge

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

type bitbucketPRFacts struct {
	State       string     `json:"state"`
	CreatedOn   string     `json:"created_on"`
	MergeCommit *commitRef `json:"merge_commit"`
	Source      struct {
		Commit commitRef `json:"commit"`
	} `json:"source"`
	Destination branchJSON `json:"destination"`
}

type commitRef struct {
	Hash string `json:"hash"`
}

// mergeCommit is the merge commit's hash, of which a PR has only the first 12
// characters.
func (p bitbucketPRFacts) mergeCommit() string {
	if p.MergeCommit == nil {
		return ""
	}
	return p.MergeCommit.Hash
}

// fastForward is true when the merge made no commit: the merge commit is then
// the last commit of the PR, and its time is not the time of the merge.
func (p bitbucketPRFacts) fastForward() bool {
	merge, last := p.mergeCommit(), p.Source.Commit.Hash
	return merge != "" && last != "" && sameHash(merge, last)
}

// sameHash compares two hashes of which one can be cut.
func sameHash(a, b string) bool { return strings.HasPrefix(a, b) || strings.HasPrefix(b, a) }

type bitbucketCommit struct {
	Hash    string `json:"hash"`
	Date    string `json:"date"`
	Message string `json:"message"`
	Author  struct {
		Raw  string      `json:"raw"`
		User accountJSON `json:"user"`
	} `json:"author"`
}

func (c bitbucketCommit) commit() Commit {
	return Commit{Hash: c.Hash, AuthorEmail: emailIn(c.Author.Raw), Message: c.Message, At: timeOrZero(timeIn(c.Date)),
		Bot: c.Author.User.Type == "app_user"}
}

// emailIn gives the email of a git author such as "Asha <asha@example.com>".
func emailIn(raw string) string {
	_, email, ok := strings.Cut(raw, "<")
	if !ok {
		return ""
	}
	email, _, _ = strings.Cut(email, ">")
	return strings.TrimSpace(email)
}

func (b *Bitbucket) prFacts(ctx context.Context, action, repository string, id int) (bitbucketPRFacts, error) {
	var pr bitbucketPRFacts
	err := b.call(ctx, action, repository, http.MethodGet, fmt.Sprintf("/pullrequests/%d", id), nil, &pr)
	return pr, err
}

// PRFacts reads the time of a merge from the merge commit, and the time of a
// decline from the activity: the PR itself has none of the two.
func (b *Bitbucket) PRFacts(ctx context.Context, repository string, id int) (PRFacts, error) {
	const action = "read the facts of the PR"
	pr, err := b.prFacts(ctx, action, repository, id)
	if err != nil {
		return PRFacts{}, err
	}
	facts := PRFacts{Opened: timeIn(pr.CreatedOn), Base: pr.Destination.Branch.Name}
	switch PRState(pr.State) {
	case PRMerged:
		if facts.MergeCommit = pr.mergeCommit(); facts.MergeCommit == "" {
			return facts, nil
		}
		var commit bitbucketCommit
		if err := b.call(ctx, action, repository, http.MethodGet, "/commit/"+url.PathEscape(facts.MergeCommit), nil, &commit); err != nil {
			return facts, err
		}
		if commit.Hash != "" {
			facts.MergeCommit = commit.Hash
		}
		if !pr.fastForward() {
			facts.Decided = timeIn(commit.Date)
		}
	case PRDeclined, PRSuperseded:
		facts.Decided, err = b.declinedAt(ctx, action, repository, id)
	}
	return facts, err
}

// declinedAt gives the time of the oldest update that has the state of a
// decline: a later change of the PR's text can be an update with that state
// too. The activity is newest first, so an update of the open PR is the end.
func (b *Bitbucket) declinedAt(ctx context.Context, action, repository string, id int) (*time.Time, error) {
	type activity struct {
		Update *struct {
			State string `json:"state"`
			Date  string `json:"date"`
		} `json:"update"`
	}
	var declined *time.Time
	list := bitbucketList{action: action, what: "the PR's activity", maxPages: maxCommitPages}
	err := readPages(ctx, b, list, repository, fmt.Sprintf("/pullrequests/%d/activity?pagelen=50", id), func(page []activity) bool {
		for _, a := range page {
			if a.Update == nil {
				continue
			}
			switch PRState(a.Update.State) {
			case PROpen:
				return false
			case PRDeclined, PRSuperseded:
				declined = timeIn(a.Update.Date)
			}
		}
		return true
	})
	if err != nil {
		return nil, err
	}
	return declined, nil
}

func (b *Bitbucket) commits(ctx context.Context, action, repository, path string) ([]Commit, error) {
	var commits []Commit
	list := bitbucketList{action: action, what: "commits", maxPages: maxCommitPages}
	err := readPages(ctx, b, list, repository, path, func(page []bitbucketCommit) bool {
		for _, c := range page {
			commits = append(commits, c.commit())
		}
		return true
	})
	return commits, err
}

// PRCommits leaves out the merge commit, which Bitbucket puts in the list of a
// merged PR.
func (b *Bitbucket) PRCommits(ctx context.Context, repository string, id int) ([]Commit, bool, error) {
	const action = "read the commits of the PR"
	pr, err := b.prFacts(ctx, action, repository, id)
	if err != nil {
		return nil, false, err
	}
	commits, err := b.commits(ctx, action, repository, fmt.Sprintf("/pullrequests/%d/commits?pagelen=%d", id, commitsPerPage))
	if err != nil {
		return nil, false, err
	}
	if merge := pr.mergeCommit(); merge != "" && !pr.fastForward() {
		commits = slices.DeleteFunc(commits, func(c Commit) bool { return sameHash(c.Hash, merge) })
	}
	slices.Reverse(commits)
	return commits, true, nil
}

func (b *Bitbucket) CommitsAfter(ctx context.Context, repository, branch, merge string, _ time.Time) ([]Commit, error) {
	return b.commits(ctx, "read the commits after the merge", repository,
		fmt.Sprintf("/commits/%s?exclude=%s&pagelen=%d", escapePath(branch), url.QueryEscape(merge), commitsPerPage))
}

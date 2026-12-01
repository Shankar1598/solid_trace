package forge

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"time"
)

// bitbucket reads a repository on Bitbucket Cloud with the 2.0 API. It
// reads CI from the build statuses of commits, not from the Pipelines
// API: a read token often lacks read:pipeline, and the statuses also hold
// the CI that runs outside Bitbucket.
type bitbucket struct {
	api
	// repo is the API URL of the repository:
	// <base>/repositories/<workspace>/<name>.
	repo string
}

// bitbucketPR is a PR as GET /pullrequests/<id> gives it. Its hashes have
// only 12 characters.
type bitbucketPR struct {
	Title       string    `json:"title"`
	State       string    `json:"state"`
	CreatedOn   time.Time `json:"created_on"`
	MergeCommit *struct {
		Hash string `json:"hash"`
	} `json:"merge_commit"`
	Source struct {
		Commit struct {
			Hash string `json:"hash"`
		} `json:"commit"`
	} `json:"source"`
	Destination struct {
		Branch struct {
			Name string `json:"name"`
		} `json:"branch"`
	} `json:"destination"`
	Links struct {
		HTML struct {
			Href string `json:"href"`
		} `json:"html"`
	} `json:"links"`
}

func (b *bitbucket) pr(ctx context.Context, number int) (bitbucketPR, error) {
	var pr bitbucketPR
	_, err := b.get(ctx, fmt.Sprintf("read PR %d", number), fmt.Sprintf("%s/pullrequests/%d", b.repo, number), &pr)
	return pr, err
}

var bitbucketStates = map[string]string{"OPEN": "open", "MERGED": "merged", "DECLINED": "closed", "SUPERSEDED": "closed"}

func (b *bitbucket) PR(ctx context.Context, number int) (PR, error) {
	pr, err := b.pr(ctx, number)
	if err != nil {
		return PR{}, err
	}
	out := PR{Number: number, Title: pr.Title, URL: pr.Links.HTML.Href, State: bitbucketStates[pr.State],
		Base: pr.Destination.Branch.Name, Head: pr.Source.Commit.Hash, Opened: pr.CreatedOn.UTC()}
	if out.State == "" {
		return PR{}, fmt.Errorf("read PR %d: Bitbucket gave the state %q, which this command does not know", number, pr.State)
	}
	if out.State == "merged" && pr.MergeCommit != nil {
		// The PR gives 12 characters of the merge commit's hash, and no time.
		merge, err := b.commit(ctx, pr.MergeCommit.Hash)
		if err != nil {
			return PR{}, err
		}
		out.Merge = &merge
	}
	return out, nil
}

// bitbucketCommit is a commit as the commit calls give it.
type bitbucketCommit struct {
	Hash    string    `json:"hash"`
	Date    time.Time `json:"date"`
	Message string    `json:"message"`
	Parents []struct {
		Hash string `json:"hash"`
	} `json:"parents"`
}

func (c bitbucketCommit) commit() Commit {
	out := Commit{Hash: c.Hash, At: c.Date.UTC(), Subject: subject(c.Message)}
	for _, p := range c.Parents {
		out.Parents = append(out.Parents, p.Hash)
	}
	return out
}

func (b *bitbucket) commit(ctx context.Context, hash string) (Commit, error) {
	var c bitbucketCommit
	if _, err := b.get(ctx, "read the commit "+hash, b.repo+"/commit/"+url.PathEscape(hash), &c); err != nil {
		return Commit{}, err
	}
	return c.commit(), nil
}

// bitbucketPages reads the pages of a list from url, and gives each item
// to keep, until keep gives false or the pages end.
func bitbucketPages[T any](ctx context.Context, b *bitbucket, call, url string, keep func(T) bool) error {
	for url != "" {
		var page struct {
			Values []json.RawMessage `json:"values"`
			Next   string            `json:"next"`
		}
		if _, err := b.get(ctx, call, url, &page); err != nil {
			return err
		}
		for _, raw := range page.Values {
			var item T
			if err := json.Unmarshal(raw, &item); err != nil {
				return fmt.Errorf("%s: Bitbucket gave an answer that is not the expected JSON", call)
			}
			if !keep(item) {
				return nil
			}
		}
		url = page.Next
	}
	return nil
}

// PRCommits gives the PR's commits without its merge commit, which
// Bitbucket puts first in the list of a merged PR.
func (b *bitbucket) PRCommits(ctx context.Context, number int) ([]Commit, error) {
	pr, err := b.pr(ctx, number)
	if err != nil {
		return nil, err
	}
	merge := ""
	if pr.MergeCommit != nil {
		merge = pr.MergeCommit.Hash
	}
	var commits []Commit
	err = bitbucketPages(ctx, b, fmt.Sprintf("read the commits of PR %d", number),
		fmt.Sprintf("%s/pullrequests/%d/commits?pagelen=100", b.repo, number), func(c bitbucketCommit) bool {
			if merge == "" || !strings.HasPrefix(c.Hash, merge) {
				commits = append(commits, c.commit())
			}
			return true
		})
	return commits, err
}

// CommitsAfter reads the branch's commits that merge does not hold. Bitbucket
// gives them newest first, so the oldest max are known only at the end of
// the list: more than max is an error.
func (b *bitbucket) CommitsAfter(ctx context.Context, branch, merge string, max int) ([]Commit, error) {
	call := "read the commits of " + branch + " after " + Short(merge)
	var commits []Commit
	more := false
	err := bitbucketPages(ctx, b, call, fmt.Sprintf("%s/commits/%s?exclude=%s&pagelen=100",
		b.repo, url.PathEscape(branch), url.QueryEscape(merge)), func(c bitbucketCommit) bool {
		if len(commits) == max {
			more = true
			return false
		}
		commits = append(commits, c.commit())
		return true
	})
	if err != nil {
		return nil, err
	}
	if more {
		return nil, fmt.Errorf("%s: %s has more than %d commits after the merge commit", call, branch, max)
	}
	return reverse(commits), nil
}

var bitbucketCheckStates = map[string]CheckState{"SUCCESSFUL": Green, "FAILED": Red, "INPROGRESS": Running}

func (b *bitbucket) Checks(ctx context.Context, hash string) ([]Check, error) {
	var checks []Check
	err := bitbucketPages(ctx, b, "read the checks of "+Short(hash),
		fmt.Sprintf("%s/commit/%s/statuses?pagelen=100", b.repo, url.PathEscape(hash)), func(s struct {
			Name  string `json:"name"`
			Key   string `json:"key"`
			URL   string `json:"url"`
			State string `json:"state"`
		}) bool {
			if state, ok := bitbucketCheckStates[s.State]; ok {
				checks = append(checks, Check{Name: cmpOr(s.Name, s.Key), URL: s.URL, State: state})
			}
			return true
		})
	return checks, err
}

package forge

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	GitHubAPIURL    = "https://api.github.com"
	GitHubGitURL    = "https://github.com"
	GitHubHost      = "github.com"
	GitHubTokenUser = "x-access-token"
)

type GitHub struct {
	APIURL  string
	GitURL  string
	Token   string
	WIPRefs string
	HTTP    *http.Client
}

var _ Forge = (*GitHub)(nil)

func (g *GitHub) GitUser() string { return GitHubTokenUser }

func (g *GitHub) apiURL() string {
	if g.APIURL == "" {
		return GitHubAPIURL
	}
	return strings.TrimRight(g.APIURL, "/")
}

func (g *GitHub) GitBaseURL() string {
	if g.GitURL == "" {
		return GitHubGitURL
	}
	return strings.TrimRight(g.GitURL, "/")
}

func (g *GitHub) split(repository string) (string, string, error) {
	parts := strings.Split(repository, "/")
	if len(parts) != 3 || !strings.EqualFold(parts[0], GitHubHost) || parts[1] == "" || parts[2] == "" {
		return "", "", githubError("use the repository", quote(repository), 0,
			"a GitHub repository is "+GitHubHost+"/<owner>/<name>", "Change the repository in the Project's Factory settings")
	}
	return parts[1], parts[2], nil
}

func (g *GitHub) CloneURL(repository string) (string, error) {
	owner, name, err := g.split(repository)
	if err != nil {
		return "", err
	}
	return g.GitBaseURL() + "/" + url.PathEscape(owner) + "/" + url.PathEscape(name) + ".git", nil
}

func (g *GitHub) CredentialConfig(tokenFile string) ([]GitSetting, error) {
	return credentialConfig(g.GitBaseURL(), g.GitUser(), tokenFile)
}

type githubPR struct {
	Number   int     `json:"number"`
	Title    string  `json:"title"`
	Body     string  `json:"body"`
	State    string  `json:"state"`
	MergedAt *string `json:"merged_at"`
	Head     struct {
		Ref string `json:"ref"`
	} `json:"head"`
	Base struct {
		Ref string `json:"ref"`
	} `json:"base"`
	HTMLURL string `json:"html_url"`
}

func (p githubPR) pr() PR {
	state := PRState(strings.ToUpper(p.State))
	switch {
	case p.State == "open":
		state = PROpen
	case p.State == "closed" && p.MergedAt != nil:
		state = PRMerged
	case p.State == "closed":
		state = PRDeclined
	}
	return PR{ID: p.Number, Title: p.Title, Description: p.Body, State: state,
		Source: p.Head.Ref, Destination: p.Base.Ref, Link: p.HTMLURL}
}

func (g *GitHub) OpenPR(ctx context.Context, repository string, pr NewPR) (PR, error) {
	const action = "open the PR"
	base := pr.Destination
	if base == "" {
		var err error
		if base, err = g.defaultBranch(ctx, action, repository); err != nil {
			return PR{}, err
		}
	}
	body := map[string]string{"title": pr.Title, "head": pr.Source, "base": base, "body": pr.Description}
	var out githubPR
	err := g.call(ctx, action, repository, http.MethodPost, "/pulls", body, &out)
	return out.pr(), err
}

func (g *GitHub) UpdatePR(ctx context.Context, repository string, id int, text PRText) (PR, error) {
	body := map[string]string{}
	if text.Title != "" {
		body["title"] = text.Title
	}
	if text.Description != "" {
		body["body"] = text.Description
	}
	var out githubPR
	err := g.call(ctx, "update the PR", repository, http.MethodPatch, fmt.Sprintf("/pulls/%d", id), body, &out)
	return out.pr(), err
}

func (g *GitHub) PR(ctx context.Context, repository string, id int) (PR, error) {
	var out githubPR
	err := g.call(ctx, "read the PR", repository, http.MethodGet, fmt.Sprintf("/pulls/%d", id), nil, &out)
	return out.pr(), err
}

type githubRepository struct {
	DefaultBranch string `json:"default_branch"`
	Private       bool   `json:"private"`
}

func (g *GitHub) Private(ctx context.Context, repository string) (bool, error) {
	var repo githubRepository
	err := g.call(ctx, "read the repository", repository, http.MethodGet, "", nil, &repo)
	return repo.Private, err
}

func (g *GitHub) DefaultBranch(ctx context.Context, repository string) (string, error) {
	return g.defaultBranch(ctx, "read the default branch", repository)
}

func (g *GitHub) defaultBranch(ctx context.Context, action, repository string) (string, error) {
	name, _, err := g.defaultCommit(ctx, action, repository)
	return name, err
}

// defaultCommit gives the default branch and its commit, or "" for an
// empty repository: GitHub names a default branch also when the
// repository has no commit.
func (g *GitHub) defaultCommit(ctx context.Context, action, repository string) (string, string, error) {
	var repo githubRepository
	if err := g.call(ctx, action, repository, http.MethodGet, "", nil, &repo); err != nil {
		return "", "", err
	}
	if repo.DefaultBranch == "" {
		return "", "", nil
	}
	var ref struct {
		Object struct {
			SHA string `json:"sha"`
		} `json:"object"`
	}
	err := g.call(ctx, action, repository, http.MethodGet, "/git/ref/heads/"+escapePath(repo.DefaultBranch), nil, &ref)
	var fe *Error
	if errors.As(err, &fe) && (fe.Status == http.StatusConflict || fe.Status == http.StatusNotFound) {
		return "", "", nil
	}
	if err != nil {
		return "", "", err
	}
	if !objectID(ref.Object.SHA) {
		return "", "", githubError(action, repository, 0,
			"the default branch "+repo.DefaultBranch+" has no commit hash in GitHub's answer", "")
	}
	return repo.DefaultBranch, ref.Object.SHA, nil
}

func (g *GitHub) DefaultBranchFile(ctx context.Context, repository string, paths ...string) (string, []byte, error) {
	const action = "read the factory file"
	name, commit, err := g.defaultCommit(ctx, action, repository)
	if err != nil || name == "" {
		return "", nil, err
	}
	for _, path := range paths {
		var file struct {
			Type     string `json:"type"`
			Encoding string `json:"encoding"`
			Content  string `json:"content"`
		}
		err := g.call(ctx, action, repository, http.MethodGet, "/contents/"+escapePath(path)+"?ref="+commit, nil, &file)
		var fe *Error
		if errors.As(err, &fe) && fe.Status == http.StatusNotFound {
			continue
		}
		if err != nil {
			return "", nil, err
		}
		if file.Type != "file" || file.Encoding != "base64" {
			return "", nil, githubError(action, repository, 0,
				path+" is not a file of at most 1 MB on the default branch "+name, "")
		}
		data, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(file.Content, "\n", ""))
		if err != nil {
			return "", nil, githubError(action, repository, 0, "GitHub's content of "+path+" is not base64: "+err.Error(), "")
		}
		return path, data, nil
	}
	return "", nil, nil
}

func (g *GitHub) PRFacts(context.Context, string, int) (PRFacts, error) { return PRFacts{}, nil }

func (g *GitHub) PRCommits(context.Context, string, int) ([]Commit, bool, error) {
	return nil, false, nil
}

func (g *GitHub) CommitsAfter(context.Context, string, string, string, time.Time) ([]Commit, error) {
	return nil, nil
}

func (g *GitHub) WIPRef(runID string) (string, error) { return wipRef(g.WIPRefs, runID) }

func (g *GitHub) git() gitRemote {
	return gitRemote{forgeName: "GitHub", forge: g, token: g.Token, wipRefs: g.WIPRefs, pushHint: githubPushHint}
}

func (g *GitHub) SaveWIP(ctx context.Context, dir, repository, runID, commit string) (string, error) {
	return g.git().saveWIP(ctx, dir, repository, runID, commit)
}

// GitHub answers 422 "Reference does not exist" for a ref that is not there.
// It also answers 422 for a ref that it keeps (a protected branch, a ruleset),
// and that is an error, so that the Dispatcher tries again.
func (g *GitHub) DeleteWIP(ctx context.Context, repository, runID string) error {
	ref, err := g.WIPRef(runID)
	if err != nil {
		return err
	}
	for _, r := range []string{ref, ref + "-kept"} {
		path := "/git/" + escapePath(r)
		_, err := g.send(ctx, "delete the work-in-progress ref "+r, repository, http.MethodDelete, path, nil)
		var fe *Error
		if errors.As(err, &fe) && fe.Status == http.StatusUnprocessableEntity && fe.Message == "Reference does not exist" {
			continue
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (g *GitHub) PRComments(_ context.Context, repository string, _ int) ([]Comment, error) {
	return nil, noGitHubComments("read the comments of the PR", repository)
}

func (g *GitHub) PostPRComment(_ context.Context, repository string, _ int, _ NewComment) (Comment, error) {
	return Comment{}, noGitHubComments("post a comment on the PR", repository)
}

func noGitHubComments(action, repository string) error {
	return githubError(action, repository, 0,
		"PR comments on GitHub need GitHub webhooks, and the factory has no GitHub webhooks yet", "")
}

func (g *GitHub) call(ctx context.Context, action, repository, method, path string, body, out any) error {
	data, err := g.send(ctx, action, repository, method, path, body)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, out); err != nil {
		return githubError(action, repository, 0, "GitHub's answer is not the JSON that the factory knows: "+err.Error(), "")
	}
	return nil
}

func (g *GitHub) send(ctx context.Context, action, repository, method, path string, body any) ([]byte, error) {
	owner, name, err := g.split(repository)
	if err != nil {
		return nil, err
	}
	fail := func(status int, message, hint string) error {
		return githubError(action, repository, status, message, hint)
	}
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return nil, fail(0, "the request is not JSON: "+err.Error(), "")
		}
		reader = bytes.NewReader(data)
	}
	target := g.apiURL() + "/repos/" + url.PathEscape(owner) + "/" + url.PathEscape(name) + path
	req, err := http.NewRequestWithContext(ctx, method, target, reader)
	if err != nil {
		return nil, fail(0, err.Error(), "")
	}
	if g.Token != "" {
		req.Header.Set("Authorization", "Bearer "+g.Token)
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	client := g.HTTP
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fail(0, "GitHub did not answer: "+scrub(g.Token, err.Error()), "Try again later; if it stays, check the network to GitHub")
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer))
	if err != nil {
		return nil, fail(0, "GitHub's answer stopped: "+scrub(g.Token, err.Error()), "Try again later")
	}
	if resp.StatusCode/100 != 2 {
		status := resp.StatusCode
		message := githubErrorMessage(resp.StatusCode, data)
		if status == http.StatusForbidden && (resp.Header.Get("X-RateLimit-Remaining") == "0" ||
			resp.Header.Get("Retry-After") != "" || strings.Contains(message, "secondary rate limit")) {
			status = http.StatusTooManyRequests
		}
		return nil, fail(resp.StatusCode, scrub(g.Token, message), githubHint(status))
	}
	return data, nil
}

func githubError(action, repository string, status int, message, hint string) error {
	return &Error{Forge: "GitHub", Action: action, Repository: repository, Status: status, Message: message, Hint: hint}
}

func githubErrorMessage(status int, data []byte) string {
	var e struct {
		Message string `json:"message"`
		Errors  []struct {
			Field   string `json:"field"`
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"errors"`
	}
	if json.Unmarshal(data, &e) == nil && e.Message != "" {
		parts := []string{e.Message}
		for _, x := range e.Errors {
			switch {
			case x.Message != "":
				parts = append(parts, x.Message)
			case x.Field != "":
				parts = append(parts, x.Field+": "+x.Code)
			}
		}
		return strings.Join(parts, "; ")
	}
	return errorMessage(status, data)
}

func githubPushHint(out string) string {
	if strings.Contains(out, "refusing to allow") && strings.Contains(out, "workflow") {
		return "GitHub refuses a change to .github/workflows from a token with no Workflows permission: " +
			"an Admin gives the connection's token Workflows (read and write) too, or a person pushes that change"
	}
	return githubHint(gitStatus(out))
}

func githubHint(status int) string {
	switch {
	case status == http.StatusUnauthorized:
		return "The connection's token is not valid or has expired: an Admin sets a new one with 'solidtrace connections set'"
	case status == http.StatusForbidden:
		return "The connection's token lacks a permission or an access: a fine-grained token needs Contents (read and " +
			"write), Pull requests (read and write) and Metadata (read) on the repository; an Admin sets a new one " +
			"with 'solidtrace connections set'"
	case status == http.StatusNotFound:
		return "Check the repository in the Project's Factory settings, and that the connection's token can see it"
	case status == http.StatusTooManyRequests:
		return "GitHub limits the rate of requests: try again later"
	case status >= 500:
		return "GitHub has a fault: try again later"
	}
	return ""
}

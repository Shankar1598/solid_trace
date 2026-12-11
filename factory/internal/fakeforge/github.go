package fakeforge

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

// GitHubTokenUser is the git user name of a GitHub token.
const GitHubTokenUser = "x-access-token"

// The fake GitHub serves the REST API at GitHubAPIURL, on the same
// repositories, PRs and git URL as the fake Bitbucket. A PR in the state
// MERGED or DECLINED (SetState) is closed, with a merge time or none.
func (f *Forge) GitHubAPIURL() string { return f.url + "/github" }

func (f *Forge) serveGitHub(mux *http.ServeMux) {
	const repository = "/github/repos/{workspace}/{repo_slug}"
	mux.HandleFunc("GET "+repository, f.githubAPI(f.githubRepository))
	mux.HandleFunc("GET "+repository+"/git/ref/{ref...}", f.githubAPI(f.githubRef))
	mux.HandleFunc("DELETE "+repository+"/git/refs/{ref...}", f.githubAPI(f.githubDeleteRef))
	mux.HandleFunc("GET "+repository+"/contents/{path...}", f.githubAPI(f.githubContents))
	mux.HandleFunc("POST "+repository+"/pulls", f.githubAPI(f.githubOpenPR))
	mux.HandleFunc("GET "+repository+"/pulls/{id}", f.githubAPI(f.githubGetPR))
	mux.HandleFunc("PATCH "+repository+"/pulls/{id}", f.githubAPI(f.githubUpdatePR))
}

// RateLimitNext makes the next API call fail as GitHub's rate limit
// does: 403 with no request left.
func (f *Forge) RateLimitNext() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failNext = &apiError{status: http.StatusForbidden, message: "API rate limit exceeded for user ID 1.", rateLimited: true}
}

// AddEmptyRepo makes a repository with no commit, whose HEAD names main.
func (f *Forge) AddEmptyRepo(repo string) {
	f.t.Helper()
	bare := f.bare(repo)
	f.run("", "init", "--bare", "--initial-branch=main", bare)
	f.run(bare, "config", "http.receivepack", "true")
}

// GitHubRequests gives the method, path and query of each GitHub API
// request, the oldest first.
func (f *Forge) GitHubRequests() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string{}, f.githubRequests...)
}

type githubError struct {
	Resource string `json:"resource,omitempty"`
	Field    string `json:"field,omitempty"`
	Code     string `json:"code"`
	Message  string `json:"message,omitempty"`
}

func validationFailed(e githubError) *apiError {
	return &apiError{status: http.StatusUnprocessableEntity, message: "Validation Failed", github: []githubError{e}}
}

func githubBody(e *apiError) map[string]any {
	body := map[string]any{"message": e.message, "documentation_url": "https://docs.github.com/rest", "status": strconv.Itoa(e.status)}
	if len(e.github) > 0 {
		body["errors"] = e.github
	}
	return body
}

func (f *Forge) githubAPI(h func(r *http.Request, repo string) (int, any, *apiError)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		f.mu.Lock()
		defer f.mu.Unlock()
		f.githubRequests = append(f.githubRequests, r.Method+" "+r.URL.RequestURI())
		write := func(e *apiError) {
			if e.rateLimited {
				w.Header().Set("X-RateLimit-Remaining", "0")
			}
			writeAnswer(w, e.status, githubBody(e))
		}
		if r.Header.Get("Authorization") != "Bearer "+f.Token {
			write(&apiError{status: http.StatusUnauthorized, message: "Bad credentials"})
			return
		}
		repo := r.PathValue("workspace") + "/" + r.PathValue("repo_slug")
		if _, err := os.Stat(f.bare(repo)); err != nil {
			write(&apiError{status: http.StatusNotFound, message: "Not Found"})
			return
		}
		f.apiCalls++
		if e := f.failNext; e != nil {
			f.failNext = nil
			write(e)
			return
		}
		status, body, e := h(r, repo)
		if e != nil {
			write(e)
			return
		}
		if body == nil {
			w.WriteHeader(status)
			return
		}
		writeAnswer(w, status, body)
	}
}

func (f *Forge) githubRepository(r *http.Request, repo string) (int, any, *apiError) {
	head, err := f.git2(f.bare(repo), "symbolic-ref", "--short", "HEAD")
	if err != nil {
		return 0, nil, &apiError{status: http.StatusInternalServerError, message: head}
	}
	return http.StatusOK, map[string]any{"full_name": repo, "private": !f.public[repo],
		"default_branch": strings.TrimSpace(head)}, nil
}

func (f *Forge) githubRef(r *http.Request, repo string) (int, any, *apiError) {
	if strings.TrimSpace(f.run(f.bare(repo), "for-each-ref")) == "" {
		return 0, nil, &apiError{status: http.StatusConflict, message: "Git Repository is empty."}
	}
	ref := "refs/" + r.PathValue("ref")
	sha, err := f.git2(f.bare(repo), "rev-parse", "--verify", "-q", ref)
	if err != nil {
		return 0, nil, &apiError{status: http.StatusNotFound, message: "Not Found"}
	}
	return http.StatusOK, map[string]any{"ref": ref, "object": map[string]any{"type": "commit", "sha": strings.TrimSpace(sha)}}, nil
}

func (f *Forge) githubDeleteRef(r *http.Request, repo string) (int, any, *apiError) {
	ref := "refs/" + r.PathValue("ref")
	if _, err := f.git2(f.bare(repo), "rev-parse", "--verify", "-q", ref); err != nil {
		return 0, nil, &apiError{status: http.StatusUnprocessableEntity, message: "Reference does not exist"}
	}
	f.run(f.bare(repo), "update-ref", "-d", ref)
	return http.StatusNoContent, nil, nil
}

func (f *Forge) githubContents(r *http.Request, repo string) (int, any, *apiError) {
	path, ref := r.PathValue("path"), r.URL.Query().Get("ref")
	if ref == "" {
		ref = "HEAD"
	}
	out, err := f.git2(f.bare(repo), "cat-file", "blob", ref+":"+path)
	if err != nil {
		return 0, nil, &apiError{status: http.StatusNotFound, message: "Not Found"}
	}
	encoded := base64.StdEncoding.EncodeToString([]byte(out))
	var lines []string
	for len(encoded) > 60 {
		lines, encoded = append(lines, encoded[:60]), encoded[60:]
	}
	return http.StatusOK, map[string]any{"type": "file", "encoding": "base64", "path": path,
		"content": strings.Join(append(lines, encoded), "\n") + "\n"}, nil
}

func (f *Forge) githubPRJSON(repo string, p *PR) map[string]any {
	state, merged := "open", any(nil)
	switch p.State {
	case "MERGED":
		state, merged = "closed", p.Updated.Format(time.RFC3339)
	case "DECLINED", "SUPERSEDED":
		state = "closed"
	}
	body := any(nil)
	if p.Description != "" {
		body = p.Description
	}
	return map[string]any{"number": p.ID, "title": p.Title, "body": body, "state": state, "merged_at": merged,
		"head": map[string]any{"ref": p.Source}, "base": map[string]any{"ref": p.Destination},
		"user": map[string]any{"login": p.Author}, "html_url": p.Link}
}

func (f *Forge) githubOpenPR(r *http.Request, repo string) (int, any, *apiError) {
	var in struct{ Title, Head, Base, Body string }
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		return 0, nil, &apiError{status: http.StatusBadRequest, message: "Problems parsing JSON"}
	}
	for field, value := range map[string]string{"title": in.Title, "head": in.Head, "base": in.Base} {
		if value == "" {
			return 0, nil, validationFailed(githubError{Resource: "PullRequest", Field: field, Code: "missing_field"})
		}
	}
	for field, branch := range map[string]string{"head": in.Head, "base": in.Base} {
		if !f.gitOK(f.bare(repo), "rev-parse", "--verify", "-q", "refs/heads/"+branch) {
			return 0, nil, validationFailed(githubError{Resource: "PullRequest", Field: field, Code: "invalid"})
		}
	}
	for _, p := range f.prs[repo] {
		if p.Source == in.Head && p.Destination == in.Base && p.State == "OPEN" {
			owner, _, _ := strings.Cut(repo, "/")
			return 0, nil, validationFailed(githubError{Resource: "PullRequest", Code: "custom",
				Message: "A pull request already exists for " + owner + ":" + in.Head + "."})
		}
	}
	now := time.Now().UTC()
	p := &PR{ID: len(f.prs[repo]) + 1, Title: in.Title, Description: in.Body, Source: in.Head,
		Destination: in.Base, State: "OPEN", Author: FactoryAuthor, Created: now, Updated: now}
	p.Link = fmt.Sprintf("%s/%s/pull/%d", f.url, repo, p.ID)
	f.prs[repo] = append(f.prs[repo], p)
	return http.StatusCreated, f.githubPRJSON(repo, p), nil
}

func (f *Forge) githubPR(r *http.Request, repo string) (*PR, *apiError) {
	id, _ := strconv.Atoi(r.PathValue("id"))
	if p := f.findPR(repo, id); p != nil {
		return p, nil
	}
	return nil, &apiError{status: http.StatusNotFound, message: "Not Found"}
}

func (f *Forge) githubGetPR(r *http.Request, repo string) (int, any, *apiError) {
	p, e := f.githubPR(r, repo)
	if e != nil {
		return 0, nil, e
	}
	return http.StatusOK, f.githubPRJSON(repo, p), nil
}

func (f *Forge) githubUpdatePR(r *http.Request, repo string) (int, any, *apiError) {
	p, e := f.githubPR(r, repo)
	if e != nil {
		return 0, nil, e
	}
	var in struct{ Title, Body *string }
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		return 0, nil, &apiError{status: http.StatusBadRequest, message: "Problems parsing JSON"}
	}
	if in.Title != nil {
		p.Title = *in.Title
	}
	if in.Body != nil {
		p.Description = *in.Body
	}
	p.Updated = time.Now().UTC()
	return http.StatusOK, f.githubPRJSON(repo, p), nil
}

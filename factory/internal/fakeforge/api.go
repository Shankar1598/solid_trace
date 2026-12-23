package fakeforge

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

type apiError struct {
	status  int
	message string
	fields  map[string][]string
	github  []githubError
	headers map[string]string
}

func (e *apiError) body() any {
	inner := map[string]any{"message": e.message}
	if len(e.fields) > 0 {
		inner["fields"] = e.fields
	}
	return map[string]any{"type": "error", "error": inner}
}

func fieldError(field, message string) *apiError {
	return &apiError{status: http.StatusBadRequest, message: field + ": " + message, fields: map[string][]string{field: {message}}}
}

type rawFile []byte

// linkedPage is a page of a list, with the Link header of the next page.
type linkedPage struct {
	values any
	link   string
}

func writeAnswer(w http.ResponseWriter, status int, body any) {
	if p, ok := body.(linkedPage); ok {
		w.Header().Set("Link", p.link)
		body = p.values
	}
	if raw, ok := body.(rawFile); ok {
		w.Header().Set("Content-Type", "text/plain")
		w.WriteHeader(status)
		w.Write(raw)
		return
	}
	data, err := json.Marshal(body)
	if err != nil {
		status, data = http.StatusInternalServerError, []byte(`{"type":"error","error":{"message":"the answer is not JSON"}}`)
	}
	w.WriteHeader(status)
	w.Write(append(data, '\n'))
}

// caller is who sends an API request: FactoryAuthor for "Bearer <Token>",
// the person of an API token for basic authentication with its email
// (AddAPIToken), and "" for each other request. The caller holds f.mu.
func (f *Forge) caller(r *http.Request) string {
	if r.Header.Get("Authorization") == "Bearer "+f.Token {
		return FactoryAuthor
	}
	email, token, ok := r.BasicAuth()
	if !ok || token == "" || f.apiTokens[email] != token {
		return ""
	}
	return f.personTokens[token]
}

type handler func(r *http.Request, repo string) (int, any, *apiError)

type dialect struct {
	authorizedLocked func(r *http.Request) bool
	unauthorized     string
	notFound         func(repo string) string
	body             func(e *apiError) any
	seenLocked       func(r *http.Request)
}

func (f *Forge) bitbucket() dialect {
	return dialect{
		authorizedLocked: func(r *http.Request) bool { return f.caller(r) != "" },
		unauthorized:     "Token is invalid or not supported for this endpoint.",
		notFound:         func(repo string) string { return "Repository " + repo + " not found" },
		body:             (*apiError).body,
	}
}

func (f *Forge) api(h handler) http.HandlerFunc { return f.serve(f.bitbucket(), h) }

func (f *Forge) serve(d dialect, h handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fail := func(e *apiError) {
			for key, value := range e.headers {
				w.Header().Set(key, value)
			}
			writeAnswer(w, e.status, d.body(e))
		}
		f.mu.Lock()
		if d.seenLocked != nil {
			d.seenLocked(r)
		}
		authorized := d.authorizedLocked(r)
		f.mu.Unlock()
		if !authorized {
			fail(&apiError{status: http.StatusUnauthorized, message: d.unauthorized})
			return
		}
		repo := r.PathValue("workspace") + "/" + r.PathValue("repo_slug")
		if _, err := os.Stat(f.bare(repo)); err != nil {
			fail(&apiError{status: http.StatusNotFound, message: d.notFound(repo)})
			return
		}
		f.mu.Lock()
		held := f.holdNext
		f.holdNext = nil
		f.mu.Unlock()
		if held != nil {
			close(held.reached)
			<-held.release
		}
		if !f.waitPath(r) {
			return
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		f.apiCalls++
		if e := f.failNext; e != nil && strings.Contains(r.URL.Path, f.failNextAt) {
			f.failNext = nil
			fail(e)
			return
		}
		if e := f.failAll; e != nil {
			fail(e)
			return
		}
		if e := f.failedPathLocked(r.URL); e != nil {
			fail(e)
			return
		}
		status, body, e := h(r, repo)
		if e != nil {
			fail(e)
			return
		}
		if body == nil {
			w.WriteHeader(status)
			return
		}
		writeAnswer(w, status, body)
	}
}

func (f *Forge) FailNext(status int, message string) { f.FailNextOnPathContaining("", status, message) }

func (f *Forge) FailNextOnPathContaining(path string, status int, message string) {
	f.failNextWith(path, &apiError{status: status, message: message})
}

func (f *Forge) failNextWith(path string, e *apiError) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failNext, f.failNextAt = e, path
}

func (f *Forge) FailAll(status int, message string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failAll = nil
	if status != 0 {
		f.failAll = &apiError{status: status, message: message}
	}
}

func (f *Forge) FailCommentPosts(status int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failPosts = status
}

func (f *Forge) HoldNextAPI() (reached <-chan struct{}, release func()) {
	h := &hang{reached: make(chan struct{}), release: make(chan struct{})}
	f.mu.Lock()
	f.holdNext = h
	f.mu.Unlock()
	release = func() { h.once.Do(func() { close(h.release) }) }
	f.t.Cleanup(release)
	return h.reached, release
}

func account(name string) map[string]any {
	return map[string]any{"type": "user", "display_name": name, "nickname": name,
		"account_id": "557058:" + name, "uuid": "{" + name + "}"}
}

func appAccount(name string) map[string]any {
	return map[string]any{"type": "app_user", "display_name": name, "kind": "repository_access_token",
		"account_id": "557058:app-" + name, "uuid": "{app-" + name + "}"}
}

// author is Bitbucket's account object of the author name: an app user
// for the access token (FactoryAuthor) or a bot, else a person.
func author(name string, bot bool) map[string]any {
	if bot || name == FactoryAuthor {
		return appAccount(name)
	}
	return account(name)
}

func endpoint(repo, branch string) map[string]any {
	return map[string]any{"branch": map[string]any{"name": branch},
		"repository": map[string]any{"type": "repository", "full_name": repo}}
}

func (f *Forge) prJSON(repo string, p *PR) map[string]any {
	self := fmt.Sprintf("%s/repositories/%s/pullrequests/%d", f.APIURL(), repo, p.ID)
	merge := any(nil)
	if p.MergeCommit != "" {
		merge = map[string]any{"type": "commit", "hash": p.MergeCommit[:12]}
	}
	return map[string]any{
		"type": "pullrequest", "id": p.ID, "title": p.Title, "description": p.Description,
		"summary": map[string]any{"raw": p.Description, "markup": "markdown"},
		"state":   p.State, "author": author(p.Author, false),
		"source": endpoint(repo, p.Source), "destination": endpoint(repo, p.Destination),
		"merge_commit": merge, "close_source_branch": false, "comment_count": len(f.comments[repo][p.ID]),
		"created_on": p.Created.Format(time.RFC3339Nano), "updated_on": p.Updated.Format(time.RFC3339Nano),
		"links": map[string]any{"self": map[string]any{"href": self}, "html": map[string]any{"href": p.Link}},
	}
}

func commentJSON(pr int, c *Comment) map[string]any {
	user := author(c.Author, c.Bot)
	body := c.Body
	if c.Deleted {
		body = ""
	}
	out := map[string]any{
		"type": "pullrequest_comment", "id": c.ID, "user": user,
		"content":    map[string]any{"raw": body, "markup": "markdown"},
		"created_on": c.Created.Format(time.RFC3339Nano), "updated_on": c.Updated.Format(time.RFC3339Nano),
		"deleted": c.Deleted, "pending": false, "pullrequest": map[string]any{"type": "pullrequest", "id": pr},
	}
	if c.File != "" {
		out["inline"] = map[string]any{"path": c.File, "to": c.Line, "from": nil}
	}
	if c.Parent != 0 {
		out["parent"] = map[string]any{"id": c.Parent}
	}
	if c.Resolved {
		out["resolution"] = map[string]any{"type": "comment_resolution", "user": account("A person")}
	}
	return out
}

func page(values []map[string]any) map[string]any {
	if values == nil {
		values = []map[string]any{}
	}
	return map[string]any{"pagelen": 50, "page": 1, "size": len(values), "values": values}
}

func (f *Forge) openPR(r *http.Request, repo string) (int, any, *apiError) {
	var in struct {
		Title       string
		Description string
		Source      struct{ Branch struct{ Name string } }
		Destination struct{ Branch struct{ Name string } }
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		return 0, nil, &apiError{status: http.StatusBadRequest, message: "Bad request"}
	}
	source, destination := in.Source.Branch.Name, in.Destination.Branch.Name
	switch {
	case in.Title == "":
		return 0, nil, fieldError("title", "This field is required.")
	case source == "":
		return 0, nil, fieldError("source", "This field is required.")
	}
	if destination == "" {
		destination = "main"
	}
	if !f.gitOK(f.bare(repo), "rev-parse", "--verify", "-q", "refs/heads/"+source) {
		return 0, nil, fieldError("source", "Branch not found")
	}
	if !f.gitOK(f.bare(repo), "rev-parse", "--verify", "-q", "refs/heads/"+destination) {
		return 0, nil, fieldError("destination", "Branch not found")
	}
	for _, p := range f.prs[repo] {
		if p.Source == source && p.Destination == destination && p.State == "OPEN" {
			return 0, nil, &apiError{status: http.StatusBadRequest,
				message: fmt.Sprintf("There is already an open pull request from %s to %s (#%d).", source, destination, p.ID)}
		}
	}
	now := f.now()
	p := &PR{ID: len(f.prs[repo]) + 1, Title: in.Title, Description: in.Description, Source: source,
		Destination: destination, State: "OPEN", Author: f.caller(r), Created: now, Updated: now}
	p.Link = fmt.Sprintf("%s/%s/pull-requests/%d", f.url, repo, p.ID)
	f.prs[repo] = append(f.prs[repo], p)
	return http.StatusCreated, f.prJSON(repo, p), nil
}

var queryTerm = regexp.MustCompile(`^\s*(source\.branch\.name|destination\.branch\.name|state)\s*=\s*"([^"]*)"\s*$`)

func (f *Forge) listPRs(r *http.Request, repo string) (int, any, *apiError) {
	want := map[string]string{}
	if q := r.URL.Query().Get("q"); q != "" {
		for _, term := range strings.Split(q, " AND ") {
			m := queryTerm.FindStringSubmatch(term)
			if m == nil {
				return 0, nil, &apiError{status: http.StatusBadRequest, message: "Invalid query: the fake knows " +
					"only source.branch.name, destination.branch.name and state with =, joined by AND"}
			}
			want[m[1]] = m[2]
		}
	}
	states := r.URL.Query()["state"]
	if len(states) == 0 {
		states = []string{"OPEN"}
	}
	if s, ok := want["state"]; ok {
		states = []string{s}
	}
	var values []map[string]any
	for _, p := range f.prs[repo] {
		if !slices.Contains(states, p.State) {
			continue
		}
		if s, ok := want["source.branch.name"]; ok && s != p.Source {
			continue
		}
		if s, ok := want["destination.branch.name"]; ok && s != p.Destination {
			continue
		}
		values = append(values, f.prJSON(repo, p))
	}
	return http.StatusOK, page(values), nil
}

func (f *Forge) prFrom(r *http.Request, repo string) (*PR, *apiError) {
	id, _ := strconv.Atoi(r.PathValue("id"))
	if p := f.findPR(repo, id); p != nil {
		return p, nil
	}
	return nil, &apiError{status: http.StatusNotFound, message: "Pull request " + r.PathValue("id") + " not found"}
}

func (f *Forge) findPR(repo string, id int) *PR {
	for _, p := range f.prs[repo] {
		if p.ID == id {
			return p
		}
	}
	return nil
}

func (f *Forge) getPR(r *http.Request, repo string) (int, any, *apiError) {
	p, e := f.prFrom(r, repo)
	if e != nil {
		return 0, nil, e
	}
	return http.StatusOK, f.prJSON(repo, p), nil
}

func (f *Forge) updatePR(r *http.Request, repo string) (int, any, *apiError) {
	p, e := f.prFrom(r, repo)
	if e != nil {
		return 0, nil, e
	}
	var in struct{ Title, Description *string }
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		return 0, nil, &apiError{status: http.StatusBadRequest, message: "Bad request"}
	}
	if p.State != "OPEN" {
		return 0, nil, &apiError{status: http.StatusBadRequest,
			message: "You can't edit a pull request that is " + strings.ToLower(p.State) + "."}
	}
	if in.Title != nil {
		p.Title = *in.Title
	}
	if in.Description != nil {
		p.Description = *in.Description
	}
	p.Updated = f.now()
	return http.StatusOK, f.prJSON(repo, p), nil
}

// listComments gives one page of the PR's comments, oldest first, as
// Bitbucket does: pagelen (10 when absent, at most 100) and page (from
// 1), with the absolute URL of the next page in next.
func (f *Forge) listComments(r *http.Request, repo string) (int, any, *apiError) {
	p, e := f.prFrom(r, repo)
	if e != nil {
		return 0, nil, e
	}
	size, number := 10, 1
	if v := r.URL.Query().Get("pagelen"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 100 {
			return 0, nil, &apiError{status: http.StatusBadRequest, message: "Invalid pagelen"}
		}
		size = n
	}
	if v := r.URL.Query().Get("page"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			return 0, nil, &apiError{status: http.StatusBadRequest, message: "Invalid page"}
		}
		number = n
	}
	all := f.comments[repo][p.ID]
	values := []map[string]any{}
	for k := (number - 1) * size; k < len(all) && k < number*size; k++ {
		values = append(values, commentJSON(p.ID, all[k]))
	}
	out := map[string]any{"pagelen": size, "page": number, "size": len(all), "values": values}
	if number*size < len(all) {
		next := *r.URL
		q := next.Query()
		q.Set("page", strconv.Itoa(number+1))
		next.RawQuery = q.Encode()
		out["next"] = f.url + next.RequestURI()
	}
	return http.StatusOK, out, nil
}

func (f *Forge) postComment(r *http.Request, repo string) (int, any, *apiError) {
	if f.failPosts != 0 {
		return 0, nil, &apiError{status: f.failPosts, message: "Bitbucket refuses new comments"}
	}
	p, e := f.prFrom(r, repo)
	if e != nil {
		return 0, nil, e
	}
	var in struct {
		Content struct{ Raw string }
		Inline  *struct {
			Path string
			To   int
		}
		Parent *struct{ ID int }
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.Content.Raw == "" {
		return 0, nil, fieldError("content", "This field is required.")
	}
	c := Comment{Author: f.caller(r), Body: in.Content.Raw}
	if in.Inline != nil {
		c.File, c.Line = in.Inline.Path, in.Inline.To
	}
	if in.Parent != nil {
		if f.findComment(repo, p.ID, in.Parent.ID) == nil {
			return 0, nil, fieldError("parent", "Comment not found")
		}
		c.Parent = in.Parent.ID
	}
	return http.StatusCreated, commentJSON(p.ID, f.addComment(repo, p.ID, c)), nil
}

func (f *Forge) getRepository(r *http.Request, repo string) (int, any, *apiError) {
	head, err := f.git2(f.bare(repo), "symbolic-ref", "--short", "HEAD")
	if err != nil {
		return 0, nil, &apiError{status: http.StatusInternalServerError, message: head}
	}
	return http.StatusOK, map[string]any{"type": "repository", "full_name": repo, "is_private": !f.public[repo],
		"mainbranch": map[string]any{"type": "branch", "name": strings.TrimSpace(head)}}, nil
}

func (f *Forge) getBranch(r *http.Request, repo string) (int, any, *apiError) {
	name := r.PathValue("name")
	hash, err := f.git2(f.bare(repo), "rev-parse", "--verify", "-q", "refs/heads/"+name+"^{commit}")
	if err != nil {
		return 0, nil, &apiError{status: http.StatusNotFound, message: "Branch \"" + name + "\" not found"}
	}
	return http.StatusOK, map[string]any{"type": "branch", "name": name,
		"target": map[string]any{"type": "commit", "hash": strings.TrimSpace(hash)}}, nil
}

func (f *Forge) getSource(r *http.Request, repo string) (int, any, *apiError) {
	commit, path := r.PathValue("commit"), r.PathValue("path")
	out, err := f.git2(f.bare(repo), "cat-file", "blob", commit+":"+path)
	if err != nil {
		return 0, nil, &apiError{status: http.StatusNotFound, message: "No such file or directory: " + path}
	}
	return http.StatusOK, rawFile(out), nil
}

func (f *Forge) findComment(repo string, pr, id int) *Comment {
	for _, c := range f.comments[repo][pr] {
		if c.ID == id {
			return c
		}
	}
	return nil
}

func (f *Forge) addComment(repo string, pr int, c Comment) *Comment {
	f.nextID++
	c.ID, c.Created = f.nextID, f.now()
	c.Updated = c.Created
	if parent := f.findComment(repo, pr, c.Parent); parent != nil && c.File == "" {
		c.File, c.Line = parent.File, parent.Line
	}
	if f.comments[repo] == nil {
		f.comments[repo] = map[int][]*Comment{}
	}
	f.comments[repo][pr] = append(f.comments[repo][pr], &c)
	return &c
}

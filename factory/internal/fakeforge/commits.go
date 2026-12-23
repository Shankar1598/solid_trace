package fakeforge

import (
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// FactoryEmail is the author of the agent's commits.
const FactoryEmail = "factory@solidtrace.invalid"

const personEmail = "person@example.com"

// maxGitHubPRCommits is how many commits GitHub gives for one PR.
const maxGitHubPRCommits = 250

// Commit is one new commit of AddCommits. The committer is always a person,
// as after a rebase by a person.
type Commit struct {
	Email    string // the author; "" is a person
	Message  string
	At       time.Time // the commit time; zero is now
	Authored time.Time // zero is At
	Bot      bool
	Merge    string // a branch that the commit merges
}

// AddCommits puts commits on the branch, oldest first, each with one new
// file, and gives their hashes. A branch that is not there starts at main.
func (f *Forge) AddCommits(repo, branch string, commits ...Commit) []string {
	f.t.Helper()
	bare := f.bare(repo)
	base, ok := f.Ref(repo, "refs/heads/"+branch)
	if !ok {
		base, _ = f.Ref(repo, "refs/heads/main")
	}
	stamp := func(at time.Time) string { return fmt.Sprintf("%d +0000", at.Unix()) }
	var in strings.Builder
	for i, c := range commits {
		if c.Email == "" {
			c.Email = personEmail
		}
		if c.At.IsZero() {
			c.At = f.now()
		}
		if c.Authored.IsZero() {
			c.Authored = c.At
		}
		name, _, _ := strings.Cut(c.Email, "@")
		fmt.Fprintf(&in, "commit refs/heads/%s\nmark :%d\nauthor %s <%s> %s\ncommitter A person <%s> %s\ndata %d\n%s\n",
			branch, i+1, name, c.Email, stamp(c.Authored), personEmail, stamp(c.At), len(c.Message), c.Message)
		if i == 0 {
			fmt.Fprintf(&in, "from %s\n", base)
		}
		if c.Merge != "" {
			merged, ok := f.Ref(repo, "refs/heads/"+c.Merge)
			if !ok {
				f.t.Fatalf("fakeforge: no branch %s in %s", c.Merge, repo)
			}
			fmt.Fprintf(&in, "merge %s\n", merged)
		}
		path := fmt.Sprintf("commits/%s-%s-%d.txt", strings.ReplaceAll(branch, "/", "-"), base[:12], i)
		fmt.Fprintf(&in, "M 100644 inline %s\ndata %d\n%s\n\n", path, len(branch), branch)
	}
	if out, err := f.gitWith(bare, in.String(), nil, "fast-import", "--quiet"); err != nil {
		f.t.Fatalf("fakeforge: git fast-import: %v\n%s", err, out)
	}
	hashes := strings.Fields(f.run(bare, "rev-list", "--first-parent", "--reverse", base+"..refs/heads/"+branch))
	f.mu.Lock()
	defer f.mu.Unlock()
	for i, c := range commits {
		if c.Bot {
			f.bots[hashes[i]] = true
		}
	}
	return hashes
}

// Merge merges the PR with a merge commit, and gives its hash.
func (f *Forge) Merge(repo string, pr int) string {
	f.t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	p := f.findPR(repo, pr)
	if p == nil || p.State != "OPEN" {
		f.t.Fatalf("fakeforge: no open PR %d in %s", pr, repo)
	}
	bare, base, source := f.bare(repo), "refs/heads/"+p.Destination, "refs/heads/"+p.Source
	tree := strings.TrimSpace(f.run(bare, "merge-tree", "--write-tree", base, source))
	now := f.now()
	out, err := f.gitWith(bare, "", commitDates(now), "commit-tree", tree,
		"-p", base, "-p", source, "-m", fmt.Sprintf("Merged in %s (pull request #%d)", p.Source, p.ID))
	if err != nil {
		f.t.Fatalf("fakeforge: git commit-tree: %v\n%s", err, out)
	}
	p.MergeCommit = strings.TrimSpace(out)
	f.run(bare, "update-ref", base, p.MergeCommit)
	p.State, p.Updated, p.Decided = "MERGED", now, now
	return p.MergeCommit
}

func commitDates(at time.Time) []string {
	date := at.Format(time.RFC3339)
	return []string{"GIT_AUTHOR_DATE=" + date, "GIT_COMMITTER_DATE=" + date}
}

type loggedCommit struct {
	hash, name, email, message string
	authored, committed        time.Time
}

// log gives the commits of a git log of args, newest first.
func (f *Forge) log(repo string, args ...string) ([]loggedCommit, bool) {
	out, err := f.git2(f.bare(repo), append([]string{"log", "--topo-order", "-z",
		"--format=%H%x1f%an%x1f%ae%x1f%at%x1f%ct%x1f%B"}, args...)...)
	if err != nil {
		return nil, false
	}
	var commits []loggedCommit
	for _, record := range strings.Split(out, "\x00") {
		if record == "" {
			continue
		}
		p := strings.SplitN(record, "\x1f", 6)
		at := func(s string) time.Time {
			n, _ := strconv.ParseInt(s, 10, 64)
			return time.Unix(n, 0).UTC()
		}
		commits = append(commits, loggedCommit{hash: p[0], name: p[1], email: p[2], authored: at(p[3]), committed: at(p[4]),
			message: strings.TrimRight(p[5], "\n") + "\n"})
	}
	return commits, true
}

// prCommits gives the commits of the PR, newest first, with the merge
// commit when merge is true.
func (f *Forge) prCommits(repo string, p *PR, merge bool) []loggedCommit {
	if p.MergeCommit == "" {
		commits, _ := f.log(repo, "refs/heads/"+p.Destination+"..refs/heads/"+p.Source)
		return commits
	}
	commits, _ := f.log(repo, p.MergeCommit+"^1.."+p.MergeCommit)
	if !merge {
		commits = commits[1:]
	}
	return commits
}

// pageOf gives the bounds of the page that the query asks for, and the URL
// of the next page ("" for the last one).
func (f *Forge) pageOf(r *http.Request, sizeName string, size, most, total int) (from, to int, next string, e *apiError) {
	number := 1
	for name, into := range map[string]*int{sizeName: &size, "page": &number} {
		if v := r.URL.Query().Get(name); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 {
				return 0, 0, "", &apiError{status: http.StatusBadRequest, message: "Invalid " + name}
			}
			*into = n
		}
	}
	if size > most {
		return 0, 0, "", &apiError{status: http.StatusBadRequest, message: "Invalid " + sizeName}
	}
	from, to = min((number-1)*size, total), min(number*size, total)
	if to < total {
		u := *r.URL
		q := u.Query()
		q.Set("page", strconv.Itoa(number+1))
		u.RawQuery = q.Encode()
		next = f.url + u.RequestURI()
	}
	return from, to, next, nil
}

func (f *Forge) serveBitbucketCommits(mux *http.ServeMux) {
	const repository = "/2.0/repositories/{workspace}/{repo_slug}"
	mux.HandleFunc("GET "+repository+"/pullrequests/{id}/commits", f.api(f.bitbucketPRCommits))
	mux.HandleFunc("GET "+repository+"/pullrequests/{id}/activity", f.api(f.bitbucketActivity))
	mux.HandleFunc("GET "+repository+"/commit/{commit}", f.api(f.bitbucketCommit))
	mux.HandleFunc("GET "+repository+"/commits/{revision...}", f.api(f.bitbucketCommits))
}

func (f *Forge) bitbucketPage(r *http.Request, values []map[string]any, most int) (int, any, *apiError) {
	from, to, next, e := f.pageOf(r, "pagelen", min(30, most), most, len(values))
	if e != nil {
		return 0, nil, e
	}
	out := map[string]any{"pagelen": to - from, "values": values[from:to]}
	if next != "" {
		out["next"] = next
	}
	return http.StatusOK, out, nil
}

// bitbucketCommitJSON has a user for each author but the factory, whose
// email is of no Bitbucket account.
func (f *Forge) bitbucketCommitJSON(c loggedCommit) map[string]any {
	by := map[string]any{"type": "author", "raw": c.name + " <" + c.email + ">"}
	if c.email != FactoryEmail {
		by["user"] = author(c.name, f.bots[c.hash])
	}
	return map[string]any{"type": "commit", "hash": c.hash, "date": c.committed.Format("2006-01-02T15:04:05-07:00"),
		"author": by, "message": c.message}
}

func (f *Forge) bitbucketCommitList(r *http.Request, commits []loggedCommit) (int, any, *apiError) {
	values := []map[string]any{}
	for _, c := range commits {
		values = append(values, f.bitbucketCommitJSON(c))
	}
	return f.bitbucketPage(r, values, 100)
}

// bitbucketPRCommits is newest first. For a merged PR it has the merge
// commit too.
func (f *Forge) bitbucketPRCommits(r *http.Request, repo string) (int, any, *apiError) {
	p, e := f.prFrom(r, repo)
	if e != nil {
		return 0, nil, e
	}
	return f.bitbucketCommitList(r, f.prCommits(repo, p, true))
}

func (f *Forge) bitbucketCommit(r *http.Request, repo string) (int, any, *apiError) {
	commits, ok := f.log(repo, "-1", r.PathValue("commit"), "--")
	if !ok || len(commits) == 0 {
		return 0, nil, &apiError{status: http.StatusNotFound, message: "Commit not found"}
	}
	return http.StatusOK, f.bitbucketCommitJSON(commits[0]), nil
}

func (f *Forge) bitbucketCommits(r *http.Request, repo string) (int, any, *apiError) {
	args := []string{r.PathValue("revision")}
	for _, hash := range r.URL.Query()["exclude"] {
		args = append(args, "^"+hash)
	}
	commits, ok := f.log(repo, append(args, "--")...)
	if !ok {
		return 0, nil, &apiError{status: http.StatusNotFound, message: "Commit not found"}
	}
	return f.bitbucketCommitList(r, commits)
}

// bitbucketActivity is newest first: the comments, the decision and the open
// of the PR. Its pages have at most 50 entries.
func (f *Forge) bitbucketActivity(r *http.Request, repo string) (int, any, *apiError) {
	p, e := f.prFrom(r, repo)
	if e != nil {
		return 0, nil, e
	}
	pr := map[string]any{"type": "pullrequest", "id": p.ID, "title": p.Title}
	update := func(state string, at time.Time) map[string]any {
		return map[string]any{"pull_request": pr, "update": map[string]any{"state": state,
			"date": at.Format(time.RFC3339Nano), "author": account("Rita"), "title": p.Title, "reason": ""}}
	}
	values := []map[string]any{}
	comments := f.comments[repo][p.ID]
	add := func(after bool) {
		for i := len(comments) - 1; i >= 0; i-- {
			if after == (p.State != "OPEN" && !comments[i].Created.Before(p.Decided)) {
				values = append(values, map[string]any{"pull_request": pr, "comment": commentJSON(p.ID, comments[i])})
			}
		}
	}
	add(true)
	if p.State != "OPEN" {
		values = append(values, update(p.State, p.Decided))
	}
	add(false)
	return f.bitbucketPage(r, append(values, update("OPEN", p.Created)), 50)
}

func (f *Forge) serveGitHubCommits(mux *http.ServeMux) {
	const repository = "/github/repos/{workspace}/{repo_slug}"
	mux.HandleFunc("GET "+repository+"/pulls/{id}/commits", f.githubAPI(f.githubPRCommits))
	mux.HandleFunc("GET "+repository+"/commits", f.githubAPI(f.githubCommits))
}

func (f *Forge) githubCommitList(r *http.Request, commits []loggedCommit) (int, any, *apiError) {
	from, to, next, e := f.pageOf(r, "per_page", 30, 100, len(commits))
	if e != nil {
		return 0, nil, e
	}
	values := []map[string]any{}
	for _, c := range commits[from:to] {
		values = append(values, f.githubCommitJSON(c))
	}
	if next != "" {
		return http.StatusOK, linkedPage{values, "<" + next + `>; rel="next"`}, nil
	}
	return http.StatusOK, values, nil
}

func (f *Forge) githubCommitJSON(c loggedCommit) map[string]any {
	user := any(nil)
	switch {
	case f.bots[c.hash]:
		user = map[string]any{"login": c.name + "[bot]", "type": "Bot"}
	case c.email != FactoryEmail:
		user = map[string]any{"login": c.name, "type": "User"}
	}
	return map[string]any{"sha": c.hash, "author": user, "committer": map[string]any{"login": "person", "type": "User"},
		"commit": map[string]any{"message": strings.TrimRight(c.message, "\n"),
			"author":    map[string]any{"name": c.name, "email": c.email, "date": c.authored.Format(time.RFC3339)},
			"committer": map[string]any{"name": "A person", "email": personEmail, "date": c.committed.Format(time.RFC3339)}}}
}

// githubPRCommits is oldest first, and has at most 250 commits.
func (f *Forge) githubPRCommits(r *http.Request, repo string) (int, any, *apiError) {
	p, e := f.githubPR(r, repo)
	if e != nil {
		return 0, nil, e
	}
	commits := f.prCommits(repo, p, false)
	for i, j := 0, len(commits)-1; i < j; i, j = i+1, j-1 {
		commits[i], commits[j] = commits[j], commits[i]
	}
	return f.githubCommitList(r, commits[:min(len(commits), maxGitHubPRCommits)])
}

func (f *Forge) githubCommits(r *http.Request, repo string) (int, any, *apiError) {
	query := r.URL.Query()
	revision := query.Get("sha")
	if revision == "" {
		revision = "HEAD"
	}
	commits, ok := f.log(repo, revision, "--")
	if !ok {
		return 0, nil, &apiError{status: http.StatusNotFound, message: "Not Found"}
	}
	if since := query.Get("since"); since != "" {
		at, err := time.Parse(time.RFC3339, since)
		if err != nil {
			return 0, nil, &apiError{status: http.StatusUnprocessableEntity, message: "Invalid since"}
		}
		kept := commits[:0]
		for _, c := range commits {
			if !c.committed.Before(at) {
				kept = append(kept, c)
			}
		}
		commits = kept
	}
	return f.githubCommitList(r, commits)
}

// FailPath makes each API request with path in its path fail, until a call
// with the status 0.
func (f *Forge) FailPath(path string, status int, message string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.failPaths, path)
	if status != 0 {
		f.failPaths[path] = &apiError{status: status, message: message}
	}
}

// HangPath makes each API request with path in its path wait until release
// or until its client goes.
func (f *Forge) HangPath(path string) (reached <-chan struct{}, release func()) {
	h := &hang{reached: make(chan struct{}), release: make(chan struct{})}
	f.mu.Lock()
	f.hangPaths[path] = h
	f.mu.Unlock()
	release = func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.hangPaths[path] == h {
			delete(f.hangPaths, path)
			close(h.release)
		}
	}
	f.t.Cleanup(release)
	return h.reached, release
}

// waitPath waits while HangPath holds the request, and is false when the
// client went.
func (f *Forge) waitPath(r *http.Request) bool {
	f.mu.Lock()
	var held *hang
	for path, h := range f.hangPaths {
		if strings.Contains(r.URL.Path, path) {
			held = h
		}
	}
	f.mu.Unlock()
	if held == nil {
		return true
	}
	held.once.Do(func() { close(held.reached) })
	select {
	case <-held.release:
		return true
	case <-r.Context().Done():
		return false
	}
}

func (f *Forge) failedPathLocked(u *url.URL) *apiError {
	for path, e := range f.failPaths {
		if strings.Contains(u.Path, path) {
			return e
		}
	}
	return nil
}

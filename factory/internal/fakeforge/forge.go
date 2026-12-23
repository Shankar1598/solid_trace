package fakeforge

import (
	"bytes"
	"net"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

const TokenUser = "x-token-auth"

const APITokenUser = "x-bitbucket-api-token-auth"

type Push struct {
	Repo string `json:"repo"`
	User string `json:"user"`
}

const FactoryAuthor = "factory"

type PR struct {
	ID          int       `json:"id"`
	Title       string    `json:"title"`
	Description string    `json:"description"`
	Source      string    `json:"source"`
	Destination string    `json:"destination"`
	State       string    `json:"state"`
	Author      string    `json:"author"`
	Link        string    `json:"link"`
	Created     time.Time `json:"created"`
	Updated     time.Time `json:"updated"`
	// Decided is when the PR was merged or declined.
	Decided     time.Time `json:"decided"`
	MergeCommit string    `json:"merge_commit"`
}

type Comment struct {
	ID       int       `json:"id"`
	Author   string    `json:"author"`
	Body     string    `json:"body"`
	File     string    `json:"file,omitempty"`
	Line     int       `json:"line,omitempty"`
	Parent   int       `json:"parent,omitempty"`
	Bot      bool      `json:"bot,omitempty"`
	Resolved bool      `json:"resolved"`
	Deleted  bool      `json:"deleted,omitempty"`
	Created  time.Time `json:"created"`
	Updated  time.Time `json:"updated"`
}

type Forge struct {
	Token string
	// Now is the time of new PRs, comments and commits, and of each
	// decision on a PR (nil: the real time).
	Now func() time.Time

	t       testing.TB
	root    string
	backend string
	server  *httptest.Server
	url     string

	mu             sync.Mutex
	prs            map[string][]*PR
	comments       map[string]map[int][]*Comment
	nextID         int
	failNext       *apiError
	failNextAt     string
	failAll        *apiError
	failPosts      int
	hanging        map[string]*hang
	holdNext       *hang
	refusedGit     map[string]int
	apiCalls       int
	public         map[string]bool
	personTokens   map[string]string
	apiTokens      map[string]string
	pushes         []Push
	githubRequests []string
	bots           map[string]bool
	failPaths      map[string]*apiError
	hangPaths      map[string]*hang
}

func (f *Forge) now() time.Time {
	if f.Now == nil {
		return time.Now().UTC()
	}
	return f.Now().UTC()
}

func (f *Forge) AddPersonToken(token, person string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.personTokens == nil {
		f.personTokens = map[string]string{}
	}
	f.personTokens[token] = person
}

func (f *Forge) AddAPIToken(email, token, person string) {
	f.AddPersonToken(token, person)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.apiTokens == nil {
		f.apiTokens = map[string]string{}
	}
	f.apiTokens[email] = token
}

func (f *Forge) Pushes() []Push {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Push{}, f.pushes...)
}

type hang struct {
	reached chan struct{}
	once    sync.Once
	release chan struct{}
}

func New(t testing.TB) *Forge {
	t.Helper()
	return start(t, nil, "")
}

func NewAt(t testing.TB, l net.Listener, url string) *Forge {
	t.Helper()
	return start(t, l, strings.TrimRight(url, "/"))
}

func start(t testing.TB, l net.Listener, url string) *Forge {
	t.Helper()
	execPath, err := exec.Command("git", "--exec-path").Output()
	if err != nil {
		t.Fatalf("fakeforge: git is needed: %v", err)
	}
	f := &Forge{
		Token:    "forge-token-for-tests",
		t:        t,
		root:     t.TempDir(),
		backend:  filepath.Join(strings.TrimSpace(string(execPath)), "git-http-backend"),
		prs:      map[string][]*PR{},
		comments: map[string]map[int][]*Comment{},
		hanging:  map[string]*hang{},

		bots: map[string]bool{}, failPaths: map[string]*apiError{}, hangPaths: map[string]*hang{},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/git/", f.git)
	const prs = "/2.0/repositories/{workspace}/{repo_slug}/pullrequests"
	mux.HandleFunc("POST "+prs, f.api(f.openPR))
	mux.HandleFunc("GET "+prs, f.api(f.listPRs))
	mux.HandleFunc("GET "+prs+"/{id}", f.api(f.getPR))
	mux.HandleFunc("PUT "+prs+"/{id}", f.api(f.updatePR))
	mux.HandleFunc("GET "+prs+"/{id}/comments", f.api(f.listComments))
	mux.HandleFunc("POST "+prs+"/{id}/comments", f.api(f.postComment))
	const repository = "/2.0/repositories/{workspace}/{repo_slug}"
	mux.HandleFunc("GET "+repository, f.api(f.getRepository))
	mux.HandleFunc("GET "+repository+"/refs/branches/{name...}", f.api(f.getBranch))
	mux.HandleFunc("GET "+repository+"/src/{commit}/{path...}", f.api(f.getSource))
	f.serveBitbucketCommits(mux)
	f.serveGitHub(mux)
	f.serveGitHubCommits(mux)
	f.server = httptest.NewUnstartedServer(mux)
	if l != nil {
		f.server.Listener.Close()
		f.server.Listener = l
	}
	f.server.Start()
	t.Cleanup(f.server.Close)
	f.url = f.server.URL
	if url != "" {
		f.url = url
	}
	return f
}

func (f *Forge) URL() string { return f.url }

func (f *Forge) APIURL() string { return f.url + "/2.0" }

func (f *Forge) GitURL() string { return f.url + "/git" }

func (f *Forge) CloneURL(repo string) string { return f.url + "/git/" + repo + ".git" }

func (f *Forge) AddRepo(repo string, files map[string]string) {
	f.t.Helper()
	bare := f.bare(repo)
	f.run("", "init", "--bare", "--initial-branch=main", bare)
	f.run(bare, "config", "http.receivepack", "true")
	if len(files) == 0 {
		files = map[string]string{"README.md": "# " + repo + "\n"}
	}
	f.Push(repo, "main", files, "First commit")
}

func (f *Forge) Push(repo, branch string, files map[string]string, message string) string {
	f.t.Helper()
	work := f.t.TempDir()
	f.run("", "clone", "-q", f.bare(repo), work)
	if f.gitOK(work, "rev-parse", "--verify", "-q", "refs/remotes/origin/"+branch) {
		f.run(work, "checkout", "-q", "-B", branch, "origin/"+branch)
	} else {
		f.run(work, "checkout", "-q", "-b", branch)
	}
	for name, body := range files {
		p := filepath.Join(work, name)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			f.t.Fatal(err)
		}
	}
	f.run(work, "add", "-A")
	if out, err := f.gitWith(work, "", commitDates(f.now()), "commit", "-q", "--allow-empty", "-m", message); err != nil {
		f.t.Fatalf("fakeforge: git commit: %v\n%s", err, out)
	}
	f.run(work, "push", "-q", "origin", "HEAD:refs/heads/"+branch)
	return strings.TrimSpace(f.run(work, "rev-parse", "HEAD"))
}

func (f *Forge) AddSubmodule(repo, branch, path, url, sub string) {
	f.t.Helper()
	commit := strings.TrimSpace(f.Git(sub, "rev-parse", "refs/heads/main"))
	work := f.t.TempDir()
	f.run("", "clone", "-q", "--branch", branch, f.bare(repo), work)
	modules := "[submodule \"" + path + "\"]\n\tpath = " + path + "\n\turl = " + url + "\n"
	if err := os.WriteFile(filepath.Join(work, ".gitmodules"), []byte(modules), 0o644); err != nil {
		f.t.Fatal(err)
	}
	f.run(work, "add", ".gitmodules")
	f.run(work, "update-index", "--add", "--cacheinfo", "160000,"+commit+","+path)
	f.run(work, "commit", "-q", "-m", "Add the submodule "+path)
	f.run(work, "push", "-q", "origin", "HEAD:refs/heads/"+branch)
}

func (f *Forge) RefuseRefsOutsideBranches(repo string) {
	f.t.Helper()
	hook := filepath.Join(f.bare(repo), "hooks", "pre-receive")
	script := "#!/bin/sh\nwhile read old new ref; do\n  case \"$ref\" in\n    refs/heads/*|refs/tags/*) ;;\n" +
		"    *) echo \"refusing $ref: only branches and tags can be pushed\" >&2; exit 1 ;;\n  esac\ndone\n"
	if err := os.WriteFile(hook, []byte(script), 0o755); err != nil {
		f.t.Fatal(err)
	}
}

func (f *Forge) RefusePushes(repo, message string) {
	f.t.Helper()
	hook := filepath.Join(f.bare(repo), "hooks", "pre-receive")
	script := "#!/bin/sh\ncat >/dev/null\necho '" + strings.ReplaceAll(message, "'", "") + "' >&2\nexit 1\n"
	if err := os.WriteFile(hook, []byte(script), 0o755); err != nil {
		f.t.Fatal(err)
	}
}

func (f *Forge) AcceptPushes(repo string) {
	f.t.Helper()
	if err := os.Remove(filepath.Join(f.bare(repo), "hooks", "pre-receive")); err != nil && !os.IsNotExist(err) {
		f.t.Fatal(err)
	}
}

func (f *Forge) Ref(repo, ref string) (string, bool) {
	f.t.Helper()
	out, err := f.git2(f.bare(repo), "rev-parse", "--verify", "-q", ref+"^{commit}")
	return strings.TrimSpace(out), err == nil
}

func (f *Forge) Refs(repo string) map[string]string {
	f.t.Helper()
	refs := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(f.run(f.bare(repo), "for-each-ref", "--format=%(refname) %(objectname)")), "\n") {
		if name, sha, ok := strings.Cut(line, " "); ok {
			refs[name] = sha
		}
	}
	return refs
}

func (f *Forge) File(repo, ref, path string) (string, bool) {
	f.t.Helper()
	out, err := f.git2(f.bare(repo), "show", ref+":"+path)
	return out, err == nil
}

func (f *Forge) Git(repo string, args ...string) string {
	f.t.Helper()
	return f.run(f.bare(repo), args...)
}

func (f *Forge) PRs(repo string) []PR {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []PR
	for _, p := range f.prs[repo] {
		out = append(out, *p)
	}
	return out
}

func (f *Forge) Comments(repo string, pr int) []Comment {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []Comment
	for _, c := range f.comments[repo][pr] {
		out = append(out, *c)
	}
	return out
}

func (f *Forge) PersonComments(repo string, pr int, c Comment) Comment {
	f.t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.findPR(repo, pr) == nil {
		f.t.Fatalf("fakeforge: no PR %d in %s", pr, repo)
	}
	added := f.addComment(repo, pr, c)
	f.findPR(repo, pr).Updated = added.Created
	return *added
}

func (f *Forge) Resolve(repo string, pr, comment int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.comment(repo, pr, comment).Resolved = true
}

func (f *Forge) Edit(repo string, pr, comment int, body string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.comment(repo, pr, comment)
	c.Body = body
	c.Updated = f.later(c.Updated)
}

func (f *Forge) Delete(repo string, pr, comment int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.comment(repo, pr, comment)
	c.Deleted, c.Updated = true, f.later(c.Updated)
}

func (f *Forge) SetPublic(repo string, public bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.public == nil {
		f.public = map[string]bool{}
	}
	f.public[repo] = public
}

func (f *Forge) later(t time.Time) time.Time {
	now := f.now()
	if !now.After(t) {
		now = t.Add(time.Microsecond)
	}
	return now
}

func (f *Forge) comment(repo string, pr, id int) *Comment {
	c := f.findComment(repo, pr, id)
	if c == nil {
		f.t.Fatalf("fakeforge: no comment %d on PR %d", id, pr)
	}
	return c
}

func (f *Forge) SetState(repo string, pr int, state string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p := f.findPR(repo, pr)
	if p == nil {
		f.t.Fatalf("fakeforge: no PR %d in %s", pr, repo)
	}
	p.State, p.Updated = state, f.now()
	if state != "OPEN" {
		p.Decided = p.Updated
	}
}

func (f *Forge) bare(repo string) string { return filepath.Join(f.root, repo+".git") }

func (f *Forge) run(dir string, args ...string) string {
	f.t.Helper()
	out, err := f.git2(dir, args...)
	if err != nil {
		f.t.Fatalf("fakeforge: git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return out
}

func (f *Forge) gitOK(dir string, args ...string) bool {
	_, err := f.git2(dir, args...)
	return err == nil
}

func (f *Forge) git2(dir string, args ...string) (string, error) {
	return f.gitWith(dir, "", nil, args...)
}

func (f *Forge) gitWith(dir, stdin string, env []string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader(stdin)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=A person", "GIT_AUTHOR_EMAIL=person@example.com",
		"GIT_COMMITTER_NAME=A person", "GIT_COMMITTER_EMAIL=person@example.com")
	cmd.Env = append(cmd.Env, env...)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	return out.String(), err
}

func (f *Forge) Hang(repo string) <-chan struct{} {
	h := &hang{reached: make(chan struct{}), release: make(chan struct{})}
	f.mu.Lock()
	f.hanging["/git/"+repo+".git/"] = h
	f.mu.Unlock()
	f.t.Cleanup(func() { close(h.release) })
	return h.reached
}

func (f *Forge) RefuseGit(repo string) { f.refuseGitWith(repo, http.StatusUnauthorized) }

func (f *Forge) ForbidGit(repo string) { f.refuseGitWith(repo, http.StatusForbidden) }

func (f *Forge) refuseGitWith(repo string, status int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.refusedGit == nil {
		f.refusedGit = map[string]int{}
	}
	f.refusedGit["/git/"+repo+".git/"] = status
}

func (f *Forge) AcceptGit(repo string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.refusedGit, "/git/"+repo+".git/")
}

func (f *Forge) git(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	var hung *hang
	for prefix, x := range f.hanging {
		if strings.HasPrefix(r.URL.Path, prefix) {
			hung = x
		}
	}
	f.mu.Unlock()
	if hung != nil {
		hung.once.Do(func() { close(hung.reached) })
		select {
		case <-r.Context().Done():
		case <-hung.release:
		}
		return
	}
	f.mu.Lock()
	refused := 0
	for prefix, status := range f.refusedGit {
		if strings.HasPrefix(r.URL.Path, prefix) {
			refused = status
		}
	}
	pusher := ""
	switch user, password, ok := r.BasicAuth(); {
	case !ok:
	case (user == TokenUser || user == GitHubTokenUser) && password == f.Token:
		pusher = FactoryAuthor
	case user == APITokenUser:
		pusher = f.personTokens[password]
	}
	if pusher != "" && refused == 0 && r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/git-receive-pack") {
		repo, _, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/git/"), ".git/")
		f.pushes = append(f.pushes, Push{Repo: repo, User: pusher})
	}
	f.mu.Unlock()
	if pusher != "" && refused == http.StatusForbidden {
		http.Error(w, "the token lacks a permission", http.StatusForbidden)
		return
	}
	if pusher == "" || refused != 0 {
		w.Header().Set("WWW-Authenticate", `Basic realm="fake forge"`)
		http.Error(w, "the token is not valid", http.StatusUnauthorized)
		return
	}
	h := &cgi.Handler{
		Path: f.backend,
		Root: "/git",
		Env:  []string{"GIT_PROJECT_ROOT=" + f.root, "GIT_HTTP_EXPORT_ALL=1", "REMOTE_USER=" + pusher},
	}
	h.ServeHTTP(w, r)
}

package recorder

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
)

type Organization struct {
	ID   int64  `json:"id"`
	Slug string `json:"slug"`
	Name string `json:"name"`
	Role string `json:"role"`
}

type Answer struct {
	TokenType     string         `json:"token_type,omitempty"`
	Sub           string         `json:"sub"`
	Username      string         `json:"username"`
	Name          string         `json:"name,omitempty"`
	Scope         string         `json:"scope"`
	Exp           int64          `json:"exp,omitempty"`
	Organizations []Organization `json:"organizations"`
}

type Call struct {
	Method        string
	Path          string
	Authorization string
	Form          url.Values
	Body          []byte
}

type Recorder struct {
	CallerToken string
	server      *httptest.Server

	mu             sync.Mutex
	answers        map[string]Answer
	calls          []Call
	projects       map[string][]Project
	runEvents      []map[string]any
	eventStoreDown bool
	dispatcherURL  string

	refuseChildren    int
	refuseChildrenFor int
	refuseScopes      map[string]int
	refuseComments    int
	comments          []IssueComment
	children          []*ChildToken
	uploads           []Upload
	artifacts         []*Artifact
	files             map[string]map[string]*storedFile
	hangIngest        chan struct{}
	refusePaths       map[string]bool
	notReady          int
	downloads         int
	failing           int
	flagged           map[string]map[string]string
	totals            map[string]SessionTotals
	totalsNotComplete bool
	failTotals        int
}

const RunEventsPath = "/api/agent/v1/run-events"

const CapturedRepositoriesPath = "/api/agent/v1/captured-repositories"

type Project struct {
	ID   int64  `json:"id"`
	Slug string `json:"slug"`
	Name string `json:"name"`
}

func New(callerToken string) *Recorder {
	r := &Recorder{CallerToken: callerToken, answers: map[string]Answer{}, projects: map[string][]Project{},
		files: map[string]map[string]*storedFile{}, refuseScopes: map[string]int{}, totals: map[string]SessionTotals{}}
	r.server = httptest.NewServer(http.HandlerFunc(r.serve))
	return r
}

func (r *Recorder) URL() string { return r.server.URL }

func (r *Recorder) Close() { r.server.Close() }

func (r *Recorder) Token(token string, answer Answer) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.answers[token] = answer
}

func (r *Recorder) Revoke(token string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.answers, token)
}

func (r *Recorder) SetProject(organization string, project Project) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.removeProject(organization, project.ID)
	r.projects[organization] = append(r.projects[organization], project)
}

func (r *Recorder) DeleteProject(organization string, id int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.removeProject(organization, id)
}

func (r *Recorder) removeProject(organization string, id int64) {
	kept := r.projects[organization][:0:0]
	for _, p := range r.projects[organization] {
		if p.ID != id {
			kept = append(kept, p)
		}
	}
	r.projects[organization] = kept
}

// SetDispatcherURL sets the Organizations' Dispatcher URL, which the
// captured repositories answer gives.
func (r *Recorder) SetDispatcherURL(url string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.dispatcherURL = url
}

func (r *Recorder) EventStoreDown(down bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.eventStoreDown = down
}

func (r *Recorder) HangIngest(hang bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	switch {
	case hang && r.hangIngest == nil:
		r.hangIngest = make(chan struct{})
	case !hang && r.hangIngest != nil:
		close(r.hangIngest)
		r.hangIngest = nil
	}
}

func (r *Recorder) RunEvents() []map[string]any {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]map[string]any(nil), r.runEvents...)
}

func (r *Recorder) Calls() []Call {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]Call(nil), r.calls...)
}

func (r *Recorder) CallsTo(path string) []Call {
	var found []Call
	for _, c := range r.Calls() {
		if c.Path == path {
			found = append(found, c)
		}
	}
	return found
}

func (r *Recorder) serve(w http.ResponseWriter, req *http.Request) {
	body, _ := io.ReadAll(io.LimitReader(req.Body, 10<<20))
	call := Call{Method: req.Method, Path: req.URL.Path, Authorization: req.Header.Get("Authorization"), Body: body}
	if form, err := url.ParseQuery(string(body)); err == nil {
		call.Form = form
	}
	r.mu.Lock()
	r.calls = append(r.calls, call)
	answer, active := r.answers[call.Form.Get("token")]
	_, callerActive := r.answers[r.CallerToken]
	r.mu.Unlock()

	w.Header().Set("Content-Type", "application/json")
	if req.Method == http.MethodPost && req.URL.Path == "/oauth/token" {
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "invalid_grant"})
		return
	}
	if req.Method == http.MethodPost && req.URL.Path == RunEventsPath {
		r.serveRunEvents(w, call)
		return
	}
	if req.URL.Path == ChildTokensPath || strings.HasPrefix(req.URL.Path, ChildTokensPath+"/") {
		r.serveChildTokens(w, req, call)
		return
	}
	if req.URL.Path == IssueCommentsPath {
		r.serveIssueComments(w, call)
		return
	}
	if req.Method == http.MethodGet && req.URL.Path == CapturedRepositoriesPath {
		r.serveCapturedRepositories(w, call)
		return
	}
	if req.Method == http.MethodGet && req.URL.Path == SessionTotalsPath {
		r.serveSessionTotals(w, req, call)
		return
	}
	if strings.HasPrefix(req.URL.Path, AgentSessionsPath) {
		r.mu.Lock()
		hang := r.hangIngest
		r.mu.Unlock()
		if hang != nil {
			select {
			case <-hang:
			case <-req.Context().Done():
				return
			}
		}
		r.serveAgentSessions(w, req, call)
		return
	}
	if strings.HasPrefix(req.URL.Path, ArtifactsPath) {
		r.changeArtifact(w, req, call)
		return
	}
	if req.Method == http.MethodPost && req.URL.Path == "/mcp" {
		r.serveMCP(w, call)
		return
	}
	if req.Method != http.MethodPost || req.URL.Path != "/oauth/introspect" {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if call.Authorization != "Bearer "+r.CallerToken || !callerActive {
		w.Header().Set("WWW-Authenticate", `Bearer error="invalid_token"`)
		w.WriteHeader(http.StatusUnauthorized)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "invalid_token"})
		return
	}
	if !active {
		_ = json.NewEncoder(w).Encode(map[string]bool{"active": false})
		return
	}
	_ = json.NewEncoder(w).Encode(struct {
		Active bool `json:"active"`
		Answer
	}{true, answer})
}

func (r *Recorder) serveCapturedRepositories(w http.ResponseWriter, call Call) {
	token, _ := strings.CutPrefix(call.Authorization, "Bearer ")
	r.mu.Lock()
	answer, active := r.answers[token]
	dispatcherURL := r.dispatcherURL
	r.mu.Unlock()
	if token == "" || !active || len(answer.Organizations) == 0 {
		answerJSON(w, http.StatusUnauthorized, map[string]string{"error": "the token is unknown or revoked"})
		return
	}
	org := answer.Organizations[0]
	answerJSON(w, http.StatusOK, map[string]any{
		"organization":           map[string]string{"name": org.Name, "slug": org.Slug, "dispatcher_url": dispatcherURL},
		"captured_repositories":  []string{},
		"task_list_repositories": []string{},
	})
}

func (r *Recorder) serveMCP(w http.ResponseWriter, call Call) {
	token, _ := strings.CutPrefix(call.Authorization, "Bearer ")
	r.mu.Lock()
	answer, active := r.answers[token]
	r.mu.Unlock()
	if token == "" || !active {
		w.WriteHeader(http.StatusUnauthorized)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "Send an API token as Authorization: Bearer st_…."})
		return
	}
	scopes := strings.Fields(answer.Scope)
	if !slices.Contains(scopes, "mcp:read") && !slices.Contains(scopes, "mcp") {
		w.WriteHeader(http.StatusForbidden)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "The MCP server needs the mcp or mcp:read scope."})
		return
	}
	var request struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params struct {
			Name      string            `json:"name"`
			Arguments map[string]string `json:"arguments"`
		} `json:"params"`
	}
	if err := json.Unmarshal(call.Body, &request); err != nil || request.Method != "tools/call" ||
		request.Params.Name != "list_projects" {
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": request.ID,
			"error": map[string]any{"code": -32601, "message": "the recorder answers only tools/call list_projects"}})
		return
	}
	slug := request.Params.Arguments["organization"]
	known := slices.ContainsFunc(answer.Organizations, func(o Organization) bool { return o.Slug == slug })
	text, isError := "No Organization "+slug+" for this token.", true
	if known {
		r.mu.Lock()
		projects := append([]Project{}, r.projects[slug]...)
		r.mu.Unlock()
		body, _ := json.Marshal(map[string]any{"organization": slug, "projects": projects})
		text, isError = string(body)+"\nConsole: "+r.URL()+"/"+slug+"/projects", false
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": request.ID, "result": map[string]any{
		"content": []map[string]string{{"type": "text", "text": text}}, "isError": isError}})
}

func (r *Recorder) serveRunEvents(w http.ResponseWriter, call Call) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.eventStoreDown {
		w.Header().Set("Retry-After", "5")
		w.WriteHeader(http.StatusServiceUnavailable)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "the recorder's EventStore is down"})
		return
	}
	_, active := r.answers[r.CallerToken]
	if call.Authorization != "Bearer "+r.CallerToken || !active {
		w.WriteHeader(http.StatusUnauthorized)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "invalid_token"})
		return
	}
	var logs []map[string]any
	if err := json.Unmarshal(call.Body, &logs); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "the recorder takes a JSON array of Logs"})
		return
	}
	r.runEvents = append(r.runEvents, logs...)
	_ = json.NewEncoder(w).Encode(map[string]int{"accepted": len(logs), "dropped": 0, "truncated": 0})
}

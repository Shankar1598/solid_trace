package fake

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const ClientID = "solidtrace-cli"

const AccessTokenLasts = time.Hour

const ReuseWindow = 60 * time.Second

type Organization struct {
	Name          string
	Slug          string
	DispatcherURL string
	// OlderServer leaves dispatcher_url out of the answer, as a server
	// from before the field does.
	OlderServer  bool
	Repositories []string
	TaskLists    []string
}

type AuthorizeRequest struct {
	Query url.Values
}

type grant struct {
	org     string
	scope   string
	revoked bool
}

type accessToken struct {
	grant   *grant
	expires time.Time
}

type refreshToken struct {
	grant    *grant
	resource string
	used     bool
	usedAt   time.Time
	next     pair
}

type pair struct {
	access, refresh, scope string
}

type authCode struct {
	grant     *grant
	challenge string
	redirect  string
	resource  string
	used      bool
}

type deviceCode struct {
	userCode string
	resource string
	scope    string
	grant    *grant
	denied   bool
	expires  time.Time
	polls    int
}

type OAuth struct {
	Server *httptest.Server

	mu                 sync.Mutex
	Now                func() time.Time
	Organizations      map[string]*Organization
	Pick               string
	Deny               bool
	Iss                string
	ApproveAfterPolls  int
	SlowDownAt         int
	DeviceExpiresIn    int
	RefreshDown        bool
	DropRefreshAnswers int
	TokenEndpoint      string
	Issuer             string
	IngestURL          string
	EditMetadata       func(meta map[string]any)

	Authorizations   []AuthorizeRequest
	DeviceRequests   []url.Values
	TokenRequests    []url.Values
	RefreshRequests  int
	SentRefreshToken []string
	Polls            []time.Time

	grants  []*grant
	access  map[string]*accessToken
	refresh map[string]*refreshToken
	codes   map[string]*authCode
	devices map[string]*deviceCode
}

func NewOAuth(orgs ...Organization) *OAuth {
	f := &OAuth{
		Now:             time.Now,
		Organizations:   map[string]*Organization{},
		DeviceExpiresIn: 600,
		access:          map[string]*accessToken{},
		refresh:         map[string]*refreshToken{},
		codes:           map[string]*authCode{},
		devices:         map[string]*deviceCode{},
	}
	for i := range orgs {
		org := orgs[i]
		f.Organizations[org.Slug] = &org
		if f.Pick == "" {
			f.Pick = org.Slug
		}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/oauth-authorization-server", f.metadata)
	mux.HandleFunc("GET /oauth/authorize", f.authorize)
	mux.HandleFunc("POST /oauth/token", f.token)
	mux.HandleFunc("POST /oauth/device_authorization", f.deviceAuthorization)
	f.Server = httptest.NewServer(mux)
	return f
}

func (f *OAuth) Close() { f.Server.Close() }

func (f *OAuth) URL() string { return f.Server.URL }

func (f *OAuth) Resource() string { return f.URL() + "/factory" }

func (f *OAuth) Lock()   { f.mu.Lock() }
func (f *OAuth) Unlock() { f.mu.Unlock() }

func (f *OAuth) Check(secret string) (*Organization, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	token := f.access[secret]
	if token == nil || token.grant.revoked || !f.Now().Before(token.expires) {
		return nil, false
	}
	return f.Organizations[token.grant.org], true
}

func (f *OAuth) AccessToken(slug string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	g := &grant{org: slug}
	f.grants = append(f.grants, g)
	return f.newPair(g, f.Resource()).access
}

func (f *OAuth) RevokeGrants() {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, g := range f.grants {
		g.revoked = true
	}
}

func (f *OAuth) ExpireAccessTokens() {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, token := range f.access {
		token.expires = f.Now()
	}
}

func (f *OAuth) GrantRevoked() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, g := range f.grants {
		if g.revoked {
			return true
		}
	}
	return false
}

func (f *OAuth) DeviceCodes() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var codes []string
	for _, d := range f.devices {
		codes = append(codes, d.userCode)
	}
	return codes
}

func (f *OAuth) issuer() string {
	if f.Issuer != "" {
		return f.Issuer
	}
	return f.URL()
}

func (f *OAuth) metadata(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	issuer, tokenEndpoint, ingestURL, edit := f.issuer(), f.TokenEndpoint, f.IngestURL, f.EditMetadata
	f.mu.Unlock()
	if tokenEndpoint == "" {
		tokenEndpoint = issuer + "/oauth/token"
	}
	meta := map[string]any{
		"issuer":                                         issuer,
		"authorization_endpoint":                         issuer + "/oauth/authorize",
		"token_endpoint":                                 tokenEndpoint,
		"revocation_endpoint":                            issuer + "/oauth/revoke",
		"device_authorization_endpoint":                  issuer + "/oauth/device_authorization",
		"code_challenge_methods_supported":               []string{"S256"},
		"authorization_response_iss_parameter_supported": true,
	}
	if ingestURL != "" {
		meta["solidtrace_ingest_url"] = ingestURL
	}
	if edit != nil {
		edit(meta)
	}
	writeJSON(w, http.StatusOK, meta)
}

func (f *OAuth) authorize(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	q := r.URL.Query()
	f.Authorizations = append(f.Authorizations, AuthorizeRequest{Query: q})
	redirect, err := url.Parse(q.Get("redirect_uri"))
	if err != nil || q.Get("client_id") != ClientID || redirect.Hostname() != "127.0.0.1" || redirect.Path != "/callback" {
		http.Error(w, "bad client or redirect", http.StatusBadRequest)
		return
	}
	answer := url.Values{}
	if state := q.Get("state"); state != "" {
		answer.Set("state", state)
	}
	iss := f.Iss
	if iss == "" {
		iss = f.issuer()
	}
	answer.Set("iss", iss)
	if q.Get("code_challenge_method") != "S256" || q.Get("code_challenge") == "" || q.Get("response_type") != "code" {
		answer.Set("error", "invalid_request")
	} else if f.Deny {
		answer.Set("error", "access_denied")
	} else {
		g := &grant{org: f.Pick, scope: q.Get("scope")}
		f.grants = append(f.grants, g)
		code := random()
		f.codes[code] = &authCode{grant: g, challenge: q.Get("code_challenge"), redirect: q.Get("redirect_uri"),
			resource: q.Get("resource")}
		answer.Set("code", code)
	}
	redirect.RawQuery = answer.Encode()
	http.Redirect(w, r, redirect.String(), http.StatusFound)
}

func (f *OAuth) deviceAuthorization(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	_ = r.ParseForm()
	f.DeviceRequests = append(f.DeviceRequests, r.PostForm)
	if r.PostForm.Get("client_id") != ClientID {
		oauthError(w, http.StatusUnauthorized, "invalid_client")
		return
	}
	code := random()
	userCode := fmt.Sprintf("WDJB-%04d", len(f.devices)+1)
	f.devices[code] = &deviceCode{userCode: userCode, resource: r.PostForm.Get("resource"), scope: r.PostForm.Get("scope"),
		expires: f.Now().Add(time.Duration(f.DeviceExpiresIn) * time.Second)}
	writeJSON(w, http.StatusOK, map[string]any{
		"device_code":      code,
		"user_code":        userCode,
		"verification_uri": f.issuer() + "/device",
		"expires_in":       f.DeviceExpiresIn,
		"interval":         5,
	})
}

func (f *OAuth) token(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	_ = r.ParseForm()
	form := r.PostForm
	f.TokenRequests = append(f.TokenRequests, form)
	if form.Get("client_id") != ClientID {
		oauthError(w, http.StatusUnauthorized, "invalid_client")
		return
	}
	switch form.Get("grant_type") {
	case "authorization_code":
		code := f.codes[form.Get("code")]
		if code == nil {
			oauthError(w, http.StatusBadRequest, "invalid_grant")
			return
		}
		if code.used {
			code.grant.revoked = true
			oauthError(w, http.StatusBadRequest, "invalid_grant")
			return
		}
		sum := sha256.Sum256([]byte(form.Get("code_verifier")))
		if base64.RawURLEncoding.EncodeToString(sum[:]) != code.challenge || form.Get("redirect_uri") != code.redirect ||
			(form.Get("resource") != "" && form.Get("resource") != code.resource) {
			oauthError(w, http.StatusBadRequest, "invalid_grant")
			return
		}
		code.used = true
		f.issue(w, code.grant, code.resource)
	case "refresh_token":
		f.RefreshRequests++
		f.SentRefreshToken = append(f.SentRefreshToken, form.Get("refresh_token"))
		if f.RefreshDown {
			http.Error(w, "down", http.StatusServiceUnavailable)
			return
		}
		token := f.refresh[form.Get("refresh_token")]
		if token == nil || token.grant.revoked {
			oauthError(w, http.StatusBadRequest, "invalid_grant")
			return
		}
		if token.used && f.Now().Sub(token.usedAt) < ReuseWindow {
			f.answer(w, token.next)
			return
		}
		if token.used {
			token.grant.revoked = true
			oauthError(w, http.StatusBadRequest, "invalid_grant")
			return
		}
		token.used, token.usedAt = true, f.Now()
		token.next = f.newPair(token.grant, token.resource)
		if f.DropRefreshAnswers > 0 {
			f.DropRefreshAnswers--
			if conn, _, err := http.NewResponseController(w).Hijack(); err == nil {
				conn.Close()
				return
			}
		}
		f.answer(w, token.next)
	case "urn:ietf:params:oauth:grant-type:device_code":
		f.Polls = append(f.Polls, f.Now())
		device := f.devices[form.Get("device_code")]
		if device == nil {
			oauthError(w, http.StatusBadRequest, "invalid_grant")
			return
		}
		device.polls++
		switch {
		case !f.Now().Before(device.expires):
			oauthError(w, http.StatusBadRequest, "expired_token")
		case f.SlowDownAt == device.polls:
			oauthError(w, http.StatusBadRequest, "slow_down")
		case device.polls <= f.ApproveAfterPolls:
			oauthError(w, http.StatusBadRequest, "authorization_pending")
		case f.Deny:
			oauthError(w, http.StatusBadRequest, "access_denied")
		case device.grant != nil:
			oauthError(w, http.StatusBadRequest, "invalid_grant")
		default:
			device.grant = &grant{org: f.Pick, scope: device.scope}
			f.grants = append(f.grants, device.grant)
			f.issue(w, device.grant, device.resource)
		}
	default:
		oauthError(w, http.StatusBadRequest, "unsupported_grant_type")
	}
}

func (f *OAuth) issue(w http.ResponseWriter, g *grant, resource string) {
	f.answer(w, f.newPair(g, resource))
}

func (f *OAuth) newPair(g *grant, resource string) pair {
	p := pair{access: "sto_" + random(), refresh: "str_" + random(), scope: g.scope}
	f.access[p.access] = &accessToken{grant: g, expires: f.Now().Add(AccessTokenLasts)}
	f.refresh[p.refresh] = &refreshToken{grant: g, resource: resource}
	return p
}

func (f *OAuth) answer(w http.ResponseWriter, p pair) {
	writeJSON(w, http.StatusOK, map[string]any{
		"access_token":  p.access,
		"token_type":    "Bearer",
		"expires_in":    int(AccessTokenLasts / time.Second),
		"refresh_token": p.refresh,
		"scope":         p.scope,
	})
}

type AgentAPI struct {
	Server *httptest.Server
	OAuth  *OAuth

	mu                sync.Mutex
	Version           string
	MinimumVersion    string
	RefuseTokens      bool
	Calls             int
	UserAgents        []string
	Down              bool
	UploadsDown       bool
	Refuse            map[string]int
	UploadDelay       time.Duration
	Requests          []Request
	Sessions          map[string]*Session
	ConsoleURL        string
	NoArtifacts       bool
	ArtifactLimit     int
	DownloadNotReady  int
	DownloadLeavesOut string
	DownloadBusy      int
	DownloadCutAfter  string
	DownloadsClosed   int
	Downloads         int

	artifacts     map[string]*Artifact
	artifactOrder []string
}

type Request struct {
	Method    string
	SessionID string
	Query     url.Values
	Body      []byte
	Status    int
}

type Session struct {
	Harness, Repository, Folder string
	Organization                string
	AnotherPerson               bool
	RunID                       string
	Files                       map[string]*File
}

type File struct {
	Version     uint32
	End         uint64
	ContentHash string
	Bytes       []byte
	Cut         bool
	Partial     bool
	Versions    int
}

const BodyLimit = 32 << 20

func (f *AgentAPI) Uploads() []Request {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []Request
	for _, r := range f.Requests {
		if r.Method == http.MethodPost && r.Status == http.StatusOK {
			out = append(out, r)
		}
	}
	return out
}

func (f *AgentAPI) AllRequests() []Request {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Request(nil), f.Requests...)
}

func (f *AgentAPI) Stored(sessionID, path string) *File {
	f.mu.Lock()
	defer f.mu.Unlock()
	s := f.Sessions[sessionID]
	if s == nil || s.Files[path] == nil {
		return nil
	}
	c := *s.Files[path]
	c.Bytes = append([]byte(nil), c.Bytes...)
	return &c
}

func (f *AgentAPI) StoredSession(sessionID string) *Session {
	f.mu.Lock()
	defer f.mu.Unlock()
	if s := f.Sessions[sessionID]; s != nil {
		c := *s
		c.Files = nil
		return &c
	}
	return nil
}

func NewAgentAPI(oauth *OAuth) *AgentAPI {
	f := &AgentAPI{OAuth: oauth}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/agent/v1/captured-repositories", f.capturedRepositories)
	mux.HandleFunc("GET /api/agent/v1/agent-sessions/{id}/files", f.files)
	mux.HandleFunc("POST /api/agent/v1/agent-sessions/{id}/files", f.upload)
	mux.HandleFunc("POST /api/agent/v1/agent-sessions/{id}/artifacts", f.addArtifact)
	mux.HandleFunc("PATCH /api/agent/v1/artifacts/{id}", f.changeArtifact)
	mux.HandleFunc("DELETE /api/agent/v1/artifacts/{id}", f.deleteArtifact)
	mux.HandleFunc("GET /api/agent/v1/agent-sessions/{id}/download", f.download)
	f.Server = httptest.NewServer(mux)
	return f
}

func (f *AgentAPI) Close() { f.Server.Close() }

func (f *AgentAPI) URL() string { return f.Server.URL }

func (f *AgentAPI) Set(change func(*AgentAPI)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	change(f)
}

func (f *AgentAPI) check(w http.ResponseWriter, r *http.Request) *Organization {
	f.mu.Lock()
	version, minimum, refuse, down := f.Version, f.MinimumVersion, f.RefuseTokens, f.Down
	f.mu.Unlock()
	if version != "" {
		w.Header().Set("SolidTrace-Version", version)
	}
	if down {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "The fake is down."})
		return nil
	}
	if minimum != "" && olderThan(r.UserAgent(), minimum) {
		writeJSON(w, http.StatusUpgradeRequired, map[string]any{
			"error":           "This solidtrace is too old for this server. Install " + minimum + " or later.",
			"minimum_version": minimum,
		})
		return nil
	}
	secret, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "Send a token."})
		return nil
	}
	org, ok := f.OAuth.Check(secret)
	if !ok || org == nil || refuse {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "The token is wrong, expired or revoked."})
		return nil
	}
	return org
}

func (f *AgentAPI) capturedRepositories(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.Calls++
	f.UserAgents = append(f.UserAgents, r.UserAgent())
	f.mu.Unlock()
	org := f.check(w, r)
	if org == nil {
		return
	}
	repositories := org.Repositories
	if repositories == nil {
		repositories = []string{}
	}
	taskLists := org.TaskLists
	if taskLists == nil {
		taskLists = []string{}
	}
	organization := map[string]any{"name": org.Name, "slug": org.Slug, "dispatcher_url": org.DispatcherURL}
	if org.OlderServer {
		delete(organization, "dispatcher_url")
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"organization":           organization,
		"captured_repositories":  repositories,
		"task_list_repositories": taskLists,
	})
}

func olderThan(userAgent, minimum string) bool {
	client, ok := strings.CutPrefix(strings.Fields(userAgent + " ")[0], "solidtrace/")
	if !ok {
		return false
	}
	a, okA := parts(client)
	b, okB := parts(minimum)
	if !okA || !okB {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return a[i] < b[i]
		}
	}
	return false
}

func parts(v string) ([3]int, bool) {
	var out [3]int
	v = strings.TrimPrefix(v, "v")
	v, _, _ = strings.Cut(v, "-")
	fields := strings.Split(v, ".")
	if len(fields) != 3 {
		return out, false
	}
	for i, field := range fields {
		n, err := strconv.Atoi(field)
		if err != nil {
			return out, false
		}
		out[i] = n
	}
	return out, true
}

func random() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func oauthError(w http.ResponseWriter, status int, code string) {
	writeJSON(w, status, map[string]any{"error": code, "error_description": "The fake server says " + code + "."})
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

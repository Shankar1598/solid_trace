package factorytest

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/solidtrace/cli/command"
	"github.com/solidtrace/cli/credentials"
	"github.com/solidtrace/cli/dispatcherapi"
	"github.com/solidtrace/factory/dispatcher"
	"github.com/solidtrace/factory/internal/fakeforge"
	"github.com/solidtrace/factory/internal/fakelinear"
	"github.com/solidtrace/factory/internal/fakenotion"
	"github.com/solidtrace/factory/internal/fakesource"
	"github.com/solidtrace/factory/internal/faketracker"
	"github.com/solidtrace/factory/internal/recorder"
)

const DispatcherToken = "stk_dispatcher"

type Clock struct {
	mu         sync.Mutex
	now        time.Time
	moving     sync.Mutex
	machines   string
	held       bool
	beforeMove func(next time.Time)
	real       bool
}

func (c *Clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.real {
		return time.Now()
	}
	return c.now
}

func (c *Clock) Advance(d time.Duration) {
	if c.real {
		panic("factorytest: a RealClock does not move")
	}
	c.moving.Lock()
	defer c.moving.Unlock()
	c.mu.Lock()
	next, before := c.now.Add(d), c.beforeMove
	c.mu.Unlock()
	if before != nil {
		before(next)
	}
	c.mu.Lock()
	c.now = next
	now, machines, held := c.now, c.machines, c.held
	c.mu.Unlock()
	if machines != "" && !held {
		writeClock(machines, now)
	}
}

func writeClock(path string, now time.Time) {
	if err := os.WriteFile(path+".new", []byte(now.Format(time.RFC3339Nano)), 0o600); err != nil {
		panic("factorytest: write the machines' clock: " + err.Error())
	}
	if err := os.Rename(path+".new", path); err != nil {
		panic("factorytest: write the machines' clock: " + err.Error())
	}
}

type Env struct {
	t          testing.TB
	SolidTrace *recorder.Recorder
	Forge      *fakeforge.Forge
	Clock      *Clock
	Config     dispatcher.Config
	Version    string
	Runner     *Runner
	Proxy      *Proxy
	Source     *fakesource.Source
	Tracker    *faketracker.Tracker
	Linear     *fakelinear.Linear
	Notion     *fakenotion.Notion
	runner     dispatcher.Runner
	http       *http.Client

	current      atomic.Pointer[dispatcher.Dispatcher]
	server       *httptest.Server
	webhooks     *httptest.Server
	people       int
	logs         lockedBuffer
	projects     int64
	admin        *Person
	afterStart   []func()
	checked      atomic.Pointer[time.Time]
	closeChecked atomic.Pointer[time.Time]
	squid        string
	failsMu      sync.Mutex
	fails        map[string][]int
	tasksMu      sync.Mutex
	tasks        map[string]dispatcherapi.Task
}

func (e *Env) Task(execution string) dispatcherapi.Task {
	e.tasksMu.Lock()
	defer e.tasksMu.Unlock()
	return e.tasks[execution]
}

func (e *Env) serveTask(w http.ResponseWriter, r *http.Request, execution string) {
	answer := httptest.NewRecorder()
	e.current.Load().Handler().ServeHTTP(answer, r)
	if answer.Code == http.StatusOK {
		var task dispatcherapi.Task
		if err := json.Unmarshal(answer.Body.Bytes(), &task); err != nil {
			e.t.Errorf("the task of %s is not JSON: %v", execution, err)
		}
		e.tasksMu.Lock()
		if e.tasks == nil {
			e.tasks = map[string]dispatcherapi.Task{}
		}
		e.tasks[execution] = task
		e.tasksMu.Unlock()
	}
	maps.Copy(w.Header(), answer.Header())
	w.WriteHeader(answer.Code)
	_, _ = w.Write(answer.Body.Bytes())
}

func (e *Env) FailExecutionCalls(verb string, statuses ...int) {
	e.failsMu.Lock()
	defer e.failsMu.Unlock()
	if e.fails == nil {
		e.fails = map[string][]int{}
	}
	e.fails[verb] = append(e.fails[verb], statuses...)
}

func (e *Env) FailingCalls(verb string) int {
	e.failsMu.Lock()
	defer e.failsMu.Unlock()
	return len(e.fails[verb])
}

func (e *Env) failCall(w http.ResponseWriter, r *http.Request) bool {
	rest, ok := strings.CutPrefix(r.URL.Path, dispatcherapi.Path+"/executions/")
	_, verb, _ := strings.Cut(rest, "/")
	if !ok || verb == "" {
		return false
	}
	e.failsMu.Lock()
	statuses := e.fails[verb]
	if len(statuses) == 0 {
		e.failsMu.Unlock()
		return false
	}
	status := statuses[0]
	e.fails[verb] = statuses[1:]
	e.failsMu.Unlock()
	if status == 0 {
		panic(http.ErrAbortHandler)
	}
	http.Error(w, `{"error":"the test fails this call"}`, status)
	return true
}

var MachineKinds = []dispatcher.MachineKind{{Name: "standard", MemoryMB: 12288}, {Name: "large", MemoryMB: 28672}}

const DefaultAllowlist = "# The default list.\napi.anthropic.com\n.bitbucket.org\n\nproxy.golang.org\n"

func (e *Env) Allowlist() string {
	data, _ := os.ReadFile(e.Config.SquidAllowlist)
	var lines []string
	for _, line := range strings.Split(string(data), "\n") {
		if line != "" && !strings.HasPrefix(line, "#") {
			lines = append(lines, line)
		}
	}
	return strings.Join(lines, "\n")
}

func (e *Env) SquidReloads() int {
	data, _ := os.ReadFile(filepath.Join(e.squid, "reloads"))
	return strings.Count(string(data), "reload\n")
}

const scheduleEvery = 5 * time.Millisecond

func (e *Env) CheckSchedules() {
	e.t.Helper()
	now := e.Clock.Now()
	deadline := time.Now().Add(10 * time.Second)
	for {
		if at := e.checked.Load(); at != nil && !at.Before(now) {
			return
		}
		if time.Now().After(deadline) {
			e.t.Fatalf("the schedule loop did no pass at %s after 10 s\nDispatcher log:\n%s", now, e.Logs())
		}
		time.Sleep(time.Millisecond)
	}
}

func (e *Env) CheckClosedRuns() {
	e.t.Helper()
	now := e.Clock.Now()
	deadline := time.Now().Add(10 * time.Second)
	for {
		if at := e.closeChecked.Load(); at != nil && !at.Before(now) {
			return
		}
		if time.Now().After(deadline) {
			e.t.Fatalf("the close loop did no pass at %s after 10 s\nDispatcher log:\n%s", now, e.Logs())
		}
		time.Sleep(time.Millisecond)
	}
}

func (e *Env) RestartAfter(d time.Duration) {
	e.t.Helper()
	if err := e.current.Load().Close(); err != nil {
		e.t.Fatalf("stop the Dispatcher: %v", err)
	}
	e.Clock.Advance(d)
	e.start()
}

const EncryptionKey = "AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8="

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func (e *Env) Logs() string { return e.logs.String() }

const eventRetry = 50 * time.Millisecond

const backstopEvery = 20 * time.Millisecond

func (e *Env) RunEvents(runID string) []map[string]any {
	bySeq := map[float64]map[string]any{}
	var seqs []float64
	for _, ev := range e.SolidTrace.RunEvents() {
		seq, _ := ev["run.seq"].(float64)
		if ev["run.id"] != runID || bySeq[seq] != nil {
			continue
		}
		bySeq[seq] = ev
		seqs = append(seqs, seq)
	}
	slices.Sort(seqs)
	events := make([]map[string]any, len(seqs))
	for i, seq := range seqs {
		events[i] = bySeq[seq]
	}
	return events
}

func (e *Env) ArrivalSeqs(runID string) []int {
	seen := map[float64]bool{}
	var seqs []int
	for _, ev := range e.SolidTrace.RunEvents() {
		seq, _ := ev["run.seq"].(float64)
		if ev["run.id"] != runID || seen[seq] {
			continue
		}
		seen[seq] = true
		seqs = append(seqs, int(seq))
	}
	return seqs
}

func (e *Env) WaitForRunEvents(runID string, n int) []map[string]any {
	e.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		events := e.RunEvents(runID)
		if len(events) >= n {
			return events
		}
		if time.Now().After(deadline) {
			e.t.Fatalf("SolidTrace has %d run events of %s, not %d, after 10 s: %v\nDispatcher log:\n%s",
				len(events), runID, n, events, e.Logs())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (e *Env) WaitForWarning(text string) map[string]any {
	e.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		for _, ev := range e.SolidTrace.RunEvents() {
			if message, _ := ev["message"].(string); ev["run.id"] == nil && strings.Contains(message, text) {
				return ev
			}
		}
		if time.Now().After(deadline) {
			e.t.Fatalf("SolidTrace has no warning with %q after 10 s: %v", text, e.SolidTrace.RunEvents())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (e *Env) Project(slug string) recorder.Project {
	e.t.Helper()
	return e.projectOn(slug, "bitbucket.org", dispatcherapi.ForgeBitbucket, ForgeConnection)
}

func (e *Env) GitHubProject(slug string) recorder.Project {
	e.t.Helper()
	return e.projectOn(slug, "github.com", dispatcherapi.ForgeGitHub, GitHubConnection)
}

func (e *Env) projectOn(slug, host, kind, connection string) recorder.Project {
	e.t.Helper()
	project := e.SolidTraceProject(slug)
	e.Admin()
	settings := map[string]string{"repository": host + "/example/" + slug}
	if e.Runner != nil || e.runner != nil {
		e.Forge.AddRepo("example/"+slug, nil)
		a := e.admin.API("PUT", "/api/v1/connections/"+connection,
			map[string]string{"kind": kind, "token": e.Forge.Token})
		if a.Status/100 != 2 {
			e.t.Fatalf("save the forge connection: %d %s", a.Status, a.Body)
		}
		settings["connection"] = connection
	}
	a := e.admin.API("PUT", "/api/v1/projects/"+slug+"/settings", settings)
	if a.Status != http.StatusOK {
		e.t.Fatalf("save the Factory settings of %s: %d %s", slug, a.Status, a.Body)
	}
	return project
}

func (e *Env) Admin() *Person {
	if e.admin == nil {
		e.admin = e.PersonIn("factorytest-admin", Organization, "admin")
	}
	return e.admin
}

func (e *Env) SolidTraceProject(slug string) recorder.Project {
	e.projects++
	project := recorder.Project{ID: 100 + e.projects, Slug: slug, Name: slug}
	e.SolidTrace.SetProject(Organization.Slug, project)
	return project
}

func New(t testing.TB, options ...Option) *Env {
	t.Helper()
	e := &Env{
		t:          t,
		SolidTrace: recorder.New(DispatcherToken),
		Forge:      fakeforge.New(t),
		Source:     fakesource.New(),
		Tracker:    faketracker.New(),
		Notion:     fakenotion.New(t),
		Clock:      &Clock{now: time.Date(2026, 11, 14, 9, 0, 0, 0, time.UTC)},
	}
	e.Linear = fakelinear.New(t, e.Clock.Now)
	t.Cleanup(e.SolidTrace.Close)
	e.Notion.Now = e.Clock.Now
	e.Tracker.Now = e.Clock.Now
	e.SolidTrace.Token(DispatcherToken, recorder.Answer{
		Sub:           "1",
		Username:      "dana@example.com",
		Scope:         "run_events:write issues:comment tokens:create mcp:read",
		Organizations: []recorder.Organization{{ID: Organization.ID, Slug: Organization.Slug, Name: Organization.Name, Role: "admin"}},
	})
	squid := t.TempDir()
	if err := os.WriteFile(filepath.Join(squid, "default-allowlist.txt"), []byte(DefaultAllowlist), 0o644); err != nil {
		t.Fatal(err)
	}
	e.squid = squid
	e.Config = dispatcher.Config{
		SolidTraceURL:    e.SolidTrace.URL(),
		SolidTraceToken:  DispatcherToken,
		Database:         filepath.Join(t.TempDir(), "dispatcher.sqlite3"),
		EncryptionKey:    EncryptionKey,
		BitbucketAPIURL:  e.Forge.APIURL(),
		BitbucketGitURL:  e.Forge.GitURL(),
		GitHubAPIURL:     e.Forge.GitHubAPIURL(),
		GitHubGitURL:     e.Forge.GitURL(),
		LinearAPIURL:     e.Linear.URL(),
		NotionAPIURL:     e.Notion.URL(),
		WebhookURL:       PublicWebhookURL,
		MachineKinds:     MachineKinds,
		SquidAllowlist:   filepath.Join(squid, "allowlist.txt"),
		DefaultAllowlist: filepath.Join(squid, "default-allowlist.txt"),
		SquidReload:      "echo reload >> " + filepath.Join(squid, "reloads"),
		VMSSH:            VMSSH,
	}
	e.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if e.failCall(w, r) {
			return
		}
		rest, _ := strings.CutPrefix(r.URL.Path, dispatcherapi.Path+"/executions/")
		if execution, ok := strings.CutSuffix(rest, "/task"); ok && r.Method == "POST" && rest != r.URL.Path {
			e.serveTask(w, r, execution)
			return
		}
		e.current.Load().Handler().ServeHTTP(w, r)
	}))
	t.Cleanup(e.server.Close)
	e.webhooks = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		e.current.Load().WebhookHandler().ServeHTTP(w, r)
	}))
	t.Cleanup(e.webhooks.Close)
	for _, option := range options {
		option(e)
	}
	e.start()
	t.Cleanup(func() { e.current.Load().Close() })
	for _, step := range e.afterStart {
		step()
	}
	return e
}

func (e *Env) start() {
	e.t.Helper()
	options := dispatcher.Options{Now: e.Clock.Now, Version: e.Version,
		Log: slog.New(slog.NewTextHandler(&e.logs, nil)), EventRetry: eventRetry, DispatchEvery: 50 * time.Millisecond,
		WebhookKinds: []dispatcher.WebhookKind{e.Source.WebhookKind(), e.Source.OtherWebhookKind()}, ReconcileTick: reconcileTick,
		ScheduleEvery: scheduleEvery, ScheduleChecked: func(at time.Time) { e.checked.Store(&at) },
		BackstopEvery: backstopEvery,
		CloseEvery:    scheduleEvery, CloseChecked: func(at time.Time) { e.closeChecked.Store(&at) },
		Trackers: []dispatcher.Tracker{e.Tracker.Tracker()}, HTTP: e.http}
	switch {
	case e.Runner != nil:
		options.Runner = e.Runner
	case e.runner != nil:
		options.Runner = e.runner
	}
	d, err := dispatcher.Open(e.Config, options)
	if err != nil {
		e.t.Fatalf("start the Dispatcher: %v", err)
	}
	e.current.Store(d)
}

func (e *Env) URL() string { return e.server.URL }

func (e *Env) Operator(stdin string, args ...string) Result {
	var stdout, stderr bytes.Buffer
	values := map[string]string{dispatcher.EnvDatabase: e.Config.Database,
		dispatcher.EnvEncryptionKey: e.Config.EncryptionKey}
	code := dispatcher.AccountsCommand(args, func(name string) string { return values[name] }, e.Clock.Now,
		strings.NewReader(stdin), &stdout, &stderr)
	return Result{Stdout: stdout.String(), Stderr: stderr.String(), Code: code}
}

func (e *Env) AddAccount(name, token string) {
	e.t.Helper()
	if got := e.Operator(token+"\n", "add", name); got.Code != 0 {
		e.t.Fatalf("add the account %s: exit %d\n%s%s", name, got.Code, got.Stdout, got.Stderr)
	}
}

func (e *Env) RemoveAccount(name string) {
	e.t.Helper()
	if got := e.Operator("", "remove", name); got.Code != 0 {
		e.t.Fatalf("remove the account %s: exit %d\n%s%s", name, got.Code, got.Stdout, got.Stderr)
	}
}

func (e *Env) MarkAtLimit(name string, until time.Time) {
	e.t.Helper()
	if err := e.current.Load().MarkAtLimit(name, until); err != nil {
		e.t.Fatal(err)
	}
}

func (e *Env) WebhookListenerURL() string { return e.webhooks.URL }

func (e *Env) Restart() {
	e.t.Helper()
	if err := e.current.Load().Close(); err != nil {
		e.t.Fatalf("stop the Dispatcher: %v", err)
	}
	e.start()
}

type Person struct {
	env       *Env
	Token     string
	Answer    recorder.Answer
	Version   string
	configDir string
}

var Organization = recorder.Organization{ID: 7, Slug: "example", Name: "Example"}

func (e *Env) Member(name string) *Person {
	return e.PersonIn(name, Organization, "member")
}

func (e *Env) PersonIn(name string, org recorder.Organization, role string) *Person {
	e.t.Helper()
	e.people++
	org.Role = role
	p := &Person{
		env:   e,
		Token: "stk_person_" + strings.ToLower(name),
		Answer: recorder.Answer{
			Sub:           "10" + string(rune('0'+e.people)),
			Username:      strings.ToLower(name) + "@example.com",
			Name:          name,
			Scope:         "sessions:write factory",
			Organizations: []recorder.Organization{org},
		},
		Version:   "0.0.0-test",
		configDir: e.t.TempDir(),
	}
	e.SolidTrace.Token(p.Token, p.Answer)
	err := credentials.Store{Dir: p.configDir}.Save(credentials.Credentials{
		InstanceURL:          e.SolidTrace.URL(),
		IngestURL:            e.SolidTrace.URL(),
		TokenEndpoint:        e.SolidTrace.URL() + "/oauth/token",
		ClientID:             "solidtrace-cli",
		Resource:             e.SolidTrace.URL() + "/factory",
		Scope:                p.Answer.Scope,
		AccessToken:          p.Token,
		AccessTokenExpiresAt: e.Clock.Now().Add(24 * time.Hour),
		RefreshToken:         "str_" + p.Token,
		Organization:         &credentials.Organization{Name: org.Name, Slug: org.Slug},
	})
	if err != nil {
		e.t.Fatalf("sign %s in: %v", name, err)
	}
	return p
}

type Result struct {
	Stdout, Stderr string
	Code           int
}

func (p *Person) CLI(args ...string) Result {
	return p.RunCLI("", "", args...)
}

func (p *Person) RunCLI(dir, stdin string, args ...string) Result {
	return p.runCLI(dir, stdin, nil, args...)
}

// CLIWith runs the CLI with the Env that change changes, for example with
// a RunAttach.
func (p *Person) CLIWith(change func(*command.Env), args ...string) Result {
	return p.runCLI("", "", change, args...)
}

func shortSleep(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(min(d, 20*time.Millisecond))
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func (p *Person) runCLI(dir, stdin string, change func(*command.Env), args ...string) Result {
	var stdout, stderr bytes.Buffer
	env := command.Env{
		Dir:       dir,
		Stdin:     strings.NewReader(stdin),
		Stdout:    &stdout,
		Stderr:    &stderr,
		ConfigDir: p.configDir,
		HTTP:      &http.Client{Timeout: 10 * time.Second},
		Now:       p.env.Clock.Now,
		Sleep:     shortSleep,
		Version:   p.Version,
	}
	if change != nil {
		change(&env)
	}
	code := command.Run(context.Background(), args, env)
	return Result{stdout.String(), stderr.String(), code}
}

type Answer struct {
	Status int
	Header http.Header
	Body   []byte
}

func (a Answer) JSON(t testing.TB, v any) {
	t.Helper()
	if err := json.Unmarshal(a.Body, v); err != nil {
		t.Fatalf("decode %s: %v", a.Body, err)
	}
}

func (p *Person) API(method, path string, body any) Answer {
	return p.env.API(p.Token, method, path, body)
}

func (p *Person) ForgeToken() string { return "bbt_" + p.Token }

func (p *Person) ConsoleAPI(method, path string, body any) Answer {
	p.env.t.Helper()
	console := p.Answer
	console.TokenType, console.Scope = "console_token", "factory"
	token := "stc_console_" + p.Token
	p.env.SolidTrace.Token(token, console)
	return p.env.API(token, method, path, body)
}

func (p *Person) SetForgeToken() {
	p.env.t.Helper()
	p.env.Forge.AddPersonToken(p.ForgeToken(), p.Answer.Username)
	a := p.ConsoleAPI("PUT", dispatcherapi.Path+dispatcherapi.PersonForgeTokenPath,
		dispatcherapi.SetPersonToken{Token: p.ForgeToken()})
	if a.Status != http.StatusOK {
		p.env.t.Fatalf("set the Bitbucket token of %s: %d %s", p.Answer.Username, a.Status, a.Body)
	}
}

// SetClaudeToken sets the person's Personal Claude token, as Console does.
// An empty token clears it.
func (p *Person) SetClaudeToken(token string) {
	p.env.t.Helper()
	method, body := "PUT", any(dispatcherapi.SetPersonToken{Token: token})
	if token == "" {
		method, body = "DELETE", nil
	}
	if a := p.ConsoleAPI(method, dispatcherapi.Path+dispatcherapi.PersonClaudeTokenPath, body); a.Status != http.StatusOK {
		p.env.t.Fatalf("set the Claude token of %s: %d %s", p.Answer.Username, a.Status, a.Body)
	}
}

// SetSignIn turns the person's switch "Sign in my Dev environments" on or
// off, as Console does: on makes the person's sign-in token at SolidTrace
// and sends it to the Dispatcher. It gives the sign-in token.
func (p *Person) SetSignIn(on bool) string {
	p.env.t.Helper()
	token := "st_sign_in_of_" + p.Answer.Sub
	method, body := "DELETE", any(nil)
	if on {
		answer := p.Answer
		answer.TokenType, answer.Scope = "api_token", "sessions:write mcp tokens:create"
		p.env.SolidTrace.Token(token, answer)
		method, body = "PUT", dispatcherapi.SetPersonToken{Token: token}
	}
	if a := p.ConsoleAPI(method, dispatcherapi.Path+dispatcherapi.PersonSignInTokenPath, body); a.Status != http.StatusOK {
		p.env.t.Fatalf("set the sign-in of %s: %d %s", p.Answer.Username, a.Status, a.Body)
	}
	return token
}

func (p *Person) Rename(name, email string) {
	p.Answer.Name, p.Answer.Username = name, email
	p.env.SolidTrace.Token(p.Token, p.Answer)
}

func (e *Env) API(token, method, path string, body any) Answer {
	e.t.Helper()
	return e.APIAs("", token, method, path, body)
}

func (e *Env) APIAs(userAgent, token, method, path string, body any) Answer {
	e.t.Helper()
	var reader io.Reader
	if raw, ok := body.([]byte); ok {
		reader = bytes.NewReader(raw)
	} else if body != nil {
		payload, err := json.Marshal(body)
		if err != nil {
			e.t.Fatal(err)
		}
		reader = bytes.NewReader(payload)
	}
	req, err := http.NewRequest(method, e.URL()+path, reader)
	if err != nil {
		e.t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if userAgent != "" {
		req.Header.Set("User-Agent", userAgent)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	answer, _ := io.ReadAll(resp.Body)
	return Answer{resp.StatusCode, resp.Header, answer}
}

func RealClock(e *Env) {
	e.Clock.mu.Lock()
	defer e.Clock.mu.Unlock()
	e.Clock.real = true
}

func AtSolidTrace(consoleURL, ingestURL, token string) Option {
	return func(e *Env) {
		e.Config.SolidTraceURL = consoleURL
		e.Config.SolidTraceIngestURL = ingestURL
		e.Config.SolidTraceToken = token
	}
}

func WithHTTP(client *http.Client) Option {
	return func(e *Env) { e.http = client }
}

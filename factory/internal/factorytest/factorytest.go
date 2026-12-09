// Package factorytest is Seam 3, the factory test environment: the real
// Dispatcher with real SQLite in a temp dir, the SolidTrace recorder, a
// controllable clock, and people who use the real solidtrace CLI. Tests
// drive it from the API and the CLI, and check what a person can see.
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

// DispatcherToken is the Dispatcher's own API token at the recorder.
const DispatcherToken = "stk_dispatcher"

// Clock is a clock that moves only when a test moves it. It is the
// Dispatcher's clock, the people's, and (with Executions) the clock of
// the wrappers' limits on the agent machines.
type Clock struct {
	mu  sync.Mutex
	now time.Time
	// moving keeps one Advance at a time, so the machines see each time
	// in order.
	moving sync.Mutex
	// machines is the file that the wrappers read their clock from (""
	// with no Executions). held stops it at its time.
	machines string
	held     bool
	// beforeMove runs at each Advance before the clock moves to the new
	// time: the Runner renews the workload identities, as Nomad does
	// before they expire.
	beforeMove func(next time.Time)
	// real makes the clock the wall clock (RealClock).
	real bool
}

// Now is the clock's time.
func (c *Clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.real {
		return time.Now()
	}
	return c.now
}

// Advance moves the clock by d, on the agent machines too. A RealClock
// does not move.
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

// writeClock writes now to the machines' clock file in one step.
func writeClock(path string, now time.Time) {
	if err := os.WriteFile(path+".new", []byte(now.Format(time.RFC3339Nano)), 0o600); err != nil {
		panic("factorytest: write the machines' clock: " + err.Error())
	}
	if err := os.Rename(path+".new", path); err != nil {
		panic("factorytest: write the machines' clock: " + err.Error())
	}
}

// Env is one Dispatcher and one SolidTrace.
type Env struct {
	t          testing.TB
	SolidTrace *recorder.Recorder
	// Forge is the fake Bitbucket Cloud of the Dispatcher's
	// configuration. It has no repositories: a test adds them, such as
	// example/<slug> for the settings that Project saves (Project adds it
	// with the Executions option).
	Forge  *fakeforge.Forge
	Clock  *Clock
	Config dispatcher.Config
	// Version is the Dispatcher's version ("" is a build from a
	// checkout). A change applies at the next Restart.
	Version string
	// Runner is the fake Runner, with the Executions option (else nil).
	Runner *Runner
	// Proxy is the agent machines' proxy, with the ThroughProxy option
	// (else nil: the wrappers reach SolidTrace directly).
	Proxy *Proxy
	// Source is the fake webhook source: the API of each connection of
	// kind fakesource.Kind or fakesource.OtherKind.
	Source *fakesource.Source
	// Tracker is the fake tracker: the API of each connection of kind
	// faketracker.Kind.
	Tracker *faketracker.Tracker
	// Linear is the fake Linear of the Dispatcher's configuration.
	Linear *fakelinear.Linear
	// Notion is the fake Notion API of the Dispatcher's configuration:
	// the API of each connection of kind notion. Its clock is Clock.
	Notion *fakenotion.Notion
	// runner is a Runner that is not the fake (WithRunner).
	runner dispatcher.Runner
	// http is the Dispatcher's client for SolidTrace (nil is its default).
	http *http.Client

	current atomic.Pointer[dispatcher.Dispatcher]
	server  *httptest.Server
	// webhooks is the Dispatcher's webhook listener.
	webhooks *httptest.Server
	people   int
	logs     lockedBuffer
	// projects counts the Projects that Project made, for their ids.
	projects int64
	admin    *Person
	// afterStart are the steps of the options that need the started
	// Dispatcher, such as its database.
	afterStart []func()
	// checked is the clock time of the schedule loop's last pass.
	checked atomic.Pointer[time.Time]
	// closeChecked is the clock time of the close loop's last pass.
	closeChecked atomic.Pointer[time.Time]
	// squid is the folder of the Squid allowlist and its reloads.
	squid string
	// fails are the answers that the next wrapper calls of each verb get
	// in place of the Dispatcher's (FailExecutionCalls).
	failsMu sync.Mutex
	fails   map[string][]int
	// tasks are the last task that the Dispatcher gave the wrapper of each
	// Execution (Task).
	tasksMu sync.Mutex
	tasks   map[string]dispatcherapi.Task
}

// Task is the last task that the Dispatcher gave the wrapper of the
// Execution (the zero Task: none).
func (e *Env) Task(execution string) dispatcherapi.Task {
	e.tasksMu.Lock()
	defer e.tasksMu.Unlock()
	return e.tasks[execution]
}

// serveTask serves a wrapper's task call, and keeps the task of an
// answer 200.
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

// FailExecutionCalls gives the next wrapper calls of verb (such as "task")
// the statuses, one for each call, in place of the Dispatcher's answer.
// Status 0 closes the connection: the wrapper cannot reach the
// Dispatcher. The calls after them reach the Dispatcher.
func (e *Env) FailExecutionCalls(verb string, statuses ...int) {
	e.failsMu.Lock()
	defer e.failsMu.Unlock()
	if e.fails == nil {
		e.fails = map[string][]int{}
	}
	e.fails[verb] = append(e.fails[verb], statuses...)
}

// FailingCalls gives how many statuses of FailExecutionCalls for verb no
// call got yet.
func (e *Env) FailingCalls(verb string) int {
	e.failsMu.Lock()
	defer e.failsMu.Unlock()
	return len(e.fails[verb])
}

// failCall answers a wrapper call with the next status of
// FailExecutionCalls for its verb, and tells if it did.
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

// MachineKinds are the operator's machine kinds in the environment's
// configuration; the first is the default.
var MachineKinds = []dispatcher.MachineKind{{Name: "standard", MemoryMB: 12288}, {Name: "large", MemoryMB: 28672}}

// DefaultAllowlist is the operator's default allowlist in the
// environment's configuration.
const DefaultAllowlist = "# The default list.\napi.anthropic.com\n.bitbucket.org\n\nproxy.golang.org\n"

// Allowlist is the Squid allowlist that the Dispatcher wrote ("" is
// none), with no comment lines.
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

// SquidReloads counts the Dispatcher's runs of the reload command.
func (e *Env) SquidReloads() int {
	data, _ := os.ReadFile(filepath.Join(e.squid, "reloads"))
	return strings.Count(string(data), "reload\n")
}

// scheduleEvery is the wait between two passes of the Dispatcher's
// schedule loop in a test, so that a pass soon follows a move of the
// clock.
const scheduleEvery = 5 * time.Millisecond

// CheckSchedules waits up to 10 s until the Dispatcher's schedule loop
// did a pass at the clock's time now or later. So each fire time that is
// due now has its Run, or its skip, after it.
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

// CheckClosedRuns waits up to 10 s until the Dispatcher's close loop did
// a pass at the clock's time now or later. So each Run that is due to
// close now is closed after it, and when 5 minutes of the clock passed
// since the last PR check, the PRs were checked.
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

// RestartAfter stops the Dispatcher, moves the clock by d while it is
// down, and starts it again on the same database.
func (e *Env) RestartAfter(d time.Duration) {
	e.t.Helper()
	if err := e.current.Load().Close(); err != nil {
		e.t.Fatalf("stop the Dispatcher: %v", err)
	}
	e.Clock.Advance(d)
	e.start()
}

// EncryptionKey is the Dispatcher's encryption key in each Env.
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

// Logs are the Dispatcher's own log lines so far (the warnings among
// them), one text line each.
func (e *Env) Logs() string { return e.logs.String() }

// eventRetry is the longest wait of the Dispatcher's event sender between
// two tries, so a test sees the events soon after EventStore is back.
const eventRetry = 50 * time.Millisecond

// backstopEvery is how often the Dispatcher's backstop looks for
// Executions past their total limit, so that a test sees its stop soon
// after it moves the clock.
const backstopEvery = 20 * time.Millisecond

// RunEvents are the run events of the Run that SolidTrace has, by run.seq,
// each run.seq one time (a reader drops repeats).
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

// ArrivalSeqs are the run.seq values of the Run's events in the order
// that they first arrived at SolidTrace. A repeat that arrives again later
// is not in the list. A sender that sends in order gives 1, 2, ..., n.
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

// WaitForRunEvents waits up to 10 s until SolidTrace has at least n run
// events of the Run, and gives them (see RunEvents).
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

// WaitForWarning waits up to 10 s for a warning Log of the Dispatcher (a
// Log with no run.id) whose message has text, and gives it.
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

// Project makes a Project with slug in Organization at SolidTrace, and
// saves its Factory settings as an Admin: repository
// bitbucket.org/example/<slug> at the root. With Executions, the fake
// Forge has the repository example/<slug> (a README on main), and the
// settings name the connection ForgeConnection with the Forge's token. It
// returns the Project.
func (e *Env) Project(slug string) recorder.Project {
	e.t.Helper()
	project := e.SolidTraceProject(slug)
	e.Admin()
	settings := map[string]string{"repository": "bitbucket.org/example/" + slug}
	if e.Runner != nil || e.runner != nil {
		e.Forge.AddRepo("example/"+slug, nil)
		a := e.admin.API("PUT", "/api/v1/connections/"+ForgeConnection,
			map[string]string{"kind": "bitbucket", "token": e.Forge.Token})
		if a.Status/100 != 2 {
			e.t.Fatalf("save the forge connection: %d %s", a.Status, a.Body)
		}
		settings["connection"] = ForgeConnection
	}
	a := e.admin.API("PUT", "/api/v1/projects/"+slug+"/settings", settings)
	if a.Status != http.StatusOK {
		e.t.Fatalf("save the Factory settings of %s: %d %s", slug, a.Status, a.Body)
	}
	return project
}

// Admin is the Admin of Organization that saves the Factory settings in
// Project.
func (e *Env) Admin() *Person {
	if e.admin == nil {
		e.admin = e.PersonIn("factorytest-admin", Organization, "admin")
	}
	return e.admin
}

// SolidTraceProject makes a Project with slug in Organization at
// SolidTrace only, with no Factory settings.
func (e *Env) SolidTraceProject(slug string) recorder.Project {
	e.projects++
	project := recorder.Project{ID: 100 + e.projects, Slug: slug, Name: slug}
	e.SolidTrace.SetProject(Organization.Slug, project)
	return project
}

// New starts the environment with the options. The test's cleanup stops
// it.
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
	// The Dispatcher's own token: an Admin made it. Revoke it for an Admin
	// who left the Organization.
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
		SolidTraceURL:   e.SolidTrace.URL(),
		SolidTraceToken: DispatcherToken,
		Database:        filepath.Join(t.TempDir(), "dispatcher.sqlite3"),
		EncryptionKey:   EncryptionKey,
		BitbucketAPIURL: e.Forge.APIURL(),
		BitbucketGitURL: e.Forge.GitURL(),
		LinearAPIURL:    e.Linear.URL(),
		NotionAPIURL:    e.Notion.URL(),
		WebhookURL:      PublicWebhookURL,
		MachineKinds:    MachineKinds,
		// Squid's place: the reload command counts the reloads.
		SquidAllowlist:   filepath.Join(squid, "allowlist.txt"),
		DefaultAllowlist: filepath.Join(squid, "default-allowlist.txt"),
		SquidReload:      "echo reload >> " + filepath.Join(squid, "reloads"),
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
	// The dispatch loop looks at the queue often, so that a Run that
	// waits for a free account starts soon after the clock passes a reset
	// time or the operator adds an account.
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

// URL is the Dispatcher's private listener.
func (e *Env) URL() string { return e.server.URL }

// Operator runs the operator command 'dispatcher accounts args...' on the
// Dispatcher's database, with stdin, as an operator does on the server VM.
func (e *Env) Operator(stdin string, args ...string) Result {
	var stdout, stderr bytes.Buffer
	values := map[string]string{dispatcher.EnvDatabase: e.Config.Database,
		dispatcher.EnvEncryptionKey: e.Config.EncryptionKey}
	code := dispatcher.AccountsCommand(args, func(name string) string { return values[name] }, e.Clock.Now,
		strings.NewReader(stdin), &stdout, &stderr)
	return Result{Stdout: stdout.String(), Stderr: stderr.String(), Code: code}
}

// AddAccount adds a subscription account to the pool with the operator
// command.
func (e *Env) AddAccount(name, token string) {
	e.t.Helper()
	if got := e.Operator(token+"\n", "add", name); got.Code != 0 {
		e.t.Fatalf("add the account %s: exit %d\n%s%s", name, got.Code, got.Stdout, got.Stderr)
	}
}

// RemoveAccount takes an account out of the pool with the operator
// command.
func (e *Env) RemoveAccount(name string) {
	e.t.Helper()
	if got := e.Operator("", "remove", name); got.Code != 0 {
		e.t.Fatalf("remove the account %s: exit %d\n%s%s", name, got.Code, got.Stdout, got.Stderr)
	}
}

// MarkAtLimit marks an account at its usage limit until the reset time,
// as the Credential source does when a result reports the usage limit.
func (e *Env) MarkAtLimit(name string, until time.Time) {
	e.t.Helper()
	if err := e.current.Load().MarkAtLimit(name, until); err != nil {
		e.t.Fatal(err)
	}
}

// WebhookListenerURL is the Dispatcher's webhook listener (the address
// that Caddy sends /webhooks/* to).
func (e *Env) WebhookListenerURL() string { return e.webhooks.URL }

// Restart stops the Dispatcher and starts it again on the same database.
func (e *Env) Restart() {
	e.t.Helper()
	if err := e.current.Load().Close(); err != nil {
		e.t.Fatalf("stop the Dispatcher: %v", err)
	}
	e.start()
}

// Person is a SolidTrace user with a token, on a machine of their own.
type Person struct {
	env    *Env
	Token  string
	Answer recorder.Answer
	// Version is the version of the person's solidtrace CLI.
	Version   string
	configDir string
}

// Organization is the Organization of the people that Member makes.
var Organization = recorder.Organization{ID: 7, Slug: "example", Name: "Example"}

// Member makes a member of Organization with an active factory token,
// signed in with the solidtrace CLI.
func (e *Env) Member(name string) *Person {
	return e.PersonIn(name, Organization, "member")
}

// PersonIn makes a person with role in org.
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

// Result is what one CLI command printed, and its exit code.
type Result struct {
	Stdout, Stderr string
	Code           int
}

// CLI runs the solidtrace CLI on the person's machine.
func (p *Person) CLI(args ...string) Result {
	return p.RunCLI("", "", args...)
}

// RunCLI runs the solidtrace CLI in the directory dir ("" is the test's
// own) with stdin as its input.
func (p *Person) RunCLI(dir, stdin string, args ...string) Result {
	return p.runCLI(dir, stdin, nil, args...)
}

// shortSleep is the CLI's wait in the tests: at most 20 ms, so that a
// retry does not wait its full time, and the poll of 'start --interactive'
// does not read the Run with no pause.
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

// runCLI is RunCLI with change applied to the CLI's environment.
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

// Answer is one answer of the Dispatcher's API.
type Answer struct {
	Status int
	Header http.Header
	Body   []byte
}

// JSON decodes the body into v.
func (a Answer) JSON(t testing.TB, v any) {
	t.Helper()
	if err := json.Unmarshal(a.Body, v); err != nil {
		t.Fatalf("decode %s: %v", a.Body, err)
	}
}

// API sends one request to the private listener with the person's token.
// body nil sends no body.
func (p *Person) API(method, path string, body any) Answer {
	return p.env.API(p.Token, method, path, body)
}

// ForgeToken is the person's Personal Bitbucket token, which SetForgeToken
// sets.
func (p *Person) ForgeToken() string { return "bbt_" + p.Token }

// ConsoleAPI sends one request to the private listener as Console does
// for the signed-in person: with Console's own factory token for them
// (token_type console_token), which only has the factory Scope.
func (p *Person) ConsoleAPI(method, path string, body any) Answer {
	p.env.t.Helper()
	console := p.Answer
	console.TokenType, console.Scope = "console_token", "factory"
	token := "stc_console_" + p.Token
	p.env.SolidTrace.Token(token, console)
	return p.env.API(token, method, path, body)
}

// SetForgeToken makes the person's Personal Bitbucket token on the fake
// Forge, and sets it at the Dispatcher, as Console's Settings do. A dev
// environment needs it.
func (p *Person) SetForgeToken() {
	p.env.t.Helper()
	p.env.Forge.AddPersonToken(p.ForgeToken(), p.Answer.Username)
	a := p.ConsoleAPI("PUT", dispatcherapi.Path+dispatcherapi.PersonForgeTokenPath,
		dispatcherapi.SetPersonForgeToken{Token: p.ForgeToken()})
	if a.Status != http.StatusOK {
		p.env.t.Fatalf("set the Bitbucket token of %s: %d %s", p.Answer.Username, a.Status, a.Body)
	}
}

// Rename changes the person's name and email at SolidTrace, as a change
// in Console's settings does. The Dispatcher sees the change when its
// kept answer of the person's token is out of date: advance the clock
// by a minute.
func (p *Person) Rename(name, email string) {
	p.Answer.Name, p.Answer.Username = name, email
	p.env.SolidTrace.Token(p.Token, p.Answer)
}

// API sends one request to the private listener with token ("" sends no
// Authorization). A []byte body is sent as it is; another body is sent as
// JSON.
func (e *Env) API(token, method, path string, body any) Answer {
	e.t.Helper()
	return e.APIAs("", token, method, path, body)
}

// APIAs is API with userAgent as the User-Agent ("" sends Go's own).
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

// RealClock makes the environment's clock the wall clock, for a
// Dispatcher that calls the real SolidTrace (AtSolidTrace): SolidTrace
// checks the expiry of the tokens with its own clock. The clock does not
// move, and the wrappers' limits use the wall clock too.
func RealClock(e *Env) {
	e.Clock.mu.Lock()
	defer e.Clock.mu.Unlock()
	e.Clock.real = true
}

// AtSolidTrace gives the Dispatcher a real SolidTrace in place of the
// recorder: Console at consoleURL (the token checks, the child tokens and
// the MCP server), EventStore's ingest at ingestURL (the run events and
// the wrappers' uploads), and token, the Dispatcher's own API token there.
// The recorder still runs, but the Dispatcher does not call it. Seam 5
// (the flow stack) uses it, with RealClock.
func AtSolidTrace(consoleURL, ingestURL, token string) Option {
	return func(e *Env) {
		e.Config.SolidTraceURL = consoleURL
		e.Config.SolidTraceIngestURL = ingestURL
		e.Config.SolidTraceToken = token
	}
}

// WithHTTP gives the Dispatcher client for its calls to SolidTrace.
func WithHTTP(client *http.Client) Option {
	return func(e *Env) { e.http = client }
}

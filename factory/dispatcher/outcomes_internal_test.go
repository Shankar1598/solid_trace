package dispatcher

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
	"github.com/solidtrace/factory/forge"
	"github.com/solidtrace/factory/internal/fakeforge"
	"github.com/solidtrace/factory/internal/recorder"
)

const (
	outcomeRepo          = "example/shop"
	outcomeWebhookSecret = "the-bitbucket-webhook-secret"
	agentEmail           = "factory@solidtrace.invalid"
	unknown              = "unknown"
	day                  = 24 * time.Hour
	nextSearch           = 6*time.Hour + time.Minute
)

// outcomeForges are the forges of a Run, each with its Project.
var outcomeForges = []outcomeHost{
	{name: "Bitbucket", kind: dispatcherapi.ForgeBitbucket, project: "42", slug: "shop", host: forge.BitbucketHost, prs: "/pullrequests/"},
	{name: "GitHub", kind: dispatcherapi.ForgeGitHub, project: "43", slug: "shop-github", host: forge.GitHubHost, prs: "/pulls/"},
}

var onBitbucket, onGitHub = outcomeForges[0], outcomeForges[1]

type outcomeHost struct{ name, kind, project, slug, host, prs string }

// prCommitsPath is in the path of the read of the PR's commits only.
func (h outcomeHost) prCommitsPath(pr int) string { return fmt.Sprintf("%s%d/commits", h.prs, pr) }

// searchPath is in the path of the search for a revert on main only.
func (h outcomeHost) searchPath() string {
	if h.kind == dispatcherapi.ForgeGitHub {
		return "/repos/" + outcomeRepo + "/commits"
	}
	return "/commits/main"
}

// outcomeWorld is a Dispatcher whose loops run each 2 ms, with a clock that
// only the test moves, on a forge with the same clock.
type outcomeWorld struct {
	*adminWorld
	f                *fakeforge.Forge
	database         string
	log              lockedBuffer
	closes, outcomes atomic.Int64
	// forgeBehind is how far the clock of the forge is behind.
	forgeBehind atomic.Int64
	// bitbucketAPI is another address of the forge's Bitbucket API.
	bitbucketAPI string
}

func newOutcomeWorld(t *testing.T) *outcomeWorld {
	t.Helper()
	w := outcomeWorldOn(t, filepath.Join(t.TempDir(), "dispatcher.sqlite3"))
	w.open()
	w.connect()
	return w
}

// outcomeWorldOn has no Dispatcher yet: open starts it.
func outcomeWorldOn(t *testing.T, database string) *outcomeWorld {
	t.Helper()
	w := &outcomeWorld{database: database, f: fakeforge.New(t), adminWorld: &adminWorld{t: t,
		solidTrace: recorder.New(adminCallerToken), now: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)}}
	t.Cleanup(w.solidTrace.Close)
	w.solidTrace.Token(adminCallerToken, recorder.Answer{Sub: "1", Scope: "run_events:write",
		Organizations: []recorder.Organization{{ID: 7, Slug: "example", Name: "Example", Role: "admin"}}})
	handBackPeople(w.adminWorld)
	w.f.Now = func() time.Time { return w.clock().Add(-time.Duration(w.forgeBehind.Load())) }
	w.bitbucketAPI = w.f.APIURL()
	w.f.AddRepo(outcomeRepo, nil)
	t.Cleanup(func() {
		if w.d != nil {
			w.d.Close()
		}
	})
	return w
}

func (w *outcomeWorld) open() {
	w.t.Helper()
	d, err := Open(Config{SolidTraceURL: w.solidTrace.URL(), SolidTraceToken: adminCallerToken, Database: w.database,
		EncryptionKey: testEncryptionKey, BitbucketAPIURL: w.bitbucketAPI, BitbucketGitURL: w.f.GitURL(),
		GitHubAPIURL: w.f.GitHubAPIURL(), GitHubGitURL: w.f.GitURL()},
		Options{Now: w.clock, Log: slog.New(slog.NewTextHandler(&w.log, nil)), CloseEvery: 2 * time.Millisecond,
			CloseChecked:    func(time.Time) { w.closes.Add(1) },
			OutcomesChecked: func(time.Time) { w.outcomes.Add(1) }})
	if err != nil {
		w.t.Fatal(err)
	}
	w.d = d
}

// shut stops the Dispatcher, also while the forge hangs.
func (w *outcomeWorld) shut() {
	w.t.Helper()
	closed := make(chan error, 1)
	go func() { closed <- w.d.Close() }()
	select {
	case err := <-closed:
		if err != nil {
			w.t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		w.t.Fatal("the Dispatcher does not stop in 10 s")
	}
	w.d = nil
}

// connect saves the forge connections and the Factory settings of the two
// Projects.
func (w *outcomeWorld) connect() {
	w.t.Helper()
	dana := person{id: "1", email: "dana@example.com"}
	for _, h := range outcomeForges {
		if _, err := w.d.store.saveConnection("7", h.kind, connection{kind: h.kind, token: w.f.Token}, dana, w.clock()); err != nil {
			w.t.Fatal(err)
		}
		id, err := w.d.store.connectionID("7", h.kind)
		if err != nil {
			w.t.Fatal(err)
		}
		if err := w.d.store.saveSettings("7", h.project, h.slug, dispatcherapi.SaveFactorySettings{
			Repository: h.host + "/" + outcomeRepo, BaseBranch: "main"}, id, nil, dana, w.clock()); err != nil {
			w.t.Fatal(err)
		}
	}
	if err := w.d.store.saveWebhookSecret("7", onBitbucket.kind, outcomeWebhookSecret); err != nil {
		w.t.Fatal(err)
	}
}

func (w *outcomeWorld) waitPasses(what string, passes *atomic.Int64, n int64) {
	w.t.Helper()
	want := passes.Load() + n
	for deadline := time.Now().Add(20 * time.Second); passes.Load() < want; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			w.t.Fatalf("the %s loop did not finish %d passes in 20 s\n%s", what, n, w.log.String())
		}
	}
}

// settleCloses waits for a full pass of the close loop. The pass that runs
// now can be from before the test's last change, so it does not count.
func (w *outcomeWorld) settleCloses() {
	w.t.Helper()
	w.waitPasses("close", &w.closes, 2)
}

// settle waits until the two loops have done all that is due now.
func (w *outcomeWorld) settle() {
	w.t.Helper()
	w.settleCloses()
	w.waitPasses("outcome", &w.outcomes, 4)
}

// step moves the clock one time, and waits until the loops did their work.
func (w *outcomeWorld) step(d time.Duration) {
	w.t.Helper()
	w.advance(d)
	w.settle()
}

func (w *outcomeWorld) forgeOf(h outcomeHost) (forge.Forge, string) {
	if h.kind == dispatcherapi.ForgeGitHub {
		return &forge.GitHub{APIURL: w.f.GitHubAPIURL(), Token: w.f.Token}, h.host + "/" + outcomeRepo
	}
	return &forge.Bitbucket{APIURL: w.f.APIURL(), Token: w.f.Token}, h.host + "/" + outcomeRepo
}

func (w *outcomeWorld) openPR(h outcomeHost, branch, base string) forge.PR {
	w.t.Helper()
	f, repository := w.forgeOf(h)
	pr, err := f.OpenPR(context.Background(), repository, forge.NewPR{Source: branch, Destination: base, Title: "Fix"})
	if err != nil {
		w.t.Fatal(err)
	}
	return pr
}

// run makes a done Run whose branch has the commits (one of the agent when
// there are none), and opens its PR on base.
func (w *outcomeWorld) runOn(h outcomeHost, id, base string, commits ...fakeforge.Commit) int {
	w.t.Helper()
	if len(commits) == 0 {
		commits = []fakeforge.Commit{{Email: agentEmail, Message: "Fix"}}
	}
	w.f.AddCommits(outcomeRepo, dispatcherapi.RunBranch(id), commits...)
	pr := w.openPR(h, dispatcherapi.RunBranch(id), base)
	run := storedRun{Run: dispatcherapi.Run{ID: id, Organization: "example", Project: h.slug, Prompt: "Fix the cart",
		State: dispatcherapi.StateDone, StartedBy: dispatcherapi.Person{ID: ana.id, Name: ana.name}, CreatedAt: w.clock()},
		organizationID: "7", projectID: h.project, repository: h.host + "/" + outcomeRepo, baseBranch: "main", trigger: triggerPerson}
	if err := w.d.store.insertRun(run); err != nil {
		w.t.Fatal(err)
	}
	if err := w.d.store.savePR(id, "", pr, w.clock()); err != nil {
		w.t.Fatal(err)
	}
	return pr.ID
}

func (w *outcomeWorld) run(h outcomeHost, id string, commits ...fakeforge.Commit) int {
	w.t.Helper()
	return w.runOn(h, id, "main", commits...)
}

// merged makes a Run whose PR is merged after one hour, and waits until its
// facts are final. The merge is 5 minutes before the present time.
func (w *outcomeWorld) merged(h outcomeHost, id string) (pr int, merge string, at time.Time) {
	w.t.Helper()
	pr = w.run(h, id)
	w.step(time.Hour)
	at, merge = w.clock(), w.f.Merge(outcomeRepo, pr)
	w.step(prCheckEvery)
	if o := w.outcome(id); !o.Final || o.Outcome != dispatcherapi.PRMerged || o.Revert.State != "watching" {
		w.t.Fatalf("after the merge, the outcome row of %s is %+v, want merged, final and watching\n%s", id, o, w.log.String())
	}
	return pr, merge, at
}

// commit puts one commit of a person on the branch, and gives its hash.
func (w *outcomeWorld) commit(branch, message string) string {
	w.t.Helper()
	return w.f.AddCommits(outcomeRepo, branch, fakeforge.Commit{Email: "asha@example.com", Message: message})[0]
}

// outcome reads the Run's outcome row, which must be there.
func (w *outcomeWorld) outcome(id string) dispatcherapi.PROutcome {
	w.t.Helper()
	_, detail := w.detailed(id)
	if detail.Outcome == nil {
		w.t.Fatalf("the Run %s has no outcome row\n%s", id, w.log.String())
	}
	return *detail.Outcome
}

func (w *outcomeWorld) rawOutcome(id string) map[string]any {
	w.t.Helper()
	detail, _ := w.rawRun(id, "?detail=1")["detail"].(map[string]any)
	outcome, ok := detail["outcome"].(map[string]any)
	if !ok {
		w.t.Fatalf("the Run %s has the outcome %v, want an object\n%s", id, detail["outcome"], w.log.String())
	}
	return outcome
}

// events gives the Run's lines of one kind in the outbox.
func (w *outcomeWorld) events(id, kind string) []map[string]any {
	w.t.Helper()
	var events []map[string]any
	for _, event := range w.outboxOf(id) {
		if event["event.kind"] == kind {
			events = append(events, event)
		}
	}
	return events
}

func (w *outcomeWorld) mustBeClosed(id string, at time.Time) {
	w.t.Helper()
	if run, _ := w.detailed(id); run.ClosedAt == nil || !run.ClosedAt.Equal(at) {
		w.t.Errorf("the Run %s is closed at %v, want %s", id, run.ClosedAt, at)
	}
	if n := len(w.events(id, eventClosed)); n != 1 {
		w.t.Errorf("the Run %s has %d closed events, want 1", id, n)
	}
}

// quiet moves the clock, and fails when the forge gets a request.
func (w *outcomeWorld) quiet(d time.Duration, when string) {
	w.t.Helper()
	before := w.f.APICalls()
	w.step(d)
	if n := w.f.APICalls() - before; n != 0 {
		w.t.Errorf("%s, the forge got %d requests in %s, want none", when, n, d)
	}
}

func (w *outcomeWorld) webhook(uuid, event string, pr int) {
	w.t.Helper()
	id, err := w.d.store.connectionID("7", onBitbucket.kind)
	if err != nil {
		w.t.Fatal(err)
	}
	body := w.f.PRWebhook(outcomeRepo, pr)
	req := httptest.NewRequest(http.MethodPost, webhookPath(onBitbucket.kind, id), strings.NewReader(string(body)))
	req.Header = fakeforge.Delivery(outcomeWebhookSecret, uuid, event, body)
	rec := httptest.NewRecorder()
	w.d.WebhookHandler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "true") {
		w.t.Fatalf("the webhook of the PR %d: %d %s, want 200 queued", pr, rec.Code, rec.Body)
	}
}

// waitClosed waits for a close that no clock starts, such as the one of a
// webhook.
func (w *outcomeWorld) waitClosed(id string) {
	w.t.Helper()
	for deadline := time.Now().Add(20 * time.Second); len(w.events(id, eventClosed)) == 0; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			w.t.Fatalf("the Run %s is not closed after 20 s\n%s", id, w.log.String())
		}
	}
}

func (w *outcomeWorld) reached(reached <-chan struct{}) {
	w.t.Helper()
	select {
	case <-reached:
	case <-time.After(10 * time.Second):
		w.t.Fatalf("the Dispatcher did not send the request that hangs\n%s", w.log.String())
	}
}

func eachOutcomeForge(t *testing.T, test func(t *testing.T, w *outcomeWorld, h outcomeHost)) {
	for _, h := range outcomeForges {
		t.Run(h.name, func(t *testing.T) { test(t, newOutcomeWorld(t), h) })
	}
}

func jsonTime(at time.Time) string { return at.UTC().Format(time.RFC3339Nano) }

func TestAMergedPRGivesTheRunAnOutcomeRow(t *testing.T) {
	eachOutcomeForge(t, func(t *testing.T, w *outcomeWorld, h outcomeHost) {
		opened := w.clock()
		agent := fakeforge.Commit{Email: agentEmail, Message: "Fix"}
		asha := fakeforge.Commit{Email: "asha@example.com", Message: "Fix the test"}
		pr := w.run(h, "r-1", agent, asha, agent, asha, fakeforge.Commit{Email: "deps@example.com", Message: "Bump", Bot: true}, asha)
		w.step(26 * time.Hour)
		w.f.Merge(outcomeRepo, pr)
		merged := w.clock()
		w.step(prCheckEvery)

		want := map[string]any{"pr_id": float64(pr), "outcome": "merged", "recorded_at": jsonTime(w.clock()), "final": true,
			"opened_at": jsonTime(opened), "decided_at": jsonTime(merged), "open_seconds": 93600.0, "people_commits": 2.0,
			"revert": map[string]any{"state": "watching", "commit": "", "at": nil}}
		if got := w.rawOutcome("r-1"); !reflect.DeepEqual(got, want) {
			t.Errorf("the outcome is\n%v\nwant\n%v", got, want)
		}
		w.mustBeClosed("r-1", w.clock())
		if n := len(w.events("r-1", "outcome_row")); n != 1 {
			t.Errorf("the Run has %d outcome_row events, want 1", n)
		}
	})
}

func TestADeclinedPRGivesAnOutcomeRowWithARealZeroAndNoSearchForARevert(t *testing.T) {
	eachOutcomeForge(t, func(t *testing.T, w *outcomeWorld, h outcomeHost) {
		opened := w.clock()
		pr := w.run(h, "r-1")
		w.step(2 * time.Hour)
		w.f.SetState(outcomeRepo, pr, "DECLINED")
		declined := w.clock()
		w.advance(time.Minute)
		w.f.PersonComments(outcomeRepo, pr, fakeforge.Comment{Author: "Asha", Body: "We do not need this"})
		w.step(prCheckEvery)

		want := map[string]any{"pr_id": float64(pr), "outcome": "declined", "recorded_at": jsonTime(w.clock()), "final": true,
			"opened_at": jsonTime(opened), "decided_at": jsonTime(declined), "open_seconds": 7200.0, "people_commits": 0.0,
			"revert": map[string]any{"state": "not_merged", "commit": "", "at": nil}}
		if got := w.rawOutcome("r-1"); !reflect.DeepEqual(got, want) {
			t.Errorf("the outcome is\n%v\nwant\n%v", got, want)
		}
		w.mustBeClosed("r-1", w.clock())
		w.quiet(2*time.Hour, "after the facts of a declined PR")
		w.quiet(15*day, "after the facts of a declined PR")
		if n := len(w.events("r-1", "outcome_row")); n != 1 {
			t.Errorf("the Run has %d outcome_row events, want 1", n)
		}
	})
}

func TestAWebhookGivesTheOutcomeRowBeforeTheNextCheck(t *testing.T) {
	w := newOutcomeWorld(t)
	merged, declined := w.run(onBitbucket, "r-1"), w.run(onBitbucket, "r-2")
	w.step(time.Hour)
	w.f.Merge(outcomeRepo, merged)
	w.f.SetState(outcomeRepo, declined, "DECLINED")
	w.webhook("{req-1}", fakeforge.EventPRFulfilled, merged)
	w.webhook("{req-2}", fakeforge.EventPRRejected, declined)
	w.waitClosed("r-1")
	w.waitClosed("r-2")
	w.settle()

	for id, want := range map[string]string{"r-1": "merged watching", "r-2": "declined not_merged"} {
		o := w.outcome(id)
		if got := o.Outcome + " " + o.Revert.State; got != want || !o.Final || !o.RecordedAt.Equal(w.clock()) ||
			o.OpenSeconds != (dispatcherapi.KnownCount{Known: true, N: 3600}) {
			t.Errorf("the outcome row of %s is %+v, want %s, final, recorded now, and open for 3600 s", id, o, want)
		}
	}
	w.step(prCheckEvery)
	for _, id := range []string{"r-1", "r-2"} {
		if n := len(w.events(id, "outcome_row")); n != 1 {
			t.Errorf("after the next check, %s has %d outcome_row events, want 1", id, n)
		}
	}
}

func (w *outcomeWorld) mustHaveOneOutcome(id string) {
	w.t.Helper()
	if o := w.outcome(id); !o.Final {
		w.t.Errorf("the outcome row of %s is %+v, want it final", id, o)
	}
	for _, kind := range []string{eventPROutcome, eventClosed, "outcome_row"} {
		if n := len(w.events(id, kind)); n != 1 {
			w.t.Errorf("the Run %s has %d %s events, want 1", id, n, kind)
		}
	}
}

func TestAWebhookDuringTheCheckOfTheSamePRGivesOneOutcomeRow(t *testing.T) {
	w := newOutcomeWorld(t)
	pr := w.run(onBitbucket, "r-1")
	w.step(time.Hour)
	w.f.Merge(outcomeRepo, pr)
	reached, release := w.f.HoldNextAPI()
	w.advance(prCheckEvery)
	w.reached(reached)
	w.webhook("{req-1}", fakeforge.EventPRFulfilled, pr)
	w.waitClosed("r-1")
	release()
	w.settle()

	w.mustHaveOneOutcome("r-1")
}

func TestWebhooksAndTheCheckAtTheSameTimeGiveEachRunOneOutcomeRow(t *testing.T) {
	w := newOutcomeWorld(t)
	prs := map[string]int{}
	for i := range 6 {
		id := fmt.Sprintf("r-%d", i)
		prs[id] = w.run(onBitbucket, id)
	}
	w.step(time.Hour)
	for _, pr := range prs {
		w.f.Merge(outcomeRepo, pr)
	}
	w.advance(prCheckEvery)
	for id, pr := range prs {
		w.webhook("{"+id+"}", fakeforge.EventPRFulfilled, pr)
	}
	for id := range prs {
		w.waitClosed(id)
	}
	w.settle()

	for id := range prs {
		w.mustHaveOneOutcome(id)
	}
}

func TestOnlyTheCommitsOfPeopleAfterTheAgentsLastCommitCount(t *testing.T) {
	agent := fakeforge.Commit{Email: agentEmail, Message: "Fix"}
	asha := fakeforge.Commit{Email: "asha@example.com", Message: "Change it"}
	ben := fakeforge.Commit{Email: "ben@example.com", Message: "Change it more"}
	bot := fakeforge.Commit{Email: "deps@example.com", Message: "Bump", Bot: true}
	many := append([]fakeforge.Commit{agent}, slices.Repeat([]fakeforge.Commit{asha}, 250)...)
	eachOutcomeForge(t, func(t *testing.T, w *outcomeWorld, h outcomeHost) {
		ofMany := any(250.0)
		if h.kind == dispatcherapi.ForgeGitHub {
			ofMany = unknown // GitHub gives only 250 of the 251 commits.
		}
		cases := []struct {
			name    string
			commits []fakeforge.Commit
			want    any
		}{
			{"only the agent", []fakeforge.Commit{agent, agent}, 0.0},
			{"people before the agent's last commit", []fakeforge.Commit{agent, asha, ben, agent}, 0.0},
			{"people before and after", []fakeforge.Commit{asha, agent, asha, ben}, 2.0},
			{"a bot after the agent", []fakeforge.Commit{agent, bot, bot}, 0.0},
			{"a person and a bot", []fakeforge.Commit{agent, bot, asha, bot}, 1.0},
			{"no commit of the agent", []fakeforge.Commit{asha, ben}, unknown},
			{"more commits than GitHub gives", many, ofMany},
		}
		for i, c := range cases {
			w.f.SetState(outcomeRepo, w.run(h, fmt.Sprintf("r-%d", i), c.commits...), "DECLINED")
		}
		w.step(prCheckEvery)

		for i, c := range cases {
			id := fmt.Sprintf("r-%d", i)
			if got := w.rawOutcome(id); got["people_commits"] != c.want || got["final"] != true {
				t.Errorf("%s: people_commits is %v (final %v), want %v and final", c.name, got["people_commits"], got["final"], c.want)
			}
			if events := w.events(id, "outcome_row"); len(events) != 1 || events[0]["outcome.people_commits"] != c.want {
				t.Errorf("%s: the outcome_row events are %v, want one with outcome.people_commits %v", c.name, events, c.want)
			}
		}
	})
}

// Bitbucket gives the time of a merge only on the merge commit.
func TestAMergeWithNoMergeCommitOnBitbucketHasAnUnknownTimeAndAnUnknownRevert(t *testing.T) {
	w := newOutcomeWorld(t)
	opened := w.clock()
	pr := w.run(onBitbucket, "r-1")
	w.step(time.Hour)
	w.f.SetState(outcomeRepo, pr, "MERGED")
	w.step(prCheckEvery)

	// The merge commit can come late, so the row waits 1 hour for it.
	if o := w.outcome("r-1"); o.Final {
		t.Errorf("at the first read, the outcome is %+v, want not final", o)
	}
	if events := w.events("r-1", "outcome_row"); len(events) != 0 {
		t.Errorf("at the first read, the outcome_row events are %v, want none", events)
	}
	for range 11 {
		w.step(5 * time.Minute)
	}
	if o := w.outcome("r-1"); o.Final {
		t.Errorf("55 minutes after the row was recorded, the outcome is %+v, want not final", o)
	}
	w.step(5 * time.Minute)
	w.step(5 * time.Minute)

	got := w.rawOutcome("r-1")
	if got["open_seconds"] != unknown || got["decided_at"] != nil || got["opened_at"] != jsonTime(opened) || got["people_commits"] != 0.0 ||
		got["final"] != true {
		t.Errorf("the outcome is %v, want open_seconds unknown, decided_at null, the time of the open, 0 people_commits, and final", got)
	}
	if first := w.events("r-1", "outcome_row"); len(first) == 0 || first[0]["outcome.open_seconds"] != unknown {
		t.Errorf("the outcome_row events are %v, want outcome.open_seconds unknown", first)
	}

	w.step(14 * day)
	for range 26 {
		w.step(time.Hour)
	}

	if o := w.outcome("r-1"); o.Revert.State != unknown || o.Revert.Commit != "" || o.Revert.At != nil {
		t.Errorf("after 15 days, the revert is %+v, want unknown: no search was possible", o.Revert)
	}
	events := w.events("r-1", "outcome_row")
	if last := events[len(events)-1]; last["outcome.revert_state"] != unknown {
		t.Errorf("the last outcome_row event is %v, want outcome.revert_state unknown", last)
	}
	w.quiet(2*day, "after an unknown revert")
}

func TestAFactThatFailsIsReadAgainEach5Minutes(t *testing.T) {
	eachOutcomeForge(t, func(t *testing.T, w *outcomeWorld, h outcomeHost) {
		pr := w.run(h, "r-1")
		w.step(time.Hour)
		w.f.FailPath(h.prCommitsPath(pr), http.StatusServiceUnavailable, "The commits are down")
		w.f.Merge(outcomeRepo, pr)
		w.step(prCheckEvery)

		if got := w.rawOutcome("r-1"); got["final"] != false || got["people_commits"] != unknown {
			t.Errorf("after a failed read, the outcome is %v, want people_commits unknown, and not final", got)
		}
		w.mustBeClosed("r-1", w.clock())
		if log := w.log.String(); !strings.Contains(log, "The commits are down") || !strings.Contains(log, "r-1") {
			t.Errorf("the log does not say why the read of r-1 failed:\n%s", log)
		}
		w.quiet(4*time.Minute, "before the next try")
		before := w.f.APICalls()
		w.step(2 * time.Minute)
		if w.f.APICalls() == before {
			t.Error("the forge got no request in the 6 minutes after the failed read, want one more try")
		}
		if n := len(w.events("r-1", "outcome_row")); n != 0 {
			t.Errorf("there are %d outcome_row events before the facts are final, want none", n)
		}

		w.f.FailPath(h.prCommitsPath(pr), 0, "")
		w.step(5 * time.Minute)

		o := w.outcome("r-1")
		if !o.Final || o.PeopleCommits != (dispatcherapi.KnownCount{Known: true}) || o.OpenSeconds != (dispatcherapi.KnownCount{Known: true, N: 3600}) {
			t.Errorf("after the forge works again, the outcome is %+v, want final, 0 people commits and 3600 s", o)
		}
		if n := len(w.events("r-1", "outcome_row")); n != 1 {
			t.Errorf("there are %d outcome_row events, want 1", n)
		}
	})
}

func TestAfter24HoursOfFailuresTheKnownFactsAreFinalAndTheOthersUnknown(t *testing.T) {
	eachOutcomeForge(t, func(t *testing.T, w *outcomeWorld, h outcomeHost) {
		pr := w.run(h, "r-1")
		w.step(time.Hour)
		w.f.FailPath(h.prCommitsPath(pr), http.StatusServiceUnavailable, "The commits are down")
		merge := w.f.Merge(outcomeRepo, pr)
		w.step(prCheckEvery)
		w.step(23*time.Hour + 50*time.Minute)
		if o := w.outcome("r-1"); o.Final {
			t.Errorf("10 minutes before the end of the 24 hours, the outcome is %+v, want not final", o)
		}

		w.step(20 * time.Minute)

		got := w.rawOutcome("r-1")
		if got["final"] != true || got["people_commits"] != unknown || got["open_seconds"] != 3600.0 {
			t.Errorf("after 24 hours, the outcome is %v, want final, people_commits unknown and open_seconds 3600", got)
		}
		events := w.events("r-1", "outcome_row")
		if len(events) != 1 || events[0]["outcome.people_commits"] != unknown || events[0]["outcome.open_seconds"] != 3600.0 {
			t.Errorf("the outcome_row events are %v, want one with the same values", events)
		}

		w.f.FailPath(h.prCommitsPath(pr), 0, "")
		revert := w.commit("main", "This reverts commit "+merge+".")
		w.step(nextSearch)

		o := w.outcome("r-1")
		if o.PeopleCommits.Known {
			t.Errorf("people_commits is %+v after the facts were final, want it to stay unknown", o.PeopleCommits)
		}
		if o.Revert.State != "found" || o.Revert.Commit != revert {
			t.Errorf("the revert is %+v, want %s found also when a fact is unknown", o.Revert, revert)
		}
	})
}

func TestAForgeThatHangsForTheOutcomeDelaysNoClose(t *testing.T) {
	w := newOutcomeWorld(t)
	first, second, third := w.run(onBitbucket, "r-1"), w.run(onBitbucket, "r-2"), w.run(onBitbucket, "r-3")
	w.step(time.Hour)
	reached, release := w.f.HangPath("/commit")
	w.f.Merge(outcomeRepo, first)
	w.advance(prCheckEvery)
	w.settleCloses()
	w.mustBeClosed("r-1", w.clock())
	w.reached(reached)

	if got := w.rawOutcome("r-1"); got["outcome"] != "merged" || got["final"] != false || got["open_seconds"] != unknown || got["people_commits"] != unknown {
		t.Errorf("while the forge hangs, the outcome of r-1 is %v, want merged with unknown values, and not final", got)
	}

	w.f.SetState(outcomeRepo, second, "DECLINED")
	w.advance(prCheckEvery)
	w.settleCloses()
	w.mustBeClosed("r-2", w.clock())
	w.f.Merge(outcomeRepo, third)
	w.webhook("{req-3}", fakeforge.EventPRFulfilled, third)
	w.waitClosed("r-3")
	w.mustBeClosed("r-3", w.clock())

	release()
	w.step(prCheckEvery)
	for _, id := range []string{"r-1", "r-2", "r-3"} {
		w.mustHaveOneOutcome(id)
	}
}

func TestARestartContinuesTheFactsAndTheSearch(t *testing.T) {
	eachOutcomeForge(t, func(t *testing.T, w *outcomeWorld, h outcomeHost) {
		pr := w.run(h, "r-1")
		w.step(time.Hour)
		reached, release := w.f.HangPath("/commit")
		merge := w.f.Merge(outcomeRepo, pr)
		w.advance(prCheckEvery)
		w.reached(reached)
		w.shut()
		release()
		w.open()
		w.step(prCheckEvery)
		if o := w.outcome("r-1"); !o.Final || o.OpenSeconds.N != 3600 || o.Revert.State != "watching" {
			t.Fatalf("after a restart during the read of the facts, the outcome is %+v, want final, 3600 s and watching", o)
		}

		w.shut()
		w.advance(3 * day)
		at := w.clock()
		revert := w.commit("main", "This reverts commit "+merge+".")
		w.advance(2 * time.Hour)
		w.open()
		w.settle()

		if o := w.outcome("r-1"); o.Revert.State != "found" || o.Revert.Commit != revert || o.Revert.At == nil || !o.Revert.At.Equal(at) {
			t.Errorf("after a restart, the revert is %+v, want %s found with the time %s", o.Revert, revert, at)
		}
		w.mustHaveEventsOf("r-1", "watching", "found")
	})
}

// mustHaveEventsOf compares the revert states of the outcome_row events.
func (w *outcomeWorld) mustHaveEventsOf(id string, want ...string) {
	w.t.Helper()
	var got []string
	for _, event := range w.events(id, "outcome_row") {
		got = append(got, fmt.Sprint(event["outcome.revert_state"]))
	}
	if !slices.Equal(got, want) {
		w.t.Errorf("the outcome_row events of %s have the revert states %q, want %q", id, got, want)
	}
}

func TestTheMessageOfACommitOnTheBaseBranchSaysThatItIsTheRevert(t *testing.T) {
	const other = "0123456789abcdef0123456789abcdef01234567"
	eachOutcomeForge(t, func(t *testing.T, w *outcomeWorld, h outcomeHost) {
		w.commit("release", "Start the release")
		cases := []struct {
			name, base, branch string
			noMergeCommit      bool
			message            func(merge string, pr int) string
			found, githubOnly  bool
		}{
			{name: "the whole hash", found: true,
				message: func(merge string, _ int) string { return "Revert \"Fix\"\n\nThis reverts commit " + merge + ".\n" }},
			{name: "the first 12 characters", found: true,
				message: func(merge string, _ int) string { return "Undo it. This reverts commit " + merge[:12] + "." }},
			{name: "fewer than 12 characters",
				message: func(merge string, _ int) string { return "This reverts commit " + merge[:11] + "." }},
			{name: "another commit", message: func(string, int) string { return "This reverts commit " + other + "." }},
			{name: "the hash with other words", message: func(merge string, _ int) string { return "Follow-up of " + merge }},
			{name: "on another branch than the base", branch: "release",
				message: func(merge string, _ int) string { return "This reverts commit " + merge + "." }},
			{name: "on a base that is not main", base: "release", branch: "release", found: true,
				message: func(merge string, _ int) string { return "This reverts commit " + merge + "." }},
			{name: "GitHub's Revert button", githubOnly: true, found: true,
				message: func(_ string, pr int) string {
					return fmt.Sprintf("Revert \"Fix\" (#99)\n\nReverts %s#%d", outcomeRepo, pr)
				}},
			{name: "GitHub's Revert button for an unknown merge commit", githubOnly: true, noMergeCommit: true, found: true,
				message: func(_ string, pr int) string { return fmt.Sprintf("Reverts %s#%d", outcomeRepo, pr) }},
			{name: "a PR whose number only starts the same", githubOnly: true,
				message: func(_ string, pr int) string { return fmt.Sprintf("Reverts %s#%d0", outcomeRepo, pr) }},
			{name: "a PR of another repository", githubOnly: true,
				message: func(_ string, pr int) string { return fmt.Sprintf("Reverts example/other#%d", pr) }},
		}
		merges, prs, reverts := map[int]string{}, map[int]int{}, map[int]string{}
		for i, c := range cases {
			if c.githubOnly && h.kind != dispatcherapi.ForgeGitHub {
				continue
			}
			prs[i] = w.runOn(h, fmt.Sprintf("r-%d", i), orMain(c.base))
		}
		w.step(time.Hour)
		for i, pr := range prs {
			if cases[i].noMergeCommit {
				w.f.SetState(outcomeRepo, pr, "MERGED")
			} else {
				merges[i] = w.f.Merge(outcomeRepo, pr)
			}
		}
		w.step(2 * prCheckEvery)
		at := w.clock()
		for i, pr := range prs {
			reverts[i] = w.commit(orMain(cases[i].branch), cases[i].message(merges[i], pr))
		}
		w.step(nextSearch)

		for i := range prs {
			o, want := w.outcome(fmt.Sprintf("r-%d", i)), "watching "
			if cases[i].found {
				want = "found " + reverts[i]
			}
			if got := o.Revert.State + " " + o.Revert.Commit; got != want {
				t.Errorf("%s: the revert is %q, want %q", cases[i].name, got, want)
			}
			if cases[i].found && (o.Revert.At == nil || !o.Revert.At.Equal(at)) {
				t.Errorf("%s: the time of the revert is %v, want %s", cases[i].name, o.Revert.At, at)
			}
		}
	})
}

func orMain(branch string) string {
	if branch == "" {
		return "main"
	}
	return branch
}

func TestTheOldestOfTwoRevertsIsTheRevert(t *testing.T) {
	eachOutcomeForge(t, func(t *testing.T, w *outcomeWorld, h outcomeHost) {
		_, merge, _ := w.merged(h, "r-1")
		w.advance(10 * time.Minute)
		at, oldest := w.clock(), w.commit("main", "This reverts commit "+merge+".")
		w.advance(10 * time.Minute)
		w.commit("main", "Once more. This reverts commit "+merge+".")
		w.step(nextSearch)

		if o := w.outcome("r-1"); o.Revert.Commit != oldest || o.Revert.At == nil || !o.Revert.At.Equal(at) {
			t.Errorf("the revert is %+v, want the oldest one, %s at %s", o.Revert, oldest, at)
		}
		w.quiet(nextSearch, "after the revert is found")
		w.quiet(15*day, "after the revert is found")
		w.mustHaveEventsOf("r-1", "watching", "found")
	})
}

// The revert commit is older than the searches that ran before its merge.
func TestARevertThatIsMergedLateIsFound(t *testing.T) {
	eachOutcomeForge(t, func(t *testing.T, w *outcomeWorld, h outcomeHost) {
		_, merge, _ := w.merged(h, "r-1")
		w.step(day)
		at, revert := w.clock(), w.commit("undo", "This reverts commit "+merge+".")
		w.step(day)
		w.step(day)
		if o := w.outcome("r-1"); o.Revert.State != "watching" {
			t.Errorf("before the merge of the revert, its state is %+v, want watching", o.Revert)
		}
		w.f.Merge(outcomeRepo, w.openPR(h, "undo", "main").ID)
		w.step(nextSearch)

		if o := w.outcome("r-1"); o.Revert.State != "found" || o.Revert.Commit != revert || !o.Revert.At.Equal(at) {
			t.Errorf("the revert is %+v, want %s found with its commit time %s", o.Revert, revert, at)
		}
	})
}

func TestTheSearchForARevertRunsOneTimeEach6Hours(t *testing.T) {
	eachOutcomeForge(t, func(t *testing.T, w *outcomeWorld, h outcomeHost) {
		w.merged(h, "r-1")
		w.step(nextSearch)
		for range 2 {
			w.quiet(5*time.Hour+58*time.Minute, "in the 6 hours after a search")
			before := w.f.APICalls()
			w.step(3 * time.Minute)
			if w.f.APICalls() == before {
				t.Error("the forge got no request 6 hours after a search, want the next search")
			}
		}
	})
}

func TestTheLastSearchIsAt14DaysAndNothingFollows(t *testing.T) {
	eachOutcomeForge(t, func(t *testing.T, w *outcomeWorld, h outcomeHost) {
		reverted, kept := w.run(h, "reverted"), w.run(h, "kept")
		w.step(time.Hour)
		merge, keptMerge := w.f.Merge(outcomeRepo, reverted), w.f.Merge(outcomeRepo, kept)
		w.step(13*day + 23*time.Hour)
		w.settle()
		for _, id := range []string{"reverted", "kept"} {
			if o := w.outcome(id); !o.Final || o.Revert.State != "watching" {
				t.Errorf("one hour before the 14 days, %s is %+v, want final and watching", id, o)
			}
		}
		w.advance(30 * time.Minute)
		revert := w.commit("main", "This reverts commit "+merge+".")
		w.step(2 * time.Hour)

		if o := w.outcome("reverted"); o.Revert.State != "found" || o.Revert.Commit != revert {
			t.Errorf("the last search gives %+v, want %s found", o.Revert, revert)
		}
		if o := w.outcome("kept"); o.Revert.State != "none" || o.Revert.Commit != "" || o.Revert.At != nil {
			t.Errorf("the last search gives %+v for a PR with no revert, want none", o.Revert)
		}

		w.commit("main", "This reverts commit "+keptMerge+".")
		w.quiet(nextSearch, "after the last search")
		w.quiet(5*day, "after the last search")
		if o := w.outcome("kept"); o.Revert.State != "none" {
			t.Errorf("a revert after the last search changes the row to %+v, want none", o.Revert)
		}
		w.mustHaveEventsOf("reverted", "watching", "found")
		w.mustHaveEventsOf("kept", "watching", "none")
	})
}

func TestASearchThatFailsForDaysGoesOn(t *testing.T) {
	eachOutcomeForge(t, func(t *testing.T, w *outcomeWorld, h outcomeHost) {
		_, merge, _ := w.merged(h, "r-1")
		w.f.FailPath(h.searchPath(), http.StatusServiceUnavailable, "The search is down")
		for range 6 {
			w.step(12 * time.Hour)
		}
		if o := w.outcome("r-1"); o.Revert.State != "watching" {
			t.Errorf("after 3 days of failed searches, the revert is %+v, want watching", o.Revert)
		}
		if !strings.Contains(w.log.String(), "The search is down") {
			t.Errorf("the log does not say why the search failed:\n%s", w.log.String())
		}
		w.f.FailPath(h.searchPath(), 0, "")
		revert := w.commit("main", "This reverts commit "+merge+".")
		w.step(nextSearch)
		if o := w.outcome("r-1"); o.Revert.State != "found" || o.Revert.Commit != revert {
			t.Errorf("after the forge works again, the revert is %+v, want %s found", o.Revert, revert)
		}
	})
}

func TestALastSearchThatFailsIsTriedAgainFor24HoursAndThenTheRevertIsUnknown(t *testing.T) {
	eachOutcomeForge(t, func(t *testing.T, w *outcomeWorld, h outcomeHost) {
		w.merged(h, "r-1")
		w.step(13 * day)
		w.f.FailPath(h.searchPath(), http.StatusServiceUnavailable, "The search is down")
		w.step(day)
		for range 22 {
			w.step(time.Hour)
		}
		if o := w.outcome("r-1"); o.Revert.State != "watching" {
			t.Errorf("22 hours after the first last search, the revert is %+v, want watching", o.Revert)
		}
		for range 4 {
			w.step(time.Hour)
		}
		if o := w.outcome("r-1"); o.Revert.State != unknown || o.Revert.At != nil {
			t.Errorf("26 hours after the first last search, the revert is %+v, want unknown and not none", o.Revert)
		}
		w.f.FailPath(h.searchPath(), 0, "")
		w.quiet(3*day, "after an unknown revert")
		w.mustHaveEventsOf("r-1", "watching", unknown)
	})
}

func TestALastSearchThatWorksAfterAFailureGivesNone(t *testing.T) {
	eachOutcomeForge(t, func(t *testing.T, w *outcomeWorld, h outcomeHost) {
		w.merged(h, "r-1")
		w.step(13 * day)
		w.f.FailPath(h.searchPath(), http.StatusServiceUnavailable, "The search is down")
		w.step(day)
		w.f.FailPath(h.searchPath(), 0, "")
		w.step(nextSearch)
		if o := w.outcome("r-1"); o.Revert.State != "none" {
			t.Errorf("after a last search that worked, the revert is %+v, want none", o.Revert)
		}
	})
}

func TestTheOutcomeRowEventHasItsAttributesAndDoesNotMoveTheTimeOfTheLastEvent(t *testing.T) {
	w := newOutcomeWorld(t)
	pr := w.run(onBitbucket, "r-1", fakeforge.Commit{Email: agentEmail, Message: "Fix"}, fakeforge.Commit{Message: "Change it"})
	w.step(time.Hour)
	w.f.FailPath(onBitbucket.prCommitsPath(pr), http.StatusServiceUnavailable, "The commits are down")
	merge := w.f.Merge(outcomeRepo, pr)
	w.step(prCheckEvery)
	closed := w.clock()
	w.f.FailPath(onBitbucket.prCommitsPath(pr), 0, "")
	w.step(5 * time.Minute)

	check := func(n int, want map[string]any) map[string]any {
		t.Helper()
		events := w.events("r-1", "outcome_row")
		if len(events) != n {
			t.Fatalf("the Run has %d outcome_row events, want %d", len(events), n)
		}
		event := events[n-1]
		for name, value := range want {
			if event[name] != value {
				t.Errorf("event %d: %s is %v, want %v", n, name, event[name], value)
			}
		}
		if event["time"] != jsonTime(w.clock()) {
			t.Errorf("event %d has the time %v, want the time of the change, %s", n, event["time"], jsonTime(w.clock()))
		}
		_, detail := w.detailed("r-1")
		if !detail.Row.LastEventAt.Equal(closed) {
			t.Errorf("after event %d, last_event_at is %s, want the time of the close, %s", n, detail.Row.LastEventAt, closed)
		}
		stored := detailEvents(t, detail)
		if last := stored[len(stored)-1]; !reflect.DeepEqual(last, event) {
			t.Errorf("the last event of the detail is\n%v\nwant the line of the outbox\n%v", last, event)
		}
		return event
	}
	common := map[string]any{"run.id": "r-1", "run.pr.outcome": "merged", "outcome.pr_id": float64(pr), "outcome.result": "merged",
		"outcome.final": true, "outcome.open_seconds": 3600.0, "outcome.people_commits": 1.0}
	first := check(1, common)
	if first["outcome.revert_state"] != "watching" {
		t.Errorf("event 1: outcome.revert_state is %v, want watching", first["outcome.revert_state"])
	}

	w.step(day)
	at, revert := w.clock(), w.commit("main", "This reverts commit "+merge+".")
	w.step(nextSearch)

	common["outcome.revert_state"], common["outcome.revert_commit"] = "found", revert
	second := check(2, common)
	if got, err := time.Parse(time.RFC3339Nano, fmt.Sprint(second["outcome.revert_at"])); err != nil || !got.Equal(at) {
		t.Errorf("event 2: outcome.revert_at is %v, want %s", second["outcome.revert_at"], jsonTime(at))
	}
	if second["run.seq"].(float64) <= first["run.seq"].(float64) {
		t.Errorf("run.seq goes from %v to %v, want the later event to have the higher one", first["run.seq"], second["run.seq"])
	}
}

func TestTheOutcomeRowOfAnotherOrganizationIsNotFound(t *testing.T) {
	w := newOutcomeWorld(t)
	w.solidTrace.Token(otherOrgToken, recorder.Answer{Sub: "301", Username: "zoe@example.com", Scope: "factory",
		Organizations: []recorder.Organization{{ID: 8, Slug: "other", Name: "Other", Role: "admin"}}})
	_, merge, _ := w.merged(onBitbucket, "r-1")
	revert := w.commit("main", "This reverts commit "+merge+".")
	w.step(nextSearch)
	if o := w.outcome("r-1"); o.Revert.Commit != revert {
		t.Fatalf("before the Run moves to Organization 8, its revert is %+v, want %s", o.Revert, revert)
	}
	w.exec(`UPDATE runs SET organization_id = '8', organization_slug = 'other' WHERE id = 'r-1'`)

	rec := w.getRuns(listReaderToken, "/r-1?detail=1")
	if rec.Code != http.StatusNotFound || strings.Contains(rec.Body.String(), revert) {
		t.Errorf("GET /runs/r-1?detail=1: %d %s, want 404 and nothing of the outcome row", rec.Code, rec.Body)
	}
	if rec := w.getRuns(otherOrgToken, "/r-1?detail=1"); rec.Code != http.StatusForbidden {
		t.Errorf("GET /runs/r-1?detail=1 with a token of Organization 8: %d %s, want 403", rec.Code, rec.Body)
	}
}

func TestADatabaseOfSchema63GetsOutcomeRowsOnlyForThePRsThatAreDecidedLater(t *testing.T) {
	db, path, step := databaseBefore(t, "ADD COLUMN report_session_id")
	w := outcomeWorldOn(t, path)
	w.f.AddCommits(outcomeRepo, "agent/open", fakeforge.Commit{Email: agentEmail, Message: "Fix"})
	pr := w.openPR(onBitbucket, "agent/open", "main")
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(migrations[step])
	exec(fmt.Sprintf(`PRAGMA user_version = %d`, step+1))
	created := w.clock().Add(-time.Hour).UnixMicro()
	for _, r := range []struct {
		id, outcome string
		pr          int
		closed      any
	}{{"closed", "merged", 901, created}, {"decided", "declined", 902, nil}, {"open", "", pr.ID, nil}} {
		exec(`INSERT INTO runs (id, organization_id, organization_slug, project, project_id, prompt, state, started_by_id,
			started_by_name, created_at, base_branch, repository, last_event_at, pr_id, pr_url, pr_outcome, closed_at)
			VALUES (?, '7', 'example', 'shop', '42', 'Fix it', 'done', ?, ?, ?, 'main', ?, ?, ?, 'https://example.com/pr', ?, ?)`,
			r.id, ana.id, ana.name, created, onBitbucket.host+"/"+outcomeRepo, created, r.pr, r.outcome, r.closed)
	}
	var schema int
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&schema); err != nil || schema != 63 {
		t.Fatalf("the database has the schema %d (%v), want 63", schema, err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	w.open()
	w.connect()
	w.step(time.Hour)
	w.f.Merge(outcomeRepo, pr.ID)
	w.step(prCheckEvery)

	if o := w.outcome("open"); o.Outcome != "merged" || !o.Final || o.PRID != pr.ID {
		t.Errorf("the PR that is merged after the upgrade has the outcome row %+v, want merged and final", o)
	}
	for _, id := range []string{"closed", "decided"} {
		run, detail := w.detailed(id)
		if detail.Outcome != nil || run.PROutcome == "" || run.ClosedAt == nil {
			t.Errorf("the Run %s, decided before the upgrade, has the outcome row %+v, the PR outcome %q and the close %v; want no row, and closed",
				id, detail.Outcome, run.PROutcome, run.ClosedAt)
		}
	}
}

func TestTheAnswerOfARunWithAnOutcomeRowIsReadByTheClient(t *testing.T) {
	w := newOutcomeWorld(t)
	pr, _, _ := w.merged(onBitbucket, "r-1")
	srv := httptest.NewServer(w.d.Handler())
	t.Cleanup(srv.Close)
	client := &dispatcherapi.Client{URL: srv.URL, HTTP: srv.Client(), Tokens: listTokens{}, Version: "dev"}

	run, err := client.GetDetail(context.Background(), "r-1")

	if err != nil || run.Detail == nil || run.Detail.Outcome == nil {
		t.Fatalf("GetDetail gives %+v (%v), want an outcome", run.Detail, err)
	}
	got, _ := json.Marshal(run.Detail.Outcome)
	want, _ := json.Marshal(w.rawOutcome("r-1"))
	var gotJSON, wantJSON any
	_ = json.Unmarshal(got, &gotJSON)
	_ = json.Unmarshal(want, &wantJSON)
	if !reflect.DeepEqual(gotJSON, wantJSON) || run.Detail.Outcome.PRID != pr {
		t.Errorf("the client reads the outcome\n%s\nwant\n%s", got, want)
	}
}

func TestAMergeCommitFromBeforeItsPRGivesNoDecisionTimeAndItsRevertIsFound(t *testing.T) {
	eachOutcomeForge(t, func(t *testing.T, w *outcomeWorld, h outcomeHost) {
		opened := w.clock()
		reverted, kept := w.run(h, "reverted"), w.run(h, "kept")
		w.step(time.Hour)
		w.forgeBehind.Store(int64(20 * day))
		merge := w.f.Merge(outcomeRepo, reverted)
		w.f.Merge(outcomeRepo, kept)
		w.forgeBehind.Store(0)
		w.step(prCheckEvery)
		for _, id := range []string{"reverted", "kept"} {
			if got := w.rawOutcome(id); got["decided_at"] != nil || got["open_seconds"] != unknown || got["opened_at"] != jsonTime(opened) || got["final"] != true {
				t.Errorf("the outcome of %s is %v, want decided_at null, open_seconds unknown, the time of the open, and final", id, got)
			}
		}

		w.step(3 * day)
		at, revert := w.clock(), w.commit("main", "This reverts commit "+merge+".")
		w.step(nextSearch)
		if o := w.outcome("reverted"); o.Revert.State != "found" || o.Revert.Commit != revert || o.Revert.At == nil || !o.Revert.At.Equal(at) {
			t.Errorf("3 days after the row was recorded, the revert is %+v, want %s found with the time %s", o.Revert, revert, at)
		}
		w.step(10 * day)
		if o := w.outcome("kept"); o.Revert.State != "watching" {
			t.Errorf("13 days after the row was recorded, the revert is %+v, want watching", o.Revert)
		}
		w.step(day)
		if o := w.outcome("kept"); o.Revert.State != "none" {
			t.Errorf("14 days after the row was recorded, the revert is %+v, want none", o.Revert)
		}
	})
}

func TestARateLimitStopsTheReadsOfTheOutcomeRowsOfItsForgeFor15Minutes(t *testing.T) {
	eachOutcomeForge(t, func(t *testing.T, w *outcomeWorld, h outcomeHost) {
		other := onGitHub
		if h == onGitHub {
			other = onBitbucket
		}
		first, second, later := w.run(h, "r-1"), w.run(h, "r-2"), w.run(h, "r-3")
		elsewhere := w.run(other, "r-4")
		w.step(time.Hour)
		for _, pr := range []int{first, second} {
			w.f.FailPath(h.prCommitsPath(pr), http.StatusTooManyRequests, "Rate limit exceeded")
		}
		for _, pr := range []int{first, second, elsewhere} {
			w.f.SetState(outcomeRepo, pr, "DECLINED")
		}
		w.step(prCheckEvery)

		read := 0
		for _, id := range []string{"r-1", "r-2"} {
			w.mustBeClosed(id, w.clock())
			o := w.outcome(id)
			if o.Final {
				t.Errorf("after the 429, the outcome row of %s is %+v, want not final", id, o)
			}
			if o.OpenedAt != nil {
				read++
			}
		}
		if read > 1 {
			t.Error("the forge got the reads of the two rows, want no read of the second one after the 429")
		}
		w.mustHaveOneOutcome("r-4")

		w.f.SetState(outcomeRepo, later, "DECLINED")
		w.step(prCheckEvery)
		w.mustBeClosed("r-3", w.clock())
		if o := w.outcome("r-3"); o.Final || o.OpenedAt != nil {
			t.Errorf("5 minutes after the 429, the outcome row of r-3 is %+v, want no read of it", o)
		}

		for _, pr := range []int{first, second} {
			w.f.FailPath(h.prCommitsPath(pr), 0, "")
		}
		w.quiet(5*time.Minute, "10 minutes after the 429")
		w.quiet(4*time.Minute, "14 minutes after the 429")
		w.step(2 * time.Minute)
		for _, id := range []string{"r-1", "r-2", "r-3"} {
			w.mustHaveOneOutcome(id)
		}
	})
}

func TestARateLimitOfASearchForARevertStopsTheNextSearches(t *testing.T) {
	eachOutcomeForge(t, func(t *testing.T, w *outcomeWorld, h outcomeHost) {
		ids, merges := []string{"r-1", "r-2", "r-3"}, []string{}
		var prs []int
		for _, id := range ids {
			prs = append(prs, w.run(h, id))
		}
		w.step(time.Hour)
		for _, pr := range prs {
			merges = append(merges, w.f.Merge(outcomeRepo, pr))
		}
		w.step(prCheckEvery)
		for _, merge := range merges {
			w.commit("main", "This reverts commit "+merge+".")
		}
		w.f.FailPath(h.searchPath(), http.StatusTooManyRequests, "Rate limit exceeded")
		before := w.f.APICalls()
		w.step(nextSearch)
		if n := w.f.APICalls() - before; n != 1 {
			t.Errorf("the forge got %d searches for the 3 rows, want 1: it answered 429", n)
		}
		w.f.FailPath(h.searchPath(), 0, "")
		w.quiet(14*time.Minute, "after the 429 of a search")
		w.step(2 * time.Minute)

		found := 0
		for _, id := range ids {
			if w.outcome(id).Revert.State == "found" {
				found++
			}
		}
		if found < 2 {
			t.Errorf("16 minutes after the 429, %d reverts are found, want those of the 2 rows that waited", found)
		}
	})
}

func TestAnOutcomeRowThatFailsAfterALongStopGetsItsOwn24Hours(t *testing.T) {
	eachOutcomeForge(t, func(t *testing.T, w *outcomeWorld, h outcomeHost) {
		once, always := w.run(h, "once"), w.run(h, "always")
		w.step(time.Hour)
		reached, release := w.f.HangPath("/commit")
		w.f.Merge(outcomeRepo, once)
		w.f.Merge(outcomeRepo, always)
		w.advance(prCheckEvery)
		w.settleCloses()
		w.reached(reached)
		w.shut()
		release()
		for _, pr := range []int{once, always} {
			w.f.FailPath(h.prCommitsPath(pr), http.StatusServiceUnavailable, "The commits are down")
		}
		w.advance(30 * time.Hour)
		w.open()
		w.settle()
		for _, id := range []string{"once", "always"} {
			if o := w.outcome(id); o.Final {
				t.Errorf("after the first failure, 30 hours after the merge, the outcome of %s is %+v, want not final", id, o)
			}
		}

		w.f.FailPath(h.prCommitsPath(once), 0, "")
		w.step(factsRetryEvery)
		if o := w.outcome("once"); !o.Final || o.PeopleCommits != (dispatcherapi.KnownCount{Known: true}) || !o.OpenSeconds.Known {
			t.Errorf("after the next try, the outcome is %+v, want final with each value known", o)
		}
		w.step(23*time.Hour + 45*time.Minute)
		if o := w.outcome("always"); o.Final {
			t.Errorf("10 minutes before the end of 24 hours of failures, the outcome is %+v, want not final", o)
		}
		w.step(20 * time.Minute)
		if o := w.outcome("always"); !o.Final || o.PeopleCommits.Known {
			t.Errorf("after 24 hours of failures, the outcome is %+v, want final with people_commits unknown", o)
		}
	})
}

// stoppedPast14Days gives a merged PR whose last search is the first thing
// that the Dispatcher does after a stop, more than 24 hours late. It fails.
func (w *outcomeWorld) stoppedPast14Days(h outcomeHost, id string) {
	w.t.Helper()
	w.merged(h, id)
	w.step(13 * day)
	w.shut()
	w.f.FailPath(h.searchPath(), http.StatusServiceUnavailable, "The search is down")
	w.advance(3 * day)
	w.open()
	w.settle()
	if o := w.outcome(id); o.Revert.State != "watching" {
		w.t.Errorf("after the first failure of the last search, the revert is %+v, want watching", o.Revert)
	}
}

func TestALastSearchThatFailsOneTimeAfterALongStopIsTriedAgain(t *testing.T) {
	eachOutcomeForge(t, func(t *testing.T, w *outcomeWorld, h outcomeHost) {
		w.stoppedPast14Days(h, "r-1")
		w.f.FailPath(h.searchPath(), 0, "")
		w.step(nextSearch)
		if o := w.outcome("r-1"); o.Revert.State != "none" {
			t.Errorf("after the next try, the revert is %+v, want none", o.Revert)
		}
		w.mustHaveEventsOf("r-1", "watching", "none")
	})
}

func TestALastSearchThatFailsAfterALongStopIsTriedFor24Hours(t *testing.T) {
	eachOutcomeForge(t, func(t *testing.T, w *outcomeWorld, h outcomeHost) {
		w.stoppedPast14Days(h, "r-1")
		for range 22 {
			w.step(time.Hour)
		}
		if o := w.outcome("r-1"); o.Revert.State != "watching" {
			t.Errorf("after 22 hours of failures, the revert is %+v, want watching", o.Revert)
		}
		for range 4 {
			w.step(time.Hour)
		}
		if o := w.outcome("r-1"); o.Revert.State != unknown {
			t.Errorf("after 26 hours of failures, the revert is %+v, want unknown", o.Revert)
		}
		w.mustHaveEventsOf("r-1", "watching", unknown)
	})
}

// fastForwards is the Bitbucket API of f, where the merge commit of each PR is
// also the last commit of its source branch.
func fastForwards(t *testing.T, f *fakeforge.Forge) string {
	t.Helper()
	target, err := url.Parse(f.URL())
	if err != nil {
		t.Fatal(err)
	}
	onePR := regexp.MustCompile(`/pullrequests/\d+$`)
	proxy := httputil.NewSingleHostReverseProxy(target)
	proxy.ModifyResponse = func(r *http.Response) error {
		if r.StatusCode != http.StatusOK || !onePR.MatchString(r.Request.URL.Path) {
			return nil
		}
		var pr map[string]any
		if err := json.NewDecoder(r.Body).Decode(&pr); err != nil {
			return err
		}
		r.Body.Close()
		if merge := pr["merge_commit"]; merge != nil {
			pr["source"].(map[string]any)["commit"] = merge
		}
		body, err := json.Marshal(pr)
		if err != nil {
			return err
		}
		r.Body, r.ContentLength = io.NopCloser(bytes.NewReader(body)), int64(len(body))
		r.Header.Set("Content-Length", strconv.Itoa(len(body)))
		return nil
	}
	srv := httptest.NewServer(proxy)
	t.Cleanup(srv.Close)
	return srv.URL + "/2.0"
}

func TestARevertOfAFastForwardMergeIsFound(t *testing.T) {
	w := outcomeWorldOn(t, filepath.Join(t.TempDir(), "dispatcher.sqlite3"))
	w.bitbucketAPI = fastForwards(t, w.f)
	w.open()
	w.connect()
	pr := w.run(onBitbucket, "r-1")
	w.step(time.Hour)
	merge := w.f.Merge(outcomeRepo, pr)
	w.step(prCheckEvery)
	if o := w.outcome("r-1"); !o.Final || o.DecidedAt != nil || o.OpenSeconds.Known || o.Revert.State != "watching" {
		t.Errorf("after a fast-forward, the outcome is %+v, want final, an unknown decision time, and watching", o)
	}

	w.step(3 * day)
	at, revert := w.clock(), w.commit("main", "This reverts commit "+merge+".")
	w.step(nextSearch)
	if o := w.outcome("r-1"); o.Revert.State != "found" || o.Revert.Commit != revert || o.Revert.At == nil || !o.Revert.At.Equal(at) {
		t.Errorf("the revert is %+v, want %s found with the time %s", o.Revert, revert, at)
	}
}

// The row keeps the 12 characters of the merge commit that the PR has.
func TestAfter24HoursWithNoReadOfTheMergeCommitItsRevertIsFound(t *testing.T) {
	w := newOutcomeWorld(t)
	w.commit("release", "Start the release")
	opened := w.clock()
	pr := w.runOn(onBitbucket, "r-1", "release")
	w.step(time.Hour)
	w.f.FailPath("/commit/", http.StatusServiceUnavailable, "The merge commit is down")
	merge := w.f.Merge(outcomeRepo, pr)
	w.step(prCheckEvery)
	if o := w.outcome("r-1"); o.Final {
		t.Errorf("after the first failure, the outcome is %+v, want not final", o)
	}
	w.step(day + time.Minute)

	got := w.rawOutcome("r-1")
	if got["final"] != true || got["opened_at"] != jsonTime(opened) || got["decided_at"] != nil || got["open_seconds"] != unknown ||
		got["people_commits"] != 0.0 {
		t.Errorf("after 24 hours, the outcome is %v, want final, the time of the open, 0 people_commits, and an unknown decision time", got)
	}
	revert := w.commit("release", "This reverts commit "+merge+".")
	w.step(nextSearch)
	if o := w.outcome("r-1"); o.Revert.State != "found" || o.Revert.Commit != revert {
		t.Errorf("the revert is %+v, want %s found on release", o.Revert, revert)
	}
}

// Bitbucket gives the open with a part of a second, and the merge without it.
func TestAnOutcomeRowDecidedInTheSecondOfTheOpenIsOpenFor0Seconds(t *testing.T) {
	eachOutcomeForge(t, func(t *testing.T, w *outcomeWorld, h outcomeHost) {
		w.advance(600 * time.Millisecond)
		same, before := w.run(h, "same"), w.run(h, "before")
		w.advance(300 * time.Millisecond)
		w.f.Merge(outcomeRepo, same)
		w.forgeBehind.Store(int64(time.Second))
		w.f.Merge(outcomeRepo, before)
		w.forgeBehind.Store(0)
		w.step(prCheckEvery)

		for id, want := range map[string]any{"same": 0.0, "before": unknown} {
			if got := w.rawOutcome(id); got["open_seconds"] != want || got["final"] != true {
				t.Errorf("%s: open_seconds is %v (final %v), want %v and final", id, got["open_seconds"], got["final"], want)
			}
		}
	})
}

func TestALateLastSearchFindsOnlyARevertOfThe14Days(t *testing.T) {
	eachOutcomeForge(t, func(t *testing.T, w *outcomeWorld, h outcomeHost) {
		inTime, late := w.run(h, "in-time"), w.run(h, "late")
		w.step(time.Hour)
		merge, lateMerge := w.f.Merge(outcomeRepo, inTime), w.f.Merge(outcomeRepo, late)
		w.step(prCheckEvery)
		w.step(13 * day)
		w.shut()
		w.advance(12 * time.Hour)
		revert := w.commit("main", "This reverts commit "+merge+".")
		w.advance(day - prCheckEvery)
		w.commit("main", "This reverts commit "+lateMerge+".")
		w.advance(time.Hour)
		w.open()
		w.settle()

		if o := w.outcome("in-time"); o.Revert.State != "found" || o.Revert.Commit != revert {
			t.Errorf("the revert after 13.5 days is %+v, want %s found", o.Revert, revert)
		}
		if o := w.outcome("late"); o.Revert.State != "none" || o.Revert.Commit != "" || o.Revert.At != nil {
			t.Errorf("the revert 12 hours after the 14 days is %+v, want none", o.Revert)
		}
		w.mustHaveEventsOf("late", "watching", "none")
	})
}

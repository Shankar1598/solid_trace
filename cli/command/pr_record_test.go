package command_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/solidtrace/cli/dispatcherapi"
)

type sentFinding struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

type sentReview struct {
	HeadCommit string        `json:"head_commit"`
	Runs       int           `json:"runs"`
	Undecided  []sentFinding `json:"undecided"`
}

// sentPR is each key that a pr call on the socket can have.
type sentPR struct {
	Title       string      `json:"title"`
	Description string      `json:"description"`
	Review      *sentReview `json:"review"`
}

// prOnSocket runs solidtrace pr with a title and args, and gives the body that
// the socket got.
func prOnSocket(t *testing.T, args ...string) (sent sentPR, stderr string) {
	t.Helper()
	socket := serveStageSocket(t, answerAlways(http.StatusOK,
		dispatcherapi.PR{ID: 7, URL: "https://forge.example/shop/pull/7", Opened: true}))
	code, stdout, stderr := runAgentVerb(socket.path, append([]string{"pr", "--title", "Fix the cart"}, args...)...)
	if code != 0 || stdout != "Opened the PR: https://forge.example/shop/pull/7\n" {
		t.Fatalf("pr %v: exit %d\nstdout %q\nstderr %q\nwant exit 0 and the PR", args, code, stdout, stderr)
	}
	calls := socket.got()
	if len(calls) != 1 || calls[0].path != "/pr" {
		t.Fatalf("the socket got %+v, want one POST /pr", calls)
	}
	dec := json.NewDecoder(bytes.NewReader(calls[0].body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&sent); err != nil {
		t.Fatalf("the pr call has more than the facts of the gate: %v\n%s", err, calls[0].body)
	}
	if sent.Title != "Fix the cart" {
		t.Errorf("the pr call has the title %q", sent.Title)
	}
	return sent, stderr
}

func recordDirWith(t *testing.T, record string) string {
	t.Helper()
	return filepath.Dir(writeText(t, "record.json", record))
}

func gateFinding(id, title, outcome string, events ...string) string {
	return fmt.Sprintf(`{"id": %q, "block_id": null, "run": 1, "found_by": {"kind": "reviewer", "name": "bugs"}, "kind": "hard",
 "severity": "high", "category": "spec", "file": "a.go", "line": 3, "title": %s, "scenario": "the scenario", "events": [%s],
 "outcome": %q, "confidence": "high"}`, id, title, strings.Join(events, ", "), outcome)
}

func gateTriage(decision string) string {
	return fmt.Sprintf(`{"type": "triage", "decision": %q, "why": "w", "source": "block", "evidence": ["u1"]}`, decision)
}

func gateRecord(head, reviews string, findings ...string) string {
	return `{"version": 2, ` + head + `"sessions": [{"id": "s1", "title": "Parser"}], "pr": null, "pr_body": "The PR body.", "round": 1,
 "notes_by": null, "story": {"started_from": "The story.", "changes": [], "reviews": [], "after_review": [], "sessions": []},
 "reviews": [` + reviews + `], "findings": [` + strings.Join(findings, ",\n") + `], "confirmations": [], "tickets": [],
 "acceptance": [], "decisions": []}`
}

func gateRun(run int, skipped string) string {
	return fmt.Sprintf(`{"run": %d, "block_run": 1, "session": "s1", "writer": "", "skill": "code-review", "trigger": "agent",
 "stage": "step", "step": "one", "skipped": %s, "start": "u1", "base": null, "head": %q, "plugin": null, "cost": null,
 "reviewers": [], "verifier": null, "dropped": []}`, run, skipped, hashB)
}

func TestPRWithARecordSendsOnlyTheFactsOfTheGate(t *testing.T) {
	const (
		found      = `{"type": "found", "source": "block", "evidence": ["u1"]}`
		pushedBack = `{"type": "verify", "verdict": "CONFIRMED", "pushed_back": true, "source": "block", "evidence": ["u1"]}`
	)
	dir := recordDirWith(t, gateRecord(`"head": "`+hashA+`", `, gateRun(1, "null")+","+gateRun(2, `"a small change"`)+","+gateRun(3, "null"),
		gateFinding("1.F1", `"A fix that is not done"`, "open", found, gateTriage("fix")),
		gateFinding("1.F2", `"For the person"`, "open", found, gateTriage("ask")),
		gateFinding("1.F3", `"A dispute that the verifier pushed back"`, "open", found, gateTriage("dispute"), pushedBack),
		gateFinding("1.F4", `"No decision"`, "open", found),
		gateFinding("1.F5", `"An ask, then a fix"`, "open", found, gateTriage("ask"), gateTriage("fix")),
		gateFinding("1.F6", `"A fix, then an ask"`, "open", found, gateTriage("fix"), gateTriage("ask")),
		gateFinding("1.F7", `"Fixed"`, "fixed", found, gateTriage("fix")),
		gateFinding("1.F8", `"Later"`, "deferred", found, gateTriage("defer")),
		gateFinding("P1", `null`, "open", found)))

	sent, stderr := prOnSocket(t, "--description", "Fixed", "--record", dir)

	want := &sentReview{HeadCommit: hashA, Runs: 2, Undecided: []sentFinding{
		{"1.F1", "A fix that is not done"}, {"1.F3", "A dispute that the verifier pushed back"}, {"1.F4", "No decision"},
		{"1.F5", "An ask, then a fix"}, {"P1", ""}}}
	if !reflect.DeepEqual(sent.Review, want) {
		t.Errorf("the pr call has the review facts %+v, want %+v", sent.Review, want)
	}
	if sent.Description != "Fixed" || stderr != "" {
		t.Errorf("the description is %q and stderr %q, want Fixed and nothing", sent.Description, stderr)
	}
}

func TestPRWithARecordWithNoHeadSendsAnEmptyHeadCommit(t *testing.T) {
	sent, _ := prOnSocket(t, "--record", recordDirWith(t, gateRecord("", gateRun(1, "null"))))

	if sent.Review == nil || sent.Review.HeadCommit != "" || sent.Review.Runs != 1 || len(sent.Review.Undecided) != 0 {
		t.Errorf("the pr call has the review facts %+v, want an empty head_commit, 1 run and no finding", sent.Review)
	}
}

func TestPRSendsEachTitleOfAFindingAsOneLineOfAtMost200Characters(t *testing.T) {
	long := strings.Repeat("é", 300)
	sent, _ := prOnSocket(t, "--record", recordDirWith(t, gateRecord("", gateRun(1, "null"),
		gateFinding("1.F1", `"Two\n lines"`, "open"), gateFinding("1.F2", `"`+long+`"`, "open"))))

	if sent.Review == nil || len(sent.Review.Undecided) != 2 {
		t.Fatalf("the pr call has the review facts %+v, want two findings", sent.Review)
	}
	if got := sent.Review.Undecided[0].Title; got != "Two lines" {
		t.Errorf("the title of two lines is %q, want %q", got, "Two lines")
	}
	// 201: the cut can end with an ellipsis.
	if got := sent.Review.Undecided[1].Title; utf8.RuneCountInString(got) > 201 || !strings.HasPrefix(got, long[:2*199]) {
		t.Errorf("the title of 300 characters has %d characters: %q, want its first 200", utf8.RuneCountInString(got), got)
	}
}

func TestPRTakesTheRecordThatFinishMadeWithAProblemAndNoNotes(t *testing.T) {
	f := newRecordFolder(t)
	f.write("record0.json", `{"round": 1, "head": "`+hashA+`"}`)
	f.write("digest.json", `{"sessions": [{"id": "s1", "title": "Parser"}], "reviews": 1, "events": [`+
		acceptanceBlock("u-acc", 1, "Secrets", `{"id": "AC1", "text": "It saves.", "status": "not_proved", "finding": "F1"}`,
			acceptanceFinding("F1", "ask"), strings.Replace(acceptanceFinding("F2", "fix"), "AC2 fails", "It loses a save", 1))+
		`, {"seq": 1, "session": "s1", "uuid": "u-upd", "time": "2026-11-03T08:05:00Z", "kind": "findings", "findings":
		{"version": 2, "update": 1, "findings": [{"id": "F1", "events": [{"type": "triage", "decision": "defer", "why": "later"}]}]}}]}`)
	if code, stdout, stderr := f.finish("--no-notes"); code != 1 || !strings.Contains(stdout, "problem: ") {
		t.Fatalf("finish: exit %d, want 1 with a problem\n%s%s", code, stdout, stderr)
	}

	sent, stderr := prOnSocket(t, "--record", f.dir)

	want := &sentReview{HeadCommit: hashA, Runs: 1, Undecided: []sentFinding{{"1.F2", "It loses a save"}}}
	if !reflect.DeepEqual(sent.Review, want) || stderr != "" {
		t.Errorf("the pr call has the review facts %+v and stderr %q, want %+v and nothing", sent.Review, stderr, want)
	}
}

func TestPRWithARecordThatItCannotReadWarnsAndSendsNoReview(t *testing.T) {
	for name, dir := range map[string]string{
		"no record.json":             t.TempDir(),
		"a record.json with no JSON": recordDirWith(t, "not JSON"),
		"a folder that is not there": filepath.Join(t.TempDir(), "gone"),
		"a record of only record0":   filepath.Dir(writeText(t, "record0.json", gateRecord("", ""))),
	} {
		t.Run(name, func(t *testing.T) {
			sent, stderr := prOnSocket(t, "--record", dir)

			if sent.Review != nil {
				t.Errorf("the pr call has the review facts %+v, want no review", sent.Review)
			}
			if !strings.Contains(stderr, "warning: ") || !strings.Contains(stderr, "record.json") {
				t.Errorf("stderr is %q, want a warning that names record.json", stderr)
			}
		})
	}
	t.Run("no --record", func(t *testing.T) {
		if sent, stderr := prOnSocket(t); sent.Review != nil || stderr != "" {
			t.Errorf("the pr call has the review facts %+v and stderr %q, want none", sent.Review, stderr)
		}
	})
}

func TestPRWithOnlyARecordIsWrongUsageAndMakesNoCall(t *testing.T) {
	socket := serveStageSocket(t, answerAlways(http.StatusOK, dispatcherapi.PR{}))

	code, _, stderr := runAgentVerb(socket.path, "pr", "--record", recordDirWith(t, gateRecord("", "")))

	if code != 2 || !strings.Contains(stderr, "solidtrace pr: give --title TEXT") {
		t.Errorf("exit %d, stderr %q, want 2 with the usage of today", code, stderr)
	}
	if calls := socket.got(); len(calls) != 0 {
		t.Errorf("the socket got %d calls, want none", len(calls))
	}
}

func TestTheHelpOfPRNamesTheRecordFlag(t *testing.T) {
	if code, out, stderr := cli(t, "pr", "--help"); code != 0 || !strings.Contains(out, "--record DIR") {
		t.Errorf("exit %d, stderr %q, want the help with --record DIR:\n%s", code, stderr, out)
	}
}

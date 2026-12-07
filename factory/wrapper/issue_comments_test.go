package wrapper_test

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/solidtrace/cli/dispatcherapi"
	"github.com/solidtrace/factory/internal/factorytest"
	"github.com/solidtrace/factory/internal/recorder"
)

// oneIssueComment waits for the Issue's first comment, and checks that
// no second one comes.
func oneIssueComment(t *testing.T, env *factorytest.Env) recorder.IssueComment {
	t.Helper()
	waitUntil(t, "the Dispatcher commented on the Issue", func() bool { return len(env.SolidTrace.IssueComments()) > 0 })
	time.Sleep(300 * time.Millisecond)
	comments := env.SolidTrace.IssueComments()
	if len(comments) != 1 {
		t.Fatalf("want one comment on the Issue, got %+v", comments)
	}
	return comments[0]
}

func TestAnIssueRunsCauseReportIsACommentOnTheIssueByFactory(t *testing.T) {
	env, ana := newEnv(t)
	sender, path := env.FactorySender("Factory")
	env.Runner.Agent(takeTask, initLine(t),
		reportStep("--outcome", "done", "--summary", "Found the cause", "--cause-report", cause), reply, result, waitForEnd)
	id := factoryDelivery(t, env, path, sender.Secret, "d-1", issueAttributes("7"))
	run := waitFor(t, env, ana, id, dispatcherapi.StateDone)

	c := oneIssueComment(t, env)
	// The Dispatcher's own token: Console shows its comment as by Factory,
	// with the Run's link.
	if c.Token != factorytest.DispatcherToken || c.RunID != id || c.Project != "shop" || c.Issue != 7 {
		t.Errorf("the comment is by %q for Run %q on %s#%d", c.Token, c.RunID, c.Project, c.Issue)
	}
	if !strings.Contains(c.Body, cause) || !strings.Contains(c.Body, run.URL) {
		t.Errorf("the comment has no cause report or no Run link:\n%s", c.Body)
	}
}

func TestAMonitorRunsCauseReportIsOnTheRunsPageOnly(t *testing.T) {
	env, ana := newEnv(t)
	sender, path := env.FactorySender("Factory")
	env.Runner.Agent(takeTask, initLine(t),
		reportStep("--outcome", "done", "--summary", "Found the cause", "--cause-report", cause), reply, result, waitForEnd)
	id := factoryDelivery(t, env, path, sender.Secret, "d-1", monitorAttributes("12"))
	waitFor(t, env, ana, id, dispatcherapi.StateDone)
	time.Sleep(500 * time.Millisecond)
	if calls := env.SolidTrace.CallsTo(recorder.IssueCommentsPath); len(calls) != 0 {
		t.Errorf("a Monitor Run commented: %+v", calls)
	}
	if reports := reportEvents(env, id); len(reports) != 1 || reports[0]["report.cause_report"] != cause {
		t.Errorf("the Run's page has no cause report: %v", reports)
	}
}

func TestAnIssueRunWithNoCauseReportAndNoPRAddsNoComment(t *testing.T) {
	env, ana := newEnv(t)
	sender, path := env.FactorySender("Factory")
	env.Runner.Agent(takeTask, initLine(t), reportStep("--outcome", "done", "--summary", "Looked"), reply, result, waitForEnd)
	id := factoryDelivery(t, env, path, sender.Secret, "d-1", issueAttributes("7"))
	waitFor(t, env, ana, id, dispatcherapi.StateDone)
	time.Sleep(500 * time.Millisecond)
	if calls := env.SolidTrace.CallsTo(recorder.IssueCommentsPath); len(calls) != 0 {
		t.Errorf("an Issue Run with no cause report commented: %+v", calls)
	}
}

func TestTheCauseReportCommentIsSentAgainWhileSolidTraceIsDown(t *testing.T) {
	env, ana := newEnv(t)
	sender, path := env.FactorySender("Factory")
	env.SolidTrace.RefuseIssueComments(http.StatusServiceUnavailable)
	env.Runner.Agent(takeTask, initLine(t),
		reportStep("--outcome", "done", "--summary", "Found the cause", "--cause-report", cause), reply, result, waitForEnd)
	id := factoryDelivery(t, env, path, sender.Secret, "d-1", issueAttributes("7"))
	waitFor(t, env, ana, id, dispatcherapi.StateDone)
	waitUntil(t, "the Dispatcher tried two times", func() bool {
		return len(env.SolidTrace.CallsTo(recorder.IssueCommentsPath)) >= 2
	})
	env.SolidTrace.RefuseIssueComments(0)
	if c := oneIssueComment(t, env); c.RunID != id || !strings.Contains(c.Body, cause) {
		t.Errorf("the comment after SolidTrace is up: %+v", c)
	}
}

func TestTheCauseReportCommentNamesTheProjectByItsSlugAtTheTimeOfTheComment(t *testing.T) {
	env := factorytest.New(t, factorytest.Executions)
	shop := env.Project("shop")
	ana := env.Member("Ana")
	sender, path := env.FactorySender("Factory")
	env.SolidTrace.RefuseIssueComments(http.StatusServiceUnavailable)
	env.Runner.Agent(takeTask, initLine(t),
		reportStep("--outcome", "done", "--summary", "Found the cause", "--cause-report", cause), reply, result, waitForEnd)
	id := factoryDelivery(t, env, path, sender.Secret, "d-1", issueAttributes("7"))
	waitFor(t, env, ana, id, dispatcherapi.StateDone)
	waitUntil(t, "the Dispatcher tried to comment", func() bool {
		return len(env.SolidTrace.CallsTo(recorder.IssueCommentsPath)) >= 1
	})
	// A person renames the Project in SolidTrace before the comment goes:
	// Console finds the Project by its slug of now only.
	shop.Slug = "store"
	env.SolidTrace.SetProject(factorytest.Organization.Slug, shop)
	env.SolidTrace.RefuseIssueComments(0)
	if c := oneIssueComment(t, env); c.Project != "store" || c.Issue != 7 || c.RunID != id {
		t.Errorf("the comment after the rename is on %s#%d for Run %q, want store#7 for %s", c.Project, c.Issue, c.RunID, id)
	}
}

func TestACommentOnAnIssueWhoseProjectIsGoneIsGivenUpWithAWarning(t *testing.T) {
	env := factorytest.New(t, factorytest.Executions)
	shop := env.Project("shop")
	ana := env.Member("Ana")
	sender, path := env.FactorySender("Factory")
	env.SolidTrace.RefuseIssueComments(http.StatusServiceUnavailable)
	env.Runner.Agent(takeTask, initLine(t),
		reportStep("--outcome", "done", "--summary", "Found the cause", "--cause-report", cause), reply, result, waitForEnd)
	id := factoryDelivery(t, env, path, sender.Secret, "d-1", issueAttributes("7"))
	waitFor(t, env, ana, id, dispatcherapi.StateDone)
	waitUntil(t, "the Dispatcher tried to comment", func() bool {
		return len(env.SolidTrace.CallsTo(recorder.IssueCommentsPath)) >= 1
	})
	env.SolidTrace.DeleteProject(factorytest.Organization.Slug, shop.ID)
	calls := len(env.SolidTrace.CallsTo(recorder.IssueCommentsPath))
	env.SolidTrace.RefuseIssueComments(0)
	if warning := env.WaitForWarning("gave it up"); warning["factory.run_id"] != id {
		t.Errorf("the warning names the Run %v, not %s: %v", warning["factory.run_id"], id, warning)
	}
	time.Sleep(500 * time.Millisecond)
	if got := len(env.SolidTrace.CallsTo(recorder.IssueCommentsPath)); got > calls+1 {
		t.Errorf("a comment on a Project that is gone was sent %d more times", got-calls)
	}
	if comments := env.SolidTrace.IssueComments(); len(comments) != 0 {
		t.Errorf("a comment on a Project that is gone was added: %+v", comments)
	}
}

func TestACommentOnAnIssueThatIsGoneIsGivenUpWithAWarning(t *testing.T) {
	env, ana := newEnv(t)
	sender, path := env.FactorySender("Factory")
	env.SolidTrace.RefuseIssueComments(http.StatusNotFound)
	env.Runner.Agent(takeTask, initLine(t),
		reportStep("--outcome", "done", "--summary", "Found the cause", "--cause-report", cause), reply, result, waitForEnd)
	id := factoryDelivery(t, env, path, sender.Secret, "d-1", issueAttributes("7"))
	waitFor(t, env, ana, id, dispatcherapi.StateDone)
	warning := env.WaitForWarning("gave it up")
	if warning["factory.run_id"] != id {
		t.Errorf("the warning names the Run %v, not %s: %v", warning["factory.run_id"], id, warning)
	}
	time.Sleep(time.Second)
	if calls := env.SolidTrace.CallsTo(recorder.IssueCommentsPath); len(calls) != 1 {
		t.Errorf("a comment on an Issue that is gone was sent %d times", len(calls))
	}
}

// cutNote is the line of a comment that the Dispatcher cut to Console's
// limit.
const cutNote = "The full text is on the Run's page: "

// issueRunWithLongReport starts an Issue Run whose agent reports done with
// the summary and the cause report, and gives the Run's comment.
func issueRunWithLongReport(t *testing.T, summary, causeReport string) (dispatcherapi.Run, recorder.IssueComment) {
	t.Helper()
	env, ana := newEnv(t)
	sender, path := env.FactorySender("Factory")
	env.Runner.Agent(takeTask, initLine(t),
		reportStep("--outcome", "done", "--summary", summary, "--cause-report", causeReport), reply, result, waitForEnd)
	id := factoryDelivery(t, env, path, sender.Secret, "d-1", issueAttributes("7"))
	run := waitFor(t, env, ana, id, dispatcherapi.StateDone)
	return run, oneIssueComment(t, env)
}

// checkFits checks that the comment is in Console's limit, in characters,
// and that each cut is at a character boundary.
func checkFits(t *testing.T, body string) {
	t.Helper()
	if n := utf8.RuneCountInString(body); n > recorder.MaxIssueCommentBody {
		t.Errorf("the comment has %d characters, more than Console's %d", n, recorder.MaxIssueCommentBody)
	}
	if strings.ContainsRune(body, utf8.RuneError) {
		t.Errorf("the comment has a character that is cut in two")
	}
}

func TestALongIssueCommentIsCutToConsolesLimitAtTheSummaryFirst(t *testing.T) {
	// 64 KiB of a 2-byte character, then a cause report that fits alone.
	summary := strings.Repeat("é", 32<<10)
	causeReport := "CAUSE " + strings.Repeat("c", 40_000) + " END"
	run, c := issueRunWithLongReport(t, summary, causeReport)

	checkFits(t, c.Body)
	if !strings.Contains(c.Body, causeReport) {
		t.Errorf("the cause report is cut, but a cut of the summary was enough")
	}
	if !strings.Contains(c.Body, "Summary:\néé") || strings.Contains(c.Body, summary) {
		t.Errorf("the summary is not cut, or it is gone")
	}
	if !strings.HasSuffix(c.Body, cutNote+run.URL) {
		t.Errorf("the comment does not end with the link to the full text: ...%s", c.Body[len(c.Body)-200:])
	}
}

func TestAnIssueCommentIsMeasuredInCharactersNotBytes(t *testing.T) {
	// 124,000 bytes, but 62,000 characters: Console takes it.
	summary := strings.Repeat("é", 32_000)
	causeReport := strings.Repeat("ü", 30_000)
	_, c := issueRunWithLongReport(t, summary, causeReport)

	if !strings.Contains(c.Body, summary) || !strings.Contains(c.Body, causeReport) || strings.Contains(c.Body, cutNote) {
		t.Errorf("a comment in Console's limit is cut")
	}
}

func TestALongPROpenedCommentOnTheIssueCutsTheCauseReportWhenTheSummaryIsNotEnough(t *testing.T) {
	summary := strings.Repeat("S", 64<<10)
	causeReport := "CAUSE " + strings.Repeat("c", 64<<10-6)
	env, run := issueRunWithPRAndReport(t, "true", summary, causeReport)
	c := oneIssueComment(t, env)

	checkFits(t, c.Body)
	for _, want := range []string{run.PRURL, "passed: cart-test", "Cause report:\nCAUSE ccc", cutNote + run.URL} {
		if !strings.Contains(c.Body, want) {
			t.Errorf("the cut PR-opened comment has no %q", want)
		}
	}
	if strings.Contains(c.Body, "Summary:") {
		t.Errorf("the summary is in the comment, but the cause report goes before it")
	}
}

// The check list alone can be over Console's limit: each check's command
// can have 64 KiB. The comment is then cut at the end of the check list,
// and still ends with the link to the Run's page.
func TestAPROpenedCommentWhoseCheckListIsOverTheLimitIsCutToFit(t *testing.T) {
	env, run := issueRunWithPRAndChecks(t, "true", "Fixed", "The cause", "true "+strings.Repeat("x", 40_000),
		"true "+strings.Repeat("y", 40_000))
	c := oneIssueComment(t, env)

	checkFits(t, c.Body)
	for _, want := range []string{run.PRURL, "passed: cart-test", "passed: true xxx", "passed: true yyy"} {
		if !strings.Contains(c.Body, want) {
			t.Errorf("the cut PR-opened comment has no %q", want)
		}
	}
	if !strings.HasSuffix(c.Body, cutNote+run.URL) {
		t.Errorf("the comment does not end with the link to the full text: ...%s", c.Body[max(0, len(c.Body)-200):])
	}
}

// issueRunWithPR starts an Issue Run whose agent commits, opens a PR, runs
// the check command, and reports done with a cause report.
func issueRunWithPR(t *testing.T, check string) (*factorytest.Env, dispatcherapi.Run) {
	t.Helper()
	return issueRunWithPRAndReport(t, check, "Fixed the rounding", cause)
}

// issueRunWithPRAndReport is issueRunWithPR with the report's summary and
// cause report.
func issueRunWithPRAndReport(t *testing.T, check, summary, causeReport string) (*factorytest.Env, dispatcherapi.Run) {
	t.Helper()
	return issueRunWithPRAndChecks(t, check, summary, causeReport)
}

// issueRunWithPRAndChecks is issueRunWithPRAndReport with a 'solidtrace
// check COMMAND' for each of commands after the factory file's check.
func issueRunWithPRAndChecks(t *testing.T, check, summary, causeReport string, commands ...string) (*factorytest.Env,
	dispatcherapi.Run) {
	t.Helper()
	env, ana := newEnv(t)
	env.Forge.Push("example/shop", "main", map[string]string{factoryFile(""): `
[[checks]]
name = "cart-test"
command = "` + check + `"
`}, "A factory file")
	sender, path := env.FactorySender("Factory")
	out := t.TempDir()
	steps := []string{takeTask, initLine(t), commitStep,
		recorded(out, "open", `solidtrace pr --title "Fix the cart" --description "Round the sum."`),
		checkStep(out, "check")}
	for i, command := range commands {
		steps = append(steps, checkStep(out, fmt.Sprintf("check-%d", i), command))
	}
	env.Runner.Agent(append(steps, reportStep("--outcome", "done", "--summary", summary, "--cause-report", causeReport),
		reply, result, waitForEnd)...)
	id := factoryDelivery(t, env, path, sender.Secret, "d-1", issueAttributes("7"))
	run := waitFor(t, env, ana, id, dispatcherapi.StateDone)
	if run.PRURL == "" {
		t.Fatalf("the Run has no PR: %s", readRecorded(t, out, "open"))
	}
	return env, run
}

func TestAnIssueRunThatOpensAPRCommentsOnTheIssueWithThePRAndThePassFailList(t *testing.T) {
	env, run := issueRunWithPR(t, "true")
	if len(run.Flags) != 0 {
		t.Errorf("a done with a PR and a passed check has the flags %q", run.Flags)
	}
	c := oneIssueComment(t, env)
	if c.RunID != run.ID || c.Issue != 7 {
		t.Errorf("the comment is for Run %q on Issue %d", c.RunID, c.Issue)
	}
	for _, want := range []string{run.PRURL, run.URL, "passed: cart-test", cause} {
		if !strings.Contains(c.Body, want) {
			t.Errorf("the PR-opened comment has no %q:\n%s", want, c.Body)
		}
	}
	if strings.Contains(c.Body, "no artifacts") {
		t.Errorf("the comment says no artifacts, but a check passed:\n%s", c.Body)
	}
}

func TestAnIssueRunWithAPRAndNoPassedCheckKeepsNoArtifactsAndItsCommentSaysSo(t *testing.T) {
	env, run := issueRunWithPR(t, "false")
	if !slices.Equal(run.Flags, []string{dispatcherapi.FlagNoArtifacts}) {
		t.Errorf("flags %v, want only %q: a cause report does not remove it from a PR", run.Flags, dispatcherapi.FlagNoArtifacts)
	}
	c := oneIssueComment(t, env)
	for _, want := range []string{run.PRURL, "failed: cart-test", "no artifacts"} {
		if !strings.Contains(c.Body, want) {
			t.Errorf("the PR-opened comment has no %q:\n%s", want, c.Body)
		}
	}
}

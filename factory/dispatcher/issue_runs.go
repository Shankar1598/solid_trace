package dispatcher

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/solidtrace/cli/dispatcherapi"
)

const (
	attrNotification = "solidtrace.notification"
	attrIssueNumber  = "solidtrace.issue_number"
	attrMonitorID    = "solidtrace.monitor_id"
)

type runCause struct {
	issue   int
	monitor string
}

func (c runCause) any() bool { return c.issue > 0 || c.monitor != "" }

func causeOf(startedBy, attributes string) (runCause, error) {
	if startedBy != actorSender || attributes == "" {
		return runCause{}, nil
	}
	var values map[string]string
	if err := json.Unmarshal([]byte(attributes), &values); err != nil {
		return runCause{}, fmt.Errorf("read the Run's attributes: %w", err)
	}
	if values[attrNotification] == "" {
		return runCause{}, nil
	}
	if n, err := strconv.Atoi(values[attrIssueNumber]); err == nil && n > 0 {
		return runCause{issue: n}, nil
	}
	if id := strings.TrimSpace(values[attrMonitorID]); id != "" {
		return runCause{monitor: id}, nil
	}
	return runCause{}, nil
}

func (c runCause) withStandingTask(prompt string) string {
	what := "a SolidTrace Monitor that fired"
	if c.issue > 0 {
		what = "a SolidTrace Issue"
	}
	return "This Run is for " + what + ". Your standing task:\n\n" +
		"1. Find the cause, and report it with 'solidtrace report --outcome done --summary TEXT --cause-report TEXT'. " +
		"The cause report says what causes the problem, and shows the Logs, the code and the steps that prove it.\n" +
		"2. Open a PR only when a check proves the fix: a test that fails before the fix and passes after it. " +
		"Run it with 'solidtrace check' before and after the fix. With no such check, open no PR: the cause report " +
		"is the result.\n" +
		"3. The MCP server 'solidtrace' reads the Logs and the Issues of this Project only. Its token is in the file " +
		"that $" + dispatcherapi.EnvMCPTokenFile + " names, and stops at the end of this Execution.\n\n" +
		"The notification:\n\n" + prompt
}

// doneFlags are the flags of a done Run of this cause, from its last
// report: "Cause report" alone for an Issue or a Monitor Run with a cause
// report and no PR, else the usual flags. With a PR, a check that passed
// is still needed: a PR with no passed check keeps "no artifacts".
func (c runCause) doneFlags(report dispatcherapi.Report, prID int) []string {
	if c.any() && report.CauseReport != "" && prID == 0 {
		return []string{dispatcherapi.FlagCauseReport}
	}
	return doneFlags(report.Checks, prID)
}

func (s *store) runCause(runID string) (runCause, error) {
	var startedBy, attributes string
	if err := s.db.QueryRow(`SELECT started_by_kind, attributes FROM runs WHERE id = ?`, runID).
		Scan(&startedBy, &attributes); err != nil {
		return runCause{}, err
	}
	return causeOf(startedBy, attributes)
}

// The comments on an Issue. They go through the write-back outbox
// (ticket_writes) with the connection id issueConnection and the Issue's
// number as the ticket, so they have its retries and its order:
//
//   - execution_ended of a done Run with a cause report and no PR: the
//     cause report.
//   - the PR-opened comment of each PR, at the same steps as a tracker
//     ticket's: with the PR's link, the Run's link, the summary, the
//     pass/fail list of the checks ("no artifacts" when none passed) and
//     the cause report, if there is one.
//
// No other step comments on the Issue. Console shows each of them with
// "Factory" and the Run's link as the author: the Dispatcher's own token
// sends them, with the Run's id.

// issueConnection is the connection id of the write-back steps that go to
// a SolidTrace Issue. It is not a connection's id (connectionPattern).
const issueConnection = "@solidtrace-issue"

const stepCauseReport = "cause_report"

const issueCommentsPath = "/api/issue_comments"

func queueIssueComment(tx *sql.Tx, at time.Time, runID, kind string, details map[string]any) error {
	if kind != eventExecutionEnded && kind != eventStop {
		return nil
	}
	var state, summary, prURL, startedBy, attributes string
	err := tx.QueryRow(`SELECT state, summary, pr_url, started_by_kind, attributes FROM runs WHERE id = ?`, runID).
		Scan(&state, &summary, &prURL, &startedBy, &attributes)
	if err != nil {
		return fmt.Errorf("read the Run for its Issue comment: %w", err)
	}
	cause, err := causeOf(startedBy, attributes)
	if err != nil || cause.issue == 0 {
		return err
	}
	executionID, _ := details["execution.id"].(string)
	issue := strconv.Itoa(cause.issue)
	if prURL != "" {
		return queuePROpenedComment(tx, at, runID, executionID, issueConnection, issue, summary, prURL)
	}
	if kind != eventExecutionEnded || state != dispatcherapi.StateDone {
		return nil
	}
	var causeReport string
	if err := tx.QueryRow(`SELECT report_cause FROM executions WHERE id = ?`, executionID).Scan(&causeReport); err != nil {
		return fmt.Errorf("read the cause report: %w", err)
	}
	if causeReport == "" {
		return nil
	}
	_, err = tx.Exec(`INSERT INTO ticket_writes (run_id, execution_id, connection_id, ticket_id, step, status,
		comment, text, pr_url, created_at) VALUES (?, ?, ?, ?, ?, '', 1, ?, '', ?)`, runID, executionID, issueConnection,
		issue, stepCauseReport, summary, at.UnixMicro())
	return err
}

func (d *Dispatcher) commentOnIssue(ctx context.Context, w ticketWrite) error {
	number, err := strconv.Atoi(w.ticketID)
	if err != nil {
		return fmt.Errorf("%w: the Issue number %q is not a number", errGiveUp, w.ticketID)
	}
	org, projectID, causeReport, err := d.store.issueCommentParts(w.runID, w.executionID)
	if err != nil {
		return err
	}
	call, cancel := context.WithTimeout(ctx, writeBackTimeout)
	defer cancel()
	projects, err := d.listProjects(call, org)
	if err != nil {
		return fmt.Errorf("read the Run's Project at SolidTrace: %w", err)
	}
	project, ok := slugOf(projects, projectID)
	if !ok {
		return fmt.Errorf("%w: SolidTrace has no Project %s in the Organization %s now", errGiveUp, projectID, org.slug)
	}
	runURL := d.config.SolidTraceURL + "/" + w.organizationSlug + "/runs/" + w.runID
	run := "Run: " + runURL
	var build func(summary, causeReport string) string
	switch w.step {
	case stepCauseReport:
		build = func(summary, causeReport string) string {
			body := "SolidTrace Factory found the cause of this Issue, and opened no PR.\n" + run + "\n\n"
			if summary != "" {
				body += "Summary:\n" + summary + "\n\n"
			}
			return body + "Cause report:\n" + causeReport
		}
	case stepPROpened:
		checks, err := d.store.reportChecks(w.executionID)
		if err != nil {
			return err
		}
		build = func(summary, causeReport string) string {
			body := prOpenedComment("this Issue", w.prURL, run, summary, checks)
			if causeReport != "" {
				body += "\n\nCause report:\n" + causeReport
			}
			return body
		}
	default:
		return fmt.Errorf("%w: the step %s has no Issue comment", errGiveUp, w.step)
	}
	body := fitIssueComment(build, w.text, causeReport, runURL)
	request, _ := json.Marshal(map[string]any{"project": project, "issue": number, "body": body, "run_id": w.runID})
	resp, err := d.children.send(call, http.MethodPost, d.children.url+issueCommentsPath, request)
	if err != nil {
		return fmt.Errorf("post the comment on the Issue: %w", err)
	}
	defer resp.Body.Close()
	answer, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	switch {
	case resp.StatusCode == http.StatusCreated:
		return nil
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusUnprocessableEntity:
		return fmt.Errorf("%w: SolidTrace answered %d: %s", errGiveUp, resp.StatusCode, bytes.TrimSpace(answer))
	}
	return fmt.Errorf("SolidTrace answered %d: %s", resp.StatusCode, bytes.TrimSpace(answer))
}

const maxIssueComment = 65_536

func fitIssueComment(build func(summary, causeReport string) string, summary, causeReport, runURL string) string {
	body := build(summary, causeReport)
	n := utf8.RuneCountInString(body)
	if n <= maxIssueComment {
		return body
	}
	note := "\n\nThe comment is cut to fit SolidTrace's limit. The full text is on the Run's page: " + runURL
	over := n + utf8.RuneCountInString(note) - maxIssueComment
	summary, over = cutRunes(summary, over)
	causeReport, _ = cutRunes(causeReport, over)
	body = build(summary, causeReport)
	if over := utf8.RuneCountInString(body) + utf8.RuneCountInString(note) - maxIssueComment; over > 0 {
		body, _ = cutRunes(body, over)
	}
	return body + note
}

func cutRunes(s string, n int) (string, int) {
	runes := []rune(s)
	if n >= len(runes) {
		return "", n - len(runes)
	}
	return string(runes[:len(runes)-n]), 0
}

func (s *store) issueCommentParts(runID, executionID string) (org organization, projectID, causeReport string,
	err error) {
	err = s.db.QueryRow(`SELECT r.organization_id, r.organization_slug, r.project_id,
		COALESCE((SELECT report_cause FROM executions WHERE id = ?), '') FROM runs r WHERE r.id = ?`,
		executionID, runID).Scan(&org.id, &org.slug, &projectID, &causeReport)
	if errors.Is(err, sql.ErrNoRows) {
		return org, "", "", fmt.Errorf("%w: the Run is gone", errGiveUp)
	}
	return org, projectID, causeReport, err
}

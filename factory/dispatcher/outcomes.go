package dispatcher

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
	"github.com/solidtrace/factory/forge"
)

const (
	factsRetryEvery   = 5 * time.Minute
	lateFactsFor      = time.Hour
	revertSearchEvery = 6 * time.Hour
	revertSearchFor   = 14 * 24 * time.Hour
	failuresFor       = 24 * time.Hour
	rateLimitWait     = 15 * time.Minute
	closedPRsEvery    = 24 * time.Hour
	closedPRsFor      = 180 * 24 * time.Hour
)

// outcomeRow is a row of pr_outcomes, with its Run.
type outcomeRow struct {
	dispatcherapi.PROutcome
	closingRun
	mergeCommit, baseBranch string
	nextAt                  *time.Time // nil: no more work
	failingSince            *time.Time // the first failed try since the last good one
}

const outcomeColumns = `o.run_id, o.pr_id, o.outcome, o.recorded_at, o.opened_at, o.decided_at, o.people_commits,
	o.merge_commit, o.base_branch, o.facts_final, o.revert_state, o.revert_commit, o.revert_at, o.next_at,
	o.failing_since, r.organization_id, r.project_id, r.repository FROM pr_outcomes o JOIN runs r ON r.id = o.run_id`

func scanOutcome(row interface{ Scan(...any) error }) (outcomeRow, error) {
	var o outcomeRow
	var recorded int64
	var opened, decided, people, reverted, next, failing sql.NullInt64
	err := row.Scan(&o.id, &o.prID, &o.Outcome, &recorded, &opened, &decided, &people, &o.mergeCommit, &o.baseBranch,
		&o.Final, &o.Revert.State, &o.Revert.Commit, &reverted, &next, &failing, &o.organizationID, &o.projectID, &o.repository)
	o.PRID, o.RecordedAt = o.prID, time.UnixMicro(recorded).UTC()
	o.Revert.At, o.nextAt, o.failingSince = timeOf(reverted), timeOf(next), timeOf(failing)
	o.PeopleCommits = dispatcherapi.KnownCount{Known: people.Valid, N: people.Int64}
	o.setTimes(timeOf(opened), timeOf(decided))
	return o, err
}

// setTimes keeps a decision from before the open as unknown: a merge commit
// can be older than its PR. A forge can give the decision in whole seconds, so
// one in the second of the open is not before it.
func (o *outcomeRow) setTimes(opened, decided *time.Time) {
	if opened != nil && decided != nil && decided.Before(opened.Truncate(time.Second)) {
		decided = nil
	}
	o.OpenedAt, o.DecidedAt, o.OpenSeconds = opened, decided, dispatcherapi.KnownCount{}
	if opened != nil && decided != nil {
		o.OpenSeconds = dispatcherapi.KnownCount{Known: true, N: int64(decided.Sub(*opened) / time.Second)}
	}
}

func (o outcomeRow) eventDetails() map[string]any {
	details := map[string]any{
		"outcome.pr_id": o.PRID, "outcome.result": o.Outcome, "outcome.final": o.Final,
		"outcome.open_seconds": o.OpenSeconds.Value(), "outcome.people_commits": o.PeopleCommits.Value(),
		"outcome.revert_state": o.Revert.State, "outcome.revert_commit": o.Revert.Commit, "outcome.revert_at": "",
	}
	switch {
	case o.Revert.At != nil:
		details["outcome.revert_at"] = o.Revert.At.Format(time.RFC3339Nano)
	case o.Revert.State == dispatcherapi.RevertFound:
		details["outcome.revert_at"] = dispatcherapi.Unknown
	}
	return details
}

// mergedAt is the start of the 14 days of the search for a revert: the time of
// the record when that of the merge is unknown.
func (o outcomeRow) mergedAt() time.Time {
	if o.DecidedAt != nil {
		return *o.DecidedAt
	}
	return o.RecordedAt
}

// outcomeLoop is not a part of closeLoop, so that a slow forge delays no close.
func (d *Dispatcher) outcomeLoop(ctx context.Context) {
	for {
		now := d.now()
		d.checkOutcomes(ctx, now)
		if d.outcomesChecked != nil {
			d.outcomesChecked(now)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(d.closeEvery):
		}
	}
}

// checkOutcomes works on each due row, the one that waits longest first. A row
// that failed is due later than those that askForge did not ask for, so each
// row gets its turn.
func (d *Dispatcher) checkOutcomes(ctx context.Context, now time.Time) {
	rows, err := d.store.dueOutcomes(now)
	if err != nil {
		d.log.Error("could not read the outcome rows that are due", "error", err)
		return
	}
	unanswered := map[string]bool{}
	for _, o := range rows {
		if ctx.Err() != nil {
			return
		}
		var next outcomeRow
		asked, err := d.askForge(o.closingRun, unanswered, func(f forge.Forge, repository string, at time.Time, noForge error) (err error) {
			if noForge == nil {
				o.repository = repository
			}
			next, err = d.readOutcome(ctx, f, o, at, noForge)
			return err
		})
		if ctx.Err() != nil {
			return // The Dispatcher stops: the error is not one of the forge.
		}
		if !asked {
			continue
		}
		if err != nil {
			d.log.Warn("could not read the outcome of a Run's PR", "run", o.id, "pr", o.prID, "next_try", next.nextAt,
				"final", next.Final, "revert", next.Revert.State, "error", err)
		}
		if err := d.store.saveOutcome(o, next, d.now()); err != nil {
			d.log.Error("could not save the outcome of a Run's PR: the next pass tries again", "run", o.id, "error", err)
		}
	}
	d.checkClosedPRs(ctx, now, unanswered)
}

// checkClosedPRs asks, one time each closedPRsEvery, for the state of the PR of
// each Run that closed for no activity, and makes the outcome row of a PR that
// is decided. The Run itself does not change. The Runs that askForge did not
// ask for stay for the next pass.
func (d *Dispatcher) checkClosedPRs(ctx context.Context, now time.Time, unanswered map[string]bool) {
	if !now.Before(d.closedPRsNext) {
		runs, err := d.store.closedRunsWithOpenPR(now.Add(-closedPRsFor))
		if err != nil {
			d.log.Error("could not read the closed Runs with an open PR", "error", err)
			return
		}
		d.closedPRs, d.closedPRsNext = runs, now.Add(closedPRsEvery)
	}
	var left []closingRun
	for _, r := range d.closedPRs {
		if ctx.Err() != nil {
			return
		}
		outcome := ""
		asked, err := d.askForge(r, unanswered, func(f forge.Forge, repository string, _ time.Time, noForge error) (err error) {
			if noForge != nil {
				return noForge
			}
			outcome, err = prOutcomeOn(ctx, f, repository, r.prID)
			return err
		})
		if ctx.Err() != nil {
			return
		}
		if !asked {
			left = append(left, r)
			continue
		}
		if err != nil {
			d.log.Warn("could not check the PR of a closed Run: the next daily check tries again", "run", r.id,
				"pr", r.prID, "error", err)
			continue
		}
		if outcome == "" {
			continue
		}
		if err := insertOutcome(d.store.db, r.id, outcome, d.now()); err != nil {
			d.log.Error("could not make the outcome row of a closed Run's PR: the next daily check tries again",
				"run", r.id, "error", err)
			continue
		}
		d.log.Info("the PR of a closed Run has an outcome", "run", r.id, "outcome", outcome)
	}
	d.closedPRs = left
}

// askForge calls ask with the forge of a Run, or with why it has none. asked is
// false when it did not: a host that did not answer gets no other request in
// this pass, so that it does not delay the Runs of another forge, and a host
// that limits the rate of requests gets none for rateLimitWait.
func (d *Dispatcher) askForge(r closingRun, unanswered map[string]bool,
	ask func(f forge.Forge, repository string, at time.Time, noForge error) error) (asked bool, err error) {
	f, repository, err := d.runForge(r)
	host, _, _ := strings.Cut(repository, "/")
	at := d.now()
	if unanswered[host] || at.Before(d.outcomesWait[host]) {
		return false, nil
	}
	err = ask(f, repository, at, err)
	unanswered[host] = errors.Is(err, forge.ErrUnanswered)
	if errors.Is(err, forge.ErrRateLimited) {
		d.outcomesWait[host] = at.Add(rateLimitWait)
	}
	return true, err
}

// noForge is why f is nil.
func (d *Dispatcher) readOutcome(ctx context.Context, f forge.Forge, o outcomeRow, now time.Time, noForge error) (outcomeRow, error) {
	ctx, cancel := context.WithTimeout(ctx, forgeCallBudget)
	defer cancel()
	if !o.Final {
		incomplete, err := false, noForge
		if err == nil {
			incomplete, err = o.readFacts(ctx, f)
		}
		return o.afterFacts(now, incomplete, err), err
	}
	var revert *forge.Commit
	err := noForge
	if err == nil {
		revert, err = o.findRevert(ctx, f)
	}
	return o.afterSearch(now, revert, err), err
}

func (o *outcomeRow) readFacts(ctx context.Context, f forge.Forge) (incomplete bool, err error) {
	facts, err := f.PRFacts(ctx, o.repository, o.prID)
	o.setTimes(cmp.Or(facts.Opened, o.OpenedAt), cmp.Or(facts.Decided, o.DecidedAt))
	if facts.MergeCommit != "" {
		o.mergeCommit = facts.MergeCommit
	}
	if facts.Base != "" {
		o.baseBranch = facts.Base
	}
	if errors.Is(err, forge.ErrUnanswered) || errors.Is(err, forge.ErrRateLimited) {
		return facts.Incomplete, err
	}
	commits, complete, commitsErr := f.PRCommits(ctx, o.repository, o.prID)
	if commitsErr == nil {
		o.PeopleCommits = peopleCommits(commits, complete)
	}
	return facts.Incomplete, errors.Join(err, commitsErr)
}

func peopleCommits(commits []forge.Commit, complete bool) dispatcherapi.KnownCount {
	count := dispatcherapi.KnownCount{}
	if !complete {
		return count
	}
	for _, c := range commits {
		switch {
		case strings.EqualFold(c.AuthorEmail, dispatcherapi.FactoryCommitter.Email):
			count = dispatcherapi.KnownCount{Known: true}
		case count.Known && !c.Bot:
			count.N++
		}
	}
	return count
}

// tried keeps the time of the first failed try since the last good one, and
// not an older time: the Dispatcher can stop for days. lastFailure is true
// when the tries fail for failuresFor.
func (o *outcomeRow) tried(now time.Time, err error) (lastFailure bool) {
	if err == nil {
		o.failingSince = nil
		return false
	}
	if o.failingSince == nil {
		o.failingSince = &now
	}
	return !now.Before(o.failingSince.Add(failuresFor))
}

// afterFacts waits lateFactsFor for a value that the forge can still give. A
// value that is late is not a failure.
func (o outcomeRow) afterFacts(now time.Time, incomplete bool, err error) outcomeRow {
	lastFailure := o.tried(now, err)
	late := err == nil && incomplete && now.Before(o.RecordedAt.Add(lateFactsFor))
	if late || (err != nil && !lastFailure) {
		return o.due(now.Add(factsRetryEvery))
	}
	o.Final = true
	switch {
	case o.Revert.State != dispatcherapi.RevertWatching:
		return o.done(o.Revert.State)
	case o.baseBranch == "" || (o.mergeCommit == "" && !o.onGitHub()):
		return o.done(dispatcherapi.RevertUnknown)
	}
	return o.nextSearch(now)
}

func (o outcomeRow) afterSearch(now time.Time, revert *forge.Commit, err error) outcomeRow {
	lastFailure, lastSearch := o.tried(now, err), !now.Before(o.mergedAt().Add(revertSearchFor))
	switch {
	case err == nil && revert != nil:
		o.Revert.Commit = revert.Hash
		if !revert.At.IsZero() {
			o.Revert.At = &revert.At
		}
		return o.done(dispatcherapi.RevertFound)
	case err == nil && lastSearch:
		return o.done(dispatcherapi.RevertNone)
	case lastFailure && lastSearch:
		return o.done(dispatcherapi.RevertUnknown)
	}
	return o.nextSearch(now)
}

func (o outcomeRow) nextSearch(now time.Time) outcomeRow {
	next := now.Add(revertSearchEvery)
	if end := o.mergedAt().Add(revertSearchFor); now.Before(end) && next.After(end) {
		next = end
	}
	return o.due(next)
}

func (o outcomeRow) due(at time.Time) outcomeRow {
	o.nextAt = &at
	return o
}

func (o outcomeRow) done(revertState string) outcomeRow {
	o.nextAt, o.Revert.State = nil, revertState
	return o
}

func (o outcomeRow) findRevert(ctx context.Context, f forge.Forge) (*forge.Commit, error) {
	commits, err := f.CommitsAfter(ctx, o.repository, o.baseBranch, o.mergeCommit, o.mergedAt())
	if err != nil {
		return nil, err
	}
	end := o.mergedAt().Add(revertSearchFor)
	var oldest *forge.Commit
	for i, c := range commits {
		if c.At.After(end) || (oldest != nil && c.At.After(oldest.At)) {
			continue
		}
		if o.revertsMergeCommit(c.Message) || o.revertsPR(c.Message) {
			oldest = &commits[i]
		}
	}
	return oldest, nil
}

var (
	revertedCommit = regexp.MustCompile(`\bThis reverts commit ([0-9a-f]{12,64})\b`)
	revertedPR     = regexp.MustCompile(`\bReverts ([\w.-]+/[\w.-]+)#(\d+)\b`)
)

// revertsMergeCommit is true when message has the text of git revert for the
// PR's merge commit.
func (o outcomeRow) revertsMergeCommit(message string) bool {
	return slices.ContainsFunc(revertedCommit.FindAllStringSubmatch(message, -1), func(m []string) bool {
		return forge.SameHash(o.mergeCommit, m[1])
	})
}

// revertsPR is true when message has the text of GitHub's Revert button for
// the PR.
func (o outcomeRow) revertsPR(message string) bool {
	_, name, _ := strings.Cut(o.repository, "/")
	return o.onGitHub() && slices.ContainsFunc(revertedPR.FindAllStringSubmatch(message, -1), func(m []string) bool {
		return strings.EqualFold(m[1], name) && m[2] == strconv.Itoa(o.prID)
	})
}

func (o outcomeRow) onGitHub() bool {
	host, _, _ := strings.Cut(o.repository, "/")
	return strings.EqualFold(host, forge.GitHubHost)
}

type execer interface {
	Exec(query string, args ...any) (sql.Result, error)
}

func insertOutcome(db execer, runID, outcome string, at time.Time) error {
	revert := dispatcherapi.RevertNotMerged
	if outcome == dispatcherapi.PRMerged {
		revert = dispatcherapi.RevertWatching
	}
	_, err := db.Exec(`INSERT INTO pr_outcomes (run_id, pr_id, outcome, recorded_at, revert_state, next_at)
		SELECT id, pr_id, ?, ?, ?, ? FROM runs WHERE id = ? ON CONFLICT DO NOTHING`,
		outcome, at.UnixMicro(), revert, at.UnixMicro(), runID)
	return err
}

// closedRunsWithOpenPR gives the Runs that closed at or after since with a PR
// that was not decided, and that have no outcome row. The Organizations and
// last_event_at are there for the index runs_by_last_event: closed_at comes
// after the long prompt, so it is slow to read it for each Run. The close of a
// Run is an event, and a Run with no Factory settings has no forge.
func (s *store) closedRunsWithOpenPR(since time.Time) ([]closingRun, error) {
	return s.closingRuns(`organization_id IN (SELECT organization_id FROM factory_settings) AND last_event_at >= ?1
		AND closed_at >= ?1 AND pr_id != 0 AND pr_outcome = ''
		AND NOT EXISTS (SELECT 1 FROM pr_outcomes o WHERE o.run_id = runs.id)`, since.UnixMicro())
}

func (s *store) dueOutcomes(now time.Time) ([]outcomeRow, error) {
	rows, err := s.db.Query(`SELECT `+outcomeColumns+` WHERE o.next_at <= ? ORDER BY o.next_at, o.run_id`, now.UnixMicro())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var due []outcomeRow
	for rows.Next() {
		o, err := scanOutcome(rows)
		if err != nil {
			return nil, err
		}
		due = append(due, o)
	}
	return due, rows.Err()
}

// saveOutcome changes the row only while its next_at is that of from, so that
// it does not overwrite a later change. The event is in the same transaction,
// so that a crash cannot keep one without the other.
func (s *store) saveOutcome(from, to outcomeRow, at time.Time) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	people := sql.NullInt64{Int64: to.PeopleCommits.N, Valid: to.PeopleCommits.Known}
	result, err := tx.Exec(`UPDATE pr_outcomes SET opened_at = ?, decided_at = ?, people_commits = ?, merge_commit = ?,
		base_branch = ?, facts_final = ?, revert_state = ?, revert_commit = ?, revert_at = ?, next_at = ?,
		failing_since = ?
		WHERE run_id = ? AND next_at = ?`,
		micros(to.OpenedAt), micros(to.DecidedAt), people, to.mergeCommit, to.baseBranch, to.Final, to.Revert.State,
		to.Revert.Commit, micros(to.Revert.At), micros(to.nextAt), micros(to.failingSince), from.id, micros(from.nextAt))
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n == 0 {
		return err
	}
	if to.Final != from.Final || to.Revert.State != from.Revert.State {
		if err := recordEvent(tx, at, to.id, eventOutcomeRow, to.eventDetails()); err != nil {
			return err
		}
	}
	return s.commit(tx)
}

func outcomeIn(ctx context.Context, conn *sql.Conn, runID string) (*dispatcherapi.PROutcome, error) {
	o, err := scanOutcome(conn.QueryRowContext(ctx, `SELECT `+outcomeColumns+` WHERE o.run_id = ?`, runID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &o.PROutcome, nil
}

package dispatcher

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
	"github.com/solidtrace/factory/forge"
)

const (
	factsRetryEvery   = 5 * time.Minute
	factsFor          = 24 * time.Hour
	revertSearchEvery = time.Hour
	revertSearchFor   = 14 * 24 * time.Hour
	lastSearchFor     = 24 * time.Hour
)

// outcomeRow is a row of pr_outcomes. A nil value is unknown.
type outcomeRow struct {
	runID                         string
	prID                          int
	outcome                       string
	recordedAt                    time.Time
	openedAt, decidedAt           *time.Time
	peopleCommits                 dispatcherapi.KnownCount
	mergeCommit, baseBranch       string
	final                         bool
	revertState, revertCommit     string
	revertAt                      *time.Time
	nextAt                        *time.Time // nil: no more work
	organizationID, projectID, on string     // of the Run; on is its repository
}

const outcomeColumns = `o.run_id, o.pr_id, o.outcome, o.recorded_at, o.opened_at, o.decided_at, o.people_commits,
	o.merge_commit, o.base_branch, o.facts_final, o.revert_state, o.revert_commit, o.revert_at, o.next_at,
	r.organization_id, r.project_id, r.repository FROM pr_outcomes o JOIN runs r ON r.id = o.run_id`

func scanOutcome(row interface{ Scan(...any) error }) (outcomeRow, error) {
	var o outcomeRow
	var recorded int64
	var opened, decided, people, reverted, next sql.NullInt64
	err := row.Scan(&o.runID, &o.prID, &o.outcome, &recorded, &opened, &decided, &people, &o.mergeCommit, &o.baseBranch,
		&o.final, &o.revertState, &o.revertCommit, &reverted, &next, &o.organizationID, &o.projectID, &o.on)
	o.recordedAt = time.UnixMicro(recorded).UTC()
	o.openedAt, o.decidedAt, o.revertAt, o.nextAt = timeOf(opened), timeOf(decided), timeOf(reverted), timeOf(next)
	o.peopleCommits = dispatcherapi.KnownCount{Known: people.Valid, N: people.Int64}
	return o, err
}

func (o outcomeRow) closingRun() closingRun {
	return closingRun{id: o.runID, organizationID: o.organizationID, projectID: o.projectID, repository: o.on, prID: o.prID}
}

func (o outcomeRow) openSeconds() dispatcherapi.KnownCount {
	if o.openedAt == nil || o.decidedAt == nil {
		return dispatcherapi.KnownCount{}
	}
	// A forge can give the decision in whole seconds, so it can be less than
	// one second before the open. More than that is a wrong clock.
	n := int64(o.decidedAt.Sub(*o.openedAt) / time.Second)
	return dispatcherapi.KnownCount{Known: n >= 0, N: max(n, 0)}
}

func (o outcomeRow) api() *dispatcherapi.PROutcome {
	return &dispatcherapi.PROutcome{PRID: o.prID, Outcome: o.outcome, RecordedAt: o.recordedAt, Final: o.final,
		OpenedAt: o.openedAt, DecidedAt: o.decidedAt, OpenSeconds: o.openSeconds(), PeopleCommits: o.peopleCommits,
		Revert: dispatcherapi.PRRevert{State: o.revertState, Commit: o.revertCommit, At: o.revertAt}}
}

func (o outcomeRow) eventDetails() map[string]any {
	details := map[string]any{
		"outcome.pr_id": o.prID, "outcome.result": o.outcome, "outcome.final": o.final,
		"outcome.open_seconds": o.openSeconds().Value(), "outcome.people_commits": o.peopleCommits.Value(),
		"outcome.revert_state": o.revertState, "outcome.revert_commit": o.revertCommit, "outcome.revert_at": "",
	}
	switch {
	case o.revertAt != nil:
		details["outcome.revert_at"] = o.revertAt.Format(time.RFC3339Nano)
	case o.revertState == dispatcherapi.RevertFound:
		details["outcome.revert_at"] = dispatcherapi.Unknown
	}
	return details
}

// merged is the time from which the Dispatcher looks for a revert.
func (o outcomeRow) merged() time.Time {
	if o.decidedAt != nil {
		return *o.decidedAt
	}
	return o.recordedAt
}

// outcomeLoop reads the facts of each decided PR, and looks for a revert of
// each merged one. It is not a part of closeLoop, so that a slow forge delays
// no close.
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

// checkOutcomes works on each due row, the one that waits longest first. When
// a forge does not answer, its other rows wait for the next pass, so that they
// do not delay the rows of another forge. The row that failed is then due
// later than they are, so each row gets its turn.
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
		f, repository, err := d.runForge(o.closingRun())
		host, _, _ := strings.Cut(repository, "/")
		if unanswered[host] {
			continue
		}
		if err == nil {
			o.on = repository
		}
		read := d.now()
		next, err := d.readOutcome(ctx, f, o, read, err)
		if ctx.Err() != nil {
			return // The Dispatcher stops: the error is not one of the forge.
		}
		if err != nil {
			unanswered[host] = errors.Is(err, forge.ErrUnanswered)
			d.log.Warn("could not read the outcome of a Run's PR", "run", o.runID, "pr", o.prID, "next_try", next.nextAt,
				"final", next.final, "revert", next.revertState, "error", err)
		}
		if err := d.store.saveOutcome(o, next, d.now()); err != nil {
			d.log.Error("could not save the outcome of a Run's PR: the next pass tries again", "run", o.runID, "error", err)
		}
	}
}

// readOutcome gives the row after its next step. With an error, the row has
// the time of the next try, or the end of the tries. noForge is why f is nil.
func (d *Dispatcher) readOutcome(ctx context.Context, f forge.Forge, o outcomeRow, now time.Time, noForge error) (outcomeRow, error) {
	ctx, cancel := context.WithTimeout(ctx, forgeCallBudget)
	defer cancel()
	if !o.final {
		err := noForge
		if err == nil {
			err = o.readFacts(ctx, f)
		}
		return o.afterFacts(now, err), err
	}
	var revert *forge.Commit
	err := noForge
	if err == nil {
		revert, err = o.findRevert(ctx, f)
	}
	return o.afterSearch(now, revert, err), err
}

// readFacts keeps each fact that it can read.
func (o *outcomeRow) readFacts(ctx context.Context, f forge.Forge) error {
	facts, err := f.PRFacts(ctx, o.on, o.prID)
	if facts.Opened != nil {
		o.openedAt = facts.Opened
	}
	if facts.Decided != nil {
		o.decidedAt = facts.Decided
	}
	if facts.MergeCommit != "" {
		o.mergeCommit = facts.MergeCommit
	}
	if facts.Base != "" {
		o.baseBranch = facts.Base
	}
	if errors.Is(err, forge.ErrUnanswered) {
		return err
	}
	commits, complete, commitsErr := f.PRCommits(ctx, o.on, o.prID)
	if commitsErr == nil {
		o.peopleCommits = peopleCommits(commits, complete)
	}
	return errors.Join(err, commitsErr)
}

// peopleCommits counts the commits of people after the last commit of the
// agent. It is unknown when the agent's last commit is.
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

func (o outcomeRow) afterFacts(now time.Time, err error) outcomeRow {
	if err != nil && now.Before(o.recordedAt.Add(factsFor)) {
		return o.due(now.Add(factsRetryEvery))
	}
	o.final = true
	switch {
	case o.revertState != dispatcherapi.RevertWatching:
		return o.done(o.revertState)
	case o.baseBranch == "" || len(o.revertSigns()) == 0:
		return o.done(dispatcherapi.RevertUnknown)
	}
	return o.nextSearch(now)
}

func (o outcomeRow) afterSearch(now time.Time, revert *forge.Commit, err error) outcomeRow {
	end := o.merged().Add(revertSearchFor)
	switch {
	case err == nil && revert != nil:
		o.revertCommit = revert.Hash
		if !revert.At.IsZero() {
			o.revertAt = &revert.At
		}
		return o.done(dispatcherapi.RevertFound)
	case err == nil && !now.Before(end):
		return o.done(dispatcherapi.RevertNone)
	case err != nil && !now.Before(end.Add(lastSearchFor)):
		return o.done(dispatcherapi.RevertUnknown)
	}
	return o.nextSearch(now)
}

// nextSearch is in one hour, and also at the end of the 14 days.
func (o outcomeRow) nextSearch(now time.Time) outcomeRow {
	next := now.Add(revertSearchEvery)
	if end := o.merged().Add(revertSearchFor); now.Before(end) && next.After(end) {
		next = end
	}
	return o.due(next)
}

func (o outcomeRow) due(at time.Time) outcomeRow {
	o.nextAt = &at
	return o
}

func (o outcomeRow) done(revertState string) outcomeRow {
	o.nextAt, o.revertState = nil, revertState
	return o
}

// findRevert gives the oldest commit of the 14 days that says that it reverts
// the PR, nil when there is none.
func (o outcomeRow) findRevert(ctx context.Context, f forge.Forge) (*forge.Commit, error) {
	commits, err := f.CommitsAfter(ctx, o.on, o.baseBranch, o.mergeCommit, o.merged())
	if err != nil {
		return nil, err
	}
	signs, end := o.revertSigns(), o.merged().Add(revertSearchFor)
	var oldest *forge.Commit
	for i, c := range commits {
		if c.At.After(end) || (oldest != nil && c.At.After(oldest.At)) {
			continue
		}
		for _, says := range signs {
			if says(c.Message) {
				oldest = &commits[i]
			}
		}
	}
	return oldest, nil
}

var (
	revertedCommit = regexp.MustCompile(`\bThis reverts commit ([0-9a-f]{12,64})\b`)
	revertedPR     = regexp.MustCompile(`\bReverts ([\w.-]+/[\w.-]+)#(\d+)\b`)
)

// revertSigns are the texts of a commit message that say that it reverts the
// PR: the text of git revert, and on GitHub also that of the Revert button.
func (o outcomeRow) revertSigns() []func(message string) bool {
	var signs []func(string) bool
	if o.mergeCommit != "" {
		signs = append(signs, func(message string) bool {
			for _, m := range revertedCommit.FindAllStringSubmatch(message, -1) {
				if strings.HasPrefix(o.mergeCommit, m[1]) || strings.HasPrefix(m[1], o.mergeCommit) {
					return true
				}
			}
			return false
		})
	}
	host, name, _ := strings.Cut(o.on, "/")
	if strings.EqualFold(host, forge.GitHubHost) {
		signs = append(signs, func(message string) bool {
			for _, m := range revertedPR.FindAllStringSubmatch(message, -1) {
				if strings.EqualFold(m[1], name) && m[2] == strconv.Itoa(o.prID) {
					return true
				}
			}
			return false
		})
	}
	return signs
}

func insertOutcome(tx *sql.Tx, runID, outcome string, at time.Time) error {
	revert := dispatcherapi.RevertNotMerged
	if outcome == dispatcherapi.PRMerged {
		revert = dispatcherapi.RevertWatching
	}
	_, err := tx.Exec(`INSERT INTO pr_outcomes (run_id, pr_id, outcome, recorded_at, revert_state, next_at)
		SELECT id, pr_id, ?, ?, ?, ? FROM runs WHERE id = ? ON CONFLICT DO NOTHING`,
		outcome, at.UnixMicro(), revert, at.UnixMicro(), runID)
	return err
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

// saveOutcome changes the row only while its next_at is that of from: another
// worker can have changed it since. The event is in the same transaction, so
// that a crash cannot keep one without the other.
func (s *store) saveOutcome(from, to outcomeRow, at time.Time) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	people := sql.NullInt64{Int64: to.peopleCommits.N, Valid: to.peopleCommits.Known}
	result, err := tx.Exec(`UPDATE pr_outcomes SET opened_at = ?, decided_at = ?, people_commits = ?, merge_commit = ?,
		base_branch = ?, facts_final = ?, revert_state = ?, revert_commit = ?, revert_at = ?, next_at = ?
		WHERE run_id = ? AND next_at = ?`,
		microsOf(to.openedAt), microsOf(to.decidedAt), people, to.mergeCommit, to.baseBranch, to.final, to.revertState,
		to.revertCommit, microsOf(to.revertAt), microsOf(to.nextAt), from.runID, microsOf(from.nextAt))
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n == 0 {
		return err
	}
	if to.final != from.final || to.revertState != from.revertState {
		if err := recordEvent(tx, at, to.runID, eventOutcomeRow, to.eventDetails()); err != nil {
			return err
		}
	}
	return s.commit(tx)
}

func microsOf(at *time.Time) sql.NullInt64 {
	if at == nil {
		return sql.NullInt64{}
	}
	return sql.NullInt64{Int64: at.UnixMicro(), Valid: true}
}

func outcomeIn(ctx context.Context, conn *sql.Conn, runID string) (*dispatcherapi.PROutcome, error) {
	o, err := scanOutcome(conn.QueryRowContext(ctx, `SELECT `+outcomeColumns+` WHERE o.run_id = ?`, runID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return o.api(), nil
}

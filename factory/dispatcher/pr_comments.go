package dispatcher

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
	"github.com/solidtrace/factory/forge"
)

const commentsEntityPrefix = "comments:"

const publicPrefix = "public:"

const actorForge = "forge"

const closedAnswerEvery = 24 * time.Hour

const commentTries = 4

type commentRetries struct {
	mu    sync.Mutex
	tries map[[2]string]int
}

func (r *commentRetries) record(sourceID, pr string, err error) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	key := [2]string{sourceID, pr}
	if err == nil {
		delete(r.tries, key)
		return 0
	}
	if r.tries == nil {
		r.tries = map[[2]string]int{}
	}
	r.tries[key]++
	tries := r.tries[key]
	if tries >= commentTries {
		delete(r.tries, key)
	}
	return tries
}

func (r *commentRetries) of(sourceID string) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var prs []string
	for key := range r.tries {
		if key[0] == sourceID {
			prs = append(prs, key[1])
		}
	}
	slices.Sort(prs)
	return prs
}

func (k bitbucketWebhooks) commentsStep(ctx context.Context, source WebhookSource, pr string) ([]string, error) {
	changed, err := k.prComments(ctx, source, pr)
	if ctx.Err() != nil {
		return changed, err
	}
	if tries := k.d.commentRetries.record(source.ID, pr, err); tries >= commentTries {
		fullName, id, _ := splitPREntity(pr)
		k.d.warn(fmt.Sprintf("a trigger comment on a PR did not reach its Run: the step that reads the PR's "+
			"comments failed %d times; write a new trigger comment when the cause is fixed", tries),
			"organization", source.organizationSlug, "factory.connection", source.Name,
			"factory.repository", fullName, "factory.pr", strconv.Itoa(id), "error", err.Error())
	}
	return changed, err
}

func (k bitbucketWebhooks) retryComments(ctx context.Context, source WebhookSource) {
	for _, pr := range k.d.commentRetries.of(source.ID) {
		if _, err := k.commentsStep(ctx, source, pr); err != nil && ctx.Err() == nil {
			k.d.log.Warn("a reconcile step of a PR's comments failed again", "connection", source.Name,
				"entity", commentsEntityPrefix+pr, "error", err)
		}
	}
}

func (k bitbucketWebhooks) prComments(ctx context.Context, source WebhookSource, entity string) ([]string, error) {
	d := k.d
	entity, public := strings.CutPrefix(entity, publicPrefix)
	fullName, id, err := splitPREntity(entity)
	if err != nil {
		return nil, err
	}
	run, f, repository, err := d.prRun(source.organizationID, fullName, id)
	if err != nil || run.id == "" {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, forgeCallBudget)
	defer cancel()
	log := []any{"run", run.id, "repository", repository, "pr", id}
	if !public {
		private, err := f.Private(ctx, repository)
		if err != nil {
			return nil, fmt.Errorf("the Run %s: %w", run.id, err)
		}
		public = !private
	}
	if public {
		comments, err := f.PRComments(ctx, repository, id)
		if err == nil {
			err = d.store.skipPRComments(run.id, comments, d.now().UTC())
		}
		if err != nil {
			return nil, fmt.Errorf("the Run %s: %w", run.id, err)
		}
		d.log.Info("a comment on a PR of a public repository never continues a Run", log...)
		return nil, nil
	}
	pr, err := f.PR(ctx, repository, id)
	if err != nil {
		return nil, fmt.Errorf("the Run %s: %w", run.id, err)
	}
	if pr.Author.ID == "" && pr.Author.UUID == "" {
		return nil, fmt.Errorf("the Run %s: Bitbucket gives no author of the PR %d", run.id, id)
	}
	comments, err := f.PRComments(ctx, repository, id)
	if err != nil {
		return nil, fmt.Errorf("the Run %s: %w", run.id, err)
	}
	review := readReview(comments, pr.Author, d.config.triggerWord())
	if len(review.triggers) == 0 {
		return nil, nil
	}
	more := map[string]any{"message.source": "pr_comment", "factory.connection": source.Name,
		"factory.repository": repository, "factory.pr": id}
	got, err := d.store.acceptPRComments(run, review, more, d.now().UTC())
	if errors.Is(err, errCommentRead) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("the Run %s: %w", run.id, err)
	}
	log = append(log, "comment", got.trigger.ID, "by", got.trigger.Author.Name, "by_id", got.trigger.Author.ID)
	switch {
	case got.refused != nil && got.answer:
		return []string{commentsEntityPrefix + entity}, d.answerClosed(ctx, f, repository, id, run.id, got, log)
	case got.refused != nil:
		d.log.Info("a trigger comment on a PR did not continue its Run", append(log, "reason", got.refused.Error())...)
		return nil, nil
	}
	d.log.Info("a trigger comment on a PR is a message to its Run", append(log, "message", got.accepted.ID,
		"comments", got.sent, "continued", got.accepted.Continued)...)
	d.commandsAdded.wake()
	if got.accepted.Continued {
		d.wakeDispatch()
	}
	return []string{commentsEntityPrefix + entity}, nil
}

func (d *Dispatcher) prRun(organizationID, fullName string, id int) (closingRun, forge.Forge, string, error) {
	runs, err := d.store.closingRuns(`organization_id = ? AND pr_id = ?`, organizationID, id)
	if err != nil {
		return closingRun{}, nil, "", err
	}
	var errs []error
	for _, r := range slices.Backward(runs) {
		f, repository, err := d.runForge(r)
		if err != nil {
			errs = append(errs, fmt.Errorf("the Run %s: %w", r.id, err))
			continue
		}
		if strings.EqualFold(repository, forge.BitbucketHost+"/"+fullName) {
			return r, f, repository, nil
		}
	}
	return closingRun{}, nil, "", errors.Join(errs...)
}

type review struct {
	triggers []forge.Comment
	others   []forge.Comment
	thread   map[int]int
}

func readReview(comments []forge.Comment, own forge.Account, word string) review {
	byID := make(map[int]forge.Comment, len(comments))
	for _, c := range comments {
		byID[c.ID] = c
	}
	r := review{thread: map[int]int{}}
	for _, c := range comments {
		root, resolved := c, c.Resolved
		for seen := 0; root.Parent != 0 && seen < len(comments); seen++ {
			parent, ok := byID[root.Parent]
			if !ok {
				break
			}
			root, resolved = parent, resolved || parent.Resolved
		}
		r.thread[c.ID] = root.ID
		if resolved || c.Deleted || c.Pending || !c.Author.Person() || c.Author.Same(own) ||
			strings.TrimSpace(c.Text) == "" {
			continue
		}
		if triggers(c.Text, word) {
			r.triggers = append(r.triggers, c)
		} else {
			r.others = append(r.others, c)
		}
	}
	slices.SortStableFunc(r.triggers, func(a, b forge.Comment) int { return cmp.Compare(a.ID, b.ID) })
	r.sortByThread(r.others)
	return r
}

func (r review) sortByThread(list []forge.Comment) {
	slices.SortStableFunc(list, func(a, b forge.Comment) int {
		return cmp.Or(cmp.Compare(r.thread[a.ID], r.thread[b.ID]), cmp.Compare(a.ID, b.ID))
	})
}

func (r review) heading(c forge.Comment) string {
	place := "a general comment"
	switch {
	case c.File != "" && c.Line > 0:
		place = "on " + c.File + " line " + strconv.Itoa(c.Line)
	case c.File != "":
		place = "on " + c.File
	}
	return fmt.Sprintf("Comment %d by %s, %s, in thread %d", c.ID, c.Author.Name, place, r.thread[c.ID])
}

const (
	othersHeading = "The other comments on the PR that are not resolved, and that the Run did not get before:"
	moreRoom      = 200
)

func (r review) message(trigger forge.Comment, others []forge.Comment) (string, []forge.Comment) {
	var b strings.Builder
	b.WriteString(messageText(trigger.Text))
	footer := "\n\n(" + r.heading(trigger) + ".)"
	if b.Len()+len(footer) <= dispatcherapi.MaxMessage-moreRoom {
		b.WriteString(footer)
	}
	var in []forge.Comment
	for k, c := range others {
		part := "\n\n" + r.heading(c) + ":\n" + strings.TrimSpace(c.Text)
		if k == 0 {
			part = "\n\n" + othersHeading + part
		}
		if b.Len()+len(part) > dispatcherapi.MaxMessage-moreRoom {
			fmt.Fprintf(&b, "\n\n(%d more comments did not fit in this message: the next trigger comment gives them.)",
				len(others)-k)
			break
		}
		b.WriteString(part)
		in = append(in, c)
	}
	return b.String(), in
}

var errCommentRead = errors.New("the comment was read before")

type acceptedComments struct {
	trigger                forge.Comment
	accepted               dispatcherapi.MessageAccepted
	sent                   int
	refused                *notMessageable
	answer                 bool
	answeredAt, lastAnswer int64
}

func (s *store) acceptPRComments(run closingRun, r review, more map[string]any, at time.Time) (acceptedComments,
	error) {
	var got acceptedComments
	tx, err := s.db.Begin()
	if err != nil {
		return got, err
	}
	defer tx.Rollback()
	read, err := readPRComments(tx, run.id)
	if err != nil {
		return got, err
	}
	unread := func(c forge.Comment) bool { e, ok := read[c.ID]; return !ok || e != c.Edited }
	triggers := slices.DeleteFunc(slices.Clone(r.triggers), func(c forge.Comment) bool { return !unread(c) })
	if len(triggers) == 0 {
		return got, errCommentRead
	}
	got.trigger = triggers[len(triggers)-1]
	others := slices.DeleteFunc(slices.Clone(r.others), func(c forge.Comment) bool { return !unread(c) })
	others = append(others, triggers[:len(triggers)-1]...)
	r.sortByThread(others)
	text, in := r.message(got.trigger, others)

	by := actor{kind: actorForge, id: cmp.Or(got.trigger.Author.ID, got.trigger.Author.UUID), name: got.trigger.Author.Name}
	more["factory.comment"] = got.trigger.ID
	more["factory.comments"] = len(in)
	got.accepted, err = acceptMessageIn(tx, run.organizationID, run.id, by, text, at, more)
	switch {
	case errors.As(err, &got.refused):
		in = nil
		if got.refused.closed {
			if err := tx.QueryRow(`SELECT closed_answer_at FROM runs WHERE id = ?`, run.id).Scan(&got.lastAnswer); err != nil {
				return got, err
			}
			got.answer = at.Sub(time.UnixMicro(got.lastAnswer)) >= closedAnswerEvery
			if got.answer {
				got.answeredAt = at.UnixMicro()
				if _, err := tx.Exec(`UPDATE runs SET closed_answer_at = ? WHERE id = ?`, got.answeredAt, run.id); err != nil {
					return got, err
				}
			}
		}
	case err != nil:
		return got, err
	}
	got.sent = len(in)
	done := append([]forge.Comment{got.trigger}, in...)
	if got.refused != nil {
		done = triggers
	}
	if err := markPRComments(tx, run.id, done, at); err != nil {
		return got, err
	}
	return got, s.commit(tx)
}

func markPRComments(tx *sql.Tx, runID string, comments []forge.Comment, at time.Time) error {
	for _, c := range comments {
		if _, err := tx.Exec(`INSERT INTO pr_comments (run_id, comment_id, edit, read_at) VALUES (?, ?, ?, ?)
			ON CONFLICT (run_id, comment_id) DO UPDATE SET edit = excluded.edit, read_at = excluded.read_at`,
			runID, c.ID, c.Edited, at.UnixMicro()); err != nil {
			return err
		}
	}
	return nil
}

func (s *store) skipPRComments(runID string, comments []forge.Comment, at time.Time) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := markPRComments(tx, runID, comments, at); err != nil {
		return err
	}
	return s.commit(tx)
}

func readPRComments(tx *sql.Tx, runID string) (map[int]string, error) {
	rows, err := tx.Query(`SELECT comment_id, edit FROM pr_comments WHERE run_id = ?`, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	read := map[int]string{}
	for rows.Next() {
		var id int
		var edit string
		if err := rows.Scan(&id, &edit); err != nil {
			return nil, err
		}
		read[id] = edit
	}
	return read, rows.Err()
}

func (d *Dispatcher) answerClosed(ctx context.Context, f forge.Forge, repository string, id int, runID string,
	got acceptedComments, log []any) error {
	link, err := d.store.runLink(d.config, runID)
	if err != nil {
		return err
	}
	text := "Run " + runID + " is closed: its PR is merged or declined, or it had no activity for 30 days. " +
		"A comment cannot continue a Closed Run, so the factory did not act on this comment. To continue the work, " +
		"start a new Run (for example with 'solidtrace start', or from a ticket). The factory gives this answer " +
		"at most one time a day on this PR.\n\nThe Run: " + link
	_, err = f.PostPRComment(ctx, repository, id, forge.NewComment{Text: text, Parent: got.trigger.ID})
	if err != nil {
		if _, undo := d.store.db.Exec(`UPDATE runs SET closed_answer_at = ? WHERE id = ? AND closed_answer_at = ?`,
			got.lastAnswer, runID, got.answeredAt); undo != nil {
			d.log.Error("could not undo the time of an answer comment", "run", runID, "error", undo)
		}
		if _, undo := d.store.db.Exec(`DELETE FROM pr_comments WHERE run_id = ? AND comment_id = ? AND edit = ?`,
			runID, got.trigger.ID, got.trigger.Edited); undo != nil {
			d.log.Error("could not undo the read of a trigger comment", "run", runID, "error", undo)
		}
		return fmt.Errorf("the Run %s: %w", runID, err)
	}
	d.log.Info("a trigger comment on the PR of a Closed Run got the answer that the Run is closed", log...)
	return nil
}

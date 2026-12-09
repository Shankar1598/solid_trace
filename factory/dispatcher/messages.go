package dispatcher

import (
	"cmp"
	"database/sql"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
)

const (
	eventMessageAccepted  = "message_accepted"
	eventMessageWritten   = "message_written"
	eventMessageDelivered = "message_delivered"
	eventMessageSentAgain = "message_sent_again"
)

const maxSends = 2

const reasonSentAgain = "a message was not delivered: a new Execution gets it"

var (
	continuingStates = []string{dispatcherapi.StateWaitingOnPerson, dispatcherapi.StateDone,
		dispatcherapi.StateFailed, dispatcherapi.StateStopped}
	keepingStates = []string{dispatcherapi.StateQueued, dispatcherapi.StateWaitingOnAccountLimit,
		dispatcherapi.StateTakenOver}
)

const reasonContinued = "a message continues the Run: a new Execution resumes its Agent session"

var continuedStates = []string{dispatcherapi.StateDone, dispatcherapi.StateFailed, dispatcherapi.StateWaitingOnPerson}

type notMessageable struct {
	state  string
	closed bool
	// byKind is the refusal of the Run's kind ("" is none).
	byKind string
}

func (e *notMessageable) Error() string {
	if e.byKind != "" {
		return e.byKind
	}
	if e.closed {
		return "the Run is closed (its PR is merged or declined, or it had no activity for 30 days): " +
			"a message cannot continue it; start a new Run"
	}
	return "the Run is " + e.state + ": it takes no message"
}

func (d *Dispatcher) sendMessage(w http.ResponseWriter, r *http.Request, p person) {
	var send dispatcherapi.SendMessage
	if !decode(w, r, &send, "the body must be a JSON object with text") {
		return
	}
	text := strings.TrimSpace(send.Text)
	switch {
	case text == "":
		writeProblem(w, http.StatusBadRequest, "a message needs a text")
		return
	case len(text) > dispatcherapi.MaxMessage:
		writeProblem(w, http.StatusBadRequest, "a message can have at most 64 KiB")
		return
	}
	id := r.PathValue("id")
	by := actor{kind: actorPerson, id: p.id, name: p.email}
	accepted, err := d.store.acceptMessage(p.organization.id, id, by, text, d.now())
	var refused *notMessageable
	switch {
	case errors.Is(err, errNotFound):
		writeProblem(w, http.StatusNotFound, "no Run "+id+" in this Organization")
		return
	case errors.As(err, &refused):
		writeProblem(w, http.StatusConflict, refused.Error())
		return
	case err != nil:
		d.serverError(w, "accept the message", err)
		return
	}
	d.commandsAdded.wake()
	if accepted.Continued {
		d.wakeDispatch()
	}
	writeJSON(w, http.StatusOK, accepted)
}

func (s *store) acceptMessage(organizationID, runID string, by actor, text string,
	at time.Time) (dispatcherapi.MessageAccepted, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return dispatcherapi.MessageAccepted{}, err
	}
	defer tx.Rollback()
	accepted, err := acceptMessageIn(tx, organizationID, runID, by, text, at, nil)
	if err != nil {
		return accepted, err
	}
	return accepted, s.commit(tx)
}

func acceptMessageIn(tx *sql.Tx, organizationID, runID string, by actor, text string, at time.Time,
	more map[string]any) (dispatcherapi.MessageAccepted, error) {
	accepted := dispatcherapi.MessageAccepted{ID: newSessionID(), RunID: runID, AcceptedAt: at.UTC()}
	var state, prOutcome string
	var closed bool
	var kind dispatcherapi.RunKind
	err := tx.QueryRow(`SELECT state, closed_at IS NOT NULL, pr_outcome, kind FROM runs WHERE id = ? AND organization_id = ?`,
		runID, organizationID).Scan(&state, &closed, &prOutcome, &kind)
	if errors.Is(err, sql.ErrNoRows) {
		return accepted, errNotFound
	}
	if err != nil {
		return accepted, err
	}
	if why := kindRefusal(kind, actionMessage); why != "" {
		return accepted, &notMessageable{state: state, byKind: why}
	}
	// A Run whose PR has an outcome is closed when no Execution runs:
	// only its running Execution still takes a message.
	if closed || (prOutcome != "" && state != dispatcherapi.StateRunning) {
		return accepted, &notMessageable{state: state, closed: true}
	}
	var live string
	switch {
	case state == dispatcherapi.StateRunning:
		err = tx.QueryRow(`SELECT id FROM executions WHERE run_id = ? AND state = ? AND end_agreed = 0
			AND form = ''`, runID,
			dispatcherapi.ExecutionRunning).Scan(&live)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return accepted, err
		}
		if live == "" && prOutcome != "" {
			return accepted, &notMessageable{state: state, closed: true}
		}
	case slices.Contains(continuingStates, state):
		if _, err := tx.Exec(`UPDATE runs SET state = ?, reason = ?, question = '', summary = '', flags = ''
			WHERE id = ?`, dispatcherapi.StateQueued, reasonContinued, runID); err != nil {
			return accepted, err
		}
		accepted.Continued = true
	case slices.Contains(keepingStates, state):
	default:
		return accepted, &notMessageable{state: state}
	}
	sends := 0
	if live != "" {
		sends = 1
	}
	if _, err := tx.Exec(`INSERT INTO messages (id, run_id, text, actor_kind, actor_id, actor_name, accepted_at,
		execution_id, sends) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, accepted.ID, runID, text, by.kind, by.id, by.name,
		at.UnixMicro(), live, sends); err != nil {
		return accepted, err
	}
	details := by.details()
	details["message.id"] = accepted.ID
	details["message.text"] = text
	details["message.sha256"] = dispatcherapi.TextSHA256(text)
	if live != "" {
		if _, err := tx.Exec(`INSERT INTO commands (execution_id, kind, created_at, message_id) VALUES (?, ?, ?, ?)`,
			live, dispatcherapi.CommandMessage, at.UnixMicro(), accepted.ID); err != nil {
			return accepted, err
		}
		details["execution.id"] = live
	}
	if accepted.Continued {
		details["run.continued_from"] = state
	}
	for k, v := range more {
		details[k] = v
	}
	return accepted, recordEvent(tx, at, runID, eventMessageAccepted, details)
}

func (d *Dispatcher) messageEvent(w http.ResponseWriter, r *http.Request, e storedExecution) {
	var ev dispatcherapi.MessageEvent
	if !decode(w, r, &ev, "the body must be a JSON object with id, event and at") {
		return
	}
	if ev.Event != dispatcherapi.MessageWritten && ev.Event != dispatcherapi.MessageDelivered {
		writeProblem(w, http.StatusBadRequest, "the event must be written or delivered")
		return
	}
	err := d.store.markMessage(e.id, ev, d.now())
	switch {
	case errors.Is(err, errNotFound):
		writeProblem(w, http.StatusNotFound, "the Execution has no message "+ev.ID)
	case errors.Is(err, errEnded):
		writeProblem(w, http.StatusConflict, errEnded.Error())
	case err != nil:
		d.serverError(w, "record the message event", err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

func (s *store) markMessage(executionID string, ev dispatcherapi.MessageEvent, at time.Time) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var runID, state string
	if err := tx.QueryRow(`SELECT run_id, state FROM executions WHERE id = ?`, executionID).Scan(&runID,
		&state); err != nil {
		return err
	}
	if state != dispatcherapi.ExecutionRunning {
		return errEnded
	}
	m := dispatcherapi.MessageState{ID: ev.ID}
	wrapperAt := ev.At.UTC()
	m.WrittenAt = &wrapperAt
	if ev.Event == dispatcherapi.MessageDelivered {
		m.DeliveredAt = &wrapperAt
	}
	found, err := settleMessage(tx, runID, executionID, m, at)
	if err != nil {
		return err
	}
	if !found {
		return errNotFound
	}
	return s.commit(tx)
}

func messageDetails(tx *sql.Tx, id string) (map[string]any, error) {
	var text, kind, actorID, name string
	if err := tx.QueryRow(`SELECT text, actor_kind, actor_id, actor_name FROM messages WHERE id = ?`, id).
		Scan(&text, &kind, &actorID, &name); err != nil {
		return nil, err
	}
	details := actor{kind: kind, id: actorID, name: name}.details()
	details["message.id"] = id
	details["message.sha256"] = dispatcherapi.TextSHA256(text)
	return details, nil
}

func settleMessage(tx *sql.Tx, runID, executionID string, m dispatcherapi.MessageState, at time.Time) (bool, error) {
	var exists bool
	if err := tx.QueryRow(`SELECT EXISTS (SELECT 1 FROM messages WHERE id = ? AND execution_id = ?)`, m.ID,
		executionID).Scan(&exists); err != nil || !exists {
		return false, err
	}
	written := m.WrittenAt
	if written == nil {
		written = m.DeliveredAt
	}
	steps := []struct {
		column, kind string
		at           *time.Time
	}{{"written_at", eventMessageWritten, written}, {"delivered_at", eventMessageDelivered, m.DeliveredAt}}
	for _, step := range steps {
		if step.at == nil {
			continue
		}
		result, err := tx.Exec(`UPDATE messages SET `+step.column+` = ? WHERE id = ? AND `+step.column+` IS NULL`,
			step.at.UnixMicro(), m.ID)
		if err != nil {
			return false, err
		}
		if n, err := result.RowsAffected(); err != nil || n == 0 {
			if err != nil {
				return false, err
			}
			continue
		}
		details, err := messageDetails(tx, m.ID)
		if err != nil {
			return false, err
		}
		details["execution.id"] = executionID
		details["message.at"] = step.at.UTC().Format(time.RFC3339Nano)
		if err := recordEvent(tx, at, runID, step.kind, details); err != nil {
			return false, err
		}
	}
	return true, nil
}

func settleMessages(tx *sql.Tx, runID, executionID string, states []dispatcherapi.MessageState,
	at time.Time) ([]string, error) {
	for _, m := range states {
		if _, err := settleMessage(tx, runID, executionID, m, at); err != nil {
			return nil, err
		}
	}
	rows, err := tx.Query(`UPDATE messages SET execution_id = '', in_task = 0, written_at = NULL
		WHERE execution_id = ? AND delivered_at IS NULL RETURNING id, seq`, executionID)
	if err != nil {
		return nil, err
	}
	type returned struct {
		id  string
		seq int64
	}
	var list []returned
	for rows.Next() {
		var m returned
		if err := rows.Scan(&m.id, &m.seq); err != nil {
			rows.Close()
			return nil, err
		}
		list = append(list, m)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// RETURNING gives no order.
	slices.SortFunc(list, func(a, b returned) int { return cmp.Compare(a.seq, b.seq) })
	ids := make([]string, len(list))
	for i, m := range list {
		ids[i] = m.id
	}
	return ids, nil
}

func continueForMessages(tx *sql.Tx, runID, executionID, from, state string, returned []string, at time.Time) (bool, error) {
	if !slices.Contains(continuedStates, state) {
		return false, nil
	}
	var due bool
	err := tx.QueryRow(`SELECT EXISTS (SELECT 1 FROM messages m JOIN runs r ON r.id = m.run_id WHERE m.run_id = ?
		AND m.execution_id = '' AND m.delivered_at IS NULL AND m.sends < ? AND r.closed_at IS NULL
		AND r.pr_outcome = '' AND r.state = ?)`, runID, maxSends, from).Scan(&due)
	if err != nil || !due {
		return false, err
	}
	for _, id := range returned {
		var sends int
		if err := tx.QueryRow(`SELECT sends FROM messages WHERE id = ?`, id).Scan(&sends); err != nil {
			return false, err
		}
		if sends >= maxSends {
			continue
		}
		details, err := messageDetails(tx, id)
		if err != nil {
			return false, err
		}
		details["execution.id"] = executionID
		if err := recordEvent(tx, at, runID, eventMessageSentAgain, details); err != nil {
			return false, err
		}
	}
	return true, nil
}

func takeKeptMessages(tx *sql.Tx, runID, executionID string, starting bool) ([]dispatcherapi.Message, error) {
	if starting {
		if _, err := tx.Exec(`UPDATE messages SET execution_id = ?, in_task = 1, sends = sends + 1 WHERE run_id = ?
			AND execution_id = '' AND delivered_at IS NULL AND sends < ?`, executionID, runID, maxSends); err != nil {
			return nil, err
		}
	}
	rows, err := tx.Query(`SELECT id, text FROM messages WHERE execution_id = ? AND in_task = 1 ORDER BY seq`,
		executionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []dispatcherapi.Message
	for rows.Next() {
		var m dispatcherapi.Message
		if err := rows.Scan(&m.ID, &m.Text); err != nil {
			return nil, err
		}
		list = append(list, m)
	}
	return list, rows.Err()
}

func (d *Dispatcher) compareEnd(w http.ResponseWriter, r *http.Request, e storedExecution) {
	var req dispatcherapi.CompareEnd
	if !decode(w, r, &req, "the body must be a JSON object with after") {
		return
	}
	answer, err := d.store.compareEnd(e.id, req.After)
	if errors.Is(err, errEnded) {
		writeProblem(w, http.StatusConflict, errEnded.Error())
		return
	}
	if err != nil {
		d.serverError(w, "compare the end", err)
		return
	}
	writeJSON(w, http.StatusOK, answer)
}

func (s *store) compareEnd(executionID string, after int64) (dispatcherapi.CompareEndAnswer, error) {
	answer := dispatcherapi.CompareEndAnswer{Commands: []dispatcherapi.Command{}}
	tx, err := s.db.Begin()
	if err != nil {
		return answer, err
	}
	defer tx.Rollback()
	var state string
	if err := tx.QueryRow(`SELECT state FROM executions WHERE id = ?`, executionID).Scan(&state); err != nil {
		return answer, err
	}
	if state != dispatcherapi.ExecutionRunning {
		return answer, errEnded
	}
	later, err := commandsIn(tx, executionID, after, dispatcherapi.CommandMessage, dispatcherapi.CommandInterrupt)
	if err != nil {
		return answer, err
	}
	if len(later) > 0 {
		answer.Commands = later
		return answer, nil
	}
	if _, err := tx.Exec(`UPDATE executions SET end_agreed = 1 WHERE id = ?`, executionID); err != nil {
		return answer, err
	}
	answer.Agreed = true
	return answer, tx.Commit()
}

type querier interface {
	Query(query string, args ...any) (*sql.Rows, error)
}

func commandsIn(q querier, executionID string, after int64, kinds ...string) ([]dispatcherapi.Command, error) {
	rows, err := q.Query(`SELECT c.seq, c.kind, c.idle_limit, COALESCE(m.id, ''), COALESCE(m.text, '') FROM commands c
		LEFT JOIN messages m ON c.message_id != '' AND m.id = c.message_id
		WHERE c.execution_id = ? AND c.seq > ? ORDER BY c.seq`, executionID, after)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []dispatcherapi.Command
	for rows.Next() {
		var c dispatcherapi.Command
		var m dispatcherapi.Message
		if err := rows.Scan(&c.Seq, &c.Kind, &c.IdleLimit, &m.ID, &m.Text); err != nil {
			return nil, err
		}
		if len(kinds) > 0 && !slices.Contains(kinds, c.Kind) {
			continue
		}
		if c.Kind == dispatcherapi.CommandMessage || m.ID != "" {
			c.Message = &m
		}
		list = append(list, c)
	}
	return list, rows.Err()
}

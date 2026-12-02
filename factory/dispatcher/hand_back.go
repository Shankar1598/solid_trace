package dispatcher

import (
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
)

// The hand-back. The person who took a Run over, or an Admin, gives the
// Run back to the agent. The Run keeps the hand-back's message (or a
// default message) as a message to a taken-over Run, and the take-over
// Execution gets the hand-back command. Its wrapper ends the take-over as
// at a stop: the save of the work that the person did not commit, the
// push and the end call. The end queues the Run with the kept messages,
// and a headless Execution continues the same Agent session, with the
// save restored (restoreOf).

// eventHandBack is the hand-back event: its actor is the person.
const eventHandBack = "hand_back"

// reasonHandedBack is the reason of a Run that a hand-back queued, when
// its take-over ended.
const reasonHandedBack = "handed back: a new Execution continues the Agent session"

// handBackMessage is the message of a hand-back with no text.
func handBackMessage(by string) string {
	return by + " handed the Run back: continue the task, and report when it is done."
}

// notHandBackable is the error of a hand-back that the Dispatcher
// refuses.
type notHandBackable struct {
	state string
	// by is the person who took the Run over, when the person who hands
	// it back is another person and no Admin.
	by string
	// oldWrapper is true when the take-over Execution's wrapper does not
	// know the hand-back command.
	oldWrapper bool
}

func (e *notHandBackable) Error() string {
	switch {
	case e.by != "":
		return "only " + e.by + ", who took the Run over, or an Admin can hand it back"
	case e.oldWrapper:
		return "the take-over's wrapper is from before the hand-back, and does not know it: " +
			"send a message to the Run, then leave the Agent session in the terminal"
	}
	return "the Run is " + e.state + ": only a taken-over Run can be handed back"
}

// handBackRun is a person's hand-back of a taken-over Run, with a message
// or none.
func (d *Dispatcher) handBackRun(w http.ResponseWriter, r *http.Request, p person) {
	var req dispatcherapi.HandBack
	// An empty body is a hand-back with no message.
	if r.ContentLength != 0 && !decode(w, r, &req, "the body must be a JSON object with an optional text") {
		return
	}
	text := strings.TrimSpace(req.Text)
	if len(text) > dispatcherapi.MaxMessage {
		writeProblem(w, http.StatusBadRequest, "a message can have at most 64 KiB")
		return
	}
	id := r.PathValue("id")
	by := actor{kind: actorPerson, id: p.id, name: p.name}
	err := d.store.handBack(p.organization.id, id, by, p.admin(), text, d.now())
	var refused *notHandBackable
	var closed *notMessageable
	switch {
	case errors.Is(err, errNotFound):
		writeProblem(w, http.StatusNotFound, "no Run "+id+" in this Organization")
		return
	case errors.As(err, &refused) && refused.by != "":
		writeProblem(w, http.StatusForbidden, refused.Error())
		return
	case errors.As(err, &refused):
		writeProblem(w, http.StatusConflict, refused.Error())
		return
	case errors.As(err, &closed):
		writeProblem(w, http.StatusConflict, closed.Error())
		return
	case err != nil:
		d.serverError(w, "hand the Run back", err)
		return
	}
	d.commandsAdded.wake()
	run, err := d.store.runWithExecutions(p.organization.id, id)
	if err != nil {
		d.serverError(w, "read the Run", err)
		return
	}
	writeJSON(w, http.StatusOK, d.withURL(run, p))
}

// handBack hands a taken-over Run of the Organization back, in one
// transaction: the Run keeps the message text (with none, the default
// message), and the live take-over Execution gets one hand-back command,
// with the hand-back event. A second hand-back keeps its text as a
// message, and adds no command. Only the person who took the Run over,
// or an Admin, can hand it back. It gives errNotFound, a
// *notHandBackable or a *notMessageable.
func (s *store) handBack(organizationID, runID string, by actor, admin bool, text string, at time.Time) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var state string
	err = tx.QueryRow(`SELECT state FROM runs WHERE id = ? AND organization_id = ?`, runID, organizationID).
		Scan(&state)
	if errors.Is(err, sql.ErrNoRows) {
		return errNotFound
	}
	if err != nil {
		return err
	}
	if state != dispatcherapi.StateTakenOver {
		return &notHandBackable{state: state}
	}
	var execution, takerID, takerName, version string
	var handedBack bool
	err = tx.QueryRow(`SELECT id, taken_over_by_id, taken_over_by_name, wrapper_version, EXISTS (SELECT 1 FROM commands c
		WHERE c.execution_id = e.id AND c.kind = ?) FROM executions e WHERE run_id = ? AND form = ? AND state != ?
		ORDER BY dispatched_at DESC, rowid DESC LIMIT 1`, dispatcherapi.CommandHandBack, runID,
		dispatcherapi.FormInteractive, dispatcherapi.ExecutionEnded).
		Scan(&execution, &takerID, &takerName, &version, &handedBack)
	if errors.Is(err, sql.ErrNoRows) {
		return &notHandBackable{state: state}
	}
	if err != nil {
		return err
	}
	if !admin && by.id != takerID {
		return &notHandBackable{state: state, by: takerName}
	}
	if version == "" {
		return &notHandBackable{state: state, oldWrapper: true}
	}
	if text == "" {
		if handedBack {
			return nil
		}
		text = handBackMessage(by.name)
	}
	accepted, err := acceptMessageIn(tx, organizationID, runID, by, text, at, nil)
	if err != nil {
		return err
	}
	if !handedBack {
		if _, err := tx.Exec(`INSERT INTO commands (execution_id, kind, created_at) VALUES (?, ?, ?)`, execution,
			dispatcherapi.CommandHandBack, at.UnixMicro()); err != nil {
			return err
		}
		details := by.details()
		details["execution.id"] = execution
		details["message.id"] = accepted.ID
		if err := recordEvent(tx, at, runID, eventHandBack, details); err != nil {
			return err
		}
	}
	return s.commit(tx)
}

// handedBack is true when the Execution has a hand-back command.
func handedBack(tx *sql.Tx, executionID string) (bool, error) {
	var found bool
	err := tx.QueryRow(`SELECT EXISTS (SELECT 1 FROM commands WHERE execution_id = ? AND kind = ?)`, executionID,
		dispatcherapi.CommandHandBack).Scan(&found)
	return found, err
}

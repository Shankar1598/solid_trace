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
// Run back to the agent. The Run keeps the hand-back's message as a
// message to a taken-over Run. With no message, it keeps a default
// message. The take-over Execution gets the hand-back command. Its
// wrapper ends the take-over as at a stop. It saves the work that the
// person did not commit, pushes, and makes the end call. The end queues
// the Run with the kept messages (handBackQueues). A headless Execution
// then continues the same Agent session, and restores the save
// (restoreOf). A take-over that is idle for the factory file's idle limit
// ends as a hand-back with a default message (takeOverIdle).

// eventHandBack is the hand-back event: its actor is the person, or the
// Dispatcher at the idle limit.
const eventHandBack = "hand_back"

// reasonHandedBack is the reason of a Run that a hand-back queued, when
// its take-over ended.
const reasonHandedBack = "handed back: a new Execution continues the Agent session"

// handBackMessage is the message of a hand-back with no text.
func handBackMessage(by string) string {
	return by + " handed the Run back: continue the task, and report when it is done."
}

// knowsHandBack is true when a wrapper knows the hand-back command. A
// wrapper from before the hand-back gives no version in its task call.
func knowsHandBack(wrapperVersion string) bool { return wrapperVersion != "" }

// handBackRefusal is why the Dispatcher refuses a hand-back.
type handBackRefusal int

const (
	// refusedNotTakenOver: the Run is not taken over.
	refusedNotTakenOver handBackRefusal = iota
	// refusedOtherPerson: the person did not take the Run over, and is
	// not an Admin.
	refusedOtherPerson
	// refusedNotStarted: the wrapper of the take-over Execution has not
	// started it. A hand-back then could end the take-over before the
	// headless agent's work is in its checkout, and save nothing.
	refusedNotStarted
	// refusedOldWrapper: the take-over's wrapper does not know the
	// hand-back command (knowsHandBack).
	refusedOldWrapper
	// refusedReported: the idle take-over has a report. The end gives the
	// Run the outcome of the report.
	refusedReported
)

// notHandBackable is the error of a hand-back that the Dispatcher
// refuses. state is the Run's state, and by is the person who took the
// Run over.
type notHandBackable struct {
	refusal   handBackRefusal
	state, by string
}

func (e *notHandBackable) Error() string {
	switch e.refusal {
	case refusedOtherPerson:
		return "only " + e.by + ", who took the Run over, or an Admin can hand it back"
	case refusedNotStarted:
		return "the take-over has not started: hand the Run back when its terminal runs"
	case refusedOldWrapper:
		return "the take-over's wrapper is from before the hand-back, and does not know it: " +
			"send a message to the Run, then leave the Agent session in the terminal"
	case refusedReported:
		return "the take-over has a report, so it is not handed back at its idle limit"
	}
	return "the Run is " + e.state + ": only a taken-over Run can be handed back"
}

// status is the HTTP status of the refusal.
func (e *notHandBackable) status() int {
	if e.refusal == refusedOtherPerson {
		return http.StatusForbidden
	}
	return http.StatusConflict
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
	by := actor{kind: actorPerson, id: p.id, name: p.email}
	err := d.store.handBack(p.organization.id, id, by, p.admin(), text, d.now())
	var refused *notHandBackable
	var closed *notMessageable
	switch {
	case errors.Is(err, errNotFound):
		writeProblem(w, http.StatusNotFound, "no Run "+id+" in this Organization")
		return
	case errors.As(err, &refused):
		writeProblem(w, refused.status(), refused.Error())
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
// transaction (addHandBack). Only the person who took the Run over, or an
// Admin, can hand it back. It gives errNotFound, a *notHandBackable or a
// *notMessageable.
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
		return &notHandBackable{refusal: refusedNotTakenOver, state: state}
	}
	var execution, executionState, takerID, takerName, version string
	err = tx.QueryRow(`SELECT id, state, taken_over_by_id, taken_over_by_name, wrapper_version FROM executions
		WHERE run_id = ? AND form = ? AND state != ? ORDER BY dispatched_at DESC, rowid DESC LIMIT 1`, runID,
		dispatcherapi.FormInteractive, dispatcherapi.ExecutionEnded).
		Scan(&execution, &executionState, &takerID, &takerName, &version)
	if errors.Is(err, sql.ErrNoRows) {
		return &notHandBackable{refusal: refusedNotTakenOver, state: state}
	}
	if err != nil {
		return err
	}
	switch {
	case !admin && by.id != takerID:
		return &notHandBackable{refusal: refusedOtherPerson, state: state, by: takerName}
	case executionState != dispatcherapi.ExecutionRunning:
		return &notHandBackable{refusal: refusedNotStarted, state: state}
	case !knowsHandBack(version):
		return &notHandBackable{refusal: refusedOldWrapper, state: state}
	}
	if err := addHandBack(tx, organizationID, runID, execution, by, text, handBackMessage(by.name), at); err != nil {
		return err
	}
	return s.commit(tx)
}

// addHandBack hands the Run back in tx: the Run keeps text as a message,
// and the take-over Execution gets one hand-back command, with the
// hand-back event. A second hand-back keeps its text, and adds no
// command. An empty text keeps def at the first hand-back, and nothing
// after it. The Dispatcher is the actor only at the idle limit, so its
// command has IdleLimit.
func addHandBack(tx *sql.Tx, organizationID, runID, execution string, by actor, text, def string, at time.Time) error {
	handed, err := handedBack(tx, execution)
	if err != nil {
		return err
	}
	if text == "" {
		if handed {
			return nil
		}
		text = def
	}
	accepted, err := acceptMessageIn(tx, organizationID, runID, by, text, at, nil)
	if err != nil || handed {
		return err
	}
	if _, err := tx.Exec(`INSERT INTO commands (execution_id, kind, created_at, idle_limit) VALUES (?, ?, ?, ?)`,
		execution, dispatcherapi.CommandHandBack, at.UnixMicro(), by.kind == actorDispatcher); err != nil {
		return err
	}
	details := by.details()
	details["execution.id"] = execution
	details["message.id"] = accepted.ID
	return recordEvent(tx, at, runID, eventHandBack, details)
}

// leftMessage is the message of a take-over that was idle for its idle
// limit: by is the person who took the Run over.
func leftMessage(by string) string {
	return by + " left the take-over: continue the task, and report when it is done."
}

// takeOverIdle is the wrapper's idle call: the take-over was idle for the
// factory file's idle limit. The Dispatcher hands the Run back with
// leftMessage, and the wrapper then ends the take-over as at a hand-back.
// The actor is the Dispatcher, so the message is no person's
// intervention. After a person's hand-back, the call changes nothing. A
// take-over that has a report is not handed back: the call is a conflict,
// and the wrapper ends the take-over with the report's outcome.
func (d *Dispatcher) takeOverIdle(w http.ResponseWriter, r *http.Request, e storedExecution) {
	if !e.interactive() {
		writeProblem(w, http.StatusConflict, "the Execution is not a take-over")
		return
	}
	err := d.store.handBackIdle(e, d.now())
	var refused *notHandBackable
	var closed *notMessageable
	switch {
	case errors.Is(err, errEnded), errors.As(err, &refused), errors.As(err, &closed):
		writeProblem(w, http.StatusConflict, err.Error())
		return
	case err != nil:
		d.serverError(w, "hand the idle take-over back", err)
		return
	}
	d.commandsAdded.wake()
	w.WriteHeader(http.StatusNoContent)
}

// handBackIdle hands back the Run of the running take-over Execution e,
// which was idle for its idle limit. It gives errEnded, a
// *notHandBackable when the Run is not taken over or the take-over has a
// report, or a *notMessageable when the Run is closed.
func (s *store) handBackIdle(e storedExecution, at time.Time) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var state, runState, takerName string
	var reported bool
	err = tx.QueryRow(`SELECT e.state, r.state, e.taken_over_by_name, e.report_outcome != '' FROM executions e
		JOIN runs r ON r.id = e.run_id WHERE e.id = ?`, e.id).Scan(&state, &runState, &takerName, &reported)
	if err != nil {
		return err
	}
	if state != dispatcherapi.ExecutionRunning {
		return errEnded
	}
	if runState != dispatcherapi.StateTakenOver {
		return &notHandBackable{refusal: refusedNotTakenOver, state: runState}
	}
	handed, err := handedBack(tx, e.id)
	if err != nil {
		return err
	}
	if reported && !handed {
		return &notHandBackable{refusal: refusedReported, state: runState}
	}
	if err := addHandBack(tx, e.organizationID, e.runID, e.id, dispatcherActor, "", leftMessage(takerName), at); err != nil {
		return err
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

// handBackQueues decides, in the end's transaction, if the end of the
// take-over Execution id is a hand-back that queues its Run. With a
// hand-back command, the kept messages queue the Run from taken over to
// state (continueForMessages), however the take-over ended. This is also
// true when its machine went: the person's hand-back queues the Run, so
// it is not a restart after a lost machine. It gives reasonHandedBack, or
// "" when the Execution has no hand-back command or the Run does not
// continue (for example, after a stop).
func handBackQueues(tx *sql.Tx, runID, id, state string, returned []string, at time.Time) (string, error) {
	handed, err := handedBack(tx, id)
	if err != nil || !handed {
		return "", err
	}
	again, err := continueForMessages(tx, runID, id, dispatcherapi.StateTakenOver, state, returned, at)
	if err != nil || !again {
		return "", err
	}
	return reasonHandedBack, nil
}

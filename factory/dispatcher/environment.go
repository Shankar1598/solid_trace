package dispatcher

import (
	"cmp"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
)

// The rules of an environment Run (a dev environment), in one place. A
// person starts it on an environment machine kind, with no prompt. Its
// Execution is always a take-over by that person: a shell, with no agent.
// So it takes no message, hand-back, interrupt, second take-over or
// account switch, and its wrapper sends no report, PR, Stop hook or
// Agent session token call. It runs no agent, so it takes no
// subscription account. It ends as stopped (a stop, the wrapper's idle or
// total limit, a setup that failed). Only a lost machine queues it again,
// for the same VM or a new one (vm_return.go).

// runAction is an action on a Run that the Run's kind can refuse.
type runAction int

const (
	// A person's message, a trigger-word comment, or a comment on the
	// Run's PR.
	actionMessage runAction = iota
	actionHandBack
	actionInterrupt
	actionTakeOver
	actionSwitchAccount
	// The wrapper's calls of an agent's work.
	actionReport
	actionPR
	actionCompareEnd
	actionIdleHandBack
	actionSessionToken
)

// actionPaths are the routes of the actions, under dispatcherapi.Path. In
// a person's route, {id} is the Run. In a wrapper's route, it is the
// Execution. Open puts each route behind the check of the Run's kind, and
// a test sends each refusal of a kind through its route. A message also
// comes from a trigger-word comment or a PR comment: acceptMessageIn
// refuses those.
var actionPaths = map[runAction]string{
	actionMessage:       "/runs/{id}/messages",
	actionHandBack:      "/runs/{id}/hand-back",
	actionInterrupt:     "/runs/{id}/interrupt",
	actionTakeOver:      "/runs/{id}/take-over",
	actionSwitchAccount: "/runs/{id}/switch-account",
	actionReport:        "/executions/{id}/report",
	actionPR:            "/executions/{id}/pr",
	actionCompareEnd:    "/executions/{id}/compare-end",
	actionIdleHandBack:  "/executions/{id}/idle",
	actionSessionToken:  "/executions/{id}/token",
}

// route is the pattern of the action's route in the mux.
func (a runAction) route() string { return "POST " + dispatcherapi.Path + actionPaths[a] }

// environmentRefusals are the actions that an environment Run refuses,
// with the reason.
var environmentRefusals = map[runAction]string{
	actionMessage:   "the Run is a dev environment: it has no agent to take a message; type in its shell",
	actionHandBack:  "the Run is a dev environment: it has no agent to hand it back to; stop it to end it",
	actionInterrupt: "the Run is a dev environment: it has no agent to interrupt; stop it to end it",
	actionTakeOver: "the Run is a dev environment: the person who started it has it from its start; " +
		"attach to its shell, or start a new dev environment",
	actionSwitchAccount: "the Run is a dev environment: it has no account to switch",
	actionReport:        "the Run is a dev environment: it takes no report",
	actionPR:            "the Run is a dev environment: it opens no PR",
	actionCompareEnd:    "the Run is a dev environment: it has no Stop hook and takes no message",
	actionIdleHandBack:  "the Run is a dev environment: its wrapper ends it at its idle limit, with no hand-back",
	actionSessionToken:  "the Run is a dev environment: it has no Agent session to upload",
}

// kindRefusal is why a Run of kind refuses the action ("" is no refusal).
func kindRefusal(kind dispatcherapi.RunKind, a runAction) string {
	if kind != dispatcherapi.RunEnvironment {
		return ""
	}
	return environmentRefusals[a]
}

// refusedByKind lets a person's action on a Run through to next only when
// the Run's kind takes it. A Run's kind never changes, so a read before
// next's transaction is enough. A Run that is not found goes to next,
// which says so.
func (d *Dispatcher) refusedByKind(a runAction, next personHandler) personHandler {
	return func(w http.ResponseWriter, r *http.Request, p person) {
		kind, err := d.store.runKind(p.organization.id, r.PathValue("id"))
		if err != nil && !errors.Is(err, errNotFound) {
			d.serverError(w, "read the Run", err)
			return
		}
		if why := kindRefusal(kind, a); why != "" {
			writeProblem(w, http.StatusConflict, why)
			return
		}
		next(w, r, p)
	}
}

// refusedByExecutionKind lets a wrapper's call through to next only when
// the kind of the Execution's Run takes it.
func refusedByExecutionKind(a runAction, next executionHandler) executionHandler {
	return func(w http.ResponseWriter, r *http.Request, e storedExecution) {
		if why := kindRefusal(e.kind, a); why != "" {
			writeProblem(w, http.StatusConflict, why)
			return
		}
		next(w, r, e)
	}
}

// runKind is the kind of a Run of the Organization.
func (s *store) runKind(organizationID, runID string) (dispatcherapi.RunKind, error) {
	var kind dispatcherapi.RunKind
	err := s.db.QueryRow(`SELECT kind FROM runs WHERE id = ? AND organization_id = ?`, runID, organizationID).Scan(&kind)
	if errors.Is(err, sql.ErrNoRows) {
		return "", errNotFound
	}
	return kind, err
}

// dispatchKind is the machine kind of the Run's next Execution: the kind
// that the person selected for an environment Run, else the kind that the
// factory file names.
func (c checkoutOfRun) dispatchKind(file factoryFile) string {
	if c.kind == dispatcherapi.RunEnvironment {
		return c.machineKind
	}
	return file.MachineKind
}

// The ends of a dev environment's Execution. endExecution and
// endWithNoCall call them first and return, so that no rule of the end of
// a task Run (a restart, a hand-back, a message, the usage limit, the
// rules of a take-over) can reach a dev environment.

// stopEnvironment sets the dev environment's Run stopped with reason when
// its Execution sets the Run's state: a Run that is taken over, or a
// queued Run whose Execution did not start. It never waits on a person. A
// lost machine does not end it (waitForVMReturn). A stop before the end
// keeps its own reason.
func stopEnvironment(tx *sql.Tx, runID, reason string, started bool) error {
	_, err := tx.Exec(`UPDATE runs SET state = ?, reason = ?, question = '', summary = '', take_over_by_id = '',
		take_over_by_name = '' WHERE id = ? AND (state = ? OR (state = ? AND NOT ?))`, dispatcherapi.StateStopped, reason,
		runID, dispatcherapi.StateTakenOver, dispatcherapi.StateQueued, started)
	return err
}

// endEnvironmentByCall ends a dev environment's running Execution at the
// wrapper's end call, in endExecution's transaction.
func endEnvironmentByCall(tx *sql.Tx, runID, id, account string, end dispatcherapi.ExecutionEnd, at time.Time) error {
	reason := endCallReason(end)
	lost := lostReason(end.Reason)
	if err := setEndedByCall(tx, id, reason, end, lost, at); err != nil {
		return err
	}
	var back vmReturn
	var err error
	if lost != "" {
		back, err = waitForVMReturn(tx, runID, id, lost, true, at)
	} else {
		err = stopEnvironment(tx, runID, reason, true)
	}
	if err != nil {
		return err
	}
	if end.Preemption != nil || lost != "" {
		p := dispatcherapi.Preemption{Reason: end.Reason}
		if end.Preemption != nil {
			p = *end.Preemption
		}
		details := preemptionDetails(id, p)
		details["preemption.restart"] = back.queued
		details["preemption.lost_in_a_row"] = back.lostBeforeShell
		if err := recordEvent(tx, at, runID, eventPreemption, details); err != nil {
			return err
		}
	}
	details, err := endCallDetails(tx, id, reason, account, end)
	if err != nil {
		return err
	}
	return recordEvent(tx, at, runID, eventExecutionEnded, details)
}

// endEnvironmentWithNoCall sets the Run of a dev environment's Execution
// that ended with no end call, in endWithNoCall's transaction: the
// Execution is ended already.
func endEnvironmentWithNoCall(tx *sql.Tx, runID, id, reason string, exitCode *int, lost string, started bool,
	at time.Time) error {
	if lost == "" {
		if err := stopEnvironment(tx, runID, reason, started); err != nil {
			return err
		}
	} else {
		back, err := waitForVMReturn(tx, runID, id, lost, started, at)
		if err != nil {
			return err
		}
		if err := recordEvent(tx, at, runID, eventMachineLost, map[string]any{"execution.id": id,
			"machine_lost.reason": lost, "machine_lost.restart": back.queued,
			"machine_lost.in_a_row": back.lostBeforeShell}); err != nil {
			return err
		}
	}
	return recordNoCallEnd(tx, runID, id, reason, exitCode, at)
}

// checkStartKind checks the kind and the machine kind of a start, and
// gives the environment machine kind of a dev environment (zero for a
// task Run), or the problem.
func (c Config) checkStartKind(start dispatcherapi.StartRun) (MachineKind, string) {
	switch start.Kind {
	case "", dispatcherapi.RunTask:
		if start.MachineKind != "" {
			return MachineKind{}, "a task Run takes no machine_kind: its factory file names its machine kind"
		}
		if start.Fresh {
			return MachineKind{}, "a task Run takes no fresh: only a dev environment restores an earlier save"
		}
		if strings.TrimSpace(start.Prompt) == "" {
			return MachineKind{}, "a Run needs a prompt"
		}
		return MachineKind{}, ""
	case dispatcherapi.RunEnvironment:
	default:
		return MachineKind{}, fmt.Sprintf("the kind must be %s or %s, not %q", dispatcherapi.RunTask,
			dispatcherapi.RunEnvironment, start.Kind)
	}
	if start.Prompt != "" {
		return MachineKind{}, "a dev environment takes no prompt"
	}
	environments := c.machineKindNames(PurposeEnvironment)
	if len(environments) == 0 {
		return MachineKind{}, "the operator has no environment machine kind: this Dispatcher starts no dev environment"
	}
	k, ok := c.environmentKind(start.MachineKind)
	if start.MachineKind == "" || !ok {
		return MachineKind{}, fmt.Sprintf("a dev environment needs machine_kind, an environment machine kind of the "+
			"operator (%s) or the region at the end of one name, not %q", strings.Join(environments, ", "), start.MachineKind)
	}
	return k, ""
}

// environmentKind is the environment machine kind that name selects:
// the kind of that name, else the one environment kind whose name ends
// with -<name>, so that a person can give a region, such as us-east1
// for dev-us-east1. Two such kinds select none.
func (c Config) environmentKind(name string) (MachineKind, bool) {
	if k, ok := c.MachineKind(name); ok {
		return k, k.Purpose == PurposeEnvironment
	}
	var found []MachineKind
	for _, k := range c.MachineKinds {
		if k.Purpose == PurposeEnvironment && strings.HasSuffix(k.Name, "-"+name) {
			found = append(found, k)
		}
	}
	if len(found) != 1 {
		return MachineKind{}, false
	}
	return found[0], true
}

// poolFull is the error of a start on an environment machine kind that
// has its maximum of environments that are not ended.
type poolFull struct {
	kind   string
	n, max int
}

func (e *poolFull) Error() string {
	return fmt.Sprintf("%s is full (%d of %d): stop one of your environments, or select another region", e.kind, e.n,
		e.max)
}

// endedStates are the states of a Run that ended.
var endedStates = []string{dispatcherapi.StateStopped, dispatcherapi.StateDone, dispatcherapi.StateFailed}

// insertEnvironmentRun adds the queued environment Run r on its machine
// kind, which has the maximum max. The count and the insert are one
// transaction, so two starts at the same time cannot both take its last
// place. The count is of the kind's environments that are not ended, and
// of the kind's VMs that are not deleted whose Run ended: a VM whose
// delete fails, or waits for the save at the end, is still a VM of the
// pool. At the maximum, it gives a *poolFull.
func (s *store) insertEnvironmentRun(r storedRun, max int) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var n int
	ended := inList(len(endedStates))
	if err := tx.QueryRow(`SELECT
		(SELECT count(*) FROM runs WHERE kind = ? AND machine_kind = ? AND state NOT IN `+ended+`) +
		(SELECT count(*) FROM vms v JOIN runs r ON r.id = v.run_id WHERE v.machine_kind = ? AND v.deleted_at IS NULL
			AND r.state IN `+ended+`)`,
		append(append(append([]any{dispatcherapi.RunEnvironment, r.MachineKind}, anys(endedStates)...), r.MachineKind),
			anys(endedStates)...)...).Scan(&n); err != nil {
		return err
	}
	if n >= max {
		return &poolFull{kind: r.MachineKind, n: n, max: max}
	}
	if _, err := insertRun(tx, r); err != nil {
		return err
	}
	return s.commit(tx)
}

// asEnvironment makes the queued Run of the person p a dev environment
// on the machine kind k: a take-over by p from its first Execution. A
// fresh one restores no save of an earlier dev environment.
func (run *storedRun) asEnvironment(k MachineKind, p person, fresh bool) {
	run.Kind = dispatcherapi.RunEnvironment
	run.fresh = fresh
	run.MachineKind = k.Name
	run.vm = environmentVM(run.ID)
	run.Title = "Dev environment on " + k.Name
	if run.baseBranch != "" {
		run.Title += " from " + run.baseBranch
	}
	run.takeOverBy = actor{kind: actorPerson, id: p.id, name: p.email}
	run.Reason = reasonQueuedToStartInATerminal(p.email)
}

// The VM of a dev environment. Each dev environment has its own VM: the
// Dispatcher runs the operator's create command when the Run is queued,
// places the Run's Execution only on the node of the VM's name, and runs
// the operator's delete command when the Run ended. vmLoop (vms.go) runs
// the commands that vmCommands gives.

// maxVMName is the longest VM name: the limit of a Google Cloud instance
// name.
const maxVMName = 63

// environmentVM is the name of the VM of the dev environment runID, and
// of its Nomad node: env-<run id>, lowercase, with each character that
// is not a-z, 0-9 or - changed to -, at most maxVMName characters, with
// no - at the end. A Run id is 16 lowercase letters and digits.
func environmentVM(runID string) string {
	name := []byte("env-" + strings.ToLower(runID))
	for i, c := range name {
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') {
			name[i] = '-'
		}
	}
	return strings.TrimRight(string(name[:min(len(name), maxVMName)]), "-")
}

// environmentProblems names each command of the dev environments' VMs
// that is absent when the operator has an environment kind.
func (c Config) environmentProblems() []string {
	kinds := c.machineKindNames(PurposeEnvironment)
	if len(kinds) == 0 {
		return nil
	}
	var problems []string
	// With no disk delete command, each kept disk would stay, and cost,
	// for ever.
	for _, setting := range []struct{ name, value, what string }{
		{EnvEnvironmentCreate, c.EnvironmentCreate, "makes the VM {vm}"},
		{EnvEnvironmentDelete, c.EnvironmentDelete, "deletes the VM {vm}"},
		{EnvEnvironmentDiskDelete, c.EnvironmentDiskDelete, "deletes the kept disk {disk} of a VM"},
	} {
		if setting.value == "" {
			problems = append(problems, fmt.Sprintf("%s (the shell command that %s of a dev "+
				"environment on the kind {kind}) is not set, and %s has the environment kinds %s", setting.name,
				setting.what, EnvMachineKinds, strings.Join(kinds, ", ")))
		}
	}
	return problems
}

// environmentCommand is the command line of op on the VM vm of the
// machine kind machineKind, from the operator's template: {vm} and
// {kind} become the two names, and {previous_disk} becomes previous, the
// kept disk that a create gives the VM ("" is none). For diskDelete, vm is
// the disk, and {disk} becomes its name. Each name has only the
// characters of shellSafe, so it needs no quotes.
func (c Config) environmentCommand(op vmOp, vm, machineKind, previous string) (string, error) {
	template, name, word := c.EnvironmentCreate, EnvEnvironmentCreate, "{vm}"
	switch op {
	case vmDelete:
		template, name = c.EnvironmentDelete, EnvEnvironmentDelete
	case diskDelete:
		template, name, word = c.EnvironmentDiskDelete, EnvEnvironmentDiskDelete, "{disk}"
	}
	if strings.TrimSpace(template) == "" {
		// sh -c "" exits 0: the VM would count as made or deleted.
		return "", fmt.Errorf("%s is not set: the Dispatcher cannot %s %s", name, op, vm)
	}
	if !shellSafe.MatchString(vm) || !shellSafe.MatchString(machineKind) ||
		(previous != "" && !shellSafe.MatchString(previous)) {
		return "", fmt.Errorf("the VM %q, the machine kind %q or the disk %q has a character that is not a letter, "+
			"a digit, - or _", vm, machineKind, previous)
	}
	return strings.NewReplacer(word, vm, "{kind}", machineKind, "{previous_disk}", previous).Replace(template), nil
}

// shellSafe is a word that sh reads as itself.
var shellSafe = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)

// The start of a dev environment's Execution: the wrapper's step call
// at the end of each start step (dispatcherapi.StartStep) records a run
// event with the step's time, so that a person sees which step is slow.
// The step of the shell sets the Execution's ready_at: the CLI waits for
// it before it prints the attach command.

// eventStartStep is the run event of a start step.
const eventStartStep = "start_step"

// startSteps are the start steps that the step call takes.
var startSteps = []string{dispatcherapi.StepCloned, dispatcherapi.StepSetup, dispatcherapi.StepReady}

// startStep records a start step of a running Execution.
func (d *Dispatcher) startStep(w http.ResponseWriter, r *http.Request, e storedExecution) {
	var step dispatcherapi.StartStep
	if !decode(w, r, &step, "the body must be a JSON object with step and at") {
		return
	}
	if !slices.Contains(startSteps, step.Step) {
		writeProblem(w, http.StatusBadRequest, "the step must be one of "+strings.Join(startSteps, ", "))
		return
	}
	err := d.store.recordStartStep(e.id, step, d.now())
	switch {
	case errors.Is(err, errEnded):
		writeProblem(w, http.StatusConflict, errEnded.Error())
	case err != nil:
		d.serverError(w, "record the start step", err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

// recordStartStep records the start step of the running Execution at at:
// the run event, with the seconds from the Execution's start (both on
// the Dispatcher's clock), and ready_at for the step of the shell. A
// repeat of that step keeps the first ready_at.
func (s *store) recordStartStep(executionID string, step dispatcherapi.StartStep, at time.Time) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var runID, state string
	var started sql.NullInt64
	if err := tx.QueryRow(`SELECT run_id, state, started_at FROM executions WHERE id = ?`, executionID).
		Scan(&runID, &state, &started); err != nil {
		return err
	}
	if state != dispatcherapi.ExecutionRunning {
		return errEnded
	}
	if step.Step == dispatcherapi.StepReady {
		if _, err := tx.Exec(`UPDATE executions SET ready_at = ? WHERE id = ? AND ready_at IS NULL`, at.UnixMicro(),
			executionID); err != nil {
			return err
		}
	}
	details := map[string]any{"execution.id": executionID, "step.name": step.Step,
		"step.wrapper_time": step.At.UTC().Format(time.RFC3339Nano)}
	if started.Valid {
		details["step.seconds"] = at.Sub(time.UnixMicro(started.Int64)).Seconds()
	}
	if err := recordEvent(tx, at, runID, eventStartStep, details); err != nil {
		return err
	}
	return s.commit(tx)
}

// listEnvironments lists the dev environments of the person that are not
// ended, newest first, each with its Executions: the attach command is on
// the last one.
func (d *Dispatcher) listEnvironments(w http.ResponseWriter, r *http.Request, p person) {
	runs, err := d.store.environments(p)
	if err != nil {
		d.serverError(w, "list the dev environments", err)
		return
	}
	for i := range runs {
		runs[i] = d.withURL(runs[i], p)
	}
	writeJSON(w, http.StatusOK, dispatcherapi.Runs{Runs: runs})
}

// environments reads the dev environments that the person p started and
// that are not ended, newest first, with their Executions.
func (s *store) environments(p person) ([]dispatcherapi.Run, error) {
	rows, err := s.db.Query(`SELECT id FROM runs WHERE organization_id = ? AND kind = ? AND started_by_kind = ''
		AND started_by_id = ? AND state NOT IN `+inList(len(endedStates))+` ORDER BY created_at DESC, id DESC`,
		append([]any{p.organization.id, dispatcherapi.RunEnvironment, p.id}, anys(endedStates)...)...)
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	runs := []dispatcherapi.Run{}
	for _, id := range ids {
		run, err := s.runWithExecutions(p.organization.id, id)
		if errors.Is(err, errNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		runs = append(runs, run)
	}
	return runs, nil
}

// The restore of a dev environment. The first Execution of a dev
// environment restores the newest save that exists of the person's dev
// environments of the same Project and base branch, unless the person
// started it fresh. An Execution after an earlier one of the same Run
// restores the Run's own save first. An Execution can have a save when
// its end call said that it pushed one (saved), also before its shell (a
// checkpoint that came back with its VM saves at the end), and when it
// had no end call after its shell was ready (it can have pushed a
// checkpoint). An Execution whose save at the end failed (not_saved)
// made no save after its last checkpoint. An Execution that made no save
// (the person changed nothing) does not hide the save of an earlier one.
//
// Only the wrapper knows if a WIP ref has a save. So the Restore names
// each Run that can have one, newest first (Restore, then Restore.Older),
// and the wrapper restores the first whose ref has a save of one of the
// Executions that it names. When the newest one has none, the shell says
// that its save at the end failed, or was not made, and names the save
// that came back.

// endSaveWait is the longest time that a dev environment waits, from its
// start, for an earlier dev environment of the same branch whose
// Execution has not ended (savingEnvironment). It is the wrapper's time
// for the save at the end (2 minutes), with a margin for the other steps
// of the end and the end call.
const endSaveWait = 5 * time.Minute

// reasonWaitingForSave is the reason of a dev environment that waits for
// the save at the end of the dev environment run.
func reasonWaitingForSave(run string) string {
	return fmt.Sprintf("waiting for the save of %s: that dev environment ended, and its wrapper saves the work at "+
		"its end (at most %d minutes)", run, int(endSaveWait.Minutes()))
}

// savingEnvironment is the newest ended dev environment, of the same
// Organization, Project, person and base branch as the dev environment
// runID, that has an Execution that has not ended ("": none). A stop ends
// the Run at once, but its wrapper still runs the save at the end: the
// next dev environment of the branch must restore that save, not an older
// one. A fresh dev environment restores no save, so it does not wait.
// After endSaveWait from the start of runID, it waits no more, and the
// restore continues with the saves that exist.
func savingEnvironment(tx *sql.Tx, runID string, at time.Time) (string, error) {
	var run string
	err := tx.QueryRow(`SELECT r.id FROM runs me
		JOIN runs r ON r.organization_id = me.organization_id AND r.project_id = me.project_id AND r.kind = me.kind
			AND r.started_by_kind = me.started_by_kind AND r.started_by_id = me.started_by_id
			AND r.base_branch = me.base_branch AND r.id != me.id
		WHERE me.id = ? AND NOT me.fresh AND me.created_at > ? AND r.closed_at IS NULL
			AND r.state IN `+inList(len(endedStates))+`
			AND EXISTS (SELECT 1 FROM executions e WHERE e.run_id = r.id AND e.state != ?)
		ORDER BY r.created_at DESC, r.id DESC LIMIT 1`,
		append(append([]any{runID, at.Add(-endSaveWait).UnixMicro()}, anys(endedStates)...),
			dispatcherapi.ExecutionEnded)...).Scan(&run)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return run, err
}

// environmentRestore is the Restore of the new Execution execution of
// the dev environment runID (nil: no save to restore). The candidates are
// the Run itself, then the ended dev environments that are not closed (a
// closed Run's WIP ref is deleted) of the same Organization, Project,
// person and base branch, each Run one time, in the order of its newest
// such Execution's end.
func environmentRestore(tx *sql.Tx, runID, execution string) (*dispatcherapi.Restore, error) {
	rows, err := tx.Query(`SELECT r.id, e.id, e.ended_at, e.machine_lost, e.taken_over_by_name, e.not_saved
		FROM runs me
		JOIN runs r ON r.organization_id = me.organization_id AND r.project_id = me.project_id AND r.kind = me.kind
			AND r.started_by_kind = me.started_by_kind AND r.started_by_id = me.started_by_id
			AND r.base_branch = me.base_branch
		JOIN executions e ON e.run_id = r.id
		WHERE me.id = ? AND e.id != ? AND e.state = ?
			AND (e.saved OR e.not_saved = ? OR (e.not_saved = ? AND e.ready_at IS NOT NULL))
			AND (r.id = me.id OR (NOT me.fresh AND r.closed_at IS NULL AND r.state IN `+inList(len(endedStates))+`))
		ORDER BY r.id = me.id DESC, e.ended_at DESC, e.rowid DESC`,
		append([]any{runID, execution, dispatcherapi.ExecutionEnded, notSavedFailed, notSavedNoEndCall},
			anys(endedStates)...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var candidates []dispatcherapi.Restore
	index := map[string]int{}
	for rows.Next() {
		var run, id, lost, by, notSaved string
		var ended int64
		if err := rows.Scan(&run, &id, &ended, &lost, &by, &notSaved); err != nil {
			return nil, err
		}
		i, ok := index[run]
		if !ok {
			c := dispatcherapi.Restore{Reason: cmp.Or(lost, dispatcherapi.EnvironmentEnded),
				LostAt: time.UnixMicro(ended).UTC(), By: by, SaveFailed: notSaved != ""}
			if run != runID {
				c.Run = run
			}
			i = len(candidates)
			index[run] = i
			candidates = append(candidates, c)
		}
		candidates[i].Executions = append(candidates[i].Executions, id)
	}
	if err := rows.Err(); err != nil || len(candidates) == 0 {
		return nil, err
	}
	if err := addSaves(tx, candidates); err != nil {
		return nil, err
	}
	restore := candidates[0]
	if len(candidates) > 1 {
		restore.Older = candidates[1:]
	}
	return &restore, nil
}

// addSaves gives each candidate the commits of the saves that the wrapper
// recorded for its Executions (dispatcherapi.Restore.Saves).
func addSaves(tx *sql.Tx, candidates []dispatcherapi.Restore) error {
	of := map[string]int{}
	var ids []string
	for i, c := range candidates {
		for _, id := range c.Executions {
			of[id] = i
			ids = append(ids, id)
		}
	}
	rows, err := tx.Query(`SELECT execution_id, commit_id FROM execution_saves WHERE execution_id IN `+
		inList(len(ids))+` ORDER BY rowid`, anys(ids)...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, commit string
		if err := rows.Scan(&id, &commit); err != nil {
			return err
		}
		candidates[of[id]].Saves = append(candidates[of[id]].Saves, commit)
	}
	return rows.Err()
}

// commitID is a git commit id: SHA-1 or SHA-256.
var commitID = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)

// recordSave is the wrapper's saves call. The wrapper of a dev
// environment records the commit of each work-in-progress save before it
// pushes it, and the restore of a dev environment accepts only a recorded
// commit. Only the Execution's workload identity can record. So the agent
// of a task Run, which has the forge token, cannot make a commit that it
// pushed to a dev environment's WIP ref into a save that a dev VM
// restores. A task Run's wrapper records nothing.
func (d *Dispatcher) recordSave(w http.ResponseWriter, r *http.Request, e storedExecution) {
	if e.kind != dispatcherapi.RunEnvironment {
		writeProblem(w, http.StatusConflict, "only the wrapper of a dev environment records its saves")
		return
	}
	var save dispatcherapi.SaveRecord
	if !decode(w, r, &save, "the body must be a JSON object with commit") {
		return
	}
	if !commitID.MatchString(save.Commit) {
		writeProblem(w, http.StatusBadRequest, "commit must be a commit id: 40 or 64 lowercase hex characters")
		return
	}
	if err := d.store.recordSave(e.id, save.Commit); err != nil {
		d.serverError(w, "record the save", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// recordSave records the commit of a save of the Execution. A second
// record of the same commit changes nothing.
func (s *store) recordSave(execution, commit string) error {
	_, err := s.db.Exec(`INSERT OR IGNORE INTO execution_saves (execution_id, commit_id) VALUES (?, ?)`, execution,
		commit)
	return err
}

package dispatcher

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"regexp"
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
// total limit, a lost machine), and it is never queued again.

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

// environmentEnd is the state and the reason of an environment Run whose
// Execution ended with reason: stopped, however it ended. It never waits
// on a person and is never queued again. A lost machine ends it too: its
// stack is lost with the machine.
func environmentEnd(reason string) (state, why string) {
	return dispatcherapi.StateStopped, reason
}

// The ends of a dev environment's Execution. endExecution and
// endWithNoCall call them first and return, so that no rule of the end of
// a task Run (a restart, a hand-back, a message, the usage limit, the
// rules of a take-over) can reach a dev environment.

// stopEnvironment sets the dev environment's Run stopped with reason
// (environmentEnd) when its Execution sets the Run's state: a Run that is
// taken over, or a queued Run whose Execution did not start. A stop before
// the end keeps its own reason.
func stopEnvironment(tx *sql.Tx, runID, reason string, started bool) error {
	state, why := environmentEnd(reason)
	_, err := tx.Exec(`UPDATE runs SET state = ?, reason = ?, question = '', summary = '', take_over_by_id = '',
		take_over_by_name = '' WHERE id = ? AND (state = ? OR (state = ? AND NOT ?))`, state, why, runID,
		dispatcherapi.StateTakenOver, dispatcherapi.StateQueued, started)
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
	if err := stopEnvironment(tx, runID, reason, true); err != nil {
		return err
	}
	if end.Preemption != nil || lost != "" {
		p := dispatcherapi.Preemption{Reason: end.Reason}
		if end.Preemption != nil {
			p = *end.Preemption
		}
		details := preemptionDetails(id, p)
		details["preemption.restart"] = false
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
	if err := stopEnvironment(tx, runID, reason, started); err != nil {
		return err
	}
	if lost != "" {
		if err := recordEvent(tx, at, runID, eventMachineLost, map[string]any{"execution.id": id,
			"machine_lost.reason": lost, "machine_lost.restart": false}); err != nil {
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
	k, ok := c.MachineKind(start.MachineKind)
	if start.MachineKind == "" || !ok || k.Purpose != PurposeEnvironment {
		return MachineKind{}, fmt.Sprintf("a dev environment needs machine_kind, an environment machine kind of the "+
			"operator (%s), not %q", strings.Join(environments, ", "), start.MachineKind)
	}
	return k, ""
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
// kind, which has the maximum max. The count of the kind's environments
// that are not ended and the insert are one transaction, so two starts
// at the same time cannot both take its last place. At the maximum, it
// gives a *poolFull.
func (s *store) insertEnvironmentRun(r storedRun, max int) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var n int
	if err := tx.QueryRow(`SELECT count(*) FROM runs WHERE kind = ? AND machine_kind = ? AND state NOT IN `+
		inList(len(endedStates)), append([]any{dispatcherapi.RunEnvironment, r.MachineKind}, anys(endedStates)...)...).
		Scan(&n); err != nil {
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
// on the machine kind k: a take-over by p from its first Execution.
func (run *storedRun) asEnvironment(k MachineKind, p person) {
	run.Kind = dispatcherapi.RunEnvironment
	run.MachineKind = k.Name
	run.vm = environmentVM(run.ID)
	run.Title = "Dev environment on " + k.Name
	if run.baseBranch != "" {
		run.Title += " from " + run.baseBranch
	}
	run.takeOverBy = actor{kind: actorPerson, id: p.id, name: p.name}
	run.Reason = reasonQueuedToStartInATerminal(p.name)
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

// runVM is the VM of a dev environment, as the store keeps it on the Run.
type runVM struct {
	run, vm, kind string
	// ended is true when the Run ended and no Execution of it is live:
	// the wrapper's end (the WIP save) is done.
	ended bool
	// created is true after the create command exited 0.
	created bool
	// createError and deleteError are the last failure of each command
	// ("" is none).
	createError, deleteError string
}

// vmOp is a command of the operator on a VM.
type vmOp string

const (
	vmCreate vmOp = "create"
	vmDelete vmOp = "delete"
)

// vmCommand is a command to run on the VM of a dev environment.
type vmCommand struct {
	op            vmOp
	run, vm, kind string
	// failed is true when the same command failed before.
	failed bool
}

// vmCommands are the commands that bring the VMs that are not deleted to
// what their Runs need: a create for a Run that has not ended and has no
// VM, and a delete for a Run that ended. A Run that ends before its
// create gets no create: the delete comes first, and a delete of a VM
// that does not exist is done. A command that failed is in the list
// again only with retry, so that the Dispatcher tries it again at the
// next retry pass, not at each wake.
func vmCommands(vms []runVM, retry bool) []vmCommand {
	var commands []vmCommand
	for _, v := range vms {
		c := vmCommand{run: v.run, vm: v.vm, kind: v.kind}
		switch {
		case v.ended:
			c.op, c.failed = vmDelete, v.deleteError != ""
		case !v.created:
			c.op, c.failed = vmCreate, v.createError != ""
		default:
			continue
		}
		if !c.failed || retry {
			commands = append(commands, c)
		}
	}
	return commands
}

// shell is the command line of c from the operator's template: {vm} and
// {kind} become the VM's name and the machine kind's name. Both have
// only the characters of shellSafe, so they need no quotes.
func (c vmCommand) shell(config Config) (string, error) {
	template := config.EnvironmentCreate
	if c.op == vmDelete {
		template = config.EnvironmentDelete
	}
	if !shellSafe.MatchString(c.vm) || !shellSafe.MatchString(c.kind) {
		return "", fmt.Errorf("the VM %q or the machine kind %q has a character that is not a letter, a digit, "+
			"- or _", c.vm, c.kind)
	}
	return strings.NewReplacer("{vm}", c.vm, "{kind}", c.kind).Replace(template), nil
}

// shellSafe is a word that sh reads as itself.
var shellSafe = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)

// environmentProblems names each command of the dev environments' VMs
// that is absent when the operator has an environment kind.
func (c Config) environmentProblems() []string {
	kinds := c.machineKindNames(PurposeEnvironment)
	if len(kinds) == 0 {
		return nil
	}
	var problems []string
	for _, setting := range []struct{ name, value, what string }{
		{EnvEnvironmentCreate, c.EnvironmentCreate, "makes"},
		{EnvEnvironmentDelete, c.EnvironmentDelete, "deletes"},
	} {
		if setting.value == "" {
			problems = append(problems, fmt.Sprintf("%s (the shell command that %s the VM {vm} of a dev "+
				"environment on the kind {kind}) is not set, and %s has the environment kinds %s", setting.name,
				setting.what, EnvMachineKinds, strings.Join(kinds, ", ")))
		}
	}
	return problems
}

package dispatcher

import (
	"cmp"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
)

type runAction int

const (
	actionMessage runAction = iota
	actionHandBack
	actionInterrupt
	actionTakeOver
	actionSwitchAccount
	actionReport
	actionPR
	actionCompareEnd
	actionIdleHandBack
	actionSessionToken
	actionStage
	actionTicket
	actionStages
	actionChecks
)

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
	actionStage:         "/executions/{id}/stage",
	actionTicket:        "/executions/{id}/ticket",
	actionStages:        "/executions/{id}/stages",
	actionChecks:        "/executions/{id}/checks",
}

func (a runAction) route() string { return "POST " + dispatcherapi.Path + actionPaths[a] }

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
	actionStage:         "the Run is a dev environment: it has no Run stage",
	actionTicket:        "the Run is a dev environment: it has no Build tickets",
	actionStages:        "the Run is a dev environment: it has no Run stage and no Build tickets",
	actionChecks:        "the Run is a dev environment: it keeps no checks",
}

func kindRefusal(kind dispatcherapi.RunKind, a runAction) string {
	if kind != dispatcherapi.RunEnvironment {
		return ""
	}
	return environmentRefusals[a]
}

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

func refusedByExecutionKind(a runAction, next executionHandler) executionHandler {
	return func(w http.ResponseWriter, r *http.Request, e storedExecution) {
		if why := kindRefusal(e.kind, a); why != "" {
			writeProblem(w, http.StatusConflict, why)
			return
		}
		next(w, r, e)
	}
}

func (s *store) runKind(organizationID, runID string) (dispatcherapi.RunKind, error) {
	var kind dispatcherapi.RunKind
	err := s.db.QueryRow(`SELECT kind FROM runs WHERE id = ? AND organization_id = ?`, runID, organizationID).Scan(&kind)
	if errors.Is(err, sql.ErrNoRows) {
		return "", errNotFound
	}
	return kind, err
}

func (c checkoutOfRun) dispatchKind(file factoryFile) string {
	if c.kind == dispatcherapi.RunEnvironment {
		return c.machineKind
	}
	return file.MachineKind
}

func stopEnvironment(tx *sql.Tx, runID, reason string, started bool) error {
	_, err := tx.Exec(`UPDATE runs SET state = ?, reason = ?, question = '', summary = '', take_over_by_id = '',
		take_over_by_name = '' WHERE id = ? AND (state = ? OR (state = ? AND NOT ?))`, dispatcherapi.StateStopped, reason,
		runID, dispatcherapi.StateTakenOver, dispatcherapi.StateQueued, started)
	return err
}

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
		if problem := dispatcherapi.ModelProblem(start.Model); start.Model != "" && problem != "" {
			return MachineKind{}, problem
		}
		if problem := dispatcherapi.EffortProblem(start.Effort); start.Effort != "" && problem != "" {
			return MachineKind{}, problem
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
	if start.Model != "" || start.Effort != "" {
		return MachineKind{}, "a dev environment takes no model and no effort: it has no agent"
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

type poolFull struct {
	kind   string
	n, max int
}

func (e *poolFull) Error() string {
	return fmt.Sprintf("%s is full (%d of %d): stop one of your environments, or select another region", e.kind, e.n,
		e.max)
}

var endedStates = []string{dispatcherapi.StateStopped, dispatcherapi.StateDone, dispatcherapi.StateFailed}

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

func (run *storedRun) asEnvironment(k MachineKind, p person, fresh bool) {
	run.Kind = dispatcherapi.RunEnvironment
	run.fresh = fresh
	run.MachineKind = k.Name
	run.vm = environmentVM(vmNamePart(p), run.ID)
	run.Title = "Dev environment on " + k.Name
	if run.baseBranch != "" {
		run.Title += " from " + run.baseBranch
	}
	run.takeOverBy = actor{kind: actorPerson, id: p.id, name: p.email}
	run.Reason = reasonQueuedToStartInATerminal(p.email)
}

// maxVMName is the longest VM name: the limit of a Google Cloud instance
// or disk name.
const maxVMName = 63

// maxVMNamePart keeps env-<name part>-<run id>-<n> at most 32 characters,
// the limit of a Herdr machine name, for a 16-character Run id and n up to
// 99.
const maxVMNamePart = 8

// vmNamePart is the part of a dev environment's VM name that names its
// starter: the first word of their name, else the local part of their
// email, in lowercase, with only a-z and 0-9, at most maxVMNamePart
// characters. It is "" when neither has such a character.
func vmNamePart(p person) string {
	var first string
	if words := strings.Fields(p.name); len(words) > 0 {
		first = words[0]
	}
	local, _, _ := strings.Cut(p.email, "@")
	for _, s := range []string{first, local} {
		part := strings.Map(func(r rune) rune {
			if (r < 'a' || r > 'z') && (r < '0' || r > '9') {
				return -1
			}
			return r
		}, strings.ToLower(s))
		if part != "" {
			return part[:min(len(part), maxVMNamePart)]
		}
	}
	return ""
}

// environmentVM is the name of a dev environment's VM:
// env-<name part>-<run id>, or env-<run id> with no name part.
func environmentVM(namePart, runID string) string {
	prefix := "env-"
	if namePart != "" {
		prefix += namePart + "-"
	}
	return instanceName(prefix, runID)
}

// replacementVM is the name of the nth VM of the dev environment runID: the
// name of the VM that it replaces, old, cut after the Run id, then -n. An
// old name with no Run id gives env-<run id>-n.
func replacementVM(old, runID string, n int) string {
	base := environmentVM("", runID)
	id := strings.TrimPrefix(base, "env-")
	if i := strings.LastIndex(old, id); i >= 0 {
		base = old[:i+len(id)]
	}
	return fmt.Sprintf("%s-%d", base, n)
}

func instanceName(prefix, runID string) string {
	name := []byte(prefix + strings.ToLower(runID))
	for i, c := range name {
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') {
			name[i] = '-'
		}
	}
	return strings.TrimRight(string(name[:min(len(name), maxVMName)]), "-")
}

func (c Config) environmentProblems() []string {
	kinds := c.machineKindNames(PurposeEnvironment)
	if len(kinds) == 0 {
		return nil
	}
	var problems []string
	for _, setting := range []struct{ name, value, what string }{
		{EnvEnvironmentCreate, c.EnvironmentCreate, "makes the VM {vm}"},
		{EnvEnvironmentDelete, c.EnvironmentDelete, "deletes the VM {vm}"},
		{EnvEnvironmentDiskDelete, c.EnvironmentDiskDelete, "deletes the data disk {disk}"},
	} {
		if setting.value == "" {
			problems = append(problems, fmt.Sprintf("%s (the shell command that %s of a dev "+
				"environment on the kind {kind}) is not set, and %s has the environment kinds %s", setting.name,
				setting.what, EnvMachineKinds, strings.Join(kinds, ", ")))
		}
	}
	if c.EnvironmentCreate != "" && !strings.Contains(c.EnvironmentCreate, "{data_disk}") {
		problems = append(problems, fmt.Sprintf("%s does not name {data_disk}, and %s has the environment kinds %s. "+
			"Each VM of a dev environment gets a data disk, and a create command with no {data_disk} makes a VM "+
			"with no data disk. Change it as the upgrade note of the data disk in the changelog says, such as %q",
			EnvEnvironmentCreate, EnvMachineKinds, strings.Join(kinds, ", "),
			"environment-vm create {vm} {kind} {data_disk}"))
	}
	return problems
}

func (c Config) environmentCommand(cmd vmCommand) (string, error) {
	op := vmOps[cmd.op]
	template := op.template(c)
	if strings.TrimSpace(template) == "" {
		// sh -c "" exits 0: the target would count as made or deleted.
		return "", fmt.Errorf("%s is not set: the Dispatcher cannot run the %s command of the %s %s", op.setting,
			cmd.op, op.noun, cmd.target())
	}
	type name struct{ what, value string }
	names := []name{{op.noun, cmd.target()}, {"machine kind", cmd.machineKind}}
	if cmd.op == vmCreate {
		names = append(names, name{"data disk", cmd.dataDisk})
	}
	for _, n := range names {
		if !shellSafe.MatchString(n.value) {
			return "", fmt.Errorf("the %s %q is empty or has a character that is not a letter, a digit, - or _",
				n.what, n.value)
		}
	}
	return strings.NewReplacer(op.word, cmd.target(), "{kind}", cmd.machineKind, "{data_disk}", cmd.dataDisk).
		Replace(template), nil
}

var shellSafe = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)

const eventStartStep = "start_step"

var wrapperSteps = []struct{ step, column string }{
	{dispatcherapi.StepCloned, "cloned_at"},
	{dispatcherapi.StepSetup, "setup_at"},
	{dispatcherapi.StepReady, "ready_at"},
}

func wrapperStepColumn(step string) string {
	for _, s := range wrapperSteps {
		if s.step == step {
			return s.column
		}
	}
	return ""
}

func (d *Dispatcher) startStep(w http.ResponseWriter, r *http.Request, e storedExecution) {
	var step dispatcherapi.StartStep
	if !decode(w, r, &step, "the body must be a JSON object with step and at") {
		return
	}
	if wrapperStepColumn(step.Step) == "" {
		names := make([]string, len(wrapperSteps))
		for i, s := range wrapperSteps {
			names[i] = s.step
		}
		writeProblem(w, http.StatusBadRequest, "the step must be one of "+strings.Join(names, ", "))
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
	column := wrapperStepColumn(step.Step)
	if _, err := tx.Exec(`UPDATE executions SET `+column+` = ? WHERE id = ? AND `+column+` IS NULL`, at.UnixMicro(),
		executionID); err != nil {
		return err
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

func (d *Dispatcher) listEnvironments(w http.ResponseWriter, r *http.Request, p person) {
	runs, err := d.store.environments(p, d.now())
	if err != nil {
		d.serverError(w, "list the dev environments", err)
		return
	}
	for i := range runs {
		runs[i] = d.withURL(runs[i], p)
	}
	writeJSON(w, http.StatusOK, dispatcherapi.Runs{Runs: runs})
}

func (s *store) environments(p person, at time.Time) ([]dispatcherapi.Run, error) {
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
		run, err := s.runWithExecutions(p.organization.id, id, at)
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

const endSaveWait = 5 * time.Minute

func reasonWaitingForSave(run string) string {
	return fmt.Sprintf("waiting for the save of %s: that dev environment ended, and its wrapper saves the work at "+
		"its end (at most %d minutes)", run, int(endSaveWait.Minutes()))
}

var environmentKey = []string{"organization_id", "project_id", "started_by_kind", "started_by_id", "base_branch"}

func sameEnvironmentKey(a, b string) string {
	match := make([]string, len(environmentKey))
	for i, c := range environmentKey {
		match[i] = a + "." + c + " = " + b + "." + c
	}
	return strings.Join(match, " AND ")
}

var sameKeySQL = sameEnvironmentKey("r", "me") + " AND r.kind = me.kind"

func savingEnvironment(tx *sql.Tx, runID string, at time.Time) (string, error) {
	var run string
	err := tx.QueryRow(`SELECT r.id FROM runs me JOIN runs r ON `+sameKeySQL+` AND r.id != me.id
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

func environmentRestore(tx *sql.Tx, runID, execution string) (*dispatcherapi.Restore, error) {
	rows, err := tx.Query(`SELECT r.id, e.id, e.ended_at, e.machine_lost, e.taken_over_by_name, e.not_saved
		FROM runs me JOIN runs r ON `+sameKeySQL+`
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

var commitID = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)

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

func (s *store) recordSave(execution, commit string) error {
	_, err := s.db.Exec(`INSERT OR IGNORE INTO execution_saves (execution_id, commit_id) VALUES (?, ?)`, execution,
		commit)
	return err
}

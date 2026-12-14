package dispatcher

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/solidtrace/cli/dispatcherapi"
	"github.com/solidtrace/factory/forge"
)

const maxReportText = 64 << 10

type executionHandler func(w http.ResponseWriter, r *http.Request, e storedExecution)

func (d *Dispatcher) wrapper(next executionHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		refuse := func(why string) {
			d.log.Warn("a wrapper call was refused", "path", r.URL.Path, "reason", why)
			w.Header().Set("WWW-Authenticate", `Bearer error="invalid_token"`)
			writeProblem(w, http.StatusUnauthorized, "the workload identity is not valid for this Execution")
		}
		token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok || strings.TrimSpace(token) == "" {
			refuse("no token")
			return
		}
		identity, err := d.identity.check(r.Context(), strings.TrimSpace(token))
		if errors.Is(err, errBadIdentity) {
			refuse(err.Error())
			return
		}
		if err != nil {
			d.log.Error("could not check a workload identity", "error", err)
			writeProblem(w, http.StatusBadGateway, "the Dispatcher could not read the Runner's keys")
			return
		}
		id := r.PathValue("id")
		if ready, ok := d.dispatching.Load(id); ok {
			select {
			case <-ready.(chan struct{}):
			case <-r.Context().Done():
				return
			}
		}
		e, err := d.store.execution(id)
		if errors.Is(err, errNotFound) {
			refuse("no Execution " + id)
			return
		}
		if err != nil {
			d.serverError(w, "read the Execution", err)
			return
		}
		if e.workload == "" {
			refuse("the Execution has no workload")
			return
		}
		// The subject is not enough: on Nomad, each dispatch of a job has
		// the same subject. The Runner finds the JWT's own workload.
		workload, err := d.runner.Workload(r.Context(), identity)
		if errors.Is(err, ErrUnknownWorkload) {
			refuse(err.Error())
			return
		}
		if err != nil {
			d.log.Error("could not find the workload of a workload identity", "error", err)
			writeProblem(w, http.StatusBadGateway, "the Dispatcher could not reach the Runner")
			return
		}
		if workload.Name != e.workload {
			refuse("the JWT is of another workload")
			return
		}
		e.vm, e.zone = workload.VM, workload.Zone
		next(w, r, e)
	}
}

const wrapperDoesNotKnowMCPServers = "the agent VM image has a wrapper from before MCP servers in Runs: " +
	"an operator bakes the agent VM image again with the Dispatcher's release"

const wrapperDoesNotKnowLogs = "the agent VM image has a wrapper from before Run Logs: " +
	"an operator bakes the agent VM image again with the Dispatcher's release"

func (d *Dispatcher) task(w http.ResponseWriter, r *http.Request, e storedExecution) {
	if e.state == dispatcherapi.ExecutionEnded {
		writeProblem(w, http.StatusConflict, errEnded.Error())
		return
	}
	var request dispatcherapi.TaskRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody)).Decode(&request); err != nil {
		writeProblem(w, http.StatusBadRequest, "the body must be a JSON object with run_user")
		return
	}
	if request.RunUser != "" && !dispatcherapi.PlaceName(request.RunUser) {
		writeProblem(w, http.StatusBadRequest, "run_user must be empty or a name of at most 255 letters, digits, "+
			"'.', '_' and '-' that starts with a letter or a digit")
		return
	}
	machine := place{vm: e.vm, zone: e.zone, runUser: request.RunUser}
	if err := d.store.setPlace(e.id, machine); err != nil {
		d.serverError(w, "keep the Execution's machine", err)
		return
	}
	settings, err := d.store.settings(e.organizationID, e.projectID)
	if errors.Is(err, errNotFound) {
		d.endByDispatcher(e.id, "the Project has no Factory settings", nil)
		writeProblem(w, http.StatusConflict, "the Project has no Factory settings")
		return
	}
	if err != nil {
		d.serverError(w, "read the Factory settings", err)
		return
	}
	access, err := d.forgeAccess(e, settings.Connection)
	if errors.Is(err, errStarterHasNoForgeToken) {
		d.endByDispatcher(e.id, starterHasNoForgeToken, nil)
		writeProblem(w, http.StatusConflict, starterHasNoForgeToken)
		return
	}
	if err != nil {
		d.serverError(w, "open the Execution's forge token", err)
		return
	}
	var accountToken, starterClaudeToken string
	if e.kind != dispatcherapi.RunEnvironment {
		accountToken, err = d.store.accountToken(e.account)
		if errors.Is(err, errNotFound) {
			why := "the account " + e.account + " is no longer in the pool"
			if e.interactive() && e.follows != "" {
				d.endByDispatcher(e.id, why, nil)
				writeProblem(w, http.StatusConflict, why)
				return
			}
			ended, err := d.store.requeueExecution(e.id, why, d.now())
			if err != nil {
				d.serverError(w, "put the Run back in the queue", err)
				return
			}
			if ended {
				d.revokeTokens(e.id)
			}
			d.wakeDispatch()
			writeProblem(w, http.StatusConflict, why)
			return
		}
		if err != nil {
			d.serverError(w, "open the account's token", err)
			return
		}
	} else if starterClaudeToken, err = d.store.starterToken(claudeToken, e.runID); err != nil && !errors.Is(err, errNotFound) {
		// The token is optional: with none, claude asks for a sign-in.
		d.log.Warn("a dev environment starts with no Personal Claude token", "execution", e.id, "error", err)
	}
	file, err := d.store.factoryFile(e.id)
	if err != nil {
		d.serverError(w, "read the Execution's factory file", err)
		return
	}
	if len(file.mcpServersOf(e.kind)) > 0 && !request.KnowsMCPServers {
		d.endByDispatcher(e.id, wrapperDoesNotKnowMCPServers, nil)
		writeProblem(w, http.StatusConflict, wrapperDoesNotKnowMCPServers)
		return
	}
	logs, logsNotSent := file.logsOf(e.kind), ""
	if logs != nil && !request.KnowsLogs {
		logs, logsNotSent = nil, wrapperDoesNotKnowLogs
	}
	servers, serverSecrets, err := d.store.resolveMCPServers(e.organizationID, e.projectID, file.mcpServersOf(e.kind))
	var logsSecrets []string
	if err == nil {
		logs, logsSecrets, err = d.store.resolveLogs(e.organizationID, e.projectID, logs)
	}
	repeatedTaskOfStartedExecution := e.state != dispatcherapi.ExecutionDispatched
	if err != nil && repeatedTaskOfStartedExecution {
		writeProblem(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	var secretErr runSecretError
	if errors.As(err, &secretErr) {
		d.endByDispatcher(e.id, err.Error(), nil)
		writeProblem(w, http.StatusConflict, err.Error())
		return
	}
	if err != nil {
		d.serverError(w, "open the Run secrets of the Project", err)
		return
	}
	var secrets []string
	for _, value := range slices.Concat(serverSecrets, logsSecrets) {
		if !slices.Contains(secrets, value) {
			secrets = append(secrets, value)
		}
	}
	start := logsStart{notSent: logsNotSent}
	if logs != nil {
		start.project = logs.Project
	}
	setup, limits := file.executionOf(e.kind)
	run, err := d.store.startExecution(e.id, d.now(), limits, start)
	if errors.Is(err, errEnded) {
		writeProblem(w, http.StatusConflict, errEnded.Error())
		return
	}
	if err != nil {
		d.serverError(w, "start the Execution", err)
		return
	}
	repository := run.repository
	if repository == "" {
		repository = settings.Repository
	}
	f, cloneURL, wipRef, err := d.taskForge(repository, settings.Connection, access.connection, e.runID)
	if err != nil {
		d.endByDispatcher(e.id, err.Error(), nil)
		writeProblem(w, http.StatusConflict, err.Error())
		return
	}
	var uploads dispatcherapi.SessionToken
	if e.kind != dispatcherapi.RunEnvironment {
		uploads, err = d.sessionToken(r.Context(), e, run.startedAt)
		if errors.Is(err, errEnded) {
			writeProblem(w, http.StatusConflict, errEnded.Error())
			return
		}
		if err != nil {
			d.log.Error("could not make an Execution's token", "execution", e.id, "error", err)
			d.endByDispatcher(e.id, "the Dispatcher could not make the Execution's token at SolidTrace", nil)
			writeProblem(w, http.StatusBadGateway, "the Dispatcher could not make the Execution's token at SolidTrace")
			return
		}
	}
	prompt := run.prompt
	var mcp *dispatcherapi.MCPToken
	if run.cause.any() {
		if prompt != "" {
			prompt = run.cause.withStandingTask(prompt)
		}
		mcp, err = d.mcpToken(r.Context(), e, run.startedAt)
		if errors.Is(err, errEnded) {
			writeProblem(w, http.StatusConflict, errEnded.Error())
			return
		}
		if err != nil {
			d.log.Error("could not make a Run's MCP token", "execution", e.id, "error", err)
			d.endByDispatcher(e.id, "the Dispatcher could not make the Run's MCP token at SolidTrace", nil)
			writeProblem(w, http.StatusBadGateway, "the Dispatcher could not make the Run's MCP token at SolidTrace")
			return
		}
	}
	var devEnvironmentToken *dispatcherapi.DevEnvironmentToken
	if e.kind == dispatcherapi.RunEnvironment {
		devEnvironmentToken, err = d.devEnvironmentToken(r.Context(), e, run.startedAt)
		if errors.Is(err, errEnded) {
			writeProblem(w, http.StatusConflict, errEnded.Error())
			return
		}
		if err != nil {
			// The sign-in is optional: with none, the CLI and the MCP server
			// ask for a sign-in.
			d.log.Warn("a dev environment starts with no sign-in", "execution", e.id, "error", err)
		}
	}
	writeJSON(w, http.StatusOK, dispatcherapi.Task{
		RunID:               e.runID,
		ExecutionID:         e.id,
		Prompt:              prompt,
		MessageID:           dispatcherapi.TaskMessageID(e.id),
		Repository:          repository,
		CloneURL:            cloneURL,
		BaseBranch:          run.baseBranch,
		TaskList:            run.taskList,
		Branch:              dispatcherapi.RunBranch(e.runID),
		GitURL:              f.GitBaseURL(),
		Project:             run.project,
		Folder:              run.folder,
		ForgeUsername:       cmp.Or(access.user, f.GitUser()),
		ForgeToken:          access.token,
		Committer:           access.committer,
		AccountToken:        accountToken,
		ClaudeToken:         starterClaudeToken,
		DevEnvironmentToken: devEnvironmentToken,
		SessionID:           run.sessionID,
		Resume:              run.resume,
		IngestURL:           d.config.ingestURL(),
		Limits:              run.limits,
		Uploads:             uploads,
		MCP:                 mcp,
		MCPServers:          servers,
		Secrets:             secrets,
		Logs:                logs,
		FactoryFile:         file.Path,
		Setup:               setup,
		Checks:              file.Checks,
		SaveExclude:         file.SaveExclude,
		WIPRef:              wipRef,
		CheckpointSeconds:   int64(d.config.CheckpointInterval / time.Second),
		Messages:            run.messages,
		Form:                run.form,
		Restore:             run.restore,
		Kind:                e.kind,
		LostMachine:         run.lostMachine,
	})
}

type forgeAccess struct {
	connection  connection
	user, token string
	committer   *dispatcherapi.Committer
}

func (d *Dispatcher) forgeAccess(e storedExecution, name string) (forgeAccess, error) {
	var c connection
	if name != "" {
		var err error
		if c, err = d.store.connection(e.organizationID, name); err != nil {
			return forgeAccess{}, fmt.Errorf("open the connection's token: %w", err)
		}
	}
	if e.kind == dispatcherapi.RunEnvironment {
		token, err := d.store.starterToken(forgeToken, e.runID)
		if errors.Is(err, errNotFound) {
			return forgeAccess{}, errStarterHasNoForgeToken
		}
		if err != nil {
			return forgeAccess{}, fmt.Errorf("open the Personal Bitbucket token of the person who started the dev environment: %w", err)
		}
		committer, err := d.store.starterCommitter(e.runID)
		if err != nil {
			return forgeAccess{}, fmt.Errorf("read the committer of the person who started the dev environment: %w", err)
		}
		return forgeAccess{connection: c, user: forge.BitbucketAPITokenUser, token: token, committer: &committer}, nil
	}
	return forgeAccess{connection: c, token: c.token}, nil
}

func (d *Dispatcher) taskForge(repository, name string, c connection, runID string) (f forge.Forge, cloneURL, wipRef string, err error) {
	if f, err = d.forgeWith(repository, name, c); err != nil {
		return nil, "", "", err
	}
	if cloneURL, err = f.CloneURL(repository); err != nil {
		return nil, "", "", err
	}
	if wipRef, err = f.WIPRef(runID); err != nil {
		return nil, "", "", err
	}
	return f, cloneURL, wipRef, nil
}

type place struct {
	vm, zone, runUser, terminal string
}

// placeOf is the place of an Execution, with the terminal of its Run kind
// and form.
func placeOf(vm, zone, runUser string, kind dispatcherapi.RunKind, form string) place {
	return place{vm: vm, zone: zone, runUser: runUser, terminal: terminalOf(kind, form)}
}

func terminalOf(kind dispatcherapi.RunKind, form string) string {
	switch {
	case kind == dispatcherapi.RunEnvironment:
		return dispatcherapi.TerminalShell
	case form == dispatcherapi.FormInteractive:
		return dispatcherapi.TerminalTakeOver
	}
	return ""
}

// reachCommands are the commands that reach the VM of an Execution, made from
// the operator's VM-ssh setting when the Dispatcher reads the Execution. ssh
// reads -t and -T after the host, so one prefix serves each.
type reachCommands struct {
	attach, shell, rootShell, herdrVia string
}

// commands gives none when the Runner names the machine with a name that
// is not a dispatcherapi.PlaceName (the node reports its own zone), and
// for an Execution with no terminal.
func (p place) commands(vmSSH string) reachCommands {
	if !dispatcherapi.PlaceName(p.vm) || (p.zone != "" && !dispatcherapi.PlaceName(p.zone)) ||
		!dispatcherapi.PlaceName(p.runUser) || p.terminal == "" {
		return reachCommands{}
	}
	prefix := strings.NewReplacer("{vm}", p.vm, "{zone}", p.zone).Replace(vmSSH) + " "
	return reachCommands{
		attach:    prefix + "-t sudo -u " + p.runUser + " hc attach " + p.terminal,
		shell:     prefix + "-t sudo -n -iu " + p.runUser,
		rootShell: prefix + "-t sudo -n -i",
		// Herdr runs its via as sh -c '<via> "$1"', with its own command
		// line in $1. The # drops that line, so the VM runs exactly hc
		// connect, the one Herdr command that the image's sudo rule allows.
		herdrVia: prefix + "-T sudo -n -u " + p.runUser + " -H hc connect #",
	}
}

// details are the commands as the details of a run event.
func (c reachCommands) details() map[string]string {
	return map[string]string{"execution.attach": c.attach, "execution.shell": c.shell,
		"execution.root_shell": c.rootShell, "execution.herdr_via": c.herdrVia}
}

func (d *Dispatcher) report(w http.ResponseWriter, r *http.Request, e storedExecution) {
	var report dispatcherapi.Report
	if !decode(w, r, &report, "the body must be a JSON object with outcome, summary and question") {
		return
	}
	report.Summary = strings.TrimSpace(report.Summary)
	report.Question = strings.TrimSpace(report.Question)
	report.CauseReport = strings.TrimSpace(report.CauseReport)
	problem := checkReport(report)
	if problem == "" {
		problem = checkArtifacts(report)
	}
	if problem == "" && report.CauseReport != "" {
		cause, err := d.store.runCause(e.runID)
		if err != nil {
			d.serverError(w, "read the Run", err)
			return
		}
		if !cause.any() {
			problem = "only a Run that an Issue or a Monitor started has a cause report"
		}
	}
	if problem != "" {
		writeProblem(w, http.StatusBadRequest, problem)
		return
	}
	err := d.store.saveReport(e.id, report, d.now())
	if errors.Is(err, errEnded) {
		writeProblem(w, http.StatusConflict, "the Execution is not running: "+errEnded.Error()+" or has not started")
		return
	}
	if err != nil {
		d.serverError(w, "keep the report", err)
		return
	}
	d.afterReport(e)
	writeJSON(w, http.StatusOK, report)
}

func checkReport(r dispatcherapi.Report) string {
	switch {
	case r.Outcome != dispatcherapi.OutcomeDone && r.Outcome != dispatcherapi.OutcomeNeedsAPerson &&
		r.Outcome != dispatcherapi.OutcomeFailed:
		return "the outcome must be done, needs_a_person or failed"
	case len(r.Summary) > maxReportText || len(r.Question) > maxReportText:
		return "a summary or a question can have at most 64 KiB; put the full text in artifacts/"
	case len(r.CauseReport) > maxReportText:
		return "a cause report can have at most 64 KiB; put the full text in artifacts/"
	case !utf8.ValidString(r.Summary) || !utf8.ValidString(r.Question) || !utf8.ValidString(r.CauseReport):
		return "a summary, a question and a cause report must be UTF-8 text"
	case r.CauseReport != "" && r.Outcome != dispatcherapi.OutcomeDone:
		return "only a report of done has a cause report"
	case r.Outcome == dispatcherapi.OutcomeNeedsAPerson && r.Question == "":
		return "a report of needs a person needs a question"
	case r.Outcome != dispatcherapi.OutcomeNeedsAPerson && r.Question != "":
		return "only a report of needs a person has a question"
	case r.Outcome != dispatcherapi.OutcomeNeedsAPerson && r.Summary == "":
		return "a report of " + r.Outcome + " needs a summary"
	}
	return ""
}

func (d *Dispatcher) end(w http.ResponseWriter, r *http.Request, e storedExecution) {
	var end dispatcherapi.ExecutionEnd
	if !decode(w, r, &end, "the body must be a JSON object with reason, error, exit_code and task_delivered_at") {
		return
	}
	switch end.Reason {
	case dispatcherapi.EndReported, dispatcherapi.EndNoReport, dispatcherapi.EndHarnessExited,
		dispatcherapi.EndSetupFailed, dispatcherapi.EndPreempted, dispatcherapi.EndMachineStopped,
		dispatcherapi.EndStopped, dispatcherapi.EndTimeout, dispatcherapi.EndInterrupted, dispatcherapi.EndUsageLimit,
		dispatcherapi.EndTakenOver, dispatcherapi.EndSessionEnded, dispatcherapi.EndHandedBack:
	default:
		writeProblem(w, http.StatusBadRequest, "no end reason "+quote(end.Reason))
		return
	}
	if p := end.Preemption; p != nil && p.Reason != end.Reason {
		writeProblem(w, http.StatusBadRequest, "the preemption's reason "+quote(p.Reason)+
			" is not the end reason "+quote(end.Reason))
		return
	}
	if len(end.Error) > maxReportText {
		end.Error = strings.ToValidUTF8(end.Error[:maxReportText], "")
	}
	if end.Reason == dispatcherapi.EndUsageLimit && e.state == dispatcherapi.ExecutionRunning && e.account != "" {
		until := limitResetTime(end.UsageLimitResetsAt, d.now())
		if err := d.MarkAtLimit(e.account, until); err != nil {
			d.log.Warn("could not mark the account at its usage limit", "execution", e.id, "account", e.account,
				"error", err)
		} else {
			d.log.Info("an account is at its usage limit", "account", e.account, "until", until)
		}
	}
	err := d.store.endExecution(e.id, end, d.now())
	if errors.Is(err, errEnded) {
		if next, err := d.store.takeOverAfter(e.id); err == nil && next != "" {
			writeJSON(w, http.StatusOK, dispatcherapi.EndAnswer{TakeOver: next})
			return
		}
		writeProblem(w, http.StatusConflict, "the Execution is not running: "+errEnded.Error()+" or has not started")
		return
	}
	if err != nil {
		d.serverError(w, "end the Execution", err)
		return
	}
	d.revokeTokens(e.id)
	d.wakeDispatch()
	next, err := d.store.takeOverAfter(e.id)
	if err != nil {
		d.serverError(w, "find the take-over Execution", err)
		return
	}
	if next == "" {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	writeJSON(w, http.StatusOK, dispatcherapi.EndAnswer{TakeOver: next})
}

func (d *Dispatcher) preempting(w http.ResponseWriter, r *http.Request, e storedExecution) {
	var p dispatcherapi.Preempting
	if !decode(w, r, &p, "the body must be a JSON object with reason and notice_at") {
		return
	}
	if p.Reason != dispatcherapi.EndPreempted && p.Reason != dispatcherapi.EndMachineStopped {
		writeProblem(w, http.StatusBadRequest, "the reason must be preempted or machine stopped")
		return
	}
	err := d.store.recordPreempting(e.id, p, d.now())
	if errors.Is(err, errEnded) {
		writeProblem(w, http.StatusConflict, "the Execution is not running: "+errEnded.Error()+" or has not started")
		return
	}
	if err != nil {
		d.serverError(w, "record the preemption", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

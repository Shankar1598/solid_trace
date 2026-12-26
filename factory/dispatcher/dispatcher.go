package dispatcher

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
	"github.com/solidtrace/factory/linear"
)

type Options struct {
	Now             func() time.Time
	HTTP            *http.Client
	Log             *slog.Logger
	Version         string
	Runner          Runner
	DispatchEvery   time.Duration
	EventRetry      time.Duration
	WebhookKinds    []WebhookKind
	Trackers        []Tracker
	ReconcileTick   time.Duration
	ScheduleEvery   time.Duration
	ScheduleChecked func(at time.Time)
	BackstopEvery   time.Duration
	CloseEvery      time.Duration
	CloseChecked    func(at time.Time)
	// OutcomesChecked is called after each pass of the outcome loop, with
	// the time of the pass.
	OutcomesChecked func(at time.Time)
	VMRetryEvery    time.Duration
}

type Dispatcher struct {
	config   Config
	version  string
	now      func() time.Time
	log      *slog.Logger
	store    *store
	tokens   *tokenCheck
	handler  http.Handler
	children *childTokens

	http       *http.Client
	eventRetry time.Duration

	scheduleEvery   time.Duration
	scheduleChecked func(time.Time)
	closeEvery      time.Duration
	closeChecked    func(time.Time)
	outcomesChecked func(time.Time)
	// outcomesWait has, for each forge host that limited the rate of
	// requests, the end of the wait of the outcome loop. Only that loop uses it.
	outcomesWait map[string]time.Time
	// closedPRs has the closed Runs whose open PR the present daily check did
	// not ask for yet, and closedPRsNext is the time of the next check. Only
	// the outcome loop uses them.
	closedPRs     []closingRun
	closedPRsNext time.Time

	runner      Runner
	identity    *identityCheck
	allowlist   *allowlist
	dispatching sync.Map
	retries     dispatchRetries
	prLocks     runLocks
	wake        chan struct{}

	kinds          map[string]WebhookKind
	trackers       map[string]Tracker
	webhookLimits  *webhookLimits
	setupLimits    *webhookLimits
	reconciles     *reconcileQueue
	commentRetries commentRetries
	commentPasses  commentPasses
	commandsAdded  signal
	backstopEvery  time.Duration
	runnerStopped  sync.Map
	closing        chan struct{}
	closingOnce    sync.Once
	dispatchEvery  time.Duration
	stop           context.CancelFunc
	loops          sync.WaitGroup
}

func Open(config Config, options Options) (*Dispatcher, error) {
	if err := config.Check(); err != nil {
		return nil, err
	}
	if options.Now == nil {
		options.Now = time.Now
	}
	if options.HTTP == nil {
		options.HTTP = &http.Client{Timeout: 30 * time.Second}
	}
	if options.Log == nil {
		options.Log = slog.Default()
	}
	if options.DispatchEvery <= 0 {
		options.DispatchEvery = dispatchEvery
	}
	if options.Version == "" {
		options.Version = "dev"
	}
	key, err := config.encryptionKey()
	if err != nil {
		return nil, err
	}
	list, err := newAllowlist(config)
	if err != nil {
		return nil, err
	}
	s, err := openStore(config.Database, key)
	if err != nil {
		return nil, err
	}
	s.waitAtLimit = config.AtAccountLimit == AtAccountLimitWait
	s.diskKeep = config.EnvironmentDiskKeep
	s.vmSSH = config.vmSSH()
	s.log = options.Log
	d := &Dispatcher{
		config:  config,
		version: options.Version,
		now:     options.Now,
		log:     options.Log,
		store:   s,
		tokens: &tokenCheck{url: config.SolidTraceURL, token: config.SolidTraceToken, http: options.HTTP,
			now: options.Now, kept: map[[sha256.Size]byte]keptAnswer{}},
		children:   &childTokens{url: config.SolidTraceURL, token: config.SolidTraceToken, http: options.HTTP},
		http:       options.HTTP,
		eventRetry: cmp.Or(options.EventRetry, maxEventRetry),
		runner:     options.Runner,
		allowlist:  list,
		wake:       make(chan struct{}, 1),

		kinds:           map[string]WebhookKind{},
		trackers:        map[string]Tracker{},
		webhookLimits:   &webhookLimits{windows: map[string]webhookWindow{}},
		setupLimits:     &webhookLimits{windows: map[string]webhookWindow{}},
		reconciles:      newReconcileQueue(),
		scheduleEvery:   cmp.Or(options.ScheduleEvery, scheduleEvery),
		scheduleChecked: options.ScheduleChecked,
		closeEvery:      cmp.Or(options.CloseEvery, closeEvery),
		closeChecked:    options.CloseChecked,
		outcomesChecked: options.OutcomesChecked,
		outcomesWait:    map[string]time.Time{},
		closing:         make(chan struct{}),
		backstopEvery:   cmp.Or(options.BackstopEvery, backstopEvery),
		dispatchEvery:   options.DispatchEvery,
	}
	d.kinds[dispatcherapi.ForgeBitbucket] = bitbucketWebhooks{d}
	for _, kind := range options.WebhookKinds {
		d.kinds[kind.Kind()] = kind
	}
	trackers := []Tracker{newLinearTracker(d, linear.API{URL: config.LinearAPIURL, HTTP: options.HTTP}), newNotion(config.NotionAPIURL, options.HTTP, options.Now)}
	trackers = append(trackers, options.Trackers...)
	for _, t := range trackers {
		d.trackers[t.Kind()] = t
		d.kinds[t.Kind()] = trackerKind{t, d}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST "+dispatcherapi.Path+"/runs", d.person(d.startRun))
	mux.HandleFunc("GET "+dispatcherapi.Path+"/runs", d.person(d.listRuns))
	mux.HandleFunc("GET "+dispatcherapi.Path+"/runs/{id}", d.person(d.getRun))
	mux.HandleFunc("POST "+dispatcherapi.Path+"/runs/{id}/stop", d.person(d.stopRun))
	mux.HandleFunc("GET "+dispatcherapi.Path+"/environments", d.person(d.listEnvironments))
	mux.HandleFunc("GET "+dispatcherapi.Path+"/active-runs", d.person(d.listActiveRuns))
	mux.HandleFunc("GET "+dispatcherapi.Path+"/machines", d.person(d.listMachines))
	for _, k := range []personTokenKind{forgeToken, signInToken} {
		mux.HandleFunc("GET "+dispatcherapi.Path+k.path, d.person(d.getPersonToken(k)))
		mux.HandleFunc("PUT "+dispatcherapi.Path+k.path, d.person(d.setPersonToken(k)))
		mux.HandleFunc("DELETE "+dispatcherapi.Path+k.path, d.person(d.clearPersonToken(k)))
	}
	for a, next := range map[runAction]personHandler{actionMessage: d.sendMessage, actionTakeOver: d.takeOverRun,
		actionHandBack: d.handBackRun, actionInterrupt: d.interruptRun, actionSwitchAccount: d.switchAccount} {
		mux.HandleFunc(a.route(), d.person(d.refusedByKind(a, next)))
	}
	mux.HandleFunc("GET "+dispatcherapi.Path+"/projects", d.person(d.listSettings))
	mux.HandleFunc("GET "+dispatcherapi.Path+"/projects/{project}/settings", d.person(d.getSettings))
	mux.HandleFunc("PUT "+dispatcherapi.Path+"/projects/{project}/settings", d.person(d.admin(d.saveSettings)))
	mux.HandleFunc("GET "+dispatcherapi.Path+dispatcherapi.RunSecretsPath, d.person(d.listRunSecrets))
	mux.HandleFunc("PUT "+dispatcherapi.Path+dispatcherapi.RunSecretsPath+"/{name}", d.person(d.admin(d.setRunSecret)))
	mux.HandleFunc("DELETE "+dispatcherapi.Path+dispatcherapi.RunSecretsPath+"/{name}", d.person(d.admin(d.deleteRunSecret)))
	mux.HandleFunc("GET "+dispatcherapi.Path+"/connections", d.person(d.listConnections))
	mux.HandleFunc("PUT "+dispatcherapi.Path+"/connections/{name}", d.person(d.admin(d.saveConnection)))
	mux.HandleFunc("PUT "+dispatcherapi.Path+"/connections/{name}/webhook-secret", d.person(d.admin(d.saveWebhookSecret)))
	mux.HandleFunc("PUT "+dispatcherapi.Path+"/connections/{name}/linear", d.person(d.admin(d.installLinear)))
	mux.HandleFunc("GET "+dispatcherapi.Path+"/senders", d.person(d.listSenders))
	mux.HandleFunc("POST "+dispatcherapi.Path+"/senders", d.person(d.admin(d.createSender)))
	mux.HandleFunc("DELETE "+dispatcherapi.Path+"/senders/{id}", d.person(d.admin(d.deleteSender)))
	mux.HandleFunc("PUT "+dispatcherapi.Path+"/connections/{name}/tracker", d.person(d.admin(d.saveTrackerSettings)))
	mux.HandleFunc("POST /webhooks/", d.webhook)
	mux.HandleFunc("GET "+dispatcherapi.Path+"/schedules", d.person(d.listSchedules))
	mux.HandleFunc("POST "+dispatcherapi.Path+"/schedules", d.person(d.createSchedule))
	mux.HandleFunc("GET "+dispatcherapi.Path+"/schedules/{id}", d.person(d.getSchedule))
	mux.HandleFunc("PATCH "+dispatcherapi.Path+"/schedules/{id}", d.person(d.updateSchedule))
	mux.HandleFunc("DELETE "+dispatcherapi.Path+"/schedules/{id}", d.person(d.deleteSchedule))
	mux.HandleFunc("POST "+dispatcherapi.Path+"/schedules/{id}/pause", d.person(d.pauseSchedule))
	mux.HandleFunc("POST "+dispatcherapi.Path+"/schedules/{id}/continue", d.person(d.continueSchedule))
	mux.HandleFunc("GET "+dispatcherapi.Path+"/memory", d.person(d.listMemory))
	mux.HandleFunc("POST "+dispatcherapi.Path+"/projects/{project}/memory", d.person(d.createMemory))
	mux.HandleFunc("GET "+dispatcherapi.Path+"/projects/{project}/memory/{name}", d.person(d.getMemory))
	mux.HandleFunc("PUT "+dispatcherapi.Path+"/projects/{project}/memory/{name}", d.person(d.updateMemory))
	mux.HandleFunc("DELETE "+dispatcherapi.Path+"/projects/{project}/memory/{name}", d.person(d.deleteMemory))
	mux.HandleFunc("GET "+dispatcherapi.Path+"/status", d.status)
	mux.HandleFunc("GET /metrics", d.metrics)
	if d.runner != nil {
		d.identity = &identityCheck{jwksURL: d.runner.JWKSURL(), http: options.HTTP, now: options.Now}
		mux.HandleFunc("POST "+dispatcherapi.Path+"/executions/{id}/task", d.wrapper(d.task))
		for a, next := range map[runAction]executionHandler{actionReport: d.report, actionPR: d.pr,
			actionSessionToken: d.token, actionIdleHandBack: d.takeOverIdle, actionCompareEnd: d.compareEnd,
			actionStage: d.stage, actionTicket: d.ticket, actionStages: d.stages, actionChecks: d.checks} {
			mux.HandleFunc(a.route(), d.wrapper(refusedByExecutionKind(a, next)))
		}
		mux.HandleFunc("POST "+dispatcherapi.Path+"/executions/{id}/subagents", d.wrapper(d.subagents))
		mux.HandleFunc("POST "+dispatcherapi.Path+"/executions/{id}/end", d.wrapper(d.end))
		mux.HandleFunc("POST "+dispatcherapi.Path+"/executions/{id}/preempting", d.wrapper(d.preempting))
		mux.HandleFunc("POST "+dispatcherapi.Path+"/executions/{id}/saves", d.wrapper(d.recordSave))
		mux.HandleFunc("POST "+dispatcherapi.Path+"/executions/{id}/commands", d.wrapper(d.commands))
		mux.HandleFunc("POST "+dispatcherapi.Path+"/executions/{id}/message", d.wrapper(d.messageEvent))
		mux.HandleFunc("POST "+dispatcherapi.Path+"/executions/{id}/step", d.wrapper(d.startStep))
		mux.HandleFunc("POST "+dispatcherapi.Path+"/executions/{id}/logs", d.wrapper(d.logsEvent))
		mux.HandleFunc("POST "+dispatcherapi.Path+"/executions/{id}/plugins", d.wrapper(d.pluginsEvent))
		mux.HandleFunc("POST "+dispatcherapi.Path+"/executions/{id}/harness", d.wrapper(d.harnessLoadedEvent))
		mux.HandleFunc("POST "+dispatcherapi.Path+"/executions/{id}/memory", d.wrapper(d.downloadMemory))
		mux.HandleFunc("POST "+dispatcherapi.Path+"/executions/{id}/memory/save", d.wrapper(d.saveMemory))
	}
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		writeProblem(w, http.StatusNotFound, "no such path: "+r.Method+" "+r.URL.Path)
	})
	d.handler = d.refuseOldCLIs(mux)
	d.refreshAllowlist()
	ctx, stop := context.WithCancel(context.Background())
	d.stop = stop
	d.loops.Add(7)
	go func() { defer d.loops.Done(); d.sendLoop(ctx) }()
	go func() { defer d.loops.Done(); d.writeBackLoop(ctx) }()
	go func() { defer d.loops.Done(); d.scheduleLoop(ctx) }()
	go func() { defer d.loops.Done(); d.closeLoop(ctx) }()
	go func() { defer d.loops.Done(); d.outcomeLoop(ctx) }()
	go func() { defer d.loops.Done(); d.reconcileLoop(ctx) }()
	go func() {
		defer d.loops.Done()
		d.backstopLoop(ctx, cmp.Or(options.ReconcileTick, defaultReconcileTick))
	}()
	if d.runner != nil {
		d.loops.Add(3)
		go func() { defer d.loops.Done(); d.dispatchLoop(ctx) }()
		go func() { defer d.loops.Done(); d.watchLoop(ctx) }()
		go func() { defer d.loops.Done(); d.executionBackstopLoop(ctx) }()
		left, err := d.store.vmWorkLeft(config.EnvironmentDiskDelete != "")
		if err != nil {
			d.log.Error("could not read the VMs and data disks of the dev environments", "error", err)
		}
		if len(config.machineKindNames(PurposeEnvironment)) > 0 || left || err != nil {
			d.loops.Add(1)
			go func() { defer d.loops.Done(); d.vmLoop(ctx, cmp.Or(options.VMRetryEvery, vmRetryEvery)) }()
		}
	}
	return d, nil
}

func (d *Dispatcher) Handler() http.Handler { return d.handler }

const shutdownWait = 10 * time.Second

func (d *Dispatcher) Serve(ctx context.Context, listener net.Listener) error {
	server := &http.Server{Handler: d.handler, ReadHeaderTimeout: 10 * time.Second}
	served := make(chan error, 1)
	go func() { served <- server.Serve(listener) }()
	select {
	case err := <-served:
		return err
	case <-ctx.Done():
	}
	d.drain()
	shutdown, cancel := context.WithTimeout(context.Background(), shutdownWait)
	defer cancel()
	return server.Shutdown(shutdown)
}

func (d *Dispatcher) drain() { d.closingOnce.Do(func() { close(d.closing) }) }

func (d *Dispatcher) Close() error {
	d.drain()
	d.stop()
	d.loops.Wait()
	return d.store.close()
}

const listLimit = 100

const maxBody = 1 << 20

type personHandler func(w http.ResponseWriter, r *http.Request, p person)

func (d *Dispatcher) person(next personHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok || strings.TrimSpace(token) == "" {
			w.Header().Set("WWW-Authenticate", "Bearer")
			writeProblem(w, http.StatusUnauthorized, "no token: sign in with 'solidtrace login'")
			return
		}
		p, err := d.tokens.check(r.Context(), strings.TrimSpace(token))
		var refused *refusal
		if errors.As(err, &refused) {
			switch {
			case refused.status == http.StatusUnauthorized:
				w.Header().Set("WWW-Authenticate", `Bearer error="invalid_token"`)
			case refused.scope:
				w.Header().Set("WWW-Authenticate", `Bearer error="insufficient_scope", scope="`+FactoryScope+`"`)
			}
			writeProblem(w, refused.status, refused.message)
			return
		}
		if errors.Is(err, errCallerRefused) {
			d.log.Error("SolidTrace refuses the Dispatcher's own token")
			writeProblem(w, http.StatusServiceUnavailable, callerRefused)
			return
		}
		if err == nil {
			var served organization
			served, err = d.tokens.organization(r.Context())
			switch {
			case errors.Is(err, errOwnOrganization):
				d.log.Error(err.Error())
				writeProblem(w, http.StatusServiceUnavailable, err.Error())
				return
			case errors.Is(err, errCallerRefused):
				d.log.Error("SolidTrace refuses the Dispatcher's own token")
				writeProblem(w, http.StatusServiceUnavailable, callerRefused)
				return
			case err == nil && served.id != p.organization.id:
				writeProblem(w, http.StatusForbidden, "this Dispatcher serves the Organization "+served.slug+
					", not "+p.organization.slug+": the Dispatcher's SolidTrace token belongs to "+served.slug)
				return
			}
		}
		if err != nil {
			d.log.Warn("token check failed", "error", err)
			writeProblem(w, http.StatusBadGateway, "the Dispatcher could not check the token at SolidTrace")
			return
		}
		next(w, r, p)
	}
}

func (d *Dispatcher) admin(next personHandler) personHandler {
	return func(w http.ResponseWriter, r *http.Request, p person) {
		if !p.admin() {
			writeProblem(w, http.StatusForbidden, "only an Admin of the Organization "+p.organization.slug+" can do this")
			return
		}
		next(w, r, p)
	}
}

func (d *Dispatcher) status(w http.ResponseWriter, r *http.Request) {
	status := dispatcherapi.Status{
		Version:    d.version,
		SolidTrace: dispatcherapi.SolidTraceStatus{URL: d.config.SolidTraceURL, TokenActive: true},
	}
	code := http.StatusOK
	if err := d.tokens.ownToken(r.Context()); err != nil {
		status.SolidTrace.TokenActive = false
		status.SolidTrace.Error = err.Error()
		code = http.StatusServiceUnavailable
	}
	writeJSON(w, code, status)
}

func (d *Dispatcher) startRun(w http.ResponseWriter, r *http.Request, p person) {
	var start dispatcherapi.StartRun
	if !decode(w, r, &start, "the body must be a JSON object with project and prompt") {
		return
	}
	start.Project = strings.TrimSpace(start.Project)
	start.Model, start.Effort = strings.TrimSpace(start.Model), strings.TrimSpace(start.Effort)
	if start.Project == "" {
		writeProblem(w, http.StatusBadRequest, "a Run needs a project")
		return
	}
	environment, problem := d.config.checkStartKind(start)
	if problem != "" {
		writeProblem(w, http.StatusBadRequest, problem)
		return
	}
	if problem := longPrompt(start.Prompt); problem != "" {
		writeProblem(w, http.StatusBadRequest, problem)
		return
	}
	branch, ok := cleanBranch(start.Branch)
	if !ok {
		writeProblem(w, http.StatusBadRequest, "the branch must be a branch name, such as main or release/2.0, not "+quote(start.Branch))
		return
	}
	settings, ok := d.triggerSettings(w, r, p.starter(), start.Project)
	if !ok {
		return
	}
	if start.Kind == dispatcherapi.RunEnvironment {
		if problem := environmentForgeProblem(settings); problem != "" {
			writeProblem(w, http.StatusConflict, problem)
			return
		}
		hasForgeToken, err := d.store.setStarterCommitter(p.organization.id, p.id, p.committer())
		if err != nil {
			d.serverError(w, "read your "+forgeToken.name, err)
			return
		}
		if !hasForgeToken {
			writeProblem(w, http.StatusConflict, "a dev environment needs your "+forgeToken.name+", and you have "+
				"none: set it in Settings first (Console, Settings → Account: "+d.config.SolidTraceURL+"/"+
				p.organization.slug+"/settings/user)")
			return
		}
	}
	if branch == "" {
		branch = settings.BaseBranch
	}
	run := storedRun{
		Run: dispatcherapi.Run{
			ID:           newRunID(),
			Kind:         dispatcherapi.RunTask,
			State:        dispatcherapi.StateQueued,
			Project:      settings.Project,
			Prompt:       start.Prompt,
			Organization: p.organization.slug,
			StartedBy:    dispatcherapi.Person{ID: p.id, Name: p.email},
			CreatedAt:    d.now().UTC().Truncate(time.Microsecond),
			Model:        start.Model,
			Effort:       start.Effort,
		},
		organizationID: p.organization.id,
		projectID:      settings.projectID,
		repository:     settings.Repository,
		folder:         settings.Folder,
		baseBranch:     branch,
		taskList:       settings.TaskList,
		trigger:        triggerPerson,
	}
	if start.Interactive {
		run.takeOverBy = actor{kind: actorPerson, id: p.id, name: p.email}
		run.Reason = reasonQueuedToStartInATerminal(p.email)
	}
	var err error
	if start.Kind == dispatcherapi.RunEnvironment {
		run.asEnvironment(environment, p, start.Fresh)
		err = d.store.insertEnvironmentRun(run, environment.Max)
	} else {
		err = d.store.insertRun(run)
	}
	var full *poolFull
	if errors.As(err, &full) {
		writeProblem(w, http.StatusConflict, full.Error())
		return
	}
	if err != nil {
		d.serverError(w, "start a Run", err)
		return
	}
	d.wakeDispatch()
	writeJSON(w, http.StatusCreated, d.withURL(run.Run, p))
}

func (d *Dispatcher) getRun(w http.ResponseWriter, r *http.Request, p person) {
	run, err := d.store.readRun(p.organization.id, r.PathValue("id"), d.now(), true,
		r.URL.Query().Get("detail") == "1")
	if errors.Is(err, errNotFound) {
		writeProblem(w, http.StatusNotFound, "no Run "+r.PathValue("id")+" in this Organization")
		return
	}
	if err == nil {
		run.Memory, err = d.store.runMemory(run.ID)
	}
	if err != nil {
		d.serverError(w, "read a Run", err)
		return
	}
	writeJSON(w, http.StatusOK, d.withURL(run, p))
}

func (d *Dispatcher) listRuns(w http.ResponseWriter, r *http.Request, p person) {
	if query := r.URL.Query(); slices.ContainsFunc(runFilterNames, query.Has) {
		d.listRunRows(w, query, p)
		return
	}
	runs, err := d.store.runs(p.organization.id, listLimit)
	if err != nil {
		d.serverError(w, "list Runs", err)
		return
	}
	for i := range runs {
		runs[i] = d.withURL(runs[i], p)
	}
	writeJSON(w, http.StatusOK, dispatcherapi.Runs{Runs: runs})
}

func (d *Dispatcher) listActiveRuns(w http.ResponseWriter, r *http.Request, p person) {
	runs, err := d.store.activeRuns(p.organization.id, p.id, listLimit)
	if err != nil {
		d.serverError(w, "list the Active Runs", err)
		return
	}
	for i := range runs {
		runs[i] = d.withURL(runs[i], p)
	}
	writeJSON(w, http.StatusOK, dispatcherapi.Runs{Runs: runs})
}

func (d *Dispatcher) withURL(run dispatcherapi.Run, p person) dispatcherapi.Run {
	run.Organization = p.organization.slug
	run.URL = d.runURL(p, run.ID)
	if run.Detail != nil {
		run.Detail.Row.URL = run.URL
	}
	return run
}

func (d *Dispatcher) runURL(p person, id string) string {
	return d.config.SolidTraceURL + "/" + p.organization.slug + "/runs/" + id
}

func (d *Dispatcher) serverError(w http.ResponseWriter, what string, err error) {
	d.log.Error("could not "+what, "error", err)
	writeProblem(w, http.StatusInternalServerError, "the Dispatcher could not "+what)
}

func newRunID() string {
	b := make([]byte, 10)
	_, _ = rand.Read(b)
	return strings.ToLower(base32.StdEncoding.EncodeToString(b))
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeProblem(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, dispatcherapi.Problem{Error: message})
}

package wrapper

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/solidtrace/cli/agentsocket"
	"github.com/solidtrace/cli/dispatcherapi"
	"github.com/solidtrace/factory/internal/killboundary"
)

const endWait = 5 * time.Second

const dockerWait = 3 * time.Second

// stopGrace is the time that the end of a dev environment gives each
// container of the dev stack after SIGTERM, before SIGKILL: a store that
// writes its data at its stop, such as Redis, keeps it on the data disk.
// The container step, with its dockerWait, fits in the halt of a
// preemption (haltLimit).
const stopGrace = 5 * time.Second

const emptyWait = 5 * time.Second

const writeWait = time.Second

// outputWait is how long the wrapper reads the harness's output after the
// harness exits. A process that the harness started can hold the output
// open until the cgroup kill.
const outputWait = 2 * time.Second

// notificationTurnWait is how long the wrapper waits, after the agent work
// ended, for the turn that Claude Code starts by itself with the
// notification. Claude Code starts it some 20 ms after the
// background_tasks_changed event; the wait has a wide margin for a busy
// machine.
const notificationTurnWait = 10 * time.Second

type agentWait struct {
	running int
	turnBy  time.Time
}

// tasks takes the count of agent work of a background_tasks_changed event.
// A subagent that resumes for the end of its command gives a count of 0,
// then 1 again: the wait for the notification turn starts at the 0, and
// the work that runs again holds the end too.
func (w *agentWait) tasks(running int, now time.Time) {
	if running == 0 && w.running > 0 {
		w.turnBy = now.Add(notificationTurnWait)
	}
	w.running = running
}

func (w *agentWait) turnStarted() { w.turnBy = time.Time{} }

func (w *agentWait) holds() bool { return w.running > 0 || !w.turnBy.IsZero() }

func (w *agentWait) expired(now time.Time) bool {
	if w.turnBy.IsZero() || now.Before(w.turnBy) {
		return false
	}
	w.turnBy = time.Time{}
	return true
}

func CgroupName(execution string) string { return "execution-" + execution }

func Main(ctx context.Context, getenv func(string) string, environ []string, stderr io.Writer) int {
	cfg, err := loadConfig(getenv)
	if err != nil {
		fmt.Fprintln(stderr, "wrapper:", err)
		return 2
	}
	boundary, err := killboundary.Open(CgroupName(cfg.execution))
	if err != nil {
		fmt.Fprintln(stderr, "wrapper: no kill boundary, so the wrapper does not start:", err)
		return 2
	}
	runUser, err := lookupRunUser(getenv(EnvRunUser))
	if err == nil {
		err = cfg.makeDir()
	}
	if err == nil {
		err = runUser.checkDir(cfg.dir)
	}
	if err != nil {
		fmt.Fprintln(stderr, "wrapper:", err)
		boundary.Remove(emptyWait)
		return 2
	}
	var kept *keptWork
	for {
		code, next, left := execute(ctx, &cfg, boundary, runUser, environ, stderr, kept)
		if next == "" {
			return code
		}
		fmt.Fprintf(stderr, "wrapper: the take-over Execution %s starts on this machine\n", next)
		cfg.execution, kept = next, left
		if boundary, err = killboundary.Open(CgroupName(next)); err != nil {
			fmt.Fprintln(stderr, "wrapper: no kill boundary for the take-over, so it does not start:", err)
			kept.cleanUp(cfg, stderr)
			return 2
		}
	}
}

type keptWork struct {
	projectDir *os.Root
	remoteTip  any
}

func (k *keptWork) cleanUp(cfg config, log io.Writer) {
	if k.projectDir != nil {
		k.projectDir.Close()
	}
	(&execution{cfg: cfg, log: log}).cleanUp()
}

func execute(ctx context.Context, cfg *config, boundary killBoundary, runUser runUser, environ []string, stderr io.Writer,
	kept *keptWork) (int, string, *keptWork) {
	c := newClient(*cfg)
	tries := 1
	if kept != nil {
		tries = endTries
	}
	task, err := c.task(ctx, dispatcherapi.TaskRequest{RunUser: runUser.name,
		KnowsMCPServers: true, KnowsLogs: true}, tries)
	if err != nil {
		fmt.Fprintln(stderr, "wrapper:", err)
		boundary.Remove(emptyWait)
		if kept != nil {
			kept.cleanUp(*cfg, stderr)
		}
		return 1, "", nil
	}
	c.mask = newMask(task.Secrets)
	if cfg.projectName == "" {
		cfg.projectName = projectDirName(task.Repository)
	}
	notice, err := newMachineNotice(*cfg, stderr)
	if err != nil {
		fmt.Fprintln(stderr, "wrapper:", err)
		boundary.Remove(emptyWait)
		if kept != nil {
			kept.cleanUp(*cfg, stderr)
		}
		return 2, "", nil
	}
	e := newExecution(ctx, *cfg, c, task, stderr, boundary, runUser)
	defer e.memory.close()
	e.environ = environ
	e.kept = kept
	defer e.cancelWork()
	signals := make(chan os.Signal, 2)
	signal.Notify(signals, syscall.SIGTERM, syscall.SIGINT)
	defer signal.Stop(signals)
	watching, stopWatching := context.WithCancel(ctx)
	defer stopWatching()
	go e.watch(watching, notice, signals)
	go e.pollCommands(watching)
	if e.environment() {
		go e.watchEnvironment(watching, cfg.clock())
	} else {
		go e.watchLimits(watching, cfg.clock())
	}
	go e.sendEvents(watching)

	ran := make(chan dispatcherapi.ExecutionEnd, 1)
	go func() { ran <- e.run(e.working, environ) }()
	select {
	case end := <-ran:
		if e.owner.Load() == ownerEnd {
			stopWatching()
			next, err := c.end(ctx, end)
			if err != nil {
				fmt.Fprintln(stderr, "wrapper:", err)
			}
			if err != nil || e.left != nil || next == "" || !e.setupDone {
				e.uploads.close()
				e.cleanUp()
				if err != nil || e.left != nil {
					return 1, "", nil
				}
				if next == "" {
					return 0, "", nil
				}
				return 0, next, &keptWork{}
			}
			return 0, next, &keptWork{projectDir: e.uploads.root(), remoteTip: e.remoteTip.Load()}
		}
		<-e.preempted
	case <-e.preempted:
	}
	e.uploads.close()
	return e.preemptionCode(), "", nil
}

func newExecution(ctx context.Context, cfg config, c *client, task dispatcherapi.Task, log io.Writer,
	boundary killBoundary, runUser runUser) *execution {
	memory := newMemorySync(cfg, c, runUser, log)
	e := &execution{cfg: cfg, client: c, task: task, log: log, boundary: boundary, runUser: runUser,
		needsPerson: make(chan struct{}, 1), interrupts: make(chan struct{}, 1), memory: memory,
		uploads: newUploads(cfg, c, task, log, memory), inbox: newInbox(),
		clock: realClock{}, vectorWait: vectorStopWait,
		results: make(chan struct{}, 1), followed: make(chan struct{}), finished: make(chan struct{}),
		preempted: make(chan struct{}), artifactSlots: make(chan struct{}, artifactSlots),
		earlyReads: make(chan struct{}, readsBeforeWait)}
	e.saver = newWIPSaver(e)
	e.marked, e.mark = context.WithCancel(ctx)
	e.working, e.cancelWork = context.WithCancel(e.marked)
	e.preemptEnd = errNotSent
	return e
}

type killBoundary interface {
	Start(cmd *exec.Cmd) error
	Populated() (bool, error)
	Kill() error
	Remove(within time.Duration) error
	Holds(pid int) (bool, error)
}

const prCallTimeout = dispatcherapi.PRBudget + 30*time.Second

func newClient(cfg config) *client {
	direct := http.DefaultTransport.(*http.Transport).Clone()
	direct.Proxy = nil
	return &client{url: cfg.dispatcherURL, execution: cfg.execution, identityFile: cfg.identityFile,
		http:   &http.Client{Timeout: 30 * time.Second, Transport: direct},
		prHTTP: &http.Client{Timeout: prCallTimeout, Transport: direct}}
}

type execution struct {
	cfg      config
	client   *client
	task     dispatcherapi.Task
	log      io.Writer
	boundary killBoundary
	runUser  runUser

	mu              sync.Mutex
	ending          bool
	endReason       string
	endError        string
	reported        bool
	reportDelivered int
	backgroundTasks int
	populatedAtKill bool
	containerStep   string
	vector          *vector
	logsStopped     bool
	vectorWait      time.Duration
	lastOutput      atomic.Int64
	delivered       atomic.Int64
	checksMu        sync.Mutex
	checks          []dispatcherapi.CheckResult
	running         map[checkKey]int

	working       context.Context
	cancelWork    context.CancelFunc
	artifactSlots chan struct{}
	earlyReads    chan struct{}

	needsPerson       chan struct{}
	interrupts        chan struct{}
	inbox             *inbox
	uploads           *uploads
	memory            *memorySync
	stdin             io.WriteCloser
	writing           sync.Mutex
	stdinClosed       atomic.Bool
	harness           *exec.Cmd
	kill              *time.Timer
	killOnce          sync.Once
	stopping          atomic.Bool
	environ           []string
	followed          chan struct{}
	followEnd         dispatcherapi.ExecutionEnd
	results           chan struct{}
	finishOnce        sync.Once
	finished          chan struct{}
	killed            atomic.Bool
	left              error
	checkout, workDir string
	pluginDirs        []string
	startTip          string
	resumed           bool
	lostNote          string
	shellNote         string
	movedAside        string
	restoring         atomic.Bool
	prMu              sync.Mutex
	remoteTip         atomic.Value
	kept              *keptWork
	setupDone         bool
	stopTerminal      func()
	handBackDue       bool
	coreEnv           []string
	coreDir           string
	shell             atomic.Value

	preemption
}

func (e *execution) interactive() bool { return e.task.Form == dispatcherapi.FormInteractive }

func (e *execution) run(ctx context.Context, environ []string) dispatcherapi.ExecutionEnd {
	end := e.work(ctx, environ)
	e.endProcedure(context.Background())
	if !e.owner.CompareAndSwap(ownerNone, ownerEnd) {
		return end
	}
	addError := func(failed string) {
		if failed == "" {
			return
		}
		if end.Error != "" {
			end.Error += "; "
		}
		end.Error += failed
	}
	saveParent := ""
	if e.interactive() {
		var err error
		if saveParent, err = e.saveTakeOver(); err != nil {
			end.SaveFailed = true
			addError(err.Error())
		}
	}
	if !e.environment() {
		addError(e.push(environ, saveParent))
	}
	e.removeSecrets()
	e.mu.Lock()
	if e.populatedAtKill {
		end.BackgroundTasksKilled = e.backgroundTasks
	}
	end.ContainerStep = e.containerStep
	e.mu.Unlock()
	end.Memory = e.memory.problems()
	end.Saved = e.saver.saved()
	return end
}

func (e *execution) endProcedure(ctx context.Context) {
	e.finishOnce.Do(func() {
		go func() {
			defer close(e.finished)
			e.finish()
		}()
	})
	select {
	case <-e.finished:
	case <-ctx.Done():
	}
}

func (e *execution) finish() {
	e.killAll()
	e.stopContainers()
	e.stopLogs()
	err := e.boundary.Remove(emptyWait)
	if err != nil {
		e.boundary.Kill()
		err = e.boundary.Remove(emptyWait)
	}
	if err != nil {
		e.left = err
		fmt.Fprintln(e.log, "wrapper: the end procedure left processes of the Execution:", err)
	}
}

func (e *execution) killAll() {
	e.killOnce.Do(func() {
		defer e.killed.Store(true)
		populated, err := e.boundary.Populated()
		if err != nil {
			fmt.Fprintln(e.log, "wrapper: read the Execution's cgroup:", err)
		}
		if err := e.boundary.Kill(); err != nil {
			fmt.Fprintln(e.log, "wrapper: cgroup.kill:", err)
		}
		e.mu.Lock()
		e.populatedAtKill = populated
		e.mu.Unlock()
	})
}

// stopContainers is the end's container step: docker kill each running
// container, best effort, within dockerWait. The end of a dev environment
// stops each with docker stop, in stopGrace more. Containers run outside
// the Execution's cgroup, in Docker's own. With no docker program, the
// step is skipped.
func (e *execution) stopContainers() {
	step := e.containers()
	fmt.Fprintf(e.log, "wrapper: the end's container step: %s\n", step)
	e.mu.Lock()
	e.containerStep = step
	e.mu.Unlock()
}

func (e *execution) containers() string {
	if e.cfg.docker == "" {
		return "skipped: no Docker program (" + EnvDocker + " is not set)"
	}
	docker, err := exec.LookPath(e.cfg.docker)
	if err != nil {
		return "skipped: no Docker (" + e.cfg.docker + ") on the machine"
	}
	wait, end, done := dockerWait, []string{"kill"}, "killed %d containers"
	if e.environment() {
		wait += stopGrace
		end = []string{"stop", "--time", strconv.Itoa(int(stopGrace / time.Second))}
		done = "stopped %d containers (SIGTERM, then SIGKILL after " + stopGrace.String() + ")"
	}
	ctx, cancel := context.WithTimeout(context.Background(), wait)
	defer cancel()
	run := func(args ...string) (string, error) {
		cmd := exec.CommandContext(ctx, docker, args...)
		cmd.WaitDelay = 500 * time.Millisecond
		var out bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &out
		err := cmd.Run()
		if ctx.Err() != nil {
			err = fmt.Errorf("no answer in %s", wait)
		}
		return out.String(), err
	}
	out, err := run("ps", "--quiet")
	if err != nil {
		return fmt.Sprintf("failed: docker ps: %v: %s", err, lastLines(out, 5))
	}
	ids := strings.Fields(out)
	if len(ids) == 0 {
		return "no container ran"
	}
	if out, err := run(append(end, ids...)...); err != nil {
		return fmt.Sprintf("failed: docker %s: %v: %s", end[0], err, lastLines(out, 5))
	}
	return fmt.Sprintf(done, len(ids))
}

func (e *execution) work(ctx context.Context, environ []string) dispatcherapi.ExecutionEnd {
	if e.environment() {
		return e.workEnvironment(ctx, environ)
	}
	// With no account token the harness would use another login of the
	// machine, or none: the Execution ends before its setup.
	if e.task.AccountToken == "" {
		return dispatcherapi.ExecutionEnd{Reason: dispatcherapi.EndSetupFailed, Error: "the task has no account token"}
	}
	setup, harness := e.setup, e.runHarness
	if e.interactive() {
		setup, harness = e.setupTakeOver, e.runInteractive
	}
	if err := setup(ctx, environ); err != nil {
		if end, ok := e.endedEarly(); ok {
			return end
		}
		return dispatcherapi.ExecutionEnd{Reason: dispatcherapi.EndSetupFailed, Error: err.Error()}
	}
	e.setupDone = true
	e.loadRepoPlugins(ctx, environ)
	server, err := e.serveSocket(environ)
	if err != nil {
		return dispatcherapi.ExecutionEnd{Reason: dispatcherapi.EndSetupFailed, Error: err.Error()}
	}
	e.uploads.start()
	checkpointing, stopCheckpoints := context.WithCancel(e.marked)
	go e.checkpoints(checkpointing, e.cfg.clock())
	end := harness(environ)
	// A harness that exits by itself starts the end with no beginEnd. The
	// last transcript upload and the server's stop wait for no Artifact.
	e.cancelWork()
	stopCheckpoints()
	e.uploads.finish(e.marked)
	shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = server.Shutdown(shutdown)
	e.uploads.artifactTransport().CloseIdleConnections()
	return end
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

func lastLines(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

// EnvSubprocessScrub is Claude Code's subprocess environment scrub. The
// wrapper turns it off (0), last in the harness's environment, so that the
// machine's environment cannot turn it on. In the pinned Claude Code
// (2.1.354) the scrub is a hardening for untrusted users: it forces the
// permission mode to default (so headless Bash calls are refused), it
// needs bubblewrap with user namespaces, and its sandbox stops Bash from
// is there), and from reading the Docker socket. A Run must do each of
// these. The Harness contract check TestContractSubprocessEnvScrub fails
// when a new version changes this. So the boundary is: no secret of the
// wrapper's in the harness's environment, a Run's own secrets in files of
// the secrets directory, and the redaction patterns for the Claude token,
// which the run user can read in the harness's environment.
const EnvSubprocessScrub = "CLAUDE_CODE_SUBPROCESS_ENV_SCRUB"

const EnvAccountToken = "CLAUDE_CODE_OAUTH_TOKEN"

// envNoAutoUpdater turns Claude Code's auto-updater off in the harness of
// each task Run and each take-over, so that the image's pinned version
// stays. The native claude of a dev environment updates itself.
const envNoAutoUpdater = "DISABLE_AUTOUPDATER=1"

// credentialNames are the names of Claude credentials that no process of
// the wrapper gets from the machine's environment. An API key would win
// over the account's token in Claude Code, and a Run never uses API
// pricing.
var credentialNames = []string{EnvAccountToken, "ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN"}

// harnessEnv is environ with no WRAPPER_ or NOMAD_ name, no agent's
// socket, no Organization URL and no Claude credential, and the agent's
// socket at socket ("" sets none). The names of the wrapper and of the
// Runner are not the agent's: NOMAD_TOKEN is a credential when a workload
// identity has env = true. runHarness adds the account's token for the
// harness only.
func harnessEnv(environ []string, socket string) []string {
	var env []string
	for _, kv := range environ {
		name, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(name, "WRAPPER_") || strings.HasPrefix(name, "NOMAD_") || name == agentsocket.Env ||
			name == agentsocket.OrganizationURLEnv || slices.Contains(credentialNames, name) {
			continue
		}
		env = append(env, kv)
	}
	if socket != "" {
		env = append(env, agentsocket.Env+"="+socket)
	}
	return env
}

func (e *execution) serveSocket(environ []string) (*http.Server, error) {
	path := e.cfg.socket()
	_ = os.Remove(path)
	listener, err := net.Listen("unix", path)
	if err != nil {
		return nil, fmt.Errorf("serve the agent's socket: %w", err)
	}
	if err := e.runUser.share(path, 0o660); err != nil {
		listener.Close()
		return nil, err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST "+agentsocket.ReportPath, e.report)
	mux.HandleFunc("POST "+agentsocket.CheckPath, func(w http.ResponseWriter, r *http.Request) { e.check(w, r, environ) })
	mux.HandleFunc("POST "+agentsocket.PRPath, func(w http.ResponseWriter, r *http.Request) { e.pr(w, r, environ) })
	mux.HandleFunc("POST "+agentsocket.StagePath, e.relayStageCall("stage", "stage",
		"the body must be a JSON object with stage", func() any { return new(dispatcherapi.StageEvent) }))
	mux.HandleFunc("POST "+agentsocket.TicketPath, e.relayStageCall("ticket", "ticket",
		"the body must be a JSON object with ticket and event", func() any { return new(dispatcherapi.TicketEvent) }))
	mux.HandleFunc("POST "+agentsocket.StatusPath, e.relayStageCall("stages", "status", "", nil))
	e.relayArtifacts(mux)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		writeProblem(w, http.StatusNotFound, "the agent's socket has no "+r.Method+" "+r.URL.Path)
	})
	server := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go server.Serve(listener)
	return server, nil
}

func (e *execution) report(w http.ResponseWriter, r *http.Request) {
	var report dispatcherapi.Report
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&report); err != nil {
		writeProblem(w, http.StatusBadRequest, "the body must be a JSON object with outcome, summary and question")
		return
	}
	report = dispatcherapi.Report{Outcome: report.Outcome, Summary: report.Summary, Question: report.Question,
		CauseReport: report.CauseReport}
	a, ok := e.sendReport(w, r, &report)
	if !ok {
		return
	}
	e.setRunState(func(s *runState) {
		s.Reports++
		s.ReportDelivered, s.ReportDone = report.DeliveredMessages, report.Outcome == dispatcherapi.OutcomeDone
	})
	if report.Outcome == dispatcherapi.OutcomeNeedsAPerson {
		select {
		case e.needsPerson <- struct{}{}:
		default:
		}
	}
	w.Header().Set("Content-Type", "application/json")
	w.Write(a.body)
}

func (e *execution) sendReport(w http.ResponseWriter, r *http.Request, report *dispatcherapi.Report) (answer, bool) {
	ctx, stop := context.WithCancel(r.Context())
	defer stop()
	defer context.AfterFunc(e.marked, stop)()
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.isMarked() {
		writeProblem(w, http.StatusConflict, errMarked.Error()+": a report now does not count")
		return answer{}, false
	}
	if e.ending {
		writeProblem(w, http.StatusConflict, "the Execution is ending: a report now does not count")
		return answer{}, false
	}
	commit := e.addArtifacts(report)
	a, err := e.client.call(ctx, "report", report)
	if err == nil && a.status == http.StatusBadRequest && slices.ContainsFunc(report.Checks, stamped) {
		// An older Dispatcher refuses the stamp of a check with 400. The
		// same report goes again once, without the stamps. A 400 for
		// another reason comes back to the agent from the second call.
		a, err = e.client.call(ctx, "report", withoutStamps(report))
	}
	if err != nil && e.isMarked() {
		commit(false)
		writeProblem(w, http.StatusConflict, errMarked.Error()+": the report stopped")
		return answer{}, false
	}
	if err != nil {
		commit(false)
		writeProblem(w, http.StatusBadGateway, "the wrapper could not send the report: "+err.Error())
		return answer{}, false
	}
	commit(a.status/100 == 2)
	if a.status/100 != 2 {
		writeProblem(w, a.status, a.message)
		return answer{}, false
	}
	e.reported = true
	e.reportDelivered = report.DeliveredMessages
	return a, true
}

func stamped(c dispatcherapi.CheckResult) bool { return c.HeadCommit != "" || c.Clean }

func withoutStamps(report *dispatcherapi.Report) *dispatcherapi.Report {
	plain := *report
	plain.Checks = slices.Clone(report.Checks)
	for i := range plain.Checks {
		plain.Checks[i].HeadCommit, plain.Checks[i].Clean = "", false
	}
	return &plain
}

func (e *execution) owesReport() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return !e.reported || int(e.delivered.Load()) > e.reportDelivered
}

func (e *execution) pr(w http.ResponseWriter, r *http.Request, environ []string) {
	var text dispatcherapi.PRText
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&text); err != nil {
		writeProblem(w, http.StatusBadRequest, "the body must be a JSON object with title and description")
		return
	}
	text = dispatcherapi.PRText{Title: text.Title, Description: text.Description, Review: text.Review}
	ctx, stop := context.WithCancel(r.Context())
	defer stop()
	defer context.AfterFunc(e.marked, stop)()
	e.prMu.Lock()
	defer e.prMu.Unlock()
	if e.isMarked() {
		writeProblem(w, http.StatusConflict, errMarked.Error()+": the wrapper opens no PR now")
		return
	}
	e.mu.Lock()
	ending := e.ending
	e.mu.Unlock()
	if ending {
		writeProblem(w, http.StatusConflict, "the Execution is ending: the wrapper pushes the Run's branch, and opens no PR now")
		return
	}
	tip, err := e.pushForPR(ctx, environ)
	if err != nil {
		fmt.Fprintln(e.log, "wrapper: the push for a pr call:", err)
		if e.isMarked() {
			writeProblem(w, http.StatusConflict, errMarked.Error()+": the pr call stopped")
			return
		}
		writeProblem(w, http.StatusBadGateway, err.Error())
		return
	}
	if e.isMarked() {
		writeProblem(w, http.StatusConflict, errMarked.Error()+": the wrapper opens no PR now")
		return
	}
	text.HeadCommit = tip
	a, err := e.client.callPR(ctx, text)
	// Any 400 goes again with less: first without review, then also without
	// head_commit. An older Dispatcher that refuses a field then still opens
	// the PR, and keeps head_commit when it knows it. A 400 for another
	// reason (a bad title) comes back to the agent from the last call.
	if err == nil && a.status == http.StatusBadRequest && text.Review != nil {
		text.Review = nil
		a, err = e.client.callPR(ctx, text)
	}
	if err == nil && a.status == http.StatusBadRequest {
		text.HeadCommit = ""
		a, err = e.client.callPR(ctx, text)
	}
	if err != nil && e.isMarked() {
		writeProblem(w, http.StatusConflict, errMarked.Error()+": the pr call stopped")
		return
	}
	if err != nil {
		writeProblem(w, http.StatusBadGateway, "the wrapper could not send the pr call: "+err.Error())
		return
	}
	if a.status/100 != 2 {
		writeProblem(w, a.status, a.message)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Write(a.body)
}

func writeProblem(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(dispatcherapi.Problem{Error: message})
}

func (e *execution) headless() []string {
	args := []string{"-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose",
		"--replay-user-messages", "--permission-mode", "bypassPermissions", "--disallowedTools", "AskUserQuestion",
		"--settings", e.cfg.harnessSettings()}
	if e.hasMCP() {
		args = append(args, "--mcp-config", e.cfg.mcpConfig())
	}
	args = append(append(args, e.pluginArgs()...), e.runArgs()...)
	if e.resumed {
		return append(args, "--resume", e.task.SessionID)
	}
	return append(args, "--session-id", e.task.SessionID)
}

func (e *execution) runArgs() []string {
	args := []string{"--append-system-prompt", dispatcherapi.CommandsNote(e.task.TaskList)}
	if e.task.Model != "" {
		args = append(args, "--model", e.task.Model)
	}
	if e.task.Effort != "" {
		args = append(args, "--effort", e.task.Effort)
	}
	return args
}

func (e *execution) runHarness(environ []string) dispatcherapi.ExecutionEnd {
	cmd := exec.Command(e.cfg.harness, e.headless()...)
	cmd.Dir = e.workDir
	cmd.Env = append(append(append(append(e.gitEnv(environ, e.cfg.socket()), e.uploads.claudeEnv(e.cfg)...), e.mcpEnv()...),
		e.pluginEnv()...),
		EnvRunState+"="+e.cfg.runState(),
		EnvAccountToken+"="+e.task.AccountToken,
		envNoAutoUpdater,
		EnvSubprocessScrub+"=0")
	e.runUser.start(cmd)
	cmd.Stderr = e.log
	failed := func(err error) dispatcherapi.ExecutionEnd {
		return dispatcherapi.ExecutionEnd{Reason: dispatcherapi.EndSetupFailed, Error: "start the harness: " + err.Error()}
	}
	if err := e.installStopHook(); err != nil {
		return failed(err)
	}
	// A pipe of the wrapper's own, not cmd.StdinPipe: the end sets a write
	// deadline on it.
	in, stdin, err := os.Pipe()
	if err != nil {
		return failed(err)
	}
	cmd.Stdin = in
	// A pipe of the wrapper's own, not cmd.StdoutPipe: the wrapper waits
	// for the harness's exit while it reads the output.
	stdout, w, err := os.Pipe()
	if err != nil {
		return failed(err)
	}
	defer stdout.Close()
	cmd.Stdout = w
	e.mu.Lock()
	if e.isMarked() {
		e.mu.Unlock()
		w.Close()
		in.Close()
		stdin.Close()
		return failed(errMarked)
	}
	if e.ending {
		e.mu.Unlock()
		w.Close()
		in.Close()
		stdin.Close()
		end, _ := e.endedEarly()
		return end
	}
	err = e.boundary.Start(cmd)
	w.Close()
	in.Close()
	if err == nil {
		e.harness, e.stdin = cmd, stdin
		e.lastOutput.Store(e.cfg.clock().UnixNano())
		e.restoring.Store(false)
	}
	e.mu.Unlock()
	if err != nil {
		stdin.Close()
		return failed(err)
	}
	exited := make(chan struct{})
	go func() {
		cmd.Wait()
		close(exited)
	}()
	return e.follow(stdout, exited)
}

func (e *execution) follow(stdout *os.File, exited <-chan struct{}) dispatcherapi.ExecutionEnd {
	taskUUID := e.task.MessageID
	text := e.task.Prompt
	if e.lostNote != "" {
		text = e.lostNote
		if !e.resumed {
			text = e.task.Prompt + "\n\n" + e.lostNote
		}
	}
	message, _ := json.Marshal(map[string]any{"type": "user", "uuid": taskUUID, "session_id": "",
		"parent_tool_use_id": nil, "message": map[string]any{"role": "user", "content": text}})
	if _, ending := e.endedEarly(); !ending && (!e.resumed || len(e.task.Messages) == 0 || e.lostNote != "") {
		if err := e.writeTask(message); err != nil {
			fmt.Fprintln(e.log, "wrapper: write the task:", err)
		}
	}
	for _, m := range e.task.Messages {
		e.takeMessage(m, 0)
	}
	e.openInbox()
	events := make(chan map[string]any)
	go func() {
		defer close(events)
		scanner := bufio.NewScanner(stdout)
		scanner.Buffer(make([]byte, 1<<20), 64<<20)
		for scanner.Scan() {
			var ev map[string]any
			if json.Unmarshal(scanner.Bytes(), &ev) == nil {
				events <- ev
			}
		}
		io.Copy(io.Discard, stdout)
	}()
	var delivered *time.Time
	var stopReading *time.Timer
	var pending string
	var giveBackAt time.Time
	var comparing bool
	var wait agentWait
	compareDone := make(chan compared, 1)
	var interruptBy time.Time
	var limit usageLimit
	// Claude Code sends an init event at each turn, and again after a
	// resume: the Run records only the first one of the Execution.
	var loadedSent bool
	var harnessCallBeforeEnd sync.WaitGroup
	tick := time.NewTicker(e.cfg.limitEvery)
	defer tick.Stop()
	tryEnd := func() {
		if pending == "" || comparing || (wait.holds() && e.owesReport()) {
			return
		}
		n, seen := e.undelivered()
		if n > 0 {
			if giveBackAt.IsZero() {
				giveBackAt = e.cfg.clock().Add(giveBackWait)
			}
			return
		}
		giveBackAt = time.Time{}
		comparing = true
		go e.compareEnd(context.Background(), seen, compareDone)
	}
	newTurn := func(message bool) {
		if !message {
			wait.turnStarted()
		}
		if pending != "" && (message || !comparing) {
			pending, giveBackAt = "", time.Time{}
		}
	}
	interruptDone := func(why string) {
		interruptBy = time.Time{}
		if e.releaseHeld() == 0 {
			e.startEnd(dispatcherapi.EndInterrupted, why)
			return
		}
		tryEnd()
	}
	for open, exit := true, exited; open; {
		select {
		case <-e.interrupts:
			switch {
			case !e.inbox.holds():
			case pending != "":
				interruptDone("")
			case interruptBy.IsZero():
				interruptBy = e.cfg.clock().Add(interruptWait)
				e.writeInterrupt()
			}
		case <-tick.C:
			if !interruptBy.IsZero() && !e.cfg.clock().Before(interruptBy) {
				interruptDone(fmt.Sprintf("the harness gave no result in %s after the interrupt", interruptWait))
			}
			if !giveBackAt.IsZero() && !e.cfg.clock().Before(giveBackAt) && pending != "" {
				giveBackAt = time.Time{}
				e.startEnd(pending, "")
			}
			if wait.expired(e.cfg.clock()) {
				tryEnd()
			}
		case c := <-compareDone:
			comparing = false
			switch {
			case c.err != nil:
				fmt.Fprintln(e.log, "wrapper: the compare-and-end call failed, so the Execution ends:", c.err)
				if pending != "" {
					e.startEnd(pending, "")
				}
			case c.answer.Agreed:
				if pending != "" {
					e.startEnd(pending, "")
				}
			default:
				for _, cmd := range c.answer.Commands {
					switch {
					case cmd.Kind == dispatcherapi.CommandInterrupt:
						e.takeInterrupt(cmd)
					case cmd.Message != nil:
						e.takeMessage(*cmd.Message, cmd.Seq)
					}
				}
				tryEnd()
			}
		case <-exit:
			exit = nil
			e.killAll()
			stopReading = time.AfterFunc(outputWait, func() { stdout.Close() })
		case ev, ok := <-events:
			if !ok {
				open = false
				break
			}
			e.lastOutput.Store(e.cfg.clock().UnixNano())
			switch {
			case ev["type"] == "user" && ev["isSynthetic"] == true:
			case ev["type"] == "user" && ev["isReplay"] == true && ev["uuid"] == taskUUID:
				if delivered == nil {
					now := time.Now().UTC()
					delivered = &now
					e.countDelivered()
				}
			case ev["type"] == "user" && ev["isReplay"] == true:
				id, _ := ev["uuid"].(string)
				if e.echo(id) {
					newTurn(true)
				}
			case ev["type"] == "system" && ev["subtype"] == "background_tasks_changed":
				tasks, _ := ev["tasks"].([]any)
				work := countAgentWork(tasks)
				wait.tasks(work, e.cfg.clock())
				e.mu.Lock()
				e.backgroundTasks = len(tasks)
				e.mu.Unlock()
				e.setRunState(func(s *runState) { s.BackgroundTasks, s.AgentWork = len(tasks), work })
			case ev["type"] == "system" && ev["subtype"] == "init" && offers(ev, "AskUserQuestion"):
				e.startEnd(dispatcherapi.EndSetupFailed, "the harness offers AskUserQuestion, which no person answers in a Run")
			case ev["type"] == "system" && ev["subtype"] == "init":
				if !loadedSent {
					loadedSent = true
					loaded := e.harnessLoaded(ev)
					harnessCallBeforeEnd.Go(func() { e.sendHarnessLoaded(loaded) })
				}
				newTurn(false)
			case ev["type"] == "rate_limit_event" || (ev["type"] == "assistant" && ev["error"] != nil):
				limit.event(ev)
			case ev["type"] == "result" && e.isMarked():
				select {
				case e.results <- struct{}{}:
				default:
				}
			case ev["type"] == "result" && limit.result(ev):
				e.setRunState(func(s *runState) { s.Turn++ })
				e.startEnd(dispatcherapi.EndUsageLimit, "")
			case ev["type"] == "result":
				e.setRunState(func(s *runState) { s.Turn++ })
				e.mu.Lock()
				reported := e.reported
				e.mu.Unlock()
				pending = dispatcherapi.EndNoReport
				if reported {
					pending = dispatcherapi.EndReported
				}
				if !interruptBy.IsZero() {
					// The result of the wrapper's own interrupt
					// (error_during_execution) is not a failure.
					interruptDone("")
					break
				}
				tryEnd()
			}
		case <-e.needsPerson:
			if n, _ := e.undelivered(); n == 0 && !e.isMarked() {
				e.startEnd(dispatcherapi.EndReported, "")
			}
		}
	}
	if stopReading != nil {
		stopReading.Stop()
	}
	<-exited
	e.killAll()
	e.mu.Lock()
	if e.kill != nil {
		e.kill.Stop()
	}
	if !e.ending {
		e.ending, e.endReason = true, dispatcherapi.EndHarnessExited
	}
	reason, why := e.endReason, e.endError
	e.mu.Unlock()
	code := e.harness.ProcessState.ExitCode()
	e.followEnd = dispatcherapi.ExecutionEnd{Reason: reason, Error: why, ExitCode: &code, TaskDeliveredAt: delivered,
		Messages: e.messageStates()}
	if reason == dispatcherapi.EndUsageLimit {
		e.followEnd.UsageLimitResetsAt = limit.resetsAt
	}
	harnessCallBeforeEnd.Wait()
	close(e.followed)
	return e.followEnd
}

func (e *execution) startEnd(reason, why string) { e.beginEnd(reason, why, false) }

func (e *execution) beginEnd(reason, why string, interrupt bool) {
	e.beginEndWithin(reason, why, interrupt, endWait)
}

func (e *execution) beginEndWithin(reason, why string, interrupt bool, wait time.Duration) {
	e.mu.Lock()
	if e.ending {
		e.mu.Unlock()
		return
	}
	e.ending, e.endReason, e.endError = true, reason, why
	if e.cancelWork != nil {
		e.cancelWork()
	}
	stdin, stopTerminal := e.stdin, e.stopTerminal
	if stdin != nil || stopTerminal != nil {
		e.kill = time.AfterFunc(wait, e.killAll)
	}
	e.mu.Unlock()
	if stopTerminal != nil {
		go stopTerminal()
		return
	}
	if stdin == nil {
		return
	}
	if interrupt {
		if err := e.interrupt(); err != nil {
			fmt.Fprintln(e.log, "wrapper: write the interrupt:", err)
		}
	}
	e.closeStdin()
}

func interruptRequest() []byte {
	b, _ := json.Marshal(map[string]any{"type": "control_request", "request_id": newUUID(),
		"request": map[string]any{"subtype": "interrupt"}})
	return b
}

func (e *execution) interrupt() error {
	if d, ok := e.stdin.(interface{ SetWriteDeadline(time.Time) error }); ok {
		if err := d.SetWriteDeadline(time.Now().Add(writeWait)); err != nil {
			return err
		}
	}
	return e.writeStdin(interruptRequest(), nil)
}

func (e *execution) writeTask(line []byte) error { return e.writeStdin(line, e.isMarked) }

func (e *execution) writeStdin(line []byte, refuse func() bool) error {
	if err := e.mayWrite(refuse); err != nil {
		return err
	}
	e.writing.Lock()
	defer e.writing.Unlock()
	return e.writeStdinLocked(line, refuse)
}

func (e *execution) writeStdinLocked(line []byte, refuse func() bool) error {
	if err := e.mayWrite(refuse); err != nil {
		return err
	}
	_, err := e.stdin.Write(append(line, '\n'))
	return err
}

func (e *execution) mayWrite(refuse func() bool) error {
	switch {
	case e.stdinClosed.Load():
		return errors.New("stdin is closed")
	case refuse != nil && refuse():
		return errMarked
	}
	return nil
}

func (e *execution) closeStdin() {
	if e.stdinClosed.CompareAndSwap(false, true) {
		e.stdin.Close()
	}
}

func (e *execution) endedEarly() (dispatcherapi.ExecutionEnd, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return dispatcherapi.ExecutionEnd{Reason: e.endReason, Error: e.endError}, e.ending
}

// countAgentWork is the count of the background tasks of a
// background_tasks_changed event that are agent work: the subagents that
// run (task_type local_agent). A command is not agent work, also when a
// subagent started it (parent_task_id): it can run after its subagent
// ended, as a dev server does, and no turn waits for it.
func countAgentWork(tasks []any) int {
	n := 0
	for _, t := range tasks {
		if task, _ := t.(map[string]any); task["task_type"] == "local_agent" {
			n++
		}
	}
	return n
}

func offers(init map[string]any, tool string) bool {
	tools, _ := init["tools"].([]any)
	for _, t := range tools {
		if t == tool {
			return true
		}
	}
	return false
}

func newUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}

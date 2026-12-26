// Package dispatcherapi is the client of the Dispatcher's private API, at
// /api/v1 on the private listener, and the shapes of its requests and
// answers. Each call sends the sign-in's access token; a 401 gets one refresh of
// the token and one more try.
package dispatcherapi

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/solidtrace/cli/agenttask"
)

// Path is where the API is under the Dispatcher's URL.
const Path = "/api/v1"

// Run states.
const (
	StateQueued          = "queued"
	StateRunning         = "running"
	StateWaitingOnPerson = "waiting_on_person"
	StateDone            = "done"
	StateFailed          = "failed"
	// StateStopped is a Run that a person, or the Dispatcher's backstop,
	// stopped. A message continues it.
	StateStopped = "stopped"
	// StateWaitingOnAccountLimit is a Run whose account reached its usage
	// limit when no other account was free (or with the operator's wait
	// setting). It continues when an account is free again, or when a
	// person switches its account. A message waits on the Run until it
	// continues.
	StateWaitingOnAccountLimit = "waiting_on_account_limit"
	// StateTakenOver is a Run whose Execution a person works in. A message waits on the Run, in its events, and is not
	// typed into the terminal.
	StateTakenOver = "taken_over"
)

// ReasonTakeOverNoReport is the reason of a Run that waits on a person
// because its take-over ended with no report.
const ReasonTakeOverNoReport = "take-over ended with no report"

// MachineLost is the reason of a lost machine that the Runner reports:
// the machine went with no notice to the wrapper. With EndPreempted and
// EndMachineStopped, it restarts the Run.
const MachineLost = "machine lost"

// MaxLostInARow is how many lost machines in a row restart a Run. The
// next one fails it with ReasonLostTooOften.
const MaxLostInARow = 3

// ReasonLostTooOften is the reason of a Run that failed because its
// machine was lost MaxLostInARow+1 times in a row.
const ReasonLostTooOften = "machine lost 4 times in a row"

// Execution forms (Execution.Form, Task.Form).
const (
	// FormHeadless is the headless form (claude -p with stream-json): the
	// form of each Execution that is not a take-over.
	FormHeadless = "headless"
	// FormInteractive is the interactive form of a take-over: the harness
	// in a terminal where a person attaches.
	FormInteractive = "interactive"
)

// The outcomes of a Run's PR (Run.PROutcome). A PR that the forge closed
// in place of another one (superseded) is declined.
const (
	PRMerged   = "merged"
	PRDeclined = "declined"
)

// Person is who started a Run or saved a value: the SolidTrace user of
// the token. A Run that a schedule, a sender or a tracker ticket started has it as its
// starter, with Kind ActorSchedule, ActorSender or ActorTracker. A tracker
// starter is the tracker user who set the ready status.
type Person struct {
	// Kind is "" for a person, ActorSchedule, ActorSender or ActorTracker.
	Kind string `json:"kind,omitempty"`
	ID   string `json:"id"`
	Name string `json:"name"`
}

// ActorSchedule is the kind of a Run's starter that is a schedule.
const ActorSchedule = "schedule"

// ActorSender is the kind of a Run's starter that is a sender of the
// generic webhook.
const ActorSender = "sender"

// TextSHA256 is the hex SHA-256 of a message's text, which the message
// events carry (message.sha256): the Agent session page can match a
// person message to its event by it when the uuid is not in the record.
func TextSHA256(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

// CommandsNote is the factory's commands that the agent uses in each Run,
// from the CLI, a ticket, a schedule or a webhook. The wrapper appends it to
// the system prompt (--append-system-prompt) of each harness that it
// starts, headless, take-over or resume, so that the first message is the
// Run's prompt as it is, and a slash command at its start runs as a
// person's. With taskList (the Run's Task.TaskList), it also has the
// instruction to keep the Agent tasks. A wrapper from before v0.33.0 put
// the note, then "The task:", at the start of the first message:
// EventStore still reads that form (runTask).
func CommandsNote(taskList bool) string {
	note := "You work in a SolidTrace factory Run. Use these commands:\n" +
		"- 'solidtrace check' runs the checks of the repository's factory file; 'solidtrace check COMMAND' runs " +
		"COMMAND as a check. Each check goes in the Run's artifacts.\n" +
		"- 'solidtrace pr --title TEXT --description TEXT' pushes the commits of the Run's branch and opens its PR; " +
		"a later call changes the title or the description. Commit your changes first. Open the PR only in this way.\n" +
		"- 'solidtrace report --outcome done|needs-a-person|failed --summary TEXT' reports the end of your work. " +
		"With needs-a-person, also give --question TEXT.\n\n"
	if taskList {
		note += agenttask.Instruction + "\n"
	}
	return note + "The first user message is the Run's task.\n"
}

// ActorTracker is the kind of a Run's starter that is a tracker user.
const ActorTracker = "tracker"

// RunKind is the kind of a Run (Run.Kind).
type RunKind string

const (
	// RunTask is a Run that an agent works on: a prompt, a report and a
	// PR. Each Run from before the dev environments is a task Run.
	RunTask RunKind = "task"
	// RunEnvironment is a dev environment: a person's shell on a new VM
	// of an environment machine kind, with no prompt, no agent and no PR.
	// Only a person starts one.
	RunEnvironment RunKind = "environment"
)

// Run is one unit of work, from its trigger to its PR outcome.
type Run struct {
	ID    string `json:"id"`
	State string `json:"state"`
	// Kind is RunTask or RunEnvironment ("" from a Dispatcher from
	// before the dev environments: RunTask).
	Kind RunKind `json:"kind,omitempty"`
	// MachineKind is the machine kind that the person selected for a dev
	// environment ("" for a task Run: its factory file names its kind).
	MachineKind string `json:"machine_kind,omitempty"`
	// BaseBranch is the branch that the Run's branch starts from ("" is
	// the repository's default branch).
	BaseBranch string `json:"base_branch,omitempty"`
	// Model and Effort are the person's choice at the start ("" is no
	// choice: the factory file's value applies).
	Model  string `json:"model,omitempty"`
	Effort string `json:"effort,omitempty"`
	// Project is the Project whose Factory settings the Run uses.
	Project string `json:"project"`
	Prompt  string `json:"prompt"`
	// Title is the Run's title: the title that its trigger gave, else the
	// first line of its prompt.
	Title string `json:"title"`
	// Link is the link that the Run's trigger gave, such as the page of
	// its ticket ("" is none).
	Link string `json:"link,omitempty"`
	// Attributes are the strings that the Run's trigger gave.
	Attributes map[string]string `json:"attributes,omitempty"`
	// Organization is the slug of the Run's Organization.
	Organization string `json:"organization"`
	StartedBy    Person `json:"started_by"`
	// ScheduledBy is the member who made the schedule that started the
	// Run (nil for another trigger).
	ScheduledBy *Person   `json:"scheduled_by,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
	// Reason says why the Run is in its state: for failed, the summary of
	// the agent's report or the wrapper's reason, such as "the harness
	// exited".
	Reason string `json:"reason,omitempty"`
	// Question is the question of a report of needs a person.
	Question string `json:"question,omitempty"`
	// Summary is the summary of the report that set the state.
	Summary string `json:"summary,omitempty"`
	// Executions are the Run's Executions, oldest first.
	Executions []Execution `json:"executions,omitempty"`
	// StartSteps are the steps of the Run's current start in a terminal
	// (a dev environment, a take-over, or a start in a terminal), in
	// order. None for a Run that runs headless. An ended Run gives the
	// steps of its last start only when that start ended before shell
	// ready, so that the CLI shows the step that failed.
	StartSteps []RunStep `json:"start_steps,omitempty"`
	// PRURL is the link of the Run's PR, from the agent's first pr call
	// ("" when the Run has no PR).
	PRURL string `json:"pr_url,omitempty"`
	// Flags are the flags of a done Run: FlagNoArtifacts, FlagNoPR, in
	// this order, or FlagCauseReport alone (none for another state).
	Flags []string `json:"flags,omitempty"`
	// PROutcome is PRMerged or PRDeclined when the Run's PR is closed (""
	// while it is open, or when the Run has no PR).
	PROutcome string `json:"pr_outcome,omitempty"`
	// ClosedAt is when the Run was closed (nil while it is not closed). A
	// Closed Run cannot continue, and keeps its last State.
	ClosedAt *time.Time `json:"closed_at,omitempty"`
	// Memory are the versions of the Factory memory that the Run wrote,
	// oldest first, with no text. Only the read of one Run gives them.
	Memory []MemoryVersion `json:"memory,omitempty"`
	// Stage is the Run stage (RunStageCriteria to RunStagePR). Only the
	// read of one Run gives it, and the fields below, in the same snapshot
	// as the Executions. None of them is in the JSON of a Run with no
	// stage records, except Active.
	Stage string `json:"stage,omitempty"`
	// Tickets are the Run's Build tickets, in the order of their add, each
	// with its LastCheck.
	Tickets []BuildTicket `json:"tickets,omitempty"`
	// NotApplied are the last 200 changes that the Dispatcher did not
	// apply, oldest first.
	NotApplied []StageChange `json:"not_applied,omitempty"`
	// WouldRefuse are the last 20 would-refuse rows, oldest first.
	WouldRefuse []WouldRefuse `json:"would_refuse,omitempty"`
	// HeadCommit is the head commit of the board: the head commit of the
	// newest check or would-refuse row of the Run.
	HeadCommit string `json:"head_commit,omitempty"`
	// Subagents are the subagents that the Run's agent started, oldest
	// first.
	Subagents []Subagent `json:"subagents,omitempty"`
	// Active is true while the Run is an Active Run (as the glossary says,
	// with a Run that a person took over).
	Active bool `json:"active,omitempty"`
	// DataDisk is the data disk of a dev environment's last VM (nil for a
	// task Run, and before the create of its first VM).
	DataDisk *DataDisk `json:"data_disk,omitempty"`
	// URL is the Run's page in Console.
	URL string `json:"url"`
	// Detail is only in the answer to GetDetail. An answer to GetDetail
	// without it is from a Dispatcher from before the detail.
	Detail *RunDetail `json:"detail,omitempty"`
}

// DataDisk is the persistent disk of a person's dev environments of one
// Project, base branch and machine kind: the workspace, the home and the
// Docker data.
type DataDisk struct {
	Name string `json:"name"`
	// Run is the Run that made the disk.
	Run string `json:"run"`
	// New is true when this Run made the disk, and false when it reused
	// the disk of an earlier Run.
	New bool `json:"new"`
	// Used is true when a VM used the disk. A disk that no VM used holds
	// no data, and no dev environment gets it.
	Used bool `json:"used"`
	// Next is true when the next dev environment of the same person,
	// Project, base branch and machine kind gets the disk now.
	Next bool `json:"next"`
	// DeletesAt is when the Dispatcher deletes the disk, while no VM has
	// it (nil while a VM has it). A disk that no VM used is deleted soon
	// after the delete of its VM.
	DeletesAt *time.Time `json:"deletes_at,omitempty"`
	// DeletedAt is when the Dispatcher deleted the disk (nil before).
	DeletedAt *time.Time `json:"deleted_at,omitempty"`
}

// The flags of a done Run.
const (
	// FlagNoArtifacts: no check of the last report passed.
	FlagNoArtifacts = "no artifacts"
	// FlagNoPR: the Run pushed no branch, or has no open PR.
	FlagNoPR = "No PR"
	// FlagCauseReport: an Issue or a Monitor Run that is done with a
	// cause report and no PR.
	FlagCauseReport = "Cause report"
)

// The markers of the Evidence block in a PR's description. After each
// report, the Dispatcher writes the block between them, and keeps the
// text outside them.
const (
	EvidenceStart = "<!-- solidtrace:evidence -->"
	EvidenceEnd   = "<!-- /solidtrace:evidence -->"
)

// PRText is the agent's 'solidtrace pr' call: the title and the
// description of the Run's PR. The first call opens the PR from the
// Run's branch to its base branch, and needs a title. A later call
// updates the same PR; an empty field stays as it is. The agent sends it
// to the wrapper on the agent's socket; the wrapper pushes the Run's
// branch, then sends the call to the Dispatcher for its own Execution.
type PRText struct {
	Title       string `json:"title,omitempty"`
	Description string `json:"description,omitempty"`
	// HeadCommit is the commit that the wrapper pushed. Only the wrapper
	// sets it: the wrapper drops what the agent sends in it.
	HeadCommit string `json:"head_commit,omitempty"`
	// Review is what the PR gate needs of the Review record (nil: the
	// call came with no record).
	Review *ReviewFacts `json:"review,omitempty"`
}

// ReviewFacts is what the PR gate needs of a Review record.
type ReviewFacts struct {
	// HeadCommit is the head of the record, "" when it has none.
	HeadCommit string `json:"head_commit"`
	// Runs is the number of its review runs that were not skipped.
	Runs int `json:"runs"`
	// Undecided are the findings that are open and whose last decision is not
	// ask.
	Undecided []UndecidedFinding `json:"undecided"`
}

// UndecidedFinding is one entry of ReviewFacts.Undecided.
type UndecidedFinding struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

// PRBudget is the most time that the Dispatcher gives the forge for a
// pr call (a forge call has 30 seconds). The wrapper waits longer than
// this for the Dispatcher's answer.
const PRBudget = 60 * time.Second

// PR is the answer to a pr call: the Run's PR.
type PR struct {
	ID  int    `json:"id"`
	URL string `json:"url"`
	// Opened is true when this call opened the PR, and false when it
	// updated it.
	Opened bool `json:"opened"`
}

// Execution states.
const (
	// ExecutionDispatched is an Execution that the Runner has, whose
	// wrapper did not take its task yet.
	ExecutionDispatched = "dispatched"
	// ExecutionRunning is an Execution whose wrapper took its task.
	ExecutionRunning = "running"
	ExecutionEnded   = "ended"
)

// Execution is one time that a Run works on a machine.
type Execution struct {
	ID           string     `json:"id"`
	State        string     `json:"state"`
	DispatchedAt time.Time  `json:"dispatched_at"`
	StartedAt    *time.Time `json:"started_at,omitempty"`
	EndedAt      *time.Time `json:"ended_at,omitempty"`
	// TaskDeliveredAt is when the harness's replay echo of the task came,
	// with the wrapper's uuid: the proof that the agent got the task.
	TaskDeliveredAt *time.Time `json:"task_delivered_at,omitempty"`
	// EndReason is why the Execution ended: an End reason of the wrapper,
	// or what the Runner saw.
	EndReason string `json:"end_reason,omitempty"`
	// ExitCode is the harness's exit code, when the harness ran. It never
	// sets the outcome.
	ExitCode *int `json:"exit_code,omitempty"`
	// Account is the name of the subscription account that the Execution
	// got.
	Account string `json:"account,omitempty"`
	// BackgroundTasksKilled is the count of the agent's background tasks
	// that still ran at the end, and that the end killed.
	BackgroundTasksKilled int `json:"background_tasks_killed,omitempty"`
	// Form is FormHeadless or FormInteractive (a take-over).
	Form string `json:"form,omitempty"`
	// VM is the machine that the Execution runs on, as its Runner names
	// it, and Attach the command that attaches a person to the terminal
	// of a take-over or of a dev environment on it. The Dispatcher makes
	// it, Shell (a login shell as the run user), RootShell (sudo -i, for a
	// person with general sudo on the VM) and HerdrVia (the --via of `hc
	// machine add`) from its VM-ssh setting. Terminal is the hc terminal
	// that Attach attaches to (TerminalTakeOver or TerminalShell). A
	// Dispatcher sets it only for an Attach that it made from its own
	// setting: an older Dispatcher gives the command that its wrapper
	// sent, and no Terminal, and the CLI does not run that command.
	VM        string `json:"vm,omitempty"`
	Attach    string `json:"attach,omitempty"`
	Shell     string `json:"shell,omitempty"`
	RootShell string `json:"root_shell,omitempty"`
	HerdrVia  string `json:"herdr_via,omitempty"`
	Terminal  string `json:"terminal,omitempty"`
	// TakenOverBy is the person who took the Run over, for an Execution
	// in the interactive form.
	TakenOverBy *Person `json:"taken_over_by,omitempty"`
	// ReadyAt is when the terminal of a take-over or of a dev
	// environment's Execution was ready for a person to attach
	// (StepReady). nil: not yet, or a headless Execution.
	ReadyAt *time.Time `json:"ready_at,omitempty"`
	// ClonedAt and SetupAt are when the wrapper of a dev environment's
	// Execution reported StepCloned and StepSetup.
	ClonedAt *time.Time `json:"cloned_at,omitempty"`
	SetupAt  *time.Time `json:"setup_at,omitempty"`
	// MachineLost is why the Dispatcher took the Execution's machine as
	// lost ("": it did not).
	MachineLost string `json:"machine_lost,omitempty"`
	// LogsProject is the slug of the Project that gets the Execution's Run
	// Logs ("": the Execution sends none).
	LogsProject string `json:"logs_project,omitempty"`
}

// Report outcomes.
const (
	OutcomeDone         = "done"
	OutcomeNeedsAPerson = "needs_a_person"
	OutcomeFailed       = "failed"
)

// Report is what the agent reports with 'solidtrace report'. The agent
// sends it to the wrapper on the agent's socket, and the wrapper sends it
// to the Dispatcher for its own Execution.
type Report struct {
	Outcome string `json:"outcome"`
	Summary string `json:"summary"`
	// Question is what the agent asks a person (needs a person only).
	Question string `json:"question,omitempty"`
	// CauseReport is the cause that an Issue or a Monitor Run found (done
	// only): what causes the problem, and what proves it.
	CauseReport string `json:"cause_report,omitempty"`
	// Checks, Artifacts and DeliveredMessages are the wrapper's: it drops
	// what the agent sends in them. Checks are the checks that the
	// wrapper ran in this Execution (the last result of each command).
	Checks []CheckResult `json:"checks,omitempty"`
	// Artifacts are the paths of the files under artifacts/ in the Agent
	// session directory, such as artifacts/report.md.
	Artifacts []string `json:"artifacts,omitempty"`
	// DeliveredMessages is the count of the wrapper's messages that the
	// harness echoed (the proof of delivery) in this Execution.
	DeliveredMessages int `json:"delivered_messages"`
}

// CheckRun is the agent's 'solidtrace check' call. With no Command, the
// wrapper runs each named check of the factory file.
type CheckRun struct {
	Command string `json:"command,omitempty"`
}

// MaxCheckLines is the most lines of output that a check keeps: the
// last ones.
const MaxCheckLines = 100

// MaxCheckOutput is the most bytes of output that a check keeps: the
// last ones.
const MaxCheckOutput = 16 << 10

// MaxChecks is the most checks that an Execution records.
const MaxChecks = 20

// MaxArtifacts is the most artifact paths that a report names.
const MaxArtifacts = 200

// MaxCheckText is the longest command, and the longest name, of a check
// that a report keeps.
const MaxCheckText = 64 << 10

// MaxArtifactPath is the longest artifact path that a report keeps.
const MaxArtifactPath = 1024

// MaxChecksJSON is the most bytes that the checks of a report take in
// JSON.
const MaxChecksJSON = 512 << 10

// CheckResult is the record of one check that the wrapper ran: the
// command, its exit status, its time and the last lines of its output.
type CheckResult struct {
	// Name is the factory file's name of the check ("" for a command
	// that the agent gave).
	Name       string    `json:"name,omitempty"`
	Command    string    `json:"command"`
	ExitStatus int       `json:"exit_status"`
	Passed     bool      `json:"passed"`
	StartedAt  time.Time `json:"started_at"`
	DurationMS int64     `json:"duration_ms"`
	// Output is the last MaxCheckLines lines of stdout and stderr
	// together, at most MaxCheckOutput bytes.
	Output string `json:"output"`
	// HeadCommit is the commit that the check's work tree had when the
	// check started ("" is a check with no stamp: an older wrapper, or
	// git failed).
	HeadCommit string `json:"head_commit,omitempty"`
	// Clean is true when the work tree had no change and no untracked
	// file when the check started.
	Clean bool `json:"clean,omitempty"`
}

// CheckAnswer is the answer to a check call: the checks that it ran.
type CheckAnswer struct {
	Checks []CheckResult `json:"checks"`
}

// Task is the Dispatcher's answer to the wrapper's task and secrets call.
type Task struct {
	RunID       string `json:"run_id"`
	ExecutionID string `json:"execution_id"`
	Prompt      string `json:"prompt"`
	// MessageID is the uuid that the wrapper gives the prompt when it
	// writes it to the harness (see TaskMessageID).
	MessageID string `json:"message_id,omitempty"`
	// Repository is host/workspace/name.
	Repository string `json:"repository"`
	// CloneURL is the HTTPS URL that git clones from. It holds no token.
	CloneURL string `json:"clone_url"`
	// BaseBranch is the branch that the Run's branch starts from ("" is
	// the repository's default branch).
	BaseBranch string `json:"base_branch"`
	// Branch is the Run's branch: agent/<run id> (RunBranch) for a task
	// Run, and dev/<name> for a dev environment, with <name> from the
	// starter's email (agent/<run id> when the email gives no name). When
	// the branch is on the remote, the wrapper checks it out; else it makes
	// it from BaseBranch, with origin/<branch> as its upstream.
	Branch string `json:"branch"`
	// GitURL is the base of the forge's HTTPS clone URLs. The wrapper
	// rewrites git over ssh to it, for submodules and private gems too.
	// The ssh hosts are the repository's host and ssh.<host>.
	GitURL string `json:"git_url"`
	// ForgeUsername and ForgeToken are what the git credential helper
	// gives git. A dev environment gets the token of the person who
	// started it (the person's own forge token), with no fallback: with
	// none, it does not start. A task Run gets the token of the Project's
	// connection ("": the Project names no connection).
	ForgeUsername string `json:"forge_username"`
	ForgeToken    string `json:"forge_token"`
	// Committer is the git identity of the commits in the checkout and of
	// the WIP save: the person who started a dev environment. nil is the
	// factory's own identity.
	Committer *Committer `json:"committer,omitempty"`
	// AccountToken is the token of the subscription account that the
	// Execution got (from 'claude setup-token'). Only the harness gets it,
	// as CLAUDE_CODE_OAUTH_TOKEN.
	AccountToken string `json:"account_token"`
	// DevEnvironmentToken is the Dev environment token of the person who
	// started a dev environment (nil: the person's switch is off). A task
	// Run never gets it.
	DevEnvironmentToken *DevEnvironmentToken `json:"dev_environment_token,omitempty"`
	// SignInError says why a dev environment has no DevEnvironmentToken
	// when its starter's switch is on ("": no error).
	SignInError string `json:"sign_in_error,omitempty"`
	// SessionID is the Agent session id: --session-id for the first
	// Execution, --resume when Resume is true.
	SessionID string `json:"session_id"`
	Resume    bool   `json:"resume"`
	// Project is the Run's Project (its slug), and Folder the Project's
	// folder in the repository ("" is the root). An upload names both.
	Project string `json:"project"`
	Folder  string `json:"folder"`
	// IngestURL is where the wrapper uploads the Run's Agent sessions,
	// with Uploads.
	IngestURL string `json:"ingest_url"`
	// Uploads is the Execution's child token. Only the wrapper keeps it.
	Uploads SessionToken `json:"uploads"`
	// OrganizationURL is the page of the Run's Organization in Console:
	// <SolidTrace URL>/<slug> ("": the Dispatcher does not know the slug, or
	// is older than the field). It is not a secret.
	OrganizationURL string `json:"organization_url,omitempty"`
	// MCP is the MCP token of an Issue or a Monitor Run (nil for another
	// Run). The wrapper writes it to a file of the secrets directory, which
	// the run user reads.
	MCP *MCPToken `json:"mcp,omitempty"`
	// MCPServers are the MCP servers of the factory file, with each
	// ${NAME} in a header value changed to the value of the Project's Run
	// secret NAME. Each task Run gets them, whatever started it; a dev
	// environment gets none. No server has the name solidtrace.
	MCPServers []MCPServer `json:"mcp_servers,omitempty"`
	// Secrets are the values of the Run secrets that MCPServers and Logs
	// use, each value one time. The wrapper keeps each value out of what it
	// uploads.
	Secrets []string `json:"secrets,omitempty"`
	// Logs is the [logs] table of the factory file, with the key changed
	// to the value of its Run secret. nil: no [logs], a dev environment,
	// or a wrapper from before Run Logs.
	Logs *TaskLogs `json:"logs,omitempty"`
	// Limits are the Execution's time limits: the factory file's, or the
	// defaults.
	Limits Limits `json:"limits"`
	// FactoryFile is the path of the factory file that the Dispatcher
	// read from the default branch when it dispatched the Execution (""
	// is none). Setup, Checks and SaveExclude come from it.
	FactoryFile string `json:"factory_file,omitempty"`
	// Setup is the setup command: the wrapper runs it with sh -c in the
	// Project's folder, after the checkout and before the harness starts.
	// A failure fails the Execution.
	Setup string `json:"setup,omitempty"`
	// Checks are the named check commands, in the file's order.
	Checks []Check `json:"checks,omitempty"`
	// SaveExclude are more patterns (gitignore syntax) that a
	// work-in-progress save leaves out.
	SaveExclude []string `json:"save_exclude,omitempty"`
	// Model and Effort are the factory file's model and effort: the
	// wrapper gives them to the harness as --model and --effort ("": the
	// flag is not given, and the repository's Claude Code settings or the
	// account's default apply).
	Model  string `json:"model,omitempty"`
	Effort string `json:"effort,omitempty"`
	// WIPRef is the Run's work-in-progress ref, from the Dispatcher's
	// Forge: refs/agent-wip/<run id>, or refs/heads/agent-wip/<run id>
	// for a forge that refuses refs outside refs/heads ("" is the first).
	// The work-in-progress save and the push before the end push to it.
	WIPRef string `json:"wip_ref,omitempty"`
	// CheckpointSeconds is the interval of the checkpoint, the
	// work-in-progress save during the Execution (0: no checkpoint).
	CheckpointSeconds int64 `json:"checkpoint_seconds"`
	// Messages are the Run's messages that no Execution delivered: the
	// wrapper writes each one after the prompt. An Execution that
	// resumes the Agent session (Resume, and the restore found it) for
	// them does not write the prompt again.
	Messages []Message `json:"messages,omitempty"`
	// Form is the Execution's form: FormInteractive for a take-over, else
	// headless. An interactive Execution has no prompt and no messages:
	// the person types in the terminal.
	Form string `json:"form,omitempty"`
	// Restore is set when the machine of the Run's last Execution was
	// lost, or when the last Execution was a take-over: the wrapper
	// restores the work-in-progress save into the new checkout (nil: no
	// restore).
	Restore *Restore `json:"restore,omitempty"`
	// Kind is RunEnvironment for the Execution of a dev environment (""
	// is RunTask). Then Setup is the factory file's environment setup
	// command, Limits are its environment limits, and the wrapper starts
	// the run user's login shell in the terminal, with no harness.
	Kind RunKind `json:"kind,omitempty"`
	// LostMachine is the last lost machine of a dev environment's Run,
	// before this Execution (nil: none). The first shell on a VM that
	// came back says why and when the VM went. Restore can be of another
	// Run: it does not say it.
	LostMachine *LostMachine `json:"lost_machine,omitempty"`
	// TaskList is the Run's value of the Project's switch of the same
	// name: the system prompt tells the agent to keep its Agent tasks
	// (CommandsNote).
	TaskList bool `json:"task_list,omitempty"`
}

// LostMachine is a machine of a Run that went: why, and when the
// Execution on it ended.
type LostMachine struct {
	// Reason is EndPreempted, EndMachineStopped or MachineLost.
	Reason string    `json:"reason"`
	At     time.Time `json:"at"`
	// NewVM is true when the lost VM did not come back, and this Execution
	// runs on another VM: the new VM of the Run, with the lost VM's data
	// disk when the dev pool has data disks.
	NewVM bool `json:"new_vm,omitempty"`
}

// Restore tells a new Execution that the machine of the Run's last
// Execution was lost, or that a take-over ended.
type Restore struct {
	// Reason is EndPreempted, EndMachineStopped or MachineLost: why the
	// last machine went. It is TakeOverEnded when the last Execution was
	// a take-over that ended for another reason, and WrapperLost when its
	// wrapper ended with no end call.
	Reason string `json:"reason"`
	// LostAt is when the last Execution ended.
	LostAt time.Time `json:"lost_at"`
	// Executions are the Executions whose save the new Execution can
	// restore, newest first: each one after the last Execution that
	// worked and whose end kept its work, and that Execution when it was
	// a take-over. The wrapper restores a work-in-progress save only when
	// one of them made it: a save of an older Execution is not the Run's
	// last work.
	Executions []string `json:"executions"`
	// By is the name of the person who took the Run over, when Reason is
	// TakeOverEnded or EnvironmentEnded.
	By string `json:"by,omitempty"`
	// SaveFailed is true when Reason is TakeOverEnded or EnvironmentEnded,
	// and the take-over made no save of its work at its end: the save
	// failed, or the wrapper ended with no end call.
	SaveFailed bool `json:"save_failed,omitempty"`
	// Run is the Run whose work-in-progress ref has the save, when it is
	// not the Execution's own Run ("" is its own): for a dev environment,
	// the last dev environment of the same person, Project and base
	// branch. Then Reason is EnvironmentEnded, or why its machine went.
	Run string `json:"run,omitempty"`
	// Older are the older saves that a dev environment can restore,
	// newest first, each in the same shape, with no Older. The Dispatcher
	// does not know if an Execution with no end call pushed a checkpoint,
	// and an Execution whose save at the end failed made no save: so the
	// wrapper restores the first of this Restore and Older that has a
	// save in its ref.
	Older []Restore `json:"older,omitempty"`
	// Saves are the commit ids of the work-in-progress saves that the
	// wrapper of a dev environment recorded for Executions (SaveRecord):
	// of the checkout and of each submodule. The wrapper of a dev
	// environment restores the save in a WIP ref only when its commit is
	// one of them.
	Saves []string `json:"saves,omitempty"`
}

// TakeOverEnded is the Restore reason after a take-over: at its end, the
// wrapper saved the work that the person did not commit.
const TakeOverEnded = "take-over ended"

// EnvironmentEnded is the reason of the wrapper's save at the end of a dev
// environment, and the Restore reason of that save. It is the save at the
// end of its take-over. The first Execution of the person's next dev
// environment of the same Project and base branch restores it
// (Restore.Run).
const EnvironmentEnded = "dev environment ended"

// WrapperLost is the Restore reason after a headless Execution whose
// wrapper ended with no end call.
const WrapperLost = "wrapper lost"

// The names of the hc terminals that the wrapper starts, and that a person
// attaches to: the Agent session of a take-over, and the shell of a dev
// environment. A headless Execution has no terminal.
const (
	TerminalTakeOver = "take-over"
	TerminalShell    = "shell"
)

// TaskRequest is the body of the wrapper's task call. RunUser is the user
// that runs the agent. With it, the Execution's terminal, and the Runner's
// names of the machine and its zone, the Dispatcher makes the Execution's
// commands from its VM-ssh setting. The wrapper sends no machine
// name and no command, because the agent can change what the wrapper
// sends. RunUser must be empty or a PlaceName.
//
// A wrapper from before MCP servers in Runs does not send KnowsMCPServers:
// it gives the agent no server of Task.MCPServers. A wrapper from before
// Run Logs does not send KnowsLogs: it gets no Task.Logs.
type TaskRequest struct {
	RunUser         string `json:"run_user,omitempty"`
	KnowsMCPServers bool   `json:"knows_mcp_servers,omitempty"`
	KnowsLogs       bool   `json:"knows_logs,omitempty"`
}

// PlaceName tells if name can be a VM, zone or run user name in an
// attach command: at most 255 letters, digits, '.', '_' and '-', and the
// first is a letter or a digit. A person's CLI runs the attach command with
// these names in it, so a name is never a shell word or an option.
func PlaceName(name string) bool {
	return len(name) <= 255 && placeName.MatchString(name)
}

var placeName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// TaskLogs is where the wrapper sends an Execution's Run Logs: the
// output of the machine's containers and of the files that Files
// matches.
type TaskLogs struct {
	// Project is the slug of the Project that gets the Logs.
	Project string `json:"project"`
	// Key is a key of Project. The factory file gives the Run secret
	// that holds it, as ${NAME}.
	Key string `json:"key"`
	// Files are globs of paths relative to the checkout.
	Files []string `json:"files,omitempty"`
}

// EndAnswer is the Dispatcher's answer to an end call. TakeOver is the id
// of the take-over Execution that follows in the same allocation: the
// wrapper starts it at once, on the same machine.
type EndAnswer struct {
	TakeOver string `json:"take_over,omitempty"`
}

// Check is one named check command of the factory file.
type Check struct {
	Name    string `json:"name"`
	Command string `json:"command"`
}

// The default limits of an Execution. The factory file can change them.
const (
	DefaultIdleLimit  = 30 * time.Minute
	DefaultTotalLimit = 8 * time.Hour
)

// The default limits of a dev environment's Execution. The factory
// file's [environment] can change them. A dev environment is idle when no
// person is attached to it (no hc attach or hc connect) and no login
// session is open on its VM.
const (
	DefaultEnvironmentIdleLimit  = time.Hour
	DefaultEnvironmentTotalLimit = 12 * time.Hour
)

// The steps of a Run's start that the Dispatcher sees (RunStep.Step). In
// RunStep order, they come before the wrapper's steps StepCloned,
// StepSetup and StepReady.
const (
	// StepQueued: a person asked for the start.
	StepQueued = "queued"
	// StepVMCreated: the create command of the start's VM returned. Only a
	// start for which the Dispatcher creates a VM has it.
	StepVMCreated = "VM created"
	// StepPlaced: the Runner put the Execution on a machine.
	StepPlaced = "placed"
	// StepStarted: the wrapper took its task.
	StepStarted = "started"
)

// RunStep is a step of a Run's start, with the Dispatcher's time when the
// Run reached it. At is nil while the Run has not reached it. The Run API
// gives RunStep; the wrapper sends StartStep for one of its own steps.
type RunStep struct {
	Step string     `json:"step"`
	At   *time.Time `json:"at,omitempty"`
}

// The start steps of a dev environment's Execution (StartStep.Step), in
// their order.
const (
	// StepCloned: the clone, with its submodules, and the Run's branch
	// are done.
	StepCloned = "cloned"
	// StepSetup: the environment setup command returned. It starts the
	// background work and does not wait for it.
	StepSetup = "setup returned"
	// StepReady: the terminal runs, and a person can attach. A take-over
	// reports it too, with no step before it.
	StepReady = "shell ready"
)

// StartStep is the body of the wrapper's step call: a start step of a
// dev environment's or a take-over's Execution ended at At, on the
// wrapper's clock. The Dispatcher records a run event for each, so that a
// person sees which step is slow. Each of the three steps sets its own
// time on the Execution.
type StartStep struct {
	Step string    `json:"step"`
	At   time.Time `json:"at"`
}

// The Run Logs events that a wrapper sends (LogsEvent.Event).
const (
	// LogsStarted: Vector started and sends the Execution's Run Logs.
	LogsStarted = "started"
	// LogsNotSent: the Execution sends no more Run Logs. Reason says why.
	LogsNotSent = "not_sent"
	// LogsStopped: the end stopped Vector, after DrainSeconds.
	LogsStopped = "stopped"
)

// LogsEvent is the body of the wrapper's logs call: what occurred to the
// Vector process that sends the Execution's Run Logs, at At on the
// wrapper's clock. The Dispatcher records a run event for each.
type LogsEvent struct {
	Event string `json:"event"`
	// Reason is why the Logs are not sent (LogsNotSent), or why the last
	// Logs can be lost (LogsStopped).
	Reason string `json:"reason,omitempty"`
	// DrainSeconds is the time from the start of the end's Vector step to
	// the exit of Vector (LogsStopped).
	DrainSeconds float64   `json:"drain_seconds,omitempty"`
	At           time.Time `json:"at"`
}

// PluginsEvent is the body of the wrapper's plugins call: the Claude Code
// plugins that the .claude/settings.json of a task Run's checkout enables.
// Loaded are the ids that the harness loads, Failed the ones that it does
// not load, with the reason. The Dispatcher records a run event for it.
type PluginsEvent struct {
	Loaded []string        `json:"loaded"`
	Failed []PluginFailure `json:"failed,omitempty"`
	At     time.Time       `json:"at"`
}

// PluginFailure is a plugin that a task Run does not load, with the
// reason.
type PluginFailure struct {
	Plugin string `json:"plugin"`
	Reason string `json:"reason"`
}

// HarnessLoaded is the body of the wrapper's harness call: what Claude Code
// loaded, from the first system/init event of a headless Execution. The
// Dispatcher records a run event for it.
type HarnessLoaded struct {
	// Model is the model of the init event, such as claude-opus-5-6.
	Model string `json:"model"`
	// Effort is the --effort that the wrapper gave the harness ("": none,
	// and the repository's Claude Code settings or the account's default
	// apply). The init event has no effort.
	Effort  string         `json:"effort,omitempty"`
	Plugins []LoadedPlugin `json:"plugins"`
	Skills  []string       `json:"skills"`
	Agents  []string       `json:"agents"`
	At      time.Time      `json:"at"`
}

// LoadedPlugin is a plugin of the init event. A builtin plugin has no
// version.
type LoadedPlugin struct {
	Name    string `json:"name"`
	Version string `json:"version,omitempty"`
}

// AllPlugins is the Plugin of a PluginFailure when the wrapper could not
// find which plugins the settings enable: no plugin of the settings loads.
const AllPlugins = ""

// Limits are the time limits of an Execution, in seconds. At a limit, the
// wrapper interrupts the agent and ends the Execution with the reason
// EndTimeout. A take-over at its idle limit ends as a hand-back
// (EndHandedBack), unless it has a report. 0 is the default limit.
type Limits struct {
	// IdleSeconds is the longest time with no event on the harness's
	// output stream, or in a take-over, with no work in the terminal.
	IdleSeconds int64 `json:"idle_seconds"`
	// TotalSeconds is the longest time of the Execution, from its task
	// call. For a dev environment, it is the longest time of the Run,
	// from the task call of its first Execution: see UsedSeconds.
	TotalSeconds int64 `json:"total_seconds"`
	// UsedSeconds is the time of the total limit that passed before this
	// Execution's task call: the time from the task call of the dev
	// environment's first Execution (0 for a task Run). A dev environment
	// that a lost machine continues does not get its total limit again.
	UsedSeconds int64 `json:"used_seconds,omitempty"`
}

// Used is the time of the total limit that passed before the task call.
func (l Limits) Used() time.Duration { return time.Duration(l.UsedSeconds) * time.Second }

// Idle is the idle limit, or the default for 0.
func (l Limits) Idle() time.Duration {
	if l.IdleSeconds <= 0 {
		return DefaultIdleLimit
	}
	return time.Duration(l.IdleSeconds) * time.Second
}

// Total is the total limit, or the default for 0.
func (l Limits) Total() time.Duration {
	if l.TotalSeconds <= 0 {
		return DefaultTotalLimit
	}
	return time.Duration(l.TotalSeconds) * time.Second
}

// Command kinds that the Dispatcher gives a wrapper.
const (
	// CommandStop: end the Execution with the reason EndStopped.
	CommandStop = "stop"
	// CommandMessage: write Message to the harness's stdin.
	CommandMessage = "message"
	// CommandTakeOver: a person took the Run over. End the headless
	// Execution with the reason EndTakenOver; the end call's answer names
	// the take-over Execution.
	CommandTakeOver = "take_over"
	// CommandInterrupt: interrupt the agent's turn (the interrupt control
	// request). With a Message, the wrapper writes it when the turn
	// stopped, and the Execution continues; with none, the Execution ends
	// with the reason EndInterrupted.
	CommandInterrupt = "interrupt"
	// CommandHandBack: the person who took the Run over handed it back,
	// or the take-over was idle for its idle limit (IdleLimit). End the
	// take-over Execution with the reason EndHandedBack. The Run keeps the
	// hand-back's message, and a headless Execution continues the Agent
	// session.
	CommandHandBack = "hand_back"
)

// Command is one command to the wrapper of an Execution.
type Command struct {
	// Seq orders the commands of an Execution.
	Seq  int64  `json:"seq"`
	Kind string `json:"kind"`
	// Message is the message of a CommandMessage, or of a
	// CommandInterrupt that has one.
	Message *Message `json:"message,omitempty"`
	// IdleLimit is true on the CommandHandBack of the wrapper's idle call:
	// the take-over was idle for its idle limit, and no person handed the
	// Run back first.
	IdleLimit bool `json:"idle_limit,omitempty"`
}

// Interrupt is the body of an interrupt of a running Run. Text is an
// optional message: the agent gets it in the same Execution, when its
// turn stopped. With no text, the Execution ends and the Run waits on a
// person.
type Interrupt struct {
	Text string `json:"text,omitempty"`
}

// InterruptAccepted is the answer to an interrupt: the Run's live
// Execution gets it. MessageID is the id of the interrupt's message (""
// with none).
type InterruptAccepted struct {
	RunID       string    `json:"run_id"`
	ExecutionID string    `json:"execution_id"`
	MessageID   string    `json:"message_id,omitempty"`
	AcceptedAt  time.Time `json:"accepted_at"`
}

// Message is a message to a Run's agent. The wrapper writes it to the
// harness's stdin with ID as its uuid: the harness's replay echo with that
// uuid is the proof that the agent got it.
type Message struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}

// MaxMessage is the longest message text that the Dispatcher takes.
const MaxMessage = 64 << 10

// SendMessage is the body of a message to a Run.
type SendMessage struct {
	Text string `json:"text"`
}

// MessageAccepted is the answer to a message: the Dispatcher accepted it
// for the Run's agent.
type MessageAccepted struct {
	ID         string    `json:"id"`
	RunID      string    `json:"run_id"`
	AcceptedAt time.Time `json:"accepted_at"`
	// Continued is true when the message queued a Run that waited on a
	// person, was done, failed or stopped: a new Execution continues its
	// Agent session.
	Continued bool `json:"continued,omitempty"`
}

// TaskMessageID is the uuid of the prompt that an Execution's wrapper
// writes to the harness. It follows from the Execution's id, so that the
// Dispatcher can name it in the Execution's started event, and a second
// task call gives the same one.
func TaskMessageID(executionID string) string {
	sum := sha256.Sum256([]byte("task/" + executionID))
	sum[6] = sum[6]&0x0f | 0x50
	sum[8] = sum[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", sum[0:4], sum[4:6], sum[6:8], sum[8:10], sum[10:16])
}

// The message events that a wrapper sends (MessageEvent.Event).
const (
	MessageWritten   = "written"
	MessageDelivered = "delivered"
)

// MessageEvent is the body of the wrapper's message call: the wrapper
// wrote a message to the harness's stdin, or the harness's replay echo of
// it came (delivered), at At on the wrapper's clock.
type MessageEvent struct {
	ID    string    `json:"id"`
	Event string    `json:"event"`
	At    time.Time `json:"at"`
}

// MessageState is what the wrapper did with one message of its
// Execution, in the end call.
type MessageState struct {
	ID          string     `json:"id"`
	WrittenAt   *time.Time `json:"written_at,omitempty"`
	DeliveredAt *time.Time `json:"delivered_at,omitempty"`
}

// CompareEnd is the body of the wrapper's compare-and-end call: After is
// the seq of the last command that the wrapper got.
type CompareEnd struct {
	After int64 `json:"after"`
}

// CompareEndAnswer is the answer of the compare-and-end call. When
// Agreed, the Dispatcher gives the Execution no more messages, and the
// wrapper closes stdin. When not, Commands are the message commands after
// After: the wrapper writes them.
type CompareEndAnswer struct {
	Agreed   bool      `json:"agreed"`
	Commands []Command `json:"commands"`
}

// CommandsRequest is the body of the wrapper's commands call, a long
// poll: the Dispatcher answers when it has a command after After, or
// after a wait with none.
type CommandsRequest struct {
	After int64 `json:"after"`
}

// Commands is the answer of the commands call, oldest first.
type Commands struct {
	Commands []Command `json:"commands"`
}

// RunBranch is the name of a Run's branch.
func RunBranch(runID string) string { return "agent/" + runID }

// SessionToken is a child token of one Execution: sessions:write and
// sessions:read for the Run's Agent sessions, until the Execution's total
// limit plus 1 hour. The Dispatcher revokes it at the Execution's end.
type SessionToken struct {
	Token     string    `json:"token"`
	ExpiresAt time.Time `json:"expires_at"`
	// AgentSessionIDs are the Run's Agent sessions that the token can
	// reach. SessionID is the current one: it has the Run's artifacts/.
	AgentSessionIDs []string `json:"agent_session_ids"`
	SessionID       string   `json:"session_id"`
}

// MCPToken is an Issue or a Monitor Run's child token with mcp:read for
// the Run's Project only, made for one Execution, and the URL of
// SolidTrace's MCP server.
type MCPToken struct {
	Token     string    `json:"token"`
	ExpiresAt time.Time `json:"expires_at"`
	URL       string    `json:"url"`
}

// DevEnvironmentToken is a child token of the Dev environment sign-in token
// of the person who started a dev environment, with sessions:write and mcp,
// until the end of the Run's total limit plus 1 hour. The Dispatcher revokes it at the
// Execution's end. The wrapper writes it, as JSON, in the file that
// EnvTokenFile names, and the CLI signs in with it as the person.
type DevEnvironmentToken struct {
	// URL is the Console URL, and MCPURL the URL of its MCP server.
	URL    string `json:"url"`
	MCPURL string `json:"mcp_url"`
	// IngestURL is the URL of the agent ingest API.
	IngestURL string    `json:"ingest_url"`
	Token     string    `json:"token"`
	ExpiresAt time.Time `json:"expires_at"`
	// Person is the person's name, and Organization the slug of the
	// person's Organization.
	Person       string `json:"person"`
	Organization string `json:"organization"`
}

// EnvTokenFile is the name of the variable in a dev environment's shells
// that names the file of the person's DevEnvironmentToken.
const EnvTokenFile = "SOLIDTRACE_TOKEN_FILE"

// MCPServer is a remote MCP server that the harness calls over HTTPS,
// with the headers of each request.
type MCPServer struct {
	Name    string            `json:"name"`
	URL     string            `json:"url"`
	Headers map[string]string `json:"headers,omitempty"`
}

// EnvMCPTokenFile is the name of the variable in the harness's
// environment that names the file of the Run's MCP token (MCPToken).
// EnvMCPURL names the MCP server's URL.
const (
	EnvMCPTokenFile = "SOLIDTRACE_MCP_TOKEN_FILE"
	EnvMCPURL       = "SOLIDTRACE_MCP_URL"
)

// TokenRequest is the body of the wrapper's token call. A new Agent
// session id (a /clear, or a second Claude Code process) is added to the
// Run first, and the Run's current Agent session stays; with none, the call
// gives a new token for the same Agent sessions. NewSession is the call of
// an Execution that cannot resume the Run's current Agent session (SolidTrace
// has only a partial or cut transcript of it): the Dispatcher makes a new
// Agent session id, adds it to the Run as its current one, and gives it as
// SessionToken.SessionID. It takes no AgentSessionID.
type TokenRequest struct {
	AgentSessionID string `json:"agent_session_id,omitempty"`
	NewSession     bool   `json:"new_session,omitempty"`
}

// End reasons that the wrapper gives.
const (
	// EndReported: the wrapper ended the Execution after a report.
	EndReported = "reported"
	// EndNoReport: the agent's turn ended with no report.
	EndNoReport = "no report"
	// EndHarnessExited: the harness exited before the wrapper started the
	// end.
	EndHarnessExited = "the harness exited"
	// EndSetupFailed: the wrapper could not start the harness; Error says
	// why.
	EndSetupFailed = "the setup failed"
	// EndPreempted: the Machine notice said that the machine will be
	// taken back. The end call has the Preemption.
	EndPreempted = "preempted"
	// EndMachineStopped: the wrapper got a SIGTERM or a SIGINT with no stop
	// command, and the Machine notice did not say that the machine will be
	// taken back. The end call has the Preemption.
	EndMachineStopped = "machine stopped"
	// EndStopped: a stop command came. The Run is stopped already.
	EndStopped = "stopped"
	// EndTimeout: a limit passed; Error says which.
	EndTimeout = "timeout"
	// EndTakenOver: a person took the Run over. The take-over Execution
	// follows on the same machine.
	EndTakenOver = "taken over"
	// EndSessionEnded: the interactive Agent session of a take-over
	// ended (the person left the harness).
	EndSessionEnded = "the interactive Agent session ended"
	// EndInterrupted: a person interrupted the agent with no message. The
	// Run waits on a person.
	EndInterrupted = "interrupted"
	// EndHandedBack: the person handed the taken-over Run back, or the
	// take-over was idle for its idle limit (Error says so). The Run is
	// queued with the hand-back's message.
	EndHandedBack = "handed back"
	// EndUsageLimit: the harness's result reported the usage limit of the
	// Execution's account. The end call has the reset time when the
	// harness gave one. The account is not free until then, and the Run
	// continues on another free account, or waits on an account limit.
	EndUsageLimit = "usage limit"
)

// SaveRecord is the body of the wrapper's saves call. The wrapper of a
// dev environment records the commit of each work-in-progress save, of
// the checkout and of each submodule, before it pushes the commit to the
// WIP ref. A restore of a dev environment's save accepts only a recorded
// commit (Restore.Saves).
type SaveRecord struct {
	Commit string `json:"commit"`
}

// Preempting is the body of the wrapper's preempting call: the first step
// of the preemption handler tells the Dispatcher that the machine goes.
type Preempting struct {
	// Reason is EndPreempted or EndMachineStopped.
	Reason   string    `json:"reason"`
	NoticeAt time.Time `json:"notice_at"`
}

// Preemption is what the preemption handler saved before the machine
// went. It goes on the end call of a preempted or machine stopped
// Execution, and the Dispatcher records it as a run event.
type Preemption struct {
	// Reason is EndPreempted or EndMachineStopped.
	Reason string `json:"reason"`
	// NoticeAt is when the wrapper got the notice or the signal.
	NoticeAt time.Time `json:"notice_at"`
	// SecondsToSaved is the time from the notice to the saved state: the
	// end of the save and of the last upload.
	SecondsToSaved float64 `json:"seconds_to_saved"`
	// SecondsToEnd is the time from the notice to the end call.
	SecondsToEnd float64 `json:"seconds_to_end"`
	// WIPCommit is the commit of the work-in-progress save ("" when none
	// was saved).
	WIPCommit string `json:"wip_commit,omitempty"`
	// Skipped are the files that the save left out.
	Skipped []string `json:"skipped,omitempty"`
	// TranscriptOffset is how many bytes of the Run's current Agent
	// session's transcript SolidTrace has after the last upload (nil when
	// it is not known).
	TranscriptOffset *uint64 `json:"transcript_offset,omitempty"`
	// CheckpointAgeSeconds is the age of the last checkpoint at the notice
	// (nil when the Execution made none).
	CheckpointAgeSeconds *float64 `json:"checkpoint_age_seconds,omitempty"`
	// Problems are the steps that failed or passed their time limit.
	Problems []string `json:"problems,omitempty"`
}

// ExecutionEnd is the body of the wrapper's end call.
type ExecutionEnd struct {
	Reason string `json:"reason"`
	// Error says what failed, for EndSetupFailed, a failure of the push
	// before the end (for each reason), or which limit passed, for
	// EndTimeout.
	Error string `json:"error,omitempty"`
	// ExitCode is the harness's exit code, and -1 when it is not known
	// (nil: the harness did not run). In the interactive form, it is the
	// exit code of the terminal's program.
	ExitCode        *int       `json:"exit_code,omitempty"`
	TaskDeliveredAt *time.Time `json:"task_delivered_at,omitempty"`
	// BackgroundTasksKilled is the count of the agent's background tasks
	// that still ran at the end, and that the end killed.
	BackgroundTasksKilled int `json:"background_tasks_killed,omitempty"`
	// ContainerStep is what the end's container step did: "skipped" with
	// the cause (no Docker program on the machine), "no container ran",
	// "killed N containers" (a task Run), "stopped N containers ..." (a dev
	// environment: docker stop), or "failed" with the cause.
	ContainerStep string `json:"container_step,omitempty"`
	// Preemption is what the preemption handler saved, for EndPreempted
	// and EndMachineStopped.
	Preemption *Preemption `json:"preemption,omitempty"`
	// Messages are the Execution's messages that the wrapper wrote, with
	// the time that the harness delivered each one. Each other message of
	// the Execution was not written: the Dispatcher sends each message
	// that was not delivered again, in a new Execution.
	Messages []MessageState `json:"messages,omitempty"`
	// UsageLimitResetsAt is the reset time of the account's usage limit
	// that the harness gave, for EndUsageLimit (nil: the harness gave
	// none).
	UsageLimitResetsAt *time.Time `json:"usage_limit_resets_at,omitempty"`
	// Memory are the problems of the Factory memory in the Execution:
	// each memory file that the wrapper did not save, with the reason, and
	// a download that failed.
	Memory []string `json:"memory,omitempty"`
	// SaveFailed is true when the save at the end of a take-over failed.
	SaveFailed bool `json:"save_failed,omitempty"`
	// Saved is true when the Execution pushed a work-in-progress save: a
	// checkpoint, the preemption handler's save or the save at the end.
	Saved bool `json:"saved,omitempty"`
}

// AccountSwitched is the answer to a switch of a Run's account: the Run,
// which waited on an account limit, is queued on the free account New.
type AccountSwitched struct {
	RunID string `json:"run_id"`
	// Old is the account that the Run waited for, and New the account of
	// its next Execution.
	Old string `json:"old_account"`
	New string `json:"new_account"`
	// URL is the Run's page in Console.
	URL string `json:"url"`
}

// StartRun is the body of a start.
type StartRun struct {
	Project string `json:"project"`
	Prompt  string `json:"prompt"`
	// Branch is the Run's base branch ("" is the Project's default base
	// branch, else the repository's default branch).
	Branch string `json:"branch,omitempty"`
	// Interactive starts the Run in a take-over by the person: its first
	// Execution is in the interactive form, and the agent works on the
	// prompt in a terminal that the person attaches to.
	Interactive bool `json:"interactive,omitempty"`
	// Kind is RunEnvironment for a dev environment ("" is RunTask). A dev
	// environment has no prompt, is always interactive, and Branch is the
	// branch that its Run's branch starts from.
	Kind RunKind `json:"kind,omitempty"`
	// MachineKind is the environment machine kind of a dev environment,
	// such as dev-us-east1, or a region, such as us-east1, when the
	// name of exactly one environment kind ends with -<region>. A task
	// Run gives none: its factory file names its kind.
	MachineKind string `json:"machine_kind,omitempty"`
	// Fresh starts a dev environment with a clean checkout: it does not
	// restore the save of the person's last dev environment of the same
	// Project and base branch. A task Run takes no Fresh.
	Fresh bool `json:"fresh,omitempty"`
	// Model and Effort are the person's choice for each Execution of a task
	// Run. Each one has priority over the factory file's value ("" is no
	// choice). A dev environment takes neither.
	Model  string `json:"model,omitempty"`
	Effort string `json:"effort,omitempty"`
}

// Efforts are the efforts of the harness, from the lowest to the highest.
var Efforts = []string{"low", "medium", "high", "xhigh", "max"}

// modelName is an alias, such as opus, or a model id, such as
// claude-opus-5-6[1m], a Vertex id with '@' or a Bedrock ARN with '/'. It
// has no space, and it does not start with '-', so the harness does not
// read it as a flag.
var modelName = regexp.MustCompile(`^[A-Za-z0-9][!-~]{0,199}$`)

// ModelProblem says why model is not a model name ("" when it is one).
func ModelProblem(model string) string {
	if modelName.MatchString(model) {
		return ""
	}
	return fmt.Sprintf("model must be a model alias, such as opus, or a model id, such as claude-opus-5-6, not %q", model)
}

// EffortProblem says why effort is not one of Efforts ("" when it is one).
func EffortProblem(effort string) string {
	if slices.Contains(Efforts, effort) {
		return ""
	}
	return fmt.Sprintf("effort must be one of %s, not %q", strings.Join(Efforts, ", "), effort)
}

// HandBack is the body of a hand-back of a taken-over Run. Text is an
// optional message to the agent. With none, the Dispatcher keeps a
// default message that tells the agent to continue the task.
type HandBack struct {
	Text string `json:"text,omitempty"`
}

// FactorySettings are a Project's Factory settings, as the Dispatcher
// gives them.
type FactorySettings struct {
	// Project is the Project's slug in SolidTrace.
	Project string `json:"project"`
	// Repository is host/workspace/name, such as bitbucket.org/team/shop.
	Repository string `json:"repository"`
	// Folder is the Project's folder in the repository ("" is the root).
	Folder string `json:"folder"`
	// BaseBranch is the branch that a Run starts from when none is given
	// ("" is the repository's default branch).
	BaseBranch string `json:"base_branch"`
	// Connection is the name of the forge connection that the Project's
	// Runs use ("" is none).
	Connection string `json:"connection"`
	// Routes are the tracker routes to the Project.
	Routes []Route `json:"routes"`
	// TaskList is true when the Project's Runs tell their agents to keep a
	// list of their Agent tasks (CommandsNote). A Run keeps the value of
	// its start.
	TaskList bool `json:"task_list"`
	// PRGate is PRGateRecord or PRGateEnforce ("" from a Dispatcher that is
	// older than the PR gate).
	PRGate string `json:"pr_gate"`
	// Orphaned is true when the Dispatcher found that SolidTrace no longer has
	// the Project.
	Orphaned  bool      `json:"orphaned"`
	UpdatedAt time.Time `json:"updated_at"`
	UpdatedBy Person    `json:"updated_by"`
}

// The modes of a Project's PR gate. With PRGateRecord, the Dispatcher only
// records what each pr call misses. With PRGateEnforce, it also opens no PR
// while something is missing.
const (
	PRGateRecord  = "record"
	PRGateEnforce = "enforce"
)

// SaveFactorySettings is the body of a save of a Project's Factory
// settings. It replaces each value. Routes nil keeps the Project's routes;
// an empty list removes them. TaskList nil keeps the Project's value (off
// for a Project with no settings). PRGate nil keeps the Project's mode
// (PRGateRecord for a Project with no settings).
type SaveFactorySettings struct {
	Repository string   `json:"repository"`
	Folder     string   `json:"folder"`
	BaseBranch string   `json:"base_branch"`
	Connection string   `json:"connection"`
	Routes     *[]Route `json:"routes,omitempty"`
	TaskList   *bool    `json:"task_list,omitempty"`
	PRGate     *string  `json:"pr_gate,omitempty"`
}

// Route sends the ready tickets of a tracker connection to a Project:
// each ticket whose routing field has the value Match. An empty Match is
// the default of the connection: each ticket that no other route of the
// connection matches. Two Projects cannot have the same pair.
type Route struct {
	// Connection is the name of the tracker connection.
	Connection string `json:"connection"`
	Match      string `json:"match"`
}

// TrackerSettings are the settings of a tracker connection. An empty
// value is the kind's default.
type TrackerSettings struct {
	// ReadyStatus is the status that starts a Run, such as
	// "Ready for agent".
	ReadyStatus string `json:"ready_status"`
	// RoutingField is the ticket's field that the routes match, such as
	// the Notion select property "Project".
	RoutingField string `json:"routing_field"`
	// Database is the Notion database of a Notion connection: its id, or
	// a link to it ("" for a kind with no database).
	Database string `json:"database,omitempty"`
	// WorkingStatus, ReviewStatus and WaitingStatus are the statuses that
	// the Dispatcher sets on a Run's ticket (the write-back): when the
	// first Execution starts ("Agent working"), when the PR opens ("In
	// review"), and when the Run needs a person, fails, or is done with
	// no PR ("Waiting on you").
	WorkingStatus string `json:"working_status"`
	ReviewStatus  string `json:"review_status"`
	WaitingStatus string `json:"waiting_status"`
}

// ProjectList is the answer of the list of the Factory settings of the
// Organization's Projects.
type ProjectList struct {
	Projects []FactorySettings `json:"projects"`
}

// The kinds of forge connections.
const (
	ForgeBitbucket = "bitbucket"
	ForgeGitHub    = "github"
)

// Connection is a forge or tracker connection of the Organization. The
// Dispatcher never gives its token or its webhook secret.
type Connection struct {
	Name string `json:"name"`
	Kind string `json:"kind"`
	// Email is the email of the Atlassian account of a Bitbucket
	// connection whose token is that account's API token ("" when the
	// token is an access token).
	Email     string    `json:"email,omitempty"`
	UpdatedAt time.Time `json:"updated_at"`
	UpdatedBy Person    `json:"updated_by"`
	// WebhookURL is the public URL to paste into the connection's service,
	// for a kind that sends webhooks ("" when the kind sends none or the
	// operator configuration has no public webhook URL).
	WebhookURL string `json:"webhook_url,omitempty"`
	// WebhookSecret is true when the connection has a webhook secret.
	WebhookSecret bool `json:"webhook_secret"`
	// LastWebhookAt is the time of the last verified webhook (nil is
	// none).
	LastWebhookAt *time.Time `json:"last_webhook_at,omitempty"`
	// Tracker is the settings of a tracker connection, with the kind's
	// default for each empty value (nil for another kind).
	Tracker *TrackerSettings `json:"tracker,omitempty"`
	// Team is the key of a Linear connection's team, such as ENG ("" for
	// another kind).
	Team string `json:"team,omitempty"`
}

// SaveWebhookSecret is the body of a save of a connection's webhook
// secret: the secret that signs its webhooks.
type SaveWebhookSecret struct {
	Secret string `json:"secret"`
}

// Committer is a git identity: the name and the email of commits.
type Committer struct {
	Name  string `json:"name"`
	Email string `json:"email"`
}

// FactoryCommitter is the git identity of the commits of an agent outside a
// dev environment. The outcome row of a PR finds the agent's last commit by
// its email.
var FactoryCommitter = Committer{Name: "SolidTrace Factory", Email: "factory@solidtrace.invalid"}

// PersonForgeTokenPath is the person's own forge token, under Path: GET
// reads its state, PUT sets it (SetPersonToken), and DELETE clears it.
// The person is the one of the request's token, so a person can set, read
// and clear only their own. Only Console's own factory token can set and
// clear it (403 for another token): a token must not set another token.
// Each answer is a PersonToken, never the token. The token is a Bitbucket
// API token of the person's Atlassian account. The commits of the person's
// dev environments have the name and the email that SolidTrace gives for
// the person at each start.
const PersonForgeTokenPath = "/me/forge-token"

// PersonSignInTokenPath is the person's Dev environment sign-in token,
// under Path, with the same methods and rules as PersonForgeTokenPath. It
// is a SolidTrace API token with sessions:write, mcp and tokens:create,
// which Console makes when the person turns on "Sign in my Dev
// environments". The Dispatcher makes a child token of it, a
// DevEnvironmentToken, for each dev environment of the person.
const PersonSignInTokenPath = "/me/sign-in-token"

// SetPersonToken is the body of a set of a person's own token.
type SetPersonToken struct {
	Token string `json:"token"`
}

// PersonToken is the state of a person's own token. SetAt is when the
// person set it (nil: no token).
type PersonToken struct {
	SetAt *time.Time `json:"set_at"`
}

// RunSecretsPath is the Run secrets of a Project, under Path, with the
// Project's slug in place of {project}: GET lists them (RunSecrets), for
// each member. PUT and DELETE of RunSecretsPath/NAME set (SetRunSecret)
// and delete one, for an Admin only. No answer holds a value.
const RunSecretsPath = "/projects/{project}/secrets"

// RunSecret is a Run secret of a Project, with no value: the Dispatcher
// keeps the value sealed and never gives it back.
type RunSecret struct {
	Name  string    `json:"name"`
	SetBy Person    `json:"set_by"`
	SetAt time.Time `json:"set_at"`
}

// RunSecrets is the list of a Project's Run secrets, by name.
type RunSecrets struct {
	Secrets []RunSecret `json:"secrets"`
}

// SetRunSecret is the body of a set of a Run secret. It makes the
// secret, or replaces its value.
type SetRunSecret struct {
	Value string `json:"value"`
}

// SaveConnection is the body of a save of a connection. It makes the
// connection, or replaces its token and its email together.
type SaveConnection struct {
	Kind  string `json:"kind"`
	Token string `json:"token"`
	// Email is the email of the Atlassian account when Token is that
	// account's API token, for a Bitbucket connection only. "" makes
	// Token an access token.
	Email string `json:"email,omitempty"`
}

// TrackerLinear is the kind of a Linear connection.
const TrackerLinear = "linear"

// InstallLinear is the body of an install of a Linear connection: the
// Linear OAuth app, and the code of an approval with actor=app that the
// CLI got at its loopback callback URL. The Dispatcher exchanges the code
// for the tokens, keeps them encrypted, and refreshes them.
type InstallLinear struct {
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret"`
	Code         string `json:"code"`
	RedirectURI  string `json:"redirect_uri"`
	CodeVerifier string `json:"code_verifier"`
	// Team is the key of the connection's Linear team, such as ENG (""
	// is the one team that the app can read).
	Team string `json:"team,omitempty"`
}

// Connections is the answer of the list of the Organization's
// connections, by name.
type Connections struct {
	Connections []Connection `json:"connections"`
}

// Sender is a sender of the generic webhook: a tool that starts Runs
// with signed requests to its webhook URL. The Dispatcher never gives its
// secret after the sender is made.
type Sender struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Projects are the slugs of the Projects that the sender can start
	// Runs in, as the Admin gave them (empty is each Project of the
	// Organization).
	Projects []string `json:"projects"`
	// WebhookURL is the public URL that the sender posts to ("" when the
	// operator configuration has no public webhook URL). The private
	// listener serves the same path, /webhooks/generic/<id>.
	WebhookURL string    `json:"webhook_url,omitempty"`
	CreatedAt  time.Time `json:"created_at"`
	CreatedBy  Person    `json:"created_by"`
	// LastDeliveryAt is the time of the last delivery with a valid
	// signature (nil is none).
	LastDeliveryAt *time.Time `json:"last_delivery_at,omitempty"`
}

// SaveSender is the body of a new sender.
type SaveSender struct {
	Name string `json:"name"`
	// Projects are the slugs of the Projects that the sender can start
	// Runs in (empty is each Project).
	Projects []string `json:"projects,omitempty"`
	// Factory is true for the sender of a 'Factory' Integration, which
	// Console makes. Only its deliveries can have the attributes that
	// start an Issue or a Monitor Run (names that start with
	// "solidtrace.").
	Factory bool `json:"factory,omitempty"`
}

// NewSender is the answer when an Admin makes a sender: the sender, and
// its secret, which the Dispatcher gives this one time only.
type NewSender struct {
	Sender
	Secret string `json:"secret"`
}

// Senders is the answer of the list of the Organization's senders, by
// name.
type Senders struct {
	Senders []Sender `json:"senders"`
}

// The headers of a delivery of the generic webhook. The signature is
// "sha256=" and the hex HMAC-SHA256, with the sender's secret, of the
// timestamp (Unix seconds), a "." and the raw body.
const (
	HeaderTimestamp = "SolidTrace-Timestamp"
	HeaderDelivery  = "SolidTrace-Delivery"
	HeaderSignature = "SolidTrace-Signature"
)

// GenericWebhook is the body of a delivery of the generic webhook.
type GenericWebhook struct {
	// Project is the slug of a Project in the sender's Organization.
	Project string `json:"project"`
	// Prompt is the task, at most 64 KiB.
	Prompt string `json:"prompt"`
	// Branch is the base branch ("" is the Project's default base
	// branch, else the repository's default branch).
	Branch string `json:"branch,omitempty"`
	Title  string `json:"title,omitempty"`
	// Link is shown on the Run, such as the page of the sender's ticket.
	Link string `json:"link,omitempty"`
	// DedupeKey: while an Active Run of the sender has the same key, a
	// delivery gives that Run and starts none.
	DedupeKey  string            `json:"dedupe_key,omitempty"`
	Attributes map[string]string `json:"attributes,omitempty"`
}

// GenericWebhookAnswer is the 202 answer of the generic webhook: the Run
// that the delivery started, or the Run that it gives because of its
// delivery id or its dedupe_key (Started false).
type GenericWebhookAnswer struct {
	RunID   string `json:"run_id"`
	URL     string `json:"url"`
	Started bool   `json:"started"`
}

// Schedule is a Project's schedule: it starts a Run at each fire time of
// its cron expression in its time zone.
type Schedule struct {
	ID string `json:"id"`
	// Project is the Project's slug in SolidTrace.
	Project string `json:"project"`
	Name    string `json:"name"`
	// Cron is a five-field cron expression: minute, hour, day of the
	// month, month and day of the week.
	Cron string `json:"cron"`
	// TimeZone is an IANA time zone, such as Europe/Berlin.
	TimeZone string `json:"time_zone"`
	Prompt   string `json:"prompt"`
	// BaseBranch is the branch that its Runs start from ("" is the
	// Project's default base branch).
	BaseBranch string `json:"base_branch"`
	Paused     bool   `json:"paused"`
	// NextAt is the next fire time (nil while the schedule is paused).
	NextAt *time.Time `json:"next_at"`
	// LastRun is the last Run that the schedule started (nil for none).
	LastRun   *ScheduleRun `json:"last_run"`
	CreatedAt time.Time    `json:"created_at"`
	CreatedBy Person       `json:"created_by"`
	UpdatedAt time.Time    `json:"updated_at"`
	UpdatedBy Person       `json:"updated_by"`
}

// ScheduleRun is a Run that a schedule started for the fire time FiredAt.
type ScheduleRun struct {
	ID      string    `json:"id"`
	State   string    `json:"state"`
	FiredAt time.Time `json:"fired_at"`
}

// SaveSchedule is the body of a new schedule. An empty TimeZone is UTC.
type SaveSchedule struct {
	Project    string `json:"project"`
	Name       string `json:"name"`
	Cron       string `json:"cron"`
	TimeZone   string `json:"time_zone"`
	Prompt     string `json:"prompt"`
	BaseBranch string `json:"base_branch"`
}

// UpdateSchedule is the body of a change to a schedule: each value that is
// not nil replaces the schedule's value.
type UpdateSchedule struct {
	Name       *string `json:"name,omitempty"`
	Cron       *string `json:"cron,omitempty"`
	TimeZone   *string `json:"time_zone,omitempty"`
	Prompt     *string `json:"prompt,omitempty"`
	BaseBranch *string `json:"base_branch,omitempty"`
}

// Schedules is the answer of a list of schedules, by Project and name.
type Schedules struct {
	Schedules []Schedule `json:"schedules"`
}

// The limits of a Project's Factory memory. A memory file has a plain
// name that ends in .md and is not MemoryIndex.
const (
	MaxMemoryFiles    = 200
	MaxMemoryFileSize = 64 << 10
	MaxMemoryName     = 64
	// MaxMemoryIndex is the largest made MemoryIndex. Claude Code loads
	// only about the first 24.4 KB of MEMORY.md (measured with 200 files),
	// so a longer index hides its last files from the Run.
	MaxMemoryIndex = 24000
	// MaxMemorySave is the largest body of the wrapper's save call: each
	// file at its limit as JSON writes usual text (jsonEscapeUsual), and
	// 1 MB for the names, the base versions and the deletes. The wrapper
	// sends a larger save in more calls.
	MaxMemorySave = MaxMemoryFiles*(jsonEscapeUsual*MaxMemoryFileSize) + 1<<20
	// MaxMemoryChanges is the most changes of one save call.
	MaxMemoryChanges = 2 * MaxMemoryFiles
	// MaxRunMemoryVersions is the most versions that one Run writes.
	MaxRunMemoryVersions = 2000
	// MaxPersonMemoryVersions is the most versions that one person writes
	// in one Project in a rolling day (the 24 hours before the write).
	MaxPersonMemoryVersions = 1000
	// MaxMemoryHistory is the most versions that the read of one memory
	// file gives, newest first: at most MaxMemoryHistory ×
	// MaxMemoryFileSize (6.4 MB) of text, which the file's page and an MCP
	// answer can show.
	MaxMemoryHistory = 100
	// MemoryIndex is the index that the Dispatcher makes from the memory
	// files at each read. Nobody writes it.
	MemoryIndex = "MEMORY.md"
)

// JSONEscapeMost is the most bytes that Go's encoding/json writes for one
// byte of UTF-8 text: it writes < > & and most control characters as 6
// bytes (\u003c).
const JSONEscapeMost = 6

// jsonEscapeUsual is the most bytes that Go's encoding/json writes for one
// byte of text with no < > & and no control characters other than \n \r
// \t: " \ and those three are 2 bytes (\"), and U+2028 and U+2029 are 6
// bytes for 3.
const jsonEscapeUsual = 2

// The kinds of a MemoryWriter.
const (
	MemoryWriterRun    = "run"
	MemoryWriterPerson = "person"
)

// MemoryWriter is who wrote a version of a memory file: an Execution of a
// Run (Kind MemoryWriterRun), or a person in Console or over MCP (Kind
// MemoryWriterPerson).
type MemoryWriter struct {
	Kind        string  `json:"kind"`
	RunID       string  `json:"run_id,omitempty"`
	ExecutionID string  `json:"execution_id,omitempty"`
	Person      *Person `json:"person,omitempty"`
}

// MemoryVersion is one version of a memory file. Each change makes a
// new version. A delete is a version with Deleted and no text. Nothing
// changes the history.
type MemoryVersion struct {
	// Project is the slug that the Factory settings last saw.
	Project string `json:"project"`
	Name    string `json:"name"`
	Version int    `json:"version"`
	Deleted bool   `json:"deleted,omitempty"`
	// Text is the file's text (only the read of one memory file gives it).
	Text string `json:"text,omitempty"`
	// Hash is the hex SHA-256 of the text ("" for a delete).
	Hash      string       `json:"hash"`
	WrittenAt time.Time    `json:"written_at"`
	Writer    MemoryWriter `json:"writer"`
	// BaseVersion is the version that the writer started from (0 for a
	// file that the writer did not have).
	BaseVersion int `json:"base_version"`
}

// MemoryFile is the current version of one memory file.
type MemoryFile struct {
	// Project is the slug that the Factory settings last saw, and
	// ProjectID the SolidTrace Project id.
	Project   string `json:"project"`
	ProjectID string `json:"project_id"`
	Name      string `json:"name"`
	// Description is the description in the file's frontmatter, else the
	// first line of the file that is not empty.
	Description string `json:"description"`
	Version     int    `json:"version"`
	Hash        string `json:"hash"`
	// Text is the file's text (the list does not give it).
	Text string `json:"text,omitempty"`
	// AddedAt and AddedBy are of the first version after the last delete.
	AddedAt   time.Time    `json:"added_at"`
	AddedBy   MemoryWriter `json:"added_by"`
	ChangedAt time.Time    `json:"changed_at"`
	ChangedBy MemoryWriter `json:"changed_by"`
	// TwoWriters is the mark of two writers: a writer changed the file
	// from a version that was not the current one, and the history keeps
	// the two versions. A Run's later change keeps the mark. A person's
	// save clears it.
	TwoWriters bool `json:"two_writers"`
}

// MemoryList is the answer of a list of the Factory memory of the
// Organization's Projects, or of one Project, by Project and name.
type MemoryList struct {
	Files []MemoryFile `json:"files"`
	// Index is the made MemoryIndex of the Project of the filter ("" with
	// no filter).
	Index string `json:"index,omitempty"`
}

// Memory is the answer of the read of one memory file: its current
// version (nil after a delete), and its newest versions with their text,
// newest first, at most MaxMemoryHistory.
type Memory struct {
	Current *MemoryFile     `json:"current"`
	History []MemoryVersion `json:"history"`
	// OlderVersions is true when the file has versions that are older
	// than the versions of History.
	OlderVersions bool `json:"older_versions,omitempty"`
}

// SaveMemory is the body of a new memory file (Name and Text), or of a
// change to a memory file (Text, and BaseVersion if given). A person's
// change starts from the current version.
type SaveMemory struct {
	Name string `json:"name,omitempty"`
	Text string `json:"text"`
	// BaseVersion is the version that the person opened, for a change.
	// When it is not the current version, the Dispatcher refuses the
	// change with 409, so that the change does not replace a newer
	// version that the person did not see. Without it, the change
	// replaces the current version.
	BaseVersion *int `json:"base_version,omitempty"`
}

// MemoryDownload is the answer of the wrapper's memory call: the current
// memory files of the Execution's Project with their text, by name, and
// the made MemoryIndex.
type MemoryDownload struct {
	Files []MemoryFile `json:"files"`
	Index string       `json:"index"`
}

// MemoryChange is one change in the wrapper's save call: a new text of
// the file, or a delete (Delete true and no text). BaseVersion is the
// version that the wrapper restored or last saved (0 for a new file).
type MemoryChange struct {
	Name        string `json:"name"`
	BaseVersion int    `json:"base_version"`
	Text        string `json:"text,omitempty"`
	Delete      bool   `json:"delete,omitempty"`
}

// MemorySave is the body of the wrapper's save call.
type MemorySave struct {
	Files []MemoryChange `json:"files"`
}

// MemorySaved is the answer of the wrapper's save call: one result for
// each change, in the same order, and ProjectFiles, the number of current
// files of the Project after the save. Other writers change that number,
// so the wrapper takes it from each answer.
type MemorySaved struct {
	Files        []MemorySaveResult `json:"files"`
	ProjectFiles int                `json:"project_files"`
}

// MemorySaveResult is the result of one change: the version that the
// change made or found, or Error, which says why the Dispatcher refused
// the change. A change that is the Execution's last change of the file,
// from the same base, and a change with the text of the current version,
// make no new version. Thus a retry after a lost answer gets the same
// version. A
// delete from a version that is not the current one is refused, and so
// is a change of a file that was deleted after its base version.
type MemorySaveResult struct {
	Name    string `json:"name"`
	Version int    `json:"version,omitempty"`
	Hash    string `json:"hash,omitempty"`
	Error   string `json:"error,omitempty"`
	// TryAgain is true when the change can go again with no change: the
	// Project has MaxMemoryFiles files, and a delete can make room.
	TryAgain bool `json:"try_again,omitempty"`
}

// Runs is the answer of a list, newest first.
type Runs struct {
	Runs []Run `json:"runs"`
}

// The rows of ListRows with no RunFilter.Limit, and the largest Limit.
const (
	DefaultRunRows = 100
	MaxRunRows     = 500
)

// RunFilter selects the rows of ListRows. A zero From, To, Project, State
// or Active selects all.
type RunFilter struct {
	// From and To select the Runs that were made at or before To and whose
	// last event is at or after From.
	From, To time.Time
	// Project is a Project slug.
	Project string
	State   string
	// Active is true for only the Active Runs.
	Active bool
	// Limit is 1 to MaxRunRows (0 is DefaultRunRows).
	Limit int
}

// RunRow is one Run of the list for Console, with no prompt.
type RunRow struct {
	ID     string `json:"id"`
	State  string `json:"state"`
	Reason string `json:"reason"`
	// Active is false for a Run whose PR has an outcome, also before the
	// Run is closed: Run.Active is true until the close.
	Active      bool    `json:"active"`
	Closed      bool    `json:"closed"`
	Kind        RunKind `json:"kind"`
	MachineKind string  `json:"machine_kind,omitempty"`
	VM          string  `json:"vm,omitempty"`
	Project     string  `json:"project"`
	Repository  string  `json:"repository"`
	Folder      string  `json:"folder"`
	BaseBranch  string  `json:"base_branch"`
	Trigger     string  `json:"trigger"`
	Title       string  `json:"title"`
	// StartedBy has the Kind person for a person.
	StartedBy      Person    `json:"started_by"`
	PRURL          string    `json:"pr_url"`
	PROutcome      string    `json:"pr_outcome"`
	ExecutionCount int       `json:"execution_count"`
	LastEventAt    time.Time `json:"last_event_at"`
	// LastEventEstimated is true when the last event is from before the
	// Dispatcher recorded its time.
	LastEventEstimated bool `json:"last_event_estimated"`
	// Summary and Question are only in the row of a Run that waits on a
	// person because its agent asked a question.
	Summary     string `json:"summary,omitempty"`
	Question    string `json:"question,omitempty"`
	Stage       string `json:"stage"`
	TicketCount int    `json:"ticket_count"`
	TicketsDone int    `json:"tickets_done"`
	// Subagents are the subagents that work now, oldest first.
	Subagents []Subagent `json:"subagents,omitempty"`
	URL       string     `json:"url"`
}

// The kinds of a SubagentEvent.
const (
	SubagentStart = "start"
	// SubagentLink gives the two ids of a subagent, and changes no time.
	SubagentLink = "link"
	SubagentStop = "stop"
)

// SubagentEvent is what one hook of the harness tells about one subagent. The
// hooks send it to the wrapper on the agent's socket, and the wrapper sends it
// to the Dispatcher. It has at least one of the two ids, and no prompt and no
// answer of the subagent.
type SubagentEvent struct {
	Kind string `json:"kind"`
	// ToolUseID is the id of the Agent tool call that started the subagent.
	ToolUseID   string `json:"tool_use_id,omitempty"`
	AgentID     string `json:"agent_id,omitempty"`
	Description string `json:"description,omitempty"`
	AgentType   string `json:"agent_type,omitempty"`
	// AskedModel is the model that the agent asked for, and Model the one
	// that ran.
	AskedModel string `json:"asked_model,omitempty"`
	Model      string `json:"model,omitempty"`
	// At is the start of the hook's process, on the clock of the VM.
	At time.Time `json:"at"`
}

// Subagent is one subagent that a Run's agent started.
type Subagent struct {
	ExecutionID string `json:"execution_id"`
	Description string `json:"description"`
	AgentType   string `json:"agent_type"`
	Model       string `json:"model"`
	// Ticket is a Build ticket of the Run or "branch", and Role the role
	// in it. Both are "" when the description gives none.
	Ticket    string    `json:"ticket"`
	Role      string    `json:"role"`
	StartedAt time.Time `json:"started_at"`
	// EndedAt is nil while the subagent works.
	EndedAt *time.Time `json:"ended_at"`
	Working bool       `json:"working"`
}

// RunRows is the answer of GET /runs with a RunFilter: the Active Runs
// first, then the latest event first.
type RunRows struct {
	Runs []RunRow `json:"runs"`
	// More is always in the JSON: an answer without it is from a
	// Dispatcher from before the rows.
	More bool `json:"more"`
}

// Machines is the answer of GET /machines: the VMs that run now, for the dev
// environments and for the factory, the idle ones too.
type Machines struct {
	Machines []Machine `json:"machines"`
	// RunnerError says why the Runner did not give its machines. Then the
	// idle VMs are missing, and a lost VM can look like one in use.
	RunnerError string `json:"runner_error"`
}

// Machine is one VM.
type Machine struct {
	VM          string         `json:"vm"`
	MachineKind string         `json:"machine_kind"`
	Purpose     MachinePurpose `json:"purpose"`
	State       MachineState   `json:"state"`
	// Zone is "" when no Execution told it.
	Zone string `json:"zone,omitempty"`
	// Error is the create or delete error of a MachineStateFailed.
	Error string `json:"error,omitempty"`
	// CreatedAt is nil for a VM that the Dispatcher did not make.
	CreatedAt *time.Time `json:"created_at,omitempty"`
	// Run is nil for an idle VM, and for a VM of another Organization's Run.
	Run *MachineRun `json:"run,omitempty"`
}

type MachineRun struct {
	ID    string  `json:"id"`
	Title string  `json:"title"`
	Kind  RunKind `json:"kind"`
	State string  `json:"state"`
	// StartedBy has the Kind person for a person.
	StartedBy  Person    `json:"started_by"`
	Project    string    `json:"project"`
	BaseBranch string    `json:"base_branch"`
	StartedAt  time.Time `json:"started_at"`
}

type MachinePurpose string

const (
	// MachinePurposeAgent is a factory VM: the Runs of the agents use it one after
	// the other.
	MachinePurposeAgent MachinePurpose = "agent"
	// MachinePurposeEnvironment is the VM of a dev environment.
	MachinePurposeEnvironment MachinePurpose = "environment"
)

type MachineState string

const (
	MachineStateStarting MachineState = "starting"
	MachineStateInUse    MachineState = "in_use"
	MachineStateIdle     MachineState = "idle"
	// MachineStateLost is a VM that does not answer.
	MachineStateLost     MachineState = "lost"
	MachineStateDeleting MachineState = "deleting"
	// MachineStateFailed is the VM of a dev environment whose create or delete
	// failed. The Dispatcher tries it again.
	MachineStateFailed MachineState = "failed"
)

// RunDetail is the part of a Run that only the Run page and get_run read.
type RunDetail struct {
	Row RunRow `json:"row"`
	// Sessions are the ids of the Run's Agent sessions, oldest first.
	Sessions []string `json:"sessions"`
	// Reports has the last report of each Execution that has one, oldest
	// first. Only the last of them has its Checks.
	Reports []RunReport `json:"reports"`
	// EventsMissing is the count of the Run's first events that the
	// Dispatcher did not record.
	EventsMissing int64 `json:"events_missing"`
	// Events are the run events, as the Dispatcher sends them to
	// SolidTrace, in the order of run.seq.
	Events []json.RawMessage `json:"events"`
	// Outcome is nil while the Run has no PR outcome.
	Outcome *PROutcome `json:"outcome"`
}

// RunReport is a report of a Run.
type RunReport struct {
	ExecutionID string `json:"execution_id"`
	// SessionID is the Agent session that has the report's artifacts ("":
	// not recorded).
	SessionID string `json:"session_id"`
	// At is when the Dispatcher got the report (nil: not recorded).
	At *time.Time `json:"at"`
	Report
}

// PROutcome is the outcome row of a Run's PR.
type PROutcome struct {
	PRID int `json:"pr_id"`
	// Outcome is PRMerged or PRDeclined.
	Outcome    string    `json:"outcome"`
	RecordedAt time.Time `json:"recorded_at"`
	// Final is true when the Dispatcher reads no more facts of the PR. The
	// Revert can still change.
	Final bool `json:"final"`
	// OpenedAt and DecidedAt are nil when they are unknown.
	OpenedAt  *time.Time `json:"opened_at"`
	DecidedAt *time.Time `json:"decided_at"`
	// OpenSeconds is the time from OpenedAt to DecidedAt.
	OpenSeconds KnownCount `json:"open_seconds"`
	// PeopleCommits is the count of the commits that people pushed to the
	// PR after the agent's last commit.
	PeopleCommits KnownCount `json:"people_commits"`
	Revert        PRRevert   `json:"revert"`
}

// The states of a PRRevert.
const (
	// RevertNotMerged: the PR was declined.
	RevertNotMerged = "not_merged"
	// RevertWatching: the Dispatcher looks for a revert for 14 days after
	// the merge.
	RevertWatching = "watching"
	RevertFound    = "found"
	// RevertNone: the last search worked and found no revert.
	RevertNone = "none"
	// RevertUnknown: no search was possible, or the last one failed.
	RevertUnknown = "unknown"
)

// PRRevert is what the Dispatcher knows of a revert of a merged PR.
type PRRevert struct {
	State  string     `json:"state"`
	Commit string     `json:"commit"`
	At     *time.Time `json:"at"`
}

// Unknown is the JSON text of a KnownCount that is not known.
const Unknown = "unknown"

// KnownCount is a count that can be unknown. In JSON it is a number or
// Unknown, so that no reader takes an unknown count for a zero.
type KnownCount struct {
	Known bool
	N     int64
}

// Value is the number, or Unknown.
func (c KnownCount) Value() any {
	if !c.Known {
		return Unknown
	}
	return c.N
}

func (c KnownCount) MarshalJSON() ([]byte, error) { return json.Marshal(c.Value()) }

func (c *KnownCount) UnmarshalJSON(data []byte) error {
	if text := string(data); text == `"`+Unknown+`"` || text == "null" {
		*c = KnownCount{}
		return nil
	}
	var n int64
	if err := json.Unmarshal(data, &n); err != nil {
		return fmt.Errorf("a count is a number or %q: %w", Unknown, err)
	}
	*c = KnownCount{Known: true, N: n}
	return nil
}

// Problem is the body of an answer that is not a success.
type Problem struct {
	Error string `json:"error"`
	// MinimumVersion is the oldest solidtrace CLI that the Dispatcher
	// accepts, on a 426 to an older CLI.
	MinimumVersion string `json:"minimum_version,omitempty"`
}

// Status is the answer of GET /status: the Dispatcher's version, and
// whether SolidTrace accepts the Dispatcher's own token. It needs no
// token, so it can say when the Dispatcher cannot check tokens.
type Status struct {
	Version    string           `json:"version"`
	SolidTrace SolidTraceStatus `json:"solidtrace"`
}

// SolidTraceStatus is the state of the Dispatcher's link to SolidTrace.
type SolidTraceStatus struct {
	URL string `json:"url"`
	// TokenActive is true when SolidTrace accepts the Dispatcher's token.
	TokenActive bool `json:"token_active"`
	// Error says what is wrong when TokenActive is false.
	Error string `json:"error,omitempty"`
}

// Tokens gives the access token (signin.Source).
type Tokens interface {
	Token(ctx context.Context) (string, error)
	Refreshed(ctx context.Context, rejected string) (string, error)
}

// Client calls the Dispatcher at URL.
type Client struct {
	URL     string
	HTTP    *http.Client
	Tokens  Tokens
	Version string
}

// Error is an answer that is not a success.
type Error struct {
	Status  int
	Message string
	// MinimumVersion is the oldest CLI version that the Dispatcher
	// accepts, on a 426.
	MinimumVersion string
}

func (e *Error) Error() string {
	switch {
	case e.Status == http.StatusUpgradeRequired && e.MinimumVersion != "":
		return fmt.Sprintf("the Dispatcher refuses this solidtrace version: install solidtrace %s or later",
			e.MinimumVersion)
	case e.Status == http.StatusUnauthorized:
		return fmt.Sprintf("the Dispatcher refused the sign-in (%s): run 'solidtrace login' again", e.Message)
	case e.Message != "":
		return fmt.Sprintf("the Dispatcher answered %d: %s", e.Status, e.Message)
	default:
		return fmt.Sprintf("the Dispatcher answered %d", e.Status)
	}
}

// Start makes a queued Run.
func (c *Client) Start(ctx context.Context, start StartRun) (Run, error) {
	var run Run
	err := c.call(ctx, http.MethodPost, "/runs", start, &run)
	return run, err
}

// Get reads one Run.
func (c *Client) Get(ctx context.Context, id string) (Run, error) {
	var run Run
	err := c.call(ctx, http.MethodGet, "/runs/"+url.PathEscape(id), nil, &run)
	return run, err
}

// GetDetail reads one Run with its Detail.
func (c *Client) GetDetail(ctx context.Context, id string) (Run, error) {
	var run Run
	err := c.call(ctx, http.MethodGet, "/runs/"+url.PathEscape(id)+"?detail=1", nil, &run)
	return run, err
}

// Environments reads the dev environments that the token's person
// started and that are not ended (not stopped, done or failed), newest
// first, each with its Executions.
func (c *Client) Environments(ctx context.Context) ([]Run, error) {
	var runs Runs
	err := c.call(ctx, http.MethodGet, "/environments", nil, &runs)
	return runs.Runs, err
}

// ActiveRuns reads the token's person's Active Runs, newest first: the
// Runs that the person started, and the Runs with a take-over of the
// person that has not ended. A taken-over Run is one of them only while
// the person holds its take-over. They have no Executions. A Dispatcher
// from before the Run picker answers 404.
func (c *Client) ActiveRuns(ctx context.Context) ([]Run, error) {
	var runs Runs
	err := c.call(ctx, http.MethodGet, "/active-runs", nil, &runs)
	return runs.Runs, err
}

// List reads the Runs of the token's Organization, newest first.
func (c *Client) List(ctx context.Context) ([]Run, error) {
	var runs Runs
	err := c.call(ctx, http.MethodGet, "/runs", nil, &runs)
	return runs.Runs, err
}

// ListRows reads the rows of the Runs of the token's Organization. It
// always sends a limit: with no parameter, the Dispatcher answers as to
// List.
func (c *Client) ListRows(ctx context.Context, f RunFilter) (RunRows, error) {
	query := url.Values{"limit": {strconv.Itoa(cmp.Or(f.Limit, DefaultRunRows))}}
	for name, at := range map[string]time.Time{"from": f.From, "to": f.To} {
		if !at.IsZero() {
			query.Set(name, at.Format(time.RFC3339Nano))
		}
	}
	for name, value := range map[string]string{"project": f.Project, "state": f.State} {
		if value != "" {
			query.Set(name, value)
		}
	}
	if f.Active {
		query.Set("active", "1")
	}
	var rows RunRows
	err := c.call(ctx, http.MethodGet, "/runs?"+query.Encode(), nil, &rows)
	return rows, err
}

// Stop stops a Run. The Run is stopped at once, and its live Execution
// ends with the reason EndStopped.
func (c *Client) Stop(ctx context.Context, id string) (Run, error) {
	var run Run
	err := c.call(ctx, http.MethodPost, "/runs/"+url.PathEscape(id)+"/stop", nil, &run)
	return run, err
}

// TakeOver takes over a Run. A running Run's Execution ends, and a new
// Execution in the interactive form starts on the same machine. A Run
// that waits on a person, is done, failed or stopped is queued (Run.State)
// for a new Execution in the interactive form on a new machine. For a
// running Run, the answer's last Execution is the take-over Execution,
// with its VM and the command to attach.
func (c *Client) TakeOver(ctx context.Context, id string) (Run, error) {
	var run Run
	err := c.call(ctx, http.MethodPost, "/runs/"+url.PathEscape(id)+"/take-over", nil, &run)
	return run, err
}

// HandBack hands a taken-over Run back, with the message text or none:
// the take-over ends, and a headless Execution continues the Agent
// session with the message.
func (c *Client) HandBack(ctx context.Context, id, text string) (Run, error) {
	var run Run
	err := c.call(ctx, http.MethodPost, "/runs/"+url.PathEscape(id)+"/hand-back", HandBack{Text: text}, &run)
	return run, err
}

// Message sends a message to a Run. A running Run's agent gets it in its
// current turn, or in a new turn of the same Execution. A message to a
// Run that waits on a person, is done, failed or stopped queues the Run
// (MessageAccepted.Continued).
func (c *Client) Message(ctx context.Context, id, text string) (MessageAccepted, error) {
	var accepted MessageAccepted
	err := c.call(ctx, http.MethodPost, "/runs/"+url.PathEscape(id)+"/messages", SendMessage{Text: text}, &accepted)
	return accepted, err
}

// Interrupt interrupts the agent of a running Run. With a text, the agent
// gets it as a message in the same Execution; with none (""), the
// Execution ends and the Run waits on a person.
func (c *Client) Interrupt(ctx context.Context, id, text string) (InterruptAccepted, error) {
	var accepted InterruptAccepted
	err := c.call(ctx, http.MethodPost, "/runs/"+url.PathEscape(id)+"/interrupt", Interrupt{Text: text}, &accepted)
	return accepted, err
}

// SwitchAccount moves a Run that waits on an account limit to another
// free account: the Run is queued, and its next Execution continues its
// Agent session on that account. With no other account free, it is
// refused (409).
func (c *Client) SwitchAccount(ctx context.Context, id string) (AccountSwitched, error) {
	var switched AccountSwitched
	err := c.call(ctx, http.MethodPost, "/runs/"+url.PathEscape(id)+"/switch-account", nil, &switched)
	return switched, err
}

// Projects reads the Factory settings of the Organization's Projects.
func (c *Client) Projects(ctx context.Context) ([]FactorySettings, error) {
	var list ProjectList
	err := c.call(ctx, http.MethodGet, "/projects", nil, &list)
	return list.Projects, err
}

// Settings reads one Project's Factory settings.
func (c *Client) Settings(ctx context.Context, project string) (FactorySettings, error) {
	var settings FactorySettings
	err := c.call(ctx, http.MethodGet, "/projects/"+url.PathEscape(project)+"/settings", nil, &settings)
	return settings, err
}

// SaveSettings replaces a Project's Factory settings (an Admin only).
func (c *Client) SaveSettings(ctx context.Context, project string, save SaveFactorySettings) (FactorySettings, error) {
	var settings FactorySettings
	err := c.call(ctx, http.MethodPut, "/projects/"+url.PathEscape(project)+"/settings", save, &settings)
	return settings, err
}

// Connections reads the Organization's connections.
func (c *Client) Connections(ctx context.Context) ([]Connection, error) {
	var list Connections
	err := c.call(ctx, http.MethodGet, "/connections", nil, &list)
	return list.Connections, err
}

// SaveConnection makes a connection or replaces its token (an Admin only).
func (c *Client) SaveConnection(ctx context.Context, name string, save SaveConnection) (Connection, error) {
	var connection Connection
	err := c.call(ctx, http.MethodPut, "/connections/"+url.PathEscape(name), save, &connection)
	return connection, err
}

// InstallLinear makes a Linear connection from an approval of the Linear
// app, or replaces its tokens (an Admin only).
func (c *Client) InstallLinear(ctx context.Context, name string, install InstallLinear) (Connection, error) {
	var connection Connection
	err := c.call(ctx, http.MethodPut, "/connections/"+url.PathEscape(name)+"/linear", install, &connection)
	return connection, err
}

// SaveWebhookSecret makes or replaces a connection's webhook secret (an
// Admin only).
func (c *Client) SaveWebhookSecret(ctx context.Context, name, secret string) (Connection, error) {
	var connection Connection
	err := c.call(ctx, http.MethodPut, "/connections/"+url.PathEscape(name)+"/webhook-secret",
		SaveWebhookSecret{Secret: secret}, &connection)
	return connection, err
}

// Schedules reads the Organization's schedules, or the schedules of the
// Project with the slug project ("" is each Project).
func (c *Client) Schedules(ctx context.Context, project string) ([]Schedule, error) {
	var list Schedules
	path := "/schedules"
	if project != "" {
		path += "?project=" + url.QueryEscape(project)
	}
	err := c.call(ctx, http.MethodGet, path, nil, &list)
	return list.Schedules, err
}

// Schedule reads one schedule.
func (c *Client) Schedule(ctx context.Context, id string) (Schedule, error) {
	var schedule Schedule
	err := c.call(ctx, http.MethodGet, "/schedules/"+url.PathEscape(id), nil, &schedule)
	return schedule, err
}

// CreateSchedule makes a schedule.
func (c *Client) CreateSchedule(ctx context.Context, save SaveSchedule) (Schedule, error) {
	var schedule Schedule
	err := c.call(ctx, http.MethodPost, "/schedules", save, &schedule)
	return schedule, err
}

// UpdateSchedule changes each value of a schedule that update gives.
func (c *Client) UpdateSchedule(ctx context.Context, id string, update UpdateSchedule) (Schedule, error) {
	var schedule Schedule
	err := c.call(ctx, http.MethodPatch, "/schedules/"+url.PathEscape(id), update, &schedule)
	return schedule, err
}

// PauseSchedule stops a schedule's fire times until ContinueSchedule.
func (c *Client) PauseSchedule(ctx context.Context, id string) (Schedule, error) {
	var schedule Schedule
	err := c.call(ctx, http.MethodPost, "/schedules/"+url.PathEscape(id)+"/pause", nil, &schedule)
	return schedule, err
}

// ContinueSchedule starts a paused schedule's fire times again, from now.
func (c *Client) ContinueSchedule(ctx context.Context, id string) (Schedule, error) {
	var schedule Schedule
	err := c.call(ctx, http.MethodPost, "/schedules/"+url.PathEscape(id)+"/continue", nil, &schedule)
	return schedule, err
}

// DeleteSchedule deletes a schedule and gives it as it was. Its Runs
// continue.
func (c *Client) DeleteSchedule(ctx context.Context, id string) (Schedule, error) {
	var schedule Schedule
	err := c.call(ctx, http.MethodDelete, "/schedules/"+url.PathEscape(id), nil, &schedule)
	return schedule, err
}

// Senders reads the Organization's senders, with no secret.
func (c *Client) Senders(ctx context.Context) ([]Sender, error) {
	var list Senders
	err := c.call(ctx, http.MethodGet, "/senders", nil, &list)
	return list.Senders, err
}

// CreateSender makes a sender (an Admin only). The answer has its secret,
// which no later answer gives.
func (c *Client) CreateSender(ctx context.Context, save SaveSender) (NewSender, error) {
	var sender NewSender
	err := c.call(ctx, http.MethodPost, "/senders", save, &sender)
	return sender, err
}

func runSecretsPath(project string) string {
	return strings.Replace(RunSecretsPath, "{project}", url.PathEscape(project), 1)
}

// RunSecrets lists a Project's Run secrets, with no value.
func (c *Client) RunSecrets(ctx context.Context, project string) ([]RunSecret, error) {
	var list RunSecrets
	err := c.call(ctx, http.MethodGet, runSecretsPath(project), nil, &list)
	return list.Secrets, err
}

// SetRunSecret sets a Project's Run secret name to value, or replaces
// its value (an Admin only).
func (c *Client) SetRunSecret(ctx context.Context, project, name, value string) error {
	return c.call(ctx, http.MethodPut, runSecretsPath(project)+"/"+url.PathEscape(name), SetRunSecret{Value: value}, nil)
}

// DeleteRunSecret deletes a Project's Run secret name (an Admin only).
func (c *Client) DeleteRunSecret(ctx context.Context, project, name string) error {
	return c.call(ctx, http.MethodDelete, runSecretsPath(project)+"/"+url.PathEscape(name), nil, nil)
}

// DeleteSender deletes a sender (an Admin only). Its webhook URL then
// gets 404.
func (c *Client) DeleteSender(ctx context.Context, id string) error {
	return c.call(ctx, http.MethodDelete, "/senders/"+url.PathEscape(id), nil, nil)
}

// SaveTrackerSettings replaces the settings of a tracker connection (an
// Admin only).
func (c *Client) SaveTrackerSettings(ctx context.Context, name string, save TrackerSettings) (Connection, error) {
	var connection Connection
	err := c.call(ctx, http.MethodPut, "/connections/"+url.PathEscape(name)+"/tracker", save, &connection)
	return connection, err
}

func (c *Client) call(ctx context.Context, method, path string, body, into any) error {
	var payload []byte
	if body != nil {
		var err error
		if payload, err = json.Marshal(body); err != nil {
			return err
		}
	}
	token, err := c.Tokens.Token(ctx)
	if err != nil {
		return err
	}
	resp, err := c.send(ctx, method, path, payload, token)
	if err != nil {
		return err
	}
	if resp.StatusCode == http.StatusUnauthorized {
		resp.Body.Close()
		if token, err = c.Tokens.Refreshed(ctx, token); err != nil {
			return err
		}
		if resp, err = c.send(ctx, method, path, payload, token); err != nil {
			return err
		}
	}
	defer resp.Body.Close()
	answer, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode/100 != 2 {
		var problem Problem
		_ = json.Unmarshal(answer, &problem)
		return &Error{Status: resp.StatusCode, Message: problem.Error, MinimumVersion: problem.MinimumVersion}
	}
	if into == nil {
		return nil
	}
	if err := json.Unmarshal(answer, into); err != nil {
		return fmt.Errorf("read the Dispatcher's answer to %s %s: %w", method, path, err)
	}
	return nil
}

func (c *Client) send(ctx context.Context, method, path string, body []byte, token string) (*http.Response, error) {
	if c.URL == "" {
		return nil, errors.New("no Dispatcher URL")
	}
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(c.URL, "/")+Path+path, reader)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "solidtrace/"+c.Version)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("reach the Dispatcher at %s: %w", c.URL, err)
	}
	return resp, nil
}

// The Run stages, in order (a Run's stage). "" is a Run with no Run stage.
const (
	RunStageCriteria    = "criteria"
	RunStageDesign      = "design"
	RunStageBuild       = "build"
	RunStageFinalReview = "final_review"
	RunStagePR          = "pr"
)

// The ticket stages (BuildTicket.Stage). TicketDone and TicketDropped are
// end stages.
const (
	TicketContract = "contract"
	TicketBuild    = "build"
	TicketVerify   = "verify"
	TicketCleanUp  = "clean_up"
	TicketReview   = "review"
	TicketFixing   = "fixing"
	TicketDone     = "done"
	TicketDropped  = "dropped"
)

func EndTicketStage(stage string) bool {
	return stage == TicketDone || stage == TicketDropped
}

// The ticket events (TicketEvent.Event). Each names the step that ended.
const (
	EventAdd      = "add"
	EventContract = "contract"
	EventRed      = "red"
	EventGuard    = "guard"
	EventFail     = "fail"
	EventVerified = "verified"
	EventCleaned  = "cleaned"
	EventFix      = "fix"
	EventFixed    = "fixed"
	EventDone     = "done"
	EventDrop     = "drop"
)

// The events of the rows that the Dispatcher writes for a rule (StageChange.Event).
// EventRule is the move of the Run stage after a change of a Build ticket.
// EventPR is the move of the Run stage to pr at a pr call.
const (
	EventRule = "rule"
	EventPR   = "pr"
)

const (
	// StageActorAgent is an agent. Its Person.ID is the Execution's id.
	StageActorAgent = "agent"
	// StageActorDispatcher is a rule of the Dispatcher.
	StageActorDispatcher = "dispatcher"
)

// StageEvent is the body of 'solidtrace stage STAGE': socket POST /stage,
// Dispatcher POST /executions/{id}/stage.
type StageEvent struct {
	Stage string `json:"stage"`
}

// TicketEvent is the body of 'solidtrace ticket ID EVENT': socket POST
// /ticket, Dispatcher POST /executions/{id}/ticket.
type TicketEvent struct {
	Ticket          string   `json:"ticket"`
	Event           string   `json:"event"`
	Title           string   `json:"title,omitempty"`
	ContractCommits []string `json:"contract_commits,omitempty"`
	TestCommands    []string `json:"test_commands,omitempty"`
}

// StageAnswer is the answer to a stage or a ticket call. Applied false is
// an illegal change: the Dispatcher kept it as a not-applied row.
type StageAnswer struct {
	Applied bool        `json:"applied"`
	Change  StageChange `json:"change"`
	// Stage is the Run stage after the call.
	Stage string `json:"stage"`
	// Ticket is the ticket after a ticket call (nil: no such ticket).
	Ticket *BuildTicket `json:"ticket,omitempty"`
}

// Stages is the answer to 'solidtrace status': socket POST /status,
// Dispatcher POST /executions/{id}/stages.
type Stages struct {
	Stage   string        `json:"stage"`
	Tickets []BuildTicket `json:"tickets"`
}

// BuildTicket is one Build ticket of a Run, with its stage and its checks.
type BuildTicket struct {
	ID              string    `json:"id"`
	Title           string    `json:"title"`
	Stage           string    `json:"stage"`
	FailCount       int       `json:"fail_count"`
	ContractCommits []string  `json:"contract_commits"`
	TestCommands    []string  `json:"test_commands"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
	// LastCheck is only in the Run read: the newest check of one of the
	// ticket's test commands at the Run's head commit (nil: none).
	LastCheck *CheckResult `json:"last_check,omitempty"`
}

// StageChange is one row of the log of stage changes of a Run: a change of
// the Run stage or of a Build ticket, applied or not.
type StageChange struct {
	// Ticket is "" for a change of the Run stage.
	Ticket string `json:"ticket,omitempty"`
	Event  string `json:"event"`
	// From is "" for none.
	From string `json:"from"`
	// To is, when the change was not applied, the asked stage of a stage
	// call, else "".
	To      string `json:"to"`
	Applied bool   `json:"applied"`
	// Reason is why the change was not applied.
	Reason string `json:"reason,omitempty"`
	// Actor has Kind StageActorAgent or StageActorDispatcher.
	Actor Person    `json:"actor"`
	At    time.Time `json:"at"`
}

// TicketStage is a Build ticket's id and its stage.
type TicketStage struct {
	ID    string `json:"id"`
	Stage string `json:"stage"`
}

// The items of a GateItem, in the order of a list of them.
const (
	GateNoHead       = "no_head"
	GateNoRecord     = "no_record"
	GateNoReview     = "no_review"
	GateRecordCommit = "record_commit"
	GateUndecided    = "undecided"
	GateNoCheck      = "no_check"
	GateOpenTickets  = "open_tickets"
)

// GateItem is one thing that the PR gate misses, and its repair.
type GateItem struct {
	Item   string `json:"item"`
	Text   string `json:"text"`
	Repair string `json:"repair"`
}

// WouldRefuse is what the PR gate misses at one pr call. The call was
// refused only when Refused is true.
type WouldRefuse struct {
	ExecutionID string `json:"execution_id"`
	HeadCommit  string `json:"head_commit"`
	// OpenTickets are the tickets that are not done or dropped.
	OpenTickets []TicketStage `json:"open_tickets"`
	// NoCheckPassed is true when no clean check passed at HeadCommit.
	NoCheckPassed bool `json:"no_check_passed"`
	// Missing is what the gate misses, empty when it misses nothing.
	Missing []GateItem `json:"missing"`
	// Refuses is true when Missing is not empty.
	Refuses bool `json:"refuses"`
	// Refused is true when the Dispatcher opened no PR because of Missing.
	Refused bool      `json:"refused"`
	At      time.Time `json:"at"`
}

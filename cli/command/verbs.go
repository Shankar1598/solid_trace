package command

import (
	"context"
	"strconv"

	"github.com/solidtrace/cli/agentapi"
	"github.com/solidtrace/cli/agenttask"
)

var verbs []verb

func init() {
	verbs = []verb{
		{
			name:     "login",
			synopsis: "login [--device] [--default] [Console URL]  Sign in to SolidTrace",
			run:      login,
			help: `solidtrace login [--device] [--default] [--ingest-url URL] [Console URL]
    Sign in through SolidTrace in your browser, or with a code (--device)
    on a machine with no browser. The CLI gets the Ingest URL from
    Console. --ingest-url sets a different Ingest URL. An older Console
    does not give the Ingest URL, so the first sign-in to it needs
    --ingest-url.
    The CLI keeps one sign-in for each Organization. A sign-in to a new
    Organization adds one, and a sign-in to a known Organization
    replaces it. The first sign-in is the default; --default makes this
    one the default. Capture uploads with the default sign-in only.
    Other commands use the default sign-in, or the sign-in of
    --org SLUG (or SOLIDTRACE_ORG). A command with a RUN_ID and no
    --org asks the default Organization's Dispatcher first. The command
    asks the other sign-ins, in slug order, when the default
    Organization says that it has no such Run, or when the CLI cannot
    ask the default Organization. For example, the default Organization
    has no Dispatcher URL, or its sign-in ended. The command goes on
    past an Organization that it cannot ask. It reads the Run from each
    other Dispatcher, and sends the action or the message only to the
    Organization that has the Run. When the default Organization's
    Dispatcher fails (for example, with a 5xx answer), the command
    stops: give --org SLUG to ask another Organization.
    In check, start, message, interrupt and hand-back, give --org
    before the command, the prompt or the message. An --org in them
    stays in their text.
`,
		},
		{
			name:     "logout",
			synopsis: "logout  Remove a sign-in from this machine",
			run:      logout,
			help: `solidtrace logout [--org SLUG]
    Remove the default sign-in, or the sign-in of --org SLUG, from this
    machine. When it was the default, the first other signed-in sign-in
    in slug order becomes the default.
`,
		},
		{
			name:     "capture",
			synopsis: "capture [--detach] | capture status [--all]  Upload Agent sessions (the plugin's hooks), or show whether capture works",
			run:      captureCommand,
			help: `solidtrace capture
    Upload the new bytes of the Agent session that the Claude Code hook
    input on stdin names, when its repository is captured. It always
    exits 0; a failure goes to capture.log in the config directory. At
    SessionStart it sweeps each Agent session on the machine and sends
    what was not sent.
solidtrace capture --detach
    The same, in the background: it reads the hook input, starts
    solidtrace capture with it, and returns at once. The hooks of the
    SolidTrace plugin for Claude Code run this. PostToolUse starts at
    most one capture in 30 seconds for each Agent session. At
    SessionStart in a captured repository, it also prints the home view
    of solidtrace as the agent's context, from the files on this machine
    (not in a Run), with no upload counts. Where an Admin turned on the
    task list of the repository, the instruction to keep the Agent tasks
    comes first.
solidtrace capture status [--all]
    Show whether capture works on this machine: each setup step (the
    sign-in, the Claude Code plugin, the captured repositories list and
    the uploads) as done, waiting or not done, with what to do, and a
    count of the Agent sessions on this machine as uploaded, not
    captured, failed or not checked yet. --all lists each Agent session.
`,
		},
		{
			name:     "auto-update",
			synopsis: "auto-update on|off  Turn auto-update of the CLI and the plugin on or off",
			run:      func(_ context.Context, args []string, env Env) int { return autoUpdateCommand(args, env) },
			help: `solidtrace auto-update on|off
    Turn auto-update on or off on this machine (default off). When it
    is on, the background capture compares the release of your
    SolidTrace instance with this solidtrace after each upload. When the
    instance's release is newer, the capture runs the setup script of
    that release, in the folder of this solidtrace: it installs the
    solidtrace CLI, the marketplace and the solidtrace plugin of that
    release. It tries at most one time each hour, and never installs an
    older release or a build that is not a release. Its output goes to
    capture.log in the config directory. The new plugin loads in the
    next Claude Code session, or after /reload-plugins. capture status
    shows the setting.
`,
		},
		{
			name:     "update",
			synopsis: "update  Install the CLI and the plugin of your SolidTrace instance's release now",
			run:      updateCommand,
			help: `solidtrace update
    Install the release of your SolidTrace instance now: the solidtrace
    CLI, the marketplace and the solidtrace plugin, with the setup script
    of that release, in the folder of this solidtrace. It asks the
    instance of the default sign-in (or of --org) for its release. At
    the same release, it installs it again, so a plugin that is missing
    or at another release is fixed. It works also with auto-update off,
    and never installs an older release or a build that is not a
    release. The new plugin loads in the next Claude Code session, or
    after /reload-plugins.
`,
		},
		{
			name:     "bitbucket",
			synopsis: "bitbucket login  Save your Bitbucket email and API token for open-pr and update-pr",
			run:      bitbucket,
			help: `solidtrace bitbucket login
    Save your Bitbucket email and API token, for open-pr and update-pr
    on bitbucket.org. It tells you where to make the token, and reads
    the email and the token (with no echo) from the terminal, not from
    stdin. It checks them with Bitbucket, and then sets BITBUCKET_EMAIL
    and BITBUCKET_TOKEN in env of Claude Code's settings.json
    (CLAUDE_CONFIG_DIR, else ~/.claude). It keeps the other settings and
    the mode of the file, and never prints the token. With no terminal
    (such as a ! command in Claude Code), it stops: run it in a terminal.
`,
		},
		{
			name:     "resume",
			synopsis: "resume SESSION_ID  Continue an Agent session of your Organization",
			run:      resume,
			help: `solidtrace resume SESSION_ID [--print] [-- CLAUDE_ARGS...]
    Continue an Agent session of your Organization. Run it in a
    checkout of the repository of the Agent session. When this machine
    has the Agent session, and the folder where it started, resume
    starts claude --resume SESSION_ID in that folder, with the same id.
    Else it downloads the Agent session from SolidTrace into a
    temporary folder, and starts a new Agent session from its history
    (claude --resume <transcript> --fork-session) in the folder of the
    Agent session. The first Agent session does not change. When the
    checkout is not on the branch of the Agent session, resume tells
    you how to get the branch. SolidTrace does not have work that was
    not pushed. Arguments after -- go to claude. --print prints the
    command and its folder, and does not start Claude Code. A download
    needs a sign-in with sessions:download. With an older sign-in, run
    solidtrace login again.
`,
		},
		{
			name:     "start",
			synopsis: "start PROMPT  Start a Run",
			run:      start,
			help: `solidtrace start [--project PROJECT] [--branch BRANCH] [--interactive [--no-attach]]
        [--model MODEL] [--effort EFFORT] [--dispatcher URL] PROMPT
    Start a Run: an agent works on PROMPT with the Factory settings of
    PROJECT. With no --project, the Project is the one whose Factory
    settings name the current git repository and a folder that holds
    the current folder (the deepest folder wins). It prints the Run's
    id and its link in Console. With --interactive, the Run starts in
    a terminal that you attach to, with no headless agent first: the
    agent works on PROMPT there. The command waits until the terminal
    is ready, and attaches you to it, as take-over does. While it
    waits, it shows each start step with its time, and the Run's
    reason while the Run is queued. With --no-attach, or when
    stdin or stdout is not a terminal, it waits until the Execution
    runs, and prints the machine and the attach command. When you exit
    the Agent session, the Run ends as a take-over does.
    --model, such as sonnet, and --effort, one of low, medium, high,
    xhigh and max, apply to each Execution of the Run. Each one has
    priority over the model or the effort of the factory file,
    separately: with --model only, the factory file's effort applies.
    Each Dispatcher verb uses the Dispatcher URL of the Organization of
    the sign-in, which an Instance admin sets in Console, in Settings →
    Instance. --dispatcher URL uses another Dispatcher for one command
    only.
`,
		},
		{
			name:     "env",
			synopsis: "env start|list|shell|herdr  Start a dev environment (a shell on a new VM), list yours, open a shell, add it to Herdr",
			run:      envCommand,
			help: `solidtrace env start --region REGION [--project PROJECT] [--branch BRANCH] [--fresh] [--no-attach]
        [--dispatcher URL]
    Start a dev environment: a new VM of the environment machine kind
    REGION (its name, or the region at the end of one kind's name, such
    as us-east1), with the repository of PROJECT cloned on a new
    branch from BRANCH, the setup command of the factory file's
    [environment], and your shell. With no --project, the Project is
    the one whose Factory settings name the current git repository. It
    prints the Run's id and link, waits until the shell is ready, and
    attaches you to it. While it waits, it shows each start step
    (queued, VM created, placed, started, cloned, setup returned, shell
    ready) with its time, and the Run's reason while the Run is queued,
    such as a VM that its create command cannot make yet. On a terminal,
    it draws these start steps again each second; else it prints one
    line for each change. When you leave the shell (Ctrl-\), the dev
    environment goes on: solidtrace attach RUN_ID attaches you again.
    When the setup command fails, you still get the shell, and its
    first line says where the setup command's output is. With
    --no-attach, or when stdin or stdout is not a terminal, it prints
    the attach command when the shell is ready, and does not run it.
    When the shell is ready and hc (Herdr) is on PATH, it first does
    what solidtrace env herdr does: it adds the VM to Herdr and starts
    claude in the checkout. When a Herdr step fails, it gives the
    error and the hc commands, and the dev environment runs. With no
    hc on PATH, it says to run solidtrace env herdr RUN_ID later. The
    dev environment ends at a stop (solidtrace stop RUN_ID), after its
    idle limit with no one attached or logged in (default 1 hour), or
    at its total limit (default 12 hours), with a warning in the shell
    10 minutes before.
    The checkout, your home and the Docker data are on the dev
    environment's data disk. At the end, the work that you did not
    commit is saved to the Run's WIP ref, the VM is deleted, and the
    data disk stays. The next dev environment of the same Project,
    BRANCH and REGION gets that disk, with the checkout, the home and
    the Docker data as you left them, and its shell says so. A data
    disk that no dev environment uses is deleted after 30 days (by
    default). A dev environment on a new data disk (your first one, or
    a second one at the same time) clones the repository and restores
    the work of the last save. When BRANCH has commits that came after
    the save, the work comes back on top of them with a 3-way merge; a
    conflict keeps it in the Run's WIP ref with -kept at its end. With
    --fresh, it starts on a new empty data disk and restores nothing;
    the old data disk stays until its delete time.
solidtrace env list [--dispatcher URL]
    List your dev environments that are not ended, newest first, with
    the machine kind, the branch that each started from, the Run's
    state, if the shell is ready, and the data disk. Attach to one with
    solidtrace attach.
solidtrace env shell [--root] [--dispatcher URL] [RUN_ID]
    Open one more shell on the dev environment's VM, apart from the
    shell that solidtrace attach attaches to: a login shell of the run
    user, in the checkout. It waits as solidtrace attach does. With
    --root, a root shell (sudo -i): it needs the role
    roles/compute.osAdminLogin on the VM, which the operator gives.
    When stdin or stdout is not a terminal, it does not wait: it
    prints the command at once, and says if the shell is ready.
solidtrace env herdr [--remove] [--dispatcher URL] [RUN_ID]
    Add the dev environment's VM to Herdr on this computer, as a
    machine with the VM's name (env-<name>-RUN_ID), when its shell is
    ready, and start claude in the checkout in it (hc run --on <vm>
    --name claude --no-parent --bg bash -lic claude). claude continues
    when the terminal that ran the command ends. When claude already
    runs there, it says so. It removes a machine of the same name first (a
    new VM needs a new command), the other machines of RUN_ID (an
    earlier VM), and the env-* machines whose dev environment the
    Dispatcher gives as done, failed or stopped. Other env-* machines
    stay, also when the Dispatcher does not know their Run. When
    gcloud is on PATH, the via of the machine puts the folder of
    gcloud first on PATH, because the PATH of the Herdr app can lack
    it. It prints the command that removes the machine. With no hc on
    PATH, it prints the commands. With --remove, it removes the
    machines of RUN_ID.
` + runPickerHelp(environmentPick("env"), "your dev environments"),
		},
		{
			name:     "stop",
			synopsis: "stop [RUN_ID]  Stop a Run",
			run:      stop,
			help: `solidtrace stop [--dispatcher URL] [RUN_ID]
    Stop a Run that is queued, running, or waiting on a person or an
    account limit. The Run is stopped at once; its agent is
    interrupted and its Execution ends. A message continues a stopped
    Run.
` + runPickerHelp(stopPick, "your Runs that you can stop"),
		},
		{
			name:     "switch-account",
			synopsis: "switch-account [RUN_ID]  Move a Run that waits on an account limit to a free account",
			run:      switchAccount,
			help: `solidtrace switch-account [--dispatcher URL] [RUN_ID]
    Move a Run that waits on an account limit to another subscription
    account that is free. The Run is queued, and a new Execution
    continues its Agent session on that account. With no other account
    free, the switch is refused with the first reset time.
` + runPickerHelp(switchAccountPick, "your Runs that wait on an account limit"),
		},
		{
			name:     "message",
			synopsis: "message RUN_ID MESSAGE  Send a message to a Run",
			run:      message,
			help: `solidtrace message [--dispatcher URL] RUN_ID MESSAGE
    Send MESSAGE to a Run. The agent of a running Run gets it when its
    current tool call ends, in the same turn, or in a new turn; there
    is no interrupt. A queued Run's agent gets it after the prompt. A
    Run that waits on a person, is done, failed or stopped is queued:
    a new Execution continues its Agent session with the message. A
    Run that waits on an account limit or is taken over keeps it until
    the Run continues. A Closed Run refuses it. A message that the
    agent did not get goes to a new Execution.
`,
		},
		{
			name:     "interrupt",
			synopsis: "interrupt [RUN_ID [MESSAGE]]  Interrupt the agent of a running Run",
			run:      interrupt,
			help: `solidtrace interrupt [--dispatcher URL] [RUN_ID [MESSAGE]]
    Interrupt the agent of a running Run at once: its current tool call
    stops. With MESSAGE, the agent gets it in the same Execution when
    its turn stops, and works on. With no MESSAGE, the Execution ends,
    and the Run waits on a person; a message continues it.
` + runPickerHelp(interruptPick, "your running Runs"),
		},
		{
			name:     "take-over",
			synopsis: "take-over [RUN_ID]  Take over a Run in a terminal",
			run:      takeOver,
			help: `solidtrace take-over [--no-attach] [--dispatcher URL] [RUN_ID]
    Take over a Run. A running Run: its agent is interrupted, and the same
    Agent session continues in a terminal on the same machine. A Run
    that waits on a person, is done, failed or stopped is queued: a new
    Execution continues its Agent session in a terminal on a new
    machine. A Run that waits on an account limit refuses it, with the
    reset time. The command waits until the terminal is ready, and then
    attaches you to it with the attach command that the Dispatcher
    gives. While it waits, it shows each start step with its time.
    When you leave the terminal (Ctrl-\), the take-over goes
    on: solidtrace attach RUN_ID attaches you again. With --no-attach,
    or when stdin or stdout is not a terminal, it does not wait: it
    prints the machine and the attach command, or that the Run is
    queued. When you exit the Agent session, a report that you made in
    it sets the Run's state; with no report, the Run waits on a person.
    To give the Run back to the agent, use hand-back.
` + runPickerHelp(takeOverPick,
				"your Runs that you can take over: running,\n    waiting on a person, or done, failed or stopped with an open PR"),
		},
		{
			name:     "attach",
			synopsis: "attach [RUN_ID]  Attach to the terminal of a taken-over Run or a dev environment",
			run:      attach,
			help: `solidtrace attach [--no-attach] [--dispatcher URL] [RUN_ID]
    Attach to the terminal of a taken-over Run (its Agent session), or
    to the shell of a dev environment, with the attach command that the
    Dispatcher gives. When the terminal is not ready yet, the command
    waits (Ctrl-C stops the wait), and shows each start step with its
    time. A Run with no take-over or dev
    environment that runs refuses it. When you leave the terminal
    (Ctrl-\), the take-over or the dev environment goes on. With
    --no-attach, or when stdin or stdout is not a terminal, it does not
    wait: it prints the attach command when the Execution runs, else
    that the command is not known yet.
` + runPickerHelp(attachPick,
				"your taken-over Runs, your Runs that are queued for a terminal, and your dev environments"),
		},
		{
			name:     "hand-back",
			synopsis: "hand-back [RUN_ID [MESSAGE]]  Hand a taken-over Run back to the agent",
			run:      handBack,
			help: `solidtrace hand-back [--dispatcher URL] [RUN_ID [MESSAGE]]
    Hand a taken-over Run back to the agent. The take-over ends as at
    a stop: the work that you did not commit is saved, and your
    commits are pushed. Then the Run is queued, and a headless
    Execution continues the same Agent session with MESSAGE, with the
    saved work restored, to its report and PR. With no MESSAGE, the
    agent is told to continue the task. Only the person who took the
    Run over, or an Admin, can hand it back.
` + runPickerHelp(handBackPick, "your taken-over Runs"),
		},
		{
			name:     "wait",
			synopsis: "wait RUN_ID...  Wait until a Run needs a person or ends",
			run:      wait,
			help: `solidtrace wait [--dispatcher URL] RUN_ID...
    Wait until one or more of the Runs waits on a person, is done,
    failed or stopped, or is closed. It reads each Run every 15
    seconds, the first time at once, and looks at the state, not at a
    change: a Run that already waits ends the wait at once. It prints
    each Run that ended the wait (its id, state, reason, question,
    summary and link), and exits 0. Before the next wait, answer each
    Run that ended the wait, or remove its id: else it ends the next
    wait at once. A read that gets no answer does not end the wait, up
    to 30 in a row. In a Claude Code session, run it in the background
    (the Bash tool's run_in_background): Claude Code wakes the Agent
    session when the command ends. Ctrl-C stops the wait, not the Runs.
`,
		},
		{
			name:     "runs",
			synopsis: "runs list|get  List the Runs, or show one",
			run:      runs,
			help: `solidtrace runs list [--dispatcher URL]
    List the Runs of your Organization, newest first.
solidtrace runs get [--dispatcher URL] RUN_ID
    Show one Run: its state, Project and prompt.
`,
		},
		{
			name:     "projects",
			synopsis: "projects list|get|set|secrets  List, show or save the Factory settings and Run secrets of Projects",
			run:      projects,
			help: `solidtrace projects list [--dispatcher URL]
    List the Factory settings of your Organization's Projects. The
    folder / is the root. An empty base_branch is the repository's
    default branch, and an empty connection is no connection. pr_gate
    is record or enforce, and empty from a Dispatcher that is older
    than the PR gate.
solidtrace projects get [--dispatcher URL] PROJECT
    Show a Project's Factory settings and the names of its Run secrets.
solidtrace projects set PROJECT --repository REPOSITORY [--folder FOLDER]
        [--base-branch BRANCH] [--connection NAME]
        [--pr-gate record|enforce] [--dispatcher URL]
    Save a Project's Factory settings (an Admin only). REPOSITORY is
    host/workspace/name or its clone URL. Several Projects can name one
    repository, each with its folder. Each value that you do not give
    is cleared: no folder is the root, and no base branch is the
    repository's default branch. The PR gate is not: a save keeps the
    mode when you do not give --pr-gate.
    --pr-gate is the Project's PR gate, which looks at what each pr call
    of a Run misses (see solidtrace pr --help). record, the default,
    only records it on the Run. enforce also opens no PR while something
    is missing, so give it only when the Project's agent VM image is
    new enough to send these facts. The mode at the time of the pr call
    applies. To change only the mode, give --pr-gate with no
    --repository and no other value:
    solidtrace projects set PROJECT --pr-gate record|enforce
solidtrace projects secrets list [--dispatcher URL] PROJECT
    List the Project's Run secrets: each name, who set it and when,
    never the value.
solidtrace projects secrets set [--dispatcher URL] PROJECT NAME < VALUE
    Set the Run secret NAME, such as LINEAR_TOKEN, with the value on
    stdin, or replace its value (an Admin only). The MCP servers of the
    Factory file use it as ${NAME} in a header. The value is printable
    ASCII with no space and none of " \ < > &, 8 characters to 8 KiB.
    A header value that is not secret stays in the Factory file. The
    Dispatcher keeps it encrypted and never gives it back. The next task
    Run of the Project gets it, and its agent, the member who starts it
    and a member who takes it over can read the value on the Run's VM.
    Any member of the Organization can take a Run over, so give a secret
    no more access than you give each member, and the least access that
    the agent needs: text from an Issue, a Log or a ticket can steer the
    agent.
solidtrace projects secrets delete [--dispatcher URL] PROJECT NAME
    Delete the Run secret NAME (an Admin only). A running Execution
    keeps its value.
`,
		},
		{
			name:     "connections",
			synopsis: "connections list|set|add|webhook-secret  List or save the connections to forges and Linear",
			run:      connections,
			help: `solidtrace connections list [--dispatcher URL]
    List your Organization's connections (never their tokens or
    secrets), with the webhook URL of each connection that sends
    webhooks and the time of its last webhook.
solidtrace connections set NAME [--kind bitbucket|github] [--email EMAIL] [--dispatcher URL] < TOKEN
    Save a connection with the token on stdin, or replace its token
    (an Admin only). The Dispatcher keeps the token encrypted. The kind
    is bitbucket (the default) or github, and it must be the forge of
    the repository of each Project that uses the connection.
    bitbucket: with no --email, the token is a Bitbucket access token
    (of a workspace, a project or a repository). With --email, the
    token is the Atlassian API token of the account with that email:
    use it when a repository has submodules that are other
    repositories of the workspace, and the workspace has no workspace
    or project access token. A save with no --email makes the token an
    access token again.
    github: the token is a fine-grained personal access token for one
    repository, with Contents (read and write), Pull requests (read
    and write) and Metadata (read). It takes no --email. The PRs show
    the token's owner as their author. Set a new token before it
    expires. With these permissions, a Run cannot push a change to
    .github/workflows. Give the token Workflows (read and write) too
    only by choice: then an agent's commit can change the CI.
    The agent of each task Run can read the token, so give it access
    only to the repositories that the factory needs. For github, add
    rulesets that the token's account cannot bypass: on the default
    branch, an approval of the most recent push before each merge; on
    the release tags, no creation, update or deletion. Turn on
    immutable releases. docs/factory.md gives the steps.
solidtrace connections add linear NAME --client-id ID [--team KEY] [--port PORT]
        [--dispatcher URL] < CLIENT_SECRET
    Install the Linear OAuth app as the connection NAME (an Admin only),
    with the app's client secret on stdin. It opens Linear's approval
    page with actor=app, so the factory's status changes and comments
    show as the app. The app's callback URL must be
    http://localhost:PORT/callback (PORT 47615 by default). The
    Dispatcher keeps the tokens encrypted and refreshes them. The
    connection is of the Linear team KEY, such as ENG; leave out
    --team when the app can read only one team. Run it again to
    install the app again.
solidtrace connections webhook-secret NAME [--dispatcher URL] < SECRET
    Save the secret that signs the connection's webhooks, with the
    secret on stdin (an Admin only). Paste its webhook URL into the
    connection's service. The Dispatcher keeps the secret encrypted.
`,
		},
		{
			name:     "senders",
			synopsis: "senders list|create|delete  List, make or delete the senders of the generic webhook",
			run:      senders,
			help: `solidtrace senders list [--dispatcher URL]
    List your Organization's senders of the generic webhook (never
    their secrets), with each webhook URL and the time of the last
    delivery. An empty projects cell is each Project, and an empty
    webhook_url is no public webhook URL in the Dispatcher's
    configuration.
solidtrace senders create NAME [--project PROJECT]... [--dispatcher URL]
    Make a sender (an Admin only): a tool that starts Runs with signed
    requests to its webhook URL, in the Projects that you give (none is
    each Project). It prints the sender's secret one time only.
solidtrace senders delete SENDER_ID [--dispatcher URL]
    Delete a sender (an Admin only). Its webhook URL then gets 404.
`,
		},
		{
			name:     "schedules",
			synopsis: "schedules list|get|create|update|pause|continue|delete  Keep the schedules that start Runs",
			run:      schedules,
			help: `solidtrace schedules list [--project PROJECT] [--dispatcher URL]
    List your Organization's schedules, with the next fire time and the
    last Run of each.
solidtrace schedules get ID
    Show one schedule.
solidtrace schedules create PROJECT --name NAME --cron CRON
        [--time-zone ZONE] [--base-branch BRANCH] PROMPT
    Make a schedule: at each fire time of CRON (five fields: minute,
    hour, day of the month, month, day of the week) in ZONE (an IANA
    time zone; none is UTC), it starts a Run of PROJECT with PROMPT.
    The shortest interval between two fire times is 1 hour, unless your
    operator sets another. A fire time while the schedule's last Run is
    active starts no Run.
solidtrace schedules update ID [--name NAME] [--cron CRON]
        [--time-zone ZONE] [--base-branch BRANCH] [--prompt PROMPT]
    Change the values that you give.
solidtrace schedules pause ID
solidtrace schedules continue ID
    Stop the schedule's fire times at once, or start them again from
    now. A Run that the schedule started continues.
solidtrace schedules delete ID
    Delete the schedule. The Runs that it started continue.
`,
		},
		{
			name:     "check",
			command:  true,
			synopsis: "check [COMMAND...]  Inside a Run: run the checks into the Run's artifacts",
			run:      check,
			help: `solidtrace check [COMMAND...]
    Inside a Run only: the factory's tool runs the checks and records
    them in the Run's artifacts (the command, the exit status, the
    time and the last 100 lines of output). With no COMMAND, it runs
    each check of the factory file; with a COMMAND, it runs that
    command (sh -c). The next report sends the records. A check that
    you run with a tool of your own is not a check. Exit 1 when a
    check failed.
`,
		},
		{
			name:     "report",
			synopsis: "report --outcome OUTCOME --summary TEXT  Inside a Run: report the outcome of your work",
			run:      report,
			help: `solidtrace report --outcome done|needs-a-person|failed --summary TEXT
        [--question TEXT] [--cause-report TEXT]
    Inside a Run only: report the outcome of your work to the wrapper.
    The last report sets the Run's outcome. needs-a-person needs
    --question, and ends the Execution at once; a person's answer
    continues the Run. --cause-report goes with done, in a Run that
    an Issue or a Monitor started: the cause and what proves it.
`,
		},
		{
			name:     "pr",
			synopsis: "pr --title TEXT  Inside a Run: push the Run's branch and open its PR",
			run:      pr,
			help: `solidtrace pr --title TEXT [--description TEXT] [--record DIR]
    Inside a Run only: push the Run's branch, and open its PR to the
    base branch. Each later pr updates the title and description of
    the same PR (a flag that you do not give stays as it is). pr never
    merges. With the Project's PR gate at enforce, the first pr of a
    Run opens no PR while something is missing: a Review record at the
    pushed commit with a review run and no undecided finding, a clean
    check that passed at that commit, and each Build ticket done or
    dropped. The answer names each missing item and its repair. The
    branch stays pushed: do the repairs, then run the same pr again.
    --record DIR, the folder of review record start, also sends what
    the PR gate needs from DIR/record.json: its head commit, the
    number of its review runs that were not skipped, and the id and
    title of each finding that is open and whose last decision is not
    ask. No other part of the record goes. When record.json cannot be
    read, pr warns and makes the call without these facts.
`,
		},
		{
			name:     "stage",
			synopsis: "stage STAGE  Inside a Run: record the Run stage",
			run:      stage,
			help: `solidtrace stage STAGE
    Inside a Run only: record the Run stage (criteria, design or
    build) of an autobuild-feature Run. The Dispatcher keeps each call. A move
    that the Dispatcher does not allow, such as a move back, changes
    nothing: the command prints "not applied" and the reason. The
    command always exits 0 when it cannot record, so a Run goes on.
`,
		},
		{
			name:     "ticket",
			synopsis: "ticket ID EVENT  Inside a Run: record the stage of a Build ticket",
			run:      ticket,
			help: `solidtrace ticket ID EVENT [--title TEXT] [--contract SHA]...
        [--test COMMAND]...
    Inside a Run only: tell the Dispatcher that a step of the Build
    ticket ID ended. EVENT is add, contract, red, guard, fail,
    verified, cleaned, fix, fixed, done or drop. The Dispatcher moves
    the ticket and prints the move, or prints "not applied" and the
    reason. --title sets the title. --contract adds a commit of the
    ticket's contract tests, and --test adds a command that runs them:
    repeat each flag for more. The command always exits 0 when it
    cannot record, so a Run goes on.
`,
		},
		{
			name:     "status",
			synopsis: "status  Inside a Run: show the Run stage and the Build tickets",
			run:      status,
			help: `solidtrace status
    Inside a Run only: print the Run stage, and the stage of each Build
    ticket with its title and its count of fails. The command always
    exits 0 when it cannot read, so a Run goes on.
`,
		},
		{
			name:     "review",
			synopsis: "review sessions|digest|check|record|fixed|block|findings|notes|final|models  The tools of the review skills",
			run:      reviewCommand,
			help: `solidtrace review sessions [--branch B] [--base REF] [--session ID] [--days N] [--all]
    Print as JSON the Agent sessions on this machine that link to the PR
    of branch B (default: the current branch) since REF (default: the
    merge base with origin/HEAD, else with main), in the git repository
    of the current folder. It reads the main transcripts that changed in
    the last N days (default 14) with a cwd in the repository or in one
    of its worktrees, and the transcripts of their subagents. The links
    of a session are: the PR's commits whose subject is the subject of
    the message of one of its git commit or git merge commands (a strong
    link), its lines on branch B, and the PR's files that it edited. A
    session with a strong link or lines on branch B is in the
    repository, also when its worktree was removed. A transcript that
    cannot be read is skipped with a warning. --session ID is the
    current session: it is always in the list, and an error in its
    transcript stops the command. --all also lists the repository's
    sessions with no link.
solidtrace review digest --session ID... | --file PATH... [--skills REGEX]
    Print the review timeline of one or more Claude Code transcripts as
    JSON, for an agent that records what a review found and what
    happened to each finding. Give --session or --file once for each
    session. --session finds <projects>/*/ID.jsonl in CLAUDE_CONFIG_DIR
    (else ~/.claude); --file reads PATH. The events of all sessions are
    in one list in time order, and each event names its session. Each
    session has its task (the first person message, or a first slash
    command that is not one such as /clear or /model), the person's
    messages and answers, the commits and the subagents' prompts, and
    from its first review on also: each review's start, the agent's
    texts, each solidtrace-findings block, the subagents' reports and
    the edits that the tool did. A session that starts after a review of
    another session keeps all its events. A review is a skill whose name
    matches --skills (by default a name whose last part is review or
    interrogate, or ends in -review), that a person or the agent starts,
    or a solidtrace-findings block. A block comes from a solidtrace
    review block or solidtrace review fixed command (the whole blocks
    that it printed; when a command that did not fail printed fewer
    than the heredocs or here-strings that review block reads, the
    rest from these, but not when review block has a FILE; a command that did not fail and gives no block is
    a block with an error), and from the agent's text or a subagent's
    report. With --session, the digest also reads the session's
    subagent transcripts (<projects>/*/ID/subagents/*.jsonl), and
    takes from them only the blocks of those two commands, by the same
    rule. Each block of a subagent has its
    agent id as its writer (no writer is the main transcript). A block
    in a text or a report that is the same JSON as the block of a
    command in the same session is not in the digest again.
solidtrace review check --digest PATH --record PATH
    Check a review record (open-pr's record.md, version 2) against the
    digest that it was made from: each outcome, event type, decision
    and found_by kind is known; each event has the source block or
    record and evidence that is in the digest; the story is filled in;
    the record has the digest's sessions, and reviews when the digest
    has runs; each finding of each solidtrace-findings block (update
    blocks too) is in the record with its block events; the findings
    of an update block are on the run that it names, of the same
    session and writer; each outcome agrees with its events; each
    finding that a commit's Review-Findings trailer names (the latest
    block of that run of the main transcript before the commit) has a
    fix event with no run that found it again between them;
    each confirmation's given is true or false; and round, when it is
    there, is 1 or more. Print the counts, the problems and the warnings
    (a block of the digest that cannot be read) as JSON. Exit 1 when
    there is a problem, 2 when a file cannot be read.
solidtrace review record --digest PATH [--notes PATH] [--pr URL] [--pr-body FILE] [--round N]
    Print as JSON the review record (version 2) of a digest. Without
    --notes, it is the mechanical part: one run for each findings block
    that is not an update block and for each review start with no
    block, numbered in time order; each block finding with the id
    <run>.<block id> and its events; a refound finding on the earlier
    finding of its writer; the events of each update block on the
    finding of the run that it names, of the same writer; a fix event
    for a finding that a commit's Review-Findings trailer names (the
    latest block of that run before the commit), when no other fix
    event has the commit with no run that found it again between
    them; the confirmations; and each finding's outcome from its
    events. --notes adds what needs reading: the story, more events,
    the findings from outside the reviews (P, A and X) and of a review
    start with no block (T<run>-<n>), each confirmation's given, and
    low confidence of a finding (the confidence of a confirmation is
    left out, with a warning). Then each outcome is worked out again. --pr sets
    pr (default null), --pr-body sets pr_body to the text of FILE (the
    PR body; default none), and --round sets round (default 1). A block
    that the record cannot read or place is a warning on stderr. Exit
    1 when the notes name a finding, a confirmation or an evidence uuid
    that is not there, or are not of their shape, or when the PR body
    has more than 65536 characters (GitHub's limit) or more than 60
    lines; 2 when a file cannot be read.
solidtrace review record start DIR [--round N]
    Make the files that the solidtrace:record-writer subagent reads, in
    the folder DIR: digest.json, the review digest of the Agent sessions
    that DIR/sessions-used.json names ([{"id": ..., "why": ...}]), and
    record0.json, the review record of this digest with no notes. Both
    records keep as head the HEAD commit of the current directory at the
    start (with no commit to read, a warning, and no head). --round
    sets the round (default 1). It prints the counts, and removes the
    record.json of an earlier start.
solidtrace review record finish DIR [--no-notes] [--pr URL] [--session ID]
    Make DIR/record.json from the files of review record start and from
    the notes that the record writer gave last (see review notes), with
    the model and the effort of its transcript as notes_by. The text of
    DIR/body.md, when it is there, is pr_body. Run it after the record
    writer answers, again when body.md is written, and at the end with
    --pr. With no body.md, it also prints what a PR body is written from:
    the tickets, the acceptance criteria, the changes, the findings that
    are not fixed, the counts and the decisions.
    A record.json that is there keeps its notes until the record writer
    answers again: only pr and pr_body change. --no-notes makes it with
    no notes. --pr is the PR's URL, local:FILE for a local PR, or none
    when no PR opened: then it also writes the record to the Agent
    session, as review final does, and prints its link: line, or no link:
    with the cause.
    Exit 1 and no new record when the record cannot take the notes, when
    the last work of the record writer is older than the digest, when
    --pr is given and body.md is not there, or when body.md is longer
    than review record allows. When review check finds a problem in a
    new record, it prints each one on a problem: line and keeps the
    record, and exits 1 without --pr.
solidtrace review fixed [COMMIT]
    Print one solidtrace-findings update block for each run that the
    Review-Findings trailers of COMMIT (default HEAD) name, with a fix
    event for each finding: the commit's full hash and the files that
    it changes (all of them: git cannot say which file fixed which
    finding), in the form of review block. Exit 1 when the commit has
    no Review-Findings trailer.
solidtrace review block [FILE...] [--save PATH]
    Read one solidtrace-findings block (code-review's findings.md,
    version 3) as JSON on stdin, check it, and print it as one fenced
    solidtrace-findings block of compact JSON. A run block has run,
    skill, trigger, stage, step, base, head, reviewers, verifier,
    findings, confirmations and dropped (skipped is optional); an
    update block has update and findings with id and events only. A
    field that the format does not have is a problem. base, head,
    covered by and the commit of a fix can be each name that git
    resolves to one commit, such as HEAD or a short hash: the command
    prints the full hash. Each FILE is the file of one reviewer: JSON
    with reviewer, findings (kind, severity, category, file, line,
    title, scenario, and rule, which can be null), confirmations (ask),
    dropped (title, why) and coverage. With a FILE, a finding of the
    block names its source in from, "<reviewer>:<n>", where n is the
    number of the finding in its file from 1, and has a decision and a
    why, or its events. A list in from merges findings: the first gives
    the text, and the reviewers of the others go in also. A field that
    the block gives wins over the reviewer's field. Confirmations and
    dropped that the block does not have come from the files. Each
    finding of each FILE must be in the block one time. --save writes
    the JSON of the accepted block to PATH, for review findings. Exit 1
    with each problem on stderr, and no block, when the block or a FILE
    is not valid, or when the output is more than ` + strconv.Itoa(maxPrinted) + `
    characters and is not the block of stdin (a FILE, or a commit name
    that the command replaced): Claude Code cuts a long output, and
    then review digest cannot read the block.
solidtrace review findings FILE... [--bugs]
    Print findings as text, for an agent. For the file of a reviewer
    (see review block): each finding with its source
    (<reviewer>:<n>), its place, kind, severity, category, rule, title
    and scenario, then the confirmations, the dropped findings and the
    coverage. For a run block that review block --save wrote: only the
    findings whose last decision is fix, then the Review-Findings
    trailer for the commit that fixes them. --bugs prints only the
    findings with the category correctness, spec, security,
    availability, performance or data-loss, and no trailer. Exit 1 with
    each problem on stderr, and no findings, when a FILE is not valid.
solidtrace review notes [--session ID]
    Print the notes for review record --notes: the last json block of
    the last reply of the solidtrace:record-writer subagent that worked
    last in the Agent session (--session, else
    ` + ClaudeSessionEnv + `). Exit 1 when there is no such subagent, when
    it has not replied to its last message, or when its last reply has
    no json block or has JSON that is not valid.
solidtrace review final FILE [--session ID]
    Check the review record of a PR in FILE (version 2, as review
    record writes it), and write it with a rename to
    <project folder>/<ID>/solidtrace/review-records/round-<n>-<h>.json,
    the folder of the Agent session in CLAUDE_CONFIG_DIR (else
    ~/.claude). <h> is the first 12 hex characters of the SHA-256 of
    the record's pr. The Agent session is --session, else
    ` + ClaudeSessionEnv + `, which Claude Code sets. When the session
    has a transcript in more than one project folder, the folder of
    the transcript that changed last is the one. open-pr and update-pr
    end with this command. The capture uploads the file with the Agent
    session, and SolidTrace keeps the record from it. A round written
    again replaces its file. It prints the round, the counts of
    findings and fixed findings, and the path on one line. A second
    line gives link: and the record's page in Console. When
    SOLIDTRACE_AGENT_SOCKET is not set, that line is there when the CLI
    is signed in. When it is set, as for the agent in a task Run, no
    sign-in is necessary: the page comes from the Dispatcher, and there
    is no link: line when the Dispatcher or the agent VM image is
    too old. Exit 1 when the file is more than
    ` + recordLimit + `, is not a record of version 2, has a field that the
    record does not have, has no sessions or no findings, or has a round
    below 1 or above 4294967295; when there is no Agent session, or it
    has no transcript; or when a folder of the path is a symbolic link,
    or the write fails.
solidtrace review models
    Print the model and the effort of each role of the review skills,
    one line each: <role> <model> <effort>, and deep-review[<n>]
    <model> <effort> for each adversary. The values come from [models]
    of .solidtrace/review.toml at the git top level of the current
    folder, else from the defaults. A value that is not valid gives the
    default, with a line on stderr. inherit is the model alias of the
    latest assistant line of the transcript of ` + ClaudeSessionEnv + `
    (inherit when there is none), and, for a value with no effort,
    CLAUDE_EFFORT (high when it is empty). A model with no effort runs
    at high.
`,
		},
		{
			name:     "task",
			synopsis: "task add|start|done|drop|list  Keep the Agent tasks of the Agent session",
			run:      func(_ context.Context, args []string, env Env) int { return taskCommand(args, env) },
			help: `solidtrace task add TITLE [--start] [--session ID]
solidtrace task start ID [--session ID]
solidtrace task done ID [--session ID]
solidtrace task drop ID [--session ID]
solidtrace task list [--json] [--session ID]
    Keep the list of the Agent tasks of the Agent session: the steps of
    its work, which its agent and its subagents add, start and end. The
    Agent session is --session, else ` + ClaudeSessionEnv + `, which
    Claude Code sets. The list is
    <project folder>/<Agent session>/solidtrace/tasks.json, which uploads
    with the Agent session. add gives the open Agent task (queued or in
    progress) with TITLE when there is one, and --start starts it. start
    also reopens an Agent task that is done or dropped. TITLE is one line
    of at most ` + strconv.Itoa(agenttask.MaxTitle) + ` characters. add, start, done and drop print the
    Agent task on one line, <id> <state> <title>, and change nothing when
    they run again. list prints a TOON table of the Agent tasks
    (tasks[N]{id,state,title}:) with help lines, and --json prints the
    file's object. Exit 1 when there is no Agent session, or it has no
    transcript; when there is no Agent task ID, or TITLE is not valid;
    when the file would be more than ` + strconv.Itoa(agenttask.FileLimit) + ` bytes, or is not a list of
    version 1; or when a change finds a symbolic link in the path, or the
    write fails.
`,
		},
		{
			name:     "artifact",
			synopsis: "artifact add|update|delete  Upload, change or delete Artifacts that prove a PR",
			run:      artifact,
			help: `solidtrace artifact add FILE... [--caption TEXT] [--session ID]
    Upload each FILE that proves a PR as an Artifact of the Agent
    session. A FILE is one of these:
      a PNG, JPEG, WebP or GIF image, or an MP4 or WebM video, of at
      most ` + artifactLimit + `;
      an HTML page in UTF-8, of at most ` + htmlLimit + `, that starts with
      <!doctype html> or <html> and holds all of its scripts, styles
      and pictures;
      a Markdown text file in UTF-8, for example a test report, of at
      most ` + markdownLimit + `.
    The Agent session is --session, else
    ` + ClaudeSessionEnv + `, which Claude Code sets. --caption (at most
    ` + strconv.Itoa(agentapi.MaxArtifactCaption) + ` characters) goes with each FILE. For each FILE it prints one
    line: the link to the file's page in Console, the type and the size.
    Members of the Organization open the link after they sign in. The
    same FILE again gives the same link. A FILE that fails prints its
    error, and the next FILE uploads. Exit 1 when a FILE failed.
solidtrace artifact update ID|LINK [FILE] [--caption TEXT]
    Change an Artifact: replace its file with FILE (of a type above),
    change its caption to TEXT (--caption "" removes it), or both. ID|LINK
    is the Artifact's id or the link that artifact add prints. The id and
    the link stay the same, so a link in a PR body shows the new file. It
    prints the line of artifact add. The person who uploaded the
    Artifact, a token of the Run of its Agent session and the Admins of
    the Organization can change it.
solidtrace artifact delete ID|LINK...
    Delete each Artifact, by the same rule as update. Its page in Console
    says when it was deleted and by whom. It prints the link of each and
    "deleted". A delete of a deleted Artifact changes nothing. Exit 1
    when a delete failed.

In a task Run, these commands need no sign-in: the wrapper sends each
call with the token of its Execution. It masks the Run secrets in a
text file and in a caption. The uploader of an Artifact is then the
Admin who made the Dispatcher's token. The setup command, each
solidtrace check and a second terminal of a take-over have no agent's
socket: there, these commands need a sign-in.
`,
		},
		{
			name:     "settings",
			synopsis: "settings list|get|set|history|test-email  List or change the settings that an admin changes in Console",
			run:      settings,
			help: `solidtrace settings list [--scope organization|agent_sessions|instance]
    List the settings of Console's Settings pages with their type and
    value: the Organization, the Agent sessions and, for an instance
    admin, the install. A secret shows only <set>, <unset> or
    <unreadable>, never its value. can_change says whether your role
    can change it.
solidtrace settings get KEY
    Show one setting: its type, value, range, role and description. The
    description says what a change does.
solidtrace settings set KEY VALUE [--confirm]
solidtrace settings set KEY VALUE... [--confirm]
solidtrace settings set KEY --unset
solidtrace settings set KEY [--stdin]
    Change one setting, with the checks and the effects of its page. A
    list (a string_list setting) takes each entry as a VALUE, and one
    empty VALUE ("") empties it. --unset removes a secret, clears a
    setting, or empties a list. A secret takes no VALUE: run the command
    with no VALUE and type it at the hidden prompt, or send it on stdin
    with --stdin. It is never in the arguments. A new captured
    repository needs --confirm after the person said yes to the capture
    notice, which the refused command prints. --confirm also accepts the
    loss of Passkeys when the Console URL moves to another host. The
    answer is for the Organization that you signed in to, which an
    admin changes. An instance admin changes the install's settings too.
solidtrace settings history
    List who confirmed the capture notice, when, and for which
    repositories, newest first.
solidtrace settings test-email [--to ADDRESS]
    Send a test email at once with the saved email settings, to you or
    to ADDRESS, and print the error of the SMTP server when it fails (an
    instance admin only).
`,
		},
		{
			name:     "admin",
			synopsis: "admin snippets  Print the JSON of Capture setup for Claude Code",
			run:      admin,
			help: `solidtrace admin snippets telemetry
solidtrace admin snippets managed-settings [--with-telemetry]
    Print the JSON that Console's Capture setup shows. telemetry is for
    ~/.claude/settings.json on each machine: Claude Code then sends its
    OpenTelemetry events to the Agent Project (Agent sessions must be
    on). managed-settings is for Claude Code's managed settings: it
    pushes the SolidTrace plugin to each machine, and with
    --with-telemetry it also sends the telemetry. It prints only the
    JSON on stdout, so you can write it to a file.
`,
		},
		{
			name:     "version",
			synopsis: "version  Print the version of this solidtrace",
			run:      printVersion,
			help: `solidtrace version
    Print the version of this solidtrace.
`,
		},
	}
}

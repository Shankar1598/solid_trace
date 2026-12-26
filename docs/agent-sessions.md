# Agent sessions

SolidTrace can record the Claude Code Agent sessions of an Organization's engineers, as transcripts in the Organization's Agent Project. Only the Agent sessions in a captured repository upload. An Agent session in another repository, or in no repository, never leaves the engineer's machine. Each member of the Organization can read the Agent sessions that upload.

## For Admins: turn on Agent sessions

1. Tell the engineers whose Agent sessions will upload: which repositories, to which Organization, and that each member of the Organization can read them.
2. In Console, open **Settings → Agent sessions**. Add one captured repository on each line, as `host/workspace/name` (for example `github.com/acme/shop`), or `host/workspace/*` for each repository of a workspace.
3. Tick the confirm, then click **Turn on Agent sessions**. This makes the Agent Project, which keeps the Agent sessions for 180 days. Change its Retention in its settings.

Each repository that you add later is new capture, so it needs the confirm too. Removing a repository needs no confirm: its uploads stop, and what is stored stays until Retention. Console records who confirmed, when, and for which repositories. A later change to the list sends no new notice to engineers, so tell them yourself.

### Change the settings with the CLI or your agent

An Admin can change each option of **Settings → Agent sessions** without the page. Ask your agent (the `solidtrace:admin` skill of the plugin does it), or run the CLI yourself. Over MCP, `list_settings` lists the options and `update_setting` changes one ([MCP](mcp.md#tools)). Both call the same code as the page, so they give the same errors and have the same effects.

```
solidtrace settings list --scope agent_sessions
solidtrace settings get agent_sessions.artifact_retention_days
solidtrace settings set agent_sessions.artifact_retention_days 30
solidtrace settings set agent_sessions.captured_repositories github.com/acme/shop 'github.com/acme/*' --confirm
solidtrace settings set agent_sessions.github_token
solidtrace settings history
solidtrace admin snippets telemetry
```

| Key | What it is |
| --- | --- |
| `agent_sessions.captured_repositories` | The captured repositories, as the whole list. A new entry needs the confirm. The first entries turn Agent sessions on. |
| `agent_sessions.task_list_repositories` | The captured repositories whose agents keep a task list. |
| `agent_sessions.artifact_retention_days` | [Artifact Retention](#artifact-retention), from 1 to 3650. |
| `agent_sessions.bitbucket_token`, `agent_sessions.bitbucket_email`, `agent_sessions.github_token` | The tokens that read the [PR states](#pr-states), and the email of a person's Bitbucket API token. A token is a secret. |
| `agent_sessions.pr_states_last_good_read`, `agent_sessions.pr_states_errors` | Facts about the PR states. They can not change. |

The other keys are `organization.name`, `organization.slug`, `organization.require_two_factor` and `organization.monitor_status_integration_id`, and, for an instance admin, the keys of **Settings → Instance** and **Settings → Email** (`instance.*`, and one `instance.dispatchers.<slug>.dispatcher_url` and `.dispatcher_webhook_url` for each Organization). `solidtrace settings list` shows them all, and `solidtrace settings get KEY` gives the description of one.

- **The confirm.** `--confirm` (over MCP, `confirmed: true`) says that the person told the engineers, as the tick on the page does. A change that adds a captured repository with no confirm is refused, and the refusal prints the notice. The agent shows the notice to the person and uses `--confirm` only after their yes. `solidtrace settings history` (the MCP tool `list_settings_history`) lists the confirms: who, when, and which repositories.
- **Secrets.** A token or a password is write-only. A read gives `<set>`, `<unset>` or `<unreadable>` (Console's secret changed: give it again). The CLI never takes a secret as an argument: `solidtrace settings set KEY` asks for it at a hidden prompt in a terminal, or reads it from stdin with `--stdin`. `--unset` removes it. A secret that an agent sends over MCP passes through the agent's context, so prefer the CLI.
- **Lists and nothing.** A list is the whole list, given as one value for each entry. One empty value empties it. `--unset` clears a setting that can be empty.
- **Which sign-in.** The CLI calls Console at `POST /api/settings/<operation>` with the token of `solidtrace login` (the `factory` scope). It acts in the Organization of the sign-in, as the person's role allows: only an Admin changes the settings of the Organization, and only an instance admin sees or changes the `instance.*` keys, and only with their own `solidtrace login` sign-in (not with an API token or the short token that Console gives the Dispatcher). On the MCP server, the `instance.*` keys show only for an API token that no Organization limits, as the other instance tools do.
- **Capture setup.** `solidtrace admin snippets telemetry` prints the JSON for `~/.claude/settings.json` that [sends the telemetry](#send-claude-codes-telemetry-to-solidtrace), and `solidtrace admin snippets managed-settings [--with-telemetry]` prints the JSON for the [managed settings](#push-the-plugin-with-managed-settings). The MCP tool `get_capture_snippets` gives the same.

### Push the plugin with managed settings

If your team uses Claude Code's [managed settings](https://docs.claude.com/en/docs/claude-code/settings), add the snippet from **Settings → Agent sessions → Capture setup** to them. It registers the SolidTrace marketplace, `.claude-plugin/marketplace.json` of the repository at the instance's release tag, and force-enables the `solidtrace@solidtrace` plugin, so an engineer cannot turn it off. Each machine clones only the `.claude-plugin` and `cli/plugin` folders (`sparsePaths`):

```json
{
  "extraKnownMarketplaces": {
    "solidtrace": {
      "source": {
        "source": "github",
        "repo": "Shankar1598/solid_trace",
        "ref": "v0.25.0",
        "sparsePaths": [".claude-plugin", "cli/plugin"]
      }
    }
  },
  "enabledPlugins": {
    "solidtrace@solidtrace": true
  }
}
```

Claude Code gets the plugin when it starts on a machine, and the plugin runs from the next start. Each engineer must still install the CLI and sign in (steps 1 and 3 below).

Upgrade the CLI on each machine before you move `ref` to a new release: the CLI must be at the release of the plugin or later. A CLI from before the `PostToolUse` hook does not limit it, so it starts one capture for each tool call.

The telemetry section of the Capture setup page gives a managed-settings block that also sends Claude Code's telemetry. See [Send Claude Code's telemetry to SolidTrace](#send-claude-codes-telemetry-to-solidtrace).

## For engineers: turn on capture

**Settings → Agent sessions → Capture setup** in Console gives the setup with your instance's version and addresses filled in. Each member of the Organization can open it, and its **Copy link** button copies its address for an Admin to send. The page gives two methods:

- **Run one command.** Copy it, and run it in a terminal on the machine. It is the setup script below, with `SOLIDTRACE_VERSION` and `SOLIDTRACE_CONSOLE_URL` set. It installs the CLI and the plugin, and then opens Console for you to approve the sign-in.
- **If the command fails, ask Claude Code.** Copy the prompt, and paste it into Claude Code on the machine. The prompt gives the version and the Console URL, and tells Claude Code to do the steps of the install guide for agents, [`cli/plugin/INSTALL.md`](../cli/plugin/INSTALL.md), at your instance's release tag. Claude Code asks you to type the sign-in command, because the sign-in waits for your approval.

Then run `/reload-plugins` in Claude Code, or start a new session, and run `solidtrace capture status` (step 4). The page also has each step below, under **Install step by step**.

The sign-in needs only the Console URL: the CLI gets the Ingest URL from Console's OAuth metadata (`solidtrace_ingest_url`). The CLI sends tokens only over HTTPS, or to a loopback address. So when the Ingest URL is `http://` and Console is on `https://`, Console gives the CLI ingest's HTTPS address, `https://<ingest host>:4443`, where Caddy serves ingest. The telemetry section uses the same address.

The setup script asks at most one question. It installs or upgrades the CLI and the `solidtrace` plugin, which has capture and [the review skills](#record-what-each-review-found-the-review-skills). It also installs the pstack plugin from `cursor/plugins` for this user, when it is not there. The review skills use pstack, and `autobuild-feature` needs it. When the pstack install fails, the script goes on, and its summary says so. It adds the SolidTrace marketplace from GitHub at the release's tag. When the marketplace is at a different tag, or is the marketplace file of v0.24.3 and earlier, the script removes it first. That also removes the `solidtrace-skills` plugin of v0.24.3 and earlier, because `solidtrace` now has the same skills. Run it again to upgrade. At the same release, it changes nothing. It uses the newest release, or the release in `SOLIDTRACE_VERSION`:

```bash
curl -fsSL https://raw.githubusercontent.com/Shankar1598/solid_trace/main/cli/setup-claude-code.sh | sh
```

When the machine has no sign-in, the script signs in if you give `SOLIDTRACE_CONSOLE_URL` (from the Capture setup page). If you do not give it, it tells you to do step 3. The setup command of an older Console also gives `SOLIDTRACE_INGEST_URL`. The script then gives it to the sign-in as `--ingest-url`.

On bitbucket.org, `open-pr` and `update-pr` need a Bitbucket API token. When no token is set and the script runs in a terminal, it asks "Do you open pull requests on bitbucket.org? [y/N]". On yes, it runs `solidtrace bitbucket login`. With no terminal, its summary names that command. GitHub needs no token. `solidtrace bitbucket login` tells you where to make the token: id.atlassian.com → Security → API tokens → **Create API token with scopes**. Set the expiry date to one year from today (the maximum), and select the app Bitbucket. Then type `read:user read:repository pullrequest` in the scope search (the words with spaces between them), and select the 4 scopes that it shows: `read:user:bitbucket`, `read:repository:bitbucket`, `read:pullrequest:bitbucket` and `write:pullrequest:bitbucket`. Do not select an admin scope or a delete scope: the token is in the environment of each Claude Code session on the machine. When the token expires, run `solidtrace bitbucket login` again. The email is the email of the Atlassian account that made the token. The command reads the email and the token (with no echo) from the terminal, checks them with Bitbucket, and sets `BITBUCKET_EMAIL` and `BITBUCKET_TOKEN` in `env` of `~/.claude/settings.json`. It keeps the other settings and the mode of the file, and it never prints the token. A `!` command in Claude Code has no terminal, so run it in a terminal.

To keep this machine at the release of your instance, give `SOLIDTRACE_AUTO_UPDATE=1`. The script then turns on [auto-update](#auto-update).

1. Install the `solidtrace` CLI. The script checks the SHA-256 of the file before it installs it in `~/.local/bin`:

   ```bash
   curl -fsSL https://github.com/Shankar1598/solid_trace/releases/download/v0.25.0/install.sh | sh
   ```

2. Install the Claude Code plugin, unless your Admin pushes it with managed settings. Add the marketplace of the repository at your instance's release tag. Claude Code then clones only the folders of the marketplace and the plugin:

   ```bash
   claude plugin marketplace add Shankar1598/solid_trace#v0.25.0 --sparse .claude-plugin cli/plugin
   claude plugin install solidtrace@solidtrace
   ```

   To move to a new release, remove the marketplace (this also removes its plugin), then do this step again with the new tag. Claude Code does not add a marketplace of the same name at a different tag. The setup script does this for you.

   Then check that the list shows `solidtrace@solidtrace` with `Status: ✔ enabled`:

   ```bash
   claude plugin list
   ```

3. Sign in. The command opens Console in your browser; on a machine with no browser it gives a code for Console's device page. Use the command from the Capture setup page. It gives only the Console URL, because the CLI gets the Ingest URL from Console:

   ```bash
   solidtrace login https://solidtrace.example.com
   ```

   `--ingest-url <URL>` sets a different Ingest URL. A Console of an older release does not give the Ingest URL, so the first sign-in to it needs `--ingest-url`. After that, the CLI uses the Ingest URL that it kept for that Console.

   The approval page (or the device page) tells you which repositories upload, to which Organization, and that each member of it can read them. Approve only if you agree. The CLI prints the same text after the sign-in.

   **Many Organizations.** The CLI keeps one sign-in for each Organization, in one `credentials.json` in the solidtrace config directory. Run `solidtrace login` one time for each Organization, and select the Organization on the approval page. A sign-in to a new Organization adds a sign-in. A sign-in to a known Organization replaces only that one. The first sign-in is the default; `solidtrace login --default` makes the new one the default. A file of one sign-in from an older CLI stays valid: the next sign-in adds to it. When that sign-in has no Organization, the next sign-in replaces it and becomes the default. When `credentials.json` is not valid (it is not JSON, or other users can read or write it), `solidtrace login` replaces it, and names the sign-ins that the replacement removes. When other users could read the file, it also tells you to sign out of those sign-ins in Console, Settings. The CLI reads at most 1 MiB of the file. When the CLI cannot read the file for another cause, `login` stops with that error and does not change the file.

   - Capture (the plugin's hooks, the uploads and `capture status`) uses the default sign-in only.
   - Each other command uses the default sign-in, or the sign-in of `--org SLUG` (before or after the command name). With no `--org`, it uses the sign-in of `SOLIDTRACE_ORG`, when it is set.
   - `check`, `start`, `message`, `interrupt` and `hand-back` end with a command, a prompt or a message. Give `--org` before that text: an `--org` in the text stays in the text. Thus `solidtrace check gh repo list --org acme` runs the whole `gh` command, and `solidtrace message RUN_ID --org globex Open the PR` uses the globex sign-in.
   - In a dev environment, the CLI uses the environment's token when the machine has no sign-in. With `--org SLUG`, it uses that token only when the token is for the Organization SLUG.
   - A command with a RUN_ID (`attach`, `stop`, `message`, `hand-back`, `runs get`, `wait` and the others) and no `--org` asks the default Organization's Dispatcher first. The command asks the other sign-ins only in two cases: the default Organization says that it has no such Run, or the CLI cannot ask the default Organization. It asks them in slug order, and uses the first one that has the Run.
   - The CLI cannot ask the default Organization when, for example, it has no Dispatcher URL, or its sign-in ended. With one sign-in, the command stops with that failure.
   - When the default Organization's Dispatcher fails (for example, it is down and answers 5xx), the command stops with that failure. It does not ask the other sign-ins. Give `--org SLUG` to ask another Organization.
   - The command reads the Run (a GET request) from the Dispatcher of each other Organization. It sends the action or the message only to the first Organization that has the Run. Thus the text of `message`, `interrupt` and `hand-back` goes to no other Organization.
   - When the CLI cannot ask another Organization, the command goes on to the next one. For example, the Organization has no Dispatcher URL, its sign-in ended, or its Dispatcher does not answer.
   - When no Organization has the Run, the error names each Organization that the CLI asked, and the failure of each one that it could not ask. `wait` tries again when each of these failures is a Dispatcher that does not answer (a 5xx answer, a timeout or a connection error).
   - `solidtrace logout` removes the default sign-in from this machine, and `solidtrace logout --org SLUG` removes the sign-in of one Organization. When the default goes, the first other signed-in sign-in in slug order becomes the default. With no other signed-in sign-in, the first other sign-in becomes the default.

4. Check:

   ```bash
   solidtrace capture status
   ```

   It tells you if capture works on this machine. It marks each setup step with ✓ or ✗ (the sign-in, the Claude Code plugin, the captured repositories list and the uploads) and tells you what to do for each ✗. Until the plugin's hooks run for the first time, the uploads show …, and the first line says "Ready: run /reload-plugins in Claude Code, or start a new session, to start capture." That is not a fault. It lists the captured repositories, and on one line the repositories whose task list is on ([Tell the agents to keep the list](#tell-the-agents-to-keep-the-list)). Then it counts the Agent sessions on this machine as "uploaded", "not captured", "failed" or "not checked yet", and shows the failures and the newest Agent sessions. `solidtrace capture status --all` lists each Agent session.

### The home view

`solidtrace` with no arguments shows the home view of the current folder. It reads only the files on this machine and git, and sends no request:

```text
bin: ~/.local/bin/solidtrace
description: SolidTrace agent CLI. Captures Agent sessions and steers factory Runs.
signed_in[2]{organization,console,default,state}:
  acme,"https://console.example.com",yes,signed in
  globex,"https://console.example.com",no,signed out
repository: "github.com/acme/shop, captured, task list on"
uploads: "41 uploaded, 0 failed, 120 not captured"
tasks[2]{id,state,title}:
  t2,in_progress,Write the home view
  t3,queued,Add help lines
tasks_closed: "1 done, 0 dropped"
help[3]:
  Run `solidtrace task list` to list all the Agent tasks
  Run `solidtrace task add <title>` to add an Agent task
  Run `solidtrace --help` for the commands, and `solidtrace <command> --help` for one
```

- **The lines** are the sign-ins, with the default first (`no` with no sign-in), and the git repository of the folder. The table has each kept sign-in, also one whose sign-in ended (`signed out`: run `solidtrace login` again). The repository line tells if it is captured, from the captured repositories list kept on this machine. Then come the counts of `capture status` and the open Agent tasks of the Agent session (in Claude Code's Bash tool). The last line is the Organization's Dispatcher URL, from the same list, when the Organization has one.
- **The Agent tasks**: the table lists only the open ones (`queued` and `in_progress`), at most 20. `tasks_not_listed` gives the number of the other open ones, and `tasks_closed` the number of the done and dropped ones. `solidtrace task list` lists all.
- **The `help[]` lines** follow the state: how to sign in, where an Admin adds a repository that is not captured, how to add an Agent task, and `solidtrace runs list` when the list has a Dispatcher URL.
- **In each Agent session**: at the start of an Agent session in a captured repository (also at a resume, a `/clear` and a compaction), the plugin's `SessionStart` hook gives the agent the home view of that repository as context, with no `uploads` line. Its `signed_in` table has only the default sign-in, because the capture uploads this context to the default Organization. It gives nothing outside a captured repository, with no sign-in, or in a Run. Where the task list is on, the instruction of [Tell the agents to keep the list](#tell-the-agents-to-keep-the-list) comes first, then the home view.
- **Help**: `solidtrace --help` gives one line for each command. `solidtrace <command> --help` (or `-h`, or `solidtrace help <command>`) gives the help of that command, and `solidtrace help --version` the help of `version`. An unknown command exits 2. A call that a command cannot run exits 2 too: its error goes on stderr, then the help of the command or the line ``Run `solidtrace <command> --help` ``.

### What uploads, and when

- The plugin's hooks upload the new part of an Agent session when a turn ends (`Stop`, `SubagentStop`) and when the Agent session ends (`SessionEnd`). During a turn, a tool call that succeeds (`PostToolUse`) starts an upload, at most one time in 30 seconds for each Agent session and its subagents together. One long tool call uploads nothing until it ends, and a tool call that fails starts no upload. `SessionStart` uploads the Agent sessions that a crash or a closed terminal left. So an Agent session shows in Console after its first tool call that succeeds, or after its first turn ends.
- A hook never makes Claude Code wait: it starts the upload in the background. A failure goes to `capture.log` in the solidtrace config directory only.
- An Agent session uploads when the folder where Claude Code started is in a git repository (or a worktree of one) with a remote that matches a captured repository. An Agent session that starts in a folder that is not a repository does not upload, also when it works in a captured repository below that folder.
- The SSH and HTTPS remotes of a repository give the same name. The SSH-only hosts of a service give the name of its web host: `git@ssh.bitbucket.org:ws/repo.git` is `bitbucket.org/ws/repo`, and `ssh://git@ssh.github.com:443/acme/shop.git` is `github.com/acme/shop`.
- The CLI gets the list from SolidTrace and keeps it for at most 10 minutes. With no list, it uploads nothing.
- SolidTrace removes the credentials that its Redaction patterns match before it stores an Agent session.

### Auto-update

With auto-update, this machine keeps the `solidtrace` CLI and the `solidtrace` plugin at the release of your SolidTrace instance. You do not run a command or set a timer. The setup command of the Capture setup page turns it on. Without it, auto-update is off until you turn it on:

```bash
solidtrace auto-update on
```

`solidtrace auto-update off` turns it off. `solidtrace capture status` shows the setting, and what the next capture does.

To update now, also with auto-update off, run:

```bash
solidtrace update
```

It asks the instance of your default sign-in (or of `--org`) for its release, and runs the same setup script of that release in the foreground, with its output in the terminal. At the same release, it installs that release again, so a plugin that is missing or at another release is fixed. Like auto-update, it never installs an older release, and does nothing on a build from a checkout. The new plugin loads in the next Claude Code session, or after `/reload-plugins`.

How it works:

- Each answer of the instance has its release in the `SolidTrace-Version` header. After each upload, the background capture compares that release with its own version. The upload does not wait for the update, and an update problem does not make the upload fail.
- The capture installs only a release tag (`vX.Y.Z`) that is newer than this `solidtrace`. It never installs an older release. A build from a checkout (`dev`), on either side, does not update.
- The capture tries at most one time each hour. When two captures run at the same time, only one tries.
- The update is the setup script of the instance's release, with the folder of the running `solidtrace` as `SOLIDTRACE_INSTALL_DIR`. It moves the CLI, the marketplace and the plugin together. Its output goes to `capture.log` in the solidtrace config directory.
- The script tries to add the marketplace at the new release 3 times. When all 3 fail, it adds the marketplace and the plugin again at the old release, so the hooks continue to run capture. The script installs the CLI after the plugin, so the CLI stays at the old release too, and the next try in an hour does the whole update again.
- A running `solidtrace` keeps its file: the install renames the new file over the old one.
- The new plugin loads in the next Claude Code session, or after `/reload-plugins`.

When your Admin pushes the plugin with managed settings, the Admin controls the marketplace. Do not turn on auto-update there.

## Keep a list of the work: Agent tasks

An agent keeps the steps of its own work as the Agent tasks of its Agent session:

```bash
solidtrace task add "Read the parser" --start
solidtrace task add "Write the tests"
solidtrace task done t1
solidtrace task start t2
solidtrace task list
```

- **The commands** are `task add TITLE [--start]`, `task start ID`, `task done ID`, `task drop ID` and `task list [--json]`, each with `[--session ID]`. The Agent session is `--session`, else `CLAUDE_CODE_SESSION_ID`, which Claude Code sets in its Bash tool. With neither, the command exits 1. A wrong call exits 2.
- **The output** of a change is one line for the Agent task: the id, the state (`queued`, `in_progress`, `done` or `dropped`) and the title, as `t1 done Read the parser`. `task list` prints each Agent task, the done and dropped ones too, as a table in [TOON](https://github.com/toon-format/spec) (`tasks[2]{id,state,title}:` and one line for each Agent task, such as `t1,done,Read the parser`), or `no tasks`. Then `help[]` lines give the next commands. `--json` prints the object of the file.
- **The same command again** changes nothing. `task add` with exactly the title of an Agent task that is queued or in progress gives that one, and `--start` starts it. `task start` also reopens an Agent task that is done or dropped.
- **More than one Agent task** can be in progress, because subagents have the id of the same Agent session. A lock keeps two changes at the same time from a lost write.
- **A title** is one line of at most 200 characters, with no control character. The command collapses white space.
- **The file** is `<session id>/solidtrace/tasks.json` in the Claude project folder of the Agent session, at most 64 KiB. The file keeps room for a start, a done and a drop of each Agent task, so these changes always fit. Only a `task add` of a new Agent task can be refused: when, with that room, the file would be larger than 64 KiB. The old file then stays. A command does not overwrite a file that is not a list of version 1.
- **The upload**: the file uploads with the Agent session, as its other files do ([What uploads, and when](#what-uploads-and-when)). In a Run, the wrapper uploads it each 5 seconds.
- **Over MCP**: `list_agent_sessions` gives a summary of the list, and `get_agent_session` and `get_run` give all of it, also after the Agent session ended ([MCP](mcp.md#tools)). No Console page shows it. The list is that of the newest version of the file. A file that is cut, is not valid JSON, is not of version 1 or has no Agent task gives no list.

The list is the agent's claim of its work. SolidTrace does not check it.

### Tell the agents to keep the list

The agents are told to keep the list only where an Admin turned it on. It is off by default.

**The agents of a Project's Runs** are told in [the system prompt of the Run's harness](#the-system-prompt-and-the-first-message-of-a-run):

1. In Console, open the Project's page. In the **Factory** section, tick **Agent task list**, and click **Save** ([Set a Project's Factory settings](#set-a-projects-factory-settings)). The checkbox shows after the first save of the Project's Factory settings, with a Dispatcher of this release or later.
2. Each Run keeps the value that the Project had when the Run started, so a change applies to the Runs that start after the save. To turn it off, clear the checkbox and save.

**The agents of engineers** are told in the repositories where an Admin turned it on:

1. In Console, open **Settings → Agent sessions**. The section **Task lists** has one checkbox for each captured repository.
2. Tick the repositories, and click **Save**. Each member of the Organization can read which ones are on. A save needs no confirm, because it uploads nothing new. To turn it off, clear the checkbox and save. When you remove a repository from the captured repositories, its task list goes off too.

At the start of an Agent session in such a repository (also at a resume, a `/clear` and a compaction), the plugin's `SessionStart` hook gives the agent this instruction as context, before [the home view](#the-home-view):

```text
Keep a task list, so that a person can see your work at each time:
- 'solidtrace task add TITLE' adds a task ('--start' also starts it). 'solidtrace task start ID', 'solidtrace task done ID' and 'solidtrace task drop ID' change one, and 'solidtrace task list' shows the list.
- Add one task for each step of the work before you start it.
- The list must be true at each time: each task that you or a subagent works on now is in progress, and the other tasks are not. Start a task before its first step, and mark it done as soon as it is done.
- Subagents share your list, but they do not get this instruction. Start a task before you give it to a subagent, and mark it done when the subagent's work is done.
- When the direction changes, change the list first: add the new tasks and drop the tasks that are not needed.
- After a compaction of the context, run 'solidtrace task list' before you continue.
```

- **No request**: the hook reads the captured repositories list that the CLI keeps on the machine ([What uploads, and when](#what-uploads-and-when)), so a change reaches a machine when the CLI gets the list again, after an upload when its copy is more than 10 minutes old. A machine with no sign-in or no kept list gives no context. A list that an older CLI kept gives the home view with no instruction.
- **The repository** is matched as capture matches it: an entry `host/workspace/*` turns it on for each repository of the workspace.
- **An older plugin** works too, as the hook is the same `solidtrace capture --detach`. The CLI must be of this release or later.

In a Run, the Stop hook also refuses a report of `done` while an Agent task is in progress, one time for each report. A Run with the Agent task list off has no list, so the hook refuses nothing. The agent then marks each finished task done (`solidtrace task done ID`) and drops each task that is not needed (`solidtrace task drop ID`), or does the rest of the work and reports again. A report of `needs-a-person` or `failed` is not refused.

## Read the Agent sessions

Each member opens **Kitchen** → **Agent sessions** in the Organization's navigation. The page lists each Agent session with activity in the time range (7 days if you set no range), the newest activity first unless you sort by another column: the title, the start, the last activity, the person or the Run, the repository, the model and its effort (as `claude-opus-5-5 · high`), the tokens, the estimated cost, and the counts of messages and tool calls.

The title of an Agent session is the one that Claude Code shows for it:

1. The last name that a person gave it with `/rename`. A later `/rename` replaces an earlier one.
2. Else the last title that Claude Code made for it. Claude Code writes a new title as the Agent session goes on, so the title can change.
3. Else the start of its first person message, on one line. For the Agent session of a Run, this is the start of the task, with no note that the factory adds. A slash command shows as the command and its arguments, and a shell command as `!` and the command.
4. Else the Agent session has no title, and the pages show the start of its id, in grey.

Only the main transcript gives the title: a subagent's title lines do not change it. A long title is cut with "…" in the list; hold the pointer on it to read all of it. On a phone, the title is the main text of the row, with the person or the Run, the start and the repository below it.

An Agent session that SolidTrace parsed before v0.23.2 has no title, until new lines of it have a title that Claude Code made or a `/rename`. This is also true for an Agent session that was live during the update: when all its lines with a title uploaded before the update, it has no title until Claude Code writes its title again, at its next turn.

The activity of an Agent session is the times of its transcript lines that have a timestamp. Claude Code writes some lines with no timestamp, such as its title, the last prompt and the mode. Such a line is not activity, so an old Agent session that uploads again, or that a person only opens again, does not show as active at the time of the upload. A transcript with no line that has a timestamp has no activity, so it is in no time range. Its page shows the time when SolidTrace stored it as its first and last activity. Agent sessions that SolidTrace parsed before v0.23.3 keep their times.

- Filter by time, person, repository, **Project (Runs)**, and Run or no Run. The Project filter selects the Agent sessions of Runs only, because an engineer's own Agent session has no Project. Use the repository filter to find those. The **Project (Runs)** and Run filters show only when the Factory is on, and the Project list holds only the Projects whose Runs have Agent sessions in the range. The filters are in the page's URL, so you can share a filtered view.
- **Last activity** shows how long ago it was: "a few seconds ago" in its first minute, then "5 minutes ago", "3 hours ago" or "2 days ago". It changes each 30 seconds while the page is open. The hover text shows the time. A live Agent session is at the top, with "a few seconds ago" after a reload of the page.
- Sort the list by **Start**, **Last activity**, **Tokens** or **Estimated cost**: click the column's heading. The first click shows the latest times, the most tokens or the highest cost first; a second click turns the order around. An arrow next to the heading shows the sorted column and its direction. An Agent session with no cost comes after those with a cost, in both directions. The order is in the page's URL (`sort` and `direction`), with the filters, and a change of the range or a filter keeps it.
- The totals of tokens and estimated cost are for the Agent sessions that the filters select. The page shows the first 500 of them in its order; the totals include all of them. SolidTrace sorts all of them before it takes the 500, so the most expensive Agent sessions of the range are always on the page.
- The model and the effort of an Agent session are those of the latest reply in its main transcript, not in a subagent's. The effort is the one that Claude Code writes on each reply (`low`, `medium`, `high`, `xhigh` or `max`), from Claude Code 2.1.296. An Agent session that SolidTrace parsed before v0.24.0 has no effort until new lines of it are parsed; its page says "Not known".
- The current step of an Agent session shows over MCP only ([Over MCP](#over-mcp)). An Agent session that SolidTrace parsed before it kept the current step has none until new lines of it are parsed.
- The cost is an estimate at list prices, not an invoice. It is Claude Code's own estimate when the transcript has one after its last reply, and else the tokens at the list price of each model. An Agent session whose model has no list price has no cost, and the totals say how many Agent sessions they do not include.

### Read one Agent session

Click a row in the list to open the Agent session page.

- The page's heading is the title of the Agent session.
- The header shows the person or the Run, the repository, the folder, the parent Agent session (a link, for a fork or a `/clear`), the model, the effort, the first and last activity, the tokens by kind, the estimated cost and the flags.
- Under the header, **Resume on another machine** gives the `solidtrace resume` command of the Agent session, with **Copy**. It says that the command continues the Agent session on the machine where it started, and starts a new Agent session from its history on another machine. See [Resume an Agent session on another machine](#resume-an-agent-session-on-another-machine).
- The timeline shows the person messages, the agent replies and the tool calls in time order, the oldest step first, as a chat reads. Choose **Newest first** above the timeline to see the newest step first; **Oldest first** goes back. Your browser keeps the choice, with the choices of what to show. Each tool call shows its input, with its output below it. The agent's replies and its thinking show as Markdown; a person's messages show as plain text. The title of each reply shows its model and its effort, as `claude-opus-5-5 · high`, but not on a small screen.
- A message that a person sent while the agent worked shows at the time when the agent got it, not at the time when the person wrote it.
- Hook feedback, subagent prompts and the notices of background tasks show as "Not from a person". In an engineer's own Agent session, each person message is from that engineer.
- A slash command, such as `/compact`, shows once, as a person message in mono: the command and its arguments. Claude Code's output of the command shows under it, after a ⎿ mark, with no colour codes of the terminal. The output is "Not from a person": it is not a person message, and not a turn. Claude Code's caveat before a command is for the model, and does not show.
- A shell command that a person runs with `!`, such as `! terraform plan`, shows in the same way: once, in mono, as `!` and the command, with its output under it after a ⎿ mark. The output is the command's stdout and then its stderr, with no colour codes of the terminal. The output is "Not from a person". Logs that SolidTrace parsed before v0.24.1 keep the role "person" for the output, but the page still shows it under the command.
- After a `/compact`, or when the context is full, Claude Code writes a summary of the conversation as a message. It shows as one quiet line, **Compaction summary**. Click it to read the summary. Claude Code's tags in it, such as `<tools-used-before-summary>`, show as headings.
- A subagent shows inside the tool call that started it. Click it to open its steps.
- A long Agent session loads in pages. In the oldest order it loads from its start: click **Load more steps** at the end of the timeline for the later steps. In the newest order it loads from its end: click **Load earlier steps** at the end for the earlier steps.
- To send a person to one message, click the link icon (**Copy link to this message**) in the title of the message. This copies a link to the message.
  - The link opens the timeline from that message, in the oldest order. The message is marked and scrolled into view, also when it is far into a long Agent session.
  - Above the timeline, a line says that the timeline starts at a linked message. To see all of the timeline, click **Show from the start**, or choose an order.
  - When the timeline does not have the message, the link opens the timeline from its start.
  - The messages in a subagent have no link.
- A **cut** or **partial** flag means that the record is not complete, so a resume of this Agent session can fail. The page says so above the header. When a Run's next Execution finds its current Agent session so, it does not resume it: a new Agent session joins the Run, starts with the task and the messages, and becomes the Run's current Agent session. A value marked **cut** was cut at the Log limits; the raw line has all of it.
- Click **Show full** on a cut value to read its raw line, as the record keeps it: with the secrets redacted.
- To find a step, type in the search box above the timeline. The search shows the steps of this Agent session, and of its subagents, that have the text, with any case. Click **Clear** to see the timeline again.

### Search across Agent sessions

To find which Agent session did a thing, type in the search box at the top of the Agent sessions page. It opens the Logs explorer on the Agent Project, with your text as the search, over the last 7 days. Each line of a transcript is a Log there: `file` is the transcript's path, and the attributes under `agent.` hold the Agent session id, the role and the tool name. A reply's Log has its model in `agent.model` and its effort in `agent.effort`. Choose a longer range in the explorer when you accept a longer wait.

An agent can do the same over MCP: `query_logs` on the Agent Project runs a Query on the transcript Logs. `list_projects` names the Agent Project.

### Over MCP

An agent reads the Agent sessions with two MCP tools ([MCP](mcp.md)): `list_agent_sessions` lists them in a table of columns and rows, each with its title, its current step and its Agent tasks, with the filters of the Agent sessions page, and `get_agent_session` reads one Agent session's header and its timeline in pages, or searches it. A token with `mcp:read` can call both. `list_agent_sessions` gives at most 50 Agent sessions, or the `limit` that the agent sets, at most 200, with the totals of all of them. Its `sort` (`last`, `start`, `tokens` or `cost`) and `direction` (`desc` or `asc`) sort them as the page's headings do, before the limit: `sort: cost` gives the most expensive Agent sessions first. When it says `more`, the agent narrows the range or filters by person or repository.

The current step (`current_step`) tells what an Agent session works on now, so the agent does not have to read the transcript. It has the last person message, the last agent text, the last tool call with its description, and the kind of the last line with a timestamp. The kind `system/stop_hook_summary`, `system/turn_duration` or `system/away_summary` means that the turn ended. The kind `user/interruption` means that a person stopped the turn, and `user/command_output` is the output of a local command, such as a slash command. An interruption or an output that SolidTrace parsed before it kept these kinds has the kind `user` or `user/text`. They come from the main transcript only, after the Redaction patterns, and each text is one line of at most 200 characters.

## Resume an Agent session on another machine

`solidtrace resume` continues an Agent session. Use it to continue your Agent session from your dev VM on your laptop, or to continue from the Agent session of a colleague or a Run.

The Agent session page shows the command under **Resume on another machine**, with **Copy**. Run it in a checkout of the repository of the Agent session:

```bash
solidtrace resume 0b6c2f1e-6a51-4c8e-9a3d-0f6d1c2b3a41
```

Options:

- `--print` prints the command of Claude Code and its folder. It does not start Claude Code. On another machine, it downloads first.
- Arguments after `--` go to `claude`, for example `solidtrace resume <id> -- --model claude-opus-5-5`.

### On the first machine: the same Agent session

The command first looks for the transcript of the Agent session in the Claude Code project folders of this machine (`CLAUDE_CONFIG_DIR/projects`, else `~/.claude/projects`). When it finds the transcript, and the folder where the Agent session started is on this machine, it starts `claude --resume <id>` in that folder. The Agent session continues with the same id, and its new turns upload to the same Agent session in SolidTrace. The command does not ask SolidTrace, so it needs no sign-in.

### On another machine: a new Agent session from the history

When this machine does not have the Agent session, or the folder where it started is gone, the command does these steps:

1. It asks SolidTrace for the Agent session: its repository and its folder.
2. It finds the root of the checkout of the current folder, and makes sure that a remote of the checkout is the repository of the Agent session.
3. It downloads the Agent session into a new temporary folder. It does not put the download in a Claude Code project folder.
4. It makes a new id, and starts `claude --resume <the transcript in the temporary folder> --fork-session --session-id <new id>` in the folder of the Agent session in this checkout. It tells you the new id.

The new Agent session starts with the full history. It is your Agent session: its turns upload to SolidTrace under the new id. The first Agent session does not change. This is the same for your own Agent session, another person's and a Run's. Capture sends the first Agent session as the parent of the new one (`parent_session_id`), so the header of the new Agent session's page links to it under **Parent Agent session**. The lines of the copied history show the person of the new Agent session, not the person who wrote them: open the parent to see who wrote them. To work in a live Run, use `solidtrace take-over`.

Capture does not find the downloaded transcript, because it is not in a Claude Code project folder. So this machine never uploads a copy of another person's or a Run's Agent session. Capture finds the start folder of the new Agent session in this checkout, also when its history has the folders of the first machine. A second `solidtrace resume` of the new id on this machine continues it with the same id.

Claude Code keeps large tool outputs in files of the Agent session, and the transcript names them by their paths on the first machine. After a resume on another machine, Claude Code cannot read these files. It still has the start of each output in the transcript.

Be careful with the Agent session of another person. The transcript of an Agent session of another member or of a Run is the text of that person or that Run. Claude Code reads it as its own history and continues from it. When you do not trust the Agent session, read it on its Agent session page first.

### The branch

On another machine, the command reads the git branch of the last turns of the Agent session. When the checkout is on another branch, the command tells you to run `git switch <branch>`. When the checkout does not have the branch, it tells you to run `git fetch` and then `git switch <branch>`. The command does not change the checkout.

When the folder of the Agent session is not in this checkout, for example because the Agent session made it on its branch, the command stops. Switch to its branch, and run `solidtrace resume` again.

SolidTrace has only the transcript. Changes that the Agent session did not commit and push are not in SolidTrace, and they are not on this machine.

### When the command refuses

On another machine, the command stops with exit code 1 and tells you what to do when:

- The sign-in does not have the Scope `sessions:download`. Run `solidtrace login` again.
- SolidTrace has no such Agent session in your Organization.
- The current folder is not in a git checkout, or the checkout is of another repository. The message names the repository to clone.
- The folder of the Agent session is not a folder in its repository.
- SolidTrace has no transcript of the Agent session.
- The transcript is **partial** or **cut** in SolidTrace. Then a resume is not promised: start a new Agent session.
- SolidTrace did not make the last uploads ready in 2 minutes. Run the command again later.
- The folder of the Agent session is not in this checkout. Switch to its branch, and run `solidtrace resume` again (see [The branch](#the-branch)).
- The server answers 403 because it is older than the CLI. Ask the operator to upgrade Console and EventStore.

### The Scope and the sign-in

A resume on another machine needs the Scope `sessions:download` ([MCP](mcp.md)). It downloads each Agent session of your Organization's Agent Project: yours, another person's and a Run's. It gives no new access, because each member can read these Agent sessions in Console. `solidtrace login` asks for it. A sign-in from before this release does not have it, so run `solidtrace login` again. You can also put it on your own API token. A child token of a Run never has it.

## Record what each review found: the review skills

The `solidtrace` plugin also has the review skills. They review a change in two stages, open its PR, work on the PR's feedback, and record every finding with every decision on it:

- **`/solidtrace:code-review`** reviews one step of a feature. The agent can also start it after each step of a build. Three reviewers run at the same time: bugs and spec, and tests, on the session's model, and code quality on Sonnet. They read the repository's `REVIEW.md` sections and its coding standards file, when these exist. Each reviewer writes its findings to a file. The agent decides each finding: `fix`, `dispute`, `trivial`, `defer` or `ask`. A verifier checks each finding that the agent disputes or calls trivial. The agent records a `solidtrace-findings` block with `solidtrace review block <files>`: the agent gives its decisions, and the command takes the text of the findings from the files, checks the block and prints it. The block is in the transcript inside that tool call, not in the reply text, and a subagent's blocks are read from its own transcript. The block has the model and effort of each reviewer. Each finding has an id (`F1`, `F2`) and its events (`found`, `triage`, `verify`). A later review keeps the id for the same root cause. After the fixes, the agent commits them with a `Review-Findings: run 1: F2, F5` trailer. Then `solidtrace review fixed` records the update block of that commit, which gives each fixed finding the commit and its files. A changed decision goes in an update block too. So a fix can be found from the commit too, with `git log --format='%H %(trailers:key=Review-Findings,valueonly)'`.
- **`/solidtrace:deep-review`** tries to break the whole branch with several adversaries, each in its own worktree, and keeps only the findings that a run proves again.
- **`/solidtrace:ha-review`** and **`/solidtrace:security-review`** each run one reviewer of the final stage on a range of commits: high availability and infrastructure, or security. With no range, the range is the branch diff from its merge base with the default branch. They decide, verify, ask the person, fix and commit as `code-review` does, and record their blocks with their own skill names. When a security fix changes code, `security-review` reviews the fix diff once more, and stops after that second round. `open-pr` and `update-pr` run both, so you type them only to review a branch alone.
- **`/solidtrace:open-pr`** runs the final stage, then pushes the branch and opens its PR (Bitbucket, GitHub, or `solidtrace pr` in a Run). Before the final stage, the agent cleans up the branch with the `deslop` skill, then removes comments with pstack's `no-comments` skill, and commits each cleanup. The final stage reviews the whole branch diff, in this order:
  1. the deep review;
  2. `ha-review`;
  3. the person's decisions, and the fixes;
  4. `security-review`, last, because a fix can add a fault.

  The Verification section of the PR body lists under **Not checked** each commit after the `head` of the last security block, because no review saw it. The Review record has the `base` and the `head` of each review.

  In a Run, `open-pr` and `update-pr` give the folder of the record to `solidtrace pr` (`--record`), for the [PR gate](#the-pr-gate). When the gate refuses, the agent does each repair, makes the record and the PR body again after a new commit or decision, and runs the call again. When the same item is refused a second time, it writes the record to the Agent session and reports `needs-a-person`. With a CLI that is older than the flag, it runs the call without the flag.

  When the branch already has an open PR, `open-pr` stops and points to `update-pr`. `/solidtrace:open-pr local` does all of this, but does not push. It writes the PR to `solidtrace-pr/<branch>.md` in the repository's Git folder, and the record gets `"pr": "local:<path>"`. Use it to test the skills, or to read the PR before it goes out.
  When the change has commits in more than one repository, for example in a superproject and its submodules, `open-pr` does one final review of all of them: each reviewer, checker and adversary gets the diff of each repository, so that it can find a bug between two repositories. It opens one PR in each repository, in merge order (a repository before the repositories whose code needs it), and each PR body starts with a line that links each PR of the change in that order. The first PR has the full body and the Review record. Each other PR has a short body, with only the changes of its repository, and points to the first PR. A Run opens a PR in its own repository only, and gives the branches of the others. `update-pr` finds the other PRs from that line, and updates each PR whose repository changed.

  While the branch pushes, `solidtrace review record start` makes the digest of the Agent sessions and builds the mechanical part of the record from it: the runs, the ids, each finding's events, the fixes and the outcomes. The record keeps `head`: the HEAD commit of the current directory at this start. `review record finish` keeps that value, also after a new commit. When there is no commit to read, `start` gives a warning, and the record has no `head`. A record from an older CLI has none too. Each run keeps the `base` and the `head` of its block when each is the full hash of a commit, and `plugin`, the version of the `solidtrace` plugin whose skill the transcript of the block loaded last. Else the value is `null`, and for a base or a head the command gives a warning. Each run also keeps `cost`: the seconds and the tokens of its span. The span starts at the latest of these before the run's block, in the same transcript: a review start, a load of a skill of the installed `solidtrace` plugin, a Read or a Bash call that names the `SKILL.md` of such a skill, or a block. With none, it starts at the first line. It ends at the block. Its tokens are those of the transcript's messages in the span, and of all the messages of each subagent of the session that started in the span. Each message counts one time. Each run also keeps `dropped`: each finding that a reviewer dropped, with its reviewer, its title and why. A block from an older plugin gives only counts, so its run has `null`. A Sonnet subagent that can only read files adds notes: the story, what the person said, and what the reviews missed. The record keeps `notes_by`: the model and the effort of that subagent, and the version of the `solidtrace` plugin whose skill the session loaded last. It is `null` for a record with no notes, and for a record from an older plugin. `solidtrace review record finish` takes the notes from the last reply of that subagent, merges them, works out the outcomes again, and checks the record. Each finding keeps its events in time order:
  - what the reviewer found;
  - the agent's decision, and the verifier's verdict;
  - what the person said, and what the agent then found and changed;
  - the fix.

  A problem that the person, a later agent or a test run found is a finding too, with `found_by`. So the record also shows what the reviews missed. The record tells the `story` of the feature, and gives the outcome of each finding: `fixed`, `ignored_by_person`, `disputed`, `deferred`, `ignored_trivial` or `open`. The PR body gives the human reviewer a short summary of the record, in at most 60 lines, with the six sections of pstack's Opening a PR: Why, What changed, Scope, Tradeoffs, Blast Radius and Verification. Blast Radius says whether a revert undoes the change, the deploy steps, what the change reaches, and the findings that need the reviewer's decision. Verification has one table row for each claim, with its test, its live check and the links of the files that prove it (see [Prove a PR with screenshots and videos](#prove-a-pr-with-screenshots-and-videos-artifacts)), and links to the Review record, which has each finding and each fix. `solidtrace review record finish` refuses a body of more than 60 lines. The skill writes the body as the re-pitch that the `/wait-what` skill asks for, in the form of pstack's `technical-writing` skill when pstack is installed. At the end, the agent runs `solidtrace review record finish "$dir" --pr <the PR>`. The command checks the record, writes it to the folder of the Agent session, and prints one line with its round, its counts and the path of the file. A second line gives `link:` and the record's page in Console, `<Console URL>/<org>/review_records/record?key=<the PR>`, which shows the newest round of the PR once the capture uploads it. When `SOLIDTRACE_AGENT_SOCKET` is not set, as outside a task Run, this line is there when the CLI is signed in. When it is set, as for the agent in a task Run, no sign-in is necessary. Then the address of the page starts with the SolidTrace URL of the Dispatcher's settings (`DISPATCHER_SOLIDTRACE_URL`). When it is set and the Dispatcher or the agent VM image is too old, the line is not there. The final reply has at most 20 lines. Its parts are **The PR**, **Your decision**, **Before you merge**, **Proof** and **Decided for you**, in this order. **Your decision** lists the open `ask` findings. **Proof** has one line of review counts, one line on the tests, and the link of the Review record. The reply does not repeat the PR body or the JSON of the record. The agent writes it with `technical-writing` and `unslop`, as it writes the PR body.

- **`/solidtrace:update-pr`** records the fixes after the person's review of an open PR, and runs `open-pr` again on it: it changes the PR's body instead of opening a new PR. The person says in their words what they fixed and what is still to fix, for example `/solidtrace:update-pr I changed how the two kinds of pins merge`. When it cannot tell why the person made a change, it asks, with options that it reads from the diff. Each issue becomes a finding with `"reviewer": "human-review"` and `found_by` the person, in one block of the `pr` stage. The agent commits the person's uncommitted fixes, fixes the issues that are still open, and commits each with the `Review-Findings` trailers. Then it cleans up and reviews the commits after the `head` of the last security block of the PR's sessions. It runs `deslop` and `no-comments`, then `ha-review` and then `security-review` on them, and `deep-review` too when one of them is new work (a commit with no `Review-Findings` trailer). Then it pushes, writes the next round of the record, and updates the PR body, which lists this round's fixes in **Fixed after human review**. A record replaces the earlier rounds of the same PR. It does not read or answer the comments on the PR. `update-pr local` updates the local PR file.
- **`/solidtrace:deslop`** and **`/solidtrace:wait-what`** are copies of the skills of the same names, from Cursor's `cursor-team-kit` and from `mattpocock/skills` (both MIT). `open-pr` cleans up the branch with `deslop`. `open-pr` and `update-pr` write the PR body with `/wait-what`, which sets the words, and pstack's `technical-writing`, which sets the form. `open-pr` then checks its title and body against pstack's `unslop` rules. A copy in the repository (`.claude/skills/<name>`) or in `~/.claude/skills/<name>` comes before the plugin's copy. The setup script installs pstack, and pstack runs on its own default models. `/pstack:setup-pstack` changes them.
- **`/solidtrace:walk-dont-run`** goes through findings, questions or changes one item at a time. The agent reads everything first, puts the items in order, and gives one item in each reply, as the re-pitch that `/wait-what` asks for, with one question at the end. An item stays open until the person agrees, declines, changes it or puts it off. Without `/wait-what`, the agent writes short sentences in the words of the repository's glossary.
- **`/solidtrace:understand <ask>`** shows the person how the part of the system that their ask touches works today, before they plan the change with the agent. The agent follows pstack's `teach`, which runs `how` and `why`. Then it searches the code for every path that touches what the ask changes: every writer, reader, copy and way in. A path that must do what the ask needs and does not is a gap. The agent picks the views that the ask needs (a data flow, a user flow, timing, states, a data map, ownership) and makes a one-file HTML page (`understand.html`) with the page code of `same-page`. Each flow is one diagram that builds up step by step, with Back and Next, and a gap is drawn red and dashed. The page lists each gap, the traps that would make a plan wrong, why the code is this way, where to read, and questions to ask next with `/pstack:how` and `/pstack:why`. It is a first map, not all of it: the person asks for more where they need it. A subagent with no context reads the page and says each flow back, and lists the words that are not explained and the items that read two ways. The agent fixes the page until it says each flow back as meant. For a small area (one file or one short flow, with no gap), the agent explains it in the chat.
- **`/solidtrace:same-page <ask>`** checks that the agent understood the ask before any work starts. The agent reads what the ask names, then says the ask back in its own words, in six parts: the problem, the goal, why it matters, what done looks like, what is out of scope, and what it is not sure of, as questions. It writes in the words that `/wait-what` asks for. The work starts when the person confirms all six parts. With no ask, the agent uses the task of the conversation. For small work (one part of the product, 2 decisions or fewer), the reply is the brief. For larger work, when the person confirms, the agent makes a one-file HTML page (`same-page.html`) of the six parts and the decisions taken, each with its reason, for a reviewer who was not in the conversation, for example a senior dev who checks that a dev and their agent are on track. A subagent with no context reads the page, says it back, and judges six statements of a plan. The agent fixes the page until that subagent says it back as meant and judges all six correctly, and puts each gap that it finds in the page, as an answer or as an open question. The page has a diagram only where words cannot show how the parts connect, and a click on a part shows what it does. The agent then asks if the person wants a narrated video (`same-page.mp4`) of the page too: it takes 3 to 6 minutes to make. Its voice runs on the machine, so the words of the ask do not go out.
- **`/solidtrace:explain-pr <PR>`** makes a narrated walkthrough video of a PR for its reviewer, as the author on a review call. The agent reads the diff and finds the one request or job that most of the change is on (the flow). It makes an `understand` page of the PR, with the diff hunks in red and green in the order of the flow, and fixes each correction that the person gives. Then it writes a beat file in the format of `same-page`: the new things, a diagram of the flow, one scene for each flow step with its hunks, the changes off the flow, and what the reviewer must check. A subagent that only listens marks each spoken line that a listener cannot follow, and the agent rewrites those lines. The video has one chapter marker for each part, and a changed line renders only its own scene again. The agent uploads the video as an Artifact and gives the link.
- **`/solidtrace:skill-feedback`** sends a [Skill feedback](../GLOSSARY.md) report to SolidTrace: an output of a skill, such as a PR body from `open-pr`, did not help the person who read it. The agent also starts it by itself when the person asks it to explain, re-pitch or correct such an output: it gives the explanation first, then sends the report and says so in one line. It sends a report only from a Captured repository, and does not ask the person first. The report has the skill, the kind, the trigger (`person` or `agent`), what the output said, what the reader needed and what the agent added, and the PR and the Agent session when it knows them. Members read the reports and their counts with the MCP tool `list_skill_feedback`, and add notes to a report and close it with `update_skill_feedback` ([MCP server](mcp.md) › Tools).
- **`/solidtrace:good-night <task>`** keeps the agent at work when the person goes offline. The agent writes the task and its done check in `~/.cache/good-night/<date>-<slug>.md`, then works until the check passes. It does not ask questions: it takes the way that is easiest to undo, and writes each decision with its reason, its proof and how to undo it. It does not merge, release, deploy, force-push, delete data or send messages: it writes each of these, with its command, under **Waiting for you**. At the end it writes a **Morning summary** at the top of the log. With no task, the agent uses the open work of the conversation.
- **`/solidtrace:tutorial`** is a short tutorial: set up the skills, plan a change, build it with `/solidtrace:autobuild-feature` (or a local PR with `use local pr`), what it records in the Review record, when to skip the deep review, and how to ask `/pstack:poteto-help`. It does no other work.

The repository can set the model and effort of each role in `.solidtrace/review.toml`:

```toml
[models]
code-quality = "sonnet high"
deep-review = ["opus xhigh", "sonnet xhigh"]
record = "sonnet medium"
```

The roles are `bugs-and-spec`, `tests`, `code-quality`, `verifier`, `ha-and-infrastructure`, `security`, `deep-review`, `record` and `acceptance`. `inherit` is the session's model. A role with no line keeps its default. The defaults are the values above, `sonnet high` for `acceptance`, `inherit high+` for `bugs-and-spec`, and `inherit` for the other roles. `inherit` with no effort runs at the session's effort. An effort with `+`, such as `high+`, is that effort or the session's effort, the higher of the two: `bugs-and-spec` runs at the session's effort, but never below `high`. A model with no effort runs at `high`. `solidtrace review models` prints the model and the effort of each role in the current repository, one line each: `<role> <model> <effort>`, and `deep-review[<n>] <model> <effort>` for each adversary. In it, `inherit` is the session's model alias and effort. A value that is not valid gives the default, with a line on stderr. The skills run this command one time and pass each role the values of its line. Each block records the model and effort that the skill passed to each reviewer, so a team can compare them.

A feature often spans several Agent sessions. Before the record, `open-pr` runs `solidtrace review sessions`, which lists the sessions on this machine that made one of the PR's commits (`strong`), checked out its branch, or changed one of its files. The record gets the current session, each `strong` one, each one that the person names, and another one only when its title names the same work.

The record reads `solidtrace review digest --session A --session B`, not the transcripts: one short timeline of these sessions in time order. Before a session's first review, it keeps the task, the person's messages, the delegations and the commits. From the first review on (a review start, or a findings block in the agent's text or a subagent's report), it also has the agent's texts, the findings blocks, the subagents' reports and the edits. Each commit event keeps the commit's `Review-Findings` trailers whole. Then `solidtrace review check --digest D --record R` checks the record against the digest: each block finding and each trailer reaches the record, each outcome agrees with its events, and each claim cites an event of the digest. It exits 1 when it finds a problem. A session on Bitbucket needs `BITBUCKET_TOKEN` for `open-pr` to open the PR: a person's Atlassian API token with `BITBUCKET_EMAIL`, the account's email, or an access token of a repository, a project or a workspace with no email. The API token needs the scopes `read:user:bitbucket`, `read:repository:bitbucket`, `read:pullrequest:bitbucket` and `write:pullrequest:bitbucket`. Without it, `open-pr` gives the link that opens a new PR, and the body to paste.

In a captured repository, the record uploads with the Agent session, and SolidTrace keeps it as the PR's **Review record** (see [Read the Review records](#read-the-review-records)).

## Read the Review records

Each member opens **Kitchen** → **Review records** in the Organization's navigation. The page has one row for each PR whose `open-pr` or `update-pr` Agent session uploaded, the PR stored last first: the title of the PR (the PR itself, when Console did not read its title), its PR state (**Open**, **Merged** or **Closed**, with **· N after review** when N commits came after the last review, see [PR states](#pr-states)), the round, the time when SolidTrace stored it, the counts of findings, fixed findings, findings that the reviews missed and confirmations not given, and a link to its Agent session. A row shows the newest record of its PR: the highest round. Next to the round, the page says how many earlier records the PR has. A record with no PR (`"pr": null`) has a row of its own for its Agent session, named **No PR**. The page shows the 500 PRs stored last.

- A finding that the reviews missed is one that a person, an agent or a test run found (`found_by`), not a reviewer.
- A confirmation not given is one whose `given` is false or not known.
- **Open the PR** opens its PR. A local PR (`local:<path>`) has no link.

Each Agent session that made a Review record links it: under its title on the **Agent sessions** page, as **Review record, round** and the round, and as **Review record** in the header of its page. The link opens the round that this Agent session made, which can be older than the PR's newest round. When the session made more than one record, the link opens the record that SolidTrace stored last. When EventStore cannot answer in 3 seconds, or is older than Console, the list shows no such links, and the header shows **Not known**.

Click the PR to open its record. The page shows:

- the title of the PR, the PR, its round, the time it was stored, its Agent session and the counts;
- the PR state: merged into the target branch at a time as a commit, closed at a time, or open with the time of the last check. When the last read of the PR failed, the page shows the error. Under it, **After the last review** shows the commits that no review saw, each with its short hash, its time and its subject (see [PR states](#pr-states));
- the PR body, as Markdown. A link in it to an Artifact of the record opens the file in a popup. A record from plugin 0.24 or earlier does not keep the PR body, so its page says that the record has no PR body;
- the story of the feature;
- the review runs, with the skill, the stage, the step, the reviewers with their models and efforts, and the verifier. A run with no data (an earlier record made it from a findings block that could not be read) shows **No data** across its row;
- each finding with who found it (**missed** when the reviews did not), its severity, its title and place, its decisions in the order of its events (as `trivial, verifier pushed back, person asks fix, fixed`), and its outcome. **Details** shows its scenario and the words of its events: why, what the person said, what the agent found, and the files;
- the confirmations, each **Given**, **Not given** or **Not known**;
- the Artifacts of the Agent sessions of all the rounds of the PR. A click opens a file in a popup, with the previous and the next file (← and →) and a link to its page. A click with Ctrl, Cmd, Shift or the middle button opens its page;
- the rounds of the PR, when it has more than one. Click a round to open it.

The record is what the agent wrote, with the words of PR commenters in it, so the pages show it as text, never as HTML or Markdown. The PR body is the one exception: it shows as Markdown with the rules of a Text block. Its raw HTML is skipped, an image shows as a link, and a link opens in a new tab.

SolidTrace reads the record from the file that `solidtrace review record finish` writes: `<session id>/solidtrace/review-records/round-<n>-<h>.json` in the Claude project folder of the Agent session, when it is valid JSON of version 2 ([ADR 0024](adr/0024-review-records-come-from-the-final-reply-of-an-agent-session.md)). The capture uploads the file with the Agent session, so a record of up to 32 MiB uploads. An Agent session from before that command gives its record in a `solidtrace-pr-record` block of its final reply, and SolidTrace reads that block too. When one agent message has more than one block, the last one counts. So:

- A record shows when its Agent session uploads: in a captured repository, or in a Run.
- An Agent session that SolidTrace parsed before Review records came has no Review record. SolidTrace does not read the old lines again.
- A record that is not valid JSON, or not version 2, does not show. The CLI refuses such a record and writes no file. A block in a person's message, a subagent or a tool output does not show, and a file in another folder does not show.
- When the agent writes the same round of the same PR again, the new file replaces the earlier one, and only the new record shows. Of one Agent session's records with the same PR and round, only the last one shows.
- The records follow the Agent Project's Retention, as the Agent sessions do.

### Over MCP

An agent reads the Review records with two MCP tools ([MCP](mcp.md)): `list_review_records` lists the newest record of each PR, as the page does, and `get_review_record` reads one record with the rounds of its PR. It gives the findings in pages of 30, and `findings_from` and `findings_limit` select a page. Only the first page has the PR body, and it cuts a body of more than 16,000 characters (`pr_body_cut` is `true`). The Review record page shows all of it. A token with `mcp:read` can call both. To compare the reviews of many PRs, an agent lists the records, then reads each one, page by page, until `next_findings_from` is `null`.

### PR states

Every 10 minutes, Console reads the title and the PR state of each PR of the Review records from its forge: open, merged or closed. It also reads the PR's commits that came after its last review, which no review saw. The Review records pages show them, and `list_review_records` and `get_review_record` give them as `pr_state`. No person runs a command for it.

- Console reads the PRs on bitbucket.org (`/pull-requests/<n>`) and on github.com (`/pull/<n>`) of the 500 PRs stored last. It does not read a local PR (`local:<path>`), or a PR on another host.
- For a merged PR, Console keeps the target branch, the full hash of the merge commit and the time of the merge. For a closed PR, it keeps the time of the close. Bitbucket's declined and superseded PRs are closed.
- Console does not read a merged or closed PR again, unless its last read had an error or was before Console kept the title. So when a person opens a closed PR again, the pages continue to show it as closed.
- When the forge refuses a read (401, 403 or 404), the PR keeps its last PR state, and its Review record page shows the error. When the forge limits the rate, fails or does not answer, Console stops the reads of that forge, and tries again 10 minutes later.

An Admin saves the tokens in **Settings** → **Agent sessions** → **PR states**. The page does not show a token again after the save. It shows the time of the last good read, and how many PRs have an error. No MCP tool saves or shows a token.

- **Bitbucket token**: a repository access token (or a workspace access token) with **Pull requests: Read**. Or, a person's Atlassian API token, with their email. Console uses Basic auth when the email is set, else Bearer auth. With no token, Console does not read the Bitbucket PRs.
- **GitHub token**: a token that can read the pull requests of the repositories. With no token, Console reads only the PRs of public repositories.

The instance must reach `api.bitbucket.org` and `api.github.com` on port 443.

#### After the last review

The **reviewed head** is the `head` of the review run with the latest `start`, of the runs in the newest Review record of the PR that have a `head`. The commits after the last review are the PR's commits after the reviewed head, in the order of the forge, oldest first. A PR shows one of these:

- **no new commits**: the reviews saw the PR's last commit.
- **N commits that no review saw**, each with its short hash, its time and its subject. The list of the Review records adds **· N after review** to the PR state.
- **the PR no longer has the reviewed head**: a rebase or a force-push after the review changed the PR's commits. Console then does not know which commits are new, and shows none.
- **not known: the Review record has no reviewed head**: a record from a CLI older than v0.27.2 has no `head`. Console does not read the commits of such a PR.

Console leaves out each commit with more than one parent: a merge of the target branch into the PR's branch. It also leaves out the PR's own merge commit, which Bitbucket gives with the PR's commits. Console does not use the dates of the commits: a commit has the date of the machine that made it, not the time of its push. So a commit that was made before the review and pushed after it has a date before the review. GitHub gives at most 250 commits of a PR, so for a PR with more, Console can show that the PR no longer has the reviewed head.

The read that first sees a PR merged or closed also reads its commits for the last time. When the read of the commits fails, the PR keeps the PR state of that read and its last commits after the review, and its Review record page shows the error. Console reads the PR again 10 minutes later.

## Build a spec end to end: autobuild-feature

`/solidtrace:autobuild-feature` builds the spec or the task of the conversation, the newest one that the person wrote, approved or asked for. `/solidtrace:autobuild-feature <task>` builds that task: a text, a design doc (a path) or tracker tickets. `/solidtrace:autobuild-feature use local pr` writes a local PR, as `open-pr local` does. It works on one feature branch from the current branch, with one worktree for each ticket, and pushes and merges nothing until the end. It needs pstack, which the setup script installs.

The lead agent writes no code and no tests: it decides, runs the checks and writes the PR. An Opus agent writes the acceptance criteria when the task has none, and the person approves them: this is the only question of the build, also in a factory Run. One Opus designer writes the design and the tickets. Then a fresh Opus agent writes the contract of each ticket: tests that fail now and pass when the ticket is done. A Sonnet subagent builds the ticket and must not change those tests. A script (`guard.sh`, which `step.sh` runs in each repository of the build) checks with Git only that no other commit changed, deleted or renamed a file of a contract commit, that no commit claims a contract that the lead did not accept, that no test is skipped, that only the ticket's files changed and that the tests pass. A second Sonnet subagent, which does not see the builder's report, runs the live check and reads the diff for code that only passes the tests. When the work of a Sonnet agent fails a check, a fresh Opus agent takes over. When the work of an Opus agent fails, the build stops and asks for a person. A Sonnet clean-up agent runs `deslop` and `no-comments` on each ticket, then `code-review` runs. The fixes of each review run the same way: a Sonnet agent writes a failing test for each bug, and another one fixes the findings. The live check runs twice for each ticket: once after the build, and once at the end, after the last fix. At the end, it runs `open-pr unattended`, which pushes the branch, opens the PR and asks nothing. It uses the current session and the `strong` sessions in the record, runs the full final review, checks the acceptance criteria also when they come from a design doc or the person's text, and keeps each `ask` finding open in the PR. The final reply is the final reply of `open-pr`, with the open `ask` findings under **Your decision**. The person reviews the PR, fixes what looks wrong or asks the agent to, and records the fixes with `update-pr`. The build keeps its files in `solidtrace-autobuild/<branch>/` in the repository's Git folder, with one line for each ticket: its model, its fails and its tokens. The skill also records the stages of the build, so that the Run page shows them: the Run stage (`solidtrace stage`) and the stage of each Build ticket (`solidtrace ticket`, which `step.sh`, the designer, the contract writers and the lead run). A record never stops the build. With no `solidtrace`, or an older one, `step.sh` prints one note line and the build goes on. After a compaction, the lead runs `solidtrace status` and continues from the stages that it prints.

`/solidtrace:autobuild-feature-beta` is the next version of `autobuild-feature`, for a trial, with the same arguments and the same steps. It is not for a one-line change. The lead does less by hand, and a factory Run does not wait for a person. An Opus agent writes the acceptance criteria when the task has none. On your computer, the person approves them: this is the only question of the build. In a factory Run, the build does not wait: it continues, and the PR lists each of these criteria under **Your decision**, as written by the agent and not approved. The argument `wait for approval` makes a Run ask and wait, and `unattended` makes a build on your computer continue. One Opus designer writes the design and the tickets. Then, for each ticket, a fresh Opus contract writer writes the contract first: tests that fail now and pass when the ticket is done. A Sonnet subagent builds the ticket and must not change those tests. The lead runs one script, `step.sh`, for each step of a ticket: it makes the worktree, checks that the new tests fail, runs the guard, keeps the ticket's stage, and moves the feature branch forward at the end. It refuses a step that is not legal, for example a clean-up after a guard that failed. Each agent gets its brief from the script too. The guard (`guard.sh`) checks with Git only that no other commit changed, deleted or renamed a file of a contract commit, that no commit claims a contract that the lead did not accept, that no test is skipped, that only the ticket's files changed and that the tests pass. A second Sonnet subagent, which does not see the builder's report, runs the live check and reads the diff for code that only passes the tests. Each agent whose work fails a check gets one retry with the output of the check. After a second fail, the work of a Sonnet agent goes to a fresh Opus agent, and a second fail of an Opus agent stops the build and asks for a person. A fault of the build's own setup, such as a service that was down, is not a fail: the lead repairs it and runs the check again, and stops when the same fault comes back. Before a Run stops so, `step.sh save` pushes the unfinished work and the files of the build to the branch `<feature branch>-unfinished` of each repository. `step.sh restore` brings them back in the next Execution, also in a new checkout, and `step.sh unsave` deletes the branch after the PR is open. A Sonnet clean-up agent runs `deslop` and `no-comments` on each ticket, then `code-review` runs. The fixes of each review run the same way: one Sonnet agent writes a failing test for each bug, and another one fixes the findings. The live check runs twice for each ticket: once after the build, and once at the end, after the last fix. `open-pr` then runs as in `autobuild-feature`. The build keeps its files in `solidtrace-autobuild/<branch>/` in the repository's Git folder. The skill also records the stages of the build, so that the Run page shows them: the Run stage (`solidtrace stage`) and the stage of each Build ticket (`solidtrace ticket`, which `step.sh` and the designer run). A record never stops the build. With no `solidtrace`, or an older one, `step.sh` prints one note line and the build goes on. After a compaction, the lead runs `step.sh status` and continues at the step that it gives.

## Prove a PR with screenshots and videos: Artifacts

`open-pr` and `update-pr` upload the screenshots, videos, HTML pages and Markdown text files that prove the PR, for example the screenshots and the videos of a verify-solidtrace run. The Files column of the Verification table in the PR body has one link for each file, as **Screenshot: <caption>**, **Video: <caption>**, **Page: <caption>** or **Text: <caption>**. A reviewer on GitHub or Bitbucket clicks the link and sees the file in Console after sign-in. The files are not public, and the forge token needs no write scope ([ADR 0025](adr/0025-evidence-files-are-kept-by-eventstore-and-shown-by-console.md)).

The agent decides which files are safe to upload, and uploads only the files that prove the PR. No person confirms each file, and SolidTrace does not redact an image. Each member of the Organization can see each Artifact. When an upload fails, the agent writes no link for that file, and its final reply gives the file and the error.

Upgrade EventStore and Console before the plugin. An older server answers the upload with 404, and the skills then write no links.

### Upload a file

```bash
solidtrace artifact add evidence/review-records-list.png --caption "The Review records list, newest PR first"
```

`solidtrace artifact add FILE... [--caption TEXT] [--session ID]` uploads each file as an Artifact of the Agent session, and prints one line for each file: the link, the type and the size, as `https://console.example.com/acme/artifacts/<id> image/png 84 KB`.

- **The Agent session** is `--session`, else `CLAUDE_CODE_SESSION_ID`, which Claude Code sets in its Bash tool. With neither, the command exits 1 before it uploads.
- **The caption** is at most 200 characters. It applies to each file of the call, so the skills upload each file in its own call.
- **The types** are PNG, JPEG, WebP and GIF images, MP4 and WebM videos, HTML pages and Markdown text files. EventStore finds the type from the bytes, not from the file name. A body that is valid UTF-8 with no NUL byte, and is no image or video, is an HTML page when it starts with `<!doctype html` or `<html` (in any case, after a BOM and whitespace), and else a Markdown file. EventStore refuses each other body, such as a PDF. It keeps an SVG file as Markdown text, and Console never serves it as SVG. A file is at most 32 MiB, an HTML page at most 8 MiB, and a Markdown file at most 1 MiB. An HTML page must hold all of its scripts, styles and pictures in its one file: it loads nothing from another host.
- **A file that fails** prints its error. The command continues with the next file, and exits 1 at the end.
- **Chapters**: EventStore reads the chapter markers of an MP4 video at upload, from the Nero `chpl` box that ffmpeg writes (`ffmpeg -i video.mp4 -i chapters.txt -map_metadata 1 -codec copy out.mp4`, with an FFMETADATA file). A chapter track without a `chpl` box gives no chapters.
- **The same file again** to the same Agent session gives the same link.
- **An older server** answers 404, and the command says `this SolidTrace server is too old for Artifacts: ask the operator to upgrade it`.

Outside a task Run, the command uploads as the signed-in person, with the `sessions:write` scope, to the Organization of the sign-in. Its Agent sessions must be on. The link names the Console URL instance setting, else EventStore's `CONSOLE_URL`. With neither, the CLI joins the path to the Console URL of its sign-in.

### Change or delete a file

```bash
solidtrace artifact update https://console.example.com/acme/artifacts/<id> report.md --caption "Flow report"
solidtrace artifact delete https://console.example.com/acme/artifacts/<id>
```

`solidtrace artifact update ID|LINK [FILE] [--caption TEXT]` replaces the file with FILE (of any type above), changes the caption (`--caption ""` removes it), or both. The id and the link stay the same, so a link in a PR body shows the new file. The upload time stays, and Artifact Retention still counts from it. A file that another Artifact of the same Agent session has is refused (409): use the link of that Artifact. A deleted Artifact cannot change (410). The command prints the line of `artifact add`.

`solidtrace artifact delete ID|LINK...` deletes each Artifact: EventStore deletes its bytes at once. A delete of a deleted Artifact changes nothing. It prints the link of each and `deleted`.

ID|LINK is the id or the link that `artifact add` prints. These people can change or delete an Artifact: the person who uploaded it, a token of the Run of its Agent session, and the Admins of its Organization. Each other member gets 403. A token of a Run changes only the Artifacts of the Agent sessions of its Run. An Artifact of another Organization is 404. Over MCP, `update_artifact` changes the caption, or replaces the file with the text of a Markdown file or an HTML page, and `delete_artifact` deletes it, by the same rule for the person of the token ([MCP tools](mcp.md#tools)).

### Artifacts from a task Run

In a task Run, `solidtrace artifact add`, `update` and `delete` need no sign-in, and they print the same lines. The agent, its subagents and Claude Code in the terminal of a take-over can use them.

- **The wrapper sends each call.** The CLI gives the call to the wrapper through the agent's socket (`SOLIDTRACE_AGENT_SOCKET`). The wrapper sends it to SolidTrace with the token of the Execution. The agent does not get that token. The wrapper relays only these three calls of the ingest API.
- **The uploader** of an Artifact from a Run is the **Admin who made the Dispatcher's token** ([Make the Dispatcher's token](factory.md#5-make-the-dispatchers-token-in-solidtrace)).
- **The mask.** In a text file, such as an HTML page or a Markdown file, and in the caption, the wrapper masks the Run secrets and the account token, the forge token and the MCP token of the Execution ([the mask](factory.md#mcp-servers-in-runs)). It does not change an image or a video, so a secret that a screenshot shows stays in it. The mask finds a value only as it is written. It does not find an escaped form, such as `&amp;` for `&` in an HTML page.
- **The limits** of a file are the same. The wrapper refuses more than 32 MiB. It sends at most two files at a time, and the next upload waits.
- **At the end.** When the machine is being taken back or the Execution ends, a running call stops. That call and each later one exit 1 with a message that ends in `the wrapper uploads no Artifact now`.
- **The link.** When SolidTrace has no Console URL (no instance setting and no `CONSOLE_URL`), the wrapper puts the SolidTrace URL of the Dispatcher's settings in front of the path. With an older Dispatcher, the command then prints only the path.
- **Older releases.** An agent VM image of an older release cannot send these calls, so they fail in its Runs. A CLI that is newer than the wrapper says `this factory is too old for Artifacts: ask its operator to bake the agent VM image of a newer release`. With an older Dispatcher, the upload works, and `solidtrace review final` prints no `link:` line.

A shell of a dev environment has no agent's socket. A second terminal that a person opens in a take-over also has none. The setup command and each `solidtrace check` have none either: the checks of the Factory file, and also a `solidtrace check COMMAND` of the agent. There, the commands use a sign-in, as on your computer.

### Open a file

The link opens `/<org>/artifacts/<id>` in Console. A person who is not signed in signs in, then comes back to the link. A person who is not a member of the Organization gets 404. The page shows:

- the image, the HTML page in a frame, or a video player with the speed buttons **0.25x**, **0.5x**, **1x** and **2x**. The browser keeps the last speed of the viewer. A video with chapters also shows a bar of its chapters under the player, and the list of chapters with the start time of each. A click on a chapter plays the video from its start, and the current chapter is marked;
- the caption, the uploader and the date;
- a link to the Agent session, and a link to its Review record when the session has one.

Console streams the bytes from EventStore with `Range`, so a video can seek. It sends the stored `Content-Type`, with `X-Content-Type-Options: nosniff`, `Content-Security-Policy: sandbox`, `Content-Disposition: inline` and `Cache-Control: private, max-age=0, must-revalidate` with an `ETag`, so a browser asks again each time and shows the new file after a change.

An HTML page runs its script in a locked frame on the Artifact's page and in the popup ([ADR 0028](adr/0028-html-artifacts-run-in-a-locked-frame-on-consoles-origin.md)). On the Artifact's page, the frame fills all of the space under a thin bar, and the page scrolls in it. The bar has the title and a **Details** button, which opens a side panel with the facts of the file. Console sends the page's bytes only to its frame (`Sec-Fetch-Dest: iframe`). A direct open of the file URL, `/<org>/artifacts/<id>/file`, goes to the Artifact's page. To the frame, Console sends, in place of `sandbox`, a CSP that runs the page in a sandbox with no origin, and that blocks each `fetch`, picture, style, font, socket and worker request to another host. Every Console page sends `Content-Security-Policy: frame-src 'self'`, so the page cannot navigate its frame to another host. Thus the page cannot read the person's Console session. It can still send data out: to another host by WebRTC, by a link that the person opens with a middle or Ctrl click, and on WebKit by `<link rel="preconnect">`; and to the members of the Meta Organization, by a navigation of its frame to a Console URL, which Console refuses but its request log records. Thus do not type a password in a page. ADR 0028 › Consequences lists these risks. Over plain HTTP, a browser does not send `Sec-Fetch-Dest`, so Console shows an HTML page only when you open Console with HTTPS (or on localhost). On a plain-HTTP page, Console shows a notice in place of the frame. After a click in the page, Esc and the arrow keys go to the page: close the popup with its close button or a click outside it.

**Kitchen** → **Artifacts** shows a block for each of the 20 Agent sessions with the newest uploads, the newest first: the title of the Agent session, the person or the Run, the repository, the link to its Review record, and its files in upload order. **Older sessions** opens the next 20. Each file shows a small image, or a video, page, text or deleted mark, and its caption. A Markdown file shows as Markdown, in a panel of at most 72 characters a line. The page of each Agent session lists the Artifacts of that Agent session, in upload order. The page of each Review record lists the Artifacts of the Agent sessions of all the rounds of its PR, in upload order. On each of these pages, a click opens a file in a popup: the image fits the window, a video has its speed control, an HTML page or the text of a Markdown file scrolls in its panel, and the popup shows the whole caption, "n of N", the previous and the next file (← and →, or the buttons in the centre) and **More info**, which opens the file's page. Esc closes it. A click with Ctrl, Cmd, Shift or the middle button opens the file's page.

Over MCP, `list_artifacts` lists the Artifacts by Agent session, as the Artifacts page does, and `get_artifact` reads one, with the text of a Markdown file or the HTML source of a page, in pages ([MCP tools](mcp.md#tools)).

### Prove a change of a session: prove-it

`/solidtrace:prove-it` proves the change of the current session, before a PR. The agent writes each behavior that the change adds or changes as a claim. It picks the verification skill of the session that fits the claims, the repository's own first (in SolidTrace, `verify-solidtrace`), else Claude Code's `run` skill, and runs it. It uploads the screenshots, the videos and the HTML pages of the run as Artifacts, with the same rules as `open-pr`. A file that shows a failure uploads too, with a caption that starts `Fails:`. The reply gives each claim with **Passes**, **Fails** or **Not proved**, the links of its files, and its text proof: the command and the lines of its output. Text gets no link, because the skill uploads only images, videos and HTML pages. The agent changes no code: the person decides each fix.

`/solidtrace:prove-it <words>` names what to prove, or the skill to use.

### Artifact Retention

An Admin sets **Artifact Retention (days)** on **Settings** → **Agent sessions**: how many whole days the Agent Project keeps each Artifact. The default is 90, from 1 to 3650. Each other member reads it there. Over MCP, `update_project` sets it as `artifact_retention_days` on the Agent Project. A change applies to the files that are already there.

Once a day, EventStore deletes each file that is older than Artifact Retention. The link then shows "This Artifact was deleted on <date> by Artifact Retention, <N> days after its upload." After a person deleted it, the link shows "This Artifact was deleted on <date> by <person>." Artifact Retention is separate from the Agent Project's Retention, which the Agent sessions and the Review records follow.

EventStore keeps the bytes in the bucket of `object_store`, under the `evidence/` prefix. Without a bucket, it keeps them in `artifact_path` on its data disk (`/storage/evidence/production` in `deploy/event_store.yml`). The prefix and the production folder keep their earlier names, so that no stored file moves.

## Send Claude Code's telemetry to SolidTrace

Claude Code can send OpenTelemetry events and metrics while it works. SolidTrace stores them as Logs of the Agent Project, next to the Agent sessions. The records arrive in real time, but they do not hold the transcript.

### What the records hold

- An event for each prompt, reply, API request, tool result and hook, with its counts and durations: for example the tokens, `duration_ms`, the tool name and if the tool call was a success.
- The metrics: the cost, the tokens, the sessions, the lines of code, the commits, the pull requests and the active time.
- The model and the effort of each API request.
- The cost (`cost_usd` on `claude_code.api_request`, and the `claude_code.cost.usage` metric) is Claude Code's estimate at list prices. It is not an invoice, the same as the cost on the Agent sessions page.
- The engineer's email address, the account id and the Claude Code session id, on each record.
- The repository: `vcs.repository.url.full`, `vcs.owner.name`, `vcs.repository.name` and `vcs.provider.name`.

The records do not hold the text of a prompt or a reply (Claude Code sends `<REDACTED>`), Bash commands or tool inputs. The settings do not set `OTEL_LOG_USER_PROMPTS` or `OTEL_LOG_TOOL_DETAILS`, because they send that text. Do not add them: Claude Code sends the records of each repository on the machine, also of the repositories that SolidTrace does not capture. Without `OTEL_LOG_TOOL_DETAILS`, Claude Code also hides the names of your own skills and subagents (as `custom_skill` and `custom`). To see which skills ran, read the Agent sessions.

### Turn it on

1. An Admin opens the Agent Project's page in **Projects** and clicks **Generate a key**. The Agent Project can have only one key. Each member of the Organization can read it.
2. Open **Settings → Agent sessions → Capture setup**, section **Send telemetry (optional)**. It gives the settings with your instance's Ingest URL and the key filled in.
3. Add the `env` block to `~/.claude/settings.json` on each machine:

   ```json
   {
     "env": {
       "CLAUDE_CODE_ENABLE_TELEMETRY": "1",
       "OTEL_LOGS_EXPORTER": "otlp",
       "OTEL_METRICS_EXPORTER": "otlp",
       "OTEL_EXPORTER_OTLP_PROTOCOL": "http/protobuf",
       "OTEL_EXPORTER_OTLP_ENDPOINT": "https://solidtrace.example.com:4443",
       "OTEL_EXPORTER_OTLP_HEADERS": "Authorization=Bearer <key>",
       "OTEL_METRICS_INCLUDE_REPOSITORY": "1"
     }
   }
   ```

   Or, if your team uses Claude Code's managed settings, use step 5's managed-settings block in place of the block of step 2. It has the plugin and the `env` block, so each machine gets both.
4. Start Claude Code again. Claude Code reads these variables only when it starts.

Claude Code ignores these variables in a repository's `.claude/settings.json`. Put them in the user settings or in the managed settings.

### Which records SolidTrace keeps

- Ingest keeps a record only when its `vcs.repository.url.full` matches a captured repository. It drops each other record when it arrives, and does not store it: the records of other repositories, and the records with no repository. Claude Code sends two events (`managed_settings_resolved` and the first `hook_execution_start`) before it reads the repository, so SolidTrace always drops them.
- When the captured repositories list is empty, Ingest drops every record.
- Claude Code reads only the `origin` remote, one time, in the folder where the session starts. So the records of a captured repository arrive only from a clone whose `origin` is that repository. SolidTrace drops all the records of a clone with no `origin`.
- A change to the captured repositories applies to the next request.
- Claude Code gets a success for a dropped record, so it shows no warning. The Overview shows the dropped records in **Received → Kept → Stored**, as a slice after Kept and as **Filtered out as not of a Captured repository** below it. Look there when no record arrives.
- The key works only on `/v1/logs` and `/v1/metrics` ([ADR 0023](adr/0023-the-agent-project-takes-one-key-for-opentelemetry-only.md)). It cannot send JSON Logs, a Sentry SDK's Events or Spans.

### Read the records

SolidTrace stores each record of the key in the file `otel`, and keeps a `file` that the sender sends as `original.file`. The Agent sessions and the Runs are in other files, so start each Query with `file == "otel"`.

Open **Logs** and choose the Agent Project. Each event is a Log with the event's name as its message, such as `claude_code.api_request`. Each metric data point is a Log with the metric's name as its message and its number in `metric.value` (see [Metrics](logs/opentelemetry.md#metrics)). Claude Code sends delta metrics, so `sum(metric.value)` adds them up correctly.

The estimated cost by model and effort:

```
where file == "otel" and message == "claude_code.cost.usage"
| summarize sum(metric.value) by model, effort
```

The tokens by kind (`input`, `output`, `cacheRead` and `cacheCreation`) and model:

```
where file == "otel" and message == "claude_code.token.usage"
| summarize sum(metric.value) by type, model
```

The estimated cost by engineer and day:

```
where file == "otel" and message == "claude_code.cost.usage"
| summarize sum(metric.value) by user.email, bin(time, 1d)
```

The estimated cost by repository:

```
where file == "otel" and message == "claude_code.cost.usage"
| summarize sum(metric.value) by vcs.repository.name
```

The tool calls, their failures and their time, by tool. On a tool result, Claude Code sends `success` and `duration_ms` as text, so the Query compares `success` with `"false"` and changes `duration_ms` to a number with `toint`:

```
where file == "otel" and message == "claude_code.tool_result"
| summarize calls = count(), failed = countif(success == "false"), p95_ms = percentile(toint(duration_ms), 95) by tool_name
| sort by calls desc
```

The API requests and their time, by model:

```
where file == "otel" and message == "claude_code.api_request"
| summarize count(), avg(duration_ms), percentile(duration_ms, 95) by model
```

An agent can run the same Queries over MCP, with `query_logs` on the Agent Project.

## Set a Project's Factory settings

A Project's page has a **Factory** section when an Instance admin set a Dispatcher URL for its Organization in Settings → Instance. It shows the Project's **Factory settings**, which the Dispatcher keeps: the repository (host/workspace/name, or a clone URL), the folder in the repository (empty is the root), the default base branch (empty is the repository's default branch), the **Agent task list**, and the **PR gate**. When the Agent task list is on, the agents of the Project's Runs are told to keep a list of their Agent tasks ([Tell the agents to keep the list](#tell-the-agents-to-keep-the-list)). It is off by default, and a change applies to the Runs that start after the save. The **PR gate** is `record` or `enforce` ([the PR gate](factory.md#the-pr-gate)). `record` is the default, and the mode at the time of each `pr` call applies. The section shows it after the first save of the settings, with a Dispatcher of this release or later. Each member reads the settings; only an Admin of the Organization saves them. A save keeps the forge connection that `solidtrace projects set` gave, and `solidtrace projects set` keeps the Agent task list and the mode of the PR gate, unless you give `--pr-gate`. Over MCP, an Admin sets the mode with `update_project` (`pr_gate`) and each member reads it with `get_project_setup`. No MCP tool reads or sets the other Factory settings, so no MCP tool sets the Agent task list. Console reads and saves them at the Dispatcher as you, with a factory token that lasts 5 minutes.

The section also shows the Project's tracker routes and schedules:

- **Tracker routes:** each member sees them. An Admin adds a route (a tracker connection and a match value; an empty value is the connection's default) and removes one. The Project needs Factory settings first. When the Dispatcher refuses a route, for example because another Project has the same pair, the section shows the Dispatcher's error.
- **Schedules:** each schedule with its cron expression and time zone, its next time (in the schedule's time zone), and its last Run with a link to the Run's page. Each member can **Pause** a schedule, which stops its next fire at once, and **Continue** a paused schedule. The section has no form to make a schedule: use `solidtrace schedules create`.

When the Dispatcher does not answer, or SolidTrace no longer accepts the Dispatcher's own token (for example, the Admin who made it left the Organization), the section shows that error. **Open this Project's Runs** opens the Runs page with the Project filter set.

## Start Runs from tracker tickets

A ticket of a tracker connection (Notion, Linear) that a person sets to the ready status starts a Run. The Run's prompt is the ticket's title and body, its page links to the ticket, and its actor is the tracker user who set the status.

- **The tracker settings** of a connection: the ready status (default `Ready for agent`), the routing field (the kind's default, such as the Notion select property `Project`), and the three statuses of the write-back: `working_status` (default `Agent working`), `review_status` (default `In review`) and `waiting_status` (default `Waiting on you`). An Admin saves them with `PUT /api/v1/connections/NAME/tracker` and `{"ready_status": "...", "routing_field": "...", "working_status": "...", "review_status": "...", "waiting_status": "..."}`; an empty value is the default. A save is refused (400) when a write-back status is the same as the ready status. `GET /api/v1/connections` shows them.
- **The write-back:** the Dispatcher tells the ticket what its Run does. When the first Execution starts, it sets the working status and posts a comment with the link to the Run. When the PR opens, it sets the review status; when that Execution ends, it posts one comment with the link to the PR, the link to the Run, the summary and the pass/fail list of the checks (`no artifacts` when no check passed). When the Run needs a person, fails, or is done with no PR, it sets the waiting status and posts a comment with the question, the reason or the summary. A stop changes no status, and there are no progress comments. A tracker that does not answer does not stop the Run: the Dispatcher keeps each step and sends it again, in order, for up to 24 hours. At the first failure of a step, and when it gives up a step, it writes a warning Log.
- **Routes** are part of a Project's Factory settings: each is a tracker connection and a match value. A ticket goes to the Project whose route has the value of the ticket's routing field. The route with an empty match value is the connection's default: it takes each ticket that no other route matches. Two Projects cannot have the same pair: the save answers 409 and names the Project that has it. An Admin saves them in `routes` of `PUT /api/v1/projects/SLUG/settings`; a save with no `routes` keeps them. Each member reads them.
- **No route:** a ready ticket that no route matches starts no Run. It gets one comment that names the routing field and the values that the routes match, and the Dispatcher writes a warning Log. A new edit of the ticket gets the comment and the warning again; the same edit gets none.
- A ready ticket starts at most one Run for each edit, and no Run while it has an Active Run.

### Continue a Run from its ticket

A comment on a Run's ticket that starts with the trigger word, `/agent` (for example `/agent Use the second fix`), is a message to the ticket's newest Run, as `solidtrace message` is. It is not a mention: the word is the first word of the comment. A Run that waits on a person, is done, failed or stopped continues in a new Execution with the comment; a queued Run keeps it for its next Execution; a running Run gets it at once. A Closed Run does not continue: when the ticket's newest Run is Closed, the comment goes to no Run, and an older Run of the ticket does not continue. The Run's events show the comment's text and its author's tracker name.

- **Who can steer:** a member of the tracker's team, and a guest whom the team invited. Never the connection's own identity (the Notion integration or the Linear app), another bot or integration, a Linear external user (such as a customer from a support tool), or anyone on a Notion page that is published to the web. The Dispatcher writes such a comment in its own log and does nothing.
- **Notion** gives the type of a comment's author only to an integration with the capability "Read user information without email addresses". With none, no comment can steer a Run, and the Dispatcher's log says why.
- Each comment goes to the Run one time, and again when its author edits it. A comment from before the Run (before its first minute) is not for it.
- Linear's **Comment** webhook and Notion's comment events make the Dispatcher read the ticket's comments at once. The poll of a Notion connection with no webhook (every 30 seconds) reads the comments of each ticket whose Run is an Active Run. At most every 5 minutes, the backstop or the poll also reads the comments of each ticket whose Run is done, failed or stopped, so a comment on such a ticket with no webhook can take up to 5 minutes.
- On Notion, write the `/agent` comment as a comment on the page (the comments at the top of the page). The Dispatcher reads only the page's own comments: an inline comment on a block of the page does nothing.
- The operator changes the trigger word with `DISPATCHER_TRIGGER_WORD` (one word with no spaces).

### Connect Linear

A Linear connection is an install of a Linear OAuth app with `actor=app`, so the factory's status changes and comments show as the app, not as the Admin who installed it.

1. In Linear's settings, make an OAuth app. Add the callback URL `http://localhost:47615/callback` (or another port that you give with `--port`). Turn on its webhook with the **Issue** and **Comment** events; you paste its URL in step 3.
2. On a machine with a browser, as an Admin: `solidtrace connections add linear NAME --client-id ID --team KEY < client-secret-file`. `KEY` is the key of the connection's Linear team, such as `ENG`; you can leave out `--team` when the app can read only one team. The CLI opens Linear's approval page. After you approve, it gives the code to the Dispatcher, which gets the tokens from Linear and keeps them encrypted. The tokens never come to your machine. The access token lasts 24 hours; the Dispatcher refreshes it with the rotating refresh token, which lasts 30 days. Run the command again to install the app again, for example when the Dispatcher's log says that Linear refused the refresh token.
3. The command prints the connection's webhook URL. Paste it into the app's webhook, then give the app's signing secret: `solidtrace connections webhook-secret NAME < secret-file`.

- **One team:** a Linear connection is of one team. A ticket of another team starts no Run and gets no comment, though the app can read it. To connect another team, add another connection.
- **The routing field** of a Linear connection is a label group, by default `Project`. A ticket's routing value is the name of its label in that group, such as the label `Admin app` in the group `Project`.
- **Webhooks:** the Dispatcher checks `Linear-Signature` and refuses (401) a webhook whose `webhookTimestamp` is more than 60 seconds from its clock. It dedupes on `Linear-Delivery`. The backstop reads the ready tickets every 5 minutes.
- **Requests:** all the Runs of an install share the app's 5,000 requests an hour. A backstop reads at most 500 ready tickets.
- The operator can set `DISPATCHER_LINEAR_API_URL` (the base of Linear's API and token endpoint) for a test; the default is `https://api.linear.app`.

### Connect a Notion database

Each page of one Notion database is a ticket. Its title and its content (text blocks, also in columns, synced blocks and tables, at most 64 KiB) are the prompt. The Dispatcher reads the content when it starts the Run. When it cannot read all of the content, such as a block type that it does not know, the prompt ends with a note that the page has more content. Its status is the database's property of the type Status (the one named `Status` when there are several), and its routing field is a select property.

1. In Notion, make an internal integration with the capabilities "Read content", "Update content", "Read comments" and "Insert comments". Also give it "Read user information without email addresses": with it, a Run shows the name of the Notion user who set the status, and a `/agent` comment can continue a Run (see "Continue a Run from its ticket"). With none, a Run shows the user's Notion id, and no comment continues a Run. After an Admin adds the capability, it applies in at most 10 minutes. Share the database with the integration (the database's `...` menu → Connections).
2. Save the integration's token: `solidtrace connections set NAME --kind notion < token-file`. The Dispatcher keeps it encrypted.
3. Give the database: `PUT /api/v1/connections/NAME/tracker` with `{"database": "...", "ready_status": "...", "routing_field": "..."}`. The database is its id or the link to it. Each save gives all three values (an empty status or field is the default).

The Dispatcher reads the database every 30 seconds while the connection has no verified webhook, so a Notion connection works with no public webhook route. After the first verified webhook, it reads it every 5 minutes, and each webhook makes it read the page at once.

To add Notion's webhooks:

1. In the integration's Webhooks tab, make a subscription with the connection's webhook URL (`solidtrace connections list`), for the page and comment events.
2. Notion sends a verification token to the URL. The Dispatcher writes it in its own log (not in a SolidTrace Log), with the command to save it. Paste it into Notion to verify the subscription.
3. Save the same token as the webhook secret: `solidtrace connections webhook-secret NAME < token-file`. Notion signs each event with it (`X-Notion-Signature`).

Notion's `last_edited_time` has whole minutes. So a page that comes back to the same status and the same routing value in the same minute is the same edit, and starts no second Run.

## Connect a connection's webhooks

A tracker or a forge tells the Dispatcher of a change with a webhook. The Dispatcher has two listeners: the private listener serves the API, and the webhook listener serves only `POST /webhooks/<kind>/<connection id>`. Each other path and method gets 404. Caddy on the server VM sends only `/webhooks/*` from a public name to the webhook listener (`factory/reference/caddy/Caddyfile`). The operator sets the listener's address in `DISPATCHER_WEBHOOK_LISTEN` and the public name in `DISPATCHER_WEBHOOK_URL`.

1. `solidtrace connections list` shows the webhook URL of each connection whose kind sends webhooks. Paste it into the connection's service.
2. Give the secret that signs the webhooks: `solidtrace connections webhook-secret NAME < secret-file` (an Admin only). The Dispatcher keeps it encrypted, and no answer gives it.

A webhook is only a hint. The Dispatcher checks its HMAC-SHA256 signature on the raw body before it reads the body, and answers 401 when it is not valid. It refuses a body over 1 MiB (413) and more than 120 webhooks a minute from one connection (429). A delivery id that it got in the last 7 days does nothing. A valid webhook gets 200 at once, and the Dispatcher then reads the change from the service's API. It also reads each connection when it starts, and again at each backstop interval (5 minutes for most kinds), so a change is found also when no webhook comes.

`solidtrace connections list` shows the time of each connection's last webhook. When a backstop finds a change that no webhook announced since the previous backstop, the Dispatcher writes a warning Log with the Organization, the connection and the time of the last webhook, so that a Monitor can find a connection whose webhooks stopped. A connection with no webhook secret gets no webhooks, so its backstop does not warn.

### Bitbucket's webhook: the PR outcome

A Bitbucket connection's webhook gives the outcome of a Run's PR at once. Without it, the Dispatcher checks the PRs of the Runs that are not closed every 5 minutes, and that check stays as the backstop.

1. In each repository that a Project names, open **Repository settings → Webhooks → Add webhook**. Paste the Bitbucket connection's webhook URL (`solidtrace connections list`), and set a secret.
2. Select the **Pull request: Merged**, **Pull request: Declined** and **Pull request: Comment created** triggers.
3. Save the same secret: `solidtrace connections webhook-secret NAME < secret-file`.

The Dispatcher checks `X-Hub-Signature` (`sha256=<hex>` of the raw body) and dedupes on `X-Request-UUID`. Bitbucket's webhooks carry no time, so the signature is the only check. `pullrequest:fulfilled` and `pullrequest:rejected` make the Dispatcher read the PR's state from Bitbucket: a merged PR gives the PR outcome merged, a declined PR gives declined, and the Run closes (a Run with an Execution queued or live closes when its Execution ends). `pullrequest:comment_created` continues the Run (see below). Each other event, such as a push to a Run's work-in-progress ref, gets 200 and does nothing.

### Continue a Run with a comment on its PR

A comment on a Run's PR that starts with the trigger word (`/agent`; the operator changes it with `DISPATCHER_TRIGGER_WORD`) is a message to the Run, as `solidtrace message` is. Write your line comments first, then one general comment, such as `/agent address the review`: the agent gets all of them at once.

- The Dispatcher reads the PR's comments from Bitbucket with the Run's connection. The message has the trigger comment first, then each other comment that is not resolved, with its author, file, line and thread. A comment goes to the Run one time; after an edit, the next trigger comment gives it again.
- Each person who can comment on the PR of a private repository can continue the Run, also a reviewer who is not a SolidTrace member. The message's event has the Bitbucket account id and name (`actor.kind` `forge`).
- These comments do nothing: a comment on a public repository (when a trigger comment comes while the repository is public, as its webhook says or as Bitbucket says at the step, each comment on the PR at that time never goes to the Run, also after the repository becomes private again), a comment by a bot, an app or an access token, the factory's own answer on the PR of a Closed Run (see below), and a resolved or deleted comment. The comments of such accounts are not in the message.
- On a Closed Run, the Dispatcher answers the trigger comment one time: the Run is closed, and a new Run continues the work. A PR gets at most one such answer in a day.
- With no webhook, a comment does nothing: write a new trigger comment when the webhook works again.
- When the Dispatcher cannot read the PR's comments (for example, Bitbucket is down) or cannot post the answer of a Closed Run, it tries again at each PR check (every 5 minutes). After 4 failed tries it stops and writes a warning Log that names the repository and the PR: write a new trigger comment when the cause is fixed. A restart of the Dispatcher forgets these tries.

## Start Runs on a schedule

A **Schedule** starts a Run of a Project at each fire time of a five-field cron expression (minute, hour, day of the month, month, day of the week) in an IANA time zone (UTC if you give none). Each member of the Organization makes and changes schedules with the CLI:

```sh
solidtrace schedules create checkout --name "Update dependencies" --cron "0 9 * * 1" \
  --time-zone Europe/Berlin "Update the dependencies and run the tests"
solidtrace schedules list [--project checkout]
solidtrace schedules update ID --cron "0 7 * * 1"
solidtrace schedules pause ID      # stops the next fire at once
solidtrace schedules continue ID   # starts the fire times again, from now
solidtrace schedules delete ID
```

- The Project needs Factory settings. A Run starts from the schedule's base branch (`--base-branch`), else the Project's default base branch.
- The shortest interval between two fire times is 1 hour. The operator changes it with `DISPATCHER_SCHEDULE_MIN_INTERVAL` (a duration, such as `30m`).
- A fire time while the schedule's last Run is active starts no Run; the Dispatcher writes the warning Log "skipped: last Run is active".
- A fire time that the Dispatcher missed while it was down starts one Run when the Dispatcher starts, if it is less than 24 hours old. Older fire times start no Run.
- The Run's starter is the schedule, with the member who made it. Each change to a schedule is a Log of the Dispatcher (`event.kind` `schedule_created`, `schedule_updated`, `schedule_paused`, `schedule_continued` or `schedule_deleted`) with the person who made it.

## Start Runs from any tool: the generic webhook

A **Webhook sender** is a tool that starts Runs with signed requests, such as a CI job or a script. An Admin makes one with `solidtrace senders create NAME [--project PROJECT]...`. The command prints the sender's id, its webhook URL (`/webhooks/generic/<sender id>` under `DISPATCHER_WEBHOOK_URL`; the private listener serves the same path) and its secret. The Dispatcher shows the secret this one time only, and keeps it encrypted. With `--project`, the sender can start Runs only in those Projects; with none, in each Project of the Organization. A sender belongs to the Organization of the Admin who made it. `solidtrace senders list` shows each sender, with no secret, and the time of its last delivery. `solidtrace senders delete SENDER_ID` (an Admin only) deletes one; its webhook URL then gets 404, and its Runs stay.

A delivery is `POST` to the webhook URL, with a JSON body and three headers:

- `SolidTrace-Timestamp`: the Unix time in seconds. A timestamp more than 5 minutes from the Dispatcher's clock gets 401.
- `SolidTrace-Delivery`: a delivery id. A delivery id that the sender sent in the last 7 days gives the first delivery's Run and starts no Run.
- `SolidTrace-Signature`: `sha256=` and the hex HMAC-SHA256, with the secret, of the timestamp, a `.` and the raw body. With no valid signature, the delivery gets 401.

The body has `project` (necessary: the Project's slug), `prompt` (necessary, at most 64 KiB), and optional `branch` (the base branch; with none, the Project's default base branch), `title`, `link` (an `http` or `https` URL that the Run shows), `dedupe_key` and `attributes` (at most 20 strings, which the Run keeps). For example:

```sh
body='{"project":"shop","prompt":"Find why the cart test fails","dedupe_key":"ci-1234"}'
ts=$(date +%s)
sig=$(printf '%s.%s' "$ts" "$body" | openssl dgst -sha256 -hmac "$SECRET" | sed 's/^.* //')
curl -X POST "$WEBHOOK_URL" -H "SolidTrace-Timestamp: $ts" -H "SolidTrace-Delivery: ci-1234-1" \
  -H "SolidTrace-Signature: sha256=$sig" -H 'Content-Type: application/json' -d "$body"
```

The delivery is the truth: the Dispatcher starts the Run at once, with the sender as its starter. The answers:

- 202 with `run_id`, the Run's Console link in `url`, and `started` (false when the delivery gave an earlier Run).
- 400 for a body that is not valid, or for an attribute whose name starts with `solidtrace.` from a sender that is not a Factory Integration's (below); 403 for a Project that is not in the sender's list; 422 for a Project that SolidTrace does not have in the sender's Organization, or a Project with no Factory settings. A 422 also writes a warning Log that names the Project.
- 429 with `Retry-After` when the sender started 10 Runs in the last minute, or has 5 Runs with an Execution queued or live. The operator changes these limits with `DISPATCHER_SENDER_STARTS_PER_MINUTE` and `DISPATCHER_SENDER_ACTIVE_RUNS`.

While an Active Run of the sender has the same `dedupe_key`, a delivery gives that Run and starts none. The Dispatcher also takes a delivery with the same signature as an earlier one as a repeat, because the delivery id is not signed: two deliveries with the same body in the same second give one Run. A refused delivery is not kept, so the sender can send it again.

## Start Runs from Issues and Monitors: the Factory Integration

The **Factory** Integration provider starts a Run for an Issue or a Monitor of SolidTrace. It shows under Settings → Integrations only when an Instance admin set a Dispatcher URL for the Organization on Settings → Instance. Only an Admin of the Organization adds, changes or deletes a Factory Integration.

- It has no URL field. When an Admin adds it, Console makes a Webhook sender at the Dispatcher as that Admin, with the Integration's name, and keeps the sender's secret encrypted. The sender has no list of Projects, so it starts Runs in each Project of the Organization, and in no other Organization. A Factory Integration has no list of Projects either: the Integration's rules, and the Monitors that name the Integration, decide what starts Runs.
- Console sends each delivery to `/webhooks/generic/<sender id>` under the Organization's Dispatcher URL. Where Console's server has no private path to the Dispatcher, an Instance admin sets the Organization's Dispatcher public webhook URL (the Dispatcher's `DISPATCHER_WEBHOOK_URL`) on Settings → Instance; then Console sends under that URL.
- Each Issue of a Notification is one delivery, with `dedupe_key` `solid-trace-issue-<Issue id>`. Each change of a Monitor's group is one delivery, with `dedupe_key` `solid-trace-monitor-<Monitor id>-<group>`, or `solid-trace-monitor-<Monitor id>` for a Monitor with no group. So one Issue or one group has at most one Active Run. A Monitor's resolve starts no Run. The delivery id is the Notification's id, so a retry gives the Run that an earlier attempt started.
- The body's `project` is the Project of the Issue or the Monitor. The prompt describes the Issue or the Monitor, `link` opens the Issue page or the Logs explorer, and `attributes` has `solidtrace.notification` (the notification kind) and `solidtrace.issue_number`, or `solidtrace.monitor_id` and `solidtrace.monitor_group`.
- A 429, another error status, or a Dispatcher that does not answer, is a failed delivery: Console tries it again as for Slack. Console does not try again a 4xx other than 429, such as the 422 for a Project with no Factory settings. The Integration's page shows its last failed delivery, with the reason.
- When an Admin deletes the Integration, Console deletes its sender at the Dispatcher. When the Dispatcher does not answer, Console still deletes the Integration, and shows a warning with the sender's id: the sender stays in `solidtrace senders list`, and an Admin deletes it with `solidtrace senders delete SENDER_ID`.

### What an Issue or a Monitor Run does

A delivery from a Factory Integration's sender with `solidtrace.notification`, and `solidtrace.issue_number` or `solidtrace.monitor_id`, starts an Issue Run or a Monitor Run. Console makes that sender as the Factory Integration's (`"factory": true` in the Admin's call to make it). The Dispatcher refuses each attribute whose name starts with `solidtrace.` from any other sender, so another sender cannot get an MCP token or comment on an Issue.

- **The standing task:** the Dispatcher puts it before the prompt in the Run's first message: find the cause and report it; open a PR only when a check proves the fix (a test that fails before the fix and passes after it). The agent reports the cause with `solidtrace report --outcome done --summary TEXT --cause-report TEXT`. Only a done report of an Issue or a Monitor Run can have a cause report; the Dispatcher refuses it on another Run. `artifacts/report.md` has the cause report too.
- **The MCP token:** for each Execution, the Dispatcher makes a child token with `mcp:read` for the Run's Project only, with the Execution's expiry (its total limit plus 1 hour). It never reads the Agent Project or another Project. The wrapper writes it to a file in the Execution's secrets directory, outside the checkout, which the run user reads and cannot change. `SOLIDTRACE_MCP_TOKEN_FILE` names the file and `SOLIDTRACE_MCP_URL` the MCP server. The harness gets the MCP server `solidtrace` (`--mcp-config`), which reads the token from the file. The Dispatcher revokes the token at the end of the Execution. When SolidTrace refuses the token, the Run fails with the reason.
- **The flags:** a done Run with a cause report and no PR shows **Cause report**, and not **no artifacts** or **No PR**. A Run with a PR keeps the usual flags: a PR with no check that passed shows **no artifacts**.
- **The comments on the Issue:** the Dispatcher posts the cause report of a done Issue Run with no PR as a comment on the Issue, with the summary and the Run's link. When an Issue Run opens a PR, it posts one comment with the PR's link, the Run's link, the summary, the pass/fail list of the checks (`no artifacts` when no check passed) and the cause report. Console shows each comment with **Factory** and the Run's link as its author. A Monitor has no comments: a Monitor Run's cause report is on the Run's page only. A comment has at most 65,536 characters, as Console takes. When the summary and the cause report make it longer, the Dispatcher cuts the end of the summary first, then the end of the cause report, and the comment ends with a line that gives the Run's page, which has the full text. The comment names the Project by its slug at the time of the comment, so a renamed Project still gets it. The Dispatcher sends a comment again while SolidTrace does not answer, for up to 24 hours; it gives up a comment on an Issue or a Project that SolidTrace does not have, with a warning Log.

## When an account reaches its usage limit

Each Execution gets one subscription account of the pool: the free account with the fewest live Executions. When the agent's result reports the usage limit, the Execution ends with the reason `usage limit`, and the account is not free until its reset time (the time that Claude Code gives; one hour when it gives none, and at most seven days). `dispatcher accounts list` shows that time.

- **Another account is free:** the Run is queued on it at once, and a new Execution continues the Agent session with `--resume`. The Run's events show `account_switched` with the old and the new account, by the Dispatcher.
- **No account is free:** the Run waits on an account limit. Its reason names the account and the reset time. It continues in a new Execution when an account is free again. A message waits on the Run, and the agent gets it when the Run continues. Stop works on a Run that waits.
- **A report before the limit** sets the outcome: for example, a Run that reported done is done.
- **Switch by hand:** `solidtrace switch-account RUN_ID` moves a Run that waits on an account limit to another free account. With no other account free, it is refused with the first reset time.
- **The fallback of cluster check 5:** with `DISPATCHER_AT_ACCOUNT_LIMIT=wait` (the default is `switch`), a Run stays on its account: at the usage limit it waits for that account's reset time, also when another account is free, and later Executions of the Run use the same account. A person can still switch its account, also when the Run is queued and waits for its account. When the operator removes the account from the pool, the Run continues on a free account.

## The system prompt and the first message of a Run

The wrapper adds the factory's commands to the system prompt of each harness (`claude --append-system-prompt`). It does this for each Run, headless and in a terminal, and also on a resume. The commands are:

- `solidtrace check`: the checks of the factory file, or `solidtrace check COMMAND`.
- `solidtrace pr --title TEXT --description TEXT`: push the Run's branch and open its PR.
- `solidtrace report --outcome done|needs-a-person|failed --summary TEXT`.

The agent has three more commands, for a Run of `autobuild-feature` or `autobuild-feature-beta`. The system prompt does not list them: the skill tells the agent to use them. Each one sends its call through the wrapper's socket to the Dispatcher. The Dispatcher records the Run stage and the stage of each Build ticket. None of them stops a Run. A command that cannot record prints one note line and exits 0. This happens when:

- the command is not in a Run,
- the wrapper or the Dispatcher is older and does not know the call, or
- the call fails.

Wrong arguments exit 2.

- `solidtrace stage STAGE`: record the Run stage (`criteria`, `design` or `build`).
- `solidtrace ticket ID EVENT [--title TEXT] [--contract SHA]... [--test COMMAND]...`: record that a step of the Build ticket ID ended. The Dispatcher moves the ticket, or keeps the call as a "not applied" row with its reason, and the command prints which.
- `solidtrace status`: print the Run stage and each Build ticket with its stage.

`solidtrace artifact add`, `update` and `delete` also go through the wrapper's socket, and the wrapper sends them to SolidTrace ([Artifacts from a task Run](#artifacts-from-a-task-run)). The system prompt does not list them: the `open-pr` skill tells the agent to use `add` and `update`.

The wrapper stamps each `solidtrace check` with two values. One is the head commit of the work tree when the check starts. The other is a flag that tells if the tree was clean. The wrapper sends the check, with no output, to the Dispatcher before it answers the agent. At `solidtrace pr`, the wrapper adds the commit that it pushed.

When the Project's **Agent task list** is on, the instruction to keep the [Agent tasks](#tell-the-agents-to-keep-the-list) comes after the commands. Claude Code keeps the system prompt of the first request of the conversation. A resume uses it again until a compaction.

The first message is the Run's prompt as it is. So a slash command at the start of the prompt runs as when a person types it, for example `/solidtrace:autobuild-feature <spec>`. This is also true for a skill that only a person can start. An Issue or a Monitor Run gets its standing task before the prompt. After a lost machine or a take-over, the factory's note comes after the prompt. A wrapper from before v0.33.0 put the commands, then "The task:", at the start of the first message. The title of such an Agent session still shows only the task.

The skills of the solidtrace plugin find pstack with `solidtrace-pstack`, in the plugin's `bin/` folder. A Run loads its plugins with `--plugin-dir`, and Claude Code does not copy them to its plugin cache. So the wrapper gives the agent the `--plugin-dir` folders in `SOLIDTRACE_PLUGIN_DIRS`, separated by `:`. `solidtrace-pstack` reads that list first. Then it reads the newest pstack in `${CLAUDE_CONFIG_DIR:-$HOME/.claude}/plugins/cache`.

The model and the effort of the agent are the choice that the person gave when they started the Run (`solidtrace start --model` and `--effort`). For each one that the Run has no choice, they are the `model` and `effort` of the [factory file](factory.md#the-model-and-the-effort-of-runs). With none, the agent uses the `model` and `effortLevel` of the repository's `.claude/settings.json`, else the default of the Claude account. The `harness_loaded` run event of each headless Execution shows what Claude Code loaded:

- the model,
- the effort that the wrapper gave,
- each plugin with its version,
- the names of the skills and the agents.

The Run page shows it, and `get_run` gives it in the event's details.

### The PR gate

`solidtrace pr --record DIR` takes the folder of `solidtrace review record start`. The CLI reads `record.json` there, and sends only what the PR gate needs:

- the `head` of the record,
- the number of its review runs that were not skipped, and
- the id and title of each undecided finding. A finding is undecided when its outcome is `open` and its last decision is not `ask`. A title goes as one line. A title of more than 200 characters is cut there, with an ellipsis.

When the CLI cannot read `record.json`, it gives a warning and makes the call without these facts. A `pr` call with no `--record` sends none.

At each `pr` call with a pushed commit, and at each call that it refuses, the Dispatcher records a row of the PR gate: what is missing before a PR. The row lists each missing item, with a text and a repair:

| Item | The row lists it when |
| --- | --- |
| `no_head` | The call has no head commit. Only a refused call writes such a row, and it does not list `record_commit` or `no_check`. |
| `no_record` | No Review record came with the call. The row then does not list `no_review`, `record_commit` or `undecided`. |
| `no_review` | The record has no review run that was not skipped. |
| `record_commit` | The `head` of the record is not the pushed commit, or the record has no `head`. |
| `undecided` | A finding is undecided. The text has the id and title of each, for at most 100 findings. |
| `no_check` | No clean check passed at the pushed commit. |
| `open_tickets` | A Build ticket is not done or dropped. A Run with no Build tickets passes. |

A row from before the Dispatcher kept the facts of the record lists only `no_check` and `open_tickets`.

The Project's [mode of the PR gate](factory.md#the-pr-gate) at the time of the call says what a missing item does:

- **`record`**, the default: the PR opens or changes, also when items are missing, and also when the Dispatcher cannot write the row.
- **`enforce`**, for a Run with no PR: the Dispatcher opens no PR. It answers with the status 422, and one line for each missing item with its name, its text and its repair. The pushed branch stays. After the repairs, the same `pr` call opens the PR. When the Dispatcher cannot read the facts, it also opens no PR, answers with the status 503 and says why.
- **`enforce`**, for a Run that has a PR: the call is never refused.

The Run stage moves to `pr` only when the Run has a PR: after the PR opens, or at a later `pr` call. A refused call, and an error of the forge when it opens the PR, do not move it.

When the Dispatcher answers a call with a 400, the wrapper sends it again without the facts of the record, then also without the commit. An older Dispatcher thus still opens the PR. A refusal of the gate has another status, so the wrapper sends it one time, and the agent gets its text. An older agent VM image drops the facts of the record, so the row lists `no_record`, and an image that is older still sends no commit: with `enforce`, such a call is refused. Bake the image again.

## When a Run's agent stops

The wrapper's Stop hook checks each stop of a headless Run's agent:

- **No report:** the hook refuses the stop two times and tells the agent to report. After that, a stop with no report fails the Run with the reason "no report".
- **Background tasks run:** the hook refuses one stop in each turn. The agent then waits for the tasks, or stops them. The end of the Execution kills the tasks that still run.
- **A message after a report:** the hook refuses one stop for each new message, and tells the agent to act on it and report again.
- **Subagents run in the background, and the agent owes a report:** the stop is a wait. The agent owes a report when it has not reported, or when a message came after its last report. The hook allows the stop, and it is not a refusal. This applies while the agent's subagents run. When a subagent ends, Claude Code starts a turn with its result, and the Execution continues. When the subagents have all ended and no turn starts in 10 seconds, the Execution ends: with no report, the Run fails with the reason "no report"; after a report, the last report counts. The Execution's time limits apply also while the agent waits.
- **A `done` report while a Build ticket is not done or dropped:** the hook refuses one stop for each report, and names at most 3 of these tickets with their stages. The agent then finishes each ticket and reports again, or drops a ticket that is not needed (`solidtrace ticket ID drop`). A report of `needs-a-person` or `failed` is not refused. When the hook cannot read the tickets in 5 seconds, it allows the stop.
- **A command that a subagent started** can run after the subagent ends, such as a dev server. It is a background task, as a command that the agent starts is: the hook refuses one stop for it, and the Run does not wait for it.

## What the wrapper records of a Run's subagents

Beside its Stop hook, the wrapper adds hooks that record each subagent that the agent of a headless Run starts. The Dispatcher keeps one row for each subagent, with:

- the Execution,
- the description and the agent type,
- the model: the one that ran, else the one that the agent asked for,
- the start and the end, and
- the Build ticket and the role. They come from a description that starts with `<ticket> <role>: `, such as `T2 verifier: check the cart`. The ticket is a Build ticket of the Run, or `branch`. A subagent with another description has no ticket.

The prompt and the answer of a subagent do not go to the Dispatcher through these hooks.

- A resumed subagent works again, in the same row.
- A subagent that still works when the Execution ends gets the end of the Execution as its end.
- A foreground subagent sends no event with its two ids until it ends. Until then, the Dispatcher keeps two records of it: one from the spawn and one from the start. The read of the Run and the lists show the two as one row, with the description and the ticket of the spawn. This stays true after the end of the Execution and after a call that fails. A record of a spawn that ended does not pair with a record of a start that is later than that end. The Dispatcher pairs the two records of one Execution by their order and their agent type. Thus, when such subagents of one type work at the same time, a row can show the end or the model of a different one.
- A foreground subagent that never sent its two ids, and that a subsequent Execution resumes, shows as a second row with no description and no ticket.
- A text is cut to its first line, and to at most 200 characters.
- A Run keeps at most 1,000 rows. The oldest rows of subagents that do not work go first.

The record stops no spawn and no Run. A hook writes nothing that the agent reads, exits 0 and ends in less than 5 seconds. The wrapper takes the event at once, and sends it to the Dispatcher later. While the Dispatcher does not answer, the wrapper keeps at most 1,000 events and tries again. Events that are not sent when the Execution ends are lost. A Dispatcher that is older than the record gets no events. A take-over and a dev environment have no such hooks.

## Read the Runs

Each member opens **Kitchen** → **Runs**. The page reads the Runs from the Organization's Dispatcher. It has two views, **Board** and **List**, and the URL keeps the view (`view=board` or `view=list`), so a link opens the same view.

**The Runs board** is the default view. It shows the Active Runs of now, each in exactly one column:

| Column | Runs |
|---|---|
| Needs you | a Run that waits on a person, at each Run stage and also with an open PR |
| Queued | a queued Run, also one with an open PR |
| Criteria, Design, Build, Final review | each other Run at that Run stage |
| PR open | each other Run with an open PR, or at the Run stage PR |
| No stages | each other Run |

A card shows the title, who started the Run, "N of M tickets done" when the Run has Build tickets (M also counts the dropped ones), one line for the [subagents](#what-the-wrapper-records-of-a-runs-subagents) that work now (such as `T2 verifier and 2 others`: it names the first one with a Build ticket or `branch`, else the first one), and **Taken over** or **Waits on an account limit** when that is true. Click a card to open the Run page. Filter by **Project**. A card in **Needs you** also shows the question of the agent, cut to 4 lines, and the name of the column that the Run would have without the wait (nothing for **No stages**). Hold the pointer on the question to read more of it: the board has at most its first 1,000 characters. The Run page shows all of it. The question is the agent's own text, and the card shows it as plain text. Dev environments are not on the board: a line under it says how many there are, with a link to [Machines](factory.md#machines), which shows their VMs. The List view has their Runs. The board shows at most 500 Runs.

While the board is open and its tab is visible, it reads the Dispatcher again each 5 seconds, with no page load. After a failed read, it keeps the last cards, says why, and waits longer, at most 60 seconds.

**The List view** shows each Run that was made at or before the end of the time range (30 days if you set no range) and whose last event is at or after the start of the range. Each Run shows as it is now: the state and its reason, the title, the Project, the repository, the trigger, who started it and the time of the last event. Active Runs come first, then the latest event first. A URL with `state`, `range`, `from` or `to` and no `view` also opens the List view.

- Filter by **Project** and by **State**. **Waiting on a person** shows the Runs that wait for an answer, in one click; click it again to see all states. The filters are in the page's URL, so you can share a filtered view.
- Each Run that is not closed has an event in the last 30 days, because a Run closes after 30 days with no activity. To see older Runs, set a longer range.
- Click a Run's title to open its page.
- A time with "about" is an estimate: the Run had no event since the Dispatcher's upgrade to v0.36.0, and the Dispatcher did not record the time of an event before that. The next event of the Run gives the exact time.
- When the Dispatcher does not answer, both views show "Kitchen is unreachable" with the Dispatcher's address. When the Dispatcher is older than v0.36.0, they say that the Dispatcher needs an upgrade, with its version.
- A [dev environment](#work-in-a-dev-environment) has **Dev environment** and its machine kind below its title.

## Read a Run

The Run page shows one Run as the Organization's Dispatcher has it now. Its Agent sessions, the files of its Run artifacts and its Run Logs come from SolidTrace. When SolidTrace cannot give them, the page still shows the Run. When the Dispatcher does not answer or is older than v0.36.0, the page shows the reason in place of the Run.

A Run from before the Dispatcher's upgrade to v0.36.0 does not have each fact:

- Its events from before the upgrade are not recorded. The interventions and the events say how many are missing.
- The time of a report from before the upgrade shows **Time not recorded**.
- The Dispatcher knows the Agent session of such a report only when the Run had one Agent session. Else the page shows the names of the report's files with no link, and says why. `artifacts/report.md` does not show.

The page shows:

- The state and its reason, the trigger and who started the Run, the Project, the repository, the folder, the base branch, for a task Run the model and the effort that the person selected (or "From the factory file"), and the PR with its outcome.
- For a task Run with Build tickets, with a row of the [PR gate](#the-pr-gate), or with a subagent that works now, a board at the top of the page. For a Run with Build tickets, it is the **Build tickets** board. A strip shows the Run stage (Criteria, Design, Build, Final review or PR), with the current stage lit. Under it, a column for each ticket stage (Contract, Build, Verify, Clean up, Review, Fixing, Done, Dropped) holds a card for each Build ticket. A card shows the id, the title, the fail count, the last check of one of the ticket's test commands at the head commit (Pass or Fail, with "not clean" when the work tree had a change, or "No check at" the commit), and the changes that the Dispatcher did not apply to the ticket. The changes of the Run stage, and of a ticket that does not exist, show under the columns, with a line for each row of the PR gate: **Refused the PR**, **Would refuse the PR** or **Would not refuse the PR**, at its head commit or "with no head commit", with the text of each missing item. A card also has a line for each [subagent](#what-the-wrapper-records-of-a-runs-subagents) that works on its ticket now, with the role and the model. The list **Other subagents that work now** has each other one: on `branch`, with no ticket, or with a ticket that has no card. It names each one by its ticket and role, else its description, else its agent type. A subagent that ended is not on the page. For a Run with no Build tickets, the board has no strip and no columns. It is **PR gate** when the Run has a row of the PR gate, else **Subagents**. While the Run is active and the tab is visible, the board reads the Dispatcher again every 5 seconds, and the cards move with no page reload. A Run with no Build tickets, no row and no subagent that works shows no board.
- The **Executions**: for each, its start, its end, its duration, why it ended, the subscription account, the VM, and its form (headless, or take-over). An Execution that has not ended shows "Live".
- While the Run is taken over: who took it over, the VM, and the command that attaches to its terminal there.
- For a [dev environment](#work-in-a-dev-environment), in place of the take-over: the machine kind, the VM, the command that attaches to its shell, its data disk, and its start steps. It has no PR, report, Artifacts, Agent sessions or memory part.
- The **interventions**: each message, interrupt, stop, take-over, account switch and continue, with the person who did it. Below them, all the events of the Run in order.
- The **last report**: its time, each check with pass or fail and the last lines of its output, the files of its Run artifacts (an image shows on the page; click another file to download it), and `artifacts/report.md` in full. A done report with no check that passed shows **no artifacts**. The report of an Issue or a Monitor Run shows its cause report.
- When an Execution had `[logs]` in its [Factory file](factory.md#run-logs), a **Logs** link. It opens the Logs explorer of the Project of the newest such Execution, with the Query `where run_id == "<run id>"`. Its range starts at the first Execution that had `[logs]` and ends at the end of the newest one, with one minute before and after. The link shows also when nothing was sent: then the events say `logs_not_sent`. An exception: an Execution of a wrapper from before Run Logs sends nothing, and its Run has no link. The events `logs_started`, `logs_not_sent` (with its reason) and `logs_stopped` (with the time that Vector took to stop, and a reason when Logs were lost) show what happened to the Run Logs.
- When the repository's `.claude/settings.json` enables Claude Code plugins, a `plugins` event for each Execution: the plugins that its agent loaded, and each plugin that failed, with the reason (see [the repository's plugins in Runs](factory.md#the-repositorys-plugins-in-runs)).
- Links to the Run's Agent sessions, and the CLI commands to message the Run, take it over or stop it. Over MCP, `message_run`, `interrupt_run` and `stop_run` message, interrupt and stop a Run.

**Wait until a Run needs you** with `solidtrace wait <run id>...`. The command reads each Run from the Dispatcher every 15 seconds, the first time at once. It ends when one or more of the Runs waits on a person, is done, failed or stopped, or is closed. Queued, running, taken over and waiting on an account limit do not end it. The command looks at the state, not at a change: a Run that already waits ends the wait at the first read, so no state goes missing between two waits. It prints each Run that ended the wait (its id, state, reason, question, summary and link) and exits 0. Before the next wait, answer each Run that ended the wait, or remove its id: else it ends the next wait at once. The text of the agent shows as plain text: a character that a terminal does not print shows as its escape, such as `\x1b`. A read that gets no answer does not end the wait, up to 30 in a row. A refusal, a Run that is not there, or an id of the wrong shape ends the command with exit 1 and the reason. Ctrl-C stops the wait, and the Runs go on. In a Claude Code session, run the command in the background (the Bash tool's `run_in_background`). Claude Code wakes the Agent session when the command ends, so the Agent session needs no loop of its own. There is no MCP tool for the wait, because a tool call that waits for minutes does not fit the time limits of MCP. Over MCP, `get_run` and `list_runs` read the state. `get_run` gives all the subagent records that the Run keeps, at most 1,000, and `list_runs` the ones that work now.

### The totals of a Closed Run

The `closed` run event of a Run carries its totals, so that you can measure the factory with a Query or a Chart on the Agent Project:

- `totals.seconds_to_first_execution` and `totals.seconds_to_pr_opened` (from the trigger), and `totals.seconds_from_pr_opened_to_outcome`. A time is absent when its step did not occur: a Run that closed after 30 days with no activity and no PR has no PR times.
- `totals.interventions.total`, and `totals.interventions.message`, `.interrupt`, `.stop`, `.take_over`, `.account_switch` and `.continue`. They count what people (and senders, forge users and tracker users) did, not what the Dispatcher did by itself, such as an account switch at a usage limit. The take-over of a Run that started in a terminal (`solidtrace start --interactive`) is how the Run starts, not an intervention. A message that continues the Run is a message and a continue; the total counts it one time.
- `totals.restarts`: the automatic restarts after a lost machine. `run.executions` counts all the Executions.
- `totals.agent_sessions`, `totals.tokens.input`, `totals.tokens.output`, `totals.tokens.cache_read`, `totals.tokens.cache_write`, `totals.cost_usd` and `totals.no_cost`: the sums of the Run's Agent sessions, as the Agent sessions page shows them, also for a take-over. `totals.cost_usd` is absent when no Agent session has a cost; `totals.no_cost` counts the Agent sessions with no cost.
- `totals.complete` is false when SolidTrace had not yet read all the uploads of the Run's Agent sessions at the close, or did not answer. The Run closes and does not wait.

Each event also has the PR outcome (`run.pr.outcome`), the trigger (`run.trigger`) and the Project (`factory.project`).

### The outcome row of a PR

When a Run's PR is merged or declined, the Dispatcher makes one [outcome row](../GLOSSARY.md) for it. It then reads the values from Bitbucket or GitHub, apart from the close: a forge that is slow or down does not delay the close of a Run. `get_run` gives the row as `outcome`. No page shows it.

The Dispatcher also sends the row as a run event with the kind `outcome_row`, for Queries and Charts on the Agent Project. The first event comes when the values are final. For a merged PR, a second one comes when the search for a revert ends. A Run can thus have two of them: take the one with the highest `run.seq`. An `outcome_row` event does not change the time of the Run's last event. Its Attributes:

- `outcome.pr_id`, and `outcome.result`: `merged` or `declined`.
- `outcome.open_seconds`: from the opening of the PR to its merge or decline.
- `outcome.people_commits`: the commits that people pushed to the PR after the agent's last commit. Commits of bots do not count.
- `outcome.final`: true when the Dispatcher reads these values no more.
- `outcome.revert_state`: `not_merged` (the PR was declined), `watching`, `found`, `none` or `unknown`. `outcome.revert_commit` and `outcome.revert_at` have the commit of the revert and its time, and are empty when there is none.

A value that the forge does not give is the text `unknown`, never 0. In a Query, read a number with `.:Float64`, which gives NULL for that text. These values are unknown:

- `people_commits`, when no commit of the PR is from the agent, or when the PR has more than 250 commits on GitHub.
- `open_seconds`, for a fast-forward merge on Bitbucket: Bitbucket gives no time of that merge.
- `open_seconds`, when the forge gives a merge or decline that is before the opening of the PR.
- `open_seconds`, when the forge gives no error, but does not give the time of the merge or decline, or on Bitbucket the merge commit. These can come late, so the Dispatcher reads them again every 5 minutes for 1 hour after it made the row. Until then, `outcome.final` is false.
- Each value that the Dispatcher could not read for 24 hours, from the first failed try since the last good one. It tries again every 5 minutes, and its log says why a read failed.

**The search for a revert** reads the commits of the base branch after the merge, every 6 hours for 14 days, and one last time at the end. The 14 days start at the merge, or when the Dispatcher made the row if the time of the merge is unknown. A commit is the revert when its message has `This reverts commit <hash>` with 12 or more characters of the merge commit's hash, or on GitHub `Reverts <owner>/<repo>#<number>`. A revert with another text is not found. The state is `none` when the last search found no revert. It is `unknown` when, at the end of the 14 days or later, the searches failed for 24 hours from the first failed one since the last good one, or when no search was possible, because the forge gave no base branch or no merge commit. A search that needs more than 20 pages of 100 commits fails.

When Bitbucket or GitHub limits the rate of requests (a 429, or on GitHub a 403 that says so), the Dispatcher sends that host no request for the outcome rows for 15 minutes. The close of a Run and the PRs of the agents do not wait.

A Run that closed for no activity can have a PR that is still open. The Dispatcher asks for the state of that PR at its start and then every 24 hours, until 180 days after the close. So the row comes up to a day after the merge or decline, and there is no row when the PR is decided more than 180 days after the close. The Run does not change: it stays closed for no activity, and `run.pr.outcome` stays empty.

A Run that recorded the decision of its PR before the Dispatcher's upgrade to v0.36.0 has no outcome row.

### The starter Factory Dashboard

Console makes one Dashboard, **Factory**, for each Organization, so that you see if the factory pays for itself. It is on the Agent Project, has a Dashboard filter, **Project**, and shows 30 days. Its four Charts read the `closed` run events:

- **Tokens for each merged PR:** the mean of the four token sums, for the Runs that closed with `pr_merged`.
- **Cycle time of merged PRs:** the mean of `totals.seconds_to_pr_opened` and `totals.seconds_from_pr_opened_to_outcome` added, in hours, for the same Runs.
- **Acceptance rate:** `pr_merged` over `pr_merged` and `pr_declined` as a percentage. The Query divides two `countif()` counts.
- **Interventions for each Run:** the mean of `totals.interventions.total` for the Runs that closed.

The Dispatcher sends each run event at least once, so a `closed` event can come two times. Each Query has a `distinct` stage on the time, `run.id`, `run.seq` and its value, so that a Run counts one time. The Queries are in `console/config/factory_dashboard_queries.yml`, and EventStore's tests run them on closed run events.

Console makes the Dashboard one time, when it first sees Factory settings of the Organization: when an Admin saves them in a Project's Factory section; at the next read of a Factory section that has settings (a save with the CLI or the API does not pass Console); or at the first load of the Runs page that finds a Run. The board shows only the Active Runs, so when it has none, Console also looks for a Run of the last 30 days. It needs the Agent Project, so an Organization with none gets it at a later read. After that, Console never makes it again, also when a member deletes it. Any member can change or delete the Dashboard.

**Take over** a running Run with `solidtrace take-over <run id>`. The Run's agent stops, and its Agent session continues in a terminal on the same VM, in a new Execution. The command prints the VM and waits until the terminal is ready. While it waits, it shows each start step with its time, as `solidtrace env start` does (see "Work in a dev environment" below). The Run's answer gives the take-over Execution's `ready_at` when its terminal runs. Then the command attaches you: it runs the attach command with `sh -c`, in your terminal and with your environment. The Dispatcher makes the attach command from the operator's VM-ssh setting, `DISPATCHER_VM_SSH`. An example is `ssh <vm> -t sudo -u <run user> hc attach take-over`. Ctrl-C during the wait stops the wait, not the take-over. Ctrl-C in the terminal goes to the Agent session. When you leave the terminal with Ctrl-\, the take-over goes on. Then `solidtrace attach <run id>` attaches you again, and `solidtrace hand-back` gives the Run back to the agent. When you exit the Agent session, the take-over Execution ends some seconds later, after the wrapper saves your work. So the CLI reads the Run for about 3 seconds and says how the take-over ended. When the Execution still runs after that, the CLI cannot tell if you left the terminal or exited the Agent session. Then it says both, and `solidtrace runs get <run id>` shows if the take-over ended. When the attach command fails, the CLI gives its exit code and the command. Then you can run the command again, or get access to the VM. With `--no-attach`, or when stdin or stdout is not a terminal, the command does not wait and does not attach you. This is the case in an agent's shell or a script. The command prints the VM and the attach command at once, or says that the Run is queued. An Execution on a VM of an older agent image has no attach command, and neither has an Execution that started before the Dispatcher's upgrade. Then the CLI says so. The CLI runs an attach command only when it comes from a Dispatcher of the CLI's release (the Execution's `terminal` field). With an older Dispatcher, the CLI prints the attach command, does not run it, and does not wait. The CLI also runs it only when the Dispatcher URL is `https`, a loopback address or `localhost`, or a tailnet address (in `100.64.0.0/10`, or a name that ends in `.ts.net`) that the CLI reaches with no proxy. Over plain `http` to another address or through a proxy (`HTTP_PROXY`, unless `NO_PROXY` names the host), a person who can change the traffic can change the command, so the CLI prints the command with the reason, and does not run it. During the take-over, the Stop hook does not ask for a report. A message to the Run is kept, and starts a new Execution when the take-over ends. When you exit the Agent session with no report, the Run waits on a person with the reason "take-over ended with no report". A report of done gives done. At the end of the take-over, the wrapper saves the work that you did not commit. The Run's next Execution restores it (see the work-in-progress save below).

You can also take over a Run that waits on a person, is done, failed or stopped. The Run is queued, then taken over: a new Execution in the take-over form continues its Agent session in a terminal on a new VM. `solidtrace take-over` waits until that Execution's terminal is ready, and then attaches you. With `--no-attach`, it says that the Run is queued, and does not wait: `solidtrace attach <run id>` attaches you later. If the take-over Execution cannot start, the Run waits on a person with the reason "the take-over ended: …". A stop before it starts ends the take-over. A Run that waits on an account limit refuses a take-over, with the reset time: take it over when it runs again. A Closed Run refuses a take-over.

**Start a Run in a take-over** with `solidtrace start --interactive --project <project> "<prompt>"`, or with the MCP tool `start_run` and `interactive` true. No headless Execution runs first. The Run is queued with the reason "queued to start in a terminal for <you>". Its first Execution is your take-over, on a new VM. Its Agent session starts in the terminal. Its system prompt has the factory's commands, and its first message is the prompt, so the agent works on the task before you attach. The command prints the Run's id and its link. Then it waits until the terminal is ready, and attaches you, as `solidtrace take-over` does. With `--no-attach`, or with no terminal, it waits only until the Execution runs. Then it prints the VM and the attach command. The wait goes on when some reads of the Run get no answer. When 30 reads in a row get no answer, or the Dispatcher refuses a read, the command stops with the link of the Run. The Run goes on. Over MCP, `get_run` gives that command (`attach` of the interactive Execution) when the Run is taken over. Then the take-over is as above. When you exit the Agent session with no report, the Run waits on a person. A message continues it in a headless Execution. A prompt is at most 64 KiB, for each start. For a longer plan, commit the plan to the repository, and give a short prompt that names it.

**Hand the Run back** to the agent with `solidtrace hand-back <run id> ["<message>"]`, or with the MCP tool `hand_back_run`. On a terminal, `solidtrace hand-back` and `solidtrace attach` with no run id let you select the Run (see "The Run picker" below). The take-over ends as at a stop. The terminal closes, the wrapper saves the work that you did not commit, and it pushes your commits. Then the Run is queued with the reason "handed back: a new Execution continues the Agent session". A headless Execution continues the same Agent session, normally on another VM. It has the saved work, and your message is its first message. It works to its report and PR. With no message, the agent gets "<you> handed the Run back: continue the task, and report when it is done." Only the person who took the Run over, or an Admin, can hand it back. The hand-back event shows on the Run page. A second hand-back keeps its message for the agent, and changes nothing more. A stop has priority over a hand-back. The take-over can end in another way first, for example when you exit the Agent session or its machine goes. Then the hand-back's message still queues the Run, and this is not a restart after a lost machine. The Dispatcher refuses a hand-back until the take-over has started. Hand the Run back when its terminal runs. A hand-back that comes during the take-over's setup waits until the terminal starts. The Dispatcher also refuses the hand-back when the take-over's wrapper is from before v0.28.0. Then send a message, and exit the Agent session.

**The idle limit of a take-over.** A take-over that you leave does not hold its VM until the total limit. The idle limit of the factory file applies to it. The default is 30 minutes. When the take-over is idle for that limit and has no report, it ends as a hand-back:

- The agent gets the message "<you> left the take-over: continue the task, and report when it is done."
- The wrapper saves the work that you did not commit, and pushes your commits.
- A headless Execution continues the same Agent session to its report and PR.
- The take-over's Execution has the end reason "handed back: the take-over was idle for 30m0s (the idle limit)".
- The hand-back event and the message have the actor Dispatcher. They are not interventions in the Run's totals.

The wrapper reads Claude Code's status from hc. The take-over is idle when that status is not working, and did not change for the idle limit. A long tool call, such as a test suite of 40 minutes, keeps the status working. So that time is not idle. When hc gives no status, the take-over is idle when its transcript has no new line for the idle limit. hc does not tell when you type. So 30 minutes of typing with no message sent is also idle time.

If the take-over already has a report when it is idle for the limit, it ends with the outcome of that report: `done`, `needs-a-person` with its question, or `failed`. No headless Execution continues the Run. Its Execution has the end reason "timeout: the take-over was idle for 30m0s (the idle limit)". Two things still continue the Run: your hand-back, and a message that the Run kept during the take-over. A report counts until a newer one replaces it. So if you gave the agent more work after its report and left, the old report counts: send a message, or take the Run over again.

If the agent asked you a question with no report and you left, the headless agent decides itself. If the Run is stopped or closed, the idle take-over ends, and the Run does not continue. When the wrapper cannot reach the Dispatcher, the take-over continues, and the wrapper tries again. Each take-over has this limit, also a take-over of a Run that started headless. To work in the Run again, take it over again. If you handed the Run back first, your message goes to the agent, not the default message.

A wrapper from before v0.28.0 does not end an idle take-over. A wrapper of v0.28.0 with an older Dispatcher also does not.

**Stop** ends a Run that goes wrong. It shows only when the Organization has a Dispatcher URL in Settings → Instance, and only on a Run that can stop (queued, running, taken over, or waiting on a person or an account limit). Console sends the stop to the Dispatcher as you, with a factory token that lasts 5 minutes. The page shows the state that the Dispatcher gives at once; the stop event shows when it arrives from the Dispatcher.

### The work-in-progress save

An agent machine can go during an Execution: a Spot VM that the cloud takes back, or a machine that stops. So the wrapper saves the work in the checkout to the Run's work-in-progress ref, `refs/agent-wip/<run id>`:

- **The checkpoint:** every 5 minutes, only when the work changed since the last save. It runs on standard VMs too. The operator changes the interval with `DISPATCHER_CHECKPOINT_INTERVAL` (a duration, such as `10m`); `0` turns the checkpoint off.
- **The preemption save:** when the machine goes with a notice, after the agent stops.
- **The save at the end of a take-over:** when the take-over ends, after its processes stop, only when the work changed since the last save. A file that the save leaves out is a change also, so that the next agent is told of it. A file that is ignored is not.

A save is a commit of the working tree, with the Run's HEAD as its parent, and the message "WIP [skip ci]: saved by the factory at <UTC time>, Run <id>, Execution <id>, reason <checkpoint|preempted|machine stopped|take-over ended|dev environment ended>. Not reviewed." Commits that are not pushed go with it: when the push of the Run's branch fails at a preemption (for example, a person pushed to the branch), the WIP ref keeps the save. The save does not change the agent's index, HEAD or branch, and it does not run the hooks or the programs of the checkout's git configuration.

A save leaves out these files, and the preemption event names them:

- the files that `.gitignore`, `.git/info/exclude` or your global excludes file excludes, and the factory file's `save_exclude` patterns. The global excludes file is the one that git in the shell reads: `core.excludesFile` of `~/.gitconfig` and of the repository's configuration, with their includes, else `~/.config/git/ignore`. git in the shell does not read `~/.config/git/config`, so the save does not read it either;
- each untracked file over 5 MiB, and each untracked file after the first 50 MiB of untracked files;
- each untracked file that the wrapper cannot read.

A submodule with changes saves to the same ref name in its own repository. A submodule with changes whose URL is not on the forge, or that the push cannot reach, is not saved; the preemption event names it, and the next checkpoint tries the push again. A submodule with no changes is not a part of the save. The secret files of a Run and the wrapper's state files are outside the checkout, so a save never has them.

For a forge that refuses refs outside `refs/heads`, the operator sets `DISPATCHER_WIP_REFS=refs/heads/agent-wip`: the saves then go to `refs/heads/agent-wip/<run id>`. The Dispatcher deletes the ref when the Run closes.

Below its first line, the save message has the commits of the Run's branch that the checkout knew at the save, and it names the files that the save left out. A restore uses the commits to find whether a person pushed after the save.

### The restart after a lost machine

When the machine of a headless Execution is preempted, stops, or goes with no notice, the Dispatcher queues the Run again, and a new Execution continues it on a new machine, on the same subscription account when that account is free. It does this at most 3 times in a row. The fourth lost machine in a row fails the Run with "machine lost 4 times in a row". An Execution that ends for another reason starts the count again. The time that the Run waits in the queue for a machine is not part of the new Execution's limits. Each lost machine is a run event: `preemption` when the wrapper got the notice or the signal, `machine_lost` when the machine went with no notice.

The new Execution restores the last save of the lost Execution before the agent starts:

- The Run's branch is at the commit that was HEAD at the save, so commits that were not pushed come back, and the push at the end pushes them. The working tree is equal to the save, and the changes are not staged. No WIP commit is in the branch's history.
- If the Run's branch has commits that came after the save (a person's push, or the push of an Execution whose machine or wrapper was lost), they win: there is no restore, and the Execution starts from the branch. The save is then the ref `refs/factory/saved-work` in the checkout, and the agent takes what it still needs from it. The wrapper also pushes the save to `refs/agent-wip/<run id>-kept`, because the next save replaces the WIP ref; the Dispatcher deletes that ref with the WIP ref when the Run closes. If that push fails, the setup fails, and a message continues the Run.
- If nobody pushed after the save, but the forge's branch has commits that HEAD at the save did not have, the work comes back. This occurs when a pushed commit was amended or rebased, or when HEAD was on another branch at the save. The first message names `origin/<branch>` and its commit, to merge before the PR: the forge refuses the push of the branch until then. A commit that the checkout had only fetched counts as known at the save.
- The restore uses a save of the lost Executions, and of a take-over before them. A save of an Execution that ended for another reason is old work, and does not come back. An Execution that ended before its harness or its terminal started did no work, so the restore also looks before it.
- An Execution whose wrapper ended with no end call is as a lost machine here, when a take-over comes before it: the restore looks before it, and the first message says that the wrapper ended.
- If the restore cannot fetch the save, the setup fails and the Run fails, with the save still on the forge. A message continues the Run, and that Execution restores the save.
- The saved changes of each submodule come back too, in the same way, from the WIP ref of the same name in the submodule's own repository. The first message names the submodules whose restore failed: their saved changes stay in that WIP ref.
- Until the agent starts, the new Execution makes no save. If its machine also goes during the setup, the WIP ref keeps the lost Execution's save, and the next Execution restores it.

The first message of the new Execution says when the machine went, what is back, the files that the save left out, that containers, background processes, caches and ignored files are gone, and that the last tool call possibly did not finish.

A take-over does not restart by itself: when its machine is preempted or stops, the Run waits on a person with the reason "the take-over ended: preempted" (or "machine stopped"), also when messages are kept. After a hand-back, the Run is queued with the hand-back's message. The next Execution restores the save in the same way.

### The restore after a take-over

The Execution after a take-over also restores the save that the take-over made at its end, in the same way: the changes that the person did not commit are in the working tree, not staged, and a person's push after the save wins. Its first message says who took the Run over, when the take-over ended, what is back, and the files that the save left out. When all the work was committed or discarded, the save has no changes, and the first message says that there were no changes that were not committed. The save still keeps the commits if their push at the end fails. When the only change is a file that the save leaves out, the first message names the file.

When the save at the end failed, the first message says so. The Execution restores the last checkpoint of the take-over, or an older save, and the first message says that the changes after that save are not back. With no save, it says that no saved work is back. The same is true when the wrapper of the take-over ended with no end call.

When the take-over changed nothing, there is no save and no message about it. The take-over's save stays the one to restore until an Execution does work: the Execution after it can be stopped, taken over or fail in its setup, or its machine or its wrapper can go before it saves. A take-over whose terminal does not start saves the work of the agent in the checkout that it continues, and the next Execution restores that save.

## Work in a dev environment

A dev environment is your shell on a new VM of a dev pool, with the Project's repository and the team's dev stack, and no agent. It is a Run of the kind `environment`. It has no prompt, no report and no PR. You can have more than one dev environment at a time.

**Set your Personal Bitbucket token first.** A dev environment clones, pushes and saves with your Personal Bitbucket token, not with the Factory's connection, and its commits have your name and email. So a dev environment works only on a Bitbucket Cloud repository: the Dispatcher refuses the start of a dev environment of a GitHub repository. It is a Bitbucket API token of your Atlassian account. Make it at id.atlassian.com (Security → API tokens → Create API token with scopes), with the expiry date one year from today (the maximum), for the app Bitbucket. Type `read:repository write:repository` in the scope search, and select the 2 scopes that it shows: `read:repository:bitbucket` and `write:repository:bitbucket`. When it expires, set a new one. Paste it in Console, Settings → Account → Personal Bitbucket token. The page shows only the date when you set it, never the token. **Clear** removes it: a dev environment that runs keeps the token that it got. With no token, the Dispatcher refuses the start: "a dev environment needs your Personal Bitbucket token, and you have none: set it in Settings first (Console, Settings → Account: <link>)". The link opens your Account page in Console. Each person sets and clears only their own token. The Dispatcher keeps it encrypted, and gives it to the VM of your dev environment, never to an agent of a task Run. On that VM, the token is in a file that git reads as the run user: each person who can log in to the VM can read it. So the token stays yours only when the operator gives the ssh login and the attach on each dev VM only to the person who started it ([Environment pools](factory.md#environment-pools)). Do not attach to the dev environment of another person, and do not let another person attach to yours: an attach is as the run user too. No MCP tool sets it, and the Dispatcher refuses a set or a clear with any token other than Console's own (403), also a CLI token or an API token with the factory scope: a token must not set another token. Git uses it with the user name `x-bitbucket-api-token-auth`, and your commits have the name and the email of your Console account when the dev environment starts. A change of your name or email in Console applies to each dev environment that you start after it.

**Sign in to claude one time for each data disk.** In a dev environment, `claude` is a native install in your home, as on your computer. At each start, when your home has no `~/.local/bin/claude`, the wrapper runs `claude install` as the run user. The install puts `~/.local/bin/claude` and its versions in `~/.local/share/claude`, on your data disk. It updates itself, and `claude update` works. A data disk that has the install keeps your version. When the install fails, the dev environment starts with the image's `claude`, which does not update itself, and the first line of the shell says why. On a new data disk, `claude` shows its first-start screens and its login screen. Sign in with `/login`. Your sign-in is in `~/.claude` on the data disk, so each later dev environment on that disk starts signed in. With your own sign-in, the managed settings of your Claude organization apply. A task Run does not change: it uses the image's `claude` at its pinned version, with no auto-updater and no first-start screen.

**Sign in my Dev environments lets the CLI and the MCP server act as you.** The switch **Sign in my Dev environments** (Console, Settings → Account) is on by default: when your Organization has a Dispatcher, Console turns it on for you in 10 minutes or less. Console turns it on only when you did not turn it off, after your first sign-in to Console, and, when the Organization requires two-factor authentication, after you set it up. Console then makes a sign-in token of you (`sessions:write`, `mcp` and `tokens:create`) and sends it to the Dispatcher, which keeps it encrypted. A password reset revokes it with your other API tokens, and Console then makes a new one, unless you turned the switch off. A new Dispatcher URL of the Organization revokes the sign-in tokens of its members, and Console sends new ones to the new Dispatcher. At each VM start of each dev environment that you start, the Dispatcher makes a child token of it, the dev environment token, with `sessions:write` and `mcp`, until the end of the dev environment's total limit plus 1 hour. The total limit counts from the first VM start, so the token of a later VM lasts for the time that is left. It revokes that token when the VM's Execution ends. When SolidTrace does not answer that call, or answers with a server error, the Dispatcher tries again two times in about 3 seconds. When it gets no token, the dev environment starts with no token, as with the switch off, and the first line of its shell says why, and that a stop and a new `solidtrace env start` try again (the stop saves your work, and the new start restores it). With it:

- `solidtrace capture` uploads your own `claude` sessions in the dev environment as you, with no `solidtrace login`. `solidtrace capture status` shows "signed in to <Console> as <you>, in the Organization <org>".
- `claude` has the solidtrace MCP server signed in as you. The wrapper writes the server at the local scope of the checkout in `~/.claude/.claude.json` (`projects[<checkout>].mcpServers.solidtrace`), with the Console MCP URL and a `headersHelper`: the command `<wrapper> mcp-headers <token file>`. Claude Code runs it at each connection, and it prints the `Authorization` header of the dev environment token from the secrets folder in memory. So `.claude.json` and its backups on the data disk never hold the token. The wrapper also adds `solidtrace` to `disabledMcpjsonServers` of the checkout. So the server of the same name in the repository's `.mcp.json` does not connect and asks for no approval. At its next start, Claude Code moves that list to the checkout's `.claude/settings.local.json`. Claude Code uses this entry also in the folders of the checkout. `claude mcp list` shows a "Conflicting scopes" warning for it. It is only a warning. The header `X-SolidTrace-Dev-Environment` marks the server that the wrapper wrote, and tells whether the wrapper added the `disabledMcpjsonServers` entry. At each start, the wrapper replaces only that server. A `solidtrace` server that you add yourself stays as it is, and so does a `solidtrace` entry that you put in `disabledMcpjsonServers` yourself.

The wrapper writes the dev environment token to the secrets folder in memory (`solidtrace-token`, mode 0440, for the run user), never to the data disk. The shell file gives each shell `SOLIDTRACE_TOKEN_FILE`, the path of that file, when the shell can read it. The CLI uses it when it has no sign-in of `solidtrace login`. A sign-in of `solidtrace login` in the dev environment comes first, and `solidtrace login` never reads the file. So the commands that need more than the dev environment token gives, such as `solidtrace factory` and `solidtrace resume`, work after a `solidtrace login`, as the Dispatcher's answer to the dev environment token says. The CLI never refreshes the dev environment token: when SolidTrace refuses it, `solidtrace capture status` shows ✗ at Sign-in, with the fix. Turn the switch off to revoke your sign-in token and each of its child tokens at once, also those of the dev environments that run: their CLI and MCP server then fail until their next VM, which gets no token. Console keeps the switch off until you turn it on again. A revoke of the sign-in token on the API tokens page also turns the switch off. A dev environment that starts with the switch off gets no token. The wrapper removes its own solidtrace server, and the `disabledMcpjsonServers` entry that it added, from `.claude.json` and from `.claude/settings.local.json`. Then the CLI and the server of the repository's `.mcp.json` ask you to sign in, as on your computer. After you turn it off, only you can turn it on again, in Console: no MCP tool and no CLI command can, because the switch gives a token, and a token must not get another token.

Only the CLI's capture hook uploads your own `claude` sessions in a dev environment, as you. These sessions are not linked to the dev environment's Run, as on your computer. The hook does nothing in the harness of a Run, which has `SOLIDTRACE_AGENT_SOCKET`: the wrapper uploads the Agent sessions of a Run.

**Start** one with:

```bash
solidtrace env start --region <region> [--branch <branch>] [--project <project>] [--fresh] [--no-attach]
```

- `--region` is an environment machine kind of the operator, such as `dev-us-east1`, or its region, such as `us-east1`. A region selects the one environment kind whose name ends with `-<region>`.
- `--branch` is the branch that the dev environment's branch starts from. With none, it is the Project's default base branch, else the repository's default branch.
- Give `--project` when you are not in the Project's folder.
- `--fresh` starts on a new empty data disk, with a clean checkout, and restores no saved work (see below). Your last data disk stays until its delete time. Over MCP, `start_run` takes `fresh`.
- `--no-attach` prints the attach command when the shell is ready, and does not attach you.

The command prints the Run's id and the link to its Run page. Then it waits until the shell is ready. The Dispatcher makes a new VM with your data disk (see "The data disk" below). The VM's name has the first word of your name in Console: `env-<name>-<run id>`, for example `env-alice-<run id>`. On a new data disk, the wrapper clones the repository with its submodules and checks out your branch `dev/<name>`, with `<name>` the part of your email before the `@`, in lowercase, with only `a-z`, `0-9`, `.`, `_` and `-` (for `Ana.Lima@example.com`, `dev/ana.lima`). When `dev/<name>` is on the remote, the wrapper checks it out. Else it makes it from the base branch, with `origin/dev/<name>` as its upstream, so `git push` with no arguments pushes it. When your email gives no name, the branch is `agent/<run id>`. On the data disk of your last dev environment, it keeps the checkout as you left it, on its branch. A checkout from before this change can be on `agent/<run id>`: to use your branch, run `git branch -m dev/<name>` and `git push -u origin dev/<name>` one time. Then it runs the setup command of the factory file's `[environment]` block. When the shell is ready and `hc` (Herdr) is on your PATH, the command adds the VM to Herdr. It also starts `claude` in the checkout (see **Herdr** below). Then it attaches you to the shell. Ctrl-C stops the wait, not the dev environment.

While it waits, the command shows the start steps from the Dispatcher's Run API (`start_steps`), with the time of each start step:

```
Dev environment y7z5hjmest74tkgo on dev-region-1 (Ctrl-C stops the wait, not the dev environment)
  ✓ queued              0s
  ✓ VM created         10s
  ⠼ placed           1m 04s  waiting for a VM: the Runner has not placed the Execution on a machine yet
  · started
  · cloned
  · setup returned
  · shell ready
```

A done start step has ✓ and the time from the start step before it. The current start step has its time until now and, while the Run is queued, the Run's reason, such as a create command of the VM that failed. A start step that the Run did not reach has ·. On a terminal, the command draws the block again each second, with a spinner on the current start step. A reason that is too long for the line of its start step goes on lines under that start step, broken at the terminal's width, so that you can read all of it. When stdout is not a terminal, or the terminal has too few rows for the block, the command prints one line for each start step that the Run reaches, and a line with … for each new reason. After a lost VM, the new start prints its start steps again. While the Dispatcher does not answer, the block shows "the Dispatcher does not answer (read 3 of 30)" under the start steps, and with no block, the command prints one line when the Dispatcher stops answering. After 30 reads in a row with no answer, the wait stops, and the dev environment goes on. When the Run stops or fails before the shell is ready, the start step that failed gets ✗ and the reason (else the Run's state), and the command exits with 1. At shell ready, the block stays, and the attach starts. When the wait ends before shell ready, as `solidtrace start --interactive --no-attach` does when the Execution runs, the block stays with … on the current start step. `solidtrace start --interactive`, `solidtrace take-over` and `solidtrace attach` show the same block, with the start steps of their start. A Dispatcher from before the start steps gives none. Then the command prints one wait line, and, while the Run is queued, the line "The Run is queued (<reason>)." for each new reason.

Over MCP, `start_run` with `kind` `environment` and `machine_kind` starts one, and `get_run` gives its attach command first, with `ready` true when the shell is ready.

When the cloud cannot make the VM, the Run's reason has the error of the operator's create command. When the zone of your data disk has no Spot capacity, the reason is "waiting for a VM: waiting for Spot capacity in <zone>": the Dispatcher tries again each minute. To start at once in another zone, stop the dev environment and start one with `--fresh`. When no VM came in 30 minutes (the operator can change this), the dev environment ends with that reason.

The operator sets the most dev environments of each machine kind, such as 15. The count has the VM of a stopped dev environment until the Dispatcher deleted it. At that number, the Dispatcher refuses the start at once: "<kind> is full (15 of 15): stop one of your environments, or select another region".

**Attach** with `solidtrace env start`, which attaches you when the shell is ready. Attach again with `solidtrace attach <run id>`. The CLI runs the attach command with `sh -c`, in your terminal and with your environment. When you leave the shell with Ctrl-\, the dev environment goes on. With `--no-attach`, or when stdin or stdout is not a terminal, the CLI prints the attach command. It does not run it. The Run page and `get_run` also show the command. The Dispatcher makes it from the operator's VM-ssh setting, `DISPATCHER_VM_SSH`, as for a take-over. An example is `ssh <vm> -t sudo -u <run user> hc attach shell`. On the local factory stack, it is `factory/local/vm-ssh factory-local-<vm> -t sudo -u agent hc attach shell`, with the full path of the checkout's `factory/local`. The shell is the run user's login shell, in the checkout. The setup command only starts the dev stack in the background. So the stack can still be starting when you attach. When the setup command fails, you still get the shell, and its first line is "SolidTrace: the setup command failed (exit status <n>). Its output is in <path>." Your data disk keeps the data that made the setup fail, so the next dev environment can fail the same way: fix the cause in the shell, or start with `--fresh`. The first team's script shows its status in the shell. When you exit the shell, a new shell starts. A shell that exits 3 times in a row in less than 10 seconds ends the dev environment.

**Each shell starts in the checkout.** At each start, before the shell is ready, the wrapper writes `~/.profile.factory` as the run user. It replaces the file of the start before. The file puts `~/.local/bin` first on the `PATH`, so each shell runs your native `claude`. It sets `CLAUDE_CONFIG_DIR` to `~/.claude`. When the shell can read the file of your dev environment token, the file also sets `SOLIDTRACE_TOKEN_FILE` to its path.

The include line `[ -r ~/.profile.factory ] && . ~/.profile.factory` makes bash read that file. The wrapper puts it at the start of `~/.bashrc`. It also puts it at the start of the login file. The login file is the first of `~/.bash_profile`, `~/.bash_login` and `~/.profile` that is in your home. When none is there, the wrapper makes a new `~/.profile`. At the start, a `return` or an `exec tmux` in your file cannot skip the line. The wrapper adds the line only when the file does not have it. When the file is a link, the wrapper writes at the target of the link, so your dotfiles can be links.

An interactive shell that starts in your home or in `/` goes to the Project's folder in the checkout. So an `ssh` login, `sudo -iu <run user>` and a new Herdr shell start there, as the attach shell does. A command with no terminal, such as `bash -c`, `scp` or `rsync`, stays where it starts. The run user's shell is bash. When you change it to zsh or fish, add the include line to its startup file yourself.

The wrapper also adds two settings to `~/.claude/settings.json`, only when the file has no value for them: `"permissions": {"defaultMode": "auto"}` and `"tui": "fullscreen"`. So `claude` starts in auto mode and in the full-screen display. A value that you set stays, and so do your other settings. When your plan cannot use auto mode, `claude` starts in manual mode and says why. The wrapper does not write the onboarding, the theme or the folder trust in `~/.claude/.claude.json`, so you see the first-start screens and the folder trust screen one time for each data disk.

The wrapper also installs the solidtrace plugin in `~/.claude`, so `claude` has the `/solidtrace:` skills and capture. The plugin is in the VM's image, at `/opt/solidtrace/marketplace`, of the same release as the wrapper and the CLI. The install needs no network. The wrapper adds that folder as the `solidtrace` marketplace and installs `solidtrace@solidtrace` only when `~/.claude` does not have it at the image's version. Thus, when you remove the plugin, the next start installs it again. To keep it off, run `claude plugin disable solidtrace@solidtrace`: the wrapper does not enable it again, also when it updates it to a new version. When the install fails, the shell's line gives the command that installs it, or that updates it when `~/.claude` has it at another version.

When one of these writes fails, the dev environment starts. The shell starts with a line that gives the error.

**One more shell** with `solidtrace env shell <run id>`: a login shell of the run user on the VM, in the checkout, apart from the shell that `solidtrace attach` attaches to. It waits until the shell is ready, as `solidtrace attach` does. `solidtrace env shell --root <run id>` opens a root shell (`sudo -i`). It needs general sudo on the VM: on Google Cloud, the role `roles/compute.osAdminLogin` on that VM, which the operator gives only to the person who started the dev environment. Without it, sudo refuses, and the CLI names the role. When stdin or stdout is not a terminal, the command does not wait: it prints the shell command at once, and says if the shell is ready. `get_run` gives the same commands (`shell`, `root_shell`).

**Herdr** with `solidtrace env start` and `solidtrace env herdr <run id>`. These commands run on your computer, so they have no MCP tool.

- **Add the machine.** When the shell is ready and `hc` is on your PATH, `solidtrace env start` adds the VM to Herdr on your computer. It does this before it attaches you. `solidtrace env herdr <run id>` does the same for a dev environment that runs. The machine has the name of the VM, for example `env-alice-<run id>`. The command runs `hc machine add --name <vm> --via "<herdr via>"`. The Herdr via (`herdr_via` in `get_run`) reaches the VM and runs `hc connect` as the run user. When `gcloud` is on your PATH, the CLI puts the folder of `gcloud` in front of the PATH of the via: `PATH=<folder>:"$PATH" <herdr via>`. The Herdr app can have a PATH with no `gcloud`, and Herdr runs the via with that PATH.
- **Start claude.** Then the command runs `hc run --on <vm> --name claude --no-parent --bg bash -lic claude`. `hc run` starts a program in the home of the run user, with no profile. Thus a plain `hc run --on <vm> claude` starts in the home, with no tokens. So the command starts `claude` in a login shell (`bash -lic`). The shell reads the profile and goes to the checkout. It sets your dev environment token and puts `~/.local/bin` first on the `PATH` (see "Each shell starts in the checkout" above). So `claude` is your native install, signed in after your first `/login` on the data disk. In a Herdr terminal, `hc run` makes the new terminal a child of the terminal that ran the command, and a child ends when its parent ends. So the command gives `--no-parent`, and `claude` continues when you close the terminal that ran the command. When `claude` already runs in the machine, the command says so. A new shell in a terminal of that machine also starts in the checkout, with your tokens. A take-over's terminals do not get your tokens.
- **The cleanup.** When Herdr already has a machine of the VM's name, the command removes it first. A new VM of the dev environment needs a new via. The command also removes the other machines of the same dev environment. For example, it removes `env-alice-<run id>` after `env-alice-<run id>-2` replaced that VM. It also removes each `env-*` machine whose dev environment the Dispatcher gives as done, failed or stopped. All other machines stay. A machine stays when the Dispatcher does not answer for its Run, or does not know its Run. For example, the Run can be of another Organization, or you gave the machine a name that starts with `env-`. The command reads the run id from the name of the machine. The run id is the last part after `env-`, after the command removes the `-<n>` of a replacement VM.
- **Failures.** With no `hc` on your PATH, `solidtrace env start` tells you to run `solidtrace env herdr <run id>` later. `solidtrace env herdr` prints the two `hc` commands. When a Herdr step fails, `solidtrace env start` gives the error and the two commands, and the dev environment runs. The exit code of `solidtrace env start` does not change.
- **Removal.** `solidtrace env herdr` prints `hc machine rm <vm>`, the command that removes the machine. `solidtrace env herdr --remove <run id>` removes the machines of the dev environment.

**The Run picker.** The run id is optional for `solidtrace attach`, `env shell`, `env herdr`, `stop`, `hand-back`, `take-over`, `switch-account` and `interrupt`. With no run id, and with stdin and stdout on a terminal, the CLI lists your Active Runs that the command can use, newest first: your dev environments for `env shell` and `env herdr`, your taken-over Runs, your Runs that are queued for a terminal (a take-over or a start in a terminal, which `attach` waits for) and your dev environments for `attach`, your Runs that are not done, failed or stopped for `stop`, your taken-over Runs for `hand-back`, your Runs that are running, wait on a person, or are done, failed or stopped with an open PR for `take-over`, your Runs that wait on an account limit for `switch-account`, and your running Runs for `interrupt`. For `hand-back` and `interrupt`, a message needs the run id before it. Your Runs are the Runs that you started and the Runs that you took over. A taken-over Run is in the list only while you hold its take-over, so the list does not give a Run that another person works in. Each line gives the id, the state, the Project and the title. Select a Run with the arrow keys and Enter. Esc or Ctrl-C cancels, and the command exits with 1. When only one Run is in the list, the command uses it, and prints which Run it is. `stop`, `take-over` and `interrupt` always show the list, also for one Run, so that you confirm with Enter. When none is in the list, the command says so, and exits with 1. When stdin or stdout is not a terminal (an agent's shell or a script), the command does not select a Run: it prints the list and asks for a run id, and exits with 2. A Dispatcher from before the Run picker cannot list your Active Runs, so the CLI asks for a run id. The picker has no MCP tool: `list_runs` gives an agent the Runs.

**List** your dev environments that are not ended with `solidtrace env list`. It gives the id, the machine kind, the branch, the state, `ready` (`yes` when the shell is ready) and `data_disk` (the name of its data disk, empty before the create of its VM).

**Follow** it in Console. **Kitchen** → **Machines** shows its VM under your name, with its state. The List view of the Runs page shows **Dev environment** and the machine kind on its row. Its Run page shows the machine kind, the VM, the attach command, the data disk, and each start step with its time and the seconds from the step before: queued, VM ready, cloned, setup returned and shell ready. So you see which step is slow. The page has no PR, report, Artifacts or memory part. A dev environment takes no message, take-over or hand-back: the Dispatcher refuses them.

**Stop** it with `solidtrace stop <run id>`, the Stop button on its Run page, or the MCP tool `stop_run`. It also ends by itself:

- At its idle limit, 1 hour unless the factory file sets another: for that time, no person was attached with hc and no person had a login session on the VM.
- At its total limit, 12 hours unless the factory file sets another. It counts from the start, also when the dev environment continues after a lost VM.

Each end that is not a stop has a warning in the shell 10 minutes before it. A warning that comes while the shell is not ready yet (a slow setup command) waits for the shell. A person who attaches again resets the idle time. Set the setup command and the limits in the factory file:

```toml
[environment]
setup = "bin/dev-environment-start"   # starts the background work, and returns at once
idle = "1h"
total = "12h"
```

**When the VM goes.** A dev VM is a Spot VM: Google can take it back at any time. The dev environment does not end then. The wrapper saves your work in the notice, and the Run page and `get_run` show "waiting for the VM to come back". When you were attached, the CLI says that the dev environment goes on. Google makes the VM again with the same name and the same disks, usually in some minutes. Then the wrapper keeps your checkout, your home and the Docker data as they were, runs the setup command again (it starts the stack on the old data), and starts a new shell. Attach again with `solidtrace attach <run id>`. When you stop the dev environment before the new shell, the save at the end keeps the work of the checkout on the disk. The new shell shows one line first: "SolidTrace: this VM was lost (<why> at <time>) and came back with its disk: ...". When the VM does not come back in 15 minutes (the operator can change this), the Dispatcher deletes it and continues the same Run on a new VM, `env-<name>-<run id>-2` (for example `env-alice-<run id>-2`), with the same data disk. The new VM waits for the delete of the old VM, because only one VM can have the disk. Your checkout, your home and the Docker data are as they were, and the shell's line says "the VM of this dev environment was lost (<why> at <time>) and did not come back. This new VM has its data disk: ...". What you changed outside the data disk on the old VM (for example, a package that you installed in `/usr`) is gone. The attach command then names the new VM. A VM that is lost 4 times in a row before its shell is ready ends the dev environment.

**What stays after the end.** The wrapper saves the work that you did not commit, also in each submodule, to the Run's WIP ref `refs/agent-wip/<run id>`, with the reason "dev environment ended". The save's parent is your HEAD, so your commits that are not pushed are in it too. The wrapper does not push your branch: push your commits before the end. Then the Dispatcher deletes the VM. Its data disk stays, with the checkout, your home and the Docker data (the database state of the dev stack too), for the next dev environment of the same Project, branch and region. The running stack stops: the wrapper stops each container with `docker stop`, which sends SIGTERM and, after 5 seconds, SIGKILL. So a store that writes its data when it stops, such as Redis with its default settings, keeps it on the data disk. The wrapper does the same when the VM goes. The WIP ref stays for 30 days after the last activity of the Run. Then the Dispatcher closes the Run and deletes its WIP ref: get your work from it before that time.

**The next dev environment keeps your checkout.** The next dev environment of the same Project, branch and region gets the data disk that your last one used. When you start it right after a stop, it waits until the VM of the stopped one is deleted, and then gets its disk. The wrapper finds the checkout of an earlier Run on it, and keeps it as you left it: its branch, your commits that are not pushed, the changes that you did not commit and the files that git ignores. It does not clone, does not restore a save and does not pull the base branch: pull it yourself when you need its new commits. It marks the checkout with the new Run, and runs the setup command as usual. Your home and the Docker data are also as you left them. A dev environment does not get the Factory memory, so the wrapper does not write `~/factory-memory`: a file that you keep there stays. The shell shows one line before your login shell starts:

```text
SolidTrace: your checkout, home and Docker data from <run id> are on this VM as you left them.
```

A checkout that is not complete (for example, a clone that the VM's loss stopped) is cloned again. A checkout with no mark of a Run (for example, one that you cloned again by hand) moves to `<checkout>.unmarked-<UTC time>` next to it, with your work in it, and the wrapper clones again. The shell's line says so. When that clone fails, the dev environment ends, and its reason names the folder.

**A new data disk restores the last save.** A dev environment gets a new data disk when you have none of the same Project, branch and region (the first one, or after the delete of the last one), when your other dev environment of the same Project, branch and region runs at the same time and has the disk that was used last (it does not get an older disk of the same Project, branch and region), and with `--fresh`. On a new data disk, the wrapper clones the repository and restores the newest save that exists of your dev environments of the same Project and branch: of the one that ended last and has a save in its WIP ref. A dev environment that made no save does not hide the save of an earlier one: one in which you changed nothing, one whose save at the end failed with no checkpoint, and one whose VM went with no notice before its first checkpoint. A stop ends a dev environment at once, but its wrapper still saves the work at the end. When you start the next dev environment of the branch at once, it stays queued, "waiting for the save of <run id>", until that save is done, for at most 5 minutes. Then it restores the saves that exist. A dev environment of another person, Project or branch does not count, and neither does a closed one. A dev environment with no `--branch` is of the branch that it cloned: the Project's default base branch, else the repository's default branch. The checkout is then as you left it: your branch at the HEAD of the save, with your commits that were not pushed, and the changes that you did not commit in the working tree, not staged, in each submodule too. The files that git ignores, your home and the Docker data are not in a save: they stay on the old data disk. The shell shows one line before your login shell starts:

```text
SolidTrace: restored the work that was not committed from <run id> (<time of the save>)
```

When the branch has commits that came after the save, the wrapper merges the save onto them with a 3-way merge. The base of the merge is the commit that the branch and the save have in common. When the merge has no conflict, the work comes back on top of the new commits: your branch is at the branch's new HEAD, and the saved work is in the working tree, not committed. Your commits that the branch does not have are changes that are not committed too. The shell's line then ends with ", on top of <branch> at <commit>: <branch> has commits that came after the save". When the branch also moved a submodule to a new commit, the save of that submodule merges onto the new commit in the same way, so the branch's move of the submodule stays. When it does not merge, the submodule stays at the branch's new commit, its save is in the WIP ref with `-kept` at its end in the submodule's own repository, and the shell's line says so. When the merge has a conflict, or git cannot do it (for example, the branch was rewritten and has no commit in common with the save), the branch's commits win: the checkout is the branch as it is now, and the shell says "did not restore the work that was not committed from <run id>", with where the save is: `refs/factory/saved-work` in the checkout, and the WIP ref of the new Run with `-kept` at its end on the remote. Look at it with `git diff HEAD refs/factory/saved-work`, and take what you need. A task Run does not merge: after a lost machine or a take-over, a person's push wins over the save. When the save at the end of the last dev environment failed, or its VM went with no notice, the restore uses its last checkpoint. With no checkpoint either, the restore uses the save before it. In both cases, the shell's line starts with "the save at the end of <run id> failed, or was not made:", and then names the save that came back. With no save at all, the shell says that the save at the end failed. When you changed nothing, there is no save and no line. The new dev environment saves to its own WIP ref, so its save at its end has the restored work too. With `--fresh`, nothing is restored. A dev environment that keeps the checkout of an earlier Run saves it to its own WIP ref in the same way.

A dev environment restores only a save that the wrapper of a dev environment made. Before the wrapper pushes a save, of the checkout or of a submodule, it records the save's commit in the Dispatcher, and the restore takes a WIP ref only when its commit is a recorded one. Reason: the agent of a task Run has the forge token, so it can push a commit of its choice to the WIP ref of any Run, and the dev VM runs the setup command after the restore. When the WIP ref has a commit that is not recorded, the restore uses the save before it, as for a save that failed, and the shell's line starts with "did not restore the work of <run id>: its work-in-progress ref has a commit that its dev environment did not save, so it does not come back". When a submodule's WIP ref has such a commit, that submodule is not restored, and the line names it. When the wrapper cannot record a save, it does not push it: the WIP ref keeps the save before.

**The data disk.** Each dev environment has a data disk: a persistent disk with the checkout, your home and the Docker data. The VM boots from a new boot disk of the agent image, so each new image reaches each dev environment, and mounts the data disk read-write. The Dispatcher keeps one data disk for each person, Project, base branch and machine kind (a disk is in one region). A data disk that no VM has is free. The Dispatcher deletes a free data disk 30 days after its last use (the operator can change this), and a dev environment that gets it before then keeps it. A disk is in one zone, and a VM of a used disk can start only in that zone: when that zone has no Spot capacity, the dev environment waits for it (see the reason above). The Run page and `get_run` show the data disk: its name, the Run that made it, whether this Run made it or took it from an earlier Run, and, while it is free, when the Dispatcher deletes it. `solidtrace env list` gives its name.

**Your logins stay on the data disk.** Your home is on the data disk, so a login that you make in your home with a CLI (such as `gh auth login`) stays there until the disk's delete. Your `claude` sign-in (`/login`) is in `~/.claude`, on the data disk too. The wrapper keeps your Personal Bitbucket token in memory, not on the disk. Only the wrapper's credential helper gets the Personal Bitbucket token: the shell gives that helper to git in its environment, which git reads after your files. A credential helper of yours, such as `helper = store`, does not get the token, and still works for other hosts. Your `~/.gitconfig` stays as you left it: the wrapper writes its own git settings to `~/.gitconfig.factory`, and adds one include of that file at the start of `~/.gitconfig`. Log out of each CLI when you do not need it, or use a token that expires.

## Try the factory with mock data

To see the factory work with no Claude account, no forge and no Nomad, run the demo on the dev box, with the dev stack up (`bin/dev`):

```bash
bin/factory-demo up
```

The command starts the real Dispatcher and the real wrapper, with fakes for the agent (a scripted Claude Code), the forge and the machines. It connects them to your running Console and EventStore, then starts six Runs. It prints the Console links to open: the **Runs** list and the Project's **Factory** section. Sign in as `admin@solidtrace.local` (the default; give another Admin with `--admin`).

The six Runs:

- Done, with a PR, two checks that passed and one file in its Run artifacts. The demo merges its PR on the fake forge, so the Run closes with the reason `pr_merged`, and the starter **Factory** Dashboard draws its Charts from that one closed event.
- Done, with no Run artifacts (a check failed).
- Needs a person, with a question.
- Failed (the agent's harness exited in the middle of a turn).
- Stopped by the demo while it runs.
- A Run that works until you press its **Stop** button on the Run page.

Each Run has its Agent session, which opens from the Run page.

The demo changes these settings: it turns on Agent sessions when they are off (with a captured repository, `factory-demo.example/demo/*`), sets Settings → Instance's Console URL and the Organization's Dispatcher URL, and makes two API tokens (the Dispatcher's and an Admin's). Press Ctrl-C, or run `bin/factory-demo down` in another terminal, to stop the Dispatcher and the wrappers and to put back the URLs and delete the tokens. A Run that still works is stopped first. The Runs are in the demo's Dispatcher, so they go when the demo stops: look at them while it runs. Their Agent sessions and run events stay in SolidTrace. A second `bin/factory-demo up` starts six new Runs. If a demo died with no clean-up, the next `up` or `down` puts its settings back.

Options (after `up` or `down`): `--console-url` (default `http://localhost:4001`), `--ingest-url` (`http://localhost:4000`), `--org`, `--project` and `--admin`. The demo starts no Console and no EventStore.

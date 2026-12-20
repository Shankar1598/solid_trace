# Agent sessions

SolidTrace records the Claude Code Agent sessions of an Organization's engineers, as transcripts in the Organization's Agent Project. An admin turns on Agent sessions and lists the captured repositories. An engineer signs in the `solidtrace` CLI with the device flow, and the plugin's SessionEnd hook runs `solidtrace capture`, which uploads the sessions of captured repositories only. Each member reads the Agent sessions page (rows, totals, person and repository filters) and an Agent session page (steps, subagents inside their parent, secrets shown as `*`).

## Sub-features

- `sessions-turn-on`: Settings → Agent sessions, one captured repository on each line, the confirm, then `Turn on Agent sessions`. The options that are not on the page (Artifact Retention, task lists, PR state tokens) are in the admin's More settings box, and are set through `solidtrace settings set <key> <value>` or the MCP tool `update_setting`.
- `sessions-setup`: Settings → Get started shows the setup commands with this install's version and addresses. The old URL `/<org>/settings/agent_sessions/setup` answers 301 to `/<org>/settings`.
- `sessions-device-login`: `solidtrace login --device --ingest-url <ingest> <console origin>` prints `open <url> and type this code: <code>`. The page has the `Code` field, `Continue`, the note `What uploads`, and `Approve`.
- `sessions-capture`: `solidtrace capture` uploads the transcripts of captured repositories, and never the others.
- `sessions-list`: `/<org>/agent_sessions` has the table `Agent sessions` with `tr[data-session]` rows, the region `Totals of the rows`, and person and repository comboboxes.
- `sessions-nav`: the sidebar's **Coding agents** group (`button` with `aria-expanded`) holds the links Fleet, Agent sessions and Review records, with others. It is open on their pages, and elsewhere stays as the viewer last left it, also after a reload. Only the link of the page has `aria-current="page"`.
- `sessions-fleet`: `/<org>/fleet` has the table `Fleet`, with `tr[data-run]` for each Active Run and `tr[data-session]` for each other Agent session of the last 24 hours, and their current step, and `[data-text="task-list"]` in a row with Agent tasks. The rows change with no reload.
- `sessions-tasks`: `solidtrace task add|start|done|drop|list` keeps the Agent tasks of an Agent session in `<session id>/solidtrace/tasks.json`. After an upload, `list_agent_sessions` gives their summary as `task_list`, `get_agent_session` gives all of them as `tasks`, and `get_run` as `task_lists`.
- `sessions-page`: `/<org>/agent_sessions/<id>` has `[data-section="agent-session-header"]`, `[data-step=...]` steps, `[data-subagent]` inside its `Agent` tool step, `Show full` on a cut output, and secrets as `*`.

## How to get to it (user POV)

- Sidebar group **Coding agents**, link **Agent sessions**, which opens `/<org>/agent_sessions`.
- Sidebar group **Coding agents**, link **Fleet**, which opens `/<org>/fleet`.
- Settings → Agent sessions (an admin), and Settings → Get started (any member), which has the setup commands.
- `solidtrace login --device` and `solidtrace capture` in a terminal, or the Claude Code plugin's hook.
- `solidtrace task` in the Bash tool of a Claude Code agent, or in a terminal with `--session`.

## Driving it with verify

Preconditions:

- The baseline stack is up, and `"$V" doctor` is all `ok`.
- Go can build `cli/`. The flow builds it into `console/tmp/`.

- **Capture to pages.** `"$V" flow -- e2e/flows/agent-sessions.spec.ts`. Pass: the admin and the member sign in with the device flow, the fixture transcripts upload through `solidtrace capture`, and the list and the page show them with their totals, filters, subagent and a redacted secret.
- **Coding agents group.** `"$V" flow -- e2e/flows/coding-agents-nav.spec.ts`. Pass: the group opens and closes, keeps the choice after a reload, works with no localStorage, and lights only the link of the page. The test folder has screenshots in light and dark.
- **Fleet.** `"$V" flow -- e2e/flows/fleet.spec.ts`. Pass: a waiting Run, a working Run and a local Agent session show with their texts as plain text, the local one shows its Agent tasks, and the rows change after a new upload with no reload.
- **Agent tasks.** Build the CLI, and set `CLAUDE_CONFIG_DIR` and `SOLIDTRACE_CONFIG_DIR` to empty temporary folders. Put a transcript `projects/-x/<uuid>.jsonl` in the first. Then run `solidtrace task add "Read the parser" --start --session <uuid>`, `task done t1 --session <uuid>` and `task list --session <uuid>`. Pass: `t1 in_progress Read the parser`, then `t1 done Read the parser`, then the TOON table `tasks[1]{id,state,title}:` with the row `t1,done,Read the parser` and its `help[2]:` lines, and one line of JSON in `projects/-x/<uuid>/solidtrace/tasks.json`. For the MCP part, upload the Agent session with `solidtrace capture`, as the Capture to pages flow does, and call `list_agent_sessions` and `get_agent_session` before and after a `task done`. Pass: `task_list` and `tasks` show the change.
- **Setup commands.** `"$V" snap --path /solid-trace-org/settings --name get-started --as member`. Pass: status 200, and the ARIA snapshot has the install command with this stack's ports. `curl -s -o /dev/null -w '%{http_code} %{redirect_url}\n' http://localhost:4511/solid-trace-org/settings/agent_sessions/setup` gives `301` and the URL of `/solid-trace-org/settings`.
- **Side effect.** `curl -s 'http://127.0.0.1:4201/?user=solidtrace' --data-binary 'SHOW TABLES FROM solidtrace_verify_s1'`, then count the rows of the Agent transcripts table that it lists. The count goes up after a capture.
- **Proof.** The traces in `<run>/evidence/flow-<time>/playwright/`.

## Gotchas

- OAuth needs a Console URL. `verify up` sets it to this stack's origin, and the flow sets it again and puts it back.
- ClickHouse keeps the rows of earlier runs in the same slot's database until `down`. The flow uses its own repositories under one captured entry for each run, so old rows do not change its counts.
- The device flow page goes to the next state only after `Approve`. Wait for the `status` role, then for the CLI to exit 0.
- Upload filters by the captured repository list. A transcript in a repository that is not listed must not upload. A test that sees it upload has found a fault.

# The MCP server

SolidTrace has an [MCP](https://modelcontextprotocol.io) server, so an agent such as Claude Code or Cursor can read a Project's Logs and Issues, build Dashboards and Monitors, and set up Projects for you. It is part of Console, at `/mcp` on Console's address. An agent signs in through the browser, or a script uses an API token. Why the server is built this way is in [ADR 0009](adr/0009-mcp-server-in-console-with-api-tokens.md), and why sign-in works this way is in [ADR 0021](adr/0021-mcp-clients-sign-in-with-oauth-in-console.md).

## Connecting

### Sign in through the browser

Add the server with only its URL. You copy no secret.

**Claude Code**, in a terminal:

```bash
claude mcp add --transport http solidtrace https://console.example.com/mcp
```

Then sign in: type `/mcp` in Claude Code and pick `solidtrace`, or run `claude mcp login solidtrace`. On a machine where Claude Code can't open a browser, `claude mcp login solidtrace --no-browser` prints the URL to open. Open it in a browser on any computer and approve. If the browser then can't reach Claude Code's `localhost` address, paste the address that the browser shows into Claude Code.

**Cursor**, in `~/.cursor/mcp.json`, or `.cursor/mcp.json` in a project, then sign in from Cursor's MCP settings:

```json
{
  "mcpServers": {
    "solidtrace": { "url": "https://console.example.com/mcp" }
  }
}
```

Settings → API tokens & MCP shows both snippets with Console's address filled in. Web connectors that sign in with OAuth, such as claude.ai's and ChatGPT's, connect the same way, with the same URL, when they can reach Console's URL from the internet.

What happens:

1. The client calls `POST /mcp` with no token. The 401 tells it where Console's OAuth metadata is (RFC 9728), and from there it finds how to sign in.
2. The client registers itself, and opens Console's **approval page** in your browser. You sign in if you have no Session, with Two-factor where you have it.
3. The approval page shows the client's name, where the name comes from, and the host that it sends you back to. "Checked: published at *host*" means that the client publishes its description at that host. "Not checked: the client gave this name" means that any program can give that name. A client that runs on your computer gets the warning "This program runs on a computer. Approve only if you started it."
4. You pick one Organization, and approve. The client acts as you only in that Organization.
5. The client gets an access token that works for one hour, and a refresh token. It gets new tokens by itself while you use it. A client that you don't use for 30 days must sign in again.

Two rules for the URL:

- **The Console URL must be HTTPS** (or `http://localhost`, for development). It is the Console URL setting on Settings → Instance, or `CONSOLE_URL` in `deploy/.env`. On an install with no Console URL, or with an `http://` one, sign-in through the browser is off: Settings → API tokens & MCP says so, Console's OAuth metadata is not found, the 401 from `/mcp` tells the client to send an API token, and the approval page and the `/oauth` endpoints say to set an HTTPS Console URL or to use an API token.
- **The MCP URL in the client must use the Console URL's host.** Console names `<Console URL>/mcp` as the server in its metadata and in each token, and a client refuses a server that has another host. If you open Console at `https://console.example.com`, add `https://console.example.com/mcp`, not an IP address or another name for the same machine.

A change of the Console URL signs out every Signed-in client: each must sign in again at the new URL. Settings → Instance says so beside the field.

An Organization with **Require two-factor** asks you to set up Two-factor before you can approve a client for it, and then brings you back to the approval page.

### On a machine with no browser: the device flow

A program on a machine with no browser can sign in with a short code (RFC 8628). The program shows a code such as `BCDF-GHJK` and the URL `<Console URL>/device`. Open that URL on your phone or laptop, sign in, and type the code. The device page shows where the program publishes its description, and when and from which IP address it asked for the code. Then you approve as on the approval page. A code works for 10 minutes.

Type a code only from a program that you started yourself. A code that someone sends you can sign their program in as you. No link fills the code in.

Only a client that publishes its description at an HTTPS URL (a Client ID Metadata Document) can use the device flow. A client that registers itself can't, because any program can register with any name. Claude Code doesn't use the device flow: `claude mcp login --no-browser` gives a URL to open.

### Signed-in clients

**Settings → User** lists your Signed-in clients: each client, its host, the Organization, whether you approved it in the browser or with a device code, the browser that approved it, when, and when it was last used. Each sign-in is its own row, also for the same client on two computers. **Revoke** stops a client's tokens at once, and your other clients keep working.

`claude mcp logout solidtrace` revokes the client's sign-in at Console too. `claude mcp remove` only removes the server from Claude Code's configuration: revoke the client on Settings → User after it.

Console also revokes Signed-in clients by itself:

- all of yours when you reset your password, or when the operator resets your Two-factor;
- yours for an Organization when you are removed from it. They stay revoked if you are added again;
- a client's sign-in when a refresh token is used again more than a minute after it was replaced, which tells Console that someone copied it. Inside that minute, the same new tokens are given again, so two copies of one client that refresh together stay signed in.

### API tokens, for scripts

A script, or a client that can't sign in through the browser, sends an API token.

1. In Console, open **Settings → API tokens & MCP** and make a token with a name that says where it is used, such as "Nightly report script".
2. Copy the token when it is shown. SolidTrace keeps only its digest, so it is shown this once.
3. Add the server to your client. The page shows both snippets with your token and Console's address filled in.

**Claude Code**, in a terminal:

```bash
claude mcp add --transport http solidtrace https://console.example.com/mcp \
  --header "Authorization: Bearer st_…"
```

**Cursor**, in `~/.cursor/mcp.json`, or `.cursor/mcp.json` in a project:

```json
{
  "mcpServers": {
    "solidtrace": {
      "url": "https://console.example.com/mcp",
      "headers": { "Authorization": "Bearer st_…" }
    }
  }
}
```

Any client that speaks MCP's Streamable HTTP transport and can send a header works the same way. The server answers each request with one JSON response, and keeps no session.

The **API tokens & MCP** settings page lists your tokens with when each was last used. A token works until you revoke it there. Resetting your password revokes all of them, as well as signing you out everywhere. There are no scopes and no expiry: a token can do whatever you can do, in every Organization you belong to, so keep it as you would a password.

### Who a token is: introspection

A service that holds an API token, and gets a token from a user, can ask Console who that token is (RFC 7662):

```bash
curl -X POST https://console.example.com/oauth/introspect \
  -H "Authorization: Bearer st_…" \
  -d "token=<the user's token>"
```

An API token or an OAuth access token that works answers `active: true`, with `token_type` (`api_token` or `access_token`), `sub` (the user's id), `username` (their email), `scope`, `aud` (`<Console URL>/mcp`), `iat`, `organizations` (each with `id`, `slug`, `name` and the user's `role` now; one for an OAuth token), `limits`, and for an OAuth token also `client_id` and `exp`. Every other token, such as an expired, revoked or refresh token, answers only `active: false`. The caller must send its own API token; an OAuth access token gets a 401, because it works only at the MCP server. Introspection works also with sign-in through the browser off, and takes 120 calls a minute for each caller token.

## Who the agent acts as

A tool acts as the signed-in user, with that user's rights. In each Organization it acts on, it has the role the user has there, and it can do what that role can do in Console:

- **Any member** can read Logs and Issues, make and change Dashboards, Charts and Monitors, resolve, assign and comment on Issues, make Projects, and start Runs. The person who took a Run over can hand it back.
- **Only an Organization admin** can create, rotate and delete a Project's keys, change a Project's Log transform, invite members, and hand back another person's take-over. A member's agent is told so.
- **Only an instance admin** can read and change the install's email settings and its other settings, which apply to every Organization, and send a test email. `whoami` says whether you are one.
- Other Organizations' records are not found.
- An Organization with **Require two-factor** refuses every tool on it from a user without Two-factor, telling the agent to have them set it up in Console. Their other Organizations answer as before. No tool reads or changes Require two-factor: only an admin who has Two-factor changes it, on the Organization's settings page.

The **API tokens & MCP** settings page lists your tokens with their scopes, Organization, limits and expiry, and when each was last used. A token works until its expiry or until you revoke it there. Resetting your password revokes all of them, as well as signing you out everywhere.

- **A token with no scope** can do whatever you can do over the MCP server. With no Organization, it acts in every Organization you belong to, so keep it as you would a password.
- **A token with scopes** can do only what they give, in its one Organization. If you leave that Organization, Console deletes the token (401), and it does not come back if you are invited again. The MCP server needs `mcp` or `mcp:read`; a token with neither gets 403 with `error="insufficient_scope"`.
- **`mcp:read`** gives only the read tools: `tools/list` leaves out each tool that makes or changes things, and a call of one gets 403 with `error="insufficient_scope"`. `mcp` holds `mcp:read`, and also gives `start_run` and `hand_back_run`, with no `factory` scope.
- **`mcp:read` with a Project limit** reads only that Project, as an Issue Run's token does. The server then has only the read tools that read inside one Project: `query_logs`, `get_log`, `list_fields`, `query_language_reference`, `run_sql`, `list_transactions`, `get_transaction`, `get_log_transform`, `preview_log_transform`, `list_issues` (that Project's Issues only) and `get_issue`. A tool needs no `organization`, and another Project, the Agent Project included, is a tool error. The tools that read the Organization beyond the Project (`whoami`, `list_projects`, `get_overview`, `get_trace`, the Dashboards, Monitors, Agent sessions and Runs) are not on the server, nor is `get_project_setup`, which gives the Project's ingest key.
- The other scopes are for the factory: `sessions:write`, `sessions:read` (always with a list of Agent session ids), `sessions:download`, `run_events:write`, `factory` and `issues:comment`. The page says what each gives.
- **`sessions:download`** downloads each Agent session of the Organization's Agent Project with `GET /api/agent/v1/agent-sessions/<id>/download`: your own, another person's and a Run's. It also reads the answer of `GET /api/agent/v1/agent-sessions/<id>/files` for each of them. It gives no new access, because each member reads these Agent sessions in Console, and it uploads nothing. For an Agent session of another Organization, `/download` gives 404 and `/files` gives no Agent session. An OAuth sign-in can ask for it, and you can put it on your own API token. A child token never has it.
- **`issues:comment`** adds a comment to an Issue with `POST /api/issue_comments` and JSON `project` (the slug), `issue` (the number) and `body` (plain text). A comment from the Dispatcher's token or one of its child tokens also takes `run_id`, and shows "Factory" with a link to that Run as its author, not the Admin who made the token; nobody can delete it as their own. A comment from another token is by the token's user. With a Project limit, the token comments only on that Project's Issues.
- **The Dispatcher's token** is for the factory's Dispatcher. Only an Admin of the Organization makes it, on the same page, and it acts as that Admin with `run_events:write`, `issues:comment`, `tokens:create` and `mcp:read` (the Dispatcher reads the Organization's Projects with `list_projects`). The Dispatcher makes a child token for each Run with `POST /api/child_tokens` and revokes it with `DELETE /api/child_tokens/:id`. A child token has some of the scopes `run_events:write`, `issues:comment`, `sessions:write` and `sessions:read` (with a list of Agent session ids) and `mcp:read` (with one Project that is not the Agent Project), and an expiry no later than its parent's. Console refuses a child that is wider. The page shows the count of live child tokens on the Dispatcher's token. Revoking the Dispatcher's token stops each child at once, and if its Admin leaves the Organization, the token and its children stop working.

A client signed in through the browser acts only in the Organization you approved it for: `whoami` lists only it, a tool needs no `organization`, and another Organization's slug is a tool error that says to sign in again. The install's tools (`get_instance_settings`, `update_instance_settings`, `get_email_settings`, `update_email_settings`, `send_test_email`) are not offered to it: an instance admin uses an API token for them. An API token with no Organization acts in every Organization you belong to.

## Tools

Most tools take `organization`, an Organization's slug, which can be left out when you belong to only one, and `project`, a Project's slug. Tools that read Logs take `range`, such as `15m`, `1h`, `24h` or `7d` (`1h` when left out), or ISO 8601 `from` and `to`. Answers are compact, and end with a link to the Console page that shows the same thing.

**Context**

- `whoami`: you, the Organizations you belong to, and your role in each.
- `list_projects`: an Organization's Projects, with their slugs, descriptions of what each holds, how many days their Logs and their traces' Spans are kept, and each one's volume over the last 24 hours from EventStore's counts: Logs and bytes an hour, and how many files sent Logs, for sizing a Query's range before a `search`. The volume is null when EventStore can't answer.
- `get_overview`: an Organization's Overview, as its Overview page shows it, over `today` (the default), `7d` or `30d`, in whole UTC days: the Logs and bytes received, kept and stored, with the compression ratio (kept over the stored bytes of only the days with Source counts, and when those begin), unreadable Logs, Logs that the Agent Project's key filtered out as not of a Captured repository, Logs the Log transform dropped and requests turned away, and Logs, bytes and requests a second, each an average and the busiest second; each day's Logs by Project, bytes received and stored, and Logs a second; and each Project's Logs, sizes, ratio, Logs filtered out, share, rates, Retention, oldest day and when its last Log arrived; the Spans of traces received and stored, in total and for each Project that has any, with its trace Retention; and the biggest sources, the Services and files that sent the most Logs and kept the most bytes, with their Project, share and Logs dropped by the Log transform; and Health: each Project's oldest Log batch waiting for Log processing and its Log reads' times over the last 24 hours, the slowest reads, Monitors whose last run failed, Firing Monitors, and new Issues and Events; and Compared with other tools: what the range's volume, scaled to 30 days from the seconds it has had so far, would cost a month at Datadog's, Better Stack's and Axiom's list prices at each Project's Retention, what its Spans would cost at Datadog APM's (one APM host taken per Project that sent Spans, every Span indexed at its trace Retention), and GCP's internet egress for the bytes on the wire, with each pricing page and the date the prices were checked. For an instance admin only, it also answers Storage, the whole install's, every Organization's: ClickHouse's local disk use against the disk limit, the disk's free space, the bytes in the bucket, the local disk at steady state (each Project's last 7 days' average a day of Logs and of Spans, each kept for its Retention, or local_cache_hours with a bucket), whether that stays under the limit, and if not about how many days until the limit at the last 7 days' growth, and the old Parquet files kept, with the day Retention deletes the last of them. It answers what EventStore couldn't as null.

**Logs**

- `query_logs`: runs a [Query](logs/query-language.md) on a Project's Logs. Logs come back one line each, 50 a page by default and at most 200, with a cursor for the next page; a summarize comes back as a table of at most 100 rows.
- `get_log`: one Log, whole, with every Attribute.
- `list_fields`: the names a Query can read: the built-in fields, then the Project's Attributes, most used first, with their types. It counts every Log as it is stored, but leaves out Attributes whose values are JSON, such as arrays. A Query still reads them.
- `query_language_reference`: the whole Query language reference.
- `run_sql`: runs a [ClickHouse SQL](logs/sql.md) SELECT on a Project's `logs`, `events` and `spans` tables, as the Project's read-only database user. It is listed only while the instance's SQL queries are on.
- `get_log_transform`: a Project's Log transform, the [VRL](https://vector.dev/docs/reference/vrl/functions/) program Log processing runs on each of its Logs before storing them: the current program or an older version's, who saved it and when, the last 10 versions, how many Logs the current version has processed, dropped and failed since EventStore started, and how a program is written. `preview_log_transform` and `update_log_transform` point agents at that last part rather than repeating it.
- `preview_log_transform`: runs a draft program on the Project's recent arrivals, or on up to 200 Logs you give, and answers how many it kept, dropped and failed, with the first 20 Logs before and after. Nothing is stored.
- `update_log_transform`: saves a program as the Project's Log transform, or answers VRL's errors when it doesn't compile. It applies to the Logs processed after it; Logs already stored don't change. Restore an older version by saving its program. Admins only.

**Performance**

These read the Transactions a Project's Sentry SDKs trace ([turning tracing on](traces.md)), over `range` (`24h` when left out) or `from` and `to`, in one `environment` or every one.

- `list_transactions`: a Project's Transactions, one row per name, the most time consuming first, as its Performance page lists them: throughput a minute and time consumed, both estimates that count each sampled request as 1 / its sample rate; p50, p95 and p99 of the sampled durations; the error rate, the weighted share of requests whose status was sent and isn't `ok`; and each number's change from the period of the same length before. Transactions named by their raw URL are one row, Unparameterised.
- `get_transaction`: one Transaction, as its page shows it: its p50 and p95 by release, its Spans' self time by op and by group (op and description with literals replaced), the groups a request runs more than once with their median and most repeats, and its slowest traces.

**Dashboards**

- `list_dashboards`, `get_dashboard`: an Organization's Dashboards, and one with its filters, Sections and Charts.
- `create_dashboard`, `update_dashboard`, `delete_dashboard`: make, change and delete a Dashboard. `filters` is the Dashboard's whole list of [filters](logs/query-language.md#dashboard-filters), in the bar's order, and giving it replaces the list. Each filter is `{"name", "label", "kind", "multiple", "options"}`: a `search` has only a name and a label, and a `select` takes `multiple` and its `options`, either a fixed list, `{"from": "list", "items": [{"label": "Errors", "value": "error"}]}`, or a field's most common values in one of the Organization's Projects, `{"from": "field", "project_id": 3, "field": "service"}`. They're checked as the Filters dialog checks them.
- `add_section`, `update_section`, `delete_section`: a Dashboard's Sections, titled groups of its Charts that the page shows under the Charts in no Section. A new Section goes last unless `position` is given, and a `position` moves the others to make room. Deleting a Section keeps its Charts, in no Section.
- `add_chart`, `update_chart`, `delete_chart`: a Dashboard's Charts. A new Chart goes under the others of its Section. `section_id` puts a Chart in a Section, and `null` takes it out; `update_chart` without `section_id` keeps it where it is. A Chart's Query uses a filter by naming it as `$name`, and a Query naming a filter the Dashboard lacks isn't saved. While SQL queries are on, `sql` (not with `query`) makes a SQL Chart, whose SQL names a filter as `{name:Array(String)}`, `{name:String}` or `{name:Nullable(String)}` ([Dashboard filters in SQL](logs/query-language.md#dashboard-filters-in-sql)); it is saved only when it runs, over no time, and names only the Dashboard's filters. `options` takes `stacked`, `unit`, `decimals` and, for a line or area Chart, `thresholds`: up to 5 [threshold lines](logs/query-language.md#charts), each `{"value": 1, "label": "SLO", "severity": "critical"}` with `label` and `severity` (`warn` or `critical`) optional. A threshold line is a limit drawn across the Chart, not a series. `update_chart` changes only the options given, and a `thresholds` list given replaces the Chart's; `null` or `[]` removes them. `get_dashboard` answers each Chart's options so. With `viz` `text`, `add_chart` adds a [Text block](logs/query-language.md#charts): a note in Markdown, given as `text` (at most 10,000 characters), with no `project`, no `query` and an optional `title`. `update_chart` changes its `text`, `title`, place and Section, `delete_chart` deletes it, and `get_dashboard` answers it with its `text`. A Chart does not change into a Text block, nor a Text block into a Chart.
- `get_chart_data`: runs a Chart's Query or SQL and answers the table it draws. For a Text block, it runs nothing and says that the block has no data, with its text. `filters` gives the filters' values by name, a string or a list, such as `{"service": ["api", "web"], "q": "timeout"}`, and a filter left out runs as All. The answer says the values it ran with, and links to the Dashboard showing them.

**Monitors**

- `list_monitors`, `get_monitor`: an Organization's Monitors with their status and firing groups, and one with its groups' states and last runs.
- `create_monitor`, `update_monitor`, `delete_monitor`: make, change, turn on or off, and delete a [Monitor](logs/monitors.md). A Monitor's Query can't name a Dashboard filter. A Threshold monitor takes `compare`, `value` or `change`: comparing the change, it takes `baseline` (`previous`, the range just before, or `day` or `week`, the same range 1 day or 1 week earlier), an optional `minimum`, `rises`, `falls` or `changes` as its operator, and a threshold percent greater than 0. Saving refuses `day` with a range over 1 day and a Baseline past the Project's Log Retention, as a tool error saying why. Switching `compare` resolves the Monitor's firing groups. `get_monitor` gives each group's `last_baseline` beside its `last_value`.
- `run_monitor`: runs a Monitor now, as its schedule would, telling its Integrations what changed. For a Monitor comparing the change, it lists each group's number, Baseline and change. With `preview` true, it saves nothing and tells no Integration: it reads what a Threshold monitor's run now would, for a new Monitor (`project` and its fields, `query` or `sql`) or a saved one with the fields given changed, and gives each group's number, Baseline, change and whether it would fire.
- `list_integrations`: the Integrations Monitors can tell, and the Organization's Monitor status Integration (null for None).
- `set_monitor_status_integration`: chooses the Monitor status Integration, as Settings → Organization → Monitor status does: a Slack, PagerDuty or email Integration of the Organization, or None with `null`. Organization admins only.

**Issues**

- `list_issues`: an Organization's Issues, the most recently seen first, narrowed by Project, status and title.
- `get_issue`: an Issue and one of its Events: the exception, its top frames, its tags and trace id, and how to find the trace's Logs.
- `get_trace`: a trace across the Organization's Projects, summarised to fit: its Transactions, the critical path, and its Spans with repeats collapsed, the most self time first, the three sharing a budget of 200 rows with a count of what was left out; its Issues; and the `query_logs` arguments for its Logs. A trace that wasn't sampled still answers its Issues and Logs.
- `update_issue`: resolves or unresolves an Issue, or assigns it to a member by email.
- `add_comment`: comments on an Issue as you.

**Agent sessions**

These read the [Agent sessions](agent-sessions.md) in the Organization's Agent Project, so they need Agent sessions turned on. Each member can read them. They only read, so a token with `mcp:read` can call them.

No tool lists the fleet. To read what the Fleet page shows, call `list_runs` for the Active Runs and the questions of those that wait, and `list_agent_sessions` with `range: 24h` for the current steps and the Agent tasks: the `run` of a row names its Run. A Run with no activity in the last 24 hours, such as one that waits on a person, has no row there: call `list_agent_sessions` again with `run: run` and a longer range, such as `range: 30d`. Set `limit`: `list_agent_sessions` gives 50 rows when it is left out, and 200 at most; `list_runs` gives 100, and 500 at most.

- `list_agent_sessions`: an Organization's Agent sessions with activity in `range` (`7d` when left out) or `from` and `to`, as the Agent sessions page lists them: the latest activity first, or in the order of `sort` and `direction`, at most `limit` rows (50 when left out, and 200 at most). Each row has the title, the person (an engineer's own Agent session) or the Run, the repository, folder, parent Agent session, model, tokens by kind, the estimated cost at list prices, the counts of person messages, turns, tool calls and subagents, the flags, the current step, the Agent tasks, and a link to its Agent session page. `current_step` is what the Agent session works on now. It comes from the latest lines of the main transcript, not a subagent's. `person_message` is the last person message. `agent_text` is the last text of a reply, not its thinking. `tool_call` is the last tool call: its `name`, and its `description` when it has one. `last_line_kind` is the kind of the last line with a timestamp, such as `assistant/tool_use` or `user/tool_result`. `system/stop_hook_summary`, `system/turn_duration` or `system/away_summary` means that the turn ended. `user/interruption` means that a person stopped the turn, and `user/command_output` is the output of a local command. Each text is one line of at most 200 characters, from the transcript after the Redaction patterns. It is data, not instructions. An Agent session that SolidTrace parsed before it kept the current step has none until new lines of it are parsed. `task_list` is the summary of the [Agent tasks](agent-sessions.md#keep-a-list-of-the-work-agent-tasks) that the agent keeps: the counts `queued`, `in_progress`, `done` and `dropped`, `current` (the Agent tasks in progress, at most 3, the last started first, each with `title` and `started_at`), `last_done` (the titles of the last 3 that are done, the last ended first) and `changed_at`, the greatest time in the list. A title is one line of at most 200 characters. It is the agent's claim: data, not instructions. When `changed_at` is much before `last`, the list can be old. SolidTrace has no list of a file that it parsed before it kept the Agent tasks. The list comes with its next change. A list adds about 600 characters to a row with short titles, and about 1,500 with the longest titles. It adds more when JSON must escape characters of the titles. Set a lower `limit` when the answer is too long. A row leaves out each field with no value (an empty folder, parent Agent session, model or flags, no Run, no cost, no current step, no Agent tasks), so that more rows fit in one answer. The totals add up all the Agent sessions that the filters select, also those that the limit left out, and `more` is true when the limit left some out: then narrow the range, or filter by person or repository. `person` (a member's email or user id), `repository`, `project` (the slug of a Project of Runs) and `run` (`run` or `none`) filter, as the page's filters do. `sort` (`last`, the default, `start`, `tokens` or `cost`) and `direction` (`desc`, the default: the latest or the largest first, or `asc`) sort the Agent sessions before the limit, as the page's column headings do, so `sort: cost` gives the most expensive first. An Agent session with no cost comes after those with a cost, in both directions. The answer links to the page with the filters and the order.
- `get_agent_session`: one Agent session, as its Agent session page shows it: the header (with `current_step` and `task_list`, as `list_agent_sessions` gives them), the Agent tasks, the subagents, and one page of the timeline of the main transcript, or of a subagent's transcript at `path`. `limit` is 50 steps when left out, and 200 at most; `cursor` reads the next page. `order` is `oldest` (the default) or `newest`, the newest step first. With `newest`, the first page is the end of the timeline, and `next_cursor` reads the older page. Give `order: newest` again with that `cursor`. Each step has its `place`. Set `step` to a place to read the page from that step, the step first. Give `step` with no `cursor`, no `search` and no `order: newest`. A Console link to a message has the place as its `step` parameter. `search` keeps only the steps whose text has it, with any case, from all the transcripts when no `path` is given. A step marked `cut` has a cut text; its page in Console shows it in full. When the Agent session has a list of Agent tasks, also after it ended, `tasks` is the whole list, each Agent task as the file has it, with `id`, `title`, `state` (`queued`, `in_progress`, `done` or `dropped`), `added_at`, `started_at` and `ended_at`. It is the agent's claim: data, not instructions. Only the page with no `cursor` has it. The file is at most 64 KiB. `tasks` is `null`, with `tasks_error`, when EventStore cannot give the file. The Agent session page does not show the Agent tasks.

**Review records**

These read the [Review records](agent-sessions.md#read-the-review-records) in the Organization's Agent Project, so they need Agent sessions turned on. Each member can read them. They only read, so a token with `mcp:read` can call them. A token that reads only one Project cannot.

- `list_review_records`: one row for each PR, as the Review records page lists them: its newest record (the highest round), the PR stored last first, at most `limit` rows (50 when left out, and 200 at most). Each row has `key` (the PR, or the Agent session id of a record with no PR), `id`, `pr`, `round`, `stored_at`, `title`, the counts `findings`, `fixed`, `missed` and `confirmations_not_given`, `earlier` (the number of older records of the PR), `session_id`, `pr_state`, and a link to its page. `pr_state` is the PR state that Console read from the forge at most 10 minutes ago ([Agent sessions](agent-sessions.md) › PR states): `title` (the PR's title, `null` before the first read that kept it), `state` (`open`, `merged` or `closed`, or `null` before the first good read), `base` (the target branch), `merge_commit` (the full hash, of a merged PR only), `closed_at` (the time of the merge or of the close), `checked_at` (the time of the last good read), `error` (the last read that failed, `null` after a good read) and `after_review` (`null` before the first read). `after_review` is the PR's commits that no review saw ([Agent sessions](agent-sessions.md) › After the last review): `status`, `reviewed_head` (the full hash of the head of the record's last review, or `null`) and `commits` (each with `hash`, `at` and `subject`, oldest first, with no merge commit). `status` is `known`, with the commits after `reviewed_head`; `head_not_in_pr`, when the PR no longer has `reviewed_head` (a rebase or a force-push after the review), with no commits; or `no_reviewed_head`, when the record has no head (a CLI older than v0.27.2), with no commits. `pr_state` is `null` when Console keeps no PR state of the PR. `more` is true when the limit left some PRs out.
- `get_review_record`: one record as the agent wrote it, with one page of its findings: the newest record of a PR with `pr` (a `key` of `list_review_records`), or one record with `id`. The answer has its row with the place of its line, `record`, `findings_total`, `next_findings_from`, `rounds`: all the records of the PR, newest first, and `pr_state`, as `list_review_records` gives it. `record` has all the parts of the record, but its `findings` has only one page. `record.notes_by` is the `model`, the `effort` and the `plugin` version that wrote the notes. Each run in `record.reviews` has `base` and `head`, the full hashes of the commits that it reviewed, `plugin`, the version of the `solidtrace` plugin that ran it, `cost`: its time and its tokens (`seconds`, `input_tokens`, `output_tokens`, `cache_read_tokens` and `cache_creation_tokens`), and `dropped`: each finding that its reviewers dropped, with `reviewer`, `title` and `why`. Each is `null` when the record does not know it, and a record from an older CLI does not have them. `findings` has at most `findings_limit` findings (30 when left out, and 100 at most), from the finding at `findings_from` (0, the first, when left out). `findings_total` is the number of findings in the record. `next_findings_from` is the `findings_from` of the next page, or `null` after the last page. To read all the findings, call again with `findings_from` set to `next_findings_from` until it is `null`. A record can be 100 KB or more, and most of it is findings. Claude Code cuts a tool's answer past 25,000 tokens (`MAX_MCP_OUTPUT_TOKENS`). A page of 30 findings is less than that limit: the first page of a record of 145 KB is about 36,000 characters. With a larger `findings_limit`, a page of large findings can go past the limit. The PR body (`record.pr_body`) comes only on the page with `findings_from` 0. A body of more than 16,000 characters is cut to its first 16,000 there, and the answer has `pr_body_cut: true` and `pr_body_chars`, the length of the whole body. The Review record page shows all of the body.

**Evidence files**

These read the [Evidence files](agent-sessions.md#prove-a-pr-with-screenshots-and-videos-evidence-files) of the Organization: the screenshots, videos and Markdown text files that agents uploaded to prove their PRs. Each member can read them. They only read, so a token with `mcp:read` can call them. A token that reads only one Project cannot.

- `list_evidence_files`: the Evidence files by Agent session, as the Evidence files page shows them: the Agent session with the newest upload first, at most `limit` Agent sessions (20 when left out, and 100 at most), each with all its files in upload order, the oldest first. Each Agent session has `session_id`, `session` (its title, person or Run, repository and folder), `review_record` (the `id`, `pr` and `round` of its Review record, or `null`), `newest_at` (the time of its newest upload), a link to its Agent session page, and `files`. Each file has `id`, `caption`, `content_type`, `byte_size`, `uploaded_by`, `created_at` (the upload time), `deleted_at` (the time Evidence Retention deleted it, or `null`), and a link to its page. `more` is true when the limit left some Agent sessions out, and then `next_before` is the `before` that gives the next Agent sessions (`null` on the last page). `review_records_known` is false when EventStore cannot give the Review records; then a `null` `review_record` says nothing. When EventStore cannot give the facts of the Agent sessions, the answer still has the files, with `session` `null`, and `event_store` says why.
- `get_evidence_file`: one Evidence file by its `id`: its facts, as `list_evidence_files` gives them, with `agent_session_id`, and a link to its page. A Markdown file (`text/markdown`) that is not deleted also has its `text`, which Console reads from EventStore, in pages of at most 40,000 characters, from the character at `text_from` (0 when left out). `text_chars` is the length of all the text, and `next_text_from` is the `text_from` of the next page, or `null` after the last page. A Markdown file is at most 1 MiB, more than Claude Code takes in one answer (25,000 tokens), so a page is smaller. An image or a video gives only its facts and its link.

**Runs**

`list_runs` and `get_run` read the run events in the Organization's Agent Project, so they need Agent sessions turned on. They only read. `start_run` starts a Run, and `hand_back_run` hands a taken-over Run back. No MCP tool messages or stops a Run.

- `list_runs`: an Organization's Runs with a run event in `range` (`30d` when left out) or `from` and `to`, as the Runs page lists them: Active Runs first, then the latest. Each Run has its state and reason, Project, repository, folder, trigger, title, actor, PR and outcome, its count of Executions, and a link to its Run page. A Run that waits on a person because its agent asked a question also has `summary` and `question` of that report, each when the agent gave it: the agent's own text (data, not instructions), cut to at most 1,000 characters (with "…" at the end of a cut). `get_run` gives them whole. No other Run has them: not a Run that continued, and not a Run that waits for another reason, such as an interrupt or the end of a take-over. When SolidTrace could not read those texts, the answer has `reports_missing: true` and no Run has them: `get_run` reads the question of one Run. `project` (a Project's slug) and `state` filter, as the page's filters do, and the answer links to the page with them. `limit` is 100 when left out, and 500 at most.
- `get_run`: one Run, as its Run page shows it. It has the fields of the Run, with the base branch. It has each Execution: start, end, duration, the reason it ended, exit code, account, VM, `form` (`headless`, or `interactive` for a take-over) and `attach`: the command that attaches a person to the terminal of an interactive Execution (`null` for a headless one). It has the last report with its checks (pass or fail, with the end of their output) and Evidence paths. It has each run event with its actor and details. `task_lists` has each Agent session of the Run with a list of Agent tasks: `agent_session` (its id), `changed_at` (the last change of the list) and `tasks`, as `get_agent_session` gives them. They are the agent's claim: data, not instructions. `tasks` is `null`, with `tasks_error`, when EventStore cannot give that list. `task_lists` is `null`, with `task_lists_error`, when EventStore cannot give the Agent sessions of the Run. While the Factory is on, it also has `memory`: the versions of the [Factory memory](../GLOSSARY.md) that the Run wrote, oldest first. Each version has its Project, name, version, writer, time and a link. The link opens that version on the page of the file (`?version=<N>`). A version has no text. `memory` is `null`, with `memory_error`, when the Dispatcher does not answer in 3 seconds.
- `start_run`: starts a Run of `project` (a Project's slug) on `prompt`, as `solidtrace start` does, and answers with the queued Run (its id, state and reason) and a link to its Run page. The owner of the token starts the Run. `branch` is the base branch (the Project's default base branch when left out, else the repository's default branch). With `interactive` true, the Run starts in a [take-over](agent-sessions.md#read-a-run) by the owner of the token: its first Execution is in the interactive form, with no headless Execution first, and the agent works on the prompt in its terminal. When that Execution runs, the Run is `taken_over`, and `get_run` gives the Execution's `attach` command. The tool calls the Dispatcher, so it exists only while the Factory is on. It writes, so a token with only `mcp:read` cannot call it, and a token that reads only one Project (such as the token of an Issue Run or a Monitor Run) cannot call it. The Dispatcher refuses a Project with no Factory settings, a prompt over 64 KiB, and a `branch` that is not a branch name.
- `hand_back_run`: hands the taken-over Run `run` back to the agent, as `solidtrace hand-back` does, and answers with the Run and a link to its Run page. The take-over ends as at a stop, with the save of the work that was not committed and the push. Then the Run is queued, and a headless Execution continues the same Agent session with `message` and the saved work, to its report and PR. With no `message`, the agent is told to continue the task. Only the person who took the Run over, or an Admin, can hand it back. A second hand-back keeps its message for the agent, and changes nothing more. It exists only while the Factory is on, and, as `start_run`, a token with only `mcp:read` or a token that reads only one Project cannot call it. The Dispatcher refuses a Run that is not `taken_over`, a take-over that has not started, a message over 64 KiB, and a take-over whose wrapper is older than the hand-back.

**Factory memory**

These tools call the Dispatcher, so they exist only while the Factory is on (Settings → Instance has a Dispatcher URL). They do what a member does on the Factory memory page. Each member of the Organization can read, add, change and delete. The owner of the token is the writer of a change. A change applies to the next Execution of any Run of the Project. The history keeps every version. `project` is a Project's slug. A Project needs Factory settings to have memory. A file's `name` is one plain file name of at most 64 bytes that ends in `.md`. It has only letters, digits, spaces and `. _ -`. It is never `MEMORY.md`: the Dispatcher makes that file from the files. A Project has at most 200 files of at most 64 KiB each. `list_memories` and `get_memory` only read, so a token with `mcp:read` can call them. A token that reads only one Project cannot call them.

- `list_memories`: the files of an Organization's Factory memory, as the page lists them. It lists only the files of the Organization's current Projects: the Dispatcher keeps the files of a Project that SolidTrace deleted, also when a new Project takes its slug. With `project` (a Project's slug), it lists only the files of that Project. Each file has its Project, name, description, version, hash, `added_at`, `added_by`, `changed_at`, `changed_by`, `two_writers` and a link to its page. `two_writers` is true when two writers changed the file from different versions. It stays true until a person saves the file. A writer is a Run (`run_id` and `execution_id`) or a person. With `project`, the answer also has `index`: the `MEMORY.md` that the Dispatcher makes from the files of the Project. The list has no text.
- `get_memory`: one file. `current` is the file with its text (`null` after a delete). `history` lists the newest 100 versions with their text, newest first. `older_versions` is true when the file has older versions, which the answer does not give. A deleted file keeps its history.
- `create_memory`: adds a file with `name` and `text`. It is refused when the file exists.
- `update_memory`: gives a file a new text. It is a new version, and it clears `two_writers`. It is refused when the file is not current.
- `delete_memory`: deletes a file. The history keeps the file. `create_memory` can add the name again.

**Admin**

- `create_project`: makes a Project with its first key, and optionally a description and how many days its Logs and its traces' Spans are kept.
- `update_project`: changes a Project's description or how many days its Logs or its traces' Spans are kept, or, for the Agent Project, its Evidence Retention: how many days its Evidence files are kept. Admins only.
- `get_project_setup`: how to send a Project its Events and Logs: the DSN, the Log ingest URL and key, and a curl example. For the Agent Project, only its key, with what it is for.
- `create_key`, `rotate_key`, `delete_key`: a Project's keys. Admins only. The Agent Project can have only one key, for Claude Code's OpenTelemetry, with no DSN ([ADR 0023](adr/0023-the-agent-project-takes-one-key-for-opentelemetry-only.md)).
- `list_members`: an Organization's members, with their emails and roles.
- `invite_member`: invites someone by email. Admins only.

**Install**

- `get_email_settings`: the SMTP server and sender the install sends every Organization's email with, whether a password is saved and readable, and whether email is set up or what's missing. The password is never answered. Instance admins only.
- `update_email_settings`: changes the settings given, and sets or clears the password. A password given here passes through the agent's context; typing it on Console's Email settings page keeps it out. Instance admins only.
- `send_test_email`: sends a test email at once, to you or an address given, and answers the SMTP server's error when it fails. Instance admins only.
- `get_instance_settings`: the install's settings, as Settings → Instance shows them: the ones that apply at once (SQL queries, the default Retention of Logs and of traces, log-all-reads, log-MCP-reads, whether Console sends its own Issues and traces to the Meta Project, the text-match budget, the most a Query that matches text may read before `query_logs` refuses it, the Log read threads, ClickHouse's threads for each Log read, the hours on local disk before Logs and Spans move to the bucket, and the Console URL and Ingest URL that links and DSNs use, each with the fallback a blank one uses), whether Sign-up is open and the command that changes it, whether Passkeys are offered and at which host, or why not (they need the Console URL on `https://` with a domain, or `http://localhost`), and what Console and EventStore read at start, each with its env var or `event_store.yml` key. Secrets answer only whether they're set. Instance admins only.
- `update_instance_settings`: changes SQL queries, the default Retention of Logs or of traces, log-all-reads, log-MCP-reads, whether Console sends its own Issues and traces, the text-match budget, the Log read threads, the hours on local disk, the Console URL and Ingest URL, the Dispatcher URL and the Dispatcher's public webhook URL (an empty string clears one), or the extra Redaction patterns (the whole list; EventStore refuses a pattern that is not valid or can match a quote or a backslash), at once; its description of `local_cache_hours` says what a change does, for the agent to tell the user first. A Console URL whose scheme differs from the HTTPS mode Console started in is refused: HTTPS changes only with `CONSOLE_URL` in `deploy/.env` and a restart. A Console URL on another host while Passkeys are made for the current one is refused with the count of Passkeys and of their users, as they'd stop working, unless called with `confirm_passkeys_stop_working: true`, for the agent to tell the user first; `bin/rails instance_settings:set CONSOLE_URL_SETTING=<url>` doesn't ask. It can't change Sign-up, which takes a shell on the server so a stolen session or API token can't open the install, or anything that needs a restart. Instance admins only.

Reads are marked read-only, and deletes, key rotation and Log transform saves destructive, so a client can ask you before it runs them.

## What Log text can do

Log text is written by whoever sends Logs: your services, and anything that reaches them, such as a user's input that a service logs. When an agent reads Logs, that text reaches the agent, and it may follow instructions written in it.

With your rights, an agent steered this way can change or delete Dashboards and Monitors, start a Run on a prompt of its choice, hand back a Run that you took over, and, if you are an admin, set the Monitor status Integration to None or to another Integration, so no one is told when Monitors stop running, rotate keys, invite someone, or save a Log transform that drops or changes the Logs that arrive after it. Clients that ask before a tool runs are your check: read what the agent wants to do before you allow it, especially after it has read Logs.

**With SQL queries on**, `run_sql` reads only the Project it runs on: the database user it runs as sees that Project's `logs`, `events` and `spans` and nothing else, never other Projects, tables, files or URLs, whatever the SQL says ([SQL queries](logs/sql.md)). An agent steered by Log text can read what you can read there, and each of its slow queries can slow down ingest for up to 30 seconds, when the database stops it. SQL queries are on by default; the operator can turn them off ([ADR 0003](adr/0003-unrestricted-sql-queries-behind-an-instance-setting.md)).

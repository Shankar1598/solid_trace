# SolidTrace Context

SolidTrace has two application tiers: Console presents Projects, Issues, and Integrations, and EventStore ingests and queries Events.

## Language

**Console**:
The Rails application that manages Projects, Issues, users, and Integrations.
_Avoid_: dashboard backend, web tier

**EventStore**:
The Go application that ingests Events and serves analytical Event queries.
_Avoid_: collector, pipeline

**Event**:
A raw Sentry payload accepted by EventStore and persisted for later query.
_Avoid_: log line, message

**Event ingest**:
The EventStore module that authenticates an incoming payload, stores it as an Event in Pebble and acknowledges it. A `200` means the Event is stored.
_Avoid_: handler logic, endpoint glue

**Event processing**:
The EventStore module that turns stored Events into Issues, stores their rows in ClickHouse and tells the Console. Owns the Issue lifecycle: classification, find-or-create, and reopen-on-resolved.
_Avoid_: pipeline, ingester

**Processing cursor**:
A Project's position in its stored Events or Log batches, up to which Event processing or Log processing has handled them. Both keep their cursors in Pebble, with the range they are inserting into ClickHouse, so a range inserted again after a crash is stored once.
_Avoid_: offset, checkpoint

**IssueRepository**:
The seam between **Event processing** and Issue persistence. Defined as an interface in `processing/`; the production adapter is `storage.SQLiteWriter`. Event processing calls the repository to find, create, and reopen Issues — but the domain decisions (e.g. "resolved Issues reopen on new Events") live in Event processing, not the repository.
_Avoid_: issue store, issue service

**Issue**:
The grouped failure record derived from one or more Events that share a fingerprint inside a Project.
_Avoid_: alert, ticket

**Log**:
One timestamped record an application or shipper sends to a Project, made of built-in fields (time, level, message, service, environment, trace id, span id) and any number of Attributes. Never grouped into Issues.
_Avoid_: event, log line, entry

**Test run**:
One run of a set of Suites, known by the `run_id` of the Logs that it sends to a Project. Console reads it from those Logs and keeps no row of its own. It is not a **Run**, which is a unit of work of the factory.
_Avoid_: run, E2E run, build

**Part**:
The share of a Test run that one machine runs, known by the `batch` of its Logs. A Test run is done only when each of its Parts is done.
_Avoid_: batch, shard, VM

**Suite**:
The cases of one spec file that one Part of a Test run ran, known by the `spec` of their Logs. The Logs do not say how many cases a Suite has, so a Suite is done when its Part goes on to the next one.
_Avoid_: spec, lap, test suite (for the whole Test run)

**Attribute**:
A named value on a Log that is not a built-in field. Nested names are flattened to dotted names (`http.method`), an array is one value, and each value keeps its own type, except a whole number too large to hold exactly, which is kept as a string.
_Avoid_: tag, label, column

**Metric data point**:
One value of an OpenTelemetry metric at one time, such as a sum, a gauge or a histogram, that Log ingest takes from an OTLP sender. Each one is stored as one Log: the metric name is the message, and the values are Attributes under `metric.`.
_Avoid_: a metric, sample, measurement (for one stored point). "Metrics" stays the name of the OpenTelemetry signal, as in "Logs and metrics".

**Field**:
Either a built-in field of a Log or an Attribute; what filters, chips and the field list refer to. Built-in field names are reserved: a value that cannot fill one is kept as an Attribute named `original.<field>`. Names beginning `solidtrace.` are reserved for Attributes SolidTrace sets, and a sender's such key is kept as `original.solidtrace.<rest>`.
_Avoid_: key, column, property

**Level**:
A Log's severity, one of `trace`, `debug`, `info`, `warn`, `error`, `fatal`, or absent when the sender gave none or gave one that is not recognised.
_Avoid_: severity, priority

**Service**:
The part of a system that emitted a Log, such as an application, a worker or a proxy. How Logs from one Project are told apart.
_Avoid_: "source" alone for a Service, app, dataset; a **Source** is a Service and file together

**Log ingest**:
The EventStore module that authenticates incoming Logs, normalises them, stores each request's Logs in Pebble as one Log batch and acknowledges them. A `200` means the Logs are stored.
_Avoid_: shipper endpoint, collector

**Ingest counts**:
Log ingest's per-second counts of what arrived per Project: Logs received, bytes received (decoded and as sent), requests, unreadable Logs, Logs filtered out as not of a **Captured repository** and requests turned away as overloaded, by second of arrival. Kept in memory and written to ClickHouse about once a second. Kept for the Project's Retention or 365 days, whichever is longer, so the Overview shows what arrived also after Retention deletes the Logs. Deleted with the Project. The disk limit does not delete them. With a bucket, they move there when they are 31 days old.
_Avoid_: ingest metrics, ingest stats, throughput log

**Source**:
A Service and `file` of one Project together: what the Overview's Biggest sources ranks and **Source counts** count.
_Avoid_: "source" for a Service alone

**Source counts**:
Log processing's daily counts of Logs and bytes per Project, Service and `file`, by the Logs' own UTC day, with the Logs the Log transform dropped. Kept, deleted and moved to the bucket as **Ingest counts** are.
_Avoid_: source stats, top talkers

**Log batch**:
The normalised Logs of one ingest request, stored in Pebble as one entry until Log processing has moved them to ClickHouse.
_Avoid_: chunk, payload

**Log processing**:
The EventStore module that moves stored Log batches into ClickHouse about once a second, reading each Project's Log batches from its Processing cursor and running the Project's Log transform on their Logs. A Log is in its final place once stored, whatever its time. Separate from Event processing; Logs are never grouped into Issues.
_Avoid_: pipeline, indexer, Log export, hot table, late Log

**Log transform**:
A Project's one VRL program, which Log processing runs on each of the Project's Logs before storing it. It can set, change and remove Fields and drop whole Logs, and what it returns is normalised as Log ingest normalises a sender's Logs. A Log it fails on is stored as it arrived, with the error in `solidtrace.transform_error`. A change applies to the Logs processed after it; stored Logs keep what they had. Every saved version is kept, and restoring one saves it again. Any member can read it; only an admin can change it. Events never go through it.
_Avoid_: VRL layer, pipeline, remap, derived columns, parser

**Retention**:
How many whole days a Project's Logs are kept before they are deleted: an instance default that a Project can override.
_Avoid_: TTL, expiry, archive period

**Trace**:
Every Span, Log and Event that shares one trace id, across an Organization's Projects. A trace id from another Organization shows nothing of it.
_Avoid_: request, distributed trace

**Span**:
One timed operation in a Trace, with an op, description, start, duration and parent. Its self time is its duration less the time its children cover, and its group is its op and description with literals replaced, so the same query with other values is one group.
_Avoid_: event, segment (for any Span but a Transaction's own)

**Transaction**:
The root Span of one request or job in one Project, as a Sentry SDK sends it. It is named by route or job, and holds its child Spans. One named by its raw URL, or by nothing, is stored as Unparameterised, keeping its raw name as an Attribute. It never becomes an Issue.
_Avoid_: request, endpoint, segment

**Span processing**:
The EventStore module that moves received Transactions from Pebble to ClickHouse, as Log processing moves Logs: each Project's from its own cursor, a range at a time under a dedup token, so a retry never stores a range twice. It works out each Span's self time, group and repeats.
_Avoid_: trace pipeline, APM ingest

**Trace Retention**:
How many whole days a Project keeps its Spans: an instance default, 14 days to start, that a Project can override. Separate from Retention, which is its Logs'.
_Avoid_: span TTL, APM retention

**Query**:
A request for Logs written in SolidTrace's KQL-style query language. It always runs against one Project and time range chosen outside the text.
_Avoid_: APL, KQL, search

**SQL query**:
ClickHouse SQL a user runs directly, on installs that leave it on. It runs as its Project's own database user, so it reads only that Project's Logs, Events and Spans, in the `logs`, `events` and `spans` tables, starting from the time range chosen outside the text; other tables, files and URLs are refused, and it stops at fixed limits of time and memory.
_Avoid_: raw query, advanced query

**Logs explorer**:
The Console page where a Project's Logs are searched and read.
_Avoid_: log viewer, log search, logs page

**Builder**:
The Logs explorer's default way to make a Query without typing it: filter chips plus a search box. It can show only Queries made of equality filters and one search.
_Avoid_: query builder, visual mode, simple mode

**Live tail**:
The Logs explorer's way of showing a Project's Logs as they arrive, in place of a time range: the newest Logs matching the current Query, in the order they were ingested, newest first, with each Log's own time. Only a Query that returns Logs can be tailed.
_Avoid_: live stream, streaming, live mode

**Chart**:
A **Query**'s or **SQL query**'s table drawn as a time series, bars or a single number. A time series needs the last summarize's time bins, which are its x; its number columns are the series and its by columns split them. Bars need a summarize with no time bin. Any table of one row and one number is a single number. The Logs explorer shows it above the table. On a **Dashboard**, a SQL query's table is a time series when its first column is a time, bars when it has no time column, and a single number for one row of one number.
_Avoid_: graph, plot, visualization

**Threshold line**:
A horizontal line on a line or area **Chart** of a **Dashboard**, at a fixed value in the Chart's unit, with a label and an optional severity, warn or critical. It is drawn once across the whole range, and the value axis reaches it. It is not a series: the by columns do not split it, it is not in the legend, and it does not take one of the Chart's series. Its severity only sets its colour and is not a Log's **Level**. It only draws a limit and sends nothing; the threshold of a **Threshold monitor** is a different thing.
_Avoid_: reference line, limit series, threshold (alone)

**Overview**:
An Organization's page of what came in, what was kept and what it costs, over Today, 7 or 30 whole UTC days, from **Ingest counts**, **Source counts** and what ClickHouse stores. Any member sees it; `get_overview` answers the same over MCP.
_Avoid_: stats page, usage page, home

**Dashboard**:
A page of **Charts** and **Text blocks** that belongs to an organization. Each chart saves a **Query** or a **SQL query** on one of the organization's **Projects**, and every chart runs over the time range the Dashboard shows, with the values of the **Dashboard filters** it names. Any member of the organization can see, make, change and delete it.
_Avoid_: board, panel page

**Text block**:
A note in Markdown on a **Dashboard**, with an optional title, at a place on the grid as a **Chart** has, in a **Section** or in none. A member moves, resizes, changes and deletes it as a Chart. It has no **Project** and no **Query**, so it runs nothing, and the range, the **Dashboard filters** and a refresh do not change it. It shows no raw HTML and no images, and its links open in a new tab.
_Avoid_: note, markdown panel, text chart

**Dashboard filter**:
A control in a **Dashboard**'s filter bar, a select or a search box, whose value a **Chart** uses by naming it in its **Query**, as in `where service == $service`, or in its **SQL query** as a ClickHouse query parameter of type `Array(String)`, `String` or `Nullable(String)`, as in `(empty({service:Array(String)}) OR service IN {service:Array(String)})`. It narrows only the Charts that name it. With no value, it is All: its comparisons in a Query match every **Log**, and in a SQL query it is `[]`, `''` or `NULL`, so the SQL writes the All case itself. It can have default values, which it has when the Dashboard opens, until a member picks others or All.
_Avoid_: variable, dashboard parameter, template variable

**Section**:
A titled group of a **Dashboard**'s **Charts**, in an order the members set. The Dashboard shows its Charts in no Section first, then each Section, a header over its Charts on a grid of their own. A viewer can fold a Section to its header; the fold is kept in that viewer's browser only. When a Section is deleted, its Charts stay on the Dashboard in no Section.
_Avoid_: group, row, panel, folder

**Monitor**:
A saved **Query** or **SQL query** on one of an organization's **Projects** that runs every few minutes and tells its **Integrations** what it finds. A Threshold monitor's Query or SQL query gives one number per group; a group fires when its number passes the threshold and resolves when it no longer does. A Match monitor sends the **Logs** ingested since its last run that match its Query. Any member of the organization can see, make, change and delete it.
_Avoid_: alert, alert rule, check

**Threshold monitor**:
A **Monitor** whose **Query** ends in a summarize of one number per row, or whose **SQL query** gives one number per row. Each row is a group, named by its other columns, and each run reads the Monitor's range ending 60 seconds before the run. A group is **firing** while its number passes the threshold and **ok** otherwise. The number is either the value itself or its percent change from its **Baseline**.
_Avoid_: metric alert, threshold alert, threshold rule

**Baseline**:
A **Threshold monitor** group's number over an earlier range of the same length: the range just before, one day earlier, or one week earlier. A Monitor that compares the change fires when the group's number rises, falls or changes by at least its threshold percent from its Baseline.
_Avoid_: previous value, comparison window, reference period

**Match monitor**:
A **Monitor** whose **Query** returns **Logs**. Each run reads the Logs ingested since the last one, in **Log batch** order, and sends one **Notification** when any match. It keeps no state between runs, so it is never firing. Its text is always a Query.
_Avoid_: log alert, match rule

**Firing** and **ok**:
The two states of a **Threshold monitor**'s group: firing while its number passes the threshold, or while the table is empty when the Monitor alerts on no data, and ok otherwise. Going from ok to firing sends a monitor firing **Notification** and going back sends monitor resolved; a group that stays firing sends nothing more. Turning the Monitor off, deleting it, making it a **Match monitor** or switching it between comparing the value and the change resolves its firing groups.
_Avoid_: alerting, triggered, breached, open

**Hold**:
What a **Threshold monitor**'s run does while EventStore says that the **Project**'s **Logs** are not complete. The run compares nothing. It changes no group's state and sends no **Notification**. The Monitor runs again at the next tick. The Logs are not complete while **Log processing** is behind, and during the hold after an **Ingest gap**. Log processing is behind when the Project's oldest **Log batch** that waits for it is more than 60 seconds old. Then some Logs of the Monitor's range are still in Pebble or still with their senders. A count would read low, and no data would look like a fact. A hold never compares on partial data, however long it lasts. A **Match monitor** never holds. It reads each Log in the first run after **Log ingest** stores the Log's batch.
_Avoid_: pause, skip, suppressed run

**Ingest gap**:
The time that EventStore's **Log ingest** was down before its last start. EventStore measures it from the last heartbeat that it wrote while ingest was open. After a gap of more than 15 seconds, EventStore holds **Threshold monitor** runs for the gap's length. The hold is at least 1 minute and at most 10 minutes from when ingest opened again. In this time, the senders can send the **Logs** that they kept. A first start has no heartbeat, so it has no gap.
_Avoid_: downtime, outage window, restart gap

**Log file store**:
Where the Log files of the DuckDB releases are: the Parquet files that held a **Project**'s **Logs** stored before the switch to ClickHouse, on the local disk, in the bucket, or both. They are read in place, alongside the Logs stored since, until **Retention** deletes them; no new Log files are written.
_Avoid_: archive, cold storage, data lake, Late file, Log file order

**Bin cache**:
EventStore's memory of a **Chart**'s time bins of hours that have ended, so a Chart run again, as a **Dashboard** refreshes, reads only the bins it lacks. A bin is kept under the Project, the Query, its size and start, and the generation of each hour it covers, which changes whenever Logs of that hour are stored or deleted, so a bin whose Logs have changed is never used again.
_Avoid_: query cache, result cache

**Integration**:
An outbound notification target owned by an organization. Its provider is Slack, PagerDuty, email, or the **Factory** provider, which starts a **Run** for each **Issue** or **Monitor** group that it is told about, through a **Webhook sender** that Console makes at the **Dispatcher**. The Factory provider has no URL field.
_Avoid_: webhook config, notifier job

**Monitor status Integration**:
The one **Integration** that an **Organization** chooses to be told when its **Monitors** are not running, and when they run again. It is a Slack, PagerDuty or email Integration, not the **Factory** provider. A Monitor is not running from its first failed run, or from the start of a **Hold** that lasts 10 minutes. A run that compares makes it run again. After 2 minutes, the Monitor status Integration gets one monitors not running **Notification** about the Monitors that stopped. Later, it gets one monitors running again Notification. A Monitor's own Integrations do not get these Notifications.
_Avoid_: health alert, watchdog, heartbeat channel, status page

**Notification**:
A message owed to one **Integration**. It is about one or more **Issues**, one group of a **Monitor**, or the Monitors of an **Organization** that do not run. The outbox keeps it until it is sent, failed after the last retry, refused, or skipped. A refused Notification goes to a receiver that will never take it: the **Factory** provider's 4xx other than 429, which is not retried. A skipped Notification can never be delivered. Its notification kind decides the message: issue created, threshold reached, assignment changed, monitor firing, monitor resolved, monitor matched, monitors not running, or monitors running again. Only the **Monitor status Integration** gets the last two.
_Avoid_: notification event, alert, event type

**Integration notification**:
The Console module that decides which **Notifications** an **Issue** change produces, and records those that a **Monitor**'s run owes. It delivers them to each **Integration** under a per-Integration rate limit. Issues go in batches, but one at a time to the **Factory** provider, which starts a **Run** for each. The Notifications about one group of a Monitor go in order. The Notifications to the **Monitor status Integration** go in order too.
_Avoid_: notifier, integration notifier

**Organization**:
The group of people, with their roles, that shares a set of **Projects**, **Dashboards**, **Monitors** and **Integrations**. A user can belong to several and works in one at a time.
_Avoid_: team, workspace, org (in prose), tenant

**Invite**:
An admin adding someone to an **Organization** by email. Someone who already has a password becomes a member at once; anyone else becomes an **Invited** member.
_Avoid_: invitation request, join request

**Invited**:
A member who has never set a password, and so can't sign in yet. They stop being Invited when they set one, from an **Invite link** or a password reset, and are then an ordinary member of every Organization that invited them.
_Avoid_: pending user, inactive user

**Invite link**:
A link an admin copies for an **Invited** member, and shares however they like, that lets the member set a password once and signs them in to the Organization it came from. It stops working after seven days, once a password is set, or when the member is removed from that Organization.
_Avoid_: magic link, invitation email, activation link

**Sign-up**:
Making an account without an **Invite**. It works while the install has no user, so whoever set it up can make the first account, which is the **Instance admin**, and after that only if the operator has opened it; otherwise people join by **Invite**.
_Avoid_: registration, self-serve sign-up

**Instance admin**:
A user who changes the install's settings that apply to every **Organization**, such as email. The first user to sign up is one, or on an install that already had users, the oldest; the operator grants or removes it from the command line. Being an Organization's admin isn't enough.
_Avoid_: superuser, super admin, site admin, root

**Console URL**:
The address people and links reach **Console** at, set by an **Instance admin**: emails, invite links and the MCP server's links point there, and **Passkeys** work only on pages opened there.
_Avoid_: base URL, host, domain (for the whole address)

**Ingest URL**:
The address SDKs send **Events**, **Logs** and traces to, which the DSNs Console shows are built from, set by an **Instance admin**. Changing it changes only the DSNs shown from then on.
_Avoid_: DSN host, EventStore URL

**Project**:
The namespace that owns project keys and groups Issues inside an organization. Its description says what it holds, so agents over MCP can tell which Project to query.
_Avoid_: app, tenant

**Meta Organization**:
The Organization SolidTrace makes for itself when it is installed, holding one Project that receives SolidTrace's own Logs, with one Service for each part of SolidTrace. Its first admin is the person who set up the instance, who is also the **Instance admin**. Otherwise an ordinary Organization: deleting it, or its Project, stops SolidTrace's own Logs for good.
_Avoid_: system organization, internal organization, admin organization

**MCP server**:
The Console endpoint where an AI agent reads and changes Projects, Logs, Dashboards, Monitors and Issues over the Model Context Protocol, acting as the user whose **API token** or **OAuth token** it presents.
_Avoid_: agent API, bot, integration

**API token**:
A secret a user makes in their settings that lets a client act as that user through the **MCP server**, the upload of **Agent sessions** and the **Dispatcher**, with the user's role checked on every call. A token with no **Scope** acts as its user over the MCP server. A token with **Scopes** can do only what they give, in its one **Organization**. It can be limited to a list of **Agent sessions** (`sessions:read` always has this list), and an `mcp:read` token to one **Project**. It can expire. Console keeps only its digest. The Dispatcher's token is an API token with `tokens:create`: an Admin makes it, and it acts as that Admin. It makes a child token for each **Execution**, with some of the Scopes it can give, limits as narrow or narrower, and an expiry no later than its own. A child token stops when its parent is revoked, or when the Admin leaves the **Organization**. The other API token with `tokens:create` is a person's **Dev environment sign-in token**.
_Avoid_: API key, project key, access token

**OAuth client**:
A program that asks a user, through Console's approval page or device page, to act as them, and gets **OAuth tokens** when the user approves. Console knows it from the address of its published description, or from its registration, whose name Console cannot check. One OAuth client is part of Console: `solidtrace-cli`, the agent CLI that `solidtrace login` runs. Only it, and clients with a published description, can use the device page.
_Avoid_: app, connected app, integration

**Grant**:
One approval by a user of an **OAuth client**, for one **Organization** and some **Scopes**. Each sign-in is its own Grant. The user sees their Grants as Signed-in clients on Settings → User and revokes each one; revoking it stops its OAuth tokens at once.
_Avoid_: connection, authorization, consent

**OAuth token**:
An access token or a refresh token that Console gives under a **Grant**. An access token works for one hour; a refresh token gets a new one, and works once. Console keeps only digests.
_Avoid_: API token (that is the secret a user makes by hand)

**Scope**:
A named right that an **OAuth token** or an **API token** carries, for one resource, with the text the approval page shows. The first is `mcp`, for the **MCP server**; `mcp:read` gives only its read tools. The **Factory** adds `sessions:write`, `sessions:read`, `sessions:download`, `run_events:write`, `factory`, `issues:comment` and `tokens:create`.
_Avoid_: permission, role

**Session**:
A browser signed in as a user. It lasts 24 hours from signing in, or 7 days if they ticked Remember me, and ends sooner when they sign out or reset their password.
_Avoid_: login

**Two-factor**:
Having an **Authenticator app** or a **Passkey**, so that a password alone no longer signs the user in: after it, they give a code, a **Recovery code** or a Passkey.
_Avoid_: 2FA (in prose), MFA, two-step verification

**Authenticator app**:
An app on the user's phone or computer that shows a new six-digit code every 30 seconds; one way to have **Two-factor**.
_Avoid_: OTP, TOTP (in prose)

**Passkey**:
A way to sign in without a password, kept on the user's device and unlocked with its fingerprint, face or PIN; also one way to have **Two-factor**. It works only where Console is on a domain over HTTPS, and stops working if that domain changes.
_Avoid_: security key, WebAuthn credential

**Recovery code**:
One of a set of single-use codes a user gets when they first turn on **Two-factor**, accepted in place of a code or a **Passkey** when they can use neither.
_Avoid_: backup code

**Require two-factor**:
An **Organization**'s setting that keeps its members without **Two-factor** out of its pages and its **MCP server** calls until they turn it on.
_Avoid_: mandatory 2FA, enforced 2FA

**Agent session**:
One conversation of one coding agent, kept as its transcript. A resume continues the same Agent session; a fork or a clear starts a new one. Its subagents are parts of it. Its title is the last name that a person gave it (`/rename`), else the last title that Claude Code made for it, else the start of its first person message.
_Avoid_: session (alone), conversation, thread, chat

**Current step**:
What an **Agent session** works on now: its last person message, the last text of an agent's reply, its last tool call (the name, and the description when the call has one), and the kind of its last line with a timestamp. EventStore takes it from the main transcript at ingest, not from a subagent's. It is what the agent did last, not the agent's claim of what remains.
_Avoid_: status, progress, activity, task

**Agent task**:
One step of the work of one **Agent session**, kept by its agent in a file of the Agent session with `solidtrace task`: queued, in progress, done or dropped. Subagents keep their steps in the same list. It is the agent's claim.
_Avoid_: task (alone), todo, step (alone), ticket

**Home view**:
What bare `solidtrace` prints, and what the plugin's `SessionStart` hook gives the agent as context in a **Captured repository**: the sign-in, the repository of the folder and whether it is a Captured repository, the counts of the uploads (not in the hook's context), the open **Agent tasks** of the **Agent session** (at most 20, with a count of the others), and the next steps. It reads only the files on the machine and git, and sends no request. It is not the **Overview** of Console.
_Avoid_: dashboard, status page

**Review record**:
The record of a PR's reviews that the `open-pr` and `update-pr` skills write to a file in the folder of the **Agent session** with `solidtrace review record finish`, at the end of the Agent session (in an older Agent session, at the end of its final reply): each review run, each finding with every decision on it and its outcome, the problems that a person, an agent or a test run found and the reviews missed, and the confirmations. Each `update-pr` writes the next round of the same PR. SolidTrace keeps it from the uploaded Agent session, and the newest round is the PR's record.
_Avoid_: PR record, review report, findings record

**Tracker ticket**:
An item of the team's issue tracker, such as a Linear issue, that a build starts from: its tracker, id, link, title and project, and its **Acceptance criteria**. SolidTrace keeps what the agent read from it in the **Review record**, and does not call the tracker. It is not an **Issue** (an error of a **Project**) or an **Agent task**.
_Avoid_: issue, ticket (alone), story

**Acceptance criterion**:
One line of a **Tracker ticket** that says how the result must behave, numbered `AC1`, `AC2` and on in the ticket's order. At `open-pr` a checker that did not build the change checks each one, and the **Review record** keeps each result: proved, not proved, not checked or moved. A criterion that a check proved wrong is not done: its finding is fixed, or only the person decides it.
_Avoid_: AC (alone), requirement, test case

**Build decision**:
A choice that the agent or the person made during a build, outside a review finding: a design, a scope, or an **Acceptance criterion** moved out of the work. The agent records it when it decides, and the notes of the **Review record** add a choice of the person that no one recorded. A changed decision is a new decision that supersedes the earlier one.
_Avoid_: decision (alone), triage decision (that is a finding's), ADR

**PR state**:
Whether the PR of a **Review record** is open, merged or closed, as **Console** read it from Bitbucket Cloud or GitHub at most 10 minutes ago, with the target branch, the merge commit and the time of the merge or the close, and the PR's commits after its **Reviewed head**. Console does not read a merged or closed PR again, unless its last read had an error or was before Console kept the PR's title.
_Avoid_: PR status, PR outcome

**Reviewed head**:
The commit that the last review of a PR saw: the `head` of the review run with the latest `start`, of the runs in the PR's newest **Review record** that have a `head`. The PR's commits after it are the commits that no review saw. A record from a CLI before v0.27.2 has none.
_Avoid_: last reviewed commit, review head

**Skill feedback**:
A report that a member's agent sends through the **MCP server** when an output of a skill (such as a PR body from `open-pr`) did not help the person who read it: the skill, the kind (`missing_context`, `wrong_claim`, `unclear_word`, `too_long` or `other`), the trigger (`person` when a person asked for it, `agent` when the agent sent it by itself), the text, and optionally the PR and the **Agent session** of the agent that sent it. The plugin's `skill-feedback` skill sends it, only from a **Captured repository**. Console keeps it in the **Organization**, and every member reads it. A report is open until a member closes it, and a member can open it again. Members add notes to it, such as what they changed in the skill; a note is not changed or deleted. Several reports about one output stay separate.
_Avoid_: feedback (alone), feedback report, PR feedback (that is a Run's)

**Artifact**:
A screenshot, a video, an HTML page or a Markdown text file that an agent uploads with `solidtrace artifact add` to prove a PR: a PNG, JPEG, WebP or GIF image, or an MP4 or WebM video, of at most 32 MiB, an HTML page in UTF-8, of at most 8 MiB, that holds all of its scripts, styles and pictures, or a Markdown text file in UTF-8, of at most 1 MiB. An HTML page loads nothing from another host, and Console shows it in a locked frame, where its script runs, when Console is open with HTTPS (or on localhost). Console names an HTML page "Page: <caption>". This "Page" is the kind of the file. It is not the Artifact's own page in Console. An Artifact belongs to the **Agent session** that uploaded it. EventStore keeps it, and the PR body links to its page in **Console**, which each member of the **Organization** can open after sign-in. The person who uploaded it, a token of the **Run** of its Agent session, and the Admins of its Organization can change its caption or replace its file, and its link stays the same, or delete it. **Artifact Retention** deletes it too.
_Avoid_: Evidence file, evidence (for the file), attachment, upload, screenshot (alone)

**Artifact Retention**:
How many whole days the **Agent Project** keeps each **Artifact**: 90 days to start, from 1 to 3650, set by an Admin. Then EventStore deletes the file, and the file's page says when and why. A change applies to the files that are already there. Separate from the Agent Project's **Retention**, which its Logs and **Agent sessions** follow.
_Avoid_: Evidence Retention, artifact TTL, artifact expiry, file retention

**Run**:
One unit of work of the factory. A Run has one of two kinds. A task Run is the work that the factory gives to a coding agent, from its trigger until its PR is merged or declined, or 30 days pass with no activity. It continues across stops, and records who stepped in and the outcome of its PR. A **Dev environment** is a Run of the other kind, environment.
_Avoid_: job, task, agent run

**Dev environment**:
A **Run** of the kind environment: a person's shell on a new VM of a dev pool, with the **Project**'s repository on a new branch from the branch that the person selects, and no agent, prompt, report or PR. The person starts it with `solidtrace env start` or the MCP tool `start_run`, on an environment machine kind of the operator (a region), and attaches to its shell. It ends at a stop, at its idle limit (no person attached for 1 hour by default) or at its total limit (12 hours from its start by default, also after a lost VM; the **Factory file**'s `[environment]` block can change the two limits). Its VM is a Spot VM that boots from a new boot disk of the agent image, with the person's **Data disk** (the checkout, the home and the Docker data). When Google takes the VM back, the dev environment waits for the VM to come back with the same name and disks, and then continues with the checkout, the home and the database state as they were. When the VM does not come back in 15 minutes, the same Run continues on a new VM with the same data disk. At its end, the work that the person did not commit is saved to the Run's WIP ref, and the VM is deleted; the data disk stays. The person's next dev environment of the same Project, branch and machine kind gets that data disk, and keeps the checkout as the person left it, unless the person starts it with `--fresh` (a new empty data disk). A dev environment on a new data disk clones the repository and restores the last save (not with `--fresh`). When the branch has commits that came after the save, the save comes back on top of them with a 3-way merge, and only a conflict keeps the save in the new Run's WIP ref with `-kept` at its end. The operator sets the most dev environments of each machine kind, and the **Dispatcher** refuses a start when the machine kind has that number. It clones, saves and commits as the person who started it, with that person's **Personal Bitbucket token**, not with the Factory's connection: the Dispatcher refuses a start of a person with no token. Its `claude` is the person's own: a native install in the home that updates itself, with the first-start screens and the `/login` of the person one time for each data disk, and auto mode and the full-screen display when the person set no other value. A task Run keeps the image's `claude`, with no auto-updater.
_Avoid_: sandbox, dev box, dev VM, workspace

**Machine**:
A VM that runs now for the **Factory** or for a **Dev environment**. A factory VM takes the task **Runs** of its machine kind one after the other, and is idle between them. The VM of a dev environment is for that one Run, and the **Dispatcher** makes and deletes it. The Machines page and the MCP tool `list_machines` show each Machine with its state (starting, in use, idle, lost, deleting or failed) and its Run. The Dispatcher finds the state at each read and does not keep it. The machine kind is the type that the operator sets, not one Machine.
_Avoid_: node, instance, host, server

**Data disk**:
The persistent disk of a person's **Dev environments** of one **Project**, base branch and machine kind: the checkout, the home and the Docker data. The home keeps the person's native `claude` and its `/login`. Each VM of a dev environment has one data disk, read-write, and one data disk is on one VM at most. The **Dispatcher** gives a new VM the data disk of its Run's earlier VM, else the data disk of the same person, Project, base branch and machine kind that was used last, and never an older one: when a dev environment that is not ended has that disk, a new data disk; when the VM of a dev environment that ended still has it, the create waits for the delete of that VM; with no disk of the key, a new data disk. `--fresh` always gets a new one. At the delete of the last VM that has it, the data disk stays and is free. The Dispatcher deletes a free data disk 30 days after its last use (the operator can change the time), and a free data disk that no VM used at once. The Run page, `get_run` and `solidtrace env list` show it.
_Avoid_: volume, snapshot

**Personal Bitbucket token**:
A token that a person makes in their Atlassian account for the app Bitbucket (not a Console **API token**), and sets in Console, Settings → Account. Each **Dev environment** of the person clones, pushes and saves with it, and commits with the name and the email of the person's Console account at its start. A task **Run** never gets it. The **Dispatcher** keeps one for each person of an **Organization**, encrypted, and Console shows only when it was set. Only Console sets and clears it: no MCP tool, CLI token or **API token** can. In code it is the person's forge token (the Dispatcher's token kind `forgeToken`, `dispatcherapi.PersonForgeTokenPath`, and the kind `forge_token` of Console's `PersonToken`), because the forge is generic.
_Avoid_: person forge token, Bitbucket token (alone), Bitbucket API token, own Bitbucket token

**Sign in my Dev environments**:
A switch of a person in Console, Settings → Account, on by default. Each 10 minutes, Console turns it on for each member of each **Organization** with a **Dispatcher** who has no sign-in token (or one that did not get to the Dispatcher in 15 minutes, which Console replaces), did not turn it off, signed in to Console at least once, and has two-factor authentication when the Organization requires it (`DevEnvironmentSignInDefaultJob`). On, Console makes the person's **Dev environment sign-in token** and sends it to the **Dispatcher** by the Console-only path, as the **Personal Bitbucket token**. Then each **Dev environment** that the person starts gets a **Dev environment token**, so `solidtrace capture` and the solidtrace MCP server in it act as the person, with no sign-in. Off, Console revokes the sign-in token and each of its child tokens at once, also those of the dev environments that run, and clears the Dispatcher's copy. Console keeps the off choice (`dev_environment_sign_in_off_at` of the membership), and only the person can turn it on again. A revoke of the sign-in token on the API tokens page turns the switch off too. No MCP tool and no CLI command turns it on: it gives a token, so it must stay out of a token's reach.
_Avoid_: dev environment login, auto sign-in

**Dev environment sign-in token**:
The **API token** that the switch **Sign in my Dev environments** makes, of the person, in one **Organization**: `sessions:write`, `mcp` and `tokens:create`, with no expiry and no limit. Only that switch makes this kind of token. The **Dispatcher** keeps it sealed and uses it only to make and revoke a **Dev environment token** for each dev environment of the person. It never goes to a VM. In code it is the Dispatcher's token kind `signInToken`, `dispatcherapi.PersonSignInTokenPath`, the kind `sign_in_token` of Console's `PersonToken`, and `ApiToken#sign_in?`.
_Avoid_: consent token, parent token (alone)

**Dev environment token**:
A child token of a person's **Dev environment sign-in token** that the **Dispatcher** makes at each VM start of a **Dev environment** of that person: `sessions:write` and `mcp`, with no list of **Agent sessions**, until the end of the Run's total limit (which counts from the first VM start) plus 1 hour. The Dispatcher revokes it when the **Execution** ends. The wrapper writes it, with the Console URL, the ingest URL, the person and the Organization, to the secrets file `solidtrace-token`, which the shells name in `SOLIDTRACE_TOKEN_FILE`, and the local-scope solidtrace MCP server of the checkout reads it from there with a `headersHelper`, so no file on the data disk holds it. A task **Run** and the dev environment of another person never get it. In code it is `dispatcherapi.DevEnvironmentToken`, and the wrapper's `tokenFile`.
_Avoid_: sign-in child, dev token

**Active Run**:
A **Run** that has an **Execution** waiting to start or working, or that waits on a person or an account limit, or whose PR is open.
_Avoid_: open run, running run

**Closed Run**:
A **Run** that can no longer continue, because its PR is merged or declined, or 30 days have passed since its last activity (the end of an Execution or a message it accepted). A Run that is done with no PR, failed or stopped is neither active nor closed.
_Avoid_: finished run, ended run

**Outcome row**:
One row in the **Dispatcher** for each PR of a **Run** that was merged or declined: the outcome, the seconds from the PR's opening to its merge or decline, the number of commits that people pushed to the PR after the agent's last commit, and a revert of it on the base branch, which the Dispatcher looks for every 6 hours for 14 days after a merge. A value that the forge does not give is "unknown", never zero, and so is the time of a decision from before the PR's opening. The author's email tells the agent's commits from those of people: a commit that a person makes on the VM in a **Take-over** counts as the agent's, and an amend of the agent's last commit does not count. A revert is found only by the text of its commit message (that of `git revert` or of GitHub's Revert button). When the PR is decided after its Run closed for no activity, the row comes up to a day later, and there is no row when that is more than 180 days after the close. A Run that recorded the decision of its PR before v0.36.0 has no row.
_Avoid_: PR outcome (that is only merged or declined), PR state, result row

**Runs board**:
The default view of the Runs page: a card for each **Active Run**, in the columns Needs you, Queued, Criteria, Design, Build, Final review, PR open and No stages. A Run that waits on a person is in Needs you, else a queued Run is in Queued, else a Run with an open PR is in PR open, else a Run is in the column of its **Run stage**. A **Dev environment** is not on it. The other view of the page is the List view. It is not the Build tickets board of one Run, which shows its **Build tickets**.
_Avoid_: Kanban, board (alone), Run board

**Execution**:
One time that a **Run** works on a machine, until it ends, waits for a person or an account limit, or is stopped. An answer, PR feedback or a take-over continues the Run in a new Execution. While the Run's agent owes a report (it has not reported, or a message came after its last report), the Execution waits for the agent's subagents that run in the background. A command that a subagent leaves running is a background task: the Execution does not wait for it.
_Avoid_: attempt, retry, allocation

**Dispatcher**:
The factory's service that queues **Runs**, starts their **Executions** and holds the factory's secrets.
_Avoid_: orchestrator, scheduler

**Factory**:
The part of SolidTrace that gives work to coding agents on the team's own machines, lets people steer them, and records each **Run** in SolidTrace. It is off until the operator turns it on, for each **Organization**: with no Dispatcher URL for the Organization in the Instance settings, Console has no Runs or Machines link in the sidebar or the palette, no Runs page, no Factory section in a **Project**, no Factory provider for an **Integration** and no Stop button, and a SolidTrace install runs no **Dispatcher**.
_Avoid_: agent platform, orchestrator

**Agent Project**:
The **Project** of an **Organization** that holds the **Agent sessions** of its **Runs**, its engineers' Agent sessions and Claude Code telemetry in a **Captured repository**, and the record of its Runs. It has at most one key, which sends only that telemetry.
_Avoid_: transcripts project, sessions project

**Captured repository**:
A repository whose engineers' **Agent sessions** and Claude Code telemetry an **Organization** records. An Admin lists it in the **Agent Project**'s settings as `host/workspace/name`, or `host/workspace/*` for a whole workspace, and each member can read the list and the Agent sessions. An Agent session in any other repository, or in no repository, never leaves the engineer's machine. Claude Code telemetry of any other repository, or of no repository, is dropped when it arrives.
_Avoid_: tracked repo, allowed repo

**Redaction pattern**:
A pattern of a credential that the server removes from each **Agent session** before it stores it: each character that the pattern matches becomes `*`, so each line keeps its length and stays valid. A default list is always on, and an **Instance admin** adds patterns. A pattern cannot match a quote or a backslash.
_Avoid_: scrub rule, secret filter

**Factory settings**:
A **Project**'s settings for the **Factory**: its repository and folder, the branch its Runs start from when none is given, which tracker tickets go to it, the Agent task list, and the mode of the **PR gate**. When the Agent task list is on, the agents of its Runs are told to keep a list of their **Agent tasks**. It is off by default. A **Run** keeps the values of its start, but not the mode of the PR gate: the mode at the time of each `solidtrace pr` call applies.
_Avoid_: factory config, factory.yaml

**Factory file**:
The file `.solidtrace/factory.toml` in a repository that says how the **Factory** works on it. It gives the machine kind, the setup command, the named check commands and the extra hosts that agents can reach. It also gives the time limits of an **Execution**, more patterns that a work-in-progress save leaves out, and the remote MCP servers of its task **Runs** (`[[mcp_servers]]`: a name, an `https` URL on the port 443 and headers). Its `[logs]` block says where the **Run Logs** go: the slug of the Project that gets them, its key as a Run secret, and the files to send. Each file is relative to the checkout. A header value and the `[logs]` key can name a **Run secret** of the **Project** as `${NAME}`; nothing else can. Each task Run gets these servers, whatever started it, and Squid lets it reach their hosts. A server cannot have the name `solidtrace`. Its `[environment]` block has the setup command of a **Dev environment** (it starts the background work and returns at once) and its idle and total limits. The **Dispatcher** reads it from the default branch only, from the **Project**'s folder first and then from the root, when it starts each Execution, so a change applies after a person merges it. A **Dev environment** reads it at its first Execution only: its later Executions, after a lost VM, use the same file. A file with an error fails the **Run** with the reason. An MCP server or a `[logs]` key that names a Run secret that the Project does not have also fails it.
_Avoid_: factory config, factory.yaml, Factory settings (those are in the Dispatcher)

**Run secret**:
A named value, such as `LINEAR_TOKEN`, that an Admin keeps on a **Project** for the MCP servers of its task **Runs**, such as a Linear API key, or for the key of its **Run Logs**. Its value has at least 8 characters and none of `"` `\` `<` `>` `&`, because the wrapper masks each value in what it sends, and JSON writes these characters in another form; a header value that is not secret stays in the **Factory file**. The **Dispatcher** keeps it encrypted, for the Project and not for its slug. The Dispatcher never gives it back: `solidtrace projects secrets list` and `solidtrace projects get` show only its name, who set it and when. But the agent of a task Run, and each member who starts the Run or takes it over, can read the value on the Run's VM; any member of the **Organization** can take a Run over, so give a secret no more access than you give each member. Only an Admin sets and deletes it, with `solidtrace projects secrets set` and `delete`; no MCP tool and no Console page can. A change applies to the next **Execution**.
_Avoid_: env var, MCP token (that is SolidTrace's own token of an Issue or Monitor Run), connection token

**Run Logs**:
The Logs of the containers and the listed files of a task **Run**'s machine. During each **Execution**, the wrapper sends them with a Vector to the **Project** that the **Factory file**'s `[logs]` names. Each has the Run's id. A failure of the Run Logs never fails the Run: a run event gives the reason. A **Dev environment** sends none. The Run page and `get_run` link to them.
_Avoid_: dev stack logs, factory logs, test logs

**Factory memory**:
The memory files that the **Runs** of a **Project** keep for its later Runs, as Claude Code keeps its auto memory on a local machine: one Markdown file for each memory, at most 200 files of at most 64 KiB each. The **Dispatcher** keeps each version of each file with its writer (the **Execution** of a Run, or a person) and makes the `MEMORY.md` index from the files. Each Execution of a task Run starts with the current files. A **Dev environment** does not get them. Each member of the **Organization** reads, adds, changes and deletes them in **Console**, and a change applies to the next Execution. Local sessions do not read or write it.
_Avoid_: agent memory, shared memory, MEMORY.md (that is only the index), CLAUDE.md (that is in the repository)

**Checkpoint**:
The work-in-progress save of an **Execution** that the wrapper pushes to the **Run**'s WIP ref at an interval (5 minutes unless the operator sets another), only when the work changed. A machine lost with no notice loses only the work after the last checkpoint, and a new Execution restores it.
_Avoid_: autosave, backup

**Webhook sender**:
A tool that starts **Runs** with signed requests to the **Dispatcher**'s generic webhook, with the secret that an Admin got when they made it. It belongs to one **Organization**, can be limited to some of its **Projects**, and is the actor of the Runs that it starts. A Log sender is not a Webhook sender.
_Avoid_: webhook client, integration (alone)

**Run artifacts**:
What a **Run** shows to prove its work: the checks that the factory's tool ran, with their results and the end of their output, and the files that the agent attached in the `artifacts/` folder of its **Agent session**.
_Avoid_: Evidence, proof, test results (alone), Artifact (for the checks)

**Cause report**:
What a **Run** that an **Issue** or a **Monitor** started found: the cause of the problem, and the Logs, the code and the steps that prove it. The agent sends it with its done report. Such a Run opens a PR only when a check proves the fix; with no PR, its cause report is its result. The **Dispatcher** posts an Issue Run's cause report on the Issue as a comment by "Factory".
_Avoid_: root cause analysis, RCA, diagnosis

**Take-over**:
A person's move from steering a **Run** by messages to working in its **Agent session** at a terminal. It continues the same Agent session in a new **Execution**. A person can also start a Run in a take-over: then no headless Execution runs first, and the Agent session starts at the terminal with the Run's prompt. A **Dev environment** is in a take-over from its start, by the person who started it: its terminal is a shell, with no Agent session, and it has no **Hand-back**.
_Avoid_: attach (for the take-over itself), hijack

**Attach**:
The act of putting your terminal on the terminal of a **Take-over** or the shell of a **Dev environment**, with `solidtrace attach` or the attach command that the **Dispatcher** gives. You leave the terminal with Ctrl-\: the take-over or the dev environment goes on. When you exit the **Agent session**, the take-over ends.
_Avoid_: connect, join, take over (for the attach)

**Run picker**:
The list in which a person selects a **Run** with the arrow keys and Enter, when a CLI command that takes one RUN_ID (`attach`, `env shell`, `env herdr`, `stop`, `hand-back`) gets none on a terminal. It lists the person's **Active Runs** that the command can use: the Runs that the person started or took over. A taken-over Run is in it only while the person holds its take-over. With one such Run, the command uses it, but `stop` always asks. With no terminal, the command prints the list and asks for a RUN_ID.
_Avoid_: Run selector, chooser

**Start step**:
One step of the start of a **Run**'s terminal, from the ask for the start until a person can **Attach**. There are seven, in this order: queued, VM created, placed, started, cloned, setup returned and shell ready. A start has only its own start steps: VM created only when the **Dispatcher** creates a VM for it, and cloned and setup returned only for a **Dev environment** (a **Take-over** goes from started to shell ready). The Dispatcher records the time of each; the wrapper sends the last three. The CLI shows them in its status block while it waits for the terminal (`solidtrace env start`, `start --interactive`, `take-over` and `attach`). For a Dev environment, the Run page and the MCP tool `get_run` show them too.
_Avoid_: step (alone), stage, phase

**Run stage**:
Where a whole **Run** is in a build with the `autobuild-feature` or `autobuild-feature-beta` skill: criteria, design, build, final_review or pr. The skill records the first three through the wrapper (`solidtrace stage`); the **Dispatcher** moves the Run to final_review when each **Build ticket** is done or dropped, and to pr when the Run opens its PR. A Run that uses neither has none. It is not a **Start step**, which is only the start of a terminal.
_Avoid_: step (alone), phase, status

**Build ticket**:
One small part of a build with the `autobuild-feature` or `autobuild-feature-beta` skill, with its own contract tests. Its stage is contract, build, verify, clean_up, review, fixing, done or dropped. `step.sh` keeps its stage and allows only the legal changes. In a **Run**, it also records each change with `solidtrace ticket`, and the Run page shows each ticket as a card. It is not a **Tracker ticket** (an item of the team's issue tracker) or an **Agent task** (a step in an agent's own list). The CLI command keeps the short name `ticket`.
_Avoid_: ticket (alone), task

**Subagent record**:
What the **Dispatcher** keeps of one subagent that the agent of a **Run** starts: its description, agent type and model, its start and end, and the **Build ticket** and role that its description names. The wrapper's hooks send these facts, and no prompt and no answer. It is not a part of the **Agent session**'s transcript.
_Avoid_: subagent log, agent record, worker

**PR gate**:
The check of the **Dispatcher** at each `solidtrace pr` call of a **Run**: what is missing before its PR, such as a **Review record** at the pushed commit, a decision on each of its findings, a passed check, or the end of each **Build ticket**. A **Project** has a mode. In `record`, the default, the gate only records what is missing, and the PR opens. In `enforce`, the Run's first PR does not open while something is missing, and the answer names each repair. It never refuses a call for a Run that has a PR. It reads facts that the agent's VM sends, and runs no check itself. Only an Admin sets the mode.
_Avoid_: would-refuse gate, merge gate, branch protection

**Hand-back**:
The end of a **Take-over** in which the person gives the **Run** back to the agent, with a message or none. The work that the person did not commit is saved, and a headless **Execution** continues the same **Agent session** with that work and the message, to its report and PR. Only the person who took the Run over, or an Admin, can hand it back. A take-over that is idle for the idle limit, and has no report, also ends as a hand-back, with the message that the person left.
_Avoid_: release, detach, give back (alone)

**Schedule**:
A **Project**'s trigger in the **Dispatcher** that starts a **Run** with its prompt at each fire time of its five-field cron expression, in its time zone. A member makes it, and can pause and continue it. A fire time while its last Run is an **Active Run** starts no Run.
_Avoid_: cron job, timer, scheduled task

**Trigger word**:
The word at the start of a comment that makes the comment a message to a **Run**: `/agent`, unless the operator sets another. A comment on the Run's tracker ticket or PR that starts with it continues the Run. It is not a mention. Only a person whom the team let in can steer a Run so: never the tracker connection's own identity, a bot, an integration or an outsider. The person who owns the API token of a forge connection can steer a Run on its PR.
_Avoid_: command, mention, slash command

## Relationships

- An **EventStore** accepts an **Event** through **Event ingest**
- **Event processing** derives one **Issue** for each stored **Event**, reading each **Project**'s Events from its **Processing cursor**
- An **EventStore** accepts **Logs** through **Log ingest**, one **Log batch** per request
- **Log processing** moves each **Project**'s **Log batches** into ClickHouse, reading them from its **Processing cursor**
- A **Project** has one **Log transform**, which **Log processing** runs on each of its **Logs** before storing it
- A **Project** owns many **Issues** and the keys used to submit **Events**
- A **Project** owns many **Logs**, submitted with the same keys as its **Events**
- A **Project**'s **Retention** decides when its **Logs** are deleted
- An **EventStore** accepts **Transactions** in the same envelopes as **Events**; **Span processing** stores each as its **Spans**
- A **Trace** joins the **Spans**, **Logs** and **Events** of one trace id across an organization's **Projects**
- A **Project**'s **Trace Retention** decides when its **Spans** are deleted
- A **Chart** draws one **Query**'s or **SQL query**'s table; the **Logs explorer** shows it above the table
- A **Dashboard** holds many **Charts**, each a saved **Query** or **SQL query** on a **Project** of the Dashboard's organization
- A **Dashboard** has an ordered list of **Dashboard filters**; each narrows the **Charts** whose **Query** or **SQL query** names it
- A **Dashboard** has an ordered list of **Sections**; a **Chart** is in one Section of its Dashboard or in none
- A **Dashboard** holds **Text blocks** on the same grid as its **Charts**; a Text block is in one **Section** or in none, and has no **Project** or **Query**
- A **Console** presents **Projects**, **Issues**, and **Integrations**
- **Integration notification** turns **Issue** changes into **Notifications**; each **Notification** belongs to exactly one **Integration**
- A **Monitor** runs a saved **Query** on a **Project** of its organization, and its changes become **Notifications** to its **Integrations**
- A **Threshold monitor**'s groups are **firing** or **ok**; a **Match monitor** reads the **Logs** of each new **Log batch**
- A **Threshold monitor**'s run is a **Hold** while **Log processing** is behind or after an **Ingest gap**. Its groups stay as they were
- An **Organization** has at most one **Monitor status Integration**, which is told when its **Monitors** do not run and when they run again
- The **Bin cache** keeps a **Chart**'s bins of hours that have ended, until **Log processing** or **Retention** changes their Logs
- The **Log file store** holds a **Project**'s **Logs** stored before the switch to ClickHouse, read with those stored since until **Retention** deletes them
- An **Invite** to an **Organization** makes someone without a password an **Invited** member, whom an **Invite link** lets set a password
- An **MCP server** call acts as the user of its **API token**, with what that user's role allows in the organization it acts on
- An **OAuth client** gets **OAuth tokens** under a **Grant**; an **MCP server** call with an OAuth token acts only in the Grant's **Organization**
- An **Instance admin** sets the install's email, which every **Organization**'s mail is sent with
- An **Organization** with **Require two-factor** admits only members who have **Two-factor**, with an **Authenticator app** or a **Passkey**
- An **Agent session** belongs to its **Organization**'s **Agent Project**; an engineer's own Agent session has no **Run**, and is recorded only in a **Captured repository**
- A **Review record** comes from the file that `solidtrace review record finish` writes in the folder of an **Agent session** (in an older Agent session, from its final reply). That file uploads with the Agent session. The Review record is in the same **Agent Project**, with the same **Retention**
- A **Review record** names the **Tracker tickets** of its PR, the newest result of each of their **Acceptance criteria** with the older ones, and the **Build decisions** of its sessions
- An **Acceptance criterion** that is not proved has a finding in the **Review record**; one that is moved names the **Build decision** that moved it
- An **Agent session** has the **Agent tasks** that its agent and its subagents keep with `solidtrace task`, in one file that uploads with the Agent session
- An **Agent session** has the **Artifacts** that its agent uploaded, and the PR body links to each of them
- The **Agent Project**'s **Artifact Retention** decides when its **Artifacts** are deleted
- The **Agent Project**'s key sends Claude Code telemetry as **Logs** of the Agent Project; only the telemetry of a **Captured repository** is kept
- A **Run** works in the repository that its **Project**'s **Factory settings** name, and its record is in the **Agent Project**
- A **Run** that reports done shows its **Run artifacts**; with no check that passed, it shows the flag "no artifacts"
- A **Run** has one or more **Executions**, and usually one **Agent session**, which each Execution continues
- A **Run** that uses `autobuild-feature` or `autobuild-feature-beta` has one **Run stage** and one or more **Build tickets**, each with its own stage; the Dispatcher keeps both, and the Run page shows them
- A **Run** whose PR was merged or declined has one **Outcome row** in the Dispatcher; `get_run` gives it, and no page shows it
- The **Dispatcher** starts each **Execution** of a **Run**; SolidTrace keeps the Run's record
- A **Dev environment** has one **Execution**, a **Take-over** by the person who started it, on a VM of its own that no other Run uses; after a lost VM, a new Execution continues it on the same VM, or on a new VM of its own with the same **Data disk**
- A **Data disk** belongs to one person, **Project**, base branch and machine kind; it is on one VM of a **Dev environment** at most, and the next Dev environment of the same key gets it

## Example dialogue

> **Dev:** "If we change **Event processing**, should the **Console** need to know about new fingerprint rules?"
> **Domain expert:** "No. **Event processing** should hide that and continue producing the right **Issue** for the **Project**."

## Flagged ambiguities

- "event store" was being used for both the Go tier and the Rails HTTP client; resolved: **EventStore** means the Go application, while the Rails client is just an adapter that talks to it.
- "derived columns" from `message` were asked for; resolved: they are ordinary **Attributes** that a **Log transform** sets. And "editable in the dashboard" meant a Console page in the **Project**'s settings, not a **Dashboard**.
- "session" was being used for a coding agent's conversation as well as a signed-in browser; resolved: **Session** stays the signed-in browser, and an agent's conversation is an **Agent session**.
- "run" was being used for one time an agent works on a machine and for the whole piece of work across stops; resolved: the whole piece of work is a **Run**, and each time it works on a machine is an **Execution**. A **Monitor**'s run and a **Chart** run are plain verbs, not a **Run**.
- "checkpoint" was being used for a **Processing cursor** and for the factory's save on an interval; resolved: a **Checkpoint** is only the factory's save, and EventStore's position in its stored Events stays the **Processing cursor**.
- "evidence" was being used for what a **Run** shows to prove its work, for the screenshots, videos and Markdown text files that prove a PR, and for the proof of a PR in its body and its **Review record**; resolved: a screenshot, a video, an HTML page or a Markdown text file that an agent uploads with `solidtrace artifact add` is an **Artifact**, and a Run's checks and attached files are its **Run artifacts**. "Evidence" is not a term, and "evidence" in a Review record is the events that show a finding or a confirmation.

# SolidTrace

Self-hosted error tracking, logs and traces, on one machine.

SolidTrace takes your application's errors and traces from Sentry's SDKs, and its Logs as JSON over HTTP. It groups the errors into Issues, links all three by trace id, and adds Dashboards, Monitors and an MCP server for agents. It runs as a few containers on one VM that you own.

SolidTrace is at version 0.x. It runs in production, but it is not yet hardened for production.

## Philosophy

- **One machine, scaled up.** For low to medium scale, a bigger machine beats a cluster. No replicas, no orchestration: fewer moving parts, less to maintain, less to go wrong.
- **Few parts.** Self-hosting Sentry means running many databases and services. SolidTrace is two services, the embedded databases SQLite and Pebble, and one ClickHouse server beside them.
- **Your data, your bill.** Hosted log tools charge by the volume you send. On your own VM, the cost is the VM, its disk and an optional bucket, and the data stays in your account.
- **A good tool to use.** A small architecture should not mean a rough UI.
- **Agents welcome.** Through MCP, an agent can query Logs, read Issues and build Dashboards and Monitors, as you would in the UI.

## What it does

- **Issues** from Sentry's SDKs, grouped, with comments and mentions.
- **[Traces](docs/traces.md)** from the same SDKs: a Performance page of slow requests and jobs, and a waterfall of each trace across Projects, with its Logs and Issues.
- **Logs** sent as JSON over HTTP, searched and charted with a [Query language](docs/logs/query-language.md) or [SQL](docs/logs/sql.md), shaped on arrival by a Log transform, and moved to an [S3 or GCS bucket](docs/logs/object-store.md) as they age.
- **Dashboards** with filters, and **[Monitors](docs/logs/monitors.md)** that notify by email, Slack or PagerDuty.
- **The Overview**: what came in, what was kept and what it costs.
- **An [MCP server](docs/mcp.md)** for Claude Code, Cursor and other agents.
- **[Agent sessions](docs/agent-sessions.md)** from your engineers' Claude Code: transcripts, a Fleet page that shows what each agent works on now, and a Review record of each PR's reviews.
- **An optional [Factory](docs/factory.md)** that gives work to coding agents on your own machines. It is off unless you install it on its own server VM.

## Scale

One machine goes a long way. A production install on a GCP n4a-highmem-2 VM (2 Arm vCPUs, 16 GB) ingests about **10 billion Logs a month**, 6.7 TiB as received: about 3,900 a second on average, 9,200 at the 99th percentile, and bursts of nearly 100,000 a second while shippers catch up after an outage. Its CPU averages 45%, and its memory is about 20% used.

It saves on egress too. Shippers compress those Logs to about 680 GiB a month on the wire. Sent to a hosted tool, that leaves the cloud as internet egress: about $81 a month at GCP's Premium Tier price. Sent to SolidTrace in the same region, it stays on the private network: free within a zone, and about $7 a month at most between zones.

## Install

On a Debian or Ubuntu machine, from the newest [release](https://github.com/Shankar1598/solid_trace/releases):

```bash
git clone --branch v0.27.3 https://github.com/Shankar1598/solid_trace.git
cd solid_trace
deploy/setup-gcp
```

The script asks a few questions, installs Docker if it is missing, and starts SolidTrace. Sign up as soon as it runs. The first user is the admin.

## Docs

- [Install and run](docs/install.md): HTTPS, users, email, upgrades, backups and high availability
- [Logs](docs/logs/README.md), [Traces](docs/traces.md) and [MCP](docs/mcp.md)
- [Agent sessions](docs/agent-sessions.md) and [the Factory](docs/factory.md)
- [Development](docs/development.md)
- [Release notes](docs/changelogs/)

## Licence

SolidTrace is free software under the [GNU Affero General Public License, version 3](LICENSE). You can run it, change it and self-host it. If you change it and let others use your version over a network, you must offer them your version's source.

Copyright © 2025–2026 Shankar Thyagarajan.

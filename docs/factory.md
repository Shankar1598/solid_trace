# The Factory: operator guide

The **Factory** gives work to coding agents on your own machines. A person, a tracker ticket, a schedule or a webhook starts a **Run**. The **Dispatcher** queues the Run and starts its **Executions**. Each Execution works on its own agent VM. SolidTrace keeps the record of each Run.

This guide goes from an empty server VM to a first Run. Read [Agent sessions](agent-sessions.md) for what people do with Runs.

On Google Cloud, the wizard `factory/setup/gcp-wizard` does these steps with you, from an empty project to a first Run that opens a PR on a Bitbucket test repository. It asks where the server runs (on the SolidTrace VM, or on a VM of its own), makes one agent VM and adds one Claude account. For each command, you choose: the wizard runs it, you run it yourself, or you skip it. It keeps its values in `~/.config/solidtrace-factory/gcp/values.env`, and it does not set up webhooks, autoscaling or take-over.

## What you install

| Part | Where | What it is |
|---|---|---|
| The Dispatcher | The server VM | One container, from the release's image `ghcr.io/shankar1598/solid-trace-dispatcher`, for amd64 and arm64. It keeps its state in one SQLite file. |
| Nomad | The server VM and the agent VMs | One server and one client for each agent VM. Nomad is not in any SolidTrace image (its licence is BSL). You install it from HashiCorp's packages. |
| The Nomad Autoscaler | The server VM | Optional. It adds and removes agent VMs ([Scaling](#scaling)). It is HashiCorp's image, not SolidTrace's. |
| Squid | The server VM | The only way out for the agent VMs. It allows only the hosts of an allowlist. |
| Caddy | The server VM | The public route to the Dispatcher's webhook listener. You can use your own load balancer in place of it. |
| The agent VM image | Each agent VM | You bake it with [the recipe](../factory/image/README.md). It has Claude Code, the wrapper, the agent CLI and the run user. |

The release has these files, beside the images:

| File | Use |
|---|---|
| `factory-bin-linux-amd64.tar.gz` | The wrapper (`factory-wrapper`) and the agent CLI (`solidtrace`), static, for the image recipe. |
| `factory-image-recipe.tar.gz` | The image recipe (`agent-vm.sh` and its `files/`). |
| `factory-SHA256SUMS` | The SHA-256 of the two archives. Check them with `sha256sum -c`. |

The reference configuration is in [`factory/reference/`](../factory/reference/README.md). Each file in this guide is there.

## Rules

- **No agent runs on the SolidTrace VM.** Agents use much CPU and memory. They must not slow the ingest of Logs. Never run a Nomad client there. The Dispatcher, the Nomad server and Squid go on a server VM of their own: an e2-small is enough. You can put them on the SolidTrace VM, beside Console, but then each download of an agent goes through that VM ([ADR 0019](adr/0019-agents-run-on-nomad-and-the-factory-is-a-separable-module.md)). They use about 1 GB of memory there. That VM then holds the agents' secrets, and its Nomad server can run code on each agent VM.
- **The factory is off unless you turn it on.** The files of a SolidTrace install (`deploy/`) have no part of the factory. A SolidTrace install with no Dispatcher URL (Settings → Instance) shows no part of the factory in Console: no Factory section, no Stop button and no Factory Integration provider. The Dispatcher itself refuses to start with no configuration.
- **The Dispatcher's API is never public.** It listens only on the private address that you give. Only the webhook listener is public, and it serves only `POST /webhooks/<kind>/<id>`.
- **One Run works on one VM.** The job of an Execution takes all the memory of the VM.

## The network

Agent VMs run code that an agent wrote. They can reach only the server VM.

| From | To | Port | Why |
|---|---|---|---|
| An agent VM | The server VM | 3128 | Squid. All internet traffic, and SolidTrace's ingest, goes through it. |
| An agent VM | The server VM | 4647 | Nomad's RPC. |
| An agent VM | The server VM | 7600 (the port of `DISPATCHER_LISTEN`) | The Dispatcher's private listener. |
| Google's IAP range (`35.235.240.0/20`) | An agent VM | 22 | ssh, for a take-over and for you. This is the only inbound connection. |
| The internet | The server VM | 443 | Caddy, for the webhooks. |
| The SolidTrace VM, and each engineer's machine | The server VM | 7600 | The Dispatcher's API: Console's calls and the `solidtrace` verbs. Use a private network or a VPN. |

Each other connection from an agent VM is refused. In particular, an agent VM does not reach Nomad's HTTP API (port 4646), SolidTrace's Console, production or staging.

- Each agent VM has a service account of its own, with **no roles** and no access scopes.
- The metadata and the startup script of an agent VM hold **no secrets**. Put the introduction token of the Nomad client in the VM's data directory, not in its metadata.
- The metadata server stays reachable. DNS goes through it.
- git over ssh is rewritten to HTTPS on the agent VM. The tools use `HTTPS_PROXY`, and the Docker daemon has its own proxy setting. The image recipe sets them.

An example for Google Cloud. Give the tag `factory-agent` to each agent VM and `factory-server` to the server VM. Change the network name and the server VM's address (`10.100.0.3`):

```sh
# The agent VMs: the only way out is the server VM, on three ports.
gcloud compute firewall-rules create factory-agent-egress-allow --network=factory --direction=EGRESS \
  --priority=1000 --action=ALLOW --rules=tcp:3128,tcp:4647,tcp:7600 \
  --destination-ranges=10.100.0.3/32 --target-tags=factory-agent
gcloud compute firewall-rules create factory-agent-egress-deny --network=factory --direction=EGRESS \
  --priority=2000 --action=DENY --rules=all --destination-ranges=0.0.0.0/0 --target-tags=factory-agent
# The agent VMs: inbound ssh from IAP only.
gcloud compute firewall-rules create factory-agent-ssh-iap --network=factory --direction=INGRESS \
  --priority=1000 --action=ALLOW --rules=tcp:22 --source-ranges=35.235.240.0/20 --target-tags=factory-agent
# The server VM: the three ports, from the agent VMs only.
gcloud compute firewall-rules create factory-server-from-agents --network=factory --direction=INGRESS \
  --priority=1000 --action=ALLOW --rules=tcp:3128,tcp:4647,tcp:7600 \
  --source-tags=factory-agent --target-tags=factory-server
# The server VM: webhooks (Caddy), and the Dispatcher's API from the SolidTrace VM.
gcloud compute firewall-rules create factory-server-webhooks --network=factory --direction=INGRESS \
  --priority=1000 --action=ALLOW --rules=tcp:443 --source-ranges=0.0.0.0/0 --target-tags=factory-server
gcloud compute firewall-rules create factory-server-from-solidtrace --network=factory --direction=INGRESS \
  --priority=1000 --action=ALLOW --rules=tcp:7600 --source-tags=solidtrace --target-tags=factory-server
# A service account with no roles, for the agent VMs. Do not grant it any role.
gcloud iam service-accounts create factory-agent --display-name="Factory agent VMs"
```

The VMs that you make from the image use `--service-account=factory-agent@PROJECT.iam.gserviceaccount.com --no-scopes`. The metadata server and its DNS stay reachable on Google Cloud when the rules deny all other egress. On another cloud, make the same rules with its tools.

## From an empty server VM to a first Run

You need: an Organization with Agent sessions turned on ([Agent sessions](agent-sessions.md)), where you are an Admin; an Instance admin for step 6; a Bitbucket Cloud repository and a token for it (an access token, or the Atlassian API token of an account: see step 10); and a Claude subscription account for each account of the pool.

### 1. Make the VMs and the network

Make the server VM (Debian 12, 2 vCPU and 4 GB or more) and put the rules of the section above in place. Note the server VM's private address (here `10.100.0.3`). Install Docker with its Compose plugin on the server VM.

### 2. Install and set up Nomad

1. Install Nomad 2.1.1 or later from HashiCorp's packages. It is the version that the local stack's tests use. The package puts its own `/etc/nomad.d/nomad.hcl` in place, which turns on a Nomad server **and** a Nomad client, and binds to `0.0.0.0`. Nomad merges all the files of `/etc/nomad.d`, and a `enabled = false` in another file does not turn them off. Empty the file: `: > /etc/nomad.d/nomad.hcl`. Do this before you start Nomad, and again after each upgrade of the package, if the package puts the file back.
2. Copy [`nomad/server.hcl`](../factory/reference/nomad/server.hcl) to `/etc/nomad.d/server.hcl`, and set `PRIVATE_IP`. Start Nomad (`systemctl enable --now nomad`).
3. Bootstrap the ACLs, and keep the management token: `nomad acl bootstrap`.
4. Make the node pool of each machine kind. A file `standard.pool.hcl` has `node_pool "standard" { description = "The standard machine kind" }`. Then run `nomad node pool apply standard.pool.hcl`.
5. Make the Dispatcher's token with the policy [`nomad/dispatcher-policy.hcl`](../factory/reference/nomad/dispatcher-policy.hcl):

   ```sh
   nomad acl policy apply factory-dispatcher dispatcher-policy.hcl
   nomad acl token create -name factory-dispatcher -policy factory-dispatcher -type client
   ```

   The policy lets the token register and dispatch the jobs of the Executions, and read jobs, allocations and nodes. It lets the token do nothing else.

### 3. Install Squid

1. Install Squid (`apt install squid`).
2. Make the allowlist directory, which the Dispatcher's container writes (the user of the container is 10001):

   ```sh
   install -d -o 10001 -g 10001 -m 755 /etc/squid/factory
   install -d -m 755 /etc/solid-trace-factory
   cp factory/reference/squid/allowlist.txt /etc/solid-trace-factory/default-allowlist.txt
   install -m 755 factory/reference/environment-vm /etc/solid-trace-factory/environment-vm
   cp factory/reference/squid/allowlist.txt /etc/squid/factory/allowlist.txt
   chown 10001:10001 /etc/squid/factory/allowlist.txt
   ```

   `default-allowlist.txt` is the default allowlist of the reference configuration. Edit it for your team. The Dispatcher writes `/etc/squid/factory/allowlist.txt` as this list, plus the hosts of SolidTrace, plus the extra hosts of each repository that a Project names. It changes the file when a Project or a factory file changes. `environment-vm` makes and deletes the VMs of the dev environments (the section "Environment pools"). The Dispatcher's container mounts it, also when you have no environment kind.
3. Copy [`squid/squid.conf`](../factory/reference/squid/squid.conf) to `/etc/squid/squid.conf`. Set `agent_net` to the subnet of the agent VMs. Set the `solidtrace_*` lines to the host and port of the ingest URL (`4443` with HTTPS, `4000` without), or delete them when the ingest uses port 80 or 443. The wrappers upload through Squid, and Squid refuses a request to a port that is not set here.
4. Make Squid reload when the allowlist changes: copy the two files of [`systemd/`](../factory/reference/systemd) to `/etc/systemd/system/`, then run `systemctl enable --now squid-allowlist.path`. Restart Squid.

### 4. Install Caddy

Install Caddy. Put [`caddy/Caddyfile`](../factory/reference/caddy/Caddyfile) in `/etc/caddy/Caddyfile`, with your public name. Caddy gets a TLS certificate for that name, and sends only `/webhooks/*` to the webhook listener (127.0.0.1:7601). Each other path gets 404. You can use your own load balancer with the same rule.

### 5. Make the Dispatcher's token in SolidTrace

An Admin of the Organization opens **Settings → API tokens & MCP**, and makes **The Dispatcher's token**. The token acts as that Admin. Keep it safe: it is the Dispatcher's only access to SolidTrace. When the Admin leaves the Organization, the token stops, and the factory stops until an Admin makes a new one.

### 6. Start the Dispatcher

1. Make a directory `/opt/solid-trace-factory` with [`docker-compose.yml`](../factory/reference/docker-compose.yml). Copy [`dispatcher.env.example`](../factory/reference/dispatcher.env.example) to `/etc/solid-trace-factory/dispatcher.env`, with mode 600.
2. Set the values: SolidTrace's URL, SolidTrace's **ingest URL** (`DISPATCHER_SOLIDTRACE_INGEST_URL`; it is `https://HOST:4443` on an install with HTTPS, `http://HOST:4000` on one without, and is not Console's URL), the Dispatcher's token (step 5), the Nomad address and token (step 2), the machine kinds, and the private listener's address. Make the encryption key with `openssl rand -base64 32`, and keep a copy of it away from the VM. With another key, the Dispatcher does not start.
3. Set `DISPATCHER_LISTEN` to the server VM's **private address** and a port, such as `10.100.0.3:7600`. Do not use a public address or `0.0.0.0`. The default, `127.0.0.1:7600`, is a safe address that no agent VM can reach.
4. Start it:

   ```sh
   cd /opt/solid-trace-factory
   SOLIDTRACE_VERSION=v0.23.0 docker compose up -d
   docker compose logs dispatcher
   docker compose exec dispatcher dispatcher version
   ```

   The log shows "the Dispatcher serves the private listener" with its address. With a missing or wrong value, the Dispatcher stops and names the value.
5. Check the API from the SolidTrace VM: `curl http://10.100.0.3:7600/api/v1/status`. It gives the version and says whether SolidTrace accepts the Dispatcher's token.

### 7. Turn on the factory in Console

An Instance admin opens **Settings → Instance**, and sets **Dispatcher URL** to the private URL that Console's server uses (here `http://10.100.0.3:7600`). Set **Dispatcher public webhook URL** (optional) to the public name of step 4. From now on, Console shows the Factory section of each Project, the Runs page, the Stop button and the Factory Integration provider. Clear the Dispatcher URL to turn them off again.

### 8. Add the subscription accounts

Each Execution uses one Claude subscription account of the pool. Add each account with the operator command, on the server VM. It stores the token encrypted:

```sh
claude setup-token                   # on a machine where you can sign in to the account; it prints a token
cd /opt/solid-trace-factory
docker compose exec dispatcher dispatcher accounts add alice@example.com    # paste the token, then press Enter
docker compose exec dispatcher dispatcher accounts list
docker compose exec dispatcher dispatcher accounts remove alice@example.com
```

`list` shows each account with its live Executions and its limit time, and never a token. A Run with no free account stays queued, and its page says why. The Dispatcher sees a change at its next look at the queue: you do not restart it.

### 9. Bake the agent VM image and start the agent VMs

1. Download the two archives of the release and `factory-SHA256SUMS`, and check them: `sha256sum -c factory-SHA256SUMS`.
2. On a Debian 12 build VM, as root: unpack `factory-bin-linux-amd64.tar.gz` into `/tmp/factory-bin`, unpack `factory-image-recipe.tar.gz` into a directory, and run the recipe there. The settings are in the [recipe's guide](../factory/image/README.md):

   ```sh
   FACTORY_PROXY_URL=http://10.100.0.3:3128 FACTORY_DISPATCHER_HOST=10.100.0.3 \
   FACTORY_BIN_DIR=/tmp/factory-bin ./agent-vm.sh
   ```

3. Install Docker and Nomad on the same image, and empty the package's `/etc/nomad.d/nomad.hcl` (`: > /etc/nomad.d/nomad.hcl`). If you leave it, the agent VM starts a Nomad server of its own, on `0.0.0.0`, beside the client. Make the image of the VM.
4. Make each agent VM from the image, with the tag `factory-agent` and the service account with no roles. Put [`nomad/client.hcl`](../factory/reference/nomad/client.hcl) at `/etc/nomad.d/client.hcl`, with the server's address and the node pool.
5. On the server VM, make an introduction token for the VM: `nomad node intro create -node-name VM_NAME -ttl 10m`. Put it in the file `client/intro_token.jwt` of the client's data directory, readable by root only. Do not put it in the metadata. The client registers, and `nomad node status` shows it as `ready` in its node pool.

The Dispatcher and the agent CLI of an agent VM must be of the same release, or the CLI at most three minor releases older. The Dispatcher refuses an older CLI with a message that names the minimum. For the first release after v0.28.0, the two must be of the same release: see Operate › Upgrade. A wrapper from before v0.28.0 does not know the hand-back. The Dispatcher refuses the hand-back of its take-overs. Bake the image again to use the hand-back. From v0.28.0, a take-over that is idle for the factory file's idle limit (30 minutes by default) ends, and its VM is free for other Runs. It ends as a hand-back, or with the outcome of its report when it has one. Before, a take-over that a person left held its VM until the total limit (8 hours by default). An older wrapper, or a wrapper with an older Dispatcher, keeps the take-over until the total limit.

### 10. Connect the forge and a Project

Each person uses their own machine with `solidtrace login` first. An Admin does these steps:

```sh
solidtrace login https://solidtrace.example.com
solidtrace connections set bitbucket-main --kind bitbucket --dispatcher http://10.100.0.3:7600 < bitbucket-token-file
solidtrace projects set my-project --repository bitbucket.org/workspace/name --connection bitbucket-main
```

A connection holds one of two kinds of token:

1. **An access token**: a workspace, project or repository access token, as in the example above. A repository access token reads one repository only. So it cannot clone the submodules of a repository when they are other repositories.
2. **The Atlassian API token of an account**, with the account's email:

   ```sh
   solidtrace connections set bitbucket-main --kind bitbucket --email bot@example.com < api-token-file
   ```

   Use it when the repository has submodules that are other repositories of the workspace, and the workspace has no Premium plan (so it has no workspace or project access token). The token reads each repository that the account can read, and the agent of each task Run can read the token: an agent that a prompt tricks can use it on each of those repositories, also in other workspaces. So give the account access only to the repositories that the factory needs. Make it in the account's Atlassian settings, as an API token with scopes for the app Bitbucket: `read:repository:bitbucket`, `write:repository:bitbucket`, `read:pullrequest:bitbucket` and `write:pullrequest:bitbucket`. The PRs and the comments of the factory then show that account as their author. The comments of that account on a Run's PR continue the Run, as the comments of each other person do. A comment that the agent of a Run posts with the token is also that account's comment: it can continue the Run, and Console shows that person as its sender. So an agent that a prompt tricks can continue its own Run again and again, with no person in the loop. To stop it, stop the Run, and use a dedicated account for the factory if the team has one. An API token has an expiry date of at most one year. Write down the date, and set a new token before it.

A save replaces the token and the email together: a save with no `--email` makes the token an access token again. `solidtrace connections list` shows the email of each connection that holds an API token.

The first Dispatcher verb needs `--dispatcher`. Later verbs use the same URL. Each Project can also be set in Console, in the Project's **Factory** section ([Agent sessions](agent-sessions.md)). Add `.solidtrace/factory.toml` to the repository when the Run needs a setup command, checks, more hosts or [MCP servers](#mcp-servers-in-runs) ([an example](../factory/reference/factory.toml)). It applies after a person merges it into the default branch.

### 11. Start the first Run

```sh
solidtrace start --project my-project "Add a test for the date parser"
```

The command prints the Run's id and its link in Console. On the Run's page, the state goes from queued to running. The Dispatcher starts a Nomad job. Nomad places it on an agent VM, and the wrapper starts the agent. When the agent is done, the Run shows its PR and its Run artifacts. If the Run stays queued, look at its reason on the Run's page, and at `docker compose logs dispatcher`.

## MCP servers in Runs

The agent of a task Run can use remote MCP servers, such as Linear's or Notion's. It uses a token that an Admin keeps for the Project. For example, a person puts a plan in a Linear issue or a Notion page, and starts a Run that reads it. The agent then updates the issue or the page as it works.

1. An Admin sets the token as a **Run secret** of the Project. The value goes on stdin, and the Dispatcher never gives it back:

   ```sh
   solidtrace projects secrets set my-project LINEAR_TOKEN < linear-api-key-file
   solidtrace projects secrets list my-project
   ```

   The list shows each name, who set it and when, and never the value. `solidtrace projects secrets delete my-project LINEAR_TOKEN` deletes it. A name is capital letters, digits and `_`, and starts with a letter. A value has at least 8 characters and none of `"` `\` `<` `>` `&`, because the wrapper masks each value in what it sends (see the mask below). JSON writes these five characters in another form, and the mask finds a value only as it is. Write a header value that is not secret, such as a team name, in the Factory file.

2. The repository's `.solidtrace/factory.toml` names the servers. `${NAME}` in a header value is the Run secret `NAME`:

   ```toml
   [[mcp_servers]]
   name = "linear"
   url = "https://mcp.linear.app/mcp"
   headers = { Authorization = "Bearer ${LINEAR_TOKEN}" }

   [[mcp_servers]]
   name = "notion"
   url = "https://mcp.notion.com/mcp"
   headers = { Authorization = "Bearer ${NOTION_TOKEN}" }
   ```

   - **Linear:** a Linear personal API key works in `Authorization: Bearer`, with no sign-in in a browser.
   - **Notion:** the server takes a Notion MCP token. A workspace owner makes it in Notion's Developer portal. Only the Business and Enterprise plans have it.

   The URL must be `https` on the port 443. Squid lets the Runs reach each server's host, with no `allowed_hosts` line for it. The name `solidtrace` is not permitted, because an Issue or a Monitor Run has SolidTrace's server with that name. The Dispatcher reads the file from the default branch only. So an agent cannot add a server, or send a secret to a new host, from its own branch.

Each task Run of the Project gets the servers, whatever started it. A person, a schedule, a tracker ticket, an Issue, a Monitor or a Webhook sender can start it. A take-over gets the same servers. A dev environment gets none. If a server names a Run secret that the Project does not have, the Run fails at its start with the reason.

**Give each secret the least access.** Text from outside can steer a Run's agent. An Issue, a Log, a tracker ticket or a webhook can tell it to do a thing with its tools. So give the agent a Linear API key of a bot user that sees only the agent's team. Give it a Notion MCP token of a workspace that holds only what agents need. The agent can read the values, because they are in its MCP configuration. So can each member who starts a Run of the Project or takes one over: a take-over's terminal runs as the agent's user on the Run's VM. Give a secret no more access than you give each member of the Organization.

**The mask.** Before the wrapper sends text out of the agent VM, it changes each character of each value to `*`. The length stays the same. The mask applies to:

- The uploaded Agent session: the transcript and the Run artifacts.
- The report, with the output of its checks.
- The PR's title and description.
- The Run's message events.
- The saves of the Factory memory.
- The [Run Logs](#run-logs). Vector masks each key, string and whole number of each Log before it sends it. A number with more than 19 digits is not masked. Vector also masks the account token, the forge token and the MCP token of the Execution, because each process of the agent can write them in a Log. The other uploads of this list mask only the Run secrets.

After the mask, the SolidTrace server removes each match of its Redaction patterns from the Agent session, before it stores it. It does this for each Agent session. The mask does not apply to the agent's commits. It does not stop the agent when the agent sends a value to a host that it can reach.

**A change applies at the next Execution.** A running Execution keeps the servers and the values that it got at its start. After an Admin deletes a Run secret, the next Execution of a Run that needs it fails.

**Revoke an old token at its provider.** The mask finds only the values that the current Execution got. After you replace or delete a Run secret, the mask does not find the old value. So when you rotate a token, revoke the old token at the provider, such as Linear or Notion.

## Run Logs

A task Run can send the output of its dev stack and its tests to SolidTrace, as Logs of a Project. A person or an agent can then read that output after the agent VM is gone. Each Execution sends:

- The output of each Docker container on the agent VM. One Run at a time uses a VM, so each container on it is the Run's.
- The lines of the files that `logs.files` lists, such as `log/test.log`, for a process that writes to a file and not to its output.

**Set it up.** Upgrade the Dispatcher and bake the agent VM image again first (see [Operate](#operate)).

1. An Admin makes a Project for the Run Logs, such as `run-logs`, in Console (Projects, then New project), and sets its Retention to 7 days. The Logs are of test runs, and 7 days is enough to look at a Run that failed some days before. Do not use the Agent Project: one Retention applies to its transcripts and to these Logs. Do not use the repository's own Project: its Monitors would fire on test errors.
2. The Admin copies a key of that Project (the Logs page of an empty Project shows it as `Authorization: Bearer <key>`, and the MCP tool `create_key` makes one). Then the Admin sets it as a [Run secret](#mcp-servers-in-runs) of the Project whose Runs send the Logs:

   ```sh
   solidtrace projects secrets set my-project RUN_LOGS_KEY < run-logs-key-file
   ```

3. The repository's `.solidtrace/factory.toml` on the default branch gets a `[logs]` block:

   ```toml
   [logs]
   project = "run-logs"                              # the slug of the Project that gets the Logs
   key = "${RUN_LOGS_KEY}"                           # the Run secret that holds that Project's key
   files = ["log/development.log", "log/test.log"]  # optional: paths or globs in the checkout
   ```

   `key` must be one `${NAME}` and nothing else. Each entry of `files` is relative to the checkout. An absolute path, a path with `..` or a glob that is not valid is an error of the file. A `**` must be a whole part of the path, such as `log/**/*.log`, not `log/**.log`. The Dispatcher reads the block from the default branch only, so an agent cannot send its Logs to another place from its own branch.

**Each Log** has the fields that the parse of its line gives: `time`, `level`, `message`, and the other fields of a JSON, Rails or logfmt line. It also has:

| Field | Value |
| --- | --- |
| `service` | the Compose service of the container, or `file` for a line of a file |
| `container` | the name of the container (Docker only) |
| `file` | the path of the file, relative to the checkout (files only) |
| `run_id`, `execution_id` | the Run and the Execution |
| `repository`, `branch` | the Run's repository and branch |

**How it works.** After the checkout, the wrapper starts one Vector for the Execution, as the agent's user, in a cgroup of its own. Vector sends the Logs to `/api/logs` through Squid. At the end, after the container step, the wrapper stops Vector and gives it at most 10 seconds to send the last lines. A take-over that keeps the checkout reads the files from their end, because the Execution before sent their earlier lines. On a VM with no Docker program, Vector sends only the files. Vector masks each Run secret and token of the Execution in each Log (see [the mask](#mcp-servers-in-runs)).

**The Run events** show what happened: `logs_started` (Vector sends the Logs), `logs_not_sent` (with `logs.reason`, for example a key that the ingest refused, or Vector that stopped early) and `logs_stopped` (with `logs.drain_seconds`, the time that Vector took to send the last lines and stop). `logs_stopped` has a `logs.reason` when Logs were lost: Vector did not stop in its time and the wrapper killed it, or the ingest refused some batches (for example `Unauthorized` after a change of the key, or `Payload Too Large`) and Vector dropped them.

**Read them** with the **Logs** link of the Run page. The link shows when an Execution of the Run had `[logs]`, also when nothing was sent: then the events say `logs_not_sent`. It opens the Logs explorer of the Project of the newest such Execution, with the Query `where run_id == "<run id>"`. Its range starts at the first Execution that had `[logs]` and ends at the end of the newest one, with one minute before and after. Over MCP, `get_run` gives `logs` with the Project, the Query and the range, and `query_logs` reads them. An exception: when the agent VM has a wrapper from before Run Logs, the Execution sends nothing and its `logs_not_sent` event says why, but the Run page shows no Logs link, and `get_run` gives `logs: null`.

**A Log keeps the time that its line gives.** A line with a time outside the range of the Run is not in the range of the link. For example, a test that freezes the clock writes lines with an old time. To find these Logs, query `where run_id == "<run id>"` with a wider range.

- **A Log failure never fails a Run.** When Vector does not start, or stops early, the Run continues, and `logs_not_sent` gives the reason.
- **A missing Run secret fails the Run at its start**, with the reason, as it does for an MCP server.
- **Dev environments send no Run Logs.** They get no Run secrets.
- **A limit of 2 MB each second.** The Run Logs go to the same ingest as the Logs of production. So each Vector sends at most 2 requests of at most 1 MB each second. When a Run writes more, Vector reads its lines more slowly, and the Logs that it did not send in the 10 seconds of the end are lost (`logs_stopped` says so). The Retention of the Project limits the storage. This limit stops a noisy Run, not an agent that attacks: the agent can read the Logs key on its VM, as it can read each Run secret, and send to the ingest with it. EventStore has no limit for each key. So give the Logs key to a Project that holds only Run Logs, and delete the key if a Run misuses it. A Vector that is lost with its VM loses the Logs that it did not send.
- **Run Logs are data, not proof.** Each agent that can read the Logs key can write Logs with any `run_id`. So a Run's Logs can hold lines that another Run wrote. Read them as you read text from outside, such as an Issue.
- **End each line with a newline, and append to a file.** Vector does not send the last line of a file until it has a newline. When a command writes a file again from its start, such as `bin/test > log/test.log`, Vector does not send the new lines. Use `>>`, or a new file name for each run.

## Scaling

Steps 1 to 11 make the agent VMs by hand. For more than a few Runs at one time, let the **Nomad Autoscaler** add and remove them. This part is optional, and the local factory stack has no autoscaling.

How it works:

- Each machine kind has one Nomad node pool and one managed instance group (MIG) of agent VMs.
- The Autoscaler looks at the memory that Nomad allocated in each node pool (the Nomad APM, the query `percentage-allocated_memory`). Each Run takes all the memory of its VM, so this is the share of busy VMs. The target is 70%: with all VMs busy, it adds VMs. With a few busy, it removes the VMs that are not busy.
- It removes only a VM that has no allocation (the `empty` node selector). It never ends a Run to save a VM.
- You set the minimum and the maximum number of VMs of each kind. The first team uses 1 and 10.
- A Run that Nomad cannot place on a VM (the pool is at its maximum, or Spot capacity is short) waits in the queue. Its page says "waiting for a VM". After 10 minutes, the Dispatcher writes one warning Log (file `dispatcher`, the message starts "a Run waited more than 10 minutes for a VM", with the attributes `factory.run` and `factory.execution`). Make a Monitor on it.

### The instance template

The template is the same for Spot and standard VMs, except for the provisioning model. The Dispatcher, the wrapper and the Runs are the same on both. The example makes a Spot template. Change the image, the machine type, the network and the project:

```sh
gcloud compute instance-templates create factory-agent-standard-spot \
  --machine-type=e2-custom-4-12288 --image=factory-agent-image --image-project=PROJECT \
  --network=factory --subnet=factory --no-address --tags=factory-agent \
  --service-account=factory-agent@PROJECT.iam.gserviceaccount.com --no-scopes \
  --provisioning-model=SPOT --instance-termination-action=DELETE --preemption-notice-duration=120s
```

- **Spot:** `--provisioning-model=SPOT`, with the termination action `DELETE` and a notice of 120 seconds (`--preemption-notice-duration=120s`; `preemptionNoticeDuration` in the REST API). Google takes the VM back after the notice. The wrapper sees the notice, saves the Run's work, and a new Execution on a new VM continues it.
- **Standard:** `--provisioning-model=STANDARD`, and leave out the termination action and the notice. Use it when Google takes back Spot VMs too often. The wrapper still saves the work every 5 minutes.
- The metadata and the startup script hold no secret (the section "The network"). Each new VM needs an introduction token for its Nomad client before the client starts (step 9, item 5). A group cannot ask you for one: give the token with your own infrastructure code, in the client's root-only file, never in the metadata. This reference configuration does not do it for you.

Make one MIG for each kind, from its template. Do not turn on Google's own autoscaler for it: the Nomad Autoscaler sets the size.

```sh
gcloud compute instance-groups managed create factory-agents-standard \
  --template=factory-agent-standard-spot --size=1 --zone=europe-west1-b
```

### Change between Spot and standard

1. Make a second template, with the other provisioning model.
2. Point the group at it, with an opportunistic update, so that Google does not replace a VM that works on a Run:

   ```sh
   gcloud compute instance-groups managed rolling-action start-update factory-agents-standard \
     --version=template=factory-agent-standard --type=opportunistic --zone=europe-west1-b
   ```

3. Each VM that the group makes from now on is of the new model. The Autoscaler removes the old VMs when they are idle, and makes new ones when it needs them.

### Set up the Autoscaler

1. Make its Nomad token on the server VM with the policy [`nomad/autoscaler-policy.hcl`](../factory/reference/nomad/autoscaler-policy.hcl):

   ```sh
   nomad acl policy apply factory-autoscaler autoscaler-policy.hcl
   nomad acl token create -name factory-autoscaler -policy factory-autoscaler -type client
   ```

2. Give the server VM's service account the right to resize the groups and to delete their VMs (for example `roles/compute.instanceAdmin.v1` on the project). The Autoscaler reads its credentials from the metadata server.
3. Copy [`autoscaler/autoscaler.hcl`](../factory/reference/autoscaler/autoscaler.hcl) to `/etc/nomad-autoscaler/autoscaler.hcl` and set the server VM's address. Copy [`autoscaler/policies/standard.hcl`](../factory/reference/autoscaler/policies/standard.hcl) to `/etc/nomad-autoscaler/policies/`, one file for each machine kind: change the name of the policy, `node_pool` (the kind's name), `mig_name`, `project` and `zone`.
4. Put the line `NOMAD_TOKEN=` and the token in `/etc/solid-trace-factory/autoscaler.env` (owner root, mode 600). Start it with [`autoscaler/docker-compose.yml`](../factory/reference/autoscaler/docker-compose.yml): `docker compose -f docker-compose.yml up -d`.
5. Look at `docker compose logs`. A policy that the Autoscaler refuses is in the log, with the reason.

### Set the minimum and the maximum

The `min` and `max` of the policy file of each kind are the minimum and the maximum number of VMs of that kind. Change them, and restart the Autoscaler (`docker compose restart autoscaler`).

- A minimum of 1 keeps one VM ready, so that the first Run does not wait for a VM to start (about two minutes). A minimum of 0 costs nothing when idle, and the first Run waits.
- Runs over the maximum wait in the queue, and give the warning Log after 10 minutes. If you see the warning often, raise the maximum.
- Keep the maximum under what your Google Cloud quota allows.

### The fallback policy

If the Nomad APM does not scale a group in your cluster (cluster check 4 of the build fails), use [`autoscaler/fallback/standard.hcl`](../factory/reference/autoscaler/fallback/standard.hcl) in place of the main policy. It reads the busy VMs from Prometheus, with the pass-through strategy. It needs Nomad's metrics in your Prometheus, and the `apm "prometheus"` block of `autoscaler.hcl`.

## Environment pools

A dev environment is a person's shell on a new VM of a dev pool, with no agent. Each dev environment gets its own VM, and the VM is deleted when the environment ends. The VM boots from a new disk of the image, and has the data disk of the person, Project, base branch and kind, which keeps the workspace, the home and the Docker data from one dev environment to the next (step 6). The Dispatcher makes and deletes these VMs and disks itself, with three commands of yours. The Nomad Autoscaler does not scale a dev pool: it cannot add a VM to a pool that has none. How a person starts, attaches to and stops a dev environment is in [Work in a dev environment](agent-sessions.md#work-in-a-dev-environment).

1. **The kind.** Add an environment kind to `DISPATCHER_MACHINE_KINDS` as `name=memory:environment:max`, such as `dev-us-east1=30000:environment:15`. The memory is what the task reserves (all of the VM). The Dispatcher refuses a start when the kind has `max` dev environments that are not ended, with the VMs of ended dev environments that are not deleted yet (a delete that fails, or a save at the end that runs) in the count. A data disk with no VM (step 6) is not in the count: the maximum counts VMs. Only dev environments go to an environment kind, and a task Run never does.
2. **The node pool.** Make the Nomad node pool of the kind's name, as in step 2 (`nomad node pool apply`). Nomad registers a job only in a node pool that exists, and the pool has no node until the first dev environment.
3. **The three commands.** Set `DISPATCHER_ENVIRONMENT_CREATE`, `DISPATCHER_ENVIRONMENT_DELETE` and `DISPATCHER_ENVIRONMENT_DISK_DELETE`. The Dispatcher runs each with `sh -c`, in its container, after it replaces `{vm}` with the VM's name, `{kind}` with the kind's name, `{data_disk}` (in the create) with the name of the VM's data disk, and `{disk}` (in the disk delete) with the name of a data disk. The Dispatcher refuses a create command with no `{data_disk}`. The VM's name is `env-<run id>`, and `env-<run id>-2`, `-3` and so on for a VM that replaces a lost one (step 5): lowercase letters, digits and `-`, at most 63 characters. A new data disk has the name `data-<run id>` (`-2` for a second new disk of the same Run). With an environment kind and no command, the Dispatcher does not start: with no disk delete, each data disk costs money for ever.
   - The Dispatcher runs the create when the dev environment is queued. It runs the delete when the environment ended and its Execution ended, after the wrapper saved the work. These ends are a stop, the idle or the total limit, and a failed start. It also runs the delete of a lost VM that a new VM replaced, also when the create of the new VM fails. It runs the disk delete when the keep time of a data disk with no VM ended (step 6).
   - **Exit 0 is done.** A create of a VM that exists and a delete of a VM that does not exist must exit 0. Any other exit is a failure: the Run keeps the command's output (its exit status when it has no output), and the Dispatcher runs the command again each minute until it exits 0. The first failure of each command writes a warning Log (file `dispatcher`, the attributes `factory.run` and `factory.vm`, or `factory.disk` for a disk delete). A create that waits (step 4) writes none. Each member sees the Run's reason and the Log, so they never have the command line, which can have a secret of yours: do not let your command write a secret to its output. A command runs at most 10 minutes: then the Dispatcher kills it, and runs it again at the next minute. Give each network call of your command a time limit. The reference script ends in at most about 9 minutes. When you remove the last environment kind, keep `DISPATCHER_ENVIRONMENT_DELETE` and `DISPATCHER_ENVIRONMENT_DISK_DELETE` until the Dispatcher deleted each VM and each data disk: with no delete command, the delete fails, and the Dispatcher tries it again each minute.
   - The Dispatcher also runs, after a restart, each create and delete that did not run.
4. **The VM.** The VM's Nomad node name must be the VM's name, in the node pool of the kind. Nomad's default node name is the host name, which is the instance's name on Google Cloud. The Dispatcher places the environment's Execution only on that node. Until it joins, the Run is "waiting for a VM", with the warning Log after 10 minutes. When the create command fails, the Run's reason (on its page, in `get_run` and in the CLI) has the command's error: "waiting for a VM: its create command failed, and the Dispatcher tries it again each minute: <error>". An error that starts with `waiting for ` is a wait, not a failure, such as the reference script's `waiting for Spot capacity in <zone>`: the reason is then "waiting for a VM: <error>", and the wait writes no warning Log. The Dispatcher's own waits read the same: the wait for the delete of the old VM that has the data disk (step 5), and the wait for the default branch of the Project's repository when the Run names no base branch and the repository has no default branch yet. A forge error at the read of the default branch, such as a token that is not valid, is a failure. When no VM joined in `DISPATCHER_ENVIRONMENT_START_WAIT` (a Go duration, `30m` when you set none), the dev environment ends with that reason and a warning Log, and the Dispatcher deletes its VM. The VM's Nomad client needs an introduction token, as an agent VM does (step 9). It must keep its Nomad state on the boot disk, so that it joins again after a restart.
5. **A lost VM.** A lost machine does not end a dev environment. The Dispatcher queues it again for the same VM. The Run is "waiting for the VM to come back".
   - **The VM comes back.** The VM comes back with its data disk. The wrapper keeps the checkout, the run user's home and the Docker data. It does not clone and does not restore. It runs the setup command again, which starts the stack on the old data. The new shell says that the VM came back.
   - **A new VM with the old disk.** The VM does not come back in `DISPATCHER_ENVIRONMENT_RETURN_WAIT`. This is a Go duration, `15m` when you set none. Then the Dispatcher deletes the VM and makes a new VM for the same Run. The new VM gets the data disk of the old VM (step 6). The wrapper keeps the checkout, the home and the Docker data, as on a VM that came back. So the database state stays. The new shell says that the VM did not come back. It also says that the changes outside the data disk are gone, such as the packages that the person installed.
   - **The limits.** A return does not count toward the 3 lost machines in a row of a task Run. A VM that is lost 4 times in a row before the shell is ready ends the dev environment. Each later Execution of a dev environment uses the factory file of its first Execution. It does not read the factory file from the forge again. When the Runner cannot start a later Execution, the dev environment stays queued. The Dispatcher tries again each minute. Only failures in a row for the return wait end the dev environment.
6. **The data disk.** Each VM of a dev environment has a data disk, read-write: the persistent disk of one person, Project, base branch and kind. The create command gets its name as `{data_disk}`. The Dispatcher gives a VM the disk of the Run's own earlier VM. Else it gives the free data disk of the same person, Project, base branch and kind that was used last. Else it gives a new disk. `--fresh` always gets a new disk. The delete of the VM keeps the data disk. The Dispatcher deletes a data disk with the disk delete command when no VM had it for `DISPATCHER_ENVIRONMENT_DISK_KEEP`. This is a Go duration, `720h` (30 days) when you set none. The Dispatcher never deletes a disk that a VM has.
   - **The VM mounts it.** The image has the boot unit `factory-data-disk.service` (the recipe [factory/image/agent-vm.sh](../factory/image/agent-vm.sh)). The unit asks the metadata server whether the VM has a disk with the device name `data`. Then it waits up to 60 seconds for its link. A VM with no data disk, such as an agent VM, mounts nothing. An empty disk gets ext4 on the whole device, with the label `factory-data` and no partition table. So it has no root partition that the kernel could take as the root. A disk is empty when `blkid` finds nothing on it and its first MiB is zeros. The unit mounts the disk at `/var/lib/factory-data`. It mounts the disk's folders at `/workspace`, the run user's home, `/var/lib/docker` and `/var/lib/containerd`, before containerd, Docker and Nomad start. At the first use, the home gets a copy of the image's home. Nomad requires the unit. When the disk does not come, or `blkid` cannot identify it, or its format or mount fails, Nomad does not start. Then no Execution writes to the boot disk, and the error is on the VM's serial console. The unit starts at boot by itself. containerd and Docker want it and start after it, also when you start Nomad later, so their data never goes to the boot disk. Your own image must have the unit too. Bake it with the recipe, or copy the unit and its script and enable the unit. Then copy the drop-ins `factory-data-disk.conf` of `containerd.service.d`, `docker.service.d` and `nomad.service.d`.
   - **What a data disk holds.** The person's checkout with the files that git ignores, the home and the Docker data. The wrapper keeps the secrets of each Execution on a tmpfs mount (in memory), such as the person's Personal Bitbucket token. So they are never on the disk, also when a VM is lost before its end deletes them. A wrapper that cannot mount a tmpfs, such as on the local stack, keeps them on the disk and writes that to its log. The logins that a person makes in the home with a CLI (such as `gh auth login`) stay on the data disk. A person with the rights on disks, snapshots or images in the dev pool's project can read each data disk. So give these rights only to the Dispatcher's service account and to the operator.
   - **The next dev environment.** The data disk can have a checkout with the mark of an earlier Run. Then the wrapper keeps that checkout as the person left it. It keeps the branch, the changes that are not committed and the files that git ignores. It does not clone, does not restore the last work-in-progress save, and does not pull the base branch. It keeps the home and the Docker data too, and marks the checkout with the new Run. The shell's first line tells that the checkout, the home and the Docker data of the earlier Run are as the person left them. Then the setup command runs as usual. The save at the end saves the kept checkout to the WIP ref of the new Run.
   - **A kept checkout that the wrapper cannot use well.** The wrapper never deletes a kept checkout, and the person always gets the shell. A checkout can have no Project's folder, for example when the person checked out a branch without it. Then the shell starts in the checkout's root, and the setup command does not run. The shell's note tells why. The wrapper can fail to write the mark, for example when a `.git/config.lock` stayed after a lost VM. Then it writes a warning to its log, and the checkout keeps the mark of the earlier Run.
   - **A checkout with no mark.** A clone that did not end has no mark of a Run. A checkout that the person cloned again by hand has none too. The wrapper moves such a checkout to `<checkout>.unmarked-<UTC time>`, next to it. The home and the rest of the workspace stay. The shell's note tells where the checkout went. Then the wrapper clones and restores the last save, as on a new data disk. A task Run always starts with an empty workspace and home.
   - **A new data disk.** The first dev environment of the key gets a new data disk. A second dev environment at the same time and `--fresh` get one too. On a new data disk, the wrapper clones and restores the last save when there is one. `--fresh` restores nothing.
   - **The git settings.** The wrapper writes its git settings to `~/.gitconfig.factory` at each start. They are the credential helper of the forge's git URL, git over ssh rewritten to HTTPS, and the name and email of commits. The token of the helper stays on the tmpfs mount. `~/.gitconfig` includes the wrapper's file once, at its start, and the wrapper keeps the rest of `~/.gitconfig`. So the person's settings stay, such as aliases or the settings of `gh auth setup-git`. When a setting is in both files, the person's setting wins.
   - **The setup command and the database.** The Docker data, with the database of the dev stack, stays on the data disk. So the next dev environment of the key finds the database as the person left it. A setup command that restores a database snapshot must do it only when the database has no data. Else it replaces the person's data at each start.
   - **A setup command that fails.** The person still gets the shell. Its first line says that the setup command failed, with its exit status and the path of its output on the VM. The data disk keeps the data that made the setup fail, so the setup of each next dev environment of the key can fail the same way. The person fixes the cause in the shell, or starts with `--fresh`. A stop or a limit during the setup ends the dev environment, as before.
   - **The cost.** Each person has one data disk for each Project, base branch and kind that they used in the last 30 days. They have one more for each dev environment that ran at the same time as another of the same key, or that started with `--fresh`. A disk costs its size at the price of its type, until its delete 30 days after its last use. The size is `FACTORY_ENVIRONMENT_DATA_DISK_SIZE` of the reference script, 100 GB when you set none. The type is `FACTORY_ENVIRONMENT_DATA_DISK_TYPE`, `pd-balanced` when you set none. A shorter `DISPATCHER_ENVIRONMENT_DISK_KEEP` or a smaller disk costs less. The boot disk is deleted with its VM.

On Google Cloud, use one regional managed instance group (MIG) for each environment kind, with the kind's name:

- **No autoscaler policy** on the group, of Google or of Nomad. The commands set its size. In Terraform, ignore the group's target size (`lifecycle { ignore_changes = [target_size] }`), or each apply deletes the dev environments' VMs.
- **Spot VMs with a stateful boot disk that is deleted with the VM.** The instance template has the provisioning model `SPOT`, the termination action `STOP` and a notice of 120 seconds. The agent VMs' template has the same (the section "The instance template"). The template has only the boot disk, from the image with the data disk's boot unit (step 6). The group's stateful policy has the boot disk with the delete rule `ON_PERMANENT_INSTANCE_DELETION` (`stateful_disk { device_name = ..., delete_rule = "ON_PERMANENT_INSTANCE_DELETION" }`). So when Google takes a VM back, the group makes it again with the same name, boot disk and data disk. The delete command deletes the boot disk with the VM. The data disk is not in the stateful policy. The create command gives it to each VM in the VM's per-instance configuration, with auto-delete `NEVER`. So the delete keeps it, and only the disk delete command deletes it (step 6). In the notice, the wrapper makes the work-in-progress save. A later dev environment of the key restores it when it gets a new data disk.
- **No autohealing.** With a health check, the group makes a VM again from a new disk. A dev VM that does not come back is the Dispatcher's work (step 5).
- **Its own service account**, not the agent VMs' account: it reads the dev pool's images, data and keys, and nothing else.
- **Its own subnet and firewall rules**, as for the agent VMs (the section "The network"), with the inbound ssh that the people's attach needs.
- **ssh and attach on each dev VM only for its starter.** A dev VM holds the Personal Bitbucket token of the person who started the dev environment, in a file that the run user's git reads. Each person who can log in to the VM can read that token: the attach is as the run user, and a person with sudo reads each file. So give the ssh login and the attach on each dev VM only to the person who started it. On Google Cloud, give OS Login on each instance (`roles/compute.osLogin` on the instance, not on the project or the subnet) to its starter only, and do not give `roles/compute.osAdminLogin`. A login to the dev pool for all developers lets each one read the token of each other one.
- **The server VM's service account** calls four methods on each dev group: `instanceGroupManagers.get` (the zones of the group), `instanceGroupManagers.createInstances`, `instanceGroupManagers.deleteInstances` and `instanceGroupManagers.listManagedInstances`. Give the account only these permissions, for example in a custom role:
  - `compute.instanceGroupManagers.get` (for `get` and `listManagedInstances`) and `compute.instanceGroupManagers.update` (for `createInstances` and `deleteInstances`), with an IAM condition on the names of the dev groups. The name of each group is the name of its environment kind, for example `dev-us-east1`.
  - `compute.regionOperations.get`, for the wait on each operation.
  - For the data disks: `compute.disks.create`, `compute.disks.get` (the check that a VM used a disk), `compute.disks.delete`, and likely `compute.disks.use` (the group attaches the disk that the create gives it). Give them with an IAM condition on the disk names: `resource.name.extract("/disks/{name}").startsWith("data-")`. The Dispatcher names each data disk `data-<run id>`. The condition matches every disk with such a name in the project, so keep other disks with such names out of the dev pool's project.
  - `compute.disks.list` (the lookup of a disk in the region's zones) and `compute.zoneOperations.get` (the wait on a disk's operation), with no condition. Google checks a list on the project, not on a disk. A list gives the names of the disks, not their data.
  - Likely `roles/iam.serviceAccountUser` on the dev pool's service account, because the group makes the VM with that account.

  Do not give `roles/compute.instanceAdmin.v1` on the project for this. No check on Google Cloud proved these yet: the disk permissions, `compute.disks.use`, the condition on `compute.disks.create` and `roles/iam.serviceAccountUser`. The test of the reference script proves only the calls that it makes. Check them at the first create on a real group.
- **git 2.38 or later** on the dev VM's image. The restore of a save on a branch that moved after the save uses `git merge-tree --write-tree`, which came in git 2.38.

The reference script [`environment-vm`](../factory/reference/environment-vm) makes and deletes the instance `{vm}` in the group of the kind, and deletes the data disk `{disk}`. It calls the Compute Engine API with `curl` and the server VM's token from the metadata server. The Dispatcher's image has `curl`, and it has no `gcloud`. It waits for each of Google's operations. Each command ends in at most 570 seconds: a command that is not done then fails, and the Dispatcher runs it again. A lookup that fails is a failure, not an absent instance or disk. Step 2 of the install copies it to `/etc/solid-trace-factory/environment-vm`, and the reference `docker-compose.yml` mounts it in the Dispatcher's container.

- **The create** makes the data disk `{data_disk}` when the region does not have it. The new disk is empty, in the zone of the group that the disk's name gives: its `cksum` modulo the count of zones. So new disks go to each zone. The create gives the disk to the group in the VM's per-instance configuration (device name `data`, auto-delete `NEVER`). So the group makes the VM in the disk's zone. Then the create waits until Google made the VM, and exits 0. A create of a VM that Google made exits 0 at once.
- **No Spot capacity in the disk's zone.** Google may not make the VM in about 2 minutes, or its last try may have only errors that say the zone has no capacity. Then the group keeps the VM and tries again. These errors are `ZONE_RESOURCE_POOL_EXHAUSTED`, `ZONE_RESOURCE_POOL_EXHAUSTED_WITH_DETAILS`, `REGION_RESOURCE_POOL_EXHAUSTED_WITH_DETAILS`, `POOL_CAPACITY_INSUFFICIENT` and each code with `STOCKOUT` (the function `capacity` of the script).
  - A disk that a VM used holds the person's files, so it stays in its zone. The create fails with an error that starts `waiting for Spot capacity in <zone>`, which the Run's reason shows. The Dispatcher runs the create again each minute until Google made the VM, or until the start wait ends. The person can stop the dev environment and start it with `--fresh`, which gets a new disk.
  - A new disk that no VM used is empty. The create removes the VM from the group and deletes the disk. Then it makes the disk and the VM in the next zone of the group.
  - Each other error of the last try fails the create with the error's codes, and the create does not move the disk.
  - A create that is not done in 570 seconds fails with the codes of the errors that it saw.
- **The delete** removes the VM from the group and waits until the group no longer has it: then the data disk is free for the next VM, and the group deleted the boot disk. A delete of a VM that the group does not have exits 0.
- **The disk delete** deletes the data disk `{disk}` in a zone of the region. A disk delete of a disk that the region does not have exits 0.

Set:

```sh
DISPATCHER_ENVIRONMENT_CREATE=/etc/solid-trace-factory/environment-vm create {vm} {kind} {data_disk}
DISPATCHER_ENVIRONMENT_DELETE=/etc/solid-trace-factory/environment-vm delete {vm} {kind}
DISPATCHER_ENVIRONMENT_DISK_DELETE=/etc/solid-trace-factory/environment-vm delete-disk {disk} {kind}
FACTORY_ENVIRONMENT_POOLS=dev-us-east1=us-east1 dev-us-west1=us-west1
FACTORY_ENVIRONMENT_DATA_DISK_TYPE=pd-balanced
FACTORY_ENVIRONMENT_DATA_DISK_SIZE=100
```

`FACTORY_ENVIRONMENT_POOLS` gives the region of each kind's group. `FACTORY_ENVIRONMENT_DATA_DISK_TYPE` and `FACTORY_ENVIRONMENT_DATA_DISK_SIZE` (in GB) give the type and the size of a new data disk; the values above are the defaults. A change applies to new disks only. With `gcloud` in your own image, the same steps are:

```sh
gcloud compute disks create {data_disk} --zone=<a zone of the group> --type=pd-balanced --size=100GB
gcloud compute instance-groups managed create-instance dev-us-east1 --instance={vm} --region=us-east1 \
  --stateful-disk=device-name=data,source=projects/<project>/zones/<the zone>/disks/{data_disk},auto-delete=never
gcloud compute instance-groups managed delete-instances dev-us-east1 --instances={vm} --region=us-east1
gcloud compute disks delete {disk} --zone=<the disk's zone> --quiet
```

`gcloud` does not exit 0 for a disk or an instance that is already there, or for one that is not there: wrap it so that these exit 0, and so that a create waits for the VM and does not move a disk that a VM used.

## Operate

- **Upgrade:** set `SOLIDTRACE_VERSION` to the new release. Copy the new release's `factory/reference/environment-vm` to `/etc/solid-trace-factory/environment-vm` (`install -m 755 factory/reference/environment-vm /etc/solid-trace-factory/environment-vm`): the reference `docker-compose.yml` mounts it in the Dispatcher's container, also when you have no environment kind, and Docker makes a directory at a mount path that has no file. Then run `docker compose pull && docker compose up -d`. The Dispatcher changes its database by itself. Bake a new agent VM image with the same release's archives.
  For the first release after v0.28.0, upgrade the Dispatcher and the agent VM image together. In that release, the wrapper's report names its files in the field `artifacts`, not `evidence`. A wrapper and a Dispatcher of different releases refuse the reports of each other.
  For the first release after v0.29.3, bake the agent VM image again after you upgrade the Dispatcher. An older wrapper does not give the agent the [MCP servers](#mcp-servers-in-runs) of the Factory file: the Dispatcher fails each Run whose Factory file has an MCP server until the image has the new wrapper.
  For the release with `hc attach` (see [The take-over setting](#the-take-over-setting)), bake the agent VM image again after you upgrade the Dispatcher. Change a `DISPATCHER_TAKE_OVER_ATTACH` that ends with `hc connect` to `-t ... hc attach {terminal}`. The Dispatcher now makes the attach command, with the VM and the zone from Nomad and the run user from the wrapper. A take-over on an older wrapper's VM has no attach command, and an older image refuses `hc attach`. The upgrade also clears the attach command of each Execution that started before it, because the older wrapper sent that command, not your template. So `solidtrace attach` cannot attach to a take-over or a dev environment that runs during the upgrade. Tell the people to stop each such dev environment (`solidtrace stop RUN_ID`) and start a new one: the stop saves the work that they did not commit, and the new dev environment restores it. A CLI of this release runs only an attach command from a Dispatcher of its release: with an older Dispatcher, it prints the command and does not run it.
  For the release with [Run Logs](#run-logs), bake the agent VM image again after you upgrade the Dispatcher: the image installs Vector, and the Run Logs of an older wrapper are not sent (a `logs_not_sent` event says why). Add `[logs]` to a Factory file only after the Dispatcher runs that release: an older Dispatcher refuses the unknown key `logs`, and then each Run of that repository fails at its start.
- **Back up:** the Docker volume `solid-trace-factory_dispatcher-data` (the SQLite file) and the encryption key. Without the key, the secrets in the database are lost.
- **Stop all work:** stop a Run with `solidtrace stop RUN_ID`, or the whole factory with `docker compose stop`.
- **Turn the factory off:** clear the Dispatcher URL in Settings → Instance, and stop the Dispatcher. A SolidTrace install is as it was before.
- **Logs:** the Dispatcher writes its own events as Logs in the Agent Project (file `dispatcher`), and its process log to `docker compose logs dispatcher`.

## The settings

[`dispatcher.env.example`](../factory/reference/dispatcher.env.example) lists each setting of the Dispatcher with its meaning. `dispatcher accounts` and `dispatcher version` are the two commands of the binary, and the image's entry point runs them.

### The take-over setting

`DISPATCHER_TAKE_OVER_ATTACH` is the command that attaches a person to the terminal of a take-over or of a dev environment. `solidtrace take-over`, `solidtrace start --interactive`, `solidtrace env start` and `solidtrace attach` run it on the person's computer with `sh -c`, and `get_run` and the Run page show it. The Dispatcher makes it for each Execution from the template, with these names:

- `{vm}`: the VM, as Nomad names the node of the Execution's allocation.
- `{zone}`: the VM's zone, the node's `platform.gce.zone` attribute in Nomad. Off GCE, it is empty.
- `{run_user}`: the run user.
- `{terminal}`: the hc terminal, `take-over` or `shell` (a dev environment).

The person runs the command on their computer, so the agent must not choose what it does or where it connects. The agent's run user is in the `docker` group, so an agent can become root on its VM and send the wrapper's calls with the VM's workload identity. So the command comes from your template only, and the Dispatcher takes the VM and the zone from Nomad, for the allocation that holds the caller's workload identity. The wrapper sends only the run user. The Dispatcher refuses a run user that is not only letters, digits, `.`, `_` and `-`, or that has more than 255 of them. Root on a VM can change the attributes that its Nomad client reports, such as the zone. So when Nomad gives a VM or a zone that is not such a name, the Execution has no attach command. The CLI runs the command only when it reaches the Dispatcher over `https`, on the person's own computer, or over the tailnet with no proxy: over plain `http` on another network or through a proxy (`HTTP_PROXY`), a person who can change the traffic can change the command. For any other Dispatcher URL, the CLI prints the command and says why. A headless Execution has no terminal and no command.

Put `{zone}` and `{run_user}` only in an argument, such as `--zone {zone}` or `sudo -u {run_user}`, never in a host name such as `{vm}.{zone}.example.com`. Root on a pooled VM can change the zone that the node reports, and the wrapper sends the run user. In a host name, the agent could then choose the host that the person connects to.

The default is `ssh -t {vm} sudo -u {run_user} hc attach {terminal}`. On Google Cloud, the agent VMs have no public address, and their names and zones change. Use IAP:

```
DISPATCHER_TAKE_OVER_ATTACH=gcloud compute ssh {vm} --project PROJECT --zone {zone} --tunnel-through-iap --strict-host-key-checking=no -- -t sudo -u {run_user} hc attach {terminal}
```

- `-t` is necessary: `hc attach` needs a terminal.
- `--strict-host-key-checking=no` is a correct addition: a Spot VM comes back with new host keys, and the IAP tunnel already authenticates the connection to the VM.
- A person who uses the Herdr app adds the VM with `hc machine add --via` and the same command, with `hc connect` in place of `hc attach {terminal}`. `hc connect` speaks the hc protocol, and shows nothing in a terminal.

The image's take-over rule lets the access group run exactly `hc attach take-over`, `hc attach shell` and `hc connect` as the run user (see the [recipe's guide](../factory/image/README.md#the-take-over-rule)).

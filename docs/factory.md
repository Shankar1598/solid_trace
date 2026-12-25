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
| `factory-bin-linux-amd64.tar.gz` | The wrapper (`factory-wrapper`) and the agent CLI (`solidtrace`), static, and the folder `marketplace` with the release's solidtrace plugin, for the image recipe. |
| `factory-image-recipe.tar.gz` | The image recipe (`agent-vm.sh` and its `files/`). |
| `factory-SHA256SUMS` | The SHA-256 of the two archives. Check them with `sha256sum -c`. |

The reference configuration is in [`factory/reference/`](../factory/reference/README.md). Each file in this guide is there.

## Rules

- **No agent runs on the SolidTrace VM.** Agents use much CPU and memory. They must not slow the ingest of Logs. Never run a Nomad client there. The Dispatcher, the Nomad server and Squid go on a server VM of their own: an e2-small is enough. You can put them on the SolidTrace VM, beside Console, but then each download of an agent goes through that VM ([ADR 0019](adr/0019-agents-run-on-nomad-and-the-factory-is-a-separable-module.md)). They use about 1 GB of memory there. That VM then holds the agents' secrets, and its Nomad server can run code on each agent VM.
- **The factory is off unless you turn it on.** The files of a SolidTrace install (`deploy/`) have no part of the factory. An Organization with no Dispatcher URL (Settings → Instance) sees no part of the factory in Console: no Factory section, no Stop button and no Factory Integration provider. The Dispatcher itself refuses to start with no configuration.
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

You need: an Organization with Agent sessions turned on ([Agent sessions](agent-sessions.md)), where you are an Admin; an Instance admin for step 7; a Bitbucket Cloud or GitHub repository and a token for it (see step 10); and a Claude subscription account for each account of the pool.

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

An Admin of the Organization opens **Settings → API tokens & MCP**, and makes **The Dispatcher's token**. The token acts as that Admin. So each Artifact that a task Run uploads shows that Admin as its uploader ([Artifacts from a task Run](agent-sessions.md#artifacts-from-a-task-run)). Keep it safe: it is the Dispatcher's only access to SolidTrace. When the Admin leaves the Organization, the token stops, and the factory stops until an Admin makes a new one.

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

An Instance admin opens **Settings → Instance**. Under **Factory Dispatchers**, in the row of the Organization that this Dispatcher serves, set **Dispatcher URL** to the private URL that Console's server uses (here `http://10.100.0.3:7600`). Set **Dispatcher public webhook URL** (optional) to the public name of step 4. From now on, Console shows that Organization the Factory section of each Project, the Runs page, the Machines page, the Stop button and the Factory Integration provider. Clear the Dispatcher URL to turn them off again. A Dispatcher serves one Organization: give each Organization that uses the factory its own Dispatcher, and its own row. The Instance admin need not be a member of the Organization: the row shows the Dispatcher's status also then.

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
solidtrace connections set bitbucket-main --kind bitbucket < bitbucket-token-file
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

A repository on GitHub (`github.com/owner/name`) needs a connection of the kind `github`:

```sh
solidtrace connections set github-main --kind github < github-token-file
solidtrace projects set my-project --repository github.com/owner/name --connection github-main
```

The token is a fine-grained personal access token (Settings → Developer settings → Fine-grained tokens). When an organization owns the repository, make the token on a dedicated account for the factory, and give that account the Write role on the repository, not Maintain or Admin. A fine-grained token cannot reach a repository that another user owns. So when a user owns the repository, the owner makes the token, and the token acts as the owner. It is better to move such a repository into an organization. As its resource owner, choose the owner of the repository: a user or an organization. Give it access to only that one repository, with these permissions: Contents (read and write), Pull requests (read and write) and Metadata (read). An organization can make a token wait for the approval of an organization owner before the token works: get that approval before you set the token. The connection takes no `--email`. The PRs of the factory show the token's owner as their author. A fine-grained token has an expiry date: write it down, and set a new token before it. The agent of each task Run can read the token, so give it access to no other repository.

With Contents (read and write), the token can also push to the default branch, merge a PR and publish a release. An agent that a prompt injection controls can then change `.solidtrace/factory.toml` on the default branch, for example to add a host or an MCP server for the next Run, or publish a release that a release workflow builds. So add repository rulesets, and do not let the token's account bypass them:

- On the default branch: require a PR before each merge, with one approval. Turn on "Dismiss stale pull request approvals when new commits are pushed" and "Require approval of the most recent reviewable push", so that a push of the agent after an approval needs a new approval of a person. Block force pushes.
- On the tags of your releases (for example `v*`): restrict creations, updates and deletions. Only the people who release can bypass this ruleset. When the token acts as the owner, give this ruleset no bypass, and turn it off only while a person releases.
- In the repository's settings, turn on immutable releases, so that nobody can change the assets of a published release.

With these permissions, a Run cannot push a change to `.github/workflows`: GitHub refuses the push of the Run's branch, and gives the reason in the error. To let Runs change workflows, an Admin also gives the token the Workflows permission (read and write). This is a choice, and the default is no: with that permission, a commit of an agent can change the CI of the repository, such as what it runs and with which secrets. With no Workflows permission, a person pushes each change to the workflows.

The kind of the connection must be the forge of the repository: the Dispatcher refuses a GitHub repository with a Bitbucket connection, and the reverse. A comment on a GitHub PR does not continue a Run, because the factory has no GitHub webhooks yet: start Runs from the CLI, MCP or Console. Dev environments work only on Bitbucket Cloud repositories, because they clone with the person's Personal Bitbucket token. The Dispatcher refuses the start of a dev environment of a GitHub repository.

Each Dispatcher verb uses the Dispatcher URL that step 7 sets for the Organization of the sign-in. The CLI gets it from SolidTrace at each command. To use another Dispatcher for one command, give `--dispatcher URL`. Each Project can also be set in Console, in the Project's **Factory** section ([Agent sessions](agent-sessions.md)). Add `.solidtrace/factory.toml` to the repository when the Run needs a setup command, checks, more hosts, [MCP servers](#mcp-servers-in-runs) or [a model and an effort](#the-model-and-the-effort-of-runs) ([an example](../factory/reference/factory.toml)). It applies after a person merges it into the default branch.

### 11. Start the first Run

```sh
solidtrace start --project my-project "Add a test for the date parser"
```

The command prints the Run's id and its link in Console. On the Run's page, the state goes from queued to running. The Dispatcher starts a Nomad job. Nomad places it on an agent VM, and the wrapper starts the agent. When the agent is done, the Run shows its PR and its Run artifacts. If the Run stays queued, look at its reason on the Run's page, and at `docker compose logs dispatcher`.

## The PR gate

At each `solidtrace pr` call of a Run, the Dispatcher looks for what is missing before a PR: a Review record at the pushed commit with a review run and no undecided finding, a clean check that passed at that commit, and the end of each Build ticket. [Agent sessions](agent-sessions.md#the-pr-gate) has each item. It records the result on the Run, and the Run page shows it. Each Project has a mode:

- `record`, the default: the PR opens also when items are missing.
- `enforce`: the first PR of a Run does not open while an item is missing. The agent gets each missing item with its repair, does the repairs and runs the same `pr` call again. The pushed branch stays. A call for a Run that already has a PR is never refused.

An Admin sets the mode in the Project's **Factory** section in Console, with the MCP tool `update_project` (`pr_gate`), or with the CLI:

```sh
solidtrace projects set my-project --pr-gate enforce
```

With only `--pr-gate`, the other settings stay. The mode at the time of the `pr` call applies, also to the Runs that already run. Each member reads it in Console, with `solidtrace projects get`, and with the MCP tool `get_project_setup`.

Before you set `enforce`, bake the agent VM image of this release, and let some Runs open their PR in `record`. Look at what their Run pages say that the gate would refuse. An agent VM image that is older than the PR gate does not send these facts, so it cannot pass `enforce`: each first `pr` call of its Runs is refused. The agent of a task Run decides what its VM sends, so the gate is a check of the factory's process, not a security boundary. To stop a merge, use the branch rules of the forge.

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

**The mask.** Before the wrapper sends text out of the agent VM, it changes each character of each value to `*`. The length stays the same. The mask finds a value only as it is written. It does not find an escaped form, such as `&amp;` for `&` in an HTML page. The mask applies to:

- The uploaded Agent session: the transcript and the Run artifacts.
- The captions and the text files of [`solidtrace artifact`](agent-sessions.md#artifacts-from-a-task-run). An image or a video does not change.
- The report, with the output of its checks.
- The PR's title and description.
- The Run's message events.
- The saves of the Factory memory.
- The [Run Logs](#run-logs). Vector masks each key, string and whole number of each Log before it sends it. A number with more than 19 digits is not masked.

In the Run Logs, and in the captions and the text files of Artifacts, the mask also applies to the account token, the forge token and the MCP token of the Execution, because each process of the agent can write them there. For the other items of this list, the mask applies only to the Run secrets.

After the mask, the SolidTrace server removes each match of its Redaction patterns from the Agent session, before it stores it. It does this for each Agent session. The mask does not apply to the agent's commits. It does not stop the agent when the agent sends a value to a host that it can reach.

**A change applies at the next Execution.** A running Execution keeps the servers and the values that it got at its start. After an Admin deletes a Run secret, the next Execution of a Run that needs it fails.

**Revoke an old token at its provider.** The mask finds only the values that the current Execution got. After you replace or delete a Run secret, the mask does not find the old value. So when you rotate a token, revoke the old token at the provider, such as Linear or Notion.

## The repository's plugins in Runs

A task Run gets the Claude Code plugins that the repository enables, as a person who opens the repository in Claude Code gets them. The agent can then use their skills, agents, hooks and MCP servers.

**What the wrapper reads.** Before the agent starts, the wrapper reads `.claude/settings.json` in the Project's folder of the checkout (the folder where the agent starts; Claude Code reads the settings of that folder only). It takes each plugin of `enabledPlugins` whose value is `true`, and the marketplace of each one from `extraKnownMarketplaces`. Two marketplaces need no entry: `claude-plugins-official` (the wrapper adds `anthropics/claude-plugins-official`) and `anthropic-plugin-directory` (Claude Code has it). For example:

```json
{
  "enabledPlugins": { "pstack@cursor-plugins": true, "frontend-design@claude-plugins-official": true },
  "extraKnownMarketplaces": { "cursor-plugins": { "source": { "source": "github", "repo": "cursor/plugins" } } }
}
```

The wrapper adds a marketplace of the source `github` (with its `ref`), `git` (with its `ref`), `url`, `directory` or `file`. A relative `path` is a path in the Project's folder, so a marketplace can be in the repository.

**The plugin cache.** Each agent VM keeps the plugins in `/var/cache/factory/claude-plugins`, with one folder for each set of marketplace sources. When a plugin is not in the cache, the wrapper installs it one time, as the agent's user, with the Run's Claude account (the plugins of the Anthropic Directory need a sign-in): `claude plugin marketplace add` and `claude plugin install`, with a limit of 2 minutes. When the cache already knows the marketplace, the wrapper runs `claude plugin marketplace update <name>` in place of the add: a second add does not get the marketplace's new commits, so a plugin that the marketplace added later would not be found. An Execution that starts during the install waits for it, and does not install again. Then each Execution starts the agent with one `--plugin-dir` for each plugin, and installs nothing. The plugin of a `directory` marketplace loads from that folder, so a marketplace in the repository gives the Run's own branch. An install of a few plugins takes about 5 to 10 seconds. A Run that finds its plugins in the cache waits less than a tenth of a second.

- **A VM keeps the version of its install.** A new commit of a marketplace does not reach the Runs of a VM that has the plugin (it reaches a plugin that the VM does not have yet). A new VM installs again. To change the version at once, give the marketplace a new `ref`: that is a new cache folder. Or delete `/var/cache/factory/claude-plugins` on the VMs.
- **The agent can write the plugin cache.** The cache belongs to the agent's user (the run user), as each folder of `/var/cache/factory`. So a Run can change the plugins that a later Run of another repository of the same Organization on the same VM loads at its start. Each Organization has its own VMs, so a Run cannot change the plugins of another Organization's Runs. Give the factory only repositories whose members you trust, as for the other caches.
- **The plugins load as `<name>@inline`.** `--plugin-dir` does not install a plugin. So an `enabledPlugins` policy of your organization, and the policy of the Anthropic Directory, do not apply to the plugins of a task Run.
- **A plugin that fails never fails a Run.** The Run continues with the plugins that loaded. The `plugins` Run event gives `plugins.loaded` and `plugins.failed`, with the reason of each failure (for example, a marketplace that is not in `extraKnownMarketplaces`, or a host that Squid refuses). The Run page shows them. The cache records each failed install with its time, and the Executions of the VM do not try that plugin again for 15 minutes: its reason is then "its install failed at <time> (<reason>). The wrapper installs it again from <time>". So a marketplace host that is slow or down, or a plugin that never installs, adds its wait (up to 2 minutes) to one Execution in 15 minutes, not to each Execution and take-over. When a marketplace host does not answer, only the plugins of that marketplace fail: the plugins that installed load. To try a failed plugin at once, delete `/var/cache/factory/claude-plugins` on the VM.
- **The solidtrace plugin comes from the image.** A task Run does not need it: the wrapper uploads the Agent session and opens the PR. When a repository enables `solidtrace@solidtrace`, the wrapper loads the copy of the image, of the same release as the wrapper, with no install.
- **Take-overs get them too. Dev environments do not:** the person installs plugins in Claude Code there, as on their own computer. In a take-over, Claude Code also reads the checkout's `enabledPlugins`, but a plugin that `--plugin-dir` gives loads one time, as `<name>@inline`, also after the person installs it from its marketplace (measured with Claude Code 2.1.325).

- **The skills find the other plugins.** Claude Code does not copy a `--plugin-dir` to its plugin cache. So the wrapper gives the agent the folders in `SOLIDTRACE_PLUGIN_DIRS`, separated by `:`, and the solidtrace plugin's skills find pstack there with `solidtrace-pstack`, in the plugin's `bin/` folder ([Agent sessions](agent-sessions.md#the-system-prompt-and-the-first-message-of-a-run)).
- **The Run shows what Claude Code loaded.** The `harness_loaded` Run event of each headless Execution comes from the first `system/init` event of Claude Code. It has `harness.model`, `harness.effort`, `harness.plugins` (each name with its version), `harness.skills` and `harness.agents`. `harness.effort` is the effort that the wrapper gave: the Run's choice, else the `effort` of the factory file. It is empty when neither gives an `effort`: then the repository's settings or the default of the account apply. The Run page and `get_run` show the event.

**The allowlist.** Squid must let the agent VMs reach the hosts of the plugins:

- To install: `github.com` (the marketplaces on GitHub, and the plugins of the Anthropic Directory, which come from `github.com/anthropics/claude-plugins-official`) and `api.anthropic.com` (the Directory's catalog). The default allowlist has both (`.github.com`).
- Another marketplace or plugin can name another git host in its `source`. Add that host.
- When the agent works: the hosts of the plugins' MCP servers, for example `api.githubcopilot.com` for the `github` plugin, and `registry.npmjs.org` for a server that `npx` starts (such as `playwright`). Add a host with `allowed_hosts` in the repository's Factory file, or in your default allowlist. A server whose host Squid refuses does not connect, and the agent works without it.

## The model and the effort of Runs

A task Run's agent uses the model and the effort of the repository's `.claude/settings.json` (`model` and `effortLevel`), else the default of the Run's Claude account. The repository's `.solidtrace/factory.toml` can name them, and then they apply over the settings:

```toml
model = "opus"   # an alias (opus, sonnet, haiku, fable) or a model id
effort = "xhigh" # low, medium, high, xhigh or max
```

The Dispatcher gives them to the wrapper in the Task. The wrapper starts the harness with `--model` and `--effort`: headless, in a take-over and on a resume. A key that is not there gives no flag. The Dispatcher refuses a `model` with a space, a `model` that starts with `-`, and an `effort` that is not one of the five. The `harness_loaded` Run event shows the model that Claude Code used.

**The choice of one Run.** `solidtrace start --model sonnet --effort high PROMPT`, and the `model` and `effort` arguments of the MCP tool `start_run`, select the model and the effort of one task Run. The Run keeps its choice for each of its Executions: headless, in a take-over, after a hand-back or a message, and after a lost VM. The Run's choice has priority over the factory file, for each key separately. Thus with `--model sonnet` only, the Run uses the factory file's `effort`. The Dispatcher checks the values as it checks the keys of the factory file. A dev environment takes no model and no effort. A Dispatcher from before this change refuses a start with a model or an effort, so upgrade the Dispatcher first.

**Upgrade first.** A Dispatcher from before v0.33.0 refuses a factory file with these keys, so each Run of the repository fails. A wrapper from before v0.33.0 ignores them, so its Runs use the default model with no warning. Add the keys only after you upgrade the Dispatcher and bake the agent image of v0.33.0. After a repository has the keys, do not roll the Dispatcher back to a version before v0.33.0.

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

- With the main policy, the minimum must be 1 or more. It reads the memory of the pool's VMs, so a pool with no VM stays at no VM, and its Runs wait for ever. A minimum of 1 also keeps one VM ready, so that the first Run does not wait for a VM to start (about two minutes).
- For a pool that goes down to no VM when no Run works, use [the Prometheus policy](#the-prometheus-policy) with a minimum of 0. No VM costs money while the pool is idle, and the first Run waits about two minutes for its VM, or up to one minute more when the pool changed its size in the last minute (the policy's `cooldown`).
- Runs over the maximum wait in the queue, and give the warning Log after 10 minutes. If you see the warning often, raise the maximum.
- Keep the maximum under what your Google Cloud quota allows.

### The Prometheus policy

The Prometheus policy, [`autoscaler/prometheus/standard.hcl`](../factory/reference/autoscaler/prometheus/standard.hcl), reads the Dispatcher's count of Executions, not the memory of the VMs. So a pool can start from no VM. Use it for a pool with a minimum of 0, and also when the Nomad APM does not scale a group in your cluster (cluster check 4 of the build fails).

- The Dispatcher gives the count at `GET /metrics` on its private address (`DISPATCHER_LISTEN`), as the gauge `solidtrace_factory_executions`. It counts the Executions of task Runs that the Runner has and that did not end, for each agent kind, with the label `placed`: `false` for an Execution that waits for a VM, and `true` for one on a VM. Dev environments are not in it. The route has no token, as `/api/v1/status`, and gives only these counts.
- The policy wants one VM for each Execution of its kind, between `min` and `max` (the pass-through strategy). When an Execution ends, the Autoscaler removes a VM that has no allocation.

1. Copy [`autoscaler/prometheus.yml`](../factory/reference/autoscaler/prometheus.yml) to `/etc/nomad-autoscaler/prometheus.yml`. Give one target for each Dispatcher of the server VM, with the address of its `DISPATCHER_LISTEN`.
2. In `/etc/nomad-autoscaler/autoscaler.hcl`, remove the `#` from the lines of the `apm "prometheus"` block.
3. Copy the policy to `/etc/nomad-autoscaler/policies/`, in place of the main policy of the kind. Change it as in step 3 of [Set up the Autoscaler](#set-up-the-autoscaler), and also set the kind's name in its query (`machine_kind="standard"`).
4. In the Autoscaler's directory, start Prometheus, and restart the Autoscaler: `docker compose --profile prometheus up -d`, then `docker compose restart autoscaler`.
5. Check the count. This gives two results for each agent kind of each Dispatcher:

   ```sh
   curl -sG http://127.0.0.1:9090/api/v1/query --data-urlencode 'query=solidtrace_factory_executions'
   ```

## Environment pools

A dev environment is a person's shell on a new VM of a dev pool, with no agent. Each dev environment gets its own VM, and the VM is deleted when the environment ends. The VM boots from a new disk of the image, and has the data disk of the person, Project, base branch and kind, which keeps the workspace, the home and the Docker data from one dev environment to the next (step 6). The Dispatcher makes and deletes these VMs and disks itself, with three commands of yours. The Nomad Autoscaler does not scale a dev pool: it cannot add a VM to a pool that has none. How a person starts, attaches to and stops a dev environment is in [Work in a dev environment](agent-sessions.md#work-in-a-dev-environment).

1. **The kind.** Add an environment kind to `DISPATCHER_MACHINE_KINDS` as `name=memory:environment:max`, such as `dev-us-east1=30000:environment:15`. The memory is what the task reserves (all of the VM). The Dispatcher refuses a start when the kind has `max` dev environments that are not ended, with the VMs of ended dev environments that are not deleted yet (a delete that fails, or a save at the end that runs) in the count. A data disk with no VM (step 6) is not in the count: the maximum counts VMs. Only dev environments go to an environment kind, and a task Run never does.
2. **The node pool.** Make the Nomad node pool of the kind's name, as in step 2 (`nomad node pool apply`). Nomad registers a job only in a node pool that exists, and the pool has no node until the first dev environment.
3. **The three commands.** Set `DISPATCHER_ENVIRONMENT_CREATE`, `DISPATCHER_ENVIRONMENT_DELETE` and `DISPATCHER_ENVIRONMENT_DISK_DELETE`. The Dispatcher runs each with `sh -c`, in its container, after it replaces `{vm}` with the VM's name, `{kind}` with the kind's name, `{data_disk}` (in the create) with the name of the VM's data disk, and `{disk}` (in the disk delete) with the name of a data disk. The Dispatcher refuses a create command with no `{data_disk}`. The VM's name is `env-<name>-<run id>`, for example `env-alice-<run id>`, and `env-<name>-<run id>-2`, `-3` and so on for a VM that replaces a lost one (step 5): lowercase letters, digits and `-`, at most 63 characters. `<name>` is the first word of the starter's name, in lowercase, with only `a`-`z` and `0`-`9`, at most 8 characters. Thus with a 16-character Run id, a name is at most 32 characters up to `-99`, which is the limit of a Herdr machine name. When that is empty, it is the same from the part of the starter's email before `@`. When that is also empty, the VM's name is `env-<run id>`. A VM that runs when you upgrade from a release before this one keeps its name, `env-<run id>`, and a VM that replaces it is `env-<run id>-2`. Each name starts with `env-`, so a filter, a firewall rule or an IAM condition that matches `env-` still matches. A new data disk has the name `data-<run id>` (`-2` for a second new disk of the same Run). With an environment kind and no command, the Dispatcher does not start: with no disk delete, each data disk costs money for ever.
   - The Dispatcher runs the create when the dev environment is queued. It runs the delete when the environment ended and its Execution ended, after the wrapper saved the work. These ends are a stop, the idle or the total limit, and a failed start. It also runs the delete of a lost VM that a new VM replaced, also when the create of the new VM fails. It runs the disk delete when the keep time of a data disk with no VM ended (step 6).
   - **Exit 0 is done.** A create of a VM that exists and a delete of a VM that does not exist must exit 0. Any other exit is a failure: the Run keeps the command's output (its exit status when it has no output), and the Dispatcher runs the command again each minute until it exits 0. The first failure of each command writes a warning Log (file `dispatcher`, the attributes `factory.run` and `factory.vm`, or `factory.disk` for a disk delete). A create that waits (step 4) writes none. Each member sees the Run's reason and the Log, so they never have the command line, which can have a secret of yours: do not let your command write a secret to its output. A command runs at most 10 minutes: then the Dispatcher kills it, and runs it again at the next minute. Give each network call of your command a time limit. The reference script ends in at most about 9 minutes. When you remove the last environment kind, keep `DISPATCHER_ENVIRONMENT_DELETE` and `DISPATCHER_ENVIRONMENT_DISK_DELETE` until the Dispatcher deleted each VM and each data disk: with no delete command, the delete fails, and the Dispatcher tries it again each minute.
   - The Dispatcher also runs, after a restart, each create and delete that did not run.
4. **The VM.** The VM's Nomad node name must be the VM's name, in the node pool of the kind. Nomad's default node name is the host name, which is the instance's name on Google Cloud. The Dispatcher places the environment's Execution only on that node. Until it joins, the Run is "waiting for a VM", with the warning Log after 10 minutes. When the create command fails, the Run's reason (on its page, in `get_run` and in the CLI) has the command's error: "waiting for a VM: its create command failed, and the Dispatcher tries it again each minute: <error>". An error that starts with `waiting for ` is a wait, not a failure, such as the reference script's `waiting for Spot capacity in <zone>`: the reason is then "waiting for a VM: <error>", and the wait writes no warning Log. The Dispatcher's own waits read the same: the wait for the delete of the old VM that has the data disk (step 5), the wait for the end of the dev environment that has the data disk (step 6), and the wait for the default branch of the Project's repository when the Run names no base branch and the repository has no default branch yet. A forge error at the read of the default branch, such as a token that is not valid, is a failure. When no VM joined in `DISPATCHER_ENVIRONMENT_START_WAIT` (a Go duration, `30m` when you set none), the dev environment ends with that reason and a warning Log, and the Dispatcher deletes its VM. When Google made the VM and it had the data disk of an earlier dev environment, the reason also says that the disk may not mount: a start with `--fresh` gets a new disk, and the error is on the VM's serial console (step 6). The VM's Nomad client needs an introduction token, as an agent VM does (step 9). It must keep its Nomad state on the boot disk, so that it joins again after a restart.
5. **A lost VM.** A lost machine does not end a dev environment. The Dispatcher queues it again for the same VM. The Run is "waiting for the VM to come back".
   - **The VM comes back.** The VM comes back with its data disk. The wrapper keeps the checkout, the run user's home and the Docker data. It does not clone and does not restore. It runs the setup command again, which starts the stack on the old data. The new shell says that the VM came back.
   - **A new VM with the old disk.** The VM does not come back in `DISPATCHER_ENVIRONMENT_RETURN_WAIT`. This is a Go duration, `15m` when you set none. Then the Dispatcher deletes the VM and makes a new VM for the same Run. The new VM gets the data disk of the old VM (step 6). The wrapper keeps the checkout, the home and the Docker data, as on a VM that came back. So the database state stays. The new shell says that the VM did not come back. It also says that the changes outside the data disk are gone, such as the packages that the person installed.
   - **The limits.** A return does not count toward the 3 lost machines in a row of a task Run. A VM that is lost 4 times in a row before the shell is ready ends the dev environment. Each later Execution of a dev environment uses the factory file of its first Execution. It does not read the factory file from the forge again. When the Runner cannot start a later Execution, the dev environment stays queued. The Dispatcher tries again each minute. Only failures in a row for the return wait end the dev environment.
6. **The data disk.** Each VM of a dev environment has a data disk, read-write: the persistent disk of one person, Project, base branch and kind. The create command gets its name as `{data_disk}`. The Dispatcher gives a VM the disk of the Run's own earlier VM. Else it looks only at the disk of the same person, Project, base branch and kind that was used last. When a dev environment that is not ended has that disk, the create gives a new disk. When that disk is still on the VM of a dev environment that ended, the create waits until the delete of that VM is done, and then gives that disk. When that disk is free, the create gives it. When the key has no disk, the create gives a new disk. The create never gives an older disk of the key. For a free disk, the time of its last use is the delete of its last VM. For a disk that is still on the VM of a dev environment that ended, it is the end of that dev environment. For a disk that a dev environment which is not ended has, it is now. When two disks have the same time, the disk on the VM of a dev environment that ended comes first, then a free disk. So a create does not wait for an older disk whose VM delete fails, and a second dev environment at the same time does not get an older free disk with an old checkout. While a create waits, the Run's reason says that a stop and a new start with `--fresh` start at once on a new disk. When the delete of the VM failed, the reason also has the error of that delete. `--fresh` always gets a new disk. A disk is free only when each VM that had it is deleted. The delete of the VM keeps the data disk. The Dispatcher deletes a free data disk with the disk delete command after `DISPATCHER_ENVIRONMENT_DISK_KEEP` from the delete of its last VM. This is a Go duration, `720h` (30 days) when you set none. A free disk that no VM used holds no data, and the Dispatcher deletes it at once. The Dispatcher never deletes a disk that a VM has.
   - **The VM mounts it.** The image has the boot unit `factory-data-disk.service` (the recipe [factory/image/agent-vm.sh](../factory/image/agent-vm.sh)). The unit asks the metadata server whether the VM has a disk with the device name `data`. Then it waits up to 60 seconds for its link. A VM with no data disk, such as an agent VM, mounts nothing. When the metadata server does not answer, the unit mounts the disk only when its link is there, and else mounts nothing. An empty disk gets ext4 on the whole device, with the label `factory-data` and no partition table. So it has no root partition that the kernel could take as the root. A disk is empty when `blkid` finds nothing on it and its first MiB is zeros. The unit mounts the disk at `/var/lib/factory-data`. It mounts the disk's folders at `/workspace`, the run user's home, `/var/lib/docker` and `/var/lib/containerd`, before containerd, Docker and Nomad start. At the first use, the home gets a copy of the image's home. Nomad requires the unit. When the disk does not come, or `blkid` cannot identify it, or its format or mount fails, Nomad does not start. Then no Execution writes to the boot disk, and the error is on the VM's serial console. The unit starts at boot by itself. containerd and Docker want it (`Wants=`) and start after it, also when you start Nomad later. When the unit fails, they start all the same, with their data on the boot disk, so that you can examine the VM. Nomad does not start then, so no Execution uses them. The wrapper of a dev environment also checks the mounts: when `/workspace` or the run user's home is not a mount point, the dev environment ends at once with "the VM has no data disk", before the wrapper writes to the workspace or the home. That is the case on a VM whose unit mounted nothing, or whose image has no unit, for example when the dev pool's instance template still names an image of an earlier release. Your own image must have the unit too. Bake it with the recipe, or copy the unit and its script and enable the unit. Then copy the drop-ins `factory-data-disk.conf` of `containerd.service.d`, `docker.service.d` and `nomad.service.d`.
   - **What a data disk holds.** The person's checkout with the files that git ignores, the home and the Docker data. The wrapper keeps the secrets of each Execution on a tmpfs mount (in memory), such as the person's Personal Bitbucket token. So they are never on the disk, also when a VM is lost before its end deletes them. A wrapper that cannot mount a tmpfs, such as on the local stack, keeps them on the disk and writes that to its log. The logins that a person makes in the home with a CLI (such as `gh auth login`, or `/login` in `claude`) stay on the data disk. A person with the rights on disks, snapshots or images in the dev pool's project can read each data disk. So give these rights only to the Dispatcher's service account and to the operator.
   - **The next dev environment.** The data disk can have a checkout with the mark of an earlier Run. Then the wrapper keeps that checkout as the person left it. It keeps the branch, the changes that are not committed and the files that git ignores. It does not clone, does not restore the last work-in-progress save, and does not pull the base branch. It keeps the home and the Docker data too, and marks the checkout with the new Run. The shell's first line tells that the checkout, the home and the Docker data of the earlier Run are as the person left them. Then the setup command runs as usual. The save at the end saves the kept checkout to the WIP ref of the new Run.
   - **A kept checkout that the wrapper cannot use well.** The wrapper never deletes a kept checkout, and the person always gets the shell. A checkout can have no Project's folder, for example when the person checked out a branch without it. Then the shell starts in the checkout's root, and the setup command does not run. The shell's note tells why. The wrapper can fail to write the mark, for example when a `.git/config.lock` stayed after a lost VM. Then it writes a warning to its log, and the checkout keeps the mark of the earlier Run.
   - **A checkout with no mark.** A clone that did not end has no mark of a Run. A checkout that the person cloned again by hand has none too. The wrapper moves such a checkout to `<checkout>.unmarked-<UTC time>`, next to it. The home and the rest of the workspace stay. The shell's note tells where the checkout went. Then the wrapper clones and restores the last save, as on a new data disk. A task Run always starts with an empty workspace and home.
   - **A new data disk.** The first dev environment of the key gets a new data disk. A second dev environment at the same time and `--fresh` get one too. On a new data disk, the wrapper clones and restores the last save when there is one. `--fresh` restores nothing.
   - **The git settings.** The wrapper writes its git settings to `~/.gitconfig.factory` at each start. They are git over ssh rewritten to HTTPS, and the name and email of commits. The credential helper of the forge's git URL is not in a file: the wrapper gives it in the environment of git (`GIT_CONFIG_COUNT`), in the shell and in its own git commands. git reads that configuration after each file, and its empty helper first clears the helpers of the files for that URL. So a helper of the person, such as `helper = store`, does not get the forge token and does not write it to the disk, and it still works for other hosts. The token of the helper stays on the tmpfs mount. git with no such environment, for example in another login session on the VM, gets no forge token. `~/.gitconfig` includes the wrapper's file once, at its start, and the wrapper keeps the rest of `~/.gitconfig`. So the person's settings stay, such as aliases or the settings of `gh auth setup-git`. When a setting is in both files, the person's setting wins.
   - **The setup command and the database.** The Docker data, with the database of the dev stack, stays on the data disk. So the next dev environment of the key finds the database as the person left it. A setup command that restores a database snapshot must do it only when the database has no data. Else it replaces the person's data at each start.
   - **A setup command that fails.** The person still gets the shell. Its first line says that the setup command failed, with its exit status and the path of its output on the VM. The data disk keeps the data that made the setup fail, so the setup of each next dev environment of the key can fail the same way. The person fixes the cause in the shell, or starts with `--fresh`. A stop or a limit during the setup ends the dev environment, as before.
   - **The cost.** Each person has one data disk for each Project, base branch and kind that they used in the last 30 days. They have one more for each dev environment that ran at the same time as another of the same key, or that started with `--fresh`. A disk costs its size at the price of its type, until its delete 30 days after its last use. The size is `FACTORY_ENVIRONMENT_DATA_DISK_SIZE` of the reference script, 100 GB when you set none. The type is `FACTORY_ENVIRONMENT_DATA_DISK_TYPE`, `pd-balanced` when you set none. A shorter `DISPATCHER_ENVIRONMENT_DISK_KEEP` or a smaller disk costs less. The boot disk is deleted with its VM.

On Google Cloud, use one regional managed instance group (MIG) for each environment kind, with the kind's name:

- **No autoscaler policy** on the group, of Google or of Nomad. The commands set its size. In Terraform, ignore the group's target size (`lifecycle { ignore_changes = [target_size] }`), or each apply deletes the dev environments' VMs.
- **Spot VMs with a stateful boot disk that is deleted with the VM.** The instance template has the provisioning model `SPOT`, the termination action `STOP` and a notice of 120 seconds. The agent VMs' template has the same (the section "The instance template"). The template has only the boot disk, from the image with the data disk's boot unit (step 6). The group's stateful policy has the boot disk with the delete rule `ON_PERMANENT_INSTANCE_DELETION` (`stateful_disk { device_name = ..., delete_rule = "ON_PERMANENT_INSTANCE_DELETION" }`). So when Google takes a VM back, the group makes it again with the same name, boot disk and data disk. The delete command deletes the boot disk with the VM. The data disk is not in the stateful policy. The create command gives it to each VM in the VM's per-instance configuration, with auto-delete `NEVER`. So the delete keeps it, and only the disk delete command deletes it (step 6). In the notice, the wrapper makes the work-in-progress save. A later dev environment of the key restores it when it gets a new data disk.
- **No autohealing.** With a health check, the group makes a VM again from a new disk. A dev VM that does not come back is the Dispatcher's work (step 5).
- **Its own service account**, not the agent VMs' account: it reads the dev pool's images, data and keys, and nothing else.
- **Its own subnet and firewall rules**, as for the agent VMs (the section "The network"), with the inbound ssh that the people's attach needs.
- **ssh and attach on each dev VM only for its starter.** A dev VM holds the Personal Bitbucket token of the person who started the dev environment, in a file that the run user's git reads, and their dev environment token (a child of their Dev environment sign-in token, which acts as them over MCP and the session upload) when Sign in my Dev environments is on, in files that the run user's shells read. That switch is on by default: Console turns it on for each member of the Organization who did not turn it off. So the Dispatcher holds a sealed sign-in token of each such member, and it uses it only to make child tokens for that person's own dev environments. Each person who can log in to the VM can read these tokens: the attach is as the run user, and a person with sudo reads each file. So give the ssh login and the attach on each dev VM only to the person who started it. On Google Cloud, give OS Login on each instance (`roles/compute.osLogin` on the instance, not on the project or the subnet) to its starter only. For `solidtrace env shell --root`, you can also give `roles/compute.osAdminLogin` on that instance only, to its starter only. The run user is in the `docker` group, so root adds little: the Nomad client's key and the VM's service account. Never give the admin role on the project, the instance template or the agent VMs. A login to the dev pool for all developers lets each one read the tokens of each other one.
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

## Machines

Each member opens **Kitchen** → **Machines** to see the VMs that run now, the idle ones too. The page is in the sidebar only while the Factory is on. It has two sections, each with its count: **Dev environments**, grouped by person, and **Factory**, grouped by machine kind. A row has the VM, its state, its machine kind, the zone when a Run told it, the Run with its base branch, and a time: when the VM of a dev environment was made, or when the Run on a factory VM started. While the page is open and its tab is visible, it reads the Dispatcher again each 5 seconds.

| State | The VM |
|---|---|
| Starting | It is a dev environment's VM with no Execution yet, or its Nomad node starts |
| In use | An Execution is on it |
| Idle | Its Nomad node is ready, and nothing uses it |
| Lost | It does not answer Nomad, or its dev environment waits for it to come back |
| Deleting | Its dev environment ended, or got a new VM |
| Failed | Its create or delete command failed. The row has the error, and the Dispatcher tries again each minute |

- **Where the list comes from.** At each read, the Dispatcher joins its database with the nodes that Nomad has in the node pools of `DISPATCHER_MACHINE_KINDS`. It does not ask the cloud. So the page does not show a factory VM that never joined Nomad, or the server VM.
- **When Nomad does not answer in 2 seconds,** the page shows the VMs of the database and says that the idle VMs are missing. A lost VM can then show as In use.
- **An idle VM under No person** is in an environment pool, but no dev environment has it. Look for it in the cloud: it can be a VM that was not deleted.
- **To stop a VM's work,** stop the Run on its Run page. The page has no actions. An agent reads the same list with the MCP tool [`list_machines`](mcp.md).

## Two Organizations on one server VM

One server VM can run the factories of two Organizations. A Dispatcher serves one Organization only, so each Organization gets its own Dispatcher, Nomad namespace, node pool, Squid port, allowlist, agent VM tag and agent VMs. The two factories share the Nomad server, the Squid process and the Nomad Autoscaler.

These steps add a second Organization to a server VM whose first factory works. The first factory changes in three places: the scope of its Nomad token (step 1), its Squid rule (step 2) and the Autoscaler (step 7: its Nomad policy, its Prometheus block and a restart). Do the steps in this order. Do the checks after steps 1 and 2: a mistake there stops the Runs of the first Organization.

| Part | The first Organization | The second Organization |
|---|---|---|
| The Dispatcher | `/opt/solid-trace-factory`, port 7600 | `/opt/solid-trace-factory-<second-org>`, port 7610 |
| The Nomad namespace | `default` | `<second-org>` |
| The node pools | Its machine kinds | `<second-org>-large` |
| The Squid port | 3128 | 3129 |
| The allowlist | `/etc/squid/factory/allowlist.txt` | `/etc/squid/factory-<second-org>/allowlist.txt` |
| The agent VM tag | `factory-agent` | `factory-agent-<second-org>` |
| The scaling policy | Not changed | The Prometheus policy, from no VM |

The placeholders are:

- `<second-org>`: a short name that you choose for the second factory, such as the slug of the Organization.
- `<first-pool>`: a node pool of the first Organization, such as `standard`.
- `<server-ip>`: the address of the first Dispatcher's `DISPATCHER_LISTEN`. It is the server VM's private address.
- `<server-tailnet-ip>`: the host of the first Organization's Dispatcher URL in Settings → Instance. Console's VM and the engineers reach the server VM at this address. It can be the same as `<server-ip>`.

The first Dispatcher stays in the namespace `default`. A move to a new namespace changes its configuration and its running jobs, and it adds no separation.

You need: an Admin of the second Organization, with Agent sessions turned on; an Instance admin for step 9; and Console and the first Dispatcher on a release that has a Dispatcher URL for each Organization in Settings → Instance (see [Operate](#operate) for the upgrade). The second Dispatcher uses the same release.

### What the namespace separates

The namespace separates the jobs of the two Dispatchers:

- Job IDs are unique inside a namespace only. The two Dispatchers can use the same job names.
- Each Dispatcher watches the allocations of its own namespace only.
- A Dispatcher refuses the workload identity of a wrapper from the other namespace. So the wrapper of a Run of one Organization cannot get the secrets of a Run of the other Organization.
- Each Dispatcher sees each Nomad node. When a node goes down, a Dispatcher marks only its own Executions as lost.

The namespace does not separate the machines. Nodes belong to the cluster, and the node pool separates the machines. A Dispatcher sends jobs only to the kinds of its `DISPATCHER_MACHINE_KINDS`, and a Factory file that names another kind fails. Nomad Community 2.0.5 accepts a job in one namespace that names a node pool of the other Organization (a test on a Nomad dev agent). Then the Dispatcher's machine kinds are the only guard. That is acceptable, because the Nomad tokens stay on the server VM, and root on that VM already controls both factories. Item 4 of step 1 tests your own Nomad server.

### 1. Nomad

Run these commands on the server VM with the management token.

1. Make the namespace and the node pool. A file `<second-org>-large.pool.hcl` has `node_pool "<second-org>-large" { description = "The machine kind of the second Organization" }`:

   ```sh
   nomad namespace apply -description "The second Organization" <second-org>
   nomad node pool apply <second-org>-large.pool.hcl
   ```

2. Make the second Dispatcher's token. Copy [`nomad/dispatcher-policy.hcl`](../factory/reference/nomad/dispatcher-policy.hcl) to `dispatcher-<second-org>-policy.hcl`, and change `namespace "default"` to `namespace "<second-org>"`. Then run:

   ```sh
   nomad acl policy apply factory-dispatcher-<second-org> dispatcher-<second-org>-policy.hcl
   nomad acl token create -name factory-dispatcher-<second-org> -policy factory-dispatcher-<second-org> -type client
   ```

3. Check the first Dispatcher's token:

   ```sh
   NOMAD_TOKEN=<the first Dispatcher's DISPATCHER_NOMAD_TOKEN> nomad acl token self
   nomad acl policy info factory-dispatcher
   ```

   The token must have the type `client`, and its policies must name the namespace `default` only. A `management` token, or a policy with `namespace "*"`, lets the first Dispatcher stop the jobs of the second. In that case, do these steps:

   1. Make a new token with the reference policy (step 2 of the install).
   2. Set it as `DISPATCHER_NOMAD_TOKEN` in `/etc/solid-trace-factory/dispatcher.env`.
   3. In `/opt/solid-trace-factory`, run `SOLIDTRACE_VERSION=<the first Dispatcher's release> docker compose up -d --force-recreate dispatcher`. Without the release, Compose uses `latest`, and the first Dispatcher can move to a release that its agent VM image does not have.
   4. Start a Run of the first Organization, and check that it runs.
   5. Check that no other service uses the old token, for example the Autoscaler in `/etc/solid-trace-factory/autoscaler.env`. This shows the accessor id of the Nomad token of each env file, and does not show the tokens:

      ```sh
      (
        for f in $(sudo find /etc/solid-trace-factory -name '*.env'); do
          for name in NOMAD_TOKEN DISPATCHER_NOMAD_TOKEN; do
            token=$(sudo sed -n "s/^$name=//p" "$f")
            [ -z "$token" ] || echo "$f $name $(NOMAD_TOKEN="$token" nomad acl token self | grep 'Accessor ID')"
          done
        done
      )
      ```

      If a line shows the accessor id of the old token (the `nomad acl token self` at the start of this item shows it), give that service a new token first. For the Autoscaler, make a token as in step 1 of [Set up the Autoscaler](#set-up-the-autoscaler), set it as `NOMAD_TOKEN` in its env file, and run `docker compose up -d --force-recreate autoscaler` in its directory.
   6. Delete the old token with `nomad acl token delete <accessor id>`. Never delete the management token of `nomad acl bootstrap`.

4. Test the node pools. Put this job in a file `pool-test.nomad.hcl`. No node has the name of its constraint, so Nomad runs nothing:

   ```hcl
   job "pool-test" {
     namespace = "<second-org>"
     type      = "batch"
     node_pool = "<first-pool>"

     constraint {
       attribute = "${node.unique.name}"
       value     = "no-such-node"
     }

     group "test" {
       task "test" {
         driver = "raw_exec"
         config {
           command = "/bin/true"
         }
         resources {
           cpu    = 10
           memory = 16
         }
       }
     }
   }
   ```

   Submit it with the token of item 2, and then remove it:

   ```sh
   NOMAD_TOKEN=<the token of item 2> nomad job run -detach pool-test.nomad.hcl
   NOMAD_TOKEN=<the token of item 2> nomad job stop -purge -namespace <second-org> pool-test
   ```

   Write down the Nomad version and whether Nomad refused the job. If Nomad accepts it, the Dispatcher's machine kinds are the only guard (see "What the namespace separates").

### 2. Squid

Squid gets a second port, and each port allows only the hosts of its own allowlist. A mistake in this step stops the Runs of the first Organization.

1. Make the second allowlist from the reference allowlist, not from the first Organization's edited list. The reference list has `.github.com`, which covers `api.github.com`:

   ```sh
   install -d -o 10001 -g 10001 -m 755 /etc/squid/factory-<second-org>
   install -d -m 755 /etc/solid-trace-factory/<second-org>
   cp factory/reference/squid/allowlist.txt /etc/solid-trace-factory/<second-org>/default-allowlist.txt
   cp factory/reference/squid/allowlist.txt /etc/squid/factory-<second-org>/allowlist.txt
   chown 10001:10001 /etc/squid/factory-<second-org>/allowlist.txt
   ```

2. Edit `/etc/squid/squid.conf`. Change the line `http_port 3128` to these two lines:

   ```
   http_port 3128 name=first
   http_port 3129 name=second
   ```

   Add these three lines after the line `acl allowlist dstdomain ...`:

   ```
   acl in_first myportname first
   acl in_second myportname second
   acl second_allowlist dstdomain -n "/etc/squid/factory-<second-org>/allowlist.txt"
   ```

   Change the line `http_access allow agent_net allowlist` to the two lines below. Without this change, a request on port 3129 matches the first Organization's allowlist.

   ```
   http_access allow agent_net in_first allowlist
   http_access allow agent_net in_second second_allowlist
   ```

   Keep the `solidtrace_*` lines: the agent VMs of both Organizations upload to the same SolidTrace ingest. If the second Organization's agent VMs are in another subnet, add the line `acl agent_net src <their subnet>`.

   Optional: put the second Organization's agent VMs in a subnet of their own, and give Squid a source acl for each subnet. Then Squid also refuses a request from the wrong subnet on a port, and the firewall is not the only guard. Use these lines in place of the two `http_access` lines above, and add a `solidtrace_*` ingest line for `second_net`:

   ```
   acl second_net src <the second subnet>
   http_access allow agent_net in_first allowlist
   http_access allow second_net in_second second_allowlist
   ```

3. Check the file, and then load it. Do not restart Squid: a restart drops the open connections of the first Organization's Runs, and a reconfigure keeps them.

   ```sh
   squid -k parse
   squid -k reconfigure
   ```

4. Make Squid reload when the second allowlist changes. Put this file at `/etc/systemd/system/squid-allowlist-<second-org>.path`. It starts the reload service of the install, `squid-allowlist.service`:

   ```ini
   [Unit]
   Description=Watch the Squid allowlist of the second Organization

   [Path]
   PathChanged=/etc/squid/factory-<second-org>/allowlist.txt
   Unit=squid-allowlist.service

   [Install]
   WantedBy=multi-user.target
   ```

   Then run `systemctl daemon-reload` and `systemctl enable --now squid-allowlist-<second-org>.path`.

5. Start a Run of the first Organization, and check that it gets to its hosts. Each request that Squid refuses is a `TCP_DENIED` line in `/var/log/squid/access.log`.

### 3. The second Dispatcher

The second Dispatcher is a Compose project of its own. So a `docker compose` command in the directory of one Dispatcher never changes the other Dispatcher.

1. An Admin of the second Organization makes **The Dispatcher's token** ([step 5 of the install](#5-make-the-dispatchers-token-in-solidtrace)).
2. Copy [`docker-compose.yml`](../factory/reference/docker-compose.yml) to `/opt/solid-trace-factory-<second-org>/docker-compose.yml`, and change these four lines:

   ```yaml
   name: solid-trace-factory-<second-org>
       env_file: /etc/solid-trace-factory/<second-org>/dispatcher.env
         - /etc/squid/factory-<second-org>:/etc/squid/factory-<second-org>
         - /etc/solid-trace-factory/<second-org>/default-allowlist.txt:/etc/solid-trace-factory/<second-org>/default-allowlist.txt:ro
   ```

   The project name gives the second Dispatcher its own data volume, `solid-trace-factory-<second-org>_dispatcher-data`. The container mounts only the directory of the second allowlist, so it cannot write the first allowlist. The directory is next to `/etc/squid/factory`, not in it, so the first Dispatcher cannot write the second allowlist.
3. Copy [`dispatcher.env.example`](../factory/reference/dispatcher.env.example) to `/etc/solid-trace-factory/<second-org>/dispatcher.env`, with mode 600, and set these values:

   ```sh
   DISPATCHER_SOLIDTRACE_URL=<the same as the first Dispatcher>
   DISPATCHER_SOLIDTRACE_INGEST_URL=<the same as the first Dispatcher>
   DISPATCHER_SOLIDTRACE_TOKEN=<the token of item 1>
   DISPATCHER_ENCRYPTION_KEY=<a new key, from openssl rand -base64 32>
   DISPATCHER_LISTEN=<server-ip>:7610
   DISPATCHER_WRAPPER_URL=http://<server-ip>:7610
   DISPATCHER_NOMAD_ADDR=<the same as the first Dispatcher>
   DISPATCHER_NOMAD_TOKEN=<the token of step 1, item 2>
   DISPATCHER_NOMAD_NAMESPACE=<second-org>
   DISPATCHER_MACHINE_KINDS=<second-org>-large=<memory in MB>
   DISPATCHER_SQUID_ALLOWLIST=/etc/squid/factory-<second-org>/allowlist.txt
   DISPATCHER_DEFAULT_ALLOWLIST=/etc/solid-trace-factory/<second-org>/default-allowlist.txt
   DISPATCHER_SQUID_RELOAD=true
   ```

   Delete the lines `DISPATCHER_WEBHOOK_LISTEN` and `DISPATCHER_WEBHOOK_URL`. The first Dispatcher's webhook listener uses port 7601, so 7601 is not free. This guide gives the second Dispatcher no webhooks and no environment kind. Keep a copy of the new encryption key away from the VM.
4. Start the second Dispatcher with the release of the first Dispatcher:

   ```sh
   cd /opt/solid-trace-factory-<second-org>
   SOLIDTRACE_VERSION=<the first Dispatcher's release> docker compose up -d
   docker compose logs dispatcher
   curl http://<server-ip>:7610/api/v1/status
   ```

   The log shows "the Dispatcher serves the private listener" with `<server-ip>:7610`.

### 4. The firewall

Give the second Organization's agent VMs the tag `factory-agent-<second-org>`. Do not give them the tag `factory-agent`: that tag reaches the ports 3128 and 7600. The rules are the rules of [The network](#the-network), with the ports of the second Organization:

```sh
gcloud compute firewall-rules create factory-agent-<second-org>-egress-allow --network=factory --direction=EGRESS \
  --priority=1000 --action=ALLOW --rules=tcp:3129,tcp:4647,tcp:7610 \
  --destination-ranges=<server-ip>/32 --target-tags=factory-agent-<second-org>
gcloud compute firewall-rules create factory-agent-<second-org>-egress-deny --network=factory --direction=EGRESS \
  --priority=2000 --action=DENY --rules=all --destination-ranges=0.0.0.0/0 --target-tags=factory-agent-<second-org>
gcloud compute firewall-rules create factory-agent-<second-org>-ssh-iap --network=factory --direction=INGRESS \
  --priority=1000 --action=ALLOW --rules=tcp:22 --source-ranges=35.235.240.0/20 --target-tags=factory-agent-<second-org>
gcloud compute firewall-rules create factory-server-from-agents-<second-org> --network=factory --direction=INGRESS \
  --priority=1000 --action=ALLOW --rules=tcp:3129,tcp:4647,tcp:7610 \
  --source-tags=factory-agent-<second-org> --target-tags=factory-server
```

### 5. Console's VM and the engineers' machines

Console's server and each engineer's machine reach the second Dispatcher at `http://<server-tailnet-ip>:7610`. Allow port 7610 at each place where you allow 7600: in your VPN or tailnet rules, and in the cloud firewall. `--rules` replaces the whole list of ports of the rule. So first read the list with `gcloud compute firewall-rules describe factory-server-from-solidtrace`, and keep each port that it has. With the rules of [The network](#the-network), run:

```sh
gcloud compute firewall-rules update factory-server-from-solidtrace --rules=tcp:7600,tcp:7610
```

From Console's VM, check the API: `curl http://<server-tailnet-ip>:7610/api/v1/status`.

### 6. The agent VM image

Bake the image with the same recipe as the first image ([step 9 of the install](#9-bake-the-agent-vm-image-and-start-the-agent-vms)), with the second Squid port:

```sh
FACTORY_PROXY_URL=http://<server-ip>:3129 FACTORY_DISPATCHER_HOST=<server-ip> \
FACTORY_BIN_DIR=/tmp/factory-bin ./agent-vm.sh
```

Your image pipeline installs Docker and Nomad, as for the first image. It also installs the tools of the second Organization's repository, so that a Run does not download them through Squid. For example, the SolidTrace repository needs mise with the tools of its `mise.toml` (Ruby, Bun, Go and Rust), the Docker images that `bin/dev` starts (ClickHouse and MinIO), and Chromium for the Playwright flows.

The wrapper deletes the run user's home after each Execution. So install the tools outside the home:

- Install the mise tools with `mise install --system`. mise puts them in `/usr/local/share/mise/installs`, and a user with an empty home finds them there.
- mise keeps the Rust toolchain in `~/.rustup` and `~/.cargo` also with `--system`. Set `rust.rustup_home = "/usr/local/share/rustup"` and `rust.cargo_home = "/usr/local/share/cargo"` in `/etc/mise/config.toml`, before the install. The run user must be able to write to the cargo home.
- The run user must also be able to write to the Ruby install, because `bundle install` writes the gems of the Gemfile and their executables there: `chown -R <run user> /usr/local/share/mise/installs/ruby`. When it cannot write there, the setup command fails at the first gem that is not a default gem, with "An error occurred while installing <gem>, and Bundler cannot continue". This gives the run user no new power: an agent VM runs one Run at a time, and the run user is in the docker group.
- Install the C toolchain and the headers of the repository's native gems, before `mise install --system`. Gems with a C extension (such as `bigdecimal`, `puma` and `zstd-ruby`) compile at `bundle install`, and cargo needs `cc` as its linker. For the SolidTrace repository, install the packages of `console/Dockerfile`: `build-essential libssl-dev libyaml-dev pkg-config libvips sqlite3`.
- Do not add Google's hosts (`.googleapis.com`, `.pkg.dev`) to `NO_PROXY` unless the second subnet has Private Google Access. With no Private Google Access, a direct connection times out: for example, `go mod download` gets its modules from `storage.googleapis.com`. Keep them on the second Squid port, and add the hosts that the Runs need to the allowlist.
- Put the versions in a `[tools]` table of `/etc/mise/config.toml`, so that each folder has them, also with no checkout. Add `trusted_config_paths = ["/workspace"]`, so that mise trusts the repository's `mise.toml` also when the setup command does not run (a kept checkout).
- Put the tools on the PATH of each shell of the run user. The agent runs `ruby`, `go` and `cargo` directly, and the wrapper starts Claude Code with an empty home, so a shell can read no startup file of the run user. After the install, as root, make the shims with `MISE_DATA_DIR=/usr/local/share/mise mise reshim`, and link each shim into `/usr/local/bin` where no file of that name is. Also add `eval "$(mise activate bash)"` to `/etc/profile.d/mise.sh` and to `/etc/bash.bashrc`.
- Check it before the bake, with no network, as the run user with an empty home: `env -i HOME=/home/agent PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin bash -c 'cd /workspace/repo && ruby -v && go version && bun -v && cargo --version && test -w "$(ruby -e "print Gem.dir")" && command -v cc make pkg-config'`, and the same in a login shell. Each works, and the home gets no installs.

The bake goes through the second Squid port, so the second allowlist must have the hosts of the bake. The reference allowlist does not have these: `download.docker.com`, `apt.releases.hashicorp.com` and `packages.cloud.google.com` for the packages, and for mise `mise-versions.jdx.dev`, `dl.google.com` (Go), and `sh.rustup.rs` and `static.rust-lang.org` (Rust). Ruby and Bun come from `github.com`, which the reference allowlist has. Add the hosts of your other downloads too. If they stay in the allowlist after the bake, Runs can reach them too.

### 7. The instance template, the MIG and the Autoscaler

1. Make a template and a MIG as in [The instance template](#the-instance-template), with the tag of step 4 and the image of step 6. This example makes Spot VMs of the type `e2-standard-8` (8 vCPU and 32 GB). Check the size with the first Runs.

   ```sh
   gcloud compute instance-templates create factory-agent-<second-org>-large-spot \
     --machine-type=e2-standard-8 --image=factory-agent-<second-org>-image --image-project=PROJECT \
     --network=factory --subnet=factory --no-address --tags=factory-agent-<second-org> \
     --service-account=factory-agent@PROJECT.iam.gserviceaccount.com --no-scopes \
     --provisioning-model=SPOT --instance-termination-action=DELETE --preemption-notice-duration=120s
   gcloud compute instance-groups managed create factory-agents-<second-org>-large \
     --template=factory-agent-<second-org>-large-spot --size=0 --zone=europe-west1-b
   ```

   Google's documentation allows `--instance-termination-action=DELETE` and `STOP` in a MIG, and the MIG makes a preempted Spot VM again in both cases. One operator's regional MIG refused `DELETE`. If yours refuses it, use `STOP`.

   Each VM has [`nomad/client.hcl`](../factory/reference/nomad/client.hcl) at `/etc/nomad.d/client.hcl`, with `node_pool = "<second-org>-large"`, and an introduction token, as in step 9 of the install.
2. Use [the Prometheus policy](#the-prometheus-policy), so that the pool has no VM when no Run works. Copy [`autoscaler/prometheus/standard.hcl`](../factory/reference/autoscaler/prometheus/standard.hcl) to `/etc/nomad-autoscaler/policies/<second-org>-large.hcl`. Set the policy's name to `factory-<second-org>-large`, `machine_kind` in the query and `node_pool` to `<second-org>-large`, `mig_name` to `factory-agents-<second-org>-large`, `project` to your project, `zone` to the zone of the MIG, `min` to 0 and `max` to 2. Then do steps 1, 2, 4 and 5 of the Prometheus policy, with the targets `<server-ip>:7600` and `<server-ip>:7610` in `prometheus.yml`. The one Prometheus reads the counts of both Dispatchers, so add the Dispatcher's address to the query of each policy: `sum(solidtrace_factory_executions{machine_kind="<second-org>-large",instance="<server-ip>:7610"})`, and `instance="<server-ip>:7600"` in the policies of the first Organization's kinds. Without it, a kind of the same name in the other Dispatcher adds to the count. Change nothing else in the first Organization's policies.
3. Let the Autoscaler read the jobs of the new namespace. Do not apply the repository's [`nomad/autoscaler-policy.hcl`](../factory/reference/nomad/autoscaler-policy.hcl) over the deployed policy, because the deployed rules can have changes that the file does not have. Write the deployed rules (the lines after `Rules` in the output of `nomad acl policy info`) to a file, and look at it:

   ```sh
   nomad acl policy info -no-color factory-autoscaler | sed '1,/^Rules$/d' > autoscaler-policy.hcl
   ```

   Add this block to the file:

   ```hcl
   namespace "<second-org>" {
     capabilities = ["list-jobs", "read-job"]
   }
   ```

   Apply the policy again, and restart the Autoscaler in its directory. The Autoscaler's token keeps the policy's name, so it gets the change:

   ```sh
   nomad acl policy apply factory-autoscaler autoscaler-policy.hcl
   docker compose restart autoscaler
   ```

4. If you gave the server VM's service account its rights on each group, and not on the project, give it the same rights on the new group.

### 8. The Claude accounts

The second Dispatcher can use the same Claude subscription accounts as the first. For each account, make a new token with `claude setup-token`. Do not copy the first Dispatcher's token: with a token for each Dispatcher, you can revoke the token of one Dispatcher, and the other Dispatcher keeps working.

```sh
cd /opt/solid-trace-factory-<second-org>
docker compose exec dispatcher dispatcher accounts add alice@example.com    # paste the new token, then press Enter
```

Each Dispatcher keeps its own list of accounts and its own count of live Executions. So shared accounts have these risks:

- A Dispatcher picks the account with the fewest of its own live Executions. It does not see the Executions of the other Dispatcher, so it can put a Run on an account that the other Dispatcher already uses.
- A Dispatcher knows that an account is at its usage limit only after one of its own Executions hits the limit. So after a Run of the first Organization hits a limit, the next Run of the second Organization on that account hits it too. Then `DISPATCHER_AT_ACCOUNT_LIMIT` applies as usual.
- The Runs of the two Organizations use the same usage limits. So the Runs of the first Organization can get to a limit sooner.

With accounts of its own, the second Organization has none of these risks.

### 9. Console

An Instance admin opens **Settings → Instance**. Under **Factory Dispatchers**, in the row of the second Organization, set **Dispatcher URL** to `http://<server-tailnet-ip>:7610`. Leave **Dispatcher public webhook URL** empty. The row shows the status of the second Dispatcher.

### 10. The Project

An Admin of the second Organization connects the forge and a Project, as in [step 10 of the install](#10-connect-the-forge-and-a-project). For a GitHub repository, that step tells which token to make, with which permissions, and why a Run cannot change `.github/workflows`. The CLI uses the second Dispatcher's URL of step 9, because the Admin signs in to the second Organization:

```sh
solidtrace connections set github-main --kind github < github-token-file
solidtrace projects set <project> --repository github.com/<owner>/<name> --connection github-main
```

GitHub accepts the work-in-progress refs `refs/agent-wip/<run>`, so `DISPATCHER_WIP_REFS` needs no change. The CLI uses the Dispatcher of the Organization that it is signed in to. A person in both Organizations runs `solidtrace login` again to change to the other Organization.

To check the second factory, start a Run of the Project (`solidtrace start --project <project> "..."`). `nomad job status -namespace <second-org>` shows its job.

### Operate two factories

- **Upgrade** each Dispatcher in its own directory, as [Operate](#operate) says. Then bake the agent VM image of that Organization.
- **Back up** both volumes, `solid-trace-factory_dispatcher-data` and `solid-trace-factory-<second-org>_dispatcher-data`, and both encryption keys.
- **Stop one factory** with `docker compose stop` in the directory of its Dispatcher.
- **One VM for both.** An outage of Nomad, Squid or the server VM stops the Runs of both Organizations. Root on the server VM can read the secrets of both factories: the Claude tokens, the forge tokens, and both SQLite files and keys.

## Operate

- **Upgrade:** set `SOLIDTRACE_VERSION` to the new release. Copy the new release's `factory/reference/environment-vm` to `/etc/solid-trace-factory/environment-vm` (`install -m 755 factory/reference/environment-vm /etc/solid-trace-factory/environment-vm`): the reference `docker-compose.yml` mounts it in the Dispatcher's container, also when you have no environment kind, and Docker makes a directory at a mount path that has no file. Then run `docker compose pull && docker compose up -d`. The Dispatcher changes its database by itself. Bake a new agent VM image with the same release's archives.
  For the first release after v0.28.0, upgrade the Dispatcher and the agent VM image together. In that release, the wrapper's report names its files in the field `artifacts`, not `evidence`. A wrapper and a Dispatcher of different releases refuse the reports of each other.
  For the first release after v0.29.3, bake the agent VM image again after you upgrade the Dispatcher. An older wrapper does not give the agent the [MCP servers](#mcp-servers-in-runs) of the Factory file: the Dispatcher fails each Run whose Factory file has an MCP server until the image has the new wrapper.
  For the release with `hc attach` (see [The VM-ssh setting](#the-vm-ssh-setting)), bake the agent VM image again after you upgrade the Dispatcher. In that release, change a `DISPATCHER_TAKE_OVER_ATTACH` that ends with `hc connect` to `-t ... hc attach {terminal}`. From the release with `solidtrace env shell`, the setting is `DISPATCHER_VM_SSH` (see the next lines): when you upgrade to that release or a later one, set `DISPATCHER_VM_SSH`, not `DISPATCHER_TAKE_OVER_ATTACH`. The Dispatcher now makes the attach command, with the VM and the zone from Nomad and the run user from the wrapper. A take-over on an older wrapper's VM has no attach command, and an older image refuses `hc attach`. The upgrade also clears the attach command of each Execution that started before it, because the older wrapper sent that command, not your template. So `solidtrace attach` cannot attach to a take-over or a dev environment that runs during the upgrade. Tell the people to stop each such dev environment (`solidtrace stop RUN_ID`) and start a new one: the stop saves the work that they did not commit, and the new dev environment restores it. A CLI of this release runs only an attach command from a Dispatcher of its release: with an older Dispatcher, it prints the command and does not run it.
  For the release with `solidtrace env shell` and `solidtrace env herdr`, rename `DISPATCHER_TAKE_OVER_ATTACH` to `DISPATCHER_VM_SSH`, and remove the command at its end (` -t sudo -u {run_user} hc attach {terminal}`): the Dispatcher adds the command to run on the VM. A Dispatcher that has `DISPATCHER_TAKE_OVER_ATTACH` does not start, and its message gives the value of `DISPATCHER_VM_SSH`. Then bake the agent VM image again: its sudo rule now also lets the access group open a login shell of the run user, for `solidtrace env shell`. An older image refuses that shell, and the attach and `solidtrace env herdr` work on it. For `solidtrace env shell --root`, you can also give `roles/compute.osAdminLogin` on each dev environment's VM, only to the person who started it. This is optional: see [The VM-ssh setting](#the-vm-ssh-setting).
  For the release with [the repository's plugins in Runs](#the-repositorys-plugins-in-runs), upgrade the Dispatcher first, then bake the agent VM image again: the new wrapper loads the plugins of each repository's `.claude/settings.json` in task Runs. An older Dispatcher does not record the `plugins` event (the wrapper writes a warning in its log, and the Run continues). Add the hosts of the plugins' MCP servers to the allowlist (see that section).
  For the release with [Run Logs](#run-logs), bake the agent VM image again after you upgrade the Dispatcher: the image installs Vector, and the Run Logs of an older wrapper are not sent (a `logs_not_sent` event says why). Add `[logs]` to a Factory file only after the Dispatcher runs that release: an older Dispatcher refuses the unknown key `logs`, and then each Run of that repository fails at its start.
  For v0.36.0, upgrade each Dispatcher first, then SolidTrace. From v0.36.0, the Runs page, the Run page and the MCP tools `list_runs` and `get_run` read the Runs from the Dispatcher. With an older Dispatcher, they show no Run and say that the Dispatcher needs an upgrade. Runs continue. The older SolidTrace works with the new Dispatcher. The Dispatcher changes its database at its first start, and an older Dispatcher cannot use the new database: [back it up](#operate) first.
  For the release with the [Machines page](#machines), upgrade each Dispatcher first, then SolidTrace. With an older Dispatcher, the page and the MCP tool `list_machines` show no VM and say that the Dispatcher needs an upgrade. The Dispatcher's Nomad token needs no new permission.
  For the release with [the PR gate](#the-pr-gate), [back up](#operate) the Dispatcher's database, then upgrade the Dispatcher, then SolidTrace, then bake the agent VM image again. The Dispatcher changes its database at its first start, and an older Dispatcher cannot use the new database. Each Project starts in the mode `record`, so Runs open their PR as before, also on an older image. Set `enforce` only after you bake the image: an older image cannot pass it.
  For the release with [Artifacts from a task Run](agent-sessions.md#artifacts-from-a-task-run), upgrade the Dispatcher, then bake the agent VM image again. The new wrapper sends the `solidtrace artifact` calls of a Run, and `solidtrace review final` prints the `link:` line of the Review record there. Until you bake the image, those calls fail in a Run and there is no `link:` line, but the Run continues and opens its PR.
- **Back up:** the Docker volume `solid-trace-factory_dispatcher-data` (the SQLite file) and the encryption key. Without the key, the secrets in the database are lost.
- **Stop all work:** stop a Run with `solidtrace stop RUN_ID`, or the whole factory with `docker compose stop`.
- **Turn the factory off:** clear the Organization's Dispatcher URL in Settings → Instance, and stop the Dispatcher. A SolidTrace install is as it was before.
- **Requests to the forge after a close:** the Dispatcher looks for a revert of each merged PR of a Run for 14 days, with one or more requests every 6 hours for each PR (see [the outcome row of a PR](agent-sessions.md#the-outcome-row-of-a-pr)). For each Run that closed for no activity with its PR open, it asks for the state of the PR one time every 24 hours, until 180 days after the close. When the forge limits the rate of requests, these requests stop for 15 minutes. They use the token of the Project's forge connection, and need no permission that the token does not have.
- **Logs:** the Dispatcher writes its own events as Logs in the Agent Project (file `dispatcher`), and its process log to `docker compose logs dispatcher`.

## The settings

[`dispatcher.env.example`](../factory/reference/dispatcher.env.example) lists each setting of the Dispatcher with its meaning. `dispatcher accounts` and `dispatcher version` are the two commands of the binary, and the image's entry point runs them.

### The VM-ssh setting

`DISPATCHER_VM_SSH` is the command prefix that reaches an agent VM. The Dispatcher adds the command to run there, and makes four commands for each Execution that has a terminal (a take-over or a dev environment):

| Command | What it does | Suffix after the prefix |
|---|---|---|
| attach | attaches to the Execution's terminal | `-t sudo -u <run user> hc attach <terminal>` |
| shell | opens one more login shell of the run user | `-t sudo -n -iu <run user>` |
| root shell | opens a root shell | `-t sudo -n -i` |
| Herdr via | the `--via` of `hc machine add`, with the CLI's `PATH=<folder of gcloud>:"$PATH"` in front | `-T sudo -n -u <run user> -H hc connect #` |

`solidtrace take-over`, `solidtrace start --interactive`, `solidtrace env start` and `solidtrace attach` run the attach command on the person's computer with `sh -c`. `solidtrace env shell [--root]` runs the shell or the root shell. `solidtrace env start` and `solidtrace env herdr` give the Herdr via to `hc machine add`. When `gcloud` is on the person's PATH, the CLI puts the folder of `gcloud` in front of the via: `PATH=<folder>:"$PATH" <herdr via>`. The Herdr app can have a PATH with no `gcloud`, and Herdr runs the via with that PATH. The CLI gets the commands from the Dispatcher. The Dispatcher makes them each time that it reads a Run, so a change of the setting applies also to the Executions that run. `get_run` gives the four commands, and the Run page the attach command, from the same read. The prefix has these names:

- `{vm}`: the VM, as Nomad names the node of the Execution's allocation.
- `{zone}`: the VM's zone, the node's `platform.gce.zone` attribute in Nomad. Off GCE, it is empty.

The run user and the terminal are in the suffix, not in your prefix. A prefix with `{run_user}` or `{terminal}` stops the Dispatcher at its start. ssh reads `-t` and `-T` after the host (OpenSSH 6.0 and later), so one prefix serves each command.

The person runs the commands on their computer, so the agent must not choose what they do or where they connect. The agent's run user is in the `docker` group, so an agent can become root on its VM and send the wrapper's calls with the VM's workload identity. So the prefix comes from your setting only, and the Dispatcher takes the VM and the zone from Nomad, for the allocation that holds the caller's workload identity. The wrapper sends only the run user. The Dispatcher refuses a run user that is not only letters, digits, `.`, `_` and `-`, or that has more than 255 of them. Root on a VM can change the attributes that its Nomad client reports, such as the zone. So when Nomad gives a VM or a zone that is not such a name, the Execution has no command. The CLI runs a command only when it reaches the Dispatcher over `https`, on the person's own computer, or over the tailnet with no proxy: over plain `http` on another network or through a proxy (`HTTP_PROXY`), a person who can change the traffic can change the command. For any other Dispatcher URL, the CLI prints the command and says why. A headless Execution has no terminal and no command.

Put `{zone}` only in an argument, such as `--zone {zone}`, never in a host name such as `{vm}.{zone}.example.com`. Root on a pooled VM can change the zone that the node reports. In a host name, the agent could then choose the host that the person connects to.

The default is `ssh {vm}`. On Google Cloud, the agent VMs have no public address, and their names and zones change. Use IAP:

```
DISPATCHER_VM_SSH=gcloud compute ssh {vm} --project PROJECT --zone {zone} --tunnel-through-iap --strict-host-key-checking=no --
```

- `--strict-host-key-checking=no` is a correct addition: a Spot VM comes back with new host keys, and the IAP tunnel already authenticates the connection to the VM.
- The `--` ends the options of `gcloud`: the suffix goes to ssh.
- Herdr runs its via as `sh -c '<via> "$1"'`, with its own command line in `$1`. The `#` at the end of the Herdr via makes the shell ignore that line, so the VM runs exactly `hc connect`. The CLI's `PATH=<folder>:"$PATH"` prefix goes in front of the via, so the `#` stays at its end.

`DISPATCHER_TAKE_OVER_ATTACH`, the setting of v0.31.0, is not a setting now. A Dispatcher that has it does not start, and its message gives the value of `DISPATCHER_VM_SSH`: the old value with no ` -t sudo -u {run_user} hc attach {terminal}` at its end.

The image's take-over rule lets the access group run exactly `hc attach take-over`, `hc attach shell`, `hc connect` and a login shell with no command (`sudo -iu <run user>`) as the run user (see the [recipe's guide](../factory/image/README.md#the-take-over-rule)). A root shell needs general sudo on the VM. On Google Cloud, give the role `roles/compute.osAdminLogin` only on each dev environment's VM, and only to the person who started that dev environment, never on the instance template or the project. The run user is in the `docker` group, so root adds little to what the person has: it adds the Nomad client's key and the VM's service account. A person with only `roles/compute.osLogin` gets the attach command, the shell and the Herdr via, and `solidtrace env shell --root` says that sudo refused it.

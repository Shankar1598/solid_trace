# The local factory stack

A Docker Compose stack to build and test the factory on one machine, in place of the cloud resources. It has:

- **Nomad**: one server with ACLs, as in dev mode. It has no client of its own, so Nomad places each task on the agent machine.
- **One agent machine**: a container that the agent VM image recipe ([../image/agent-vm.sh](../image/README.md)) makes, through [agent-machine/Dockerfile](agent-machine/Dockerfile). It is a Nomad client with `raw_exec`. It has the run user `agent` (not root, in the `docker` group), the one sudoers rule of a take-over, `hc`, Claude Code at the pinned version with its first-run dialogs accepted, the wrapper and the agent CLI of this checkout, and the proxy settings. It has no credentials.
- **The agent machine's firewall**: a container that owns the agent machine's network namespace, as a VPC firewall is outside a VM.
- **Squid**: the only way out, with the default allowlist of the reference configuration ([../reference/squid/allowlist.txt](../reference/squid/allowlist.txt)).

The dev SolidTrace runs on the host, as usual. With `FACTORY_STACK_DISPATCHER=1`, the stack also has the Dispatcher (from its image) and the fake Forge and Tracker ([The Dispatcher on the local stack](#the-dispatcher-on-the-local-stack)).

`stack up` first builds the wrapper and the agent CLI of this checkout (`factory/image/build`, into `agent-machine/bin`, which git ignores). Then the Dockerfile runs the recipe in two layers: all but the two binaries, then the binaries. So a change to the wrapper does not download Claude Code again.

## Where it runs

The stack runs alone on the dev box (4 CPUs, 11 GB), beside the dev SolidTrace, with no flow stack running. Its containers have memory limits of about 2.2 GB in total. It needs Linux 5.14 or later with cgroup v2, and Docker with Compose v2. The first build downloads Claude Code (about 370 MB).

An agent runs each start, smoke check and image build through `~/.cache/solid-trace/software-factory-notes/slot.sh exclusive`, and stops the stack when it finishes.

## Start and stop it

From the repository root:

```sh
factory/local/stack up      # build the images, start the stack, wait for the agent machine
factory/local/stack down    # stop the stack, and delete its containers and volumes
factory/local/stack clean   # the same, and delete its images (about 1 GB)
factory/local/smoke         # start the stack, check it, and stop it again
```

The smoke check also runs the cgroup cases of the wrapper's kill boundary (`factory/internal/killboundary`) as root in a raw_exec task, with the processes of each case as the run user (`checks/kill-boundary-tests.nomad.hcl`). It builds their test binary with Go and no cgo, and copies it to the agent machine. With no Go, that check skips. Only this check: `SMOKE_ONLY='kill boundary' factory/local/smoke`.

It also runs the wrapper's run-user cases (`factory/wrapper`) as root in a raw_exec task, with the run user `agent` (`checks/run-user-tests.nomad.hcl`): the harness, its tools and git run as `agent` (git in the kill boundary), the wrapper makes its own directory, and `agent` cannot read the wrapper's secrets or change its files. Their test binary is static (the tests start a Dispatcher with SQLite through cgo), so the build needs Go and a C compiler. A last check (`checks/identity-file-check.nomad.hcl`) proves that `agent` cannot read a raw_exec task's identity file or reach the task's directory. Only these checks: `SMOKE_ONLY='run-user cases|identity file' factory/local/smoke`.

The images and Docker's build cache take about 1.5 GB of disk. When the disk is nearly full, use `stack clean` when you finish.

The compose project is `factory-local`. It has its own containers, networks and volumes, and publishes no port on the host. It does not touch the dev SolidTrace's containers or data, or a flow stack.

Other commands:

```sh
factory/local/stack nomad job status    # the Nomad CLI on the server, with the management token
factory/local/stack shell agent         # a shell on the agent machine as the run user
```

`FACTORY_STACK_PROJECT=<name>` gives the stack another compose project, so that an agent in a worktree does not use the stack of another agent.

## The Runner's tests

The Nomad Runner's tests (`factory/nomadrunner`, build tag `factorystack`) run against this stack's Nomad. They do not skip: with no stack, they fail. One command starts a stack with the compose project `factory-runner-test`, runs them, and stops the stack:

```sh
factory/local/test-runner                  # all of them
factory/local/test-runner -run Lost ./nomadrunner/
```

For these tests only, `FACTORY_STACK_NOMAD_API=1` adds [compose.nomad-api.yml](compose.nomad-api.yml): a forwarder that publishes Nomad's HTTP API on a free port of 127.0.0.1, because the host has no address on the internal factory network. Then `stack nomad-env` gives `NOMAD_ADDR`, `NOMAD_TOKEN` and `AGENT_MACHINE`. The test process is the Dispatcher. Each task prints what it got (such as its workload identity JWT) in place of the wrapper, and the test reads it through Nomad's API. The lost machine test pauses the agent machine's container (`docker pause`) until Nomad marks its node down, then continues it, and checks that the lost Execution's task stops and that Nomad does not place it again. These tests are also a step of the release suites ([docs/agents/testing.md](../../docs/agents/testing.md)).

The agent machine's Nomad client has `max_kill_timeout = "120s"`, as the Runner's job needs. The image recipe writes it, with `raw_exec` on, to `/etc/nomad.d/factory.hcl`; [agent-machine/client.hcl](agent-machine/client.hcl) has the local stack's own settings. The entrypoint gives the recipe's `/etc/factory/proxy.env` to the Nomad client, as systemd does on a VM.

## The network rules

| From the agent machine | Result |
|---|---|
| Squid (`squid:3128`) | Allowed |
| Nomad RPC (`nomad:4647`) | Allowed |
| The Dispatcher's private listener (port `DISPATCHER_PORT`, default 7600, as `DISPATCHER_LISTEN`), direct: `NO_PROXY` has its host, `dispatcher` | Allowed |
| A host of the allowlist, through Squid (HTTPS on port 443, or HTTP on port 80) | Allowed |
| The dev EventStore, through Squid (`http://host.docker.internal:4000`) | Allowed |
| Each other host or port, through Squid | Squid refuses it (403) |
| Each other connection: the internet, the host, Nomad's HTTP API | Refused |
| A new connection into the agent machine | Refused |

The dev Console listens on 127.0.0.1 only, so the agent machine cannot reach it. Squid writes each request, with its host, to its log (`docker compose -p factory-local logs squid`).

Nomad's ACLs are on, so a process on the agent machine cannot use the local Nomad API with no token. `stack up` bootstraps the ACLs and keeps the management token in the server's volume.

ACLs do not stop a Nomad client from registering, so client introduction is strict: a client registers only with an introduction token. `stack up` makes one for the agent machine's client and writes it to the client's state directory, which only root can read. A Nomad client that the run user starts cannot register, so Nomad never places a Run's task on it. The smoke check proves this.

## The Dispatcher on the local stack

`FACTORY_STACK_DISPATCHER=1` (for each command) adds [compose.dispatcher.yml](compose.dispatcher.yml). Start the dev SolidTrace on the host first (Console on 4001, ingest on 4000):

```sh
FACTORY_STACK_DISPATCHER=1 factory/local/stack up        # also the Dispatcher, the fakes, and the Console settings
FACTORY_STACK_DISPATCHER=1 factory/local/stack dispatcher accounts add account-1 < <token file>
FACTORY_STACK_DISPATCHER=1 factory/local/stack status    # the Dispatcher's status call
FACTORY_STACK_DISPATCHER=1 factory/local/stack dispatcher accounts remove account-1
FACTORY_STACK_DISPATCHER=1 factory/local/stack down      # also deletes the Console settings and the state directory
```

`stack up` runs `rails factory_demo:up` in `console/`: a Dispatcher API token, and the Console and Dispatcher URLs. It writes the Dispatcher's settings in the state directory (`FACTORY_STACK_STATE`, default `~/.local/state/solidtrace-factory/<project>`, mode 700), not in the repository. Then `solidtrace start` on the repository `bitbucket.org/example/factory-test` makes a real Run: the fake Forge serves that repository (from [fakes/test-repo](fakes/test-repo)), with one check, `readme`. Its `.claude/settings.json` sets the cheapest model.

How it differs from the reference configuration (Seam 3):

- The Dispatcher uses the host's network, so that it reaches the dev SolidTrace on `localhost`. Its private listener is on the `docker0` address (port 7600). On the factory network, the `dispatcher` name is a forwarder to it (`dispatcher-gateway`).
- The Dispatcher reaches Nomad's API and the fakes on ports that the stack publishes on 127.0.0.1. Agents reach the fakes as `forge` and `tracker` on the factory network. `forge` is on the default allowlist. The fake Forge has a fixed token.
- The fake Tracker is the fake Linear API over HTTP.
- Squid reads the allowlist file that the Dispatcher writes, and a loop reloads Squid when the file changes.
- The agent's MCP URL (`localhost:4001`) is the host's, so the agent machine cannot reach it.
- Links to a PR are `http://forge/...`, which the host cannot open.

## Dev environments on the local stack

With `FACTORY_STACK_DISPATCHER=1`, the stack has the environment kind `dev-local` (`dev-local=1024:environment:2`) and its Nomad node pool. The Dispatcher's VM commands are [environment-vm](environment-vm). The create starts an agent machine as the VM, from the same two images as the agent machine. Its containers are `<project>-<vm>` and `<project>-<vm>-firewall`, with `<vm>` the VM's name, such as `env-alice-<run id>`. Its Nomad node name is the VM's name, in the node pool `dev-local`. A create that stopped half-way makes the VM again at the next try. The create gets the VM's data disk (`{data_disk}`, such as `data-<run id>`), which is two Docker volumes, `<project>-<disk>-workspace` at `/workspace` and `<project>-<disk>-home` at the run user's home. A new volume gets the files of the image, as a new data disk on Google Cloud gets a copy of the image's home. The local machine has no Docker of its own, so its data disk has no Docker data. The delete removes the two containers and keeps the data disk. The next dev environment of the same person, Project, base branch and kind gets the same volumes, when no other dev environment has them and it does not start with `--fresh` (docs/factory.md, Environment pools, step 6). The disk delete (`environment-vm delete-disk`) removes the two volumes of a data disk when no VM had it for `FACTORY_STACK_ENVIRONMENT_DISK_KEEP` (`DISPATCHER_ENVIRONMENT_DISK_KEEP`, 720h when not set; set it before `stack up`, such as `2m` to see the delete). `stack down` removes each VM and each volume that is left.

Before the first dev environment, save the Personal Bitbucket token of `admin@solidtrace.local`. The Dispatcher refuses the start of a dev environment of a person who does not have it. Sign in to Console as `admin@solidtrace.local`, open Settings → Get started, step 2, Personal Bitbucket token, paste `person-token-for-tests`, and save. The fake Forge takes this token, and records its pushes as pushes of `admin@solidtrace.local` (`FAKES_PERSON_TOKENS` in [compose.dispatcher.yml](compose.dispatcher.yml)). For another person, add `<token>=<email>` to `FAKES_PERSON_TOKENS`, and save that token as the person's.

At its first start on a data disk, the wrapper runs `claude install` in the home: Squid must allow `downloads.claude.ai`, as the default allowlist does. Sign in with `/login` in `claude`: the home volume keeps the sign-in for the next dev environment on that data disk.

A VM that Google takes back comes back with the same name and disk. On this stack, stop the VM's machine container and start it again (`docker stop <project>-<vm>`, then `docker start`): the container keeps its files, and its Nomad client joins again as the same node. The dev environment waits for it, and its next shell has the checkout and the home as they were. A VM that does not come back in `FACTORY_STACK_ENVIRONMENT_RETURN_WAIT` (`DISPATCHER_ENVIRONMENT_RETURN_WAIT`, 15m when not set; set it before `stack up`) is deleted, and the dev environment continues on `<vm>-2`, such as `env-alice-<run id>-2`, with the same data disk: the checkout and the home are as they were.

For these commands only, the Dispatcher's container has the host's Docker socket and the static Docker CLI (from the `docker:cli` image, through the `docker-bin` volume). That is root on the dev box, as the agent machine's root is. The agent machines cannot reach the Dispatcher's container: it is on the host's network, and the factory network reaches only its private listener.

The take-over attach template (`docker exec ... <project>-{vm} ...`) works for a VM too, because the VM's container name has the same form.

## A take-over on the local stack

The wrapper starts the `hc` core as the run user. Then a person attaches as a member of the access group, `factory-access`. On this stack that is the user `engineer`, which only the Dockerfile's `local` target has; the `agent-vm` target (the image recipe) has no member of the group:

```sh
docker exec -it -u engineer factory-local-agent-machine-1 sudo -u agent hc attach take-over
```

`hc attach` needs a terminal, so `docker exec` needs `-t`. The Herdr app uses `hc connect`, which speaks the hc protocol on its input and output and shows nothing in a terminal. Start the core before the first `hc attach` or `hc connect`. When no core runs, they start one of their own, and that core gets the `SUDO_*` variables.

For a take-over (`solidtrace take-over <run id>`), the wrapper of the Run's Execution continues on the machine in a new Execution, in a new cgroup. It starts the core as `agent` in that cgroup, with no `SUDO_*` or `HC_*` variable, and starts `claude --resume <session id>` in a terminal named `take-over`. Then it checks that the core and its holder are in the cgroup. When they are not (a core that an early `hc attach` or `hc connect` started), it kills them and starts its own core: the early connection drops, and you attach again. Only a core that starts outside the cgroup again each time (such as one that systemd starts) stops the take-over. `solidtrace take-over` and `solidtrace attach` wait until the terminal is ready, and then attach you. When you run the attach command yourself, first wait until `solidtrace attach --no-attach <run id>` says that the terminal is ready. On this stack, `DISPATCHER_VM_SSH` is `<checkout>/factory/local/vm-ssh factory-local-{vm}` (the stack sets it with `FACTORY_STACK_DISPATCHER=1`): `{vm}` is the Nomad node's name (`agent-machine-1`). `vm-ssh` reaches the container as ssh reaches a VM: it reads `-t` or `-T` after the container, and runs the rest with `sh -c` as `engineer`, a member of the access group. The Dispatcher of this stack listens on the `docker0` address over plain http, and the CLI runs an attach command only from an https, loopback or tailnet Dispatcher. So at `http://<docker0 address>:7600` the CLI prints the attach command and does not run it. To be attached, forward a loopback port to the Dispatcher and give the CLI that address with `--dispatcher` on each command (the CLI does not keep it):

```sh
socat TCP-LISTEN:7600,bind=127.0.0.1,fork,reuseaddr TCP:<docker0 address>:7600 &
solidtrace take-over --dispatcher http://127.0.0.1:7600 <run id>
```

After `stack up` replaces the agent machine, wait until Nomad marks the old node down before a take-over: until then, Nomad can place the take-over on the old node, and it ends as a lost machine.

The smoke check runs the wrapper's take-over cases as root under raw_exec (`checks/take-over-tests.nomad.hcl`, cluster check 6). One case uses the image's real `hc`: the core is in the take-over Execution's cgroup with no `SUDO_` variable, and `engineer` reaches it with `sudo -u agent hc connect`. Only this check: `SMOKE_ONLY='take-over as root' factory/local/smoke`.

It also runs the wrapper's restore and restart cases as root under raw_exec, with the run user `agent` (`checks/restart-tests.nomad.hcl`, ticket 66): a preempted, a stopped and a lost machine restart the Run, the new Execution's git restores the save as `agent`, a person's push wins over the save, and the fourth lost machine in a row fails the Run. Only this check: `SMOKE_ONLY='restore and the restart' factory/local/smoke`.

## What is different from an agent VM

- No Docker socket and no Docker daemon. The end procedure skips `docker kill`.
- No autoscaling, and no Machine notice from the cloud.
- No ssh: a take-over uses `docker exec`.
- The agent machine container has `SYS_ADMIN` and no AppArmor profile, so that cgroup v2 is writable and the Nomad client can mount each task's secrets directory. It has no `NET_ADMIN`, so no process on it can change the firewall.
- Root on the agent machine is root on the dev box, not root on a VM that holds one Run. The container shares the dev box's kernel with no user namespace, and `SYS_ADMIN` lets root remount `/proc/sys` and `/sys` writable. So the local stack never gives the run user a way to root: no Docker daemon in the container, no sudo for the run user, no setuid or setgid program other than Debian's own and `sudo`, and no program with a file capability. The smoke check proves this. If a later ticket needs Docker on the local stack, it uses a rootless daemon or a separate container, not a daemon in the agent machine container.

## Claude Code's first-run dialogs

The wrapper deletes the run user's home after each Execution, and it sets `CLAUDE_CONFIG_DIR`. So the image recipe keeps the accepted dialogs in files that root owns, not in the home ([../image/files](../image/files)):

- `/etc/claude-code/managed-settings.json` (Claude Code's managed settings, which the run user cannot change): no bypass-mode warning. The wrapper sets `DISABLE_AUTOUPDATER=1` in the harness of each task Run and each take-over, so that the pinned version stays. A dev environment uses neither file: its `claude` is a native install in the home that updates itself, with its own first-start screens.
- `/etc/factory/claude.json`: the template of the run user's `.claude.json`, with the onboarding done. For each take-over, the wrapper's `harness-env` step (as the run user, just before Claude Code starts) puts its keys in `$CLAUDE_CONFIG_DIR/.claude.json` and adds `projects["<checkout>"].hasTrustDialogAccepted`; the keys that the headless Executions wrote there stay. The headless form (`claude -p`) shows no first-run dialog. Claude Code trusts a checkout only at its exact path.

The smoke check starts Claude Code in the same way: from a new, empty home and a new `CLAUDE_CONFIG_DIR`.

## The wrapper's fixed paths

The paths are the same on each agent machine, so that a resume works on any of them:

| Path | Default (environment variable) | After the Execution |
|---|---|---|
| The checkout of a repository: `<workspace>/<host>/<workspace>/<name>`, on the Run's branch `agent/<run id>` | `/workspace` (`WRAPPER_WORKSPACE`) | Deleted for a task Run; kept on the data disk for a dev environment |
| The run user's home: `HOME`, `.gitconfig.factory` (the credential helper, for the forge's git URL only, git over ssh rewritten to HTTPS, and the name and email of commits; `.gitconfig` includes it at its start), and `CLAUDE_CONFIG_DIR` = `<home>/.claude` | `/home/agent` (`WRAPPER_HOME`) | Deleted for a task Run; kept on the data disk for a dev environment |
| The caches: `XDG_CACHE_HOME` | `/var/cache/factory` (`WRAPPER_CACHE`) | Kept |

`CLAUDE_CODE_PROJECT_DIR_NAME` is the repository with each character that is not a letter or a digit changed to `-`, such as `bitbucket-org-team-shop`. In a monorepo, the agent's working directory is the Project's folder in the checkout. Before each end, the wrapper pushes each commit of the Run's branch that is not on the remote. This push reads no git configuration or hook that the agent can change. When it fails twice (for example, a person pushed to the branch), the commits go to `refs/agent-wip/<run id>`, and the Execution's end reason says so. For a task Run, the setup first deletes a workspace and a home that an earlier Execution left. A dev environment keeps the checkout and the home of an earlier Run on its data disk ([docs/factory.md](../../docs/factory.md#environment-pools), step 6).

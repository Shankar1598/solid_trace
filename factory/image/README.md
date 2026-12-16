# The agent VM image recipe

[agent-vm.sh](agent-vm.sh) is the recipe for the image of an agent VM. You bake it with your own image pipeline (such as Packer, or a startup step of your image build) on Debian 12. The local factory stack's agent machine is made from the same recipe ([../local/agent-machine/Dockerfile](../local/agent-machine/Dockerfile)).

## What it installs

| Part | Where | Version |
|---|---|---|
| Claude Code | `/usr/local/bin/claude` | pinned in the recipe (`CLAUDE_CODE_VERSION`), checked by its SHA-256 |
| `hc` (Herdr core) | `/usr/local/bin/hc`, a link to `herdr-core` | pinned in the recipe (`HC_VERSION`), checked by its SHA-256 |
| Vector, which the wrapper starts to send a Run's Logs | `/usr/local/bin/vector` | pinned in the recipe (`VECTOR_VERSION`, the version of the install's Vector), checked by its SHA-256 |
| The wrapper | `/usr/local/bin/factory-wrapper` (the Nomad Runner's default command) | the version that `build` gives it (`factory-wrapper version`) |
| The agent CLI | `/usr/local/bin/solidtrace` | the version that `build` gives it (`solidtrace --version`) |
| The SolidTrace marketplace and the solidtrace plugin, owned by root. At each start of a dev environment, the wrapper installs the plugin from it, with no network | `/opt/solidtrace/marketplace` | the plugin of the checkout or the release that `build` copies, the release of the wrapper and the CLI |
| Claude Code's first-run dialogs of a task Run, accepted | `/etc/claude-code/managed-settings.json` and the template `/etc/factory/claude.json`, owned by root | |
| The run user `agent`: not root, in the `docker` group, with no password | | |
| The access group (default `factory-access`), with no member | | |
| The one sudoers rule | `/etc/sudoers.d/factory-take-over` | |
| git: no credential helper of the system, and git over ssh to GitHub and Bitbucket (also `ssh.bitbucket.org`) rewritten to HTTPS | `/etc/gitconfig` | |
| The proxy settings | `/etc/factory/proxy.env`, `/etc/environment`, and a systemd drop-in for `docker.service` and `nomad.service` | |
| The Nomad client's settings for the Runner's job: `raw_exec` on, `max_kill_timeout = "120s"` | `/etc/nomad.d/factory.hcl` | |
| The directory of the Executions | `/var/lib/factory/executions`, mode 711, owned by root | |
| The boot unit of a dev VM's data disk, enabled, the drop-ins of containerd and Docker that want it, and Nomad's drop-in that requires it (`e2fsprogs` for its format) | `/etc/systemd/system/factory-data-disk.service`, `/usr/local/sbin/factory-data-disk`, `/etc/systemd/system/multi-user.target.wants/factory-data-disk.service`, `/etc/systemd/system/{containerd,docker,nomad}.service.d/factory-data-disk.conf` | |

## The data disk of a dev VM

A dev environment's VM has a data disk with the device name `data` ([docs/factory.md](../../docs/factory.md#environment-pools), step 6). The boot unit `factory-data-disk.service` starts at boot, before containerd, Docker and Nomad. containerd and Docker want it and start after it, also when Nomad starts later. It waits for udev and the network, and asks the metadata server whether the VM has a disk with the device name `data`. When the server lists one, the unit waits up to 60 seconds for `/dev/disk/by-id/google-data`, and fails when the link does not come. When the server lists none (an agent VM), the unit mounts nothing. When the server does not answer (not on Google Cloud), a VM with no disk at that path mounts nothing. An empty disk gets ext4 on the whole device, with the label `factory-data` and no partition table: a data disk never has a root partition that the kernel could take as the root. A disk is empty only when `blkid` finds nothing on it (exit 2) and its first MiB reads as zeros: `blkid` exits 2 also when it cannot read the disk. The unit mounts the disk at `/var/lib/factory-data`, and its folders `workspace`, `home`, `docker` and `containerd` at `/workspace`, `/home/agent`, `/var/lib/docker` and `/var/lib/containerd`. At the first use, `home` gets a copy of the image's `/home/agent`, with its owner. A disk that the unit cannot use (a partition table, another file system or label, a disk that `blkid` cannot identify, a format or a mount that fails) fails the unit, with the error on the serial console. Nomad requires the unit, so then Nomad does not start, and no Execution writes to the boot disk by mistake. containerd and Docker only want the unit: when it fails, they start, with their data on the boot disk. On a dev VM, the unit mounts nothing when the metadata server does not answer and the link is not there. Then `/workspace` and the home are not mount points, and the wrapper refuses the dev environment.

It does not install Nomad (its licence is BSL, [ADR 0019](../../docs/adr/0019-agents-run-on-nomad-and-the-factory-is-a-separable-module.md)) or Docker. Your pipeline installs them (and empties the Nomad package's `/etc/nomad.d/nomad.hcl`, which turns on a Nomad server), and the operator's own Nomad client file in `/etc/nomad.d` gives the servers, the node pool and the introduction token. The recipe makes the `docker` group, and the Docker package uses it.

The image has no credential of any kind. A Run gets its tokens from the Dispatcher. The git credential helper of each Execution is a file that the wrapper writes in the Execution's secrets directory, for the forge's URL only; the image has no helper of its own.

## Bake it

```sh
factory/image/build /tmp/factory-bin v0.23.0      # the wrapper and the agent CLI, static, Linux x86_64, and the plugin
# Copy factory/image and /tmp/factory-bin to the build VM, then, as root:
FACTORY_PROXY_URL=http://10.100.0.3:3128 \
FACTORY_DISPATCHER_HOST=10.100.0.3 \
FACTORY_BIN_DIR=/tmp/factory-bin \
FACTORY_ACCESS_GROUP=factory-access \
  ./agent-vm.sh
```

| Setting | Meaning |
|---|---|
| `FACTORY_PROXY_URL` | Squid on the server VM, as `http://<host>:<port>`. Required. No user name or password. |
| `FACTORY_DISPATCHER_HOST` | The host of the Dispatcher's private listener. Tools reach it direct, not through the proxy (Squid refuses its port). Required. |
| `FACTORY_BIN_DIR` | The directory with `factory-wrapper`, `solidtrace` and the folder `marketplace` (the marketplace file and the plugin). Required. |
| `FACTORY_ACCESS_GROUP` | The POSIX group that OS Login gives to each person of your Google group. Default `factory-access`. |
| `FACTORY_DOWNLOAD_CACHE` | A directory that keeps the downloads for the next run. |

The run user is always `agent`, the wrapper's default (`WRAPPER_RUN_USER`, and `WRAPPER_HOME` `/home/agent`). Nothing gives another name to the wrapper, so the recipe refuses `FACTORY_RUN_USER` with another name, and a user `agent` with the user id 0.

The recipe checks each setting before it changes anything, and refuses a name or a value that could change the sudoers rule or an environment file. A second run changes nothing. An argument `system` or `factory` runs only one part: `system` is all but the two binaries and the plugin of this repository, and `factory` installs them.

`NO_PROXY` has `localhost`, `127.0.0.1`, the metadata server (`169.254.169.254`, `metadata.google.internal`) and the Dispatcher's host.

To change a pinned version, change the version and its SHA-256 at the top of `agent-vm.sh`.

## The take-over rule

```
%factory-access ALL=(agent) NOPASSWD: /usr/local/bin/hc connect, /usr/local/bin/hc attach take-over, /usr/local/bin/hc attach shell, /bin/bash ""
```

A member of the access group runs exactly `sudo -u agent hc attach take-over` (the terminal of a take-over), `sudo -u agent hc attach shell` (the shell of a dev environment), `sudo -u agent hc connect` (the Herdr app) or `sudo -iu agent` (a login shell of the run user with no command, for `solidtrace env shell`), with no password, and nothing else: no other command, no other argument, no other user, no `-E`, no shell with a command. `/bin/bash ""` is the run user's shell from `/etc/passwd` with no argument, which `sudo -i` runs. The login shell gives no new right: `hc attach shell` gives the same shell. Herdr runs `hc connect` exactly, because the Dispatcher's Herdr via drops the command line that Herdr adds (docs/factory.md, "The VM-ssh setting"). The run user and each other user have no sudo rule. This gives the person the run user's rights, and root on that VM through the `docker` group; that is accepted, because the VM holds one Run. Attach only to a core that the wrapper started: when no core runs, `hc attach` or `hc connect` starts one of its own, and that core gets the `SUDO_*` variables.

The rule is the one sudoers rule only when two more things are true:

- Give the Google group the role `roles/compute.osLogin` on the agent VMs. Give `roles/compute.osAdminLogin` only on one dev environment's VM, and only to the person who started it, for `solidtrace env shell --root`; never on the instance template, the task VMs or the project. OS Login gives general sudo to each person with the admin role, through sudoers files of its own. The run user is in the `docker` group, so root on a dev environment's VM adds only the Nomad client's key and the VM's service account.
- The base image has no other sudoers rule. At the end of its sudoers step, the recipe fails with a message that starts "no general sudo" when `/etc/sudoers.d` has a file other than `README` and `factory-take-over` (for example, a rule that a cloud guest agent wrote for the user of the image build), or when the group `sudo` has a member, in its member list or as a user's primary group (Debian's `/etc/sudoers` gives that group all commands). Remove that file or member from the base image, and run the recipe again.

## Test it

```sh
factory/image/test             # the recipe in a clean Debian container
factory/image/test-data-disk   # the data disk's boot script on loop devices
factory/local/smoke            # the local stack, whose agent machine the recipe made
```

`test-data-disk` runs the boot script of the data disk as root in a privileged container of the recipe's base image, with the host's `/dev`, on loop devices, with a fake metadata server: no disk, an agent VM, a data disk whose link comes late or does not come, an empty disk, the same disk at the next boot, a disk with a partition table, a disk with two file systems, a disk with data and no file system, and an ext4 disk with another label. It detaches its loop devices at the end. It does not start systemd: `test` checks the unit, its link in `multi-user.target.wants` and the drop-ins in the files.

`test` builds the wrapper and the agent CLI, runs the recipe in a clean Debian container with the run user `agent` and an access group that is not the default, and checks the refusals of bad settings and of a download with another SHA-256, a second run, the versions, the terminal status that hc gives the wrapper, the owners and modes, the sudoers rule and what it refuses, the refusal of a base image with another sudo rule, the dialogs, the proxy settings, git, and the data disk's unit with its drop-ins. It keeps the downloads in the Docker volume `factory-image-test-downloads`; `FACTORY_IMAGE_TEST_CLEAN=1` deletes it. An agent runs each of the two through `~/.cache/solid-trace/software-factory-notes/slot.sh exclusive`.

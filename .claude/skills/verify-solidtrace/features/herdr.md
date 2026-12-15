# Herdr

A person adds a dev environment to Herdr on their computer with `solidtrace env start` or `solidtrace env herdr <run id>`. The CLI adds the VM as a Herdr machine with the VM's name, such as `env-alice-<run id>`. Then it starts `claude` in the checkout, in a terminal of that machine with the name `claude`. The Herdr app is only a client of the hc core. So `hc machine ls`, `hc get` and `hc read` show what the app shows.

## Sub-features

- `herdr-add`: `solidtrace env herdr <run id>` runs `hc machine add --name <vm> --via <via>` and prints `Added the Herdr machine <vm> for dev environment <run id>.`
- `herdr-claude`: the same command runs `hc run --on <vm> --name claude --no-parent --bg bash -lic claude` and prints `Started claude in the checkout, in the Herdr machine <vm> (terminal <vm>/claude).` A second run prints `claude already runs in the Herdr machine <vm> ...` and exits with 0.
- `herdr-start`: `solidtrace env start` does the same steps when the shell is ready, before it attaches you or prints the ready lines. With no `hc` on PATH, it prints one line that names `solidtrace env herdr <run id>`. When a step fails, it prints the error and the `hc` commands on stderr, and its exit code does not change.
- `herdr-gcloud`: with `gcloud` on PATH, the via starts with `PATH=<folder of gcloud>:"$PATH" `.
- `herdr-cleanup`: before the add, the command removes the other machines of the same Run. It also removes each `env-*` machine whose Run the Dispatcher gives as done, failed or stopped. An `env-*` machine stays when the Dispatcher does not know its Run or does not answer.
- `herdr-remove`: `solidtrace env herdr --remove <run id>` removes the machines of the Run.

## How to get to it (user POV)

- `solidtrace env start --region <region>` in a terminal, with `hc` on PATH.
- `solidtrace env herdr [--remove] <run id>` for a dev environment that runs.
- The Herdr app on the person's computer shows the machine and its `claude` terminal.

## Driving it with verify

Preconditions:

- A dev environment that you can start, with its shell ready: the local factory stack with `FACTORY_STACK_DISPATCHER=1` (`factory/local/README.md`, "Dev environments on the local stack"), or the flow stack.
- An hc core that only this check uses. Never use the hc core of the box.

- **Isolate an hc core.** Run these commands in a new shell. Then run each `hc` and `solidtrace` command of this recipe in that shell:

  ```bash
  H=$(mktemp -d)
  mkdir -p "$H/home" "$H/run" "$H/config" "$H/data" "$H/state"
  chmod 700 "$H/run"
  for v in $(env | grep -o '^HC_[A-Z_]*'); do unset "$v"; done
  export HOME="$H/home" XDG_RUNTIME_DIR="$H/run" XDG_CONFIG_HOME="$H/config" XDG_DATA_HOME="$H/data" XDG_STATE_HOME="$H/state"
  export SOLIDTRACE_CONFIG_DIR=<the solidtrace config folder of a signed-in person>
  hc machine ls --json
  ```

  The first `hc` command starts a core of its own in `$H`. The result is `{"machines":[]}`. Without `SOLIDTRACE_CONFIG_DIR`, the CLI looks for its sign-in in `$H/config/solidtrace`, and finds none.
- **Start and add.** `solidtrace env start --dispatcher <url> --project <project> --region <region> --no-attach`. Stdout has `Added the Herdr machine <vm> for dev environment <run id>.`, then `Started claude in the checkout, ...`, then `Dev environment <run id> is ready on <vm>.` The exit code is 0.
- **See what the app shows.** `hc machine ls --json` has the machine `<vm>`, with `"state":"connected"` and the via in `target`. `hc get <vm>/claude` exits with 0, with `"state":"live"`, and its `foreground.cwd` is the checkout. `hc read <vm>/claude` prints the screen of `claude`. When the terminal is not there, `hc get` exits with 3 and the kind `not_found`.
- **Run it again.** `solidtrace env herdr --dispatcher <url> <run id>`. Stdout has `claude already runs in the Herdr machine <vm> (terminal <vm>/claude).` The exit code is 0.
- **Remove.** `solidtrace env herdr --dispatcher <url> --remove <run id>`. Stdout is `Removed the Herdr machine <vm>.`, and `hc machine ls --json` does not have it.
- **Clean up.** `hc server stop`. Then delete `$H`.

## Gotchas

- hc finds its core through `XDG_RUNTIME_DIR`. A shell with the box's own `HOME` or `XDG_RUNTIME_DIR`, or with an `HC_*` variable, changes the box's own Herdr. `XDG_RUNTIME_DIR` must have mode 700.
- The core gets the environment of the first `hc` command, and it runs each via with that environment. Start it from the isolated shell, with `docker` on PATH for the local stack.
- The local stack's via goes through `docker exec`. `docker exec` does not join its arguments into a shell line, so `factory/local/vm-ssh` puts `sh -c` at its end. `ssh` and `gcloud compute ssh` join them. So the local stack does not prove the via string of `gcloud`. The CLI's unit tests prove the `PATH=` prefix. Only a real VM proves `gcloud`.
- hc refuses a second machine of the same core, with the kind `already_added`. The CLI removes the other machines of the same Run before it adds the machine. A machine that you add by hand stops the add.
- `hc run` prints its error as JSON on stderr. The kind `name_taken` means that a live terminal has the name `claude`.
- `hc run --on` starts a program in the home of the run user. Only the login shell (`bash -lic`) reads the profile, which goes to the checkout. A plain `hc run --on <vm> claude` starts in the home, with no tokens.
- With `gcloud` on PATH, the via in `target` starts with `PATH=<folder of gcloud>:"$PATH" `. With no `gcloud`, it is the Dispatcher's `herdr_via`.
- The flow `runs.spec.ts` uses a fake `hc`. It proves the arguments of `hc`, not a connection to the VM.

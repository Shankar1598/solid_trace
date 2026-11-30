# Install SolidTrace for Claude Code: a guide for agents

You are Claude Code, on the machine of a person who wants to record their Agent sessions in SolidTrace. Do the steps below, in sequence. At the end, this machine has the `solidtrace` CLI, the `solidtrace` plugin and a sign-in to the person's SolidTrace instance.

## The values

The prompt that sent you here gives three values. Use them where this guide shows:

- `<version>`: the SolidTrace release, such as `v0.28.0`. If the prompt says "the newest release", find its tag with this command. The tag is the last part of the URL that it prints:

  ```bash
  curl -fsSLI -o /dev/null -w '%{url_effective}\n' https://github.com/Shankar1598/solid_trace/releases/latest
  ```

- `<console-url>`: the Console URL, such as `https://solidtrace.example.com`.
- `<ingest-url>`: the Ingest URL, such as `https://solidtrace.example.com:4443`.

## Rules

- Do not use `sudo` unless the person agrees first.
- Never print a token, and never show the contents of the solidtrace config directory's sign-in file.
- Windows is not supported. WSL is supported: on Windows, do the steps in a WSL shell.

## 1. Run the setup script

The script installs or upgrades the CLI and the plugin. It asks no questions. Do not give it the two URLs: the sign-in waits for the person, so step 3 does it.

```bash
curl -fsSL https://raw.githubusercontent.com/Shankar1598/solid_trace/<version>/cli/setup-claude-code.sh | SOLIDTRACE_VERSION=<version> sh
```

If the script ends with `Done`, go to step 3. If it gives a "Still to do" list, tell the person each item in it, but not the sign-in: step 3 does the sign-in.

If the script stops with an error (a line that starts with `setup:` or `solidtrace install:`), read the error and go to step 2.

## 2. If the script fails, do each part yourself

Do only the part that failed, and the parts after it.

### The CLI

1. Find the OS and the architecture. The file is `solidtrace-<os>-<arch>`:
   - `<os>` is `linux` when `uname -s` is `Linux`, and `darwin` when it is `Darwin`.
   - `<arch>` is `amd64` when `uname -m` is `x86_64` or `amd64`, and `arm64` when it is `aarch64` or `arm64`.
   - Other values are not supported. Tell the person and stop.
2. Download the file and the checksum file of the release:

   ```bash
   cd "$(mktemp -d)"
   curl -fsSLO https://github.com/Shankar1598/solid_trace/releases/download/<version>/solidtrace-<os>-<arch>
   curl -fsSLO https://github.com/Shankar1598/solid_trace/releases/download/<version>/SHA256SUMS
   ```

3. Check the SHA-256. Use `sha256sum` on Linux and `shasum -a 256` on macOS. The line of `solidtrace-<os>-<arch>` in `SHA256SUMS` must give the same value:

   ```bash
   grep " solidtrace-<os>-<arch>\$" SHA256SUMS
   sha256sum solidtrace-<os>-<arch>
   ```

   If the two values are not the same, do not install the file. Tell the person and stop.
4. Install the file as `solidtrace` in `~/.local/bin`, or in another folder that is on `PATH` and that the person can write:

   ```bash
   mkdir -p ~/.local/bin
   install -m 755 solidtrace-<os>-<arch> ~/.local/bin/solidtrace
   ~/.local/bin/solidtrace version
   ```

5. If the folder is not on `PATH`, tell the person to add it in their shell's start file. The plugin finds `solidtrace` only on `PATH`.

### The plugin

1. Read the marketplaces:

   ```bash
   claude plugin marketplace list --json
   ```

2. If the `solidtrace` marketplace is there, and it is not `Shankar1598/solid_trace` at the ref `<version>`, remove it. Claude Code does not add a marketplace of the same name at another tag. The remove also removes its plugins, and they keep no data:

   ```bash
   claude plugin marketplace remove solidtrace
   ```

3. Add the marketplace at the release's tag. Claude Code clones only the two folders after `--sparse`:

   ```bash
   claude plugin marketplace add Shankar1598/solid_trace#<version> --sparse .claude-plugin cli/plugin
   ```

4. Install the plugin. If `claude plugin list` shows `solidtrace@solidtrace` already, use `claude plugin update solidtrace@solidtrace`:

   ```bash
   claude plugin install solidtrace@solidtrace
   ```

5. Check that the list shows `solidtrace@solidtrace` as enabled:

   ```bash
   claude plugin list
   ```

## 3. Sign in

Run `solidtrace capture status`. If it shows `✓ Sign-in`, go to step 4.

`solidtrace login` waits until the person approves the sign-in in Console, so do not run it yourself. Ask the person to type this line in Claude Code. The `!` runs it in this session, and the person sees its output:

```
! solidtrace login --ingest-url <ingest-url> <console-url>
```

On a machine with no browser (for example, a dev VM over SSH), add `--device`. The command then shows a code, and the person types it on Console's device page on another device:

```
! solidtrace login --device --ingest-url <ingest-url> <console-url>
```

If `solidtrace` is not on `PATH`, use its full path, such as `~/.local/bin/solidtrace`. The approval page tells the person which repositories upload, and that each member of the Organization can read them. The person decides. Do not approve for them.

## 4. Check

```bash
solidtrace capture status
```

It marks each part with ✓ or ✗: the sign-in, the Claude Code plugin, the captured repositories list and the uploads. For each ✗, do what its text says, then run the command again. Some fixes are for an Admin, such as an empty captured repositories list. Tell the person about them.

A failed upload goes to `capture.log` in the solidtrace config directory: `~/.config/solidtrace` on Linux and `~/Library/Application Support/solidtrace` on macOS.

## 5. Finish

Tell the person:

1. Restart Claude Code. A running session does not load a new plugin.
2. Optional: to add the review skills (pstack, `/wait-what` and `deslop`), run `/solidtrace:setup-solidtrace-skills` in Claude Code after the restart.

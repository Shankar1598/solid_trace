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
- If the CLI cannot run on this machine, stop. This is so when the release has no file for this OS or architecture, when the SHA-256 check fails, or when `solidtrace version` gives "exec format error". Tell the person that capture cannot work on this machine without the CLI, and that the review skills of the plugin still work. Do not tell the person that the setup is done.

## 1. Run the setup script

The script installs or upgrades the CLI and the plugin, and installs the pstack plugin when it is not there. When it runs in Claude Code, it asks no questions. Do not give it the two URLs: the sign-in waits for the person, so step 3 does it.

```bash
curl -fsSL https://raw.githubusercontent.com/Shankar1598/solid_trace/<version>/cli/setup-claude-code.sh | SOLIDTRACE_VERSION=<version> sh
```

If the prompt or the person asks for auto-update, put `SOLIDTRACE_AUTO_UPDATE=1` next to `SOLIDTRACE_VERSION=<version>`. Then the machine keeps the CLI and the plugin at the release of the instance. If you install the CLI in step 2, run `solidtrace auto-update on` after it.

If the script ends with `Done`, go to step 3. Tell the person each line under `Done` that is not done, but not the sign-in: step 3 does the sign-in. When a line names `solidtrace bitbucket login`, tell the person to run it in a terminal if they open pull requests on bitbucket.org. A `!` command in Claude Code has no terminal, so the command refuses it. Never ask for the Bitbucket token in the conversation or in a file.

If the script stops with an error (a line that starts with `setup:` or `solidtrace install:`), read the error and go to step 2.

## 2. If the script fails, do each part yourself

Do only the part that failed, and the parts after it.

### The CLI

1. Find the OS and the architecture. The file is `solidtrace-<os>-<arch>`:
   - `<os>` is `linux` when `uname -s` is `Linux`, and `darwin` when it is `Darwin`.
   - `<arch>` is `amd64` when `uname -m` is `x86_64` or `amd64`, and `arm64` when it is `aarch64` or `arm64`.
   - Other values are not supported. Stop, as the rules tell.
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

   If the two values are not the same, do not install the file. Stop, as the rules tell.
4. Install the file as `solidtrace` in `~/.local/bin`. The plugin finds it there, also when that folder is not on `PATH`:

   ```bash
   mkdir -p ~/.local/bin
   install -m 755 solidtrace-<os>-<arch> ~/.local/bin/solidtrace
   ~/.local/bin/solidtrace version
   ```

### The plugin

The commands below run `claude`. When `claude` is not on `PATH` (for example, Claude Code runs as the VS Code extension), use the first that exists of `~/.local/bin/claude` and `~/.claude/local/claude`. Else use the newest `anthropic.claude-code-<version>-<platform>/resources/native-binary/claude` (the highest `<version>`) in the `extensions` folder of `~/.vscode`, `~/.vscode-insiders`, `~/.vscode-server`, `~/.cursor`, `~/.cursor-server`, `~/.windsurf` or `~/.windsurf-server`. Write its full path in place of `claude`. The setup script does the same.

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

### pstack

The review skills use the pstack plugin. When `claude plugin list` has no `pstack@cursor-plugins`, install it for this user. Add the marketplace only when `claude plugin marketplace list` has no `cursor-plugins`:

```bash
claude plugin marketplace add cursor/plugins
claude plugin install pstack@cursor-plugins --scope user
```

When this fails, tell the person, and go on: capture does not need pstack.

### Tools for the videos of same-page

`same-page` makes its videos with `uv`, `ffmpeg` and Node 22.19 or later. Install each one that is not there. Install `uv` in `~/.local/bin` with its script, and do not let it change the shell's profile:

```bash
curl -fsSL https://astral.sh/uv/0.12.10/install.sh | UV_NO_MODIFY_PATH=1 sh
```

When Homebrew is there, run `brew install ffmpeg node` for the ones that are not there. Else tell the person which are not there: their install can need `sudo`. When this fails, tell the person, and go on: only the videos need them.

The videos also need GSAP 3.15.0, which is free to use but not open source. The setup does not get it: on the first video in a repository, `same-page` asks where the team keeps its copy and writes the answer in `.solidtrace.yml`. See the skill's `video.md`.

## 3. Sign in

Steps 3 and 4 use the full path of the CLI, `~/.local/bin/solidtrace`, also in the line that you give the person: this session can have no `solidtrace` on `PATH`. Run `~/.local/bin/solidtrace capture status`. If it shows `✓ Sign-in`, go to step 4.

`solidtrace login` waits until the person approves the sign-in in Console, so do not run it yourself. Ask the person to type this line in Claude Code. The `!` runs it in this session, and the person sees its output:

```
! ~/.local/bin/solidtrace login --ingest-url <ingest-url> <console-url>
```

On a machine with no browser (for example, a dev VM over SSH), add `--device`. The command then shows a code, and the person types it on Console's device page on another device:

```
! ~/.local/bin/solidtrace login --device --ingest-url <ingest-url> <console-url>
```

The approval page tells the person which repositories upload, and that each member of the Organization can read them. The person decides. Do not approve for them.

## 4. Check

The plugin's hooks run the CLI in `~/.local/bin`, also when that folder is not on `PATH`. Run the check:

```bash
~/.local/bin/solidtrace capture status
```

`solidtrace capture status` marks each part with ✓ or ✗: the sign-in, the Claude Code plugin, the captured repositories list and the uploads. The uploads show … until the plugin's hooks run for the first time, after the person runs `/reload-plugins` or starts a new session. That is not a fault. For each ✗, do what its text says, then run the check again. Some fixes are for an Admin, such as an empty captured repositories list. Tell the person about them.

A failed upload goes to `capture.log` in the solidtrace config directory: `~/.config/solidtrace` on Linux and `~/Library/Application Support/solidtrace` on macOS.

## 5. Finish

The setup is done only when the check of step 4 shows ✓ for the sign-in and ✓ for the plugin. If it does not, tell the person which part is not done, and do not tell them that the setup is done.

When the setup is done, tell the person:

1. Run `/reload-plugins` in Claude Code, or start a new session. A running session does not load a new plugin until then.
2. To learn the skills, run `/solidtrace:tutorial`.

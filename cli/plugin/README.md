# SolidTrace for Claude Code

This plugin uploads your Claude Code Agent sessions to SolidTrace, when the repository of an Agent session is in your Organization's captured repositories. It also gives the review skills: `code-review`, `deep-review`, `open-pr`, `update-pr` and `try-pr` ([Agent sessions](../../docs/agent-sessions.md#record-what-each-review-found-the-review-skills)). `prove-it` proves the change of a session with the repository's verification skill, and replies with the links of its screenshots and videos ([Prove a change](../../docs/agent-sessions.md#prove-a-change-of-a-session-prove-it)). `autobuild` builds the spec or the task of the conversation under pstack's poteto-mode, with a `code-review` after each ticket and `open-pr` at the end ([Build a spec](../../docs/agent-sessions.md#build-a-spec-end-to-end-autobuild)). `deslop` is a copy of the skill of the same name from Cursor's `cursor-team-kit` (MIT), and `wait-what` is a copy of the skill of the same name from `mattpocock/skills` (MIT). Each folder has its LICENSE. `open-pr` cleans up the branch with `deslop`, and `open-pr`, `update-pr` and `walk-dont-run` write with `wait-what`. Each uses the copy of the repository (`.claude/skills/`) first, then the copy of `~/.claude/skills/`, then the copy of this plugin. The setup script installs the pstack plugin, which `autobuild` needs and `open-pr` uses. `beta-pr-review-canvas` (beta) makes an HTML page that walks a reviewer through a Bitbucket or GitHub PR, built on the PR body that `open-pr` writes. It is a copy of `pr-review-canvas` from Cursor's `cursor-team-kit` (MIT). `walk-dont-run` goes through findings, questions or changes one item at a time, and gives each item as the re-pitch that `/wait-what` asks for. `tutorial` is a short tutorial: install pstack, plan a change, build it with `/solidtrace:autobuild` (or a local PR with `use local pr`), what it records in the Review record, when to skip the deep review, and how to ask `/pstack:poteto-help`.

The capture part is the hooks file. `Stop`, `SubagentStop` and `SessionEnd` upload the new bytes, `PostToolUse` uploads them after a tool call that succeeds, so also during a long turn (at most one time in 30 seconds for each Agent session), and `SessionStart` sweeps the Agent sessions that a crash or a closed terminal left. Each hook runs `solidtrace capture --detach`, which starts the upload in the background and returns at once, so a hook never makes Claude Code wait, also with no network. The hooks run the CLI through the plugin's `bin/solidtrace`, which runs `~/.local/bin/solidtrace`, also when that folder is not on `PATH`. Claude Code puts `bin` on the `PATH` of its Bash tool, so the skills find `solidtrace` by its name too. In a captured repository, `SessionStart` also gives the agent the home view of `solidtrace` as context, from the files that the CLI keeps on the machine, with no request ([The home view](../../docs/agent-sessions.md#the-home-view)). Where an Admin turned on the task list of the repository, the instruction to keep the Agent tasks comes before it ([Tell the agents to keep the list](../../docs/agent-sessions.md#tell-the-agents-to-keep-the-list)).

The plugin holds no instance URL and no secret. It needs:

1. The `solidtrace` CLI in `~/.local/bin` (or on `PATH`), from the same SolidTrace release (its `install.sh`) or later. Install or upgrade it before the plugin: an older CLI does not limit the `PostToolUse` hook, so it starts one capture for each tool call.
2. `solidtrace login`, once. Console's capture setup page gives the full command.

Console's capture setup page gives one command that installs the CLI and the plugin, and signs in. If the command fails, the page gives a prompt to paste into Claude Code. Claude Code then does the steps of [INSTALL.md](INSTALL.md), the install guide for agents.

To install the plugin yourself, add the marketplace at the repository root (`.claude-plugin/marketplace.json`) at your release's tag. Claude Code clones only the `.claude-plugin` and `cli/plugin` folders. Console's capture setup page gives the commands with your instance's release:

```bash
claude plugin marketplace add Shankar1598/solid_trace#<tag> --sparse .claude-plugin cli/plugin
claude plugin install solidtrace@solidtrace
claude plugin list
```

`claude plugin list` must show `solidtrace@solidtrace` as enabled.

`solidtrace capture status` tells you if capture works on this machine: it checks the sign-in, this plugin, the captured repositories list and the uploads, and counts the Agent sessions on this machine as uploaded, not captured, failed or not checked yet. `--all` lists each Agent session. A failure goes to `capture.log` in the solidtrace config directory.

`solidtrace auto-update on` keeps the CLI and this plugin at the release of your SolidTrace instance: after each upload, when the instance's release is newer, the background capture runs the setup script of that release (at most one time each hour). The new plugin loads in the next session, or after `/reload-plugins`. `solidtrace auto-update off` turns it off. See [Auto-update](../../docs/agent-sessions.md#auto-update).

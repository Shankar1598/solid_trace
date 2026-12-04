---
name: autobuild
description: Build a spec or a task end to end under poteto-mode in Autopilot-full, with a SolidTrace code-review after each ticket and open-pr at the end.
disable-model-invocation: true
---

# Autobuild

The person typed this command to start the build. Build what `$ARGUMENTS` names. When the arguments ask for a local PR, for example `use local pr`, the PR is local (step 4), and the rest of the arguments name the task. With no task in the arguments, build the spec or the task of this conversation: the newest one that the person wrote, approved, or asked you to write. With none of them, ask for the task and stop.

1. **Load poteto-mode.** Run `ls -d ~/.claude/plugins/cache/*/pstack/*/ | sort -V | tail -1`. Read `skills/poteto-mode/SKILL.md` in that folder in full, and run the build under it as if the person typed `/pstack:poteto-mode <the spec or the task> using autopilot full and verify your work`. Its `worker.md` and playbooks are in the same folder. With no pstack, tell the person that the setup command on Console's capture setup page (Settings → Agent sessions → Capture setup) installs it, and stop.
2. **Build locally.** Autopilot-full here builds locally: one feature branch from the current branch, tickets built in order, each in a worktree under `.claude/worktrees/` branched from the one before it, and the feature branch moved forward after each ticket. Nothing is pushed before step 4, and nothing merges into the trunk; the person merges.
3. **Review each ticket.** After a ticket is built and verified on the real surface, run `solidtrace:code-review` with the Skill tool once in this session on that ticket's commits. Then decide and fix its findings as it says, before the next ticket starts. A one-line task is one ticket.
4. **Open the PR.** When every ticket is on the feature branch and the whole change is verified, run `solidtrace:open-pr` with the Skill tool and the argument `unattended`, or `local unattended` when the person asked for a local PR. It asks nothing in that mode, so do not stop for a review or a record question. Stop to ask only when the build itself needs the person, for example when the spec does not say what to build. Done when the PR is open, or in local mode when it wrote `solidtrace-pr/<branch>.md` in the repository's Git folder (`git rev-parse --git-common-dir`). The final reply gives the PR's URL or that path, each ticket's code-review result, and what stays open.

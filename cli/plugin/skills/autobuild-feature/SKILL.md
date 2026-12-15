---
name: autobuild-feature
description: Build a feature end to end with no work by hand from the lead. Opus agents write the acceptance criteria, the design and a contract of failing tests for each ticket. Sonnet agents build, verify and clean up each ticket. A script checks that no contract test changed. A SolidTrace code-review runs after each ticket and open-pr at the end.
disable-model-invocation: true
---

# Autobuild feature

The person typed this command to start the build. Build what `$ARGUMENTS` names: a task, a design doc (a path), or tracker tickets (a Linear id or link). When the arguments ask for a local PR, for example `use local pr`, the PR is local (step 8), and the rest of the arguments name the task. With no task in the arguments, build the spec or the task of this conversation: the newest one that the person wrote, approved, or asked you to write. With none of them, ask for the task and stop.

You are the lead. You run the steps, decide, run short commands (`guard.sh`, the test commands, `git`, `solidtrace review`), and write the briefs, the PR body and the final reply. You write no code and no tests, and you change no file of the repository by hand. A subagent does each change. You write the files of `$run` (below) yourself.

## Load poteto-mode

Run `solidtrace-pstack`: it gives the pstack folder. Read `skills/poteto-mode/SKILL.md` in that folder in full, and follow its principles and triggers during the build. With no pstack, tell the person that the setup command on Console's capture setup page (Settings → Agent sessions → Capture setup) installs it, and stop.

These rules of this skill replace those of poteto-mode:

- **No playbook.** The steps of this skill are the playbook. Do not run another playbook or `figure-it-out`.
- **Models.** Use the models of the table below, also when `~/.claude/rules/pstack-models.md` gives another model for a role.
- **Clean-up.** `deslop` and `no-comments` run only in the clean-up steps (5.6 and 7), by the clean-up agent. Not before each commit or each review.
- **Agents.** Each role is `subagent_type: "pstack:poteto-agent"`. Pass `model` and `effort` on each spawn. The first line of each brief is `Read <pstack>/skills/poteto-mode/worker.md before anything else.`, with the full path.
- **Resume first.** When a contract writer, an implementer or the architect must do more work on its own task, resume the same agent with `SendMessage`. Spawn a fresh one only when the resume fails.
- **One question.** Ask the person only at step 2, to approve the acceptance criteria that an agent wrote. In `-p` mode, ask in plain text. After step 2, ask nothing. A product question that comes up later goes in the final reply as open.
- **No rebase after a contract.** Do not rebase or squash a commit after a contract commit, except the rebase of step 5.3. A rebase changes the contract SHAs, and the guard then fails.
- **No side PRs.** A fix that the goal needs is a ticket. Each other problem that you find goes in the final reply.
- **No heartbeat.** Do not start `/loop`. The end of each subagent wakes you.

## Roles

| Role | Model | Gets | Does |
|---|---|---|---|
| Product agent | `opus` `high` | the ask, the design doc, `docs/`, the product's screens and commands | writes the acceptance criteria |
| Architect | `opus` `high` | the criteria, the design doc, the code | writes the design note |
| Contract writer | `opus` `high` | the ticket, its criteria, the design note | writes and commits the failing tests of the ticket |
| Implementer | `sonnet` `high`, or `opus` `high` (step 5.5) | the brief | makes the contract tests pass |
| Verifier | `sonnet` `high` | the brief, the diff command, the live check | runs the live check and reads the diff |
| Clean-up agent | `sonnet` `high` | the diff command, the contract files | runs `deslop`, then `no-comments` |
| Review-test writer | `opus` `high` | the findings with decision `fix` | writes and commits a failing test for each bug finding |
| Fixer | `sonnet` `high`, or `opus` `high` after two fails | the findings with decision `fix`, the brief | fixes the findings |

The brief of each Sonnet role says, in so many words, that it overrides `worker.md` here: it starts no agent, runs no `architect` (the design note is the design), and runs no `deslop` or `no-comments`. The clean-up agent is the only exception: its `no-comments` starts `pstack:comment-sicko` with `model: "sonnet"` and `effort: "medium"`.

Keep the files of the build in `run=$(git rev-parse --git-common-dir)/solidtrace-autobuild/<branch>/`, with the full path, so that each agent in a worktree can read them and the PR does not include them.

## Steps

1. **Make the branch.** Make one feature branch from the current branch. Keep its start SHA. Build each ticket in a worktree under `.claude/worktrees/`, branched from the feature branch's tip. After each ticket, move the feature branch forward to the ticket's last commit (`git merge --ff-only`). Push nothing before step 8, and merge nothing into the trunk: the person merges. When the build changes several repositories, for example submodules, make the feature branch, with the same name, in each repository that a ticket changes. Run the guard in each repository, with that repository's contract commits, test commands and paths. `open-pr` then opens one PR in each repository.

2. **Get the acceptance criteria.**
   - When the task gives criteria (a tracker ticket, a design doc, or the person's text), use them as they are written. Read a tracker ticket with the tracker's MCP tools of this session. Number the criteria `AC1`, `AC2` and on, in their order. Do not change a criterion. When one is wrong or cannot be done, move it out with a decision block, or ask the person when it changes what the person sees.
   - When the task gives no criteria, spawn the product agent. It writes criteria that a person can see and check, from the ask, the design doc, `docs/`, and the product's screens and commands. Not from the low-level code. Show the criteria to the person, and ask the person to approve them. Wait.
   - The ticket of the build is the tracker ticket, the design doc (its path is its id), or `$run/acceptance.md` for criteria that the person or the product agent wrote. Write that file with the title on the first line and one criterion on each line.

3. **Design.** Spawn one architect for the whole build. With a design doc, it settles only what the doc leaves open, and it uses the doc's tickets in the doc's order. Skip it when the doc leaves nothing open. With no design doc, it settles the full design and splits the work into tickets. It writes `$run/design.md`: two shapes, the shape that it picks and why, the files, the data shape, and the tickets in order, each with its criteria. A one-line task is one ticket. The architect marks a ticket `implementer: opus`, with a reason, only when the ticket's main risk is one that its contract tests cannot check: a race, a migration of live data, a security boundary, or performance. Read the note in full, decide, and record a decision block for each choice. Give the note's path in each later brief. For a design question that the note does not answer during a ticket, decide, or resume the architect for a large one.

4. **Record the decisions.** Record a decision block with `solidtrace review block`, as `${CLAUDE_SKILL_DIR}/../code-review/findings.md` says in The decision block, each time you choose between options that a reviewer could choose differently, and each time the person decides something. Tell each subagent to do the same in its own transcript, and give it that file's full path.

5. **Build each ticket on a contract.** For each ticket, in order, keep the ticket's start SHA (the feature branch's tip) and one fail count that starts at 0.
   1. **Contract.** Spawn the contract writer in the ticket's worktree. It writes tests from the ticket's criteria that fail now and pass when the ticket is done, and commits them alone, with the trailer `Contract: <ticket>`. It replies with the commit's SHA and the commands that run the tests. Keep each contract SHA of the build.
   2. **Red check.** Run the test commands once. They must fail on an assertion, not on a build or load error. When they fail for another reason, resume the contract writer with the output.
   3. **Build.** Write the brief: the goal, the ticket's criteria, the design note's path, the paths that the ticket may change, the test commands, the live check (a named flow or command, and what it must show to pass), and what is out of scope. Spawn the implementer, with `opus` when the note marks the ticket so. Its rules: make the contract tests pass and commit; never change a contract test; when a test looks wrong, stop and say why. When it says that a test is wrong, decide. To change the test, resume the contract writer with your decision. It commits the fix on top of the contract commit, with the same trailer. Rebase the implementer's commits on it, and keep the fix's SHA as a contract SHA.
   4. **Guard.** In the worktree, run `${CLAUDE_SKILL_DIR}/guard.sh -b <ticket start> -c <contract SHA> -a <path prefix> -r <test command>`, with one `-c` for each contract SHA of the build, one `-a` for each path that the ticket may change, and one `-r` for each test command. It fails when the worktree has uncommitted changes, a contract commit is not on HEAD, the range has a merge commit, a commit that is not a contract commit has a `Contract:` trailer or changes, deletes or renames a contract file, a file outside the paths changed, an added line skips or focuses a test, or a test command fails. When it fails, add 1 to the fail count and resume the implementer with the output.
   5. **Verify.** When the guard passes, spawn a fresh verifier. Give it the brief, the command `git diff <ticket start> HEAD`, and the live check, but not the implementer's report. It runs the live check itself, reads the diff for code that only passes the tests (a test value in the code, a special case for the test's input, a path that never runs), and replies pass or fail with the output of each command. When it fails, add 1 to the fail count and resume the implementer with its reply. At 2 fails, spawn a fresh implementer with `opus` and `high`, the brief and the outputs, and record a decision block.
   6. **Clean up.** Spawn a fresh clean-up agent in the worktree. It runs `deslop`, then pstack's `no-comments`, on `git diff <ticket start> HEAD`, and commits. Its `deslop` is the first that exists of `"$(git rev-parse --show-toplevel)/.claude/skills/deslop/SKILL.md"`, `~/.claude/skills/deslop/SKILL.md` and `${CLAUDE_SKILL_DIR}/../deslop/SKILL.md`. It never changes a contract file, encodes no constraint (it is unattended), and reports open each fix that needs a new shape. Then run the guard again.
   7. **Review.** Run `solidtrace:code-review` with the Skill tool once in this session on the ticket's commits. Decide its findings as it says, and fix them with the fix round below, not by hand. A finding that breaks the design is a new ticket, with all of step 5.
   8. **Log.** Add one line to `$run/tickets.tsv`: the ticket, the implementer's model, the fail count, and the tokens of each subagent of the ticket, from the end notice of each. Then move the feature branch forward.

6. **The fix round.** Each fix that a review asks for runs so:
   1. For the findings of type bug with decision `fix`, spawn a fresh review-test writer. It writes a test from each finding's failure scenario and commits the tests alone, with the trailer `Contract: <ticket> review`. Run the red check. Keep the SHA as a contract SHA. A code-quality finding gets no test.
   2. Spawn one fresh fixer for all the findings with decision `fix`. Give it the brief, each finding, and the exact trailer: `Review-Findings: run <n>: F2, F5`. It never changes a contract test.
   3. Run the guard. Then run `solidtrace review fixed` yourself. When a fix changes what a live check covers, run the verifier again. Two fails of the guard or the verifier move the fixer to `opus` and `high`.

7. **Clean up the branch.** Keep the feature branch's tip SHA. Spawn a fresh clean-up agent on the feature branch, as in step 5.6, on `git diff <feature start> HEAD`. Then run the guard on the whole branch: `-b <feature start>`, each contract SHA of the build, no `-a`, and each test command of the build.

8. **Open the PR.** Run `solidtrace:open-pr` with the Skill tool and the arguments `unattended ticket <the ticket of step 2>`, or `local unattended ticket <...>` when the person asked for a local PR. In it:
   - Its clean-up steps run after step 7. When one would change the code, give the change to a fresh clean-up agent.
   - Fix each finding of the final reviews (deep review, HA, security) and each `not_proved` criterion with the fix round of step 6, not by hand. When a final fix changes what a live check covers, run the verifier again, and record your decision.
   - A `not_checked` criterion becomes `proved` only with a check that a fresh verifier ran. Record it yourself.

   Done when the PR is open, or in local mode when `open-pr` wrote `solidtrace-pr/<branch>.md` in the repository's Git folder. The final reply is the final reply of `open-pr` (its step 8), with the code reviews of the tickets in its **Proof** counts, and the path of `$run/tickets.tsv`. Do not write a second summary after it.

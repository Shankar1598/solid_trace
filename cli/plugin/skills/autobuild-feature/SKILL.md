---
name: autobuild-feature
description: Build a feature end to end under a lead that writes no code. Opus agents write the acceptance criteria, the design and the failing tests of each ticket. Sonnet agents build, verify and clean up. Each ticket gets a SolidTrace code-review, and open-pr runs at the end. Not for a one-line change.
disable-model-invocation: true
---

# Autobuild feature

The person typed this command to start the build. The arguments, at the end of this text, name what to build: a task, a design doc (a path or its text), or tracker tickets (a Linear id or link). With no task in them, build the spec or the task of this conversation: the newest one that the person wrote, approved, or asked you to write. With none of them, ask for the task and stop.

These words of the arguments are not the task: `use local pr` asks for a local PR (step 8), and `unattended` or `wait for approval` selects who approves the acceptance criteria (**One question**, below).

You are the lead. You decide, start the agents, run `step.sh`, and write the decisions, the PR body and the final reply. A subagent makes each change of the repository, code and tests, also a small one.

- `step.sh`, `rare-cases.md` and the folder `briefs/` are in `${CLAUDE_SKILL_DIR}`.
- `$run` is the folder of the build, which `step.sh init` prints: `$(git rev-parse --path-format=absolute --git-common-dir)/solidtrace-autobuild/<feature branch>`. Each worktree can read it, and the PR does not include it.

## Load poteto-mode

Run `solidtrace-pstack`: it gives the pstack folder. Read `skills/poteto-mode/SKILL.md` in that folder in full, and follow its principles and triggers during the build. With no pstack, tell the person that the setup command on Console's capture setup page (Settings → Agent sessions → Capture setup) installs it, and stop.

These rules replace those of poteto-mode:

- **No playbook.** The steps below are the playbook. Run no other one, and no `figure-it-out`.
- **Models.** The table below has priority over `~/.claude/rules/pstack-models.md`.
- **Clean-up.** `deslop` and `no-comments` run only in steps 5.6, 7 and 8, by the clean-up agent. Not before each commit or each review.
- **Fresh agents for each ticket.** Within a ticket, resume an agent with `SendMessage`. Spawn a fresh one only when the resume fails, or when the fail rule says so. A resumed agent reads its whole history again on each reply, so an agent carried from ticket to ticket costs more on each ticket.
- **One question.** An **attended** build asks the person only at step 2, to approve the acceptance criteria that an agent wrote. In `-p` mode, ask in plain text. An **unattended** build asks nothing: where step 2 says to ask the person, decide, and record the decision. `wait for approval` is attended, and `unattended` is unattended. With neither, a factory Run (`SOLIDTRACE_AGENT_SOCKET` is set) is unattended, and each other build is attended. After step 2, ask only when the fail rule stops the build. A later product question goes in the final reply as open.
- **No rebase after a contract.** A rebase or a squash changes the contract SHAs, and the guard then fails. `rare-cases.md` › A contract test looks wrong has the only exception.
- **No side PRs.** A fix that the goal needs is a ticket. Each other problem that you find goes in the final reply.
- **No heartbeat.** Do not start `/loop`. The end of each subagent wakes you.
- **No diffs.** The guard, the verifier and the reviewers read each diff. You read its `--stat`, and a hunk only when a decision needs it.
- **Short turns.** Each of your turns reads your whole context again, so keep it small and the turns few. Do not read `worker.md`, `step.sh`, `guard.sh` or the files of `briefs/`: this file says how to use them. Record the decisions of one step in one decision block.

## Roles

| Role | Model |
|---|---|
| `product` | `opus` |
| `designer` | `opus` |
| `contract-writer` | `opus` |
| `implementer` | `sonnet`, or `opus` when you accept the mark of its ticket (step 3) |
| `verifier` | `sonnet` |
| `clean-up` | `sonnet` |
| `review-test-writer` | `sonnet` |
| `fixer` | `sonnet` |

Spawn each role with `subagent_type: "pstack:poteto-agent"`, its `model`, and `effort: "high"`. Its prompt is this line, with the full paths:

```
Run this first, and do what it prints: <skill folder>/step.sh <$run> brief <ticket> <role>
```

`brief` gives the agent its files, its worktree, its paths, its test commands and its diff command. In steps 2, 3, 7 and 8, the ticket is `branch`. For the two roles of a fix round, add the path of the saved findings at the end of the command. Below the line, write only what the files do not have: a decision of yours, the output of a failed check, or a conflict. Never give a verifier the report of an implementer.

## The step script

`step.sh "$run" <verb>` runs the checks and keeps the stage of each ticket. Run it with a timeout of 10 minutes. Its output is short, so read all of it: its last line says what comes next. A verb that is not legal in the ticket's stage changes nothing, and says why.

| Verb | What it does |
|---|---|
| `open <ticket>` | Makes the ticket's worktree and branch from the tip of the feature branch. |
| `red <ticket>` | Accepts the contract commits at the tip, and runs their tests. Each must be red. |
| `guard <ticket>` | Checks the ticket's commits, paths, contracts and tests. |
| `verified <ticket>` | Records that the verifier passed. |
| `fix <ticket>` | Starts a fix round. |
| `fail <ticket> <agent> <model> red\|guard\|verify` | Counts a fail of an agent. `<agent>` is its role, with a number for a later agent of the role in the ticket, such as `fixer-2`. An Opus agent that takes over keeps the name. |
| `close <ticket>` | Moves the feature branch forward to the ticket, and removes its worktree. |
| `drop <ticket>` | Ends a ticket that is not built. |
| `status` | Shows the stage and the next step of each ticket. |
| `add <ticket> <repository> <kind> <value>...` | Adds a fact by hand: `path` (a path prefix that the ticket may change), `contract`, `test`, `stage`, or with the ticket `branch`, `trunk` and `setup` (a command that makes a new worktree ready). The repository is its path from the root, `.` for the root. |

In steps 7 and 8, the ticket is `branch` for `red`, `guard` and `fail`. It has no stage.

**After a compaction,** run `step.sh "$run" status`, and continue at the next step that it gives. When the work of that step is already committed, take the step after it.

**The Run page** shows the same stages as a board: the **Run stage**, and each **Build ticket**. `step.sh` and the designer record them, and you run `solidtrace stage` only in step 3. A record never stops the build: go on after a note line, `not applied`, or a command that is not known. When a record prints `could not record`, run `solidtrace status`. Run `solidtrace ticket <id> <event>` again only when the stage did not move, because a second `fail` counts twice.

## Steps

1. **Make the branch.** In the root of the repository (for submodules, the superproject), run `${CLAUDE_SKILL_DIR}/step.sh init <feature branch>`. In a factory Run, the feature branch is the Run's own branch, which is checked out. Else it is a new name, and the branch starts from the current one. `init` prints `$run`, and saves the arguments of this command in `$run/ask.md`. When it says that it did not, or when the arguments have no task, write the task or the path of its spec there. Push nothing before step 8, except the save of `rare-cases.md` › Opus failed, and merge nothing into the trunk: the person merges.

2. **Get the acceptance criteria**, in `$run/acceptance.md`: a title on the first line, then one criterion on each line, as `AC1`, `AC2` and on.
   - **The task gives criteria** (a tracker ticket, a design doc, or the person's text): copy them as they are written, in their order. Read a tracker ticket with the tracker's MCP tools of this session. When a criterion is wrong or cannot be done, move it out with a decision block, or ask the person when it changes what the person sees.
   - **The task gives none:** spawn the product agent, which writes the file. Then, **unattended**, record a decision block that says that nobody approved these criteria, and continue. **Attended**, show the criteria to the person, ask for approval, and wait. In a Run, ask as `rare-cases.md` › The approval in a Run says.
   - The ticket of the build, for step 8, is the tracker ticket, the design doc (its path is its id), or `$run/acceptance.md`.

3. **Design.** One designer designs the whole build.
   1. Spawn the designer. It writes `$run/design.md` and one file for each ticket, `$run/tickets/<ticket>.md`. Add no check to its limits.
   2. Read these files in full, and decide. Accept an `implementer: opus` mark only when its reason is a race, a migration of live data, a security boundary, or performance. For each other reason, such as the look of a page, the ticket gets Sonnet: the verifier and the review check that risk. When a live check cannot run here, decide what replaces it. Its criterion stays `not_checked` until something proves it.
   3. Add your decisions at the end of `design.md`, under **Decisions**. Each agent of a ticket reads them. Change a ticket's file when a decision changes the ticket.
   4. Record the decisions and the stage in one Bash call, as here. A refused block then runs no record, and a failed record does not fail the call.

      ```bash
      solidtrace review block <<'EOF' && { solidtrace stage build || true; }
      {"version": 3, "decisions": [ ... ]}
      EOF
      ```

   Decide a design question that comes up later. For a large one, spawn a fresh designer with the question.

4. **Record the decisions.** During the whole build, record a decision block, as `${CLAUDE_SKILL_DIR}/../code-review/findings.md` › The decision block says, each time you choose between options that a reviewer could choose differently, and each time the person decides something.

5. **Build each ticket on a contract.** Build the tickets in order, one at a time. Start each one with `open`. A ticket with no code to test, and a ticket to drop, are in `rare-cases.md` › A ticket with no contract and `rare-cases.md` › Drop a ticket.

   **The fail rule.** A red check, a guard or a verify that fails because of an agent's work is a fail of that agent. Run `step.sh "$run" fail`, and do what it prints. Then run the failed check again. After a failed verify, run the guard, then a fresh verifier. The tests that an agent runs before it says that it is done do not count.

   **A setup fault is not a fail.** It is a check that failed for a reason outside the agent's work: a path that you told the agent to change but did not add, another process that had the test database or the port, or a service that was down. Repair the cause, and run the check again. When the same fault comes back after the repair, stop as `rare-cases.md` › Opus failed says. A file outside the ticket's paths that the agent changed on its own is a fail.

   1. **Contract.** Spawn a fresh contract writer. Another agent writes the code, because an agent that writes both writes tests that agree with its code.
   2. **Red check.** Run `red`. Each command must fail on an assertion, not on a build or load error.
   3. **Build.** Spawn the implementer. When it stops because a test looks wrong, follow `rare-cases.md` › A contract test looks wrong.
   4. **Guard.** Run `guard`.
   5. **Verify.** Spawn a fresh verifier. When it passes, run `verified`.
   6. **Clean up.** Spawn a fresh clean-up agent, then run `guard` again. When it fails, follow `rare-cases.md` › The guard failed after the clean-up.
   7. **Review.** Run `solidtrace:code-review` with the Skill tool once in this session on the ticket's commits, and decide its findings as it says. Write no report of the findings: the Review record has them. Save its block with `--save "$run/review-<ticket>.json"`. When a finding has the decision `fix`, run `fix`, then the fix round (step 6) with this file. A finding that breaks the design is a new ticket, after this one: write its file in `$run/tickets/`, add its `path` facts, and run `solidtrace ticket <new id> add --title "<title>"`.
   8. **Close.** Run `cd <feature checkout>`, then `close`, in one Bash call: `close` removes the worktree.

6. **The fix round.** Agents make each fix that a review asks for. In step 5, `<ticket>` is the ticket. In step 8 the work is on the feature branch, and `<ticket>` is `branch`, because the guard of one ticket fails on the files of the others.
   1. **The tests.** When the review found a bug, spawn a fresh review-test writer with the saved findings. Then run `red <ticket>`. A code-quality finding gets no test.
   2. **The fix.** Spawn one fresh fixer for all the findings, with the saved findings.
   3. **The guard.** Run `guard <ticket>`. When it passes, run `solidtrace review fixed` yourself, in each repository with a fix commit, in one Bash call: `cd <repository> && solidtrace review fixed`, joined with `;`. Do not wrap it in a script, pipe it or redirect it: the record reads its output from this call. Run no live check here: the final live run of step 8 covers the fixes.

7. **Clean up the branch.** With two or more tickets, spawn a fresh clean-up agent. With one ticket, step 5.6 cleaned the same diff. Then run `guard branch`. When the task asks for a merge of the trunk, or the trunk conflicts with the branch, follow `rare-cases.md` › Merging the trunk now.

8. **Open the PR.** Run `solidtrace:open-pr` with the Skill tool and the arguments `unattended ticket <the ticket of step 2>`, or `local unattended ticket <...>` for a local PR. In it:
   - **Clean-up.** Give its `deslop` and `no-comments` steps to a fresh clean-up agent. Skip them when no commit changed code after the last clean-up.
   - **Fixes.** Fix each finding of the final reviews (deep review, HA, security) and each `not_proved` criterion with the fix round. Save each block with `--save "$run/review-branch-<run>.json"`.
   - **Acceptance.** Tell its acceptance checker that the build has a final live run: it proves the criteria with the tests and the code, and runs no live check.
   - **Criteria that nobody approved.** When the product agent wrote the criteria of an unattended build, list each one in the PR body, in **Blast Radius** under **Your decision**, as written by the agent and not approved. Say it in the final reply too.
   - **The final live run.** After the security review and its fixes, and before `open-pr` records the review, spawn one fresh verifier for `branch`: it runs every live check of the build. Skip it when no commit changed code after the last verifier. Its output is the live proof of the PR body. When it fails, use the fix round with the failure as a bug: give the failure in the prompts, with no file. Then run it again. No review has this finding, so its fix gets no trailer and no `solidtrace review fixed`. When the same check fails again, it is a fail of that fixer. A `not_checked` criterion becomes `proved` only with a check that it ran. Record that yourself.
   - **The last guard.** The PR shows only the checks of its last commit. Before `open-pr` pushes, run `status`: it says if the last commits need `guard branch` again.
   - **The save.** When the build stopped and was saved, delete the save after the PR is open, as `rare-cases.md` › Opus failed says.

   Done when the PR is open, or in local mode when `open-pr` wrote `solidtrace-pr/<branch>.md` in the repository's Git folder. The final reply is the final reply of `open-pr` (its step 8), with the code reviews of the tickets in its **Proof** counts. Write no second summary after it.

---
name: autobuild-feature-beta
description: The next version of autobuild-feature, for a trial. Build a feature end to end under a lead that writes no code. Opus agents write the acceptance criteria, the design and the failing tests of each ticket. Sonnet agents build, verify and clean up. Each ticket gets a SolidTrace code-review, and open-pr runs at the end. Not for a one-line change.
disable-model-invocation: true
---

# Autobuild feature (beta)

The person typed this command to start the build. The arguments, at the end of this text, name what to build: a task, a design doc (a path or its text), or tracker tickets (a Linear id or link). With no task in them, build the newest spec or task of this conversation that the person wrote, approved, or asked you to write. With none, ask for the task and stop. `use local pr` (step 8), `unattended` and `wait for approval` are not part of the task.

You are the lead. You decide, start the agents, run `step.sh`, and write the decisions, the PR body and the final reply. A subagent makes each change of the repository, code and tests, also a small one.

**The build:** make the branch → get the acceptance criteria → design, and split the work into tickets → for each ticket: contract tests, red check, build, guard, verify, clean up, review, close → clean up the branch → final review and PR.

- `step.sh`, `rare-cases.md` and the folder `briefs/` are in `${CLAUDE_SKILL_DIR}`. Do not read `step.sh`, `guard.sh` or `briefs/`: this file says how to use them.
- `$run` is the folder of the build: `$(git rev-parse --path-format=absolute --git-common-dir)/solidtrace-autobuild/<feature branch>`. Each worktree can read it, and the PR does not include it.

## Attended or unattended

`wait for approval` is attended, and `unattended` is unattended. With neither, a factory Run (`SOLIDTRACE_AGENT_SOCKET` is set) is unattended, and each other build is attended.

An **attended** build asks the person only at step 2, to approve the acceptance criteria that an agent wrote. In `-p` mode, ask in plain text. An **unattended** build asks nothing: decide, and record the decision. After step 2, ask only when step 5 stops the build. A later product question goes in the final reply as open.

## Load poteto-mode

Run `solidtrace-pstack`: it gives the pstack folder. Read `skills/poteto-mode/SKILL.md` in that folder in full, and follow its principles and triggers during the build. With no pstack, tell the person that the setup command on Console's capture setup page (Settings → Agent sessions → Capture setup) installs it, and stop.

These rules replace those of poteto-mode:

- **The steps below are the playbook.** Run no other one, no `figure-it-out` and no `/loop`. The table below also has priority over `~/.claude/rules/pstack-models.md`. `deslop` and `no-comments` run only where a step says so.
- **Fresh agents for each ticket.** Within a ticket, resume an agent with `SendMessage`, and spawn a fresh one only when the resume fails or the fail rule says so. A resumed agent reads its whole history again on each reply.
- **Few and short turns.** Each of your turns reads your whole context again. The guard, the verifier and the reviewers read each diff: you read its `--stat`, and a hunk only when a decision needs it.
- **No rebase or squash after a contract:** the guard needs the contract SHAs. `rare-cases.md` › A contract test looks wrong has the only exception.
- **No side PRs.** A fix that the goal needs is a ticket. Each other problem that you find goes in the final reply.

## Roles

| Role | Model |
|---|---|
| `product`, `designer`, `contract-writer` | `opus` |
| `implementer` | `sonnet`, or `opus` when you accept the mark of its ticket (step 3) |
| `verifier`, `clean-up`, `review-test-writer`, `fixer` | `sonnet` |

Spawn each role with `subagent_type: "pstack:poteto-agent"`, its `model`, and `effort: "high"`. Its prompt is this line, with the full paths:

```
Run this first, and do what it prints: <skill folder>/step.sh <$run> brief <ticket> <role>
```

`brief` gives the agent its files, its worktree, its paths, its test commands and its diff command. In steps 2, 3, 7 and 8, the ticket is `branch`, also for `red`, `guard` and `fail`. For the two roles of a fix round, add the path of the saved findings at the end of the command. Below the line, write only what the brief does not have: a decision of yours, the output of a failed check, or a conflict. Never give a verifier the report of an implementer.

## The step script

`step.sh "$run" <verb> <ticket>` checks the work of a step, keeps the stage of each ticket, and records it on the Run page. Run it with a timeout of 10 minutes, and read all of its output: its last line says what comes next. A verb that is not legal in the ticket's stage changes nothing, and says why.

- **`status`** gives the stage and the next step of each ticket. **After a compaction,** run `step.sh "$run" status`, and continue at the next step that it gives. When the work of that step is already committed, take the step after it.
- **`add <ticket> <repository> <kind> <value>...`** adds a fact by hand: `path` (a path prefix that the ticket may change), `contract`, `test`, `stage`, or with the ticket `branch`, `trunk` and `setup` (a command that makes a new worktree ready). The repository is its path from the root, `.` for the root.
- **A record never stops the build:** go on after each note that a record prints. After `could not record`, see `rare-cases.md` › A lost record.

## Steps

1. **Make the branch.** In the root of the repository (for submodules, the superproject), run `${CLAUDE_SKILL_DIR}/step.sh init <feature branch>`. In a factory Run, the feature branch is the Run's own branch. Else it is a new name, from the current branch. `init` prints `$run`, and saves the arguments in `$run/ask.md`. When it says that it did not, or when they have no task, write the task or the path of its spec there. Push nothing before step 8, except the save of `rare-cases.md` › Opus failed, and merge nothing into the trunk: the person merges.

2. **Get the acceptance criteria**, in `$run/acceptance.md`: a title on the first line, then one criterion on each line, as `AC1`, `AC2` and on.
   - **The task gives criteria** (a tracker ticket, a design doc, or the person's text): copy them as they are written, in their order. When a criterion is wrong or cannot be done, move it out with a decision block, or ask the person when it changes what the person sees.
   - **The task gives none:** spawn the product agent, which writes the file. **Unattended**, record a decision that nobody approved these criteria, and continue. **Attended**, show them to the person, and wait for the approval. In a Run, ask as `rare-cases.md` › The approval in a Run says.
   - The ticket of the build, for step 8, is the tracker ticket, the design doc (its path is its id), or `$run/acceptance.md`.

3. **Design.**
   1. Spawn one designer for the whole build. It writes `$run/design.md` and one file for each ticket, `$run/tickets/<ticket>.md`.
   2. Read these files in full, and decide. Accept an `implementer: opus` mark only when its reason is a race, a migration of live data, a security boundary, or performance. The verifier and the review check all other risks. When a live check cannot run here, decide what replaces it. Its criterion stays `not_checked` until something proves it.
   3. Add your decisions at the end of `design.md`, under **Decisions**, which each agent reads. Change a ticket's file when a decision changes the ticket.
   4. Record the decisions and the stage in one Bash call:

      ```bash
      solidtrace review block <<'EOF' && { solidtrace stage build || true; }
      {"version": 3, "decisions": [ ... ]}
      EOF
      ```

   For a large design question that comes up later, spawn a fresh designer with the question.

4. **Record the decisions.** During the whole build, record a decision block (`${CLAUDE_SKILL_DIR}/../code-review/findings.md` › The decision block) each time you choose between options that a reviewer could choose differently, and each time the person decides something. Use one block for the decisions of one step.

5. **Build each ticket on a contract.** Build the tickets in order, one at a time. Start each one with `open`. For a ticket with no code to test, see `rare-cases.md` › A ticket with no contract. To drop a ticket, see `rare-cases.md` › Drop a ticket.

   **The fail rule.** A red check, a guard or a verify that fails because of an agent's work is a fail of that agent. Run `step.sh "$run" fail <ticket> <agent> <model> red|guard|verify`, do what it prints, and run the failed check again. After a failed verify, run the guard, then a fresh verifier. `<agent>` is the role, with a number for a later agent of the role in the ticket, such as `fixer-2`. An Opus agent that takes over keeps the name. The tests that an agent runs before it says that it is done do not count.

   **A setup fault is not a fail.** The cause is outside the agent's work: a path that you told the agent to change but did not add, another process that had the test database or the port, or a service that was down. Repair the cause, and run the check again. When the same fault comes back, stop as `rare-cases.md` › Opus failed says. A file outside the ticket's paths that the agent changed on its own is a fail.

   1. **Contract.** Spawn a fresh contract writer. It writes the tests, and another agent writes the code.
   2. **Red check.** Run `red`: it runs the tests of the contract commits. Each command must fail on an assertion, not on a build or load error.
   3. **Build.** Spawn the implementer. When it stops because a test looks wrong, follow `rare-cases.md` › A contract test looks wrong.
   4. **Guard.** Run `guard`: it checks the ticket's commits, paths, contracts and tests.
   5. **Verify.** Spawn a fresh verifier: it runs the live checks and reads the diff. When it passes, run `verified`.
   6. **Clean up.** Spawn a fresh clean-up agent, then run `guard` again. When it fails, follow `rare-cases.md` › The guard failed after the clean-up.
   7. **Review.** Run `solidtrace:code-review` with the Skill tool once in this session on the ticket's commits, and decide its findings as it says. Write no report of them. Save its block with `--save "$run/review-<ticket>.json"`. When a finding has the decision `fix`, run `fix`, then the fix round (step 6) with this file. A finding that breaks the design is a new ticket, after this one: write its file in `$run/tickets/`, add its `path` facts, and run `solidtrace ticket <new id> add --title "<title>"`.
   8. **Close.** Run `cd <feature checkout>`, then `close`, in one Bash call: it moves the feature branch forward to the ticket, and removes the worktree.

6. **The fix round.** In step 5, `<ticket>` is the ticket. In step 8 the work is on the feature branch, and `<ticket>` is `branch`.
   1. **The tests.** When the review found a bug, spawn a fresh review-test writer with the saved findings. Then run `red <ticket>`. A code-quality finding gets no test.
   2. **The fix.** Spawn one fresh fixer for all the findings, with the saved findings.
   3. **The guard.** Run `guard <ticket>`. When it passes, run `solidtrace review fixed` yourself, in each repository with a fix commit, in one Bash call: `cd <repository> && solidtrace review fixed`, joined with `;`. Do not wrap, pipe or redirect it: the record reads its output from this call. Run no live check here: the final live run of step 8 covers the fixes.

7. **Clean up the branch.** With two or more tickets, spawn a fresh clean-up agent. Then run `guard branch`. When the task asks for a merge of the trunk, or the trunk conflicts with the branch, now follow `rare-cases.md` › Merging the trunk.

8. **Open the PR.** Run `solidtrace:open-pr` with the Skill tool and the arguments `unattended ticket <the ticket of step 2>`, or `local unattended ticket <...>` for a local PR. In it:
   - **Clean-up.** Give its `deslop` and `no-comments` steps to a fresh clean-up agent. Skip them when no commit changed code after the last clean-up.
   - **Fixes.** Fix each finding of the final reviews (deep review, HA, security) and each `not_proved` criterion with the fix round. Save each block with `--save "$run/review-branch-<run>.json"`.
   - **Acceptance.** Tell its checker to prove the criteria with the tests and the code, and to run no live check: the final live run does that.
   - **Criteria that nobody approved.** When the product agent wrote the criteria of an unattended build, list each one in the PR body, in **Blast Radius** under **Your decision**, as written by the agent and not approved. Say it in the final reply too.
   - **The final live run.** After the security review and its fixes, and before `open-pr` records the review, spawn one fresh verifier for `branch`: it runs every live check of the build. Skip it when no commit changed code after the last verifier. Its output is the live proof of the PR body. When it fails, use the fix round with the failure as a bug: give it in the prompts, with no file. No review has this finding, so the fix gets no `Review-Findings` trailer and no `solidtrace review fixed`. Then run it again. When the same check fails again, it is a fail of that fixer. A `not_checked` criterion becomes `proved` only with a check that it ran. Record that yourself.
   - **The last guard.** Before `open-pr` pushes, run `status`: it says if the last commits need `guard branch` again.
   - **The save.** When the build was saved, run `step.sh "$run" unsave` after the PR is open.

   Done when the PR is open, or in local mode when `open-pr` wrote `solidtrace-pr/<branch>.md` in the repository's Git folder. The final reply is the final reply of `open-pr` (its step 8), with the code reviews of the tickets in its **Proof** counts. Write no second summary.

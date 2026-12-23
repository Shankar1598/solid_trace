---
name: autobuild-feature
description: Build a feature end to end under a lead that writes no code. Opus agents write the acceptance criteria, the design and the failing tests of each ticket. Sonnet agents build, verify and clean up. Each ticket gets a SolidTrace code-review, and open-pr runs at the end. Not for a one-line change.
disable-model-invocation: true
---

# Autobuild feature

The person typed this command to start the build. The arguments, at the end of this text, name what to build: a task, a design doc (a path or its text), or tracker tickets (a Linear id or link). With no task in them, build the spec or the task of this conversation: the newest one that the person wrote, approved, or asked you to write. With none of them, ask for the task and stop.

These words of the arguments are not the task: `use local pr` asks for a local PR (step 8), and `unattended` or `wait for approval` selects who approves the acceptance criteria (**One question**, below).

You are the lead. You run the steps, decide, run short commands (`step.sh`, the test commands, `git`, `solidtrace review`), and write the agents' prompts, the files of `$run`, the PR body and the final reply. A subagent makes each change of the repository, code and tests, also a small one.

- `step.sh`, `rare-cases.md` and the folder `briefs/` are in `${CLAUDE_SKILL_DIR}`.
- `$run` is `$(git rev-parse --path-format=absolute --git-common-dir)/solidtrace-autobuild/<feature branch>`. It keeps the files of the build: each worktree can read them, and the PR does not include them.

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
- **Short turns.** Each of your turns reads your whole context again, so keep it small and the turns few. Do not read `worker.md`, `step.sh`, `guard.sh` or the files of `briefs/`: this file says how to use them. Run `step.sh` and the test commands in the foreground, with a timeout of 10 minutes. Record the decisions of one step in one decision block.

## Roles

| Role | Model | Give it |
|---|---|---|
| `product` | `opus` | the ask, the design doc |
| `designer` | `opus` | the criteria, the design doc, the path of `$run/design.md` |
| `contract-writer` | `opus` | the design note, the ticket's id |
| `implementer` | `sonnet`, or `opus` when you accept the note's mark (step 3) | the ticket's brief |
| `verifier` | `sonnet` | the brief, the diff command, the live checks. Not the implementer's report |
| `clean-up` | `sonnet` | the diff command, the contract files |
| `review-test-writer` | `sonnet` | the bug findings with decision `fix`, the ticket's id, test files and test commands |
| `fixer` | `sonnet` | the findings with decision `fix`, the brief, the trailer |

Spawn each role with `subagent_type: "pstack:poteto-agent"`, its `model`, and `effort: "high"`. Start its prompt with these lines, with full paths. Then give the facts of the table, and do not repeat what the files say.

```
Read <pstack>/skills/poteto-mode/worker.md before anything else.
Then read <skill folder>/briefs/common.md and <skill folder>/briefs/<role>.md. They override worker.md.
Work in <the ticket's worktree, or the feature branch's checkout>.
```

The diff command is `git diff <start> HEAD` in each repository. `<start>` is the ticket's start in step 5, and the feature start in steps 7 and 8.

## The step script

`step.sh "$run" <verb>` works from the facts in `$run/steps.tsv`. Run it in the checkout to test: the ticket's worktree in step 5, and the feature branch's checkout in steps 7 and 8. Run it from the folder that the repository paths start from: the superproject's root, or the repository, whose path is then `.`.

- `add <ticket> <repository> <kind> <value>` adds one fact. The kinds are:
  - `start`: the ticket's start SHA. With the ticket `branch`, the feature start.
  - `path`: a path prefix that the ticket may change.
  - `test`: a command that runs contract tests, relative to the repository's root, such as `go -C cli test ./review`.
  - `contract`: a contract SHA. It counts for each ticket.
  - `trunk`: see `rare-cases.md` › Merging the trunk.
- `red <ticket>` runs each test command, and prints `red` or `NOT RED` with the end of its output.
- `guard <ticket>` checks the ticket's commits, paths, contracts and tests in each repository with a `start` of the ticket. `guard branch` checks from the feature start, with each test of the build and no path limit. Each `FAIL` line has the commit and the file. A merge commit fails, except as `rare-cases.md` › Merging the trunk says.
- `fail <ticket> <agent> <model> red|guard|verify` counts a fail of an agent, and prints what comes next. `<agent>` is its role, with a number for a later agent of the role in the same ticket, such as `fixer-2`. An Opus agent that takes over keeps the name.

In steps 7 and 8, the ticket is `branch` for each verb.

## The stages

The Run page shows the build as a board: the **Run stage**, and the stage of each **Build ticket**, whose id is the ticket's id in the design note. `step.sh` records the facts that it knows. You and the subagents record the rest.

- **A record never stops the build.** Go on after a note line, `not applied`, or a command that is not found or unknown.
- **Do not retry a record at once:** a retried `fail` counts twice. When a record prints `could not record`, run `solidtrace status`. Run the record again only when the stage did not move.
- Run `solidtrace stage` only in step 3. The Dispatcher moves the Run to `final_review` and `pr` itself.

After a compaction, run `solidtrace status`, and continue each ticket from its stage. When the work of the first step is already committed, take the second step. With no stages printed, continue from `$run/tickets.tsv` and git.

| Stage | Continue at |
|---|---|
| `contract` | step 5.1 or 5.2 |
| `build` | step 5.3 or 5.4 |
| `verify` | step 5.5 |
| `clean_up` | step 5.6, its clean-up or its guard |
| `review` | step 5.7, or 5.8 when its findings are decided and fixed |
| `fixing` | step 6 |
| `done`, `dropped` | the next ticket |

## Steps

1. **Make the branch.** Make one feature branch from the current branch, with the same name in each repository that a ticket changes: `open-pr` opens one PR in each. Add each feature start: `step.sh "$run" add branch <repository> start <SHA>`. Build each ticket in a worktree under `.claude/worktrees/`, from the feature branch's tip. Push nothing before step 8, except the save of `rare-cases.md` › Opus failed, and merge nothing into the trunk: the person merges.

2. **Get the acceptance criteria.**
   - **The task gives criteria** (a tracker ticket, a design doc, or the person's text): use them as they are written, and number them `AC1`, `AC2` and on, in their order. Read a tracker ticket with the tracker's MCP tools of this session. When a criterion is wrong or cannot be done, move it out with a decision block, or ask the person when it changes what the person sees.
   - **The task gives none:** spawn the product agent, and write its criteria in `$run/acceptance.md`. Then, **unattended**, record a decision block that says that nobody approved these criteria, and continue. **Attended**, show the criteria to the person, ask for approval, and wait. In a Run, ask as `rare-cases.md` › The approval in a Run says.
   - The ticket of the build, for step 8, is the tracker ticket, the design doc (its path is its id), or `$run/acceptance.md`. Write that file also for criteria from the person's text: the title on the first line, then one criterion on each line.

3. **Design.** One designer designs the whole build.
   1. Spawn the designer. Add no check to its limits.
   2. Read the note in full, and decide. Accept an `implementer: opus` mark only when its reason is a race, a migration of live data, a security boundary, or performance. For each other reason, such as the look of a page, the ticket gets Sonnet: the verifier and the review check that risk. When a live check cannot run here, decide what replaces it. Its criterion stays `not_checked` until something proves it.
   3. Add your decisions at the end of `design.md`, under **Decisions**, for the contract writers.
   4. Record the decisions and the stage in one Bash call, as here. A refused block then runs no record, and a failed record does not fail the call.

      ```bash
      solidtrace review block <<'EOF' && { solidtrace stage build || true; }
      {"version": 3, "decisions": [ ... ]}
      EOF
      ```

   Decide a design question that comes up later. For a large one, spawn a fresh designer with the note and the question.

4. **Record the decisions.** During the whole build, record a decision block, as `${CLAUDE_SKILL_DIR}/../code-review/findings.md` › The decision block says, each time you choose between options that a reviewer could choose differently, and each time the person decides something.

5. **Build each ticket on a contract.** Build the tickets in order. For each one, add its `start` (the feature branch's tip) and its `path` facts in each repository that it changes. A ticket with no code to test, and a ticket to drop, are in `rare-cases.md` › A ticket with no contract and `rare-cases.md` › Drop a ticket.

   **The fail rule.** A red check, a guard or a verify that fails because of an agent's work is a fail of that agent. Run `step.sh "$run" fail`, and do what it prints. Then run the failed check again. After a failed verify, run the guard, then a fresh verifier. The tests that an agent runs before it says that it is done do not count.

   **A setup fault is not a fail.** It is a check that failed for a reason outside the agent's work: it ran in the wrong folder, a fact is missing or belongs to another ticket (such as a path that you told the agent to change but did not add), another process had the test database or the port, or a service was down. Repair the cause, and run the check again. When the same fault comes back after the repair, stop as `rare-cases.md` › Opus failed says. A file outside the ticket's paths that the agent changed on its own is a fail.

   1. **Contract.** Spawn a fresh contract writer. Another agent writes the code, because an agent that writes both writes tests that agree with its code. Add each SHA of its reply as a `contract` fact, and each command as a `test` fact.
   2. **Red check.** Run `step.sh "$run" red <ticket>`. Each command must be red, and fail on an assertion, not on a build or load error.
   3. **Build.** Write the brief in `$run/brief-<ticket>.md`: the goal, the criteria, the path of the design note, the paths that the ticket may change, the test commands, the live check, and what is out of scope. Give its path to each agent that gets the brief. Spawn the implementer. When it stops because a test looks wrong, follow `rare-cases.md` › A contract test looks wrong.
   4. **Guard.** Run `step.sh "$run" guard <ticket>`.
   5. **Verify.** Spawn a fresh verifier. When it passes, run `solidtrace ticket <id> verified`.
   6. **Clean up.** Spawn a fresh clean-up agent, then run the guard again. When it passes, run `solidtrace ticket <id> cleaned`. When it fails, follow `rare-cases.md` › The guard failed after the clean-up.
   7. **Review.** Run `solidtrace:code-review` with the Skill tool once in this session on the ticket's commits, and decide its findings as it says. For findings with decision `fix`, run `solidtrace ticket <id> fix`, then the fix round (step 6). A finding that breaks the design is a new ticket, with all of step 5: first run `solidtrace ticket <new id> add --title "<title>"`.
   8. **Log.** Add one line to `$run/tickets.tsv`: the ticket, the implementer's model, its count of lines in `$run/fails.tsv`, and the tokens of each of its subagents, from their end notices. Move the feature branch forward to the ticket's last commit (`git merge --ff-only`), and run `solidtrace ticket <id> done`.

6. **The fix round.** Agents make each fix that a review asks for. In step 5, the guard is `step.sh "$run" guard <ticket>`. In step 8 the work is on the feature branch, and the guard is `step.sh "$run" guard branch`, because the guard of one ticket fails on the files of the others. The tickets are then done: say so to the review-test writer, give it `branch` as the ticket, and record no `fixed`.
   1. **The tests.** For the findings of type bug, spawn a fresh review-test writer. A code-quality finding gets no test. Add the SHA as a `contract` fact, and each command that runs a new test as a `test` fact of the ticket. Then run `red`. Each new test must fail on an assertion. `NOT RED` for a command with no new test is expected.
   2. **The fix.** Spawn one fresh fixer for all the findings. Its trailer is exactly `Review-Findings: run <n>: F2, F5`.
   3. **The guard.** Run the guard. Then run `solidtrace review fixed` yourself, in each repository with a fix commit, in one Bash call: `cd <repository> && solidtrace review fixed`, joined with `;`. Do not wrap it in a script, pipe it or redirect it: the record reads its output from this call. Then, in a separate Bash call, run `solidtrace ticket <id> fixed`. Run no live check here: the final live run of step 8 covers the fixes.

7. **Clean up the branch.** With two or more tickets, spawn a fresh clean-up agent. With one ticket, step 5.6 cleaned the same diff. Then run `step.sh "$run" guard branch`. When the task asks for a merge of the trunk, or the trunk conflicts with the branch, follow `rare-cases.md` › Merging the trunk now.

8. **Open the PR.** Run `solidtrace:open-pr` with the Skill tool and the arguments `unattended ticket <the ticket of step 2>`, or `local unattended ticket <...>` for a local PR. In it:
   - **Clean-up.** Give its `deslop` and `no-comments` steps to a fresh clean-up agent. Skip them when no commit changed code after the last clean-up.
   - **Fixes.** Fix each finding of the final reviews (deep review, HA, security) and each `not_proved` criterion with the fix round.
   - **Acceptance.** Tell its acceptance checker that the build has a final live run: it proves the criteria with the tests and the code, and runs no live check.
   - **Criteria that nobody approved.** When the product agent wrote the criteria of an unattended build, list each one in the PR body, in **Blast Radius** under **Your decision**, as written by the agent and not approved. Say it in the final reply too.
   - **The final live run.** After the security review and its fixes, and before `open-pr` records the review, spawn one fresh verifier with every live check of the build. Skip it when no commit changed code after the last verifier. Its output is the live proof of the PR body. When it fails, use the fix round with the failure as a bug, and run it again. No review has this finding, so its fix gets no trailer and no `solidtrace review fixed`. When the same check fails again, it is a fail of that fixer. A `not_checked` criterion becomes `proved` only with a check that it ran. Record that yourself.
   - **The last guard.** The PR shows only the checks of its last commit. When a commit came after the last `guard branch`, run it again before `open-pr` pushes.
   - **The save.** When the build stopped and was saved, delete the save after the PR is open, as `rare-cases.md` › Opus failed says.

   Done when the PR is open, or in local mode when `open-pr` wrote `solidtrace-pr/<branch>.md` in the repository's Git folder. The final reply is the final reply of `open-pr` (its step 8), with the code reviews of the tickets in its **Proof** counts, and the path of `$run/tickets.tsv`. Write no second summary after it.

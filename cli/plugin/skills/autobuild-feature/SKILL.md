---
name: autobuild-feature
description: Build a feature end to end with no work by hand from the lead. Not for a one-line change. Opus agents write the acceptance criteria, the design and a contract of failing tests for each ticket. Sonnet agents build, verify and clean up each ticket. A script checks that no contract test changed. A SolidTrace code-review runs after each ticket and open-pr at the end.
disable-model-invocation: true
---

# Autobuild feature

The person typed this command to start the build. Build what `$ARGUMENTS` names: a task, a design doc (a path), or tracker tickets (a Linear id or link). When the arguments ask for a local PR, for example `use local pr`, the PR is local (step 8). The words `unattended` and `wait for approval` select who approves the acceptance criteria (**One question**, below). The rest of the arguments name the task. With no task in the arguments, build the spec or the task of this conversation: the newest one that the person wrote, approved, or asked you to write. With none of them, ask for the task and stop.

You are the lead. You run the steps, decide, run short commands (`step.sh`, the test commands, `git`, `solidtrace review`), and write the briefs, the PR body and the final reply. You write no code and no tests, and you change no file of the repository by hand. A subagent does each change. You write the files of `$run` (below) yourself.

## Load poteto-mode

Run `solidtrace-pstack`: it gives the pstack folder. Read `skills/poteto-mode/SKILL.md` in that folder in full, and follow its principles and triggers during the build. With no pstack, tell the person that the setup command on Console's capture setup page (Settings → Agent sessions → Capture setup) installs it, and stop.

These rules of this skill replace those of poteto-mode:

- **No playbook.** The steps of this skill are the playbook. Do not run another playbook or `figure-it-out`.
- **Models.** Use the models of the table below, also when `~/.claude/rules/pstack-models.md` gives another model for a role.
- **Clean-up.** `deslop` and `no-comments` run only in the clean-up steps (5.6, 7 and 8), by the clean-up agent. Not before each commit or each review.
- **Agents.** Each role is `subagent_type: "pstack:poteto-agent"`. Pass `model` and `effort` on each spawn. The first line of each brief is `Read <pstack>/skills/poteto-mode/worker.md before anything else.`, with the full path.
- **Resume within a ticket.** When an agent must do more work on its own ticket, resume it with `SendMessage`. Spawn a fresh one only when the resume fails, or when the fail rule of step 5 says so. Each ticket starts with fresh agents: a resumed agent reads its whole history again on each reply, so an agent carried from ticket to ticket costs more on each ticket.
- **One question.** An **attended** build asks the person only at step 2, to approve the acceptance criteria that an agent wrote. In `-p` mode, ask in plain text. An **unattended** build asks nothing: where step 2 says to ask the person, decide, and record the decision. The arguments select it: `wait for approval` is attended, and `unattended` is unattended. With neither, a factory Run (`SOLIDTRACE_AGENT_SOCKET` is set) is unattended, and each other build is attended. After step 2, ask only when the fail rule of step 5 stops the build. A product question that comes up later goes in the final reply as open.
- **No rebase after a contract.** Do not rebase or squash a commit after a contract commit, except the rebase of step 5.3. A rebase changes the contract SHAs, and the guard then fails.
- **No side PRs.** A fix that the goal needs is a ticket. Each other problem that you find goes in the final reply.
- **No heartbeat.** Do not start `/loop`. The end of each subagent wakes you.
- **Short turns.** Each of your turns reads your whole context again, so keep it small and keep the turns few. Do not read `worker.md`, `guard.sh` or `step.sh`: this file says how to use them. Run `step.sh` and the test commands in the foreground, with a timeout of 10 minutes, not in the background. Record the decisions of one step in one decision block, not one block for each decision.

## Roles

| Role | Model | Gets | Does |
|---|---|---|---|
| Product agent | `opus` `high` | the ask, the design doc, `docs/`, the product's screens and commands | writes the acceptance criteria |
| Designer | `opus` `high` | the criteria, the design doc, the code | writes the design note |
| Contract writer | `opus` `high` | the design note, the ticket's id, the ticket's worktree | writes the failing tests of one ticket |
| Implementer | `sonnet` `high`, or `opus` `high` (step 3, or after two fails) | the brief | makes the contract tests pass |
| Verifier | `sonnet` `high` | the brief, the diff command, the live checks | runs the live checks and reads the diff |
| Clean-up agent | `sonnet` `high`, or `opus` `high` after two fails | the diff command, the contract files | runs `deslop`, then `no-comments` |
| Review-test writer | `sonnet` `high`, or `opus` `high` after two fails | the findings with decision `fix`, the test files and test commands | writes and commits a failing test for each bug finding |
| Fixer | `sonnet` `high`, or `opus` `high` after two fails | the findings with decision `fix`, the brief | fixes the findings |

The design note keeps what the designer learned of the code, so each contract writer reads the note and the files of its ticket. Another agent writes the code: an agent that writes the tests and the code writes tests that agree with its code.

The brief of each Sonnet role says, in so many words, that it overrides `worker.md` here: it starts no agent, runs no `architect` (the design note is the design), and runs no `deslop` or `no-comments`. The clean-up agent is the only exception: its `no-comments` starts `pstack:comment-sicko` with `model: "sonnet"` and `effort: "medium"`.

Keep the files of the build in `run=$(git rev-parse --git-common-dir)/solidtrace-autobuild/<branch>/`, with the full path, so that each agent in a worktree can read them and the PR does not include them.

## The step script

`${CLAUDE_SKILL_DIR}/step.sh` runs the guard and the red check in each repository of the build, from the facts in `$run/steps.tsv`. Run it in the checkout to test: the ticket's worktree in step 5, and the feature branch's checkout in steps 7 and 8. Run it there from the folder that the repository paths start from: the superproject's root, or the repository. A repository path is `.` for a build in one repository.

- `step.sh "$run" add <ticket> <repository> <kind> <value>` adds one fact. The kinds are `start` (the ticket's start SHA; with the ticket `branch`, the feature start), `path` (a path prefix that the ticket may change), `test` (a command that runs contract tests, relative to the repository's root, such as `go -C cli test ./review`; it names no worktree) `contract` (a contract SHA; it counts for each ticket) and `trunk` (`rare-cases.md` › Merging the trunk).
- `step.sh "$run" red <ticket>` runs each test command of the ticket, and prints `red` or `NOT RED` and the end of the output of each.
- `step.sh "$run" guard <ticket>` runs the guard in each repository with a `start` of the ticket. `step.sh "$run" guard branch` runs it from the feature start, with each test of the build and no path limit. In a factory Run, `guard branch` runs the tests through `solidtrace check`, so the PR shows their results. It prints one line for each check, with the commit and the file of each `FAIL`. Make no merge commit, except as `rare-cases.md` › Merging the trunk says. A repository with no contract, such as one that only gets a schema dump, gets the checks of its commits and its tree only.

## The stages

The Dispatcher keeps the **Run stage** of the Run (`criteria`, `design`, `build`, `final_review`, `pr`) and the stage of each **Build ticket** (`contract`, `build`, `verify`, `clean_up`, `review`, `fixing`, `done`, `dropped`). The Run page shows them as a board. A ticket id is the id of the design note's ticket. `step.sh` records the facts that it knows. You and the subagents record the rest, with the commands of the steps below.

- **A record never stops the build.** Go on after a note line, `not applied`, or a command that is not found or unknown.
- **After a decision block**, join the record as the code blocks of steps 3 and 5 show. A refused block then runs no record, and a failed record does not fail the call.
- **Do not retry a record at once:** a retried `fail` counts twice. When a record prints `could not record`, run `solidtrace status`. Run the record again only when the stage did not move.
- You run `solidtrace stage` only at "design approved" (step 3). The Dispatcher moves the Run to `final_review` and `pr` itself.
- The contract writer records its commits with `solidtrace ticket <id> contract --contract <SHA> --test '<command>'`: one `--contract` for each commit and one `--test` for each command. Steps 5.1 and 6.1 and `rare-cases.md` point here.

After a compaction, run `solidtrace status`. It prints the Run stage and the stage of each ticket. Continue each ticket from its stage. When the work of the first step is already committed, take the second step.

| Stage | Continue at |
|---|---|
| `contract` | step 5.1 or 5.2 |
| `build` | step 5.3 or 5.4 |
| `verify` | step 5.5 |
| `clean_up` | step 5.6, its clean-up or its guard |
| `review` | step 5.7, or 5.8 when its findings are decided and fixed |
| `fixing` | step 6 |
| `done`, `dropped` | the next ticket |

With no stages printed, continue from `$run/tickets.tsv` and git.

## Steps

1. **Make the branch.** Make one feature branch from the current branch. Build each ticket in a worktree under `.claude/worktrees/`, branched from the feature branch's tip. After each ticket, move the feature branch forward to the ticket's last commit (`git merge --ff-only`). Push nothing before step 8, except the save of `${CLAUDE_SKILL_DIR}/rare-cases.md` › Opus failed, and merge nothing into the trunk: the person merges. When the build changes several repositories, for example submodules, make the feature branch, with the same name, in each repository that a ticket changes. `open-pr` then opens one PR in each repository. Add the feature start of each repository: `step.sh "$run" add branch <repository> start <SHA>`. It also records the Run stage `criteria`.

2. **Get the acceptance criteria.**
   - When the task gives criteria (a tracker ticket, a design doc, or the person's text), use them as they are written. Read a tracker ticket with the tracker's MCP tools of this session. Number the criteria `AC1`, `AC2` and on, in their order. Do not change a criterion. When one is wrong or cannot be done, move it out with a decision block, or ask the person when it changes what the person sees.
   - When the task gives no criteria, spawn the product agent. It writes criteria that a person can see and check, from the ask, the design doc, `docs/`, and the product's screens and commands. Not from the low-level code. You write them in `$run/acceptance.md`. Then:
     - **Unattended:** record a decision block that says that nobody approved these criteria, and continue.
     - **Attended:** show the criteria to the person, ask the person to approve them, and wait. In a Run, do this as `${CLAUDE_SKILL_DIR}/rare-cases.md` › The approval in a Run says.
   - The ticket of the build is the tracker ticket, the design doc (its path is its id), or `$run/acceptance.md` for criteria that the person or the product agent wrote. Write that file with the title on the first line and one criterion on each line.

3. **Design.** One designer for the whole build writes the design. With a design doc, it settles only what the doc leaves open, and it uses the doc's tickets in the doc's order. With no design doc, it settles the full design and splits the work into tickets. It writes `$run/design.md`: two shapes, the shape that it picks and why, the files, the data shape, and the tickets in order, each with its criteria, the paths that it may change in each repository, and its live check (a named flow or command, and what it must show to pass). The designer marks a ticket `implementer: opus`, with a reason, only when the ticket's main risk is one that its contract tests cannot check: a race, a migration of live data, a security boundary, or performance.

   **Limits of the design.** The designer reads code and decides. Its brief asks for no more checks than these:
   - **No test runs.** The note names the test commands of each ticket, from the repository's docs, scripts or CI files. The designer does not run or time them: the red check (step 5.2) runs the contract's commands before another agent writes the code.
   - **One try of the live checks' environment.** The designer starts what the live checks need once, with a timeout of 5 minutes, and stops it. When it does not start, the note gives the error, and names what can prove the criterion instead: another check here, the CI, or the person. The designer builds no workaround, and changes no security setting.
   - **A prototype only for a choice.** The designer writes one only when its result decides between two shapes, or shows that the picked shape works. It stays outside the repository.
   - **A design doc with tickets is most of the design.** The designer then writes two shapes only for a choice that the doc leaves open.

   Then, in this order:
   1. Spawn the designer. Its brief gives the limits above and adds no other check. It says: first run `solidtrace stage design`; stop after the note; and at the end run `solidtrace ticket <id> add --title "<title>"` for each ticket of the note, in order.
   2. Read the note in full, and decide. Accept an `implementer: opus` mark only when its reason is one of those four risks. For each other reason, such as the look or the copy of a page, the ticket gets Sonnet: the verifier and the review check that risk. When the note says that a live check cannot run here, decide what replaces it, and record that decision in 3.4. Its criterion stays `not_checked` until something proves it.
   3. Add your decisions at the end of `design.md`, under **Decisions**, so that each contract writer reads them.
   4. In one Bash call, run the decision block (`solidtrace review block`, with a decision for each choice) and then the record, as this code block does. The design is approved.

      ```bash
      solidtrace review block <<'EOF' && { solidtrace stage build || true; }
      {"version": 3, "decisions": [ ... ]}
      EOF
      ```

   The designer is then done. For a design question that the note does not answer during a ticket, decide. For a large one, spawn a fresh designer with the note and the question: it changes the note.

4. **Record the decisions.** Record a decision block with `solidtrace review block`, as `${CLAUDE_SKILL_DIR}/../code-review/findings.md` says in The decision block, each time you choose between options that a reviewer could choose differently, and each time the person decides something. Tell each subagent to do the same in its own transcript, and give it that file's full path.

5. **Build each ticket on a contract.** Build the tickets in order.

   **The fail rule.** A red check, a guard or a verify that fails because of an agent's work is one fail of that agent. Each agent has its own count. The tests that an agent runs before it says that it is done do not count.
   - **First fail of an agent:** resume it with the output of the check.
   - **Second fail of a Sonnet agent:** spawn a fresh agent for the same role with `opus` and `high`, the brief and the outputs, and record a decision block.
   - **Second fail of an Opus agent:** stop the build and ask for a person, as `${CLAUDE_SKILL_DIR}/rare-cases.md` › Opus failed says. Read it before you do anything else.
   - **After each retry**, run the failed check again. After a failed verify, run the guard, then spawn a fresh verifier.
   - **Record each fail.** Add a line to `$run/fails.tsv`: the ticket (`branch` in steps 7 and 8), the agent's role and model, and the check that failed. Take each count from this file, also after a compaction. Then run `solidtrace ticket <id> fail`, but not in steps 5.2, 7 and 8: the Dispatcher does not apply it there.

   **A setup fault is not a fail.** It is a check that failed for a reason outside the agent's work: it ran in the wrong folder, a fact is missing or belongs to another ticket (such as a path that you told the agent to change but did not add), another process had the test database or the port, or a service was down. Repair the cause, and run the check again. When the same setup fault comes back after the repair, stop as Opus failed says. A file outside the ticket's paths that the agent changed on its own is a fail.

   **A ticket with no code to test**, such as docs or a schema dump, gets no contract: skip 5.1 and 5.2, add no `test` fact, and run `solidtrace ticket <id> red` to move it to `build`. The guard then checks its commits and its paths only. The rest of step 5 stays the same.

   To drop a ticket, record a decision block for it, and run `solidtrace ticket <id> drop` in the same Bash call, after the block, as this code block does. Add the ticket's facts: its start (the feature branch's tip) and its paths in each repository that it changes.

   ```bash
   solidtrace review block <<'EOF' && { solidtrace ticket <id> drop || true; }
   {"version": 3, "decisions": [ ... ]}
   EOF
   ```

   1. **Contract.** Spawn a fresh contract writer in the ticket's worktree, with the path of `design.md` and the ticket's id. It writes tests from the ticket's criteria that fail now and pass when the ticket is done, and commits them alone, with the trailer `Contract: <ticket>`. After the commit, it runs `ticket <id> contract` (see "The stages"). It replies with the commit's SHA in each repository and the commands that run the tests, relative to the repository's root. Its brief says that they name no worktree: step 7 runs the same commands on the feature branch. Add each SHA as a `contract` fact and each command as a `test` fact.
   2. **Red check.** Run `step.sh "$run" red <ticket>`. Each command must be red, and fail on an assertion, not on a build or load error. When one is not, follow the fail rule.
   3. **Build.** Write the brief: the goal, the ticket's criteria, the design note's path, the paths that the ticket may change, the test commands, the live check, and what is out of scope. Spawn the implementer, with `opus` when you accepted the note's mark in step 3. Its rules: make the contract tests pass and commit; never change a contract test; when a test looks wrong, stop and say why. When it stops so, follow `${CLAUDE_SKILL_DIR}/rare-cases.md` › A contract test looks wrong.
   4. **Guard.** Run `step.sh "$run" guard <ticket>`. It records `guard` when it passes. When it fails, follow the fail rule.
   5. **Verify.** Spawn a fresh verifier. Give it the brief, the command `git diff <ticket start> HEAD` in each repository, and the live check, but not the implementer's report. It does two things, and replies pass or fail with the output of each command:
      - It runs the live check itself.
      - It reads the diff for code that only passes the tests: a test value in the code, a special case for the test's input, a path that never runs.

      When it passes, run `solidtrace ticket <id> verified`. When it fails, follow the fail rule with its reply as the output.
   6. **Clean up.** Spawn a fresh clean-up agent in the worktree. Its brief:
      - Run `deslop`, then pstack's `no-comments`, on `git diff <ticket start> HEAD`, and commit.
      - `deslop` is the first that exists of `"$(git rev-parse --show-toplevel)/.claude/skills/deslop/SKILL.md"`, `~/.claude/skills/deslop/SKILL.md` and `${CLAUDE_SKILL_DIR}/../deslop/SKILL.md`.
      - Never change a contract file. Encode no constraint (nobody answers a question here). Report open each fix that needs a new shape.

      Then run the guard again. When it passes, run `solidtrace ticket <id> cleaned`. When it fails, follow `${CLAUDE_SKILL_DIR}/rare-cases.md` › The guard failed after the clean-up.
   7. **Review.** Run `solidtrace:code-review` with the Skill tool once in this session on the ticket's commits. Decide its findings as it says. When a finding has the decision `fix`, run `solidtrace ticket <id> fix`, then fix the findings with the fix round below, not by hand. A finding that breaks the design is a new ticket, with all of step 5: first run `solidtrace ticket <new id> add --title "<title>"`.
   8. **Log.** Add one line to `$run/tickets.tsv`: the ticket, the implementer's model, the total fail count of its agents, and the tokens of each subagent of the ticket, from the end notice of each. Then move the feature branch forward, and run `solidtrace ticket <id> done`.

6. **The fix round.** Each fix that a review asks for runs so. The guard of a fix round in step 5 is `step.sh "$run" guard <ticket>`. In step 8 the work is on the feature branch, and the guard is `step.sh "$run" guard branch`: the guard of one ticket fails there on the files of the other tickets. Each ticket is done in step 8, so the brief of 6.1 has no `ticket <id> contract` record, and you run no `ticket <id> fixed`. A `red` record there is not applied. This is expected.
   1. **The tests.** For the findings of type bug with decision `fix`, spawn a fresh review-test writer. A code-quality finding gets no test. Give it each finding, the ticket's test files and its `test` commands. Its brief:
      - Write a test from each finding's failure scenario.
      - Commit the tests alone, with the trailer `Contract: <ticket> review`.
      - After the commit, run `ticket <id> contract` (see "The stages"). Leave this out in step 8.

      Add the SHA as a `contract` fact, and each new command as a `test` fact. Run the red check: each new test must fail on an assertion, not on a build or load error. When one does not, follow the fail rule.
   2. Spawn one fresh fixer for all the findings with decision `fix`. Give it the brief, each finding, and the exact trailer: `Review-Findings: run <n>: F2, F5`. It never changes a contract test.
   3. Run the guard (above). Then run `solidtrace review fixed` yourself, in each repository with a fix commit, in one Bash call: `cd <repository> && solidtrace review fixed`, joined with `;`. Do not wrap it in a script, pipe it or redirect it: the record reads its output from this call. Then, in a separate Bash call, run `solidtrace ticket <id> fixed`. When the guard fails, follow the fail rule. Run no live check here: the final live run of step 8 covers the fixes.

7. **Clean up the branch.** When the build has two or more tickets, spawn a fresh clean-up agent on the feature branch, as in step 5.6, on `git diff <feature start> HEAD`. With one ticket, skip it: step 5.6 cleaned the same diff. Then run `step.sh "$run" guard branch`. When the task asks for a merge of the trunk, or the trunk conflicts with the branch, follow `${CLAUDE_SKILL_DIR}/rare-cases.md` › Merging the trunk now.

8. **Open the PR.** Run `solidtrace:open-pr` with the Skill tool and the arguments `unattended ticket <the ticket of step 2>`, or `local unattended ticket <...>` when the person asked for a local PR. In it:
   - Skip its `deslop` and `no-comments` steps when no commit changed code after the last clean-up (step 5.6 or 7). Else give them to a fresh clean-up agent.
   - Fix each finding of the final reviews (deep review, HA, security) and each `not_proved` criterion with the fix round of step 6, not by hand.
   - Tell its acceptance checker that the build has a final live run: it proves the criteria with the tests and the code, and runs no live check.
   - **Criteria that nobody approved.** When the product agent wrote the criteria of an unattended build, list each one in the PR body, in **Blast Radius** under **Your decision**, as written by the agent and not approved. Say it in the final reply too.
   - **The final live run.** After the security review and its fixes, and before `open-pr` records the review, spawn one fresh verifier with every live check of the build and `git diff <feature start> HEAD` of each repository. Skip it when no commit changed code after the last verifier. Its output is the live proof of the PR body. When it fails, fix it with the fix round of step 6, and run it again. When the same check fails again, it is a fail of that fixer: follow the fail rule. A `not_checked` criterion becomes `proved` only with a check that it ran. Record that yourself.

   - **The last guard.** The PR shows only the checks of its last commit. When a commit came after the last `guard branch`, run it again before `open-pr` pushes. When it fails, follow the fail rule.
   - **The save.** When the build stopped and was saved, delete the save after the PR is open, as `${CLAUDE_SKILL_DIR}/rare-cases.md` › Opus failed says.

   Done when the PR is open, or in local mode when `open-pr` wrote `solidtrace-pr/<branch>.md` in the repository's Git folder. The final reply is the final reply of `open-pr` (its step 8), with the code reviews of the tickets in its **Proof** counts, and the path of `$run/tickets.tsv`. Do not write a second summary after it.

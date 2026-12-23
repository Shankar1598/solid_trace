---
name: autobuild-feature
description: Build a feature end to end with no work by hand from the lead. Opus agents write the acceptance criteria, the design and a contract of failing tests for each ticket. Sonnet agents build, verify and clean up each ticket. A script checks that no contract test changed. A SolidTrace code-review runs after each ticket and open-pr at the end.
disable-model-invocation: true
---

# Autobuild feature

The person typed this command to start the build. Build what `$ARGUMENTS` names: a task, a design doc (a path), or tracker tickets (a Linear id or link). When the arguments ask for a local PR, for example `use local pr`, the PR is local (step 8), and the rest of the arguments name the task. With no task in the arguments, build the spec or the task of this conversation: the newest one that the person wrote, approved, or asked you to write. With none of them, ask for the task and stop.

You are the lead. You run the steps, decide, run short commands (`step.sh`, the test commands, `git`, `solidtrace review`), and write the briefs, the PR body and the final reply. You write no code and no tests, and you change no file of the repository by hand. A subagent does each change. You write the files of `$run` (below) yourself.

## Load poteto-mode

Run `solidtrace-pstack`: it gives the pstack folder. Read `skills/poteto-mode/SKILL.md` in that folder in full, and follow its principles and triggers during the build. With no pstack, tell the person that the setup command on Console's capture setup page (Settings → Agent sessions → Capture setup) installs it, and stop.

These rules of this skill replace those of poteto-mode:

- **No playbook.** The steps of this skill are the playbook. Do not run another playbook or `figure-it-out`.
- **Models.** Use the models of the table below, also when `~/.claude/rules/pstack-models.md` gives another model for a role.
- **Clean-up.** `deslop` and `no-comments` run only in the clean-up steps (5.6 and 7), by the clean-up agent. Not before each commit or each review.
- **Agents.** Each role is `subagent_type: "pstack:poteto-agent"`. Pass `model` and `effort` on each spawn. The first line of each brief is `Read <pstack>/skills/poteto-mode/worker.md before anything else.`, with the full path.
- **Resume within a ticket.** When an agent must do more work on its own ticket, resume it with `SendMessage`. Spawn a fresh one only when the resume fails, or when the fail rule of step 5 says so. Each ticket starts with fresh agents: a resumed agent reads its whole history again on each reply, so an agent carried from ticket to ticket costs more on each ticket.
- **One question.** Ask the person only at step 2, to approve the acceptance criteria that an agent wrote. In `-p` mode, ask in plain text. After step 2, ask nothing, except when the fail rule of step 5 stops the build. A product question that comes up later goes in the final reply as open.
- **No rebase after a contract.** Do not rebase or squash a commit after a contract commit, except the rebase of step 5.3. A rebase changes the contract SHAs, and the guard then fails.
- **No side PRs.** A fix that the goal needs is a ticket. Each other problem that you find goes in the final reply.
- **No heartbeat.** Do not start `/loop`. The end of each subagent wakes you.
- **Record the stages.** The Run page shows the build as a board. You, `step.sh` and some subagents record each stage with `solidtrace stage` and `solidtrace ticket` (see "The stages"). A record never stops the build: when it prints a note line, or `not applied`, go on.
- **Short turns.** Each of your turns reads your whole context again, so keep it small and keep the turns few. Do not read `worker.md`, `guard.sh` or `step.sh`: this file says how to use them. Run `step.sh` and the test commands in the foreground, with a timeout of 10 minutes, not in the background. Record the decisions of one step in one decision block, not one block for each decision.

## Roles

| Role | Model | Gets | Does |
|---|---|---|---|
| Product agent | `opus` `high` | the ask, the design doc, `docs/`, the product's screens and commands | writes the acceptance criteria |
| Designer | `opus` `high` | the criteria, the design doc, the code | writes the design note |
| Contract writer | `opus` `high` | the design note, the ticket's id, the ticket's worktree | writes the failing tests of one ticket |
| Implementer | `sonnet` `high`, or `opus` `high` (step 3, or after one fail) | the brief | makes the contract tests pass |
| Verifier | `sonnet` `high` | the brief, the diff command, the live checks | runs the live checks and reads the diff |
| Clean-up agent | `sonnet` `high` | the diff command, the contract files | runs `deslop`, then `no-comments` |
| Review-test writer | `sonnet` `high`, or `opus` `high` after one fail | the findings with decision `fix`, the test files and test commands | writes and commits a failing test for each bug finding |
| Fixer | `sonnet` `high`, or `opus` `high` after one fail | the findings with decision `fix`, the brief | fixes the findings |

The design note keeps what the designer learned of the code, so each contract writer reads the note and the files of its ticket. Another agent writes the code: an agent that writes the tests and the code writes tests that agree with its code.

The brief of each Sonnet role says, in so many words, that it overrides `worker.md` here: it starts no agent, runs no `architect` (the design note is the design), and runs no `deslop` or `no-comments`. The clean-up agent is the only exception: its `no-comments` starts `pstack:comment-sicko` with `model: "sonnet"` and `effort: "medium"`.

Keep the files of the build in `run=$(git rev-parse --git-common-dir)/solidtrace-autobuild/<branch>/`, with the full path, so that each agent in a worktree can read them and the PR does not include them.

## The step script

`${CLAUDE_SKILL_DIR}/step.sh` runs the guard and the red check in each repository of the build, from the facts in `$run/steps.tsv`. Run it from the folder that the repository paths start from: the superproject's root, or the repository. A repository path is `.` for a build in one repository.

- `step.sh "$run" add <ticket> <repository> <kind> <value>` adds one fact. The kinds are `start` (the ticket's start SHA; with the ticket `branch`, the feature start), `path` (a path prefix that the ticket may change), `test` (a command that runs contract tests, from any folder) and `contract` (a contract SHA; it counts for each ticket).
- `step.sh "$run" red <ticket>` runs each test command of the ticket, and prints `red` or `NOT RED` and the end of the output of each.
- `step.sh "$run" guard <ticket>` runs the guard in each repository with a `start` of the ticket. `step.sh "$run" guard branch` runs it from the feature start, with each test of the build and no path limit. The guard fails when the worktree has uncommitted changes, a contract commit is not on HEAD, the range has a merge commit, a commit that is not a contract commit has a `Contract:` trailer or changes, deletes or renames a contract file, a file outside the paths changed, an added line skips or focuses a test, or a test command fails. A repository with no contract, such as one that only gets a schema dump, gets the checks of its commits and its tree only.

## The stages

The Dispatcher keeps the **Run stage** of the Run (`criteria`, `design`, `build`, `final_review`, `pr`) and the stage of each **Build ticket** (`contract`, `build`, `verify`, `clean_up`, `review`, `fixing`, `done`, `dropped`). The Run page shows them. A ticket id is the id of the design note's ticket. `step.sh` records the facts that it knows (see above). You and the subagents record the rest, with the commands of the steps below.

- `step.sh` never stops the build. With no `solidtrace`, or an older one, it prints one note line and ends as before. A direct call of `solidtrace stage` or `solidtrace ticket` is different: an older CLI exits 2 with `unknown command`, and with no CLI the shell exits 127. Go on after it. Where a record follows a decision block, join them as steps 3 and 5 show: `&& { <record> || true; }`. A refused block then fails the call and runs no record, and a failed record does not fail the call. Do not join them with `;` after a heredoc: bash cannot parse it.
- Do not retry a record at once: a retried `fail` counts twice. When a record prints `could not record`, run `solidtrace status`. Run the record again only when the stage of the ticket (or of the Run) did not move.
- You run `solidtrace stage` only at "design approved" (step 3). The Dispatcher moves the Run to `final_review` and `pr` itself.
- The contract writer records its commits with `solidtrace ticket <id> contract --contract <SHA> --test '<command>'`: one `--contract` for each commit and one `--test` for each command. Steps 5.1, 5.3 and 6.1 point here.

After a compaction, run `solidtrace status`. It prints the Run stage and the stage of each ticket. Continue from them, with the first action of the stage:

- `contract` is step 5.1 or 5.2, from the add of the ticket. Spawn the contract writer, or run the red check when its commit exists. `step.sh` records `red` and the ticket moves to `build`.
- `build` is step 5.3 or 5.4. Spawn the implementer, or run the guard when its commits exist. `step.sh` records `guard` and the ticket moves to `verify`. A `fail` keeps the ticket in `build`.
- `verify` is step 5.5. Spawn the verifier. `verified` moves the ticket to `clean_up`.
- `clean_up` is step 5.6. Spawn the clean-up agent, or run the guard when its commit exists. `cleaned` moves the ticket to `review`.
- `review` is step 5.7. Run `solidtrace:code-review`, or decide its findings. `fix` moves the ticket to `fixing`. `done` (step 5.8) ends it.
- `fixing` is step 6. Spawn the review-test writer, or the fixer. `fixed` moves the ticket back to `review`.
- `done` is the end of step 5.8. Go to the next ticket.
- `dropped` is a ticket that you dropped (step 5). Go to the next ticket.

With no stages printed, continue from `$run/tickets.tsv` and git.

## Steps

1. **Make the branch.** Make one feature branch from the current branch. Build each ticket in a worktree under `.claude/worktrees/`, branched from the feature branch's tip. After each ticket, move the feature branch forward to the ticket's last commit (`git merge --ff-only`). Push nothing before step 8, and merge nothing into the trunk: the person merges. When the build changes several repositories, for example submodules, make the feature branch, with the same name, in each repository that a ticket changes. `open-pr` then opens one PR in each repository. Add the feature start of each repository: `step.sh "$run" add branch <repository> start <SHA>`. It also records the Run stage `criteria`.

2. **Get the acceptance criteria.**
   - When the task gives criteria (a tracker ticket, a design doc, or the person's text), use them as they are written. Read a tracker ticket with the tracker's MCP tools of this session. Number the criteria `AC1`, `AC2` and on, in their order. Do not change a criterion. When one is wrong or cannot be done, move it out with a decision block, or ask the person when it changes what the person sees.
   - When the task gives no criteria, spawn the product agent. It writes criteria that a person can see and check, from the ask, the design doc, `docs/`, and the product's screens and commands. Not from the low-level code. Show the criteria to the person, and ask the person to approve them. Wait.
   - The ticket of the build is the tracker ticket, the design doc (its path is its id), or `$run/acceptance.md` for criteria that the person or the product agent wrote. Write that file with the title on the first line and one criterion on each line.

3. **Design.** One designer for the whole build writes the design. With a design doc, it settles only what the doc leaves open, and it uses the doc's tickets in the doc's order. With no design doc, it settles the full design and splits the work into tickets. It writes `$run/design.md`: two shapes, the shape that it picks and why, the files, the data shape, and the tickets in order, each with its criteria, the paths that it may change in each repository, and its live check (a named flow or command, and what it must show to pass). A one-line task is one ticket. The designer marks a ticket `implementer: opus`, with a reason, only when the ticket's main risk is one that its contract tests cannot check: a race, a migration of live data, a security boundary, or performance.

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

5. **Build each ticket on a contract.** For each ticket, in order, keep one fail count that starts at 0.

   **The fail rule.** A failed guard, a failed verify, or a review test that is not red (step 6.1) is one fail: add 1 to the fail count. It holds for the implementer, and for the review-test writer and the fixer of step 6.
   - **Sonnet fails once:** spawn a fresh agent for the same role with `opus` and `high`, the brief and the outputs, and record a decision block.
   - **Opus fails once**, also when it was the first agent: stop the build and ask for a person. Start no other agent and open no PR. Leave the branches and worktrees as they are. In a Run, run `solidtrace report --outcome needs-a-person --summary "<the ticket, what failed, what each agent tried>" --question "<what the person must look at or decide>"`. Outside a Run, say the same in your reply. Continue only after the person answers.

   **A ticket with no code to test**, such as docs or a schema dump, gets no contract: skip 5.1 and 5.2, add no `test` fact, and run `solidtrace ticket <id> red` to move it to `build`. The guard then checks its commits and its paths only. The rest of step 5 stays the same.

   To drop a ticket, record a decision block for it, and run `solidtrace ticket <id> drop` in the same Bash call, after the block, as this code block does. Add the ticket's facts: its start (the feature branch's tip) and its paths in each repository that it changes.

   ```bash
   solidtrace review block <<'EOF' && { solidtrace ticket <id> drop || true; }
   {"version": 3, "decisions": [ ... ]}
   EOF
   ```

   1. **Contract.** Spawn a fresh contract writer in the ticket's worktree, with the path of `design.md` and the ticket's id. It writes tests from the ticket's criteria that fail now and pass when the ticket is done, and commits them alone, with the trailer `Contract: <ticket>`. After the commit, it runs `ticket <id> contract` (see "The stages"). It replies with the commit's SHA in each repository and the commands that run the tests. Add each SHA as a `contract` fact and each command as a `test` fact.
   2. **Red check.** Run `step.sh "$run" red <ticket>`. Each command must be red, and fail on an assertion, not on a build or load error. When one is not, resume the contract writer once with the output. When it is still not red on an assertion, stop as the fail rule says.
   3. **Build.** Write the brief: the goal, the ticket's criteria, the design note's path, the paths that the ticket may change, the test commands, the live check, and what is out of scope. Spawn the implementer, with `opus` when you accepted the note's mark in step 3. Its rules: make the contract tests pass and commit; never change a contract test; when a test looks wrong, stop and say why. When it says that a test is wrong, decide. To change the test, resume the ticket's contract writer with your decision. It commits the fix on top of the contract commit, with the same trailer, and runs `ticket <id> contract` (see "The stages") for the fix commit and each changed command. Rebase the implementer's commits on it, and add the fix's SHA as a `contract` fact.
   4. **Guard.** Run `step.sh "$run" guard <ticket>`. It records `guard` when it passes and `fail` when it fails. When it fails, follow the fail rule.
   5. **Verify.** When the guard passes, spawn a fresh verifier. Give it the brief, the command `git diff <ticket start> HEAD` in each repository, and the live check, but not the implementer's report. It runs the live check itself, reads the diff for code that only passes the tests (a test value in the code, a special case for the test's input, a path that never runs), and replies pass or fail with the output of each command. When it passes, run `solidtrace ticket <id> verified`. When it fails, run `solidtrace ticket <id> fail`, and follow the fail rule with its reply as the output. This is the first of the two live runs of the ticket; the second is the final live run of step 8.
   6. **Clean up.** Spawn a fresh clean-up agent in the worktree. It runs `deslop`, then pstack's `no-comments`, on `git diff <ticket start> HEAD`, and commits. Its `deslop` is the first that exists of `"$(git rev-parse --show-toplevel)/.claude/skills/deslop/SKILL.md"`, `~/.claude/skills/deslop/SKILL.md` and `${CLAUDE_SKILL_DIR}/../deslop/SKILL.md`. It never changes a contract file, encodes no constraint (it is unattended), and reports open each fix that needs a new shape. Then run the guard again. When it passes, run `solidtrace ticket <id> cleaned`. When it fails, `step.sh` records `fail` and the ticket goes back to `build`: follow the fail rule. When the guard passes again, `step.sh` records `guard` and the ticket is in `verify`: run `solidtrace ticket <id> verified`, then `solidtrace ticket <id> cleaned`.
   7. **Review.** Run `solidtrace:code-review` with the Skill tool once in this session on the ticket's commits. Decide its findings as it says. When a finding has the decision `fix`, run `solidtrace ticket <id> fix`, then fix the findings with the fix round below, not by hand. A finding that breaks the design is a new ticket, with all of step 5: first run `solidtrace ticket <new id> add --title "<title>"`.
   8. **Log.** Add one line to `$run/tickets.tsv`: the ticket, the implementer's model, the fail count, and the tokens of each subagent of the ticket, from the end notice of each. Then move the feature branch forward, and run `solidtrace ticket <id> done`.

6. **The fix round.** Each fix that a review asks for runs so. In a fix round of step 8, each ticket is done: the brief of 6.1 has no `ticket <id> contract` record, and you run no `ticket <id> fixed`. `step.sh red` and `step.sh guard <ticket>` still record there, and the Dispatcher keeps those as not-applied rows on the done card. This is expected.
   1. For the findings of type bug with decision `fix`, spawn a fresh review-test writer. Give it each finding, the ticket's test files and its `test` commands, so that it does not search for them. It writes a test from each finding's failure scenario and commits the tests alone, with the trailer `Contract: <ticket> review`. Its brief says: after the commit, run `ticket <id> contract` (see "The stages"); in step 8, leave it out. Add the SHA as a `contract` fact, and each new command as a `test` fact. Run the red check: each new test must fail on an assertion, not on a build or load error. When one does not, follow the fail rule. A code-quality finding gets no test.
   2. Spawn one fresh fixer for all the findings with decision `fix`. Give it the brief, each finding, and the exact trailer: `Review-Findings: run <n>: F2, F5`. It never changes a contract test.
   3. Run the guard. Then run `solidtrace review fixed` yourself, in each repository with a fix commit, in one Bash call: `cd <repository> && solidtrace review fixed`, joined with `;`. Do not wrap it in a script, pipe it or redirect it: the record reads its output from this call. Then, in a separate Bash call, run `solidtrace ticket <id> fixed`. When the guard fails, follow the fail rule. Run no live check here: the final live run of step 8 covers the fixes.

7. **Clean up the branch.** When the build has two or more tickets, spawn a fresh clean-up agent on the feature branch, as in step 5.6, on `git diff <feature start> HEAD`. With one ticket, skip it: step 5.6 cleaned the same diff. Then run `step.sh "$run" guard branch`.

8. **Open the PR.** Run `solidtrace:open-pr` with the Skill tool and the arguments `unattended ticket <the ticket of step 2>`, or `local unattended ticket <...>` when the person asked for a local PR. In it:
   - Its clean-up steps run after step 7. When one would change the code, give the change to a fresh clean-up agent.
   - Fix each finding of the final reviews (deep review, HA, security) and each `not_proved` criterion with the fix round of step 6, not by hand.
   - Tell its acceptance checker that the build has a final live run: it proves the criteria with the tests and the code, and runs no live check.
   - **The final live run.** After the security review and its fixes, and before `open-pr` records the review, spawn one fresh verifier with every live check of the build and `git diff <feature start> HEAD` of each repository. Skip it when no commit changed code after the last verifier. Its output is the live proof of the PR body. When it fails, fix it with the fix round of step 6, and run it again. A `not_checked` criterion becomes `proved` only with a check that it ran. Record that yourself.

   Done when the PR is open, or in local mode when `open-pr` wrote `solidtrace-pr/<branch>.md` in the repository's Git folder. The final reply is the final reply of `open-pr` (its step 8), with the code reviews of the tickets in its **Proof** counts, and the path of `$run/tickets.tsv`. Do not write a second summary after it.

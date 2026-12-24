---
name: open-pr
description: Run the final review, push this branch and open its PR, with a record of every review finding and every decision on it. Use when the person, or the plan that the agent follows, asks to open the PR of a finished branch, also in local mode.
---

# Open PR

The person typed this command, so push the branch and open the PR without asking again, except where a step says to ask. The PR body is for the human reviewer. The Review record is data for the team that improves its reviews.

**Local mode.** When the arguments include `local`, do every step, but do not push and do not open a PR: step 7 writes the PR to a file. Use it to test this skill, or to read the PR before it goes out. `update-pr local` updates this file.

**Unattended mode.** When the arguments include `unattended`, ask the person nothing and do not stop: each step says what to do instead. `autobuild` and `autobuild-feature` run this skill so, and the person reads the PR before it merges. Do not skip a review to save usage. Do not fix an `ask` finding: it stays open, and the PR (**Blast Radius**, **Your decision**) and the final reply list it. The person decides it, and records the fixes of their review with `update-pr`.

**Several repositories.** Before step 1, find the repositories of the change, as [repositories.md](repositories.md) says. When the change has commits in more than one, for example in a superproject and its submodules, do each step with the changes that the file gives: one final review of all the repositories, one PR in each repository, and one Review record.

**The files of other skills.** In a file that you read, the variable `CLAUDE_SKILL_DIR` is not replaced. It means the folder of the skill that has the file: for `code-review/SKILL.md` and `code-review/final-reviewer.md`, it is `${CLAUDE_SKILL_DIR}/../code-review`. Write the full path in each prompt that you give a subagent.

## 1. Check the branch

- The branch is not the base branch. The base branch is the one that the person names, else the remote's default branch (`git remote show origin`). Run `git fetch origin <base>`, and use `origin/<base>` as `<base>` in every later step, so that the diff holds only this branch's work. In local mode, use the local base branch: the person may not have pushed it.
- The branch has no open PR ([platforms.md](platforms.md), Find the open PR of the branch). When a PR exists, stop and tell the person to run `/solidtrace:update-pr`, which records the fixes of a PR after its review.
- The working tree is clean. When it is not, list the changed files, and ask the person whether to commit them. Continue when the tree is clean. Unattended, commit the files that this session changed, with explicit paths. When other files are changed, stop and ask, because they are not yours.

Make a folder for this PR's files: `dir=$(mktemp -d)`. Then run `solidtrace review models` one time, and use its line for each role that you spawn, as `${CLAUDE_SKILL_DIR}/../code-review/models.md` says.

## 2. Find the sessions of this feature

A feature often spans several sessions. Run `solidtrace review sessions --base <base> --session ${CLAUDE_SESSION_ID} > "$dir/sessions.json"`. When it lists only the current session, run it again with `--all --days 3`.

Use the current session and each `strong` session (it made a commit of the PR), and do not ask about them. The other sessions are only candidates: the CLI lists each session that changed a file of the PR, also when it did other work with that file, and `--all` lists each session in the repository. With no candidate, write the file below and continue.

Else spawn one subagent with the `sessions` line. Give it the PR's commit subjects, its changed files (`git diff --name-only <base>...HEAD`), and the id, title, dates and links of each candidate. It replies with one line for each candidate: the id, `related`, `unrelated` or `unsure`, and the reason in a few words. A session is `related` only when its title or its links show the same work as the commits and the files.

When some are `related` or `unsure`, show the person a numbered list of only these: the title, the dates, the links (for example "3 of the PR's commits, 7 of its files"), and the reason. The `related` ones are selected. Ask in one message which sessions to add or remove. Unattended, use the `related` ones.

Write the sessions that you use to `$dir/sessions-used.json`, as a list of `{"id": "...", "why": "..."}`. `why` says in a few words why the session is in the record: `the current session`, `made 3 of the PR's commits`, or the subagent's reason, with `the person added it` or `the person kept it` when the person chose.

## 3. Final review

Each fix can add a new fault, so the reviews run on the final diff, and security runs last. The diff is `git diff <base>...HEAD`, so the `base` of a block on this diff is `git merge-base <base> HEAD`.

**Clean up first**, so that the reviews read the code that ships. Skip both parts when the diff changes no code. The Skill tool does not run these skills, so read each file and follow it, with `<base>` as its base. After each one, run the tests that cover the files that you changed, and commit them with explicit paths. With nothing to remove, commit nothing.

- **`deslop`**, with the commit subject `Clean up the branch before the final review`. Its file is the first that exists of `"$(git rev-parse --show-toplevel)/.claude/skills/deslop/SKILL.md"`, `~/.claude/skills/deslop/SKILL.md` and `${CLAUDE_SKILL_DIR}/../deslop/SKILL.md`.
- **`no-comments`** of pstack, with the subject `Remove comments before the final review`. Its file is `skills/no-comments/SKILL.md` in the pstack folder that `solidtrace-pstack` gives. With no pstack, skip it, and say so in the final reply. Its subagent is `subagent_type: "pstack:comment-sicko"`. When it offers to encode a constraint comment as a type, a test or a lint, ask the person and wait. Unattended, encode none: delete the comment, and give the constraint in the final reply as open.

**Then check the acceptance criteria.** Find the tickets that the work started from: each ticket that the arguments name after `ticket` (a tracker id or link, or the path of a local file with the criteria), and the tracker tickets in the person's words in the sessions, in the commit messages, and in the `acceptance` blocks of the sessions (`solidtrace review digest`, with one `--session ID` for each session). With a ticket, read [acceptance-run.md](acceptance-run.md) and follow it before the reviews. With none, say so in the final reply.

**Then review:**

1. **Deep review.** Skip it when the diff changes only docs, tests or test data, when the person said to skip it, or when a `deep-review` block of the sessions has `head` equal to `git rev-parse HEAD` (a `findings` event of `solidtrace review digest`). When you skip it, record a `deep-review` block that has `"findings": []` and `skipped` (`${CLAUDE_SKILL_DIR}/../code-review/findings.md`). Else read `${CLAUDE_SKILL_DIR}/../deep-review/SKILL.md` and follow it on the diff. Unattended, take the intent from the spec and the commits.
2. **High availability and infrastructure.** Read `${CLAUDE_SKILL_DIR}/../ha-review/SKILL.md` and follow it on the range `<base>...HEAD`. Its block has `"trigger": "open-pr"`, `"stage": "final"` and `"step": "ha-and-infrastructure"`. Tell it that you ask the person: it reports and decides, and does not fix yet.
3. **Ask the person** about the findings of 1 and 2 in one message, as step 3 of `${CLAUDE_SKILL_DIR}/../code-review/final-reviewer.md` says. Unattended, do not wait: keep your decision on each `high` finding.
4. **Fix** the findings with decision `fix` and the ones that the person said to fix. Run the tests that cover them. Commit the fixes with explicit paths and the `Review-Findings` trailers, then run `solidtrace review fixed`, as `code-review/SKILL.md` › Report, then fix says.
5. **Security, last.** Read `${CLAUDE_SKILL_DIR}/../security-review/SKILL.md` and follow it on the range `<base>...HEAD`, which now has the fixes of 4. Its block has `"trigger": "open-pr"`, `"stage": "final"` and `"step": "security"`. It asks the person (tell it when you are unattended), fixes and commits, and runs its second round on its fix diff.

## 4. Start the record and the push at the same time

- **The record.** Start it in a later message than your last block, because Claude Code writes a message to the transcript only when its tool calls end. Run `solidtrace review record start "$dir"`. Then spawn one subagent with `subagent_type: "solidtrace:record-writer"` and the `model` and `effort` of the `record` line. Its prompt is one line, with the full paths: `Read <this skill's folder>/record.md, and follow it. The folder is <$dir>.` The writer reads these files, so you do not.
- **The push.** Run `git push -u origin HEAD`, and wait for its result. When it fails, stop before step 7: tell the person why, and do not open a PR on an older remote head. In local mode, skip it.

When the CLI answers `give --digest PATH` to `record start`, it is older than this plugin. Then open the PR with no Review record, and tell the person in the final reply to run `solidtrace update`: spawn no record writer, leave out step 5 and each later `record finish`, and leave the words on the Review record and the round line out of the PR body.

## 5. Finish the record

When the record writer answers, run `solidtrace review record finish "$dir"`. It takes the notes from the writer's last reply, so do not write them yourself. It makes `$dir/record.json`, checks it, and prints what the PR body is written from.

- **When it refuses the notes,** send the writer the lines that it printed, wait for the new reply, and run it again. After two refusals, run it with `--no-notes`, and say in the final reply which notes were refused.
- **When it prints a `problem:` line,** do the same. After two rounds, continue with the record as it is, and say so in the final reply. The notes cannot repair a problem of an acceptance criterion: record a block that repairs it, and do steps 4 and 5 again.

## 6. Write the PR

Read [pr-body.md](pr-body.md) and follow it. Write the body, without the title, to `$dir/body.md`. Then run `solidtrace review record finish "$dir"` again: it puts the body in the record. When it refuses the body as too long, make the body shorter: cut words first, and keep each item of Blast Radius and each row of the table.

## 7. Open the PR

Open the PR as [platforms.md](platforms.md) says, in Open a PR.

## 8. Final reply

Write the record to the Agent session, with the PR's URL, `local:<the file's path>` in local mode, or `none` when no PR opened:

```bash
solidtrace review record finish "$dir" --pr <URL>
```

The capture uploads the record with the session. The command prints a `link:` line with the Review record's page in Console, or a `no link:` line with the cause. When it refuses the record, fix what it names and run it again. When it fails for another reason, for example no Agent session, say so in the final reply, with the path of `$dir/record.json`.

With a `link:` line, make the words Review record in the last line of Verification a link to it, unless the body has this link already. Write `$dir/body.md` again, and change the PR body (Change the PR body in [platforms.md](platforms.md)). The record keeps the body without the link.

Then write the final reply. The person reads it in the terminal after the PR is open. It tells the person what to do now, and the PR body has the rest: do not repeat its sections, the list of fixed findings, or the record's JSON. It has at most 20 lines and no table. Write it with the three skills that `pr-body.md` names, and check it against each rule of `unslop` last. Write these parts in this order, and leave out a part that has nothing in it:

1. **The PR.** One line with the PR's URL and the base branch. In local mode, give the file's path. Then the goal and what changes for the users of the product, in one or two sentences.
2. **Your decision.** One numbered item for each `ask` finding that is open, also those of the acceptance runs: its id, what happens now in one or two sentences, and the choices. End with one line: decide them with `/solidtrace:update-pr`.
3. **Before you merge.** The **Deploy steps** of Blast Radius, and each item of **Not checked** that a person can check, in one line each.
4. **Proof.** One line of counts: the review runs, the findings, the fixed findings, the findings for the person, and the deferred findings and follow-ups. The PR's Scope lists these. One line on the tests: how many ran and passed, that the test of each fix failed without it, and which full suites did not run. Then the link of the `link:` line, or the cause of the `no link:` line. When a step says to give a failed command or a refused note in the final reply, write it here, in one sentence.
5. **Decided for you.** What you chose without the person, one line each: the sessions (`Only this session`, or the sessions that you left out, with the count of `unrelated` candidates), each step that you skipped and why, and each constraint of a comment that you removed and did not encode.

---
name: open-pr
description: Run the final review, push this branch and open its PR, with a record of every review finding and every decision on it. Use when the person, or the plan that the agent follows, asks to open the PR of a finished branch, also in local mode.
---

# Open PR

Push the branch and open the PR without asking again, except where a step says to ask.

- **Local mode** (the arguments include `local`): do every step, but do not push and do not open a PR. Step 7 writes the PR file, at the path that [platforms.md](platforms.md) gives, because `update-pr local` reads it there.
- **Unattended mode** (the arguments include `unattended`): ask the person nothing and do not stop. Do not skip a review to save usage. Do not fix an `ask` finding: it stays open, and the person decides it with `update-pr`.
- **Several repositories.** When this repository has submodules or is one, read [repositories.md](repositories.md) before step 1. It says how the steps change when the change has commits in more than one repository.

In a file that you read, the variable `CLAUDE_SKILL_DIR` is not replaced: it means the folder of the skill that has the file. Give subagents full paths.

## 1. Check the branch

- **The base** is the branch that the person names, else the remote's default branch (`git remote show origin`). Run `git fetch origin <base>`, and use `origin/<base>` as `<base>` in every later step. In local mode, use the local base branch. When you are on the base branch, stop.
- **No open PR** ([platforms.md](platforms.md), Find the open PR of the branch). When one exists, stop and tell the person to run `/solidtrace:update-pr`.
- **A clean working tree.** Else list the changed files, ask whether to commit them, and continue when the tree is clean. Unattended, commit the files that this session changed, with explicit paths. When other files are changed, stop and ask, because they are not yours.

Make a folder for this PR's files: `dir=$(mktemp -d)`. Run `solidtrace review models` one time, and spawn each role with its line, as `${CLAUDE_SKILL_DIR}/../code-review/models.md` says.

## 2. Find the sessions of this work

```bash
solidtrace review sessions --base <base> --session ${CLAUDE_SESSION_ID} |
  jq -r '.sessions[] | "\(.id) current=\(.current) strong=\(.strong) commits=\(.links.commits) \(.title)"'
```

Use the current session, each `strong` one (it made a commit of the PR), and each one that the person named. Use another one only when its title names this same work: a shared file is not enough. Do not ask.

Write them to `$dir/sessions-used.json` as `[{"id": "...", "why": "..."}]`, with a `why` such as `the current session` or `made 3 of the PR's commits`.

## 3. Final review

The diff is `git diff <base>...HEAD`, and the `base` of a block on it is `git merge-base <base> HEAD`. Each block has `"trigger": "open-pr"` and `"stage": "final"`. The earlier blocks are the `findings` events of `solidtrace review digest`, with one `--session ID` for each session.

**Clean up first**, unless the diff changes no code. The Skill tool does not run these two skills: read each file and follow it, with `<base>` as its base. After each one, run the tests that cover the files that you changed, and commit them with explicit paths.

- **`deslop`**, with the commit subject `Clean up the branch before the final review`. Use the first copy that exists: `.claude/skills/deslop/SKILL.md` in the root of the repository, the same path in `~`, then `${CLAUDE_SKILL_DIR}/../deslop/SKILL.md`.
- **`no-comments`**, with the subject `Remove comments before the final review`. It is `skills/no-comments/SKILL.md` in the pstack folder that `solidtrace-pstack` gives, and its subagent is `pstack:comment-sicko`. With no pstack, skip it. When it offers to encode a comment as a type, a test or a lint, ask the person. Unattended, encode none: delete the comment, and give its constraint in the final reply.

**Then check the acceptance criteria**, when the work started from a ticket: one that the arguments name after `ticket` (a tracker id, a link, or a file with the criteria), or a tracker ticket in the person's words in these sessions, in the commit messages or in an earlier `acceptance` block. Read [acceptance-run.md](acceptance-run.md) and follow it. With no ticket, say so in the final reply.

**Then review:**

1. **Deep review.** Read `${CLAUDE_SKILL_DIR}/../deep-review/SKILL.md` and follow it on the diff. Unattended, take the intent from the spec and the commits. Skip it when the diff changes only docs, tests or test data, when the person said to skip it, or when the `head` of an earlier `deep-review` block is HEAD. Then record a `deep-review` block with `"findings": []` and `skipped` (`${CLAUDE_SKILL_DIR}/../code-review/findings.md`).
2. **High availability and infrastructure.** Read `${CLAUDE_SKILL_DIR}/../ha-review/SKILL.md` and follow it on `<base>...HEAD`. You ask the person, so it stops after its block.
3. **Ask, then fix.** Do steps 3 and 4 of `${CLAUDE_SKILL_DIR}/../code-review/final-reviewer.md` one time, for the findings of 1 and 2 together.
4. **Security, last.** Read `${CLAUDE_SKILL_DIR}/../security-review/SKILL.md` and follow it on `<base>...HEAD`, which now has the fixes. It asks the person itself: tell it when you are unattended.

## 4. Start the record and the push at the same time

- **The record.** Run `solidtrace review record start "$dir"` in a later message than your last block, because the transcript gets a message only when its tool calls end. Then spawn `solidtrace:record-writer` with the `record` line. Its prompt is one line, with the full paths: `Read <this skill's folder>/record.md, and follow it. The folder is <$dir>.` The writer reads these files, so you do not.
- **The push.** Run `git push -u origin HEAD`, but not in local mode. When it fails, stop before step 7 and tell the person why.

## 5. Finish the record

When the writer answers, run `solidtrace review record finish "$dir"`. It takes the notes from the writer's reply, checks the record, and prints what the PR body is written from.

- **When it refuses the notes, or prints a `problem:` line,** send the writer these lines, wait for its reply, and run it again. After two rounds, go on: use `--no-notes` for refused notes, and keep the record as it is for a problem. Say so in the final reply.
- **A problem of an acceptance criterion** needs a new block, not new notes. Record the block, then do steps 4 and 5 again.
- **When the CLI is older than this plugin** (`record start` answers `give --digest PATH`), make no record. Leave the words on the Review record and the round line out of the PR body, and tell the person to run `solidtrace update`.

## 6. Write the PR

Read [pr-body.md](pr-body.md) and follow it. Write the body, without the title, to `$dir/body.md`. Then run `solidtrace review record finish "$dir"` again: it puts the body in the record. When it refuses the body as too long, cut words first, and keep each item of Blast Radius and each row of the table.

## 7. Open the PR

Read [platforms.md](platforms.md), and open the PR as its section Open a PR says. In local mode, write the PR file as that section says. For a refused call, see its part When the PR gate refuses.

## 8. Final reply

First write the record to the Agent session, with the PR's URL, `local:<the file's path>` in local mode, or `none` when no PR opened:

```bash
solidtrace review record finish "$dir" --pr <URL>
```

When it refuses the record, fix what it names and run it again. When it fails for another reason, give the reason and the path of `$dir/record.json` in the final reply. Else it prints a `link:` line, or a `no link:` line with the cause. Make the words Review record in the last line of Verification that link, when they are not yet, and change the PR body ([platforms.md](platforms.md), Change the PR body).

The final reply tells the person what to do now, in at most 20 lines and with no table. Do not repeat the PR body. Write it with the three skills that `pr-body.md` names. Leave out a part that has nothing in it:

1. **The PR.** Its URL, or the file's path, and the base branch. Then the goal and what changes for the users, in one or two sentences.
2. **Your decision.** One numbered item for each open `ask` finding: its id, what happens now, and the choices. End with `/solidtrace:update-pr`, which records the decisions.
3. **Before you merge.** The **Deploy steps**, and each item of **Not checked** that a person can check.
4. **Proof.** One line of counts: the review runs, and the findings that are fixed, for the person, and deferred. One line on the tests: how many passed, if the test of each fix failed without it, and which full suites did not run. Then the link of the `link:` line, or the cause of the `no link:` line, and each command that failed.
5. **Decided for you.** One line each: a session that you added by its title, each step that you skipped and why, and each constraint of a deleted comment.

---
name: update-pr
description: After the person reviews this branch's open PR, fix the issues that they name, record each issue and its fix in the Review record, then run open-pr again on the open PR, to review the new commits, write the next round of the record and change the PR body so that it shows the fixes after human review. Use when the person typed it after their review of a PR that open-pr or autobuild opened.
disable-model-invocation: true
---

# Update PR

The person reviewed the open PR of this branch and its evidence. They fixed some issues themselves, or with their agent, and they can ask you to fix others now. This skill fixes the issues that are still open, records each issue as a finding of the person, and runs `open-pr` again on the open PR. It does not open a new PR. Each run is the next round of the PR's Review record, and its record replaces the earlier one.

This skill does not read the comments on the PR, and does not reply to them. When the person wants you to work on a comment, they say so, and it is an issue as below.

Read `${CLAUDE_SKILL_DIR}/../open-pr/SKILL.md`, and follow its steps 1 to 8 with the changes below. Step N is a step of `open-pr`, and steps H1 to H3 are the human-review steps of this skill, which run between steps 1 and 2. Where this file says nothing about a step, do it as `open-pr` says.

**The issues.** The person's words name the issues: the arguments (`$ARGUMENTS`, without the word `local`), and their messages in this conversation after the PR opened. For example, "I changed how Collection pins and GSO pins merge after my review." Each issue is one of:

- **made**: the person says that it is fixed, in the working tree or in a commit;
- **to fix**: the person asks you to fix it.

The person typed this command, so do not ask again, except where a step says to ask. **Unattended mode** of `open-pr` does not apply.

**Local mode.** When the arguments include `local`, the PR is the file that `open-pr local` wrote. Do every step, but do not push.

You read other skills' files here, and their `${CLAUDE_SKILL_DIR}` is not replaced when you read them. In each of them, it means the folder of that skill: `${CLAUDE_SKILL_DIR}/../open-pr` in `open-pr/SKILL.md`, and so on. In `code-review/SKILL.md` and `code-review/final-reviewer.md`, it means `${CLAUDE_SKILL_DIR}/../code-review`. Write the full path in each prompt that you give a subagent.

## Step 1: find the PR

Replace the check that the branch has no open PR, and the check that the working tree is clean (step H1 commits the changes):

- Find the open PR of this branch, as `${CLAUDE_SKILL_DIR}/../open-pr/platforms.md` says. That file gives every call to the PR in this skill.
- Find the repositories of the change, as `${CLAUDE_SKILL_DIR}/../open-pr/repositories.md` says. When the PR body has the line of the PRs (`This change is in <n> PRs`), the change has several repositories: follow the section update-pr of that file in each step.
- With no open PR, stop and tell the person to run `/solidtrace:open-pr`.
- The base branch is the PR's base branch.
- The round `<N>` of this run is one more than N in the last `SolidTrace Review record · round N` line of the PR body, or in its `<!-- solidtrace-record round N -->` line, which plugin 0.24 and earlier wrote. With neither, the round is 2.
- **The last reviewed head** is the `head` of the last `security` block of the PR's sessions:

  ```bash
  solidtrace review sessions --base <base> --session ${CLAUDE_SESSION_ID} > "$dir/sessions0.json"
  solidtrace review digest $(jq -r '.sessions[] | select(.current or .strong or .links.branch_lines > 0) | "--session " + .id' "$dir/sessions0.json") > "$dir/digest0.json"
  jq -r '[.events[] | select(.kind == "findings" and .error == null) | .findings | select(.step == "security" and .head != null) | .head] | last // empty' "$dir/digest0.json"
  ```

  When it prints nothing, or a commit that is not an ancestor of HEAD (`git merge-base --is-ancestor <it> HEAD` fails), use `git merge-base <base> HEAD`, so that the reviews see the whole PR. Say so in the final reply.

## Step H1: match the changes to the issues

The changes are the uncommitted changes (`git status --porcelain`), and the commits of `<last reviewed head>..HEAD` with no `Review-Findings` trailer. Read their diffs, and match each change to the issue that it fixes.

- A **made** issue with no change that fixes it is a **to fix** issue. Say so in the final reply.
- An uncommitted change that no issue names is not yours to commit. List its files, and ask the person in one message whether it belongs to the PR. Continue when the person answers.
- When no words of the person tell why they made a change, ask why before you record it. Ask about all such changes in one AskUserQuestion call, one question for each change (at most 4; ask about the others in a second call). Name the change in the question: its files and what its diff does. Give 2 to 4 options, each a reason that you read from the diff, for example "The pins merged in the wrong order" or "The empty list showed no message", and the option "Not from my review". The person can type another reason. Each reason is a **made** issue in the person's words. A change that is not from the review stays in the PR, with no finding.

With no issue and no change, say so and stop.

## Step H2: record the issues

Record one block with `solidtrace review block`, as `${CLAUDE_SKILL_DIR}/../code-review/findings.md` says, before any fix or commit, so that the commits can name its findings. Its values: `"skill": "update-pr"`, `"trigger": "person"`, `"stage": "pr"`, `"step": "round <N>"`, `"reviewers": []`, `"verifier": null`, `base` the last reviewed head, and `head` `git rev-parse HEAD`.

Each issue is one finding. Number them after the highest id of the blocks in this session.

- `"reviewer": "human-review"`, and `found_by` `{"kind": "person", "name": "<git config user.name>", "self": true}`.
- `title`: the issue in one line. `scenario`: the issue in the person's words, at most 300 characters, then what the change does or must do.
- `kind` is `hard` when the person gives a repro or a failed test, else `judgement`. `severity` and `category` as `code-review/reviewers.md` says.
- `events`: `found`, then a `triage` with `"decision": "fix"` and `"approved_by": "author"`: the person found the issue and asked for the fix.

When a **to fix** issue is not a problem in the code, or its fix breaks other behavior, show the person what you ran, and ask before you change code. Record their answer in an update block.

## Step H3: fix and commit

Commit with explicit paths. End each commit message with the `Review-Findings` trailer of the findings that it fixes, then run `solidtrace review fixed`, as `code-review/SKILL.md` › Report, then fix says.

- **To fix:** fix the issue, and run the tests that cover it. Commit one fix at a time, or the fixes of one file together.
- **Made, uncommitted:** run the tests that cover it. When a test fails, fix the test or the code, and say in the final reply what you changed in the person's fix. Commit the person's change, with a subject that says what it fixes, and the line `The person made this fix after their review.` in the body.
- **Made, in a commit:** do not change the commit. Record an update block with a `fix` event: the commit's full hash and its files.

Done when each finding of step H2 has a `fix` event or the person's decision, and the working tree is clean.

## Step 2: the sessions

The sessions are those of the earlier rounds and this one. In `$dir/sessions-used.json`, the `why` of a session of an earlier round is `in the record of round <N>`, with the first round that has it.

## Step 3: review what no review saw

The final review of `open-pr` saw the PR up to the last reviewed head (step 1). The commits after it, such as the person's fixes and the fixes of this round, get the clean-up and the reviews of step 3 here.

- **The range** is `<last reviewed head>..HEAD`. It takes the place of `<base>...HEAD` and of the diff in all of step 3, also in the skip rules and in the base of `deslop` and `no-comments`. When it changes no code (only docs, tests or test data), skip the clean-up and the reviews.
- `deslop` and `no-comments` do not undo a fix of the person. Where they want to change such a line, leave it, and say so in the final reply.
- Each block has `"trigger": "update-pr"` and `"stage": "pr"`. The `step` of each block is as in `open-pr`.
- **Deep review** runs only when the range has new work: a commit with no `Review-Findings` trailer. Find them with `git log --no-merges --format='%h %(trailers:key=Review-Findings,valueonly)' <range>`. A range of fixes only (each commit has a trailer) does not start a deep review, and gets no `deep-review` block. Else apply the skip rules of step 3.1, with the head of the range.
- Skip the acceptance check, unless a fix of this round changes the behavior of an acceptance criterion. Then check only those criteria.

## Step 4: the record and the push

- **The record.** As in `open-pr`, with the record writer too, but add `--round <N>` to `solidtrace review record start`.
- **The push.** Run `git push`, and wait for its result. When it fails, stop before step 7, and tell the person why. In local mode, skip the push.

## Step 6: write the PR

Write the body as `${CLAUDE_SKILL_DIR}/../open-pr/pr-body.md` says, from this round's record, for the PR as it is now. Where a fix of this round changes what a bullet of **What changed** says, write that bullet again. Keep the link to the Review record from the earlier body: each round has the same page.

Show the fixes after human review in two places:

- After the `Tickets:` line, or first when there is none: `Round <N>: <count> fixes after human review. See **Fixed after human review** in Verification.`
- In **Verification**, a group **Fixed after human review** before the table: one item for each finding of the human-review block of this round. Give what the person found, what the fix does, who made the fix (the person, or the agent at the person's request), and the short hash of its commit. The Review record has the human-review findings of earlier rounds.

Keep the link of an Artifact of the earlier body only when its file still shows how the PR works now. When the fixes of this round change what a file shows, remove its link, or replace it with the link of a new file. Upload only the files that prove the fixes of this round, not the files of the earlier links. An upload of the same file in the same Agent session gives its earlier link, and keeps the caption of its first upload: for a file that did not change, write its earlier link with its first caption, and for a new caption, upload a new file, for example a new screenshot. A failed upload gives no link: say why in the final reply.

End the body with the line `SolidTrace Review record · round <N>`.

## Step 7: change the PR body

Do not open a PR. Change the body of the open PR (Change the PR body).

## Step 8: final reply

Also give under **Proof**, one line for each issue: its id, whether it was made or to fix, and its commit. Give the files that you committed for the person, and each change that you made to a fix of the person. With no `link:` line, give the cause of the `no link:` line, as step 8 of `open-pr` says.

---
name: update-pr
description: After the person reviews this branch's open PR, fix the issues that they name, record each issue and its fix in the Review record, then run open-pr again on the open PR, to review the new commits, write the next round of the record and change the PR body so that it shows the fixes after human review. Use when the person typed it after their review of a PR that open-pr or autobuild-feature opened.
disable-model-invocation: true
---

# Update PR

The person reviewed the open PR of this branch. They fixed some issues themselves, and they can ask you to fix others. Fix the issues that are still open, record each issue as a finding of the person, and run `open-pr` again on the open PR. Each run is the next round of the PR's Review record, and replaces the earlier one.

Read `${CLAUDE_SKILL_DIR}/../open-pr/SKILL.md`, and follow its steps 1 to 8 with the changes below. Step N is a step of `open-pr`. Steps H1 to H3 run between steps 1 and 2. The unattended mode does not apply.

**The issues** are in the person's words: the arguments (`$ARGUMENTS`, without the word `local`), and their messages after the PR opened. An issue is **made** when the person says that it is fixed, in the working tree or in a commit, and **to fix** when they ask you to fix it. A comment on the PR is an issue only when the person names it. Do not reply to comments.

## Step 1: find the PR

In place of the checks for an open PR and for a clean working tree:

- Find the open PR (`${CLAUDE_SKILL_DIR}/../open-pr/platforms.md`). With none, stop and tell the person to run `/solidtrace:open-pr`. The base is the PR's base branch.
- When the PR body has the line `This change is in <n> PRs`, follow the section update-pr of `${CLAUDE_SKILL_DIR}/../open-pr/repositories.md` in each step.
- The round `<N>` of this run is one more than in the last `SolidTrace Review record · round N` line of the PR body, or 2 when it has none.
- **The last reviewed head** is the `head` of the last `security` block of the PR's sessions:

  ```bash
  solidtrace review sessions --base <base> --session ${CLAUDE_SESSION_ID} > "$dir/sessions0.json"
  solidtrace review digest $(jq -r '.sessions[] | select(.current or .strong or .links.branch_lines > 0) | "--session " + .id' "$dir/sessions0.json") > "$dir/digest0.json"
  jq -r '[.events[] | select(.kind == "findings" and .error == null) | .findings | select(.step == "security" and .head != null) | .head] | last // empty' "$dir/digest0.json"
  ```

  When it prints nothing, or a commit that is not an ancestor of HEAD, use `git merge-base <base> HEAD`, so that the reviews see the whole PR. Say so in the final reply.

## Step H1: match the changes to the issues

The changes are the uncommitted changes, and the commits of `<last reviewed head>..HEAD` with no `Review-Findings` trailer. Read their diffs, and match each one to the issue that it fixes.

- A **made** issue with no change is a **to fix** issue. Say so in the final reply.
- An uncommitted change that no issue names: list its files, and ask whether it belongs to the PR.
- A change with no reason in the person's words: ask why before you record it. Ask about all of them in one AskUserQuestion call, with one question for each change (at most 4 in a call). Name its files and what its diff does. The options are 2 or 3 reasons that you read from the diff, for example "The empty list showed no message", and "Not from my review". A reason makes it a **made** issue. A change that is not from the review stays in the PR, with no finding.

With no issue and no change, say so and stop.

## Step H2: record the issues

Record one block before any fix or commit, as `${CLAUDE_SKILL_DIR}/../code-review/findings.md` says, with `"skill": "update-pr"`, `"trigger": "person"`, `"stage": "pr"`, `"step": "round <N>"`, `"reviewers": []`, `"verifier": null`, `"confirmations": []`, `"dropped": []`, the last reviewed head as `base`, and HEAD as `head`. Each issue is one finding, numbered after the highest id in this session:

- `"reviewer": "human-review"`, and `found_by` `{"kind": "person", "name": "<git config user.name>", "self": true}`.
- `title`: the issue in one line. `scenario`: the person's words, at most 300 characters, then what the change does or must do.
- `kind` is `hard` when the person gives a repro or a failed test, else `judgement`. `severity` and `category` are as `code-review/reviewers.md` says.
- `events`: `found`, then a `triage` with `"decision": "fix"` and `"approved_by": "author"`.

When a **to fix** issue is not a problem in the code, or its fix breaks other behavior, show the person what you ran, and ask before you change code. Record the answer in an update block.

## Step H3: fix and commit

Commit and run `solidtrace review fixed` as `code-review/SKILL.md` › Report, then fix says.

- **To fix:** fix the issue, and run the tests that cover it. Make one commit for each issue, or for the issues of one file.
- **Made, uncommitted:** run the tests that cover it. When one fails, fix the test or the code, and say in the final reply what you changed. Commit it with the line `The person made this fix after their review.` in the message.
- **Made, in a commit:** leave the commit as it is. Record an update block with a `fix` event: its full hash and its files.

Done when each finding of step H2 has a `fix` event or the person's decision, and the working tree is clean.

## Step 2: the sessions

Use the sessions that step 1 selected from `$dir/sessions0.json`, and do not list them again. The `why` of an earlier one is `in the record of round <N>`, with the first round that has it.

## Step 3: review what no review saw

- **The range** is `<last reviewed head>..HEAD`. It takes the place of `<base>...HEAD` in all of step 3, also in the skip rules and as the base of the clean-up. When it changes only docs, tests or test data, skip the clean-up and the reviews.
- The clean-up does not undo a fix of the person. Leave such a line, and say so in the final reply.
- The blocks have `"trigger": "update-pr"`, `"stage": "pr"`, and the last reviewed head as `base`.
- **Deep review** runs only when a commit of the range has no `Review-Findings` trailer: `git log --no-merges --format='%h %(trailers:key=Review-Findings,valueonly)' <range>`. Else skip it, with no block.
- **Acceptance:** check only the criteria whose behavior a fix of this round changes.

## Step 4: the record and the push

Add `--round <N>` to `solidtrace review record start`. Push with `git push`.

## Step 6: write the PR

Write the body as `${CLAUDE_SKILL_DIR}/../open-pr/pr-body.md` says, for the PR as it is now, and end it with `SolidTrace Review record · round <N>`. Keep the link to the Review record: each round has the same page. Show the fixes after human review in two places:

- After the `Tickets:` line, or first when there is none: `Round <N>: <count> fixes after human review. See **Fixed after human review** in Verification.`
- In **Verification**, before the table, a group **Fixed after human review** with one item for each issue of this round: what the person found, what the fix does, who made it (the person, or the agent at the person's request), and the short hash of its commit.

Keep the link of an Artifact of the earlier body only when its file still shows how the PR works now. Else remove it, or link a new file. Upload only the files that prove the fixes of this round. The same file gives its earlier link with its first caption, so a new caption needs a new file.

## Step 7: change the PR body

Do not open a PR. Change the body of the open PR (Change the PR body).

## Step 8: final reply

Under **Proof**, also give one line for each issue: its id, whether it was made or to fix, and its commit. Name the files that you committed for the person, and each change that you made to their fix.

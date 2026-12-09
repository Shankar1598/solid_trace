# Run one final reviewer

`ha-review` and `security-review` each run one reviewer of the final stage on a range of commits. This file is the procedure of both. Each skill gives its own values: the reviewer, its `REVIEW.md` sections and the `step` of its block. `open-pr` runs both on the diff of the PR, and `update-pr` runs both on the commits that no review saw. So each commit of a PR gets the final review, also a commit that comes after the PR opens.

In `code-review/SKILL.md` and in the files that it names, `${CLAUDE_SKILL_DIR}` is not replaced when you read them: it means `${CLAUDE_SKILL_DIR}/../code-review`. Write the full path in each prompt that you give a subagent.

## The values

- **Range.** The skill that runs this one gives the range. When the person typed the skill, the range is in `$ARGUMENTS`: `<base>..<head>`, `<base>...<head>`, or only `<base>`, which is `<base>...HEAD`. With no range, find the remote's default branch (`git remote show origin`), run `git fetch origin <branch>`, and use `origin/<branch>...HEAD`. For `<base>...<head>`, the `base` of the block is `git merge-base <base> <head>`.
- **The block.** `skill` is the name of the skill (`ha-review` or `security-review`). The skill that runs this one gives `trigger`, `stage` and `step`. When the person typed the skill, they are `"trigger": "person"`, `"stage": "final"`, and the `step` that the skill gives.
- **Who asks the person.** When the person typed the skill, you ask (step 3). When the skill that runs this one says that it asks, stop after the block: report and decide, record the block, and do not ask and do not fix.
- **Unattended.** When the skill that runs this one is unattended, ask nothing and do not wait in step 3. Keep your decision on each `high` finding. Do not fix an `ask` finding: it stays open.

## 1. Pin the range

- **Commit first.** When files have uncommitted changes, commit them with explicit paths, as `code-review/SKILL.md` › Pin the step says.
- Run `git diff <range> --stat` and `git log <range> --oneline`. An empty diff ends the review here, with no block.

## 2. Review

Follow `${CLAUDE_SKILL_DIR}/../code-review/SKILL.md` from "Find the spec and the rules" to "Verify what you reject", with these changes:

- Run only the reviewer of the skill, with its line of `solidtrace review models`.
- Give the reviewer only the `REVIEW.md` sections of the skill. With no such section, the reviewer reviews with its section of `reviewers.md` only.
- The diff command is `git diff <range>`.

Then write the findings for the person and record the block, as `code-review/SKILL.md` › Report, then fix says, with the values of the block above. When the skill that runs this one asks the person, stop here.

## 3. Ask the person

In one message, list each `ask` finding, and each `high` finding with the decision `dispute`, `trivial` or `defer`, with your decision, and ask what to do with each. Wait for the answer. List the `high` findings that you fix in the same message, for the person to know, but do not wait for them. With nothing to ask, go on. When the answer changes a decision, put the new decision in an update block ([findings.md](findings.md), The update block).

## 4. Fix

Fix the findings with decision `fix` and the ones the person said to fix. Run the tests that cover them. Commit the fixes with explicit paths and the `Review-Findings` trailers, then run `solidtrace review fixed`, as `code-review/SKILL.md` › Report, then fix says.

Done when `solidtrace review fixed` has recorded a `fix` event for each finding that you fixed.

# Rare cases of a build

Read the section that a step of `SKILL.md` names, when its case occurs.

## Opus failed

Stop the build and ask for a person. Start no other agent and open no PR. Leave the branches and worktrees as they are.

- In a Run, run `solidtrace report --outcome needs-a-person --summary "<the ticket, what failed, what each agent tried>" --question "<what the person must look at or decide>"`.
- Outside a Run, say the same in your reply.

Continue only after the person answers.

## A contract test looks wrong

The implementer stopped and said why. Decide.

- **The test is right:** resume the implementer with your decision.
- **The test is wrong:**
  1. Resume the ticket's contract writer with your decision. It commits the fix on top of the contract commit, with the same trailer, and runs `ticket <id> contract` (see "The stages" in `SKILL.md`) for the fix commit and each changed command.
  2. Rebase the implementer's commits on the fix.
  3. Add the fix's SHA as a `contract` fact, and resume the implementer.

## The guard failed after the clean-up

Follow the fail rule of step 5.

- **A fail of the clean-up agent:** your `fail` record moves the ticket back to `build`. When the guard passes, `step.sh` records `guard` and the ticket is in `verify`: run `solidtrace ticket <id> verified`, then `solidtrace ticket <id> cleaned`.
- **A setup fault:** the ticket stays in `clean_up`. When the guard passes, run `solidtrace ticket <id> cleaned`.

## Merging the trunk

Do this after step 7, when `guard branch` passed, so that the clean-up does not read the trunk's changes. Do it in each repository where the trunk moved. `<trunk>` is the remote ref, such as `origin/main`.

1. Run `git fetch`, then add the fact: `step.sh "$run" add branch <repository> trunk <trunk>`.
2. On the feature branch, run `git merge --no-ff <trunk>`. Give a conflict to a fresh fixer, with the brief and the conflict. It commits the merge and never changes a contract test.
3. Run `step.sh "$run" guard branch`. It allows a merge of the trunk only, and checks what the merge changed beyond git's own merge. When it fails, follow the fail rule of step 5.
4. From here, use `git diff <trunk>...HEAD` as the diff command of the build, not `git diff <feature start> HEAD`.

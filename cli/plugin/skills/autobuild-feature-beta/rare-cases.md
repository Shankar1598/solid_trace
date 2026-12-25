# Rare cases of a build

## The approval in a Run

The person may read only the report, so give all of the criteria in it:

```bash
solidtrace report --outcome needs-a-person --summary "The build waits for the approval of its acceptance criteria" \
  --question "Do you approve these acceptance criteria? $(cat "$run/acceptance.md")"
```

After the answer, the Run can continue in a new checkout. When `$run` is gone, run `init` again. Then write the approved criteria in `$run/acceptance.md`, before step 3.

## Opus failed

Stop the build and ask for a person. Start no other agent and open no PR.

- Outside a Run, say in your reply which ticket stopped, what failed, what each agent tried, and what the person must look at or decide. Leave the branches and worktrees as they are.
- In a Run, save the work first, because the next Execution can start in a new checkout: run `step.sh "$run" save`. Then run `solidtrace report --outcome needs-a-person --summary "<the ticket, what failed, what each agent tried, and the branch of the save>" --question "<what the person must look at or decide>"`. When the save fails, give its output in the summary, and still report.

Continue only after the person answers. When `$run` is there, run `status`. When it is gone, run `step.sh restore <feature branch>` in the root of the repository, and not `init`, which makes an empty `$run`. It brings back `$run`, the branches, the ticket's worktree and the work that was not committed, and prints the next step. When it names a repository with no save, the work there is lost: tell the person, and build it again.

## A lost record

When a record printed `could not record`, run `solidtrace status`. Run `solidtrace ticket <id> <event>` again only when the stage did not move, because a second `fail` counts twice.

## A ticket with no contract

A ticket with no code to test, such as docs or a schema dump, gets no contract. After `open`, skip 5.1 and 5.2, and move the ticket to `build` in one Bash call: `step.sh "$run" add <ticket> . stage build; solidtrace ticket <ticket> red`. The guard then checks its commits and its paths only.

## Drop a ticket

Record the decision and the drop in one Bash call. The worktree of the ticket stays.

```bash
solidtrace review block <<'EOF' && step.sh "$run" drop <id>
{"version": 3, "decisions": [ ... ]}
EOF
```

## A contract test looks wrong

The implementer stopped and said why. Decide.

- **The test is right:** resume the implementer with your decision.
- **The test is wrong:**
  1. Resume the ticket's contract writer with your decision. Its file says how it commits the fix.
  2. Rebase the implementer's commits on the fix.
  3. Add the fix's SHA as a `contract` fact, and a changed command as a `test` fact. Then resume the implementer.

## The guard failed after the clean-up

Follow the fail rule of step 5. A fail of the clean-up agent moves the ticket back to `build`. When the guard passes, the ticket is in `verify`. Its verifier already passed, so run `verified`, then `guard` again.

## Merging the trunk

Do this after step 7, when `guard branch` passed, so that the clean-up does not read the trunk's changes. Do it in each repository where the trunk moved. `<trunk>` is the remote ref, such as `origin/main`.

1. Run `git fetch`, then add the fact: `step.sh "$run" add branch <repository> trunk <trunk>`. The diff command of each brief is then `git diff <trunk>...HEAD`.
2. On the feature branch, run `git merge --no-ff <trunk>`. Give a conflict to a fresh fixer, with the conflict in its prompt. It commits the merge and never changes a contract test.
3. Run `step.sh "$run" guard branch`. It allows a merge of the trunk only, and checks what the merge changed beyond git's own merge. When it fails, follow the fail rule of step 5.

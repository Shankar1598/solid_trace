# Rare cases of a build

Read the section that a step of `SKILL.md` names, when its case occurs.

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
- In a Run, save the work first, then run `solidtrace report --outcome needs-a-person --summary "<the ticket, what failed, what each agent tried, and the branch of the save>" --question "<what the person must look at or decide>"`.

Continue only after the person answers.

**Save the work.** The next Execution of the Run can start in a new checkout, and the factory pushes only the Run's own branch. Run this in the ticket's worktree. In steps 7 and 8, run it in the feature branch's checkout.

```bash
cp -R "$run" .solidtrace-unfinished && git add -f .solidtrace-unfinished
git add -A && git reset -q -- .claude/worktrees &&
  git commit -q --no-verify --allow-empty -m "Save the unfinished build [skip ci]" && {
  git push -q --no-verify --force origin "HEAD:refs/heads/<feature branch>-unfinished" || echo "NOT SAVED: the push failed"
  git reset -q HEAD^
}
rm -rf .solidtrace-unfinished
```

The checkout is then as it was. In a build of several repositories, run it in each repository that the ticket changes, and in the primary one, which has `$run`. Leave out the first line in the others. When a save fails, say so in the summary, and still report.

**Continue in a new checkout.** After the answer, when `$run` is gone, run this in the primary repository. It makes the ticket's worktree from the commit before the save, and puts back the work that was not committed and `$run`.

```bash
run=$(git rev-parse --path-format=absolute --git-common-dir)/solidtrace-autobuild/<feature branch>
git fetch -q origin "refs/heads/<feature branch>-unfinished" &&
  git worktree add -q -B "<feature branch>-<ticket>" ".claude/worktrees/<ticket>" FETCH_HEAD &&
  cd ".claude/worktrees/<ticket>" && git reset -q HEAD^ &&
  mkdir -p "${run%/*}" && mv .solidtrace-unfinished "$run"
```

- **The feature branch.** When it does not exist, make it at the ticket's `start` in `$run/steps.tsv`: `git branch "<feature branch>" <start>`. Do this in each repository, and check it out in the main checkout.
- **Each other repository**, in its folder of the ticket's worktree (for a submodule, first run `git submodule update --init`). Run the `git fetch`, then `git switch -C "<feature branch>-<ticket>" FETCH_HEAD && git reset -q HEAD^`.
- **A save of step 7 or 8** needs no worktree. In each repository, run the `git fetch`, then `git switch -C "<feature branch>" FETCH_HEAD && git reset -q HEAD^`. Then run the last line of the block in the primary repository.

Then run `step.sh "$run" status`, and continue at the next step that it gives.

**After the PR is open**, delete the save in each repository:

```bash
git push -q --no-verify origin --delete "<feature branch>-unfinished"
```

## A ticket with no contract

A ticket with no code to test, such as docs or a schema dump, gets no contract. After `open`, skip 5.1 and 5.2, and move the ticket to `build` in one Bash call: `step.sh "$run" add <ticket> . stage build; solidtrace ticket <ticket> red`. The guard then checks its commits and its paths only. The rest of step 5 stays the same.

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

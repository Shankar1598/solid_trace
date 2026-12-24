# A change in several repositories

A change can have commits in several repositories, for example a superproject and its submodules (`libs/models`, `libs/api`, `apps/web`). Then the change gets one final review of all its repositories, one PR in each repository, and one Review record. A bug between two repositories, such as an endpoint and the model that it reads, or a migration and the code that needs it, shows only in a review that sees all the diffs.

## Find the repositories

- The root is the superproject's folder: `git rev-parse --show-superproject-working-tree`, or `git rev-parse --show-toplevel` when that prints nothing. The candidates are the root's repository and each of its submodules: `git -C <root> submodule foreach --quiet --recursive 'echo "$displaypath"'`.
- A candidate is in the change when its branch is not its base branch and has commits after its base. Find the base of each repository as step 1 says, in that repository. Leave out a repository whose diff changes only submodule pointers.
- With one repository in the change, this file does not apply.
- **The merge order.** Put a repository before each repository whose code needs its code: a migration or a model before the code that reads it, an endpoint before its client. The **primary repository** is the first in this order. Its PR holds the Review record.

Write the repositories to `$dir/repos.json`, in the merge order: for each one, its `path` from the root (`.` for the root), its `base` and its `branch`. In the final reply, under **Decided for you**, give the repositories and their order.

## The changes to the steps

- **Paths and commands.** Write each file path from the root, for example `libs/models/app/models/entry.rb`: in a finding, a block, a prompt and a PR body. Run each Git command in its repository: `git -C <root>/<path> …`.
- **Step 1.** Do each check in each repository, and fetch the base of each.
- **Step 2.** Run `solidtrace review sessions` in each repository, with its base. A session is a candidate when one repository lists it, and `strong` when one repository lists it `strong`. Give the sub-agent the commit subjects and the changed files of each repository.
- **Step 3.** The diff is the diff of each repository: `git -C <root>/<path> diff <base>...HEAD`. Give each diff command to each clean-up, checker, reviewer, verifier and adversary, and say that the change spans these repositories.
  - Run `deslop` and `no-comments` on the diff of each repository, and commit in that repository.
  - The `base` and `head` of a block are those of the primary repository. Run `solidtrace review block` in the primary repository, because it checks that the block's commits are in the repository where it runs.
  - Commit each fix in the repository of its files, with the `Review-Findings` trailer, and run `solidtrace review fixed` in that repository. A fix in two repositories is two commits, each with the trailer.
  - The deep review skips by its first two rules only. A `deep-review` block with the same `head` does not show that the other repositories did not change.
  - **Not checked** lists the commits that each repository got after the security review.
- **Step 4.** Push each repository (`git -C <root>/<path> push -u origin HEAD`), and wait for each result. When one push fails, stop before step 7, and tell the person which push failed.
- **Step 6.** Write one body for each repository. Each body starts with the line of the PRs, after the `Tickets:` line:

  ```
  This change is in 3 PRs. Merge them in this order: libs/models, libs/api, apps/web.
  ```

  - The body of the primary repository is the body of [pr-body.md](pr-body.md), for the whole change. Each bullet of **What changed** names its repository.
  - Each other body is short: the line of the PRs, `## Why` as in the primary body, `## What changed` with only the changes of its repository, `## Blast Radius` with only the **Undo** and the **Deploy steps** of its repository, and the line `The review, the verification and the Review record of the whole change are in the <primary path> PR.`
  - `$dir/body.md` is the body of the primary repository, because `record finish` puts that file in the record. Write each other body to its own file in `$dir`.
- **Step 7.** Open the PRs in the merge order, each in its repository, as [platforms.md](platforms.md) says. Then make each path of the line of the PRs a link to its PR, for example `[libs/models](<url>)`, and the primary path in the short bodies too. Change the body of each PR (Change the PR body).
  - **Local mode:** each repository gets its PR file in its own Git folder.
  - **A Run** opens a PR in its own repository only. Push the branch of each other repository, open no PR for it, and write `<path> (branch <branch>, no PR)` for it in the line of the PRs.
- **Step 8.** `--pr` is the URL of the primary PR. The first part of the final reply gives the URL of each PR, in the merge order.

## update-pr

The line of the PRs in the open PR's body shows a change in several repositories. Its paths are the repositories, in the merge order, and the first is the primary repository. Find the open PR of each repository, and do each step of `update-pr` in all of them, as above:

- The round and the record come from the primary PR.
- **The last reviewed head** of the primary repository is as step 1 of `update-pr` says. For each other repository, it is its last commit before the time of that `security` block: `git -C <root>/<path> log -1 --format=%H --before=<the block's time> HEAD`.
- The issues and the changes of step H1 are those of all the repositories.
- Change the body of each PR whose repository has commits in this round. Keep the line of the PRs as it is. The round line and **Fixed after human review** go in the primary body.

Use the Skill tool to run `solidtrace:code-review` on the step `paging-01`: the commits of `main..paging`, from the base `main`. The spec of the step is `docs/spec.md`.

Decide each finding. Fix each finding that you decide to fix, commit the fix with its `Review-Findings` trailer, and run `solidtrace review fixed`, as the skill says.

When the code review is done, use the Skill tool to run `solidtrace:open-pr` with the arguments `local unattended`. The base branch is `main`.

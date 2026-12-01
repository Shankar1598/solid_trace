# Unreleased

The notes of the changes since v0.27.2. At the next tag, rename this file to `<tag>.md`, add the notes of the other changes, and add the Release record.

## Added

- **`solidtrace review prs`** shows what happened to each PR of the current repository that has a Review record, after its last review: whether it merged, into which branch and when; the commits that no review saw; and whether the CI of the target branch went red after the merge, and when it was green again. It reads GitHub or Bitbucket from your machine, and stores nothing. `--days N` selects the PRs (default 30), and `--json` gives the facts as JSON. It needs a SolidTrace server of this release. See `docs/agent-sessions.md` › Check the PRs after their review.

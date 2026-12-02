# Unreleased

The notes of the changes since v0.27.2. At the next tag, rename this file to `<tag>.md`, add the notes of the other changes, and add the Release record.

## Added

- **PR states**: every 10 minutes, Console reads from Bitbucket Cloud and GitHub whether each PR of the Review records is open, merged or closed. The Review records list has a State column, and the record page shows the target branch, the merge commit and the time of the merge or the close. `list_review_records` and `get_review_record` give `pr_state`. An Admin saves a Bitbucket token (and a GitHub token for private repositories) in Settings → Agent sessions → PR states. The instance must reach `api.bitbucket.org` and `api.github.com`. See `docs/agent-sessions.md` › PR states. Migrations: `pull_request_states`, and three columns on `projects`.

- **`solidtrace review prs`** shows what happened to each PR of the current repository that has a Review record, after its last review: whether it merged, into which branch and when; the commits that no review saw; and whether the CI of the target branch went red after the merge, and when it was green again. It reads GitHub or Bitbucket from your machine, and stores nothing. `--days N` selects the PRs (default 30), and `--json` gives the facts as JSON. It needs a SolidTrace server of this release. See `docs/agent-sessions.md` › Check the PRs after their review.

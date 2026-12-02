# Unreleased

The notes of the changes since v0.27.2. At the next tag, rename this file to `<tag>.md`, add the notes of the other changes, and add the Release record.

## Added

- **PR states**: every 10 minutes, Console reads from Bitbucket Cloud and GitHub whether each PR of the Review records is open, merged or closed, and the PR's commits that came after its last review, which no review saw. The Review records list has a State column, with **· N after review** when there are such commits. The record page shows the target branch, the merge commit and the time of the merge or the close, and under them each commit after the last review with its short hash, its time and its subject. It also says when the PR no longer has the reviewed head (a rebase or a force-push), or when the record has no reviewed head (a CLI before v0.27.2). `list_review_records` and `get_review_record` give `pr_state`, with `after_review`. An Admin saves a Bitbucket token (and a GitHub token for private repositories) in Settings → Agent sessions → PR states. The instance must reach `api.bitbucket.org` and `api.github.com`. See `docs/agent-sessions.md` › PR states. Migrations: `pull_request_states` with its `after_review` column, and three columns on `projects`.

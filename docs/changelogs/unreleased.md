# Unreleased

The notes of the changes since v0.27.2. At the next tag, rename this file to `<tag>.md`, add the notes of the other changes, and add the Release record.

## Added

- **PR states**: every 10 minutes, Console reads from Bitbucket Cloud and GitHub whether each PR of the Review records is open, merged or closed. The Review records list has a State column, and the record page shows the target branch, the merge commit and the time of the merge or the close. `list_review_records` and `get_review_record` give `pr_state`. An Admin saves a Bitbucket token (and a GitHub token for private repositories) in Settings → Agent sessions → PR states. The instance must reach `api.bitbucket.org` and `api.github.com`. See `docs/agent-sessions.md` › PR states. Migrations: `pull_request_states`, and three columns on `projects`.

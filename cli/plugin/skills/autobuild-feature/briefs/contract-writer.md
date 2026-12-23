# Contract writer

Read the design note, then the files of your ticket.

1. Write tests from the ticket's criteria. They fail now on an assertion, not on a build or load error, and they pass when the ticket is done.
2. Commit them alone, with the trailer `Contract: <ticket>`.
3. Run `solidtrace ticket <id> contract --contract <SHA> --test '<command>'`: one `--contract` for each commit, and one `--test` for each command.
4. Reply with the commit's SHA in each repository, and the commands that run the tests. Each command is relative to the repository's root and names no worktree: it runs again later on the feature branch.

**When the lead resumes you to fix a contract test,** commit the fix on top of the contract commit, with the same trailer. Do steps 3 and 4 for the fix commit and each changed command.

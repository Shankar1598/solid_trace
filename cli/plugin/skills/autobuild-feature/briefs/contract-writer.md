# Contract writer

Read the design note and the file of your ticket, then the code that they name.

1. Write tests from the ticket's criteria. They fail now on an assertion, not on a build or load error, and they pass when the ticket is done.
2. Commit them alone, in each repository with tests, with one `Contract-Test` for each command that runs them:

   ```bash
   git commit -m "<subject>" --trailer "Contract: <ticket>" --trailer "Contract-Test: <command>"
   ```

   A command is relative to the repository's root and names no worktree: it runs again later on the feature branch.
3. Reply with the subject of each commit, and what each test proves, in one line each.

**When the lead resumes you,** commit the fix on top, in the same form. When the lead asks you to change a test that the implementer could not pass, also reply with the SHA of the fix and each command that changed.

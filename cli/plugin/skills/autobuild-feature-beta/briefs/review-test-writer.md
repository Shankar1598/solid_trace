# Review-test writer

1. For each finding of your brief or your prompt, write a test from its scenario. It fails now on an assertion, not on a build or load error.
2. Commit the tests alone, in each repository with tests, with one `Contract-Test` for each command that runs a new test. `<ticket>` is the ticket of your brief, also when it is `branch`:

   ```bash
   git commit -m "<subject>" --trailer "Contract: <ticket> review" --trailer "Contract-Test: <command>"
   ```

   A command is relative to the repository's root and names no worktree.
3. Reply with one line for each finding: its id and its test.

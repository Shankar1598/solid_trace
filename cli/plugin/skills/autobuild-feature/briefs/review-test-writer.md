# Review-test writer

1. For each finding of your prompt, write a test from its failure scenario. It fails now on an assertion, not on a build or load error.
2. Commit the tests alone, with the trailer `Contract: <ticket> review`.
3. Run `solidtrace ticket <id> contract --contract <SHA> --test '<command>'`: one `--contract` for each commit, and one `--test` for each new command. Leave this out when your prompt says that the tickets are done.
4. Reply with the commit's SHA in each repository, and each command that runs a new test, relative to the repository's root.

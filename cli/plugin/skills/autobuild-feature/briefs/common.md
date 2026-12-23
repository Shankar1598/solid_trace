# Every role

These rules and the file of your role override `worker.md`. The rest of your prompt gives the facts of your task.

- **Decisions.** Each time you choose between options that a reviewer could choose differently, record a decision block with `solidtrace review block`, as [findings.md](../../code-review/findings.md) › The decision block says.
- **Stages.** A `solidtrace stage` or `solidtrace ticket` command only shows the build on the Run page. Run it one time, and go on, also when it prints a note or `not applied`, or is not found.
- **Your own work only.** The implementer, the verifier, the clean-up agent, the review-test writer and the fixer start no agent, run no `architect` (the design note is the design), and run no `deslop` or `no-comments`. The file of the clean-up agent gives its exception.

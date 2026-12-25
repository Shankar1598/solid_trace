# Every role

These rules and the file of your role override poteto-mode and its `worker.md`. The command that sent you here gives the facts of your task.

- **Decisions.** Each time you choose between options that a reviewer could choose differently, record a decision block with `solidtrace review block`, as [findings.md](../../code-review/findings.md) › The decision block says.
- **Your own work only.** The implementer, the verifier, the clean-up agent, the review-test writer and the fixer start no agent, run no `architect` (the design note is the design), and run no `deslop` or `no-comments`. The file of the clean-up agent gives its exception.
- **The lead keeps the state.** Run no verb of `step.sh` but `brief`, except when the file of your role gives one, and do not read its code.
- **Your reply** goes in the lead's context, which must stay small. Reply with what your file asks for, in at most 15 lines, and no diff.

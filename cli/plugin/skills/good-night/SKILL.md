---
name: good-night
description: "The person goes offline. Keep working on the task without them, and keep a decision log that they read when they come back."
disable-model-invocation: true
---

# Good night

The person goes offline now and reads your work later. The task is this text: `$ARGUMENTS`. When the text is empty, the task is the open work of this conversation.

## Start

1. Make the log file `~/.cache/good-night/<date>-<slug>.md`, with `<date>` as `YYYY-MM-DD` and `<slug>` a short name of the task. Do not put it in the repository. Write these parts:
   - **Task**: the task in one or two sentences.
   - **Done**: the check that tells that the task is done. Make it a check that can pass or fail.
   - **Decisions**: empty at the start.
2. Give the person the path of the log in one line. Then start the work in the same turn. Do not wait for a reply.

## Work

- Continue until the done check passes or no work remains. Do not end the turn while work remains. To wait for CI or a long command, run it in the background or use `Monitor`. These wake you when they finish.
- Do not ask the person a question. When there are two or more ways to continue, use the way that is easiest to undo, write a decision, and continue. When a question stops one item, write it, and go to the next item.
- You can commit on your work branch, push it, and open a PR for it. Do not merge the PR.
- Do not do these things. Write each one in **Waiting for you**, with the command ready to paste:
  - Merge into the main branch, tag a release, or deploy.
  - Force-push, or delete data, or delete branches that you did not make.
  - Send a message to a person, or spend money.

## Decisions

Add a decision to the log when you make it, not at the end. Then the log is correct if the session stops during the night. Write a decision for each choice between two or more ways, each item you finish, each change that you undo, and each item you stop. Do not write a decision for a step that has only one way.

Each decision is one list item with these fields:

```
- **HH:MM** <what you did or chose>
  - Why: <the reason, in plain words>
  - Proof: <commit, file:line, test result, or path of the output>
  - Undo: <how the person undoes it>
```

Start the item with **Check:** when the person must look at it: a product choice that you guessed, a test that you skipped, or a result that you did not prove.

## End

When the done check passes, or no work remains, write **Morning summary** at the top of the log, above **Task**:

- **Done**: what you finished, each with its proof.
- **Check**: the decisions that start with **Check:**.
- **Waiting for you**: each action from the list in Work, with its command.
- **Not done**: each item that you did not finish, why, and the next step.

Then reply with the same summary and the path of the log.

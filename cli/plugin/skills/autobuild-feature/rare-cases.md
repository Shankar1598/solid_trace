# Rare cases of a build

Read the section that a step of `SKILL.md` names, when its case occurs.

## Opus failed

Stop the build and ask for a person. Start no other agent and open no PR. Leave the branches and worktrees as they are.

- In a Run, run `solidtrace report --outcome needs-a-person --summary "<the ticket, what failed, what each agent tried>" --question "<what the person must look at or decide>"`.
- Outside a Run, say the same in your reply.

Continue only after the person answers.

## A contract test looks wrong

The implementer stopped and said why. Decide.

- **The test is right:** resume the implementer with your decision.
- **The test is wrong:**
  1. Resume the ticket's contract writer with your decision. It commits the fix on top of the contract commit, with the same trailer, and runs `ticket <id> contract` (see "The stages" in `SKILL.md`) for the fix commit and each changed command.
  2. Rebase the implementer's commits on the fix.
  3. Add the fix's SHA as a `contract` fact, and resume the implementer.

## The guard failed after the clean-up

`step.sh` recorded `fail`, and the ticket is in `build` again. Follow the fail rule of step 5. When the guard passes, `step.sh` records `guard` and the ticket is in `verify`: run `solidtrace ticket <id> verified`, then `solidtrace ticket <id> cleaned`.

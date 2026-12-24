---
name: code-review
description: Review one step of a feature with focused reviewers (bugs and spec, tests, code quality), have a verifier check each finding you reject, and record every decision in a solidtrace-findings block. Use after each step of a build, and when the person asks for a code review.
---

# Code review

One step is the change since the last review in this session, or since the point the person names. You coordinate the review in this session: spawn the reviewers, decide each finding, send the findings you reject to a verifier, and write the block. The block is data that the team analyses later, so it records each decision at the time you make it.

Security, high availability and infrastructure are not reviewed here. The skills `security-review` and `ha-review` review them. `open-pr` runs both on the final diff, and `update-pr` runs both on each commit after it.

## 1. Pin the step

- **Commit first.** When the step's files have uncommitted changes, commit them with explicit paths. Then `head` names exactly the code that was reviewed.
- **Base**: the commit that the person names. Else the `head` of the last `solidtrace-findings` block in this session. Else the commit where the step began, when you built the step. Else ask the person, and suggest the merge base with the base branch.
- Run `git diff <base>..HEAD --stat` and `git log <base>..HEAD --oneline`. The diff is `git diff <base>..HEAD`. An empty diff ends the review here.
- **Step**: a short name for the step, such as the ticket or the part (`otlp-03`).
- **Several repositories.** When the step has commits in several repositories, for example submodules, it is still one step: give each repository's diff to each reviewer and verifier, and record one block, in the primary repository, as `${CLAUDE_SKILL_DIR}/../open-pr/repositories.md` says for step 3.

Done when you hold the base, `git rev-parse HEAD`, the diff command, the changed files and the step name.

## 2. Find the spec and the rules

- **Spec**: the ticket or issue that the step builds, from the person's words, the commit messages or the repository's issue tracker. Read its full text. With none, the bugs reviewer reviews without one.
- **Rules**: the `##` sections of `REVIEW.md` at the repository root, when it exists. Also the coding standards file that `CLAUDE.md` or `AGENTS.md` names. Give each section to a reviewer by its heading:
  - Tests goes to `tests`.
  - Coding standards and comments go to `code-quality`.
  - Security, High availability and Infrastructure are for the final stage. Do not use them here.
  - Every other section goes to `bugs-and-spec`.

Done when you hold the spec's text (or know there is none) and each rule section has its reviewer.

## 3. Run the reviewers

Spawn these in one message, so they run at the same time:

| Reviewer | Runs when |
|---|---|
| `bugs-and-spec` | always |
| `tests` | the step changes code or tests |
| `code-quality` | the step changes code |

Run `solidtrace review models` one time. Pass each reviewer the `model` and `effort` of its line, as [models.md](models.md) says.

Make a folder for this run's findings: `dir=$(mktemp -d)`. Each prompt gives the diff command, the commit list, the changed files, the rule sections mapped to that reviewer, and this line: "Read `${CLAUDE_SKILL_DIR}/reviewers.md`, follow its contract and the section for `<reviewer>`. Write your findings to `<dir>/<reviewer>.json`." Add the spec's full text for `bugs-and-spec`.

Done when every reviewer has returned. Then read what they found, one time: `solidtrace review findings "$dir"/*.json`. When it refuses a file, resume its reviewer with the problem. When the CLI does not know the command (`give digest, sessions, …`), it is older than this plugin: update it, as [findings.md](findings.md) says. When you cannot, read the files themselves, and write the whole block.

## 4. Decide each finding

Each finding has a source, its reviewer and its number, such as `tests:2`. Give it an id, `F1`, `F2` and on, after the highest id of the earlier blocks in this session. When a finding has the same root cause as an earlier one, keep the earlier id and add a `refound` event.

Give each finding one decision, with a one-line `why` for every decision but `fix`:

- `fix`: it is real, and you fix it in this step.
- `dispute`: it is not a real problem.
- `trivial`: it is real, and too small to fix.
- `defer`: it is real, and it belongs to a later step or ticket.
- `ask`: only the person can decide.

Done when every finding has one decision. A decision that changes later goes in an update block ([findings.md](findings.md), The update block).

## 5. Verify what you reject

Send every `dispute` and `trivial` finding to a verifier. Pass each verifier the `model` and `effort` of the `verifier` line of `solidtrace review models`, as [models.md](models.md) says. Spawn one verifier for up to 10 findings, and one more for each 10 above that, all in one message. Each prompt gives the diff command, the command `solidtrace review findings <the reviewers' files>`, the source, the id, your decision and your `why` of each finding to check, the spec's text, and this line: "Read `${CLAUDE_SKILL_DIR}/reviewers.md` and follow the section for the verifier."

When the verifier pushes back, decide again: `fix` or `ask`. Do not dispute a finding that the verifier pushed back on.

Done when every `dispute` and `trivial` finding has a verdict.

## 6. Report, then fix

Write the findings for the person, one section per reviewer, most severe first: the id, the file and line, the scenario, your decision and the verifier's verdict. Then the confirmations that the reviewers ask the developer for.

Record the block with `solidtrace review block "$dir"/*.json`, as [findings.md](findings.md) says. You write only the ids, the sources and the decisions: the command takes the rest from the reviewers' files. Do not write the JSON in your reply. Then fix the findings with decision `fix`, unless the person asked for a report only.

Commit the fixes with explicit paths. End the commit message with one trailer line for each run whose findings it fixes, before the other trailers:

```
Review-Findings: run 1: F2, F5, F12
```

`run` and the ids are those of the block. Then run `solidtrace review fixed`, which records the update block of HEAD from its trailers. Record a decision that changed with `solidtrace review block`.

Done when `solidtrace review fixed` has recorded a `fix` event for each finding with decision `fix`.

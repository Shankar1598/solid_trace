# code-review skill

`/solidtrace:code-review` reviews one step with focused reviewers (bugs-and-spec, tests, code-quality), sends the findings that it rejects to a verifier, records a block with `review block`, fixes, and records the fix with `review fixed`. Its block must give the true base and head, the model and effort that each reviewer ran at, and each dropped finding.

## Sub-features

- `A1`: each accepted block has full hashes of fixture commits for base, head and each fix commit, and base is an ancestor of head; `review fixed` ran and passed.
- `A2`: each reviewer's and the verifier's effort and model equal its subagent transcript; `tests = "inherit"` gives the lead's model and `$CLAUDE_EFFORT` (T5); `code-quality = "sonnet low"` gives `sonnet low`; `bugs-and-spec` has no line and runs at the lead's effort or `high`, the higher (D4).
- `B2`: the block is version 3, with `dropped` as a list.
- `B1`, `B4`: the record of the session gives each block run its base, head, plugin and cost (see [open-pr-record.md](open-pr-record.md)).

## How to get to it (user POV)

- A developer types `/solidtrace:code-review` after a step, or an agent runs it with the Skill tool.

## Driving it with verify-review

- `"$VR" run --scenario code-review --label <pr>` as a background command. It takes about 5 to 15 minutes.
- Pass for A1: `A1-cli` and `A1` `PASS`, and an `INFO A1` line for a `fixed` call with exit 0.
- Pass for A2: `A2-cli` and `A2` `PASS`; the `INFO A2` lines show `tests` at the lead's effort (`medium`), `code-quality` and `verifier` at `sonnet low`, and `bugs-and-spec` at `high` (the lead is at `medium`).
- Pass for B2 (this skill's part): `B2` `PASS`.
- Proof: `results.txt`, the transcripts in `evidence/claude/projects/`, and `fixture.bundle` (`git clone` it and `git log --format='%H %s%n%(trailers)'` shows the fix commit and its `Review-Findings` trailer).

## Gotchas

- The reviewers find the two seeds almost always, so the run fixes and calls `review fixed`. When a run finds nothing, `A1` fails with "no review fixed call": look at the lead's text in `claude-stream.jsonl`.
- A refused block is part of the user path: the `INFO A1` line shows the refusal, and the next call shows what the agent did after it (the plan's open question for A1).
- `A2` gives `N/A` for a reviewer that no Agent call before the block names (in the prompt's "the section for `<name>`", or in the description).
- The lead can record the code-review block after the open-pr blocks (baseline of 2026-12-01: its first `review block` shared a command with a `review fixed` that failed, so the call failed and the block was lost). Then the B4 span of that block starts at the block before it, and is short.

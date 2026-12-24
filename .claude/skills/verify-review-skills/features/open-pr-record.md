# open-pr record

`/solidtrace:open-pr local` runs the final review, makes the digest of the Agent session, has the record-writer write the notes, and writes the Review record with `solidtrace review record finish --pr` to the folder of the Agent session. Group B adds fields to each run of the record (`base`, `head`, `plugin`, `dropped`, `cost`) and to the record (`notes_by`).

## Sub-features

- `B1`: each run from a block has `base` and `head` (copied when they are full hashes, else null, T7) and `plugin` (the version in the skill line before the block, T6).
- `B2-record`: each run from a block has the block's `dropped` list (null for a version 2 block).
- `B4`: each run from a block has `cost` `{seconds, input_tokens, output_tokens, cache_read_tokens, cache_creation_tokens}`, equal to the span sum of this check.
- `B3`: the record has `notes_by` `{model, effort, plugin}`, as the record-writer ran; `--notes-by` on `review record` needs `--notes` (a record with no notes has `notes_by: null`). `plugin` is the version of the latest versioned solidtrace skill load in the digest, of any skill (B1's rule). It is null only when the digest has no such load, as with `--plugin-dir cli/plugin`.
- `copy`: each skill line names the plugin copy.

## How to get to it (user POV)

- A developer types `/solidtrace:open-pr` (or `local` to write the PR to a file). The record shows in Console when the capture uploads it (see `verify-solidtrace`, `features/review-records.md`).

## Driving it with verify-review

- `"$VR" run --label <pr>` (the default scenario `open-pr`) as a background command. It takes about 15 to 30 minutes.
- Pass for B1: `B1` `PASS` (plugin equals the copy's version in `meta.json`).
- Pass for B4: `B4` `PASS`. The detail of a `FAIL` gives both sums for each field.
- Pass for B3: `B3-cli` and `B3` `PASS`.
- End-to-end (before the release): every line but `INFO` is `PASS`.
- Proof: `evidence/record-final.json` (the record that `open-pr` wrote), `record0.json` and `digest.json` (the CLI on the same transcripts), and `results.txt`.
- Optional live check of B1 in Console: start `verify-solidtrace`, sign the run's CLI in to that stack, and send `record-final.json` with `review final` and a capture, as `verify-solidtrace/features/review-records.md` says. Then read it with `get_review_record`. This skill does not do it.

## Gotchas

- `review digest` runs on the copies in `evidence/claude/` (`CLAUDE_CONFIG_DIR` points there), so `check --run` gives the same result after cleanup.
- The `B4` span: it starts at the latest of a review skill start (a Skill call or a typed command whose name matches the digest's default review pattern), a solidtrace skill line, a read of a solidtrace skill's `SKILL.md` (open-pr reads `deep-review/SKILL.md` so), and the writer's accepted block before it (a run or an update block), in the block's transcript; it ends at the result line of the block's call. A read of `SKILL.md` is a Read call whose `file_path` is `…/solidtrace/<version>/skills/…/SKILL.md`, or a Bash call whose text has a `…/solidtrace/<version>/skills` path and names `SKILL.md`, at the time of the call's assistant line. The Bash rule takes the two forms that the Sonnet leads wrote on 2026-12-01: `cd <skills>; cat deep-review/SKILL.md` and `P=<skills>; cat $P/deep-review/SKILL.md`. A read of `findings.md`, `models.md`, `record.md` or another file does not start a span: a lead often reads one just before it records a block. (B1's plugin rule is wider: any file under the skills folder gives the version.) It counts the assistant lines of that transcript with start <= timestamp <= end, and all lines of each subagent transcript whose first line is in the span, each `message.id` once. Settle a different reading with the plan's owner before you change it.
- When two blocks come from one call, the second block's span is empty (cost 0), and the first block gets the tokens of both reviews.
- `open-pr` in local mode writes the PR to a file in the fixture and skips the push. `unattended` makes it decide each question itself.

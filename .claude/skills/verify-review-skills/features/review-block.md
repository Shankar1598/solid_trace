# solidtrace review block

`solidtrace review block` checks one solidtrace-findings block and prints it, so that the digest reads it from the transcript. Groups A and B make it refuse values that are wrong at the source: a commit value that is not a commit of the repository (A1), an effort that is not a level or a model that is not an alias (A2), and a `dropped` that does not match the block version (B2).

## Sub-features

- `A1-cli`: base, head, `covered by <x>` and each fix commit must name a commit of the repository, and the printed block has its full hash; base must be an ancestor of head; outside a repository the command exits 1.
- `A2-cli`: effort is one of `low`, `medium`, `high`, `xhigh`, `max`; model is one of `opus`, `sonnet`, `haiku`, `fable`.
- `B2-cli`: version 3 has `dropped` as a list of `{reviewer, title, why}`; version 2 keeps the counts.

## How to get to it (user POV)

- A review skill runs `solidtrace review block <the reviewers' files> <<'EOF' … EOF`, with its decisions in a heredoc, or with the whole block and no file. A refusal is exit 1 with one line for each problem on stderr.

## Driving it with verify-review

- Every `"$VR" run` sends the cases first, in the fixture, with the checkout's CLI. Pass: `A1-cli`, `A2-cli` and `B2-cli` are `PASS`, and each case line under them starts with `ok`.
- A refusal of a commit: read the case line (`base padded with zeros: exit 1 … <the line of stderr>`).
- Proof: `evidence/cli-cases.json` and `results.txt`.

## Gotchas

- `.scratch/review-data-audit/experiments/h3-block.sh` runs its control in an empty folder. After A1, its control exits 1, as the plan wants for a folder with no repository. Use `A1-cli` of this skill, which runs the control in the fixture.
- The cases run outside Claude Code, so they redirect the output. In an Agent session, never pipe or redirect `review block` or `review fixed`: the digest reads the block from the tool result.

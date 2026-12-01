# Review skills verification map

This folder is the maintained source for the verification of the review skills and the Review record fields that they write. Read this index before you run a check. Then use the feature file that matches your change. The words are the words of `GLOSSARY.md`: Agent session, Review record, Captured repository.

## Baseline preconditions

- `"$VR" doctor` has no `FAIL` line. `$VR` is `.claude/skills/verify-review-skills/bin/verify-review` in the checkout under test, or in any checkout with `--checkout <dir>`.
- The installed solidtrace plugin is on (for F4). `run` turns it off for its own session.
- No other headless run of this skill is in progress (`"$VR" list`).
- The fixture comes from `fixture/` for each run: `main` with `pager.py`, `test_pager.py`, `README.md` and `.solidtrace/review.toml`; `paging` with `page()`, its test and `docs/spec.md`. The two seeds: `page()` keeps `id <= before`, so each later page shows the last record of the page before it again; and `limit < 1` gives `IndexError`, not `ValueError`.

## Driving conventions

- Drive a skill only with `"$VR" run --scenario <scenario>`. Never run `claude -p` in the checkout, and never run a review skill on the checkout itself to verify.
- Run one `run` or `contract` at a time.
- Run `run` as a background command, and follow `<run>/evidence/claude-stream.jsonl`.
- Use the commands as written. Keep the flags as they are.
- When a check is wrong, change `bin/verify-review` and run `"$VR" check --run <id>` on the kept evidence. Do not start a new headless run for it.

## Proof and skip reporting

- A proof is `results.txt` of a run of the PR's checkout, with the PR's lines `PASS`, and the `run` line `PASS`.
- Give the run id, the scenario, the checkout and its HEAD (from `meta.json`), and the lines.
- A line that is `N/A` is not verified. Say why (the line says it), and what run would cover it.
- Do not report a line of the `code-review` scenario as a proof of `open-pr`.

## Feature entry contract

Each feature file starts with an H1 title and one paragraph about the behavior that a developer sees. Then it has exactly four H2 sections, in this order: `Sub-features`, `How to get to it (user POV)`, `Driving it with verify-review`, `Gotchas`.

## Features

| Feature | File | Plan |
|---|---|---|
| Claude Code contract | [claude-code-contract.md](claude-code-contract.md) | P0, F1 to F6 |
| `solidtrace review block` | [review-block.md](review-block.md) | A1, A2, B2 (the CLI) |
| code-review skill | [code-review.md](code-review.md) | A1, A2, B2, B1, B4 |
| deep-review skill | [deep-review.md](deep-review.md) | B2 (adversary drops) |
| open-pr record | [open-pr-record.md](open-pr-record.md) | B1, B3, B4, end-to-end |

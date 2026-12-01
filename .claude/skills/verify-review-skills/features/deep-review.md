# deep-review skill

`/solidtrace:deep-review` spawns adversaries (each in its own worktree) that try to break the branch. The lead keeps only the findings that fail again in its own run. B2 makes the block list each finding that an adversary or the lead dropped, with its reason.

## Sub-features

- `B2`: the block is version 3; `dropped` lists `{reviewer, title, why}`, with each adversary finding that did not fail in the lead's run.
- `A2`: the adversaries (`adversary-1`, `adversary-2`) run at the `deep-review` role of `.solidtrace/review.toml` (`sonnet medium` in the fixture), as their transcripts say.

## How to get to it (user POV)

- A developer types `/solidtrace:deep-review`. The skill has `disable-model-invocation: true`, so the Skill tool cannot start it. `open-pr` reads its `SKILL.md` and follows it.

## Driving it with verify-review

- `"$VR" run --scenario deep-review --label <pr>`: the typed command. Or `--scenario open-pr`, which runs it in its final stage.
- Pass: `B2` and `B2-record` `PASS`, and `A2` `PASS` with an `INFO A2` line for each adversary.
- The plan's count check (the number of dropped items equals what the adversary reports say they dropped) is not automatic: read each adversary's last assistant text in `evidence/claude/projects/*/<session>/subagents/` and compare it with the block's `dropped`.

## Gotchas

- The adversaries run with `isolation: "worktree"` in the fixture, so their worktrees are under `work/fixture/.claude/worktrees/`. Their transcripts are in the lead's `<session>/subagents/` folder, as the other subagents' are (measured on 2.1.326: one project folder for the run). `cleanup` deletes every project folder whose name starts with the fixture's slug, in case a later version makes more.
- In the baseline of 2026-12-01, the lead recorded the deep-review block and the ha-and-infrastructure block in one `review block` call. See the B4 gotcha in [open-pr-record.md](open-pr-record.md).
- When the code review fixed both seeds first, the adversaries can find nothing. An empty `findings` with a `dropped` list is still a valid proof of B2.

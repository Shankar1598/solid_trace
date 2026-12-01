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

- The adversaries run with `isolation: "worktree"` in the fixture, so their worktrees are under `work/fixture/.claude/worktrees/`, and Claude Code can make more project folders whose names start with the fixture's slug. `cleanup` deletes them all.
- When the code review fixed both seeds first, the adversaries can find nothing. An empty `findings` with a `dropped` list is still a valid proof of B2.

# Claude Code contract

The Review record takes its values from what Claude Code writes: the effort in a shell and in a transcript, the model, the skill line with the plugin version, and the token counts. A Claude Code update can change any of them. The contract check runs the real `claude -p` and checks each fact F1 to F6 of the plan.

## Sub-features

- `F1`: `CLAUDE_EFFORT` in the lead's shell equals `--effort` and the lead's transcript `effort`; in a subagent's shell it is the effort that its Agent call passed.
- `F2`: each assistant line of the subagent transcript has the effort that its Agent call passed.
- `F3`: each assistant line of each transcript has `effort`, `requestedModel` and `version`; subagent lines have their `agentId`; each Agent call has `<session>/subagents/agent-<id>.jsonl`.
- `F4`: the line `Base directory for this skill: …/plugins/cache/<marketplace>/solidtrace/<installed version>/skills/<skill>`.
- `F5` (INFO): the effort of a Sonnet subagent with no effort. It depends on how the lead runs: on 2026-12-01 (2.1.326) it took the lead's effort under a `claude -p` lead (`xhigh` and `medium`), and ran at `medium` under an interactive `xhigh` session. No code depends on it, because A2 refuses `default`.
- `F6`: each assistant line has the 4 usage counts and a timestamp; all lines of one `message.id` repeat the same usage.
- `time`: the check takes less than 60 s.
- `self-test`: the check fails when a fact breaks.

## How to get to it (user POV)

- A developer or the release checklist runs `"$VR" contract` on the dev box, after a Claude Code update and before a release.
- The Go unit tests use the 3 lines that it saves (`--save-lines PATH`, or `evidence/contract-lines.jsonl`).

## Driving it with verify-review

- `"$VR" contract`. Pass: exit 0, `F1`, `F2`, `F3`, `F4`, `F6` and `time` are `PASS`. Example: 9.6 s on 2.1.326.
- `"$VR" contract --self-test`. Pass: exit 0, with both `self-test` lines `PASS`: the fake with effort passes, the fake with no effort exits 1 with `F3` `FAIL`.
- By hand: `PATH="$(dirname "$VR")/fake:$PATH" FAKE_CLAUDE_EFFORT=drop "$VR" contract`. Pass: `FAIL  F3  main …: no effort`.
- Proof: `evidence/results.txt` and `evidence/contract-lines.jsonl` of the run.

## Gotchas

- F4 is `N/A` when the solidtrace plugin is not installed and on.
- F6 is `N/A` when no message has two lines. The prompt asks for two Agent calls in one message, so this is rare: run it again.
- The saved lines hold no user name: the check changes the repository path to `/work/repo` and the home folder to `/home/user`. Read them before you commit them.
- The run's `api-request-blob` lines hold the system prompt, with the user's email. They stay in the local evidence only. Never commit a whole transcript.

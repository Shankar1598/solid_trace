---
name: verify-review-skills
description: Run the review skills of a SolidTrace checkout (code-review, deep-review, open-pr in local mode) headless, with the real Claude Code, the checkout's own `solidtrace` CLI and a copy of its plugin, on a throwaway fixture repository. Then check the Review record fields of groups A and B (base and head, effort and model, plugin version, dropped findings, notes_by, cost of each run) and the Claude Code facts F1 to F6 that they come from. Use it before you call a change to `cli/review/`, `cli/command/review_*.go` or `cli/plugin/skills/{code-review,deep-review,open-pr,update-pr}/` done, after a Claude Code update, and before a release.
---

# Verify the review skills

The surface is the review skills as a developer runs them in Claude Code: `/solidtrace:code-review`, `/solidtrace:deep-review` and `/solidtrace:open-pr local`. They call the CLI (`solidtrace review block`, `review fixed`, `review digest`, `review record`, `review final`), and the CLI reads the Claude Code transcripts. So a proof needs the real Claude Code. Unit tests and the isolated stack of `verify-solidtrace` do not run it.

The plan that these checks come from is `.scratch/review-record-fields/plan.md`: the facts F1 to F6, the technical calls T1 to T11, and the "Live" box of each PR (A1, A2, B1, B2, B3, B4).

All commands use `bin/verify-review` in this skill folder:

```bash
VR="$(git rev-parse --show-toplevel)/.claude/skills/verify-review-skills/bin/verify-review"
```

## Isolation: read this first

- **One headless run at a time on this box** (4 CPUs, 16 GB). `contract` and `run` take a lock (`~/.cache/solid-trace/verify-review/headless.lock`) and refuse to start while another holds it. Do not start a second run in another way.
- **Each run has its own fixture**, outside the checkout and outside `/tmp`: `~/.cache/solid-trace/verify-review/runs/<id>/work/fixture`. A fixture is a new git repository with no remote, so it is not a Captured repository. The run's CLI gets an empty `SOLIDTRACE_CONFIG_DIR`, so it is not signed in, and `solidtrace capture` (from the copy's hooks) uploads nothing.
- **The child `claude` gets none of the `CLAUDE*` variables of the session that starts it.** If it got `CLAUDE_CODE_SESSION_ID`, `review record finish --pr` would write the record into the folder of the wrong Agent session.
- **The installed solidtrace plugin is turned off for the run's session only**, with `--settings '{"enabledPlugins":{"solidtrace@<marketplace>":false}}'`. Never run `claude plugin disable` or edit `~/.claude/settings.json` for this: that changes every session of the user. `CLAUDE_CONFIG_DIR` does not isolate project settings, so the run's cwd is the fixture, not the checkout.
- **`--permission-mode bypassPermissions` is only for the fixture.** The run's cwd is the fixture, and the prompt tells the agent not to push.
- The run's transcripts go to the real `~/.claude/projects/<slug of the fixture>*/`, because the run uses the user's Claude Code sign-in. `cleanup` deletes only the folders whose name starts with the slug of this run's fixture.

## Launch

There is no server. A check is one headless `claude -p` session.

**P0, the contract check** (the user runs it by hand for now; D1 can move it to CI later):

```bash
"$VR" contract                    # real claude; less than 60 s; exit 0 when F1 to F6 hold
"$VR" contract --self-test        # the fake claude: with effort it must pass, with no effort F3 must fail
"$VR" contract --save-lines cli/review/testdata/claudecode.jsonl   # also write the 3 recorded lines there
```

`contract` makes a git repository in `runs/<id>/work/repo`, and runs `claude -p` there as `sonnet xhigh` (`--lead "MODEL EFFORT"` to change it) with a fixed prompt. The prompt runs `echo "$CLAUDE_EFFORT"`, spawns a `haiku` subagent with `effort: low` and a `sonnet` subagent with no effort that run the same echo, and loads the skill `solidtrace:code-review` of the installed plugin.

**A review run** (10 to 30 minutes; run it as a background command):

```bash
"$VR" run --label <name>                                   # the checkout of the cwd, scenario open-pr
"$VR" run --checkout <worktree> --scenario code-review --label a1-block-commits
```

`run` does these steps:

1. It builds the CLI of the checkout under test into `runs/<id>/bin/solidtrace` and puts it first on the PATH of the child.
2. It copies the checkout's `cli/plugin` to `work/plugins/cache/verify/solidtrace/<version>/` and gives that path to `--plugin-dir`, so that the skill line has a version (T6).
3. It makes the fixture from `fixture/`: `main` has `pager.py` and `.solidtrace/review.toml` (cheap models, and no line for `bugs-and-spec`, so its default applies); the branch `paging` adds `page()` with two seeded defects and the spec `docs/spec.md`.
4. It sends blocks with bad values to the built CLI in the fixture (the A1, A2 and B2 cases below).
5. It runs `claude -p` in the fixture as `sonnet medium` (`--lead`), with the prompt `fixture/prompts/<scenario>.md` and the rules: no person can answer, decide and go on, do not push. The scenarios:
   - `code-review`: the step `paging-01`, with fixes and `review fixed`.
   - `deep-review`: the typed command `/solidtrace:deep-review` (the skill has `disable-model-invocation`, so only a typed command runs it).
   - `open-pr` (default): `code-review` as above, then `open-pr local unattended`. This is the end-to-end check: deep-review, the final reviewers, the record-writer and `review record start` and `finish`.
   - `acceptance`: the prompt gives the tracker ticket ACME-12 as text (no tracker tool), with 3 acceptance criteria, and the person's choice between two designs of the cursor, which the lead records as a decision block. Then `open-pr local unattended`. The seed `id <= before` breaks AC2 (each record exactly once), so its checker must find AC2 `not_proved`, the lead must fix it, and a second acceptance run must prove it.
6. It copies the transcripts and a git bundle of the fixture into the evidence, runs the checks, prints the token report, and cleans up (not with `--keep`).

**Ready** means: `contract` printed its result lines, or `run` printed `claude -p … session <id>` and `claude-stream.jsonl` grows. Follow a run with `tail -f <run>/evidence/claude-stream.jsonl`. `run` stops the child's session after `--timeout` minutes (45), and passes `--max-budget-usd` (`--budget`, 25).

## Doctor

```bash
"$VR" doctor [--checkout DIR]     # read-only; exit 0 when no line is FAIL
```

It checks: `claude` and `go` on the PATH (with the Claude Code version), the checkout has `cli/plugin` (with its version), the installed solidtrace plugin and if it is on, the lock is free, runs that left work files, free disk, and `~/.cache/solid-trace/usage.json`. Run it first when something looks wrong.

## Drive

There is no UI to click. The headless session is the user path: a person types the skill, and the skills call the CLI. Each check line has a status, a field of the plan and a detail:

| Line | What it checks | Plan |
|---|---|---|
| `F1`…`F6` | The Claude Code facts (contract only). `F5` is `INFO`: it records the effort of a subagent with no effort. | P0 |
| `A1-cli` | Blocks with one value each, in the fixture. Exit 1: a value that is not a commit, a base that is not an ancestor, a padded fix commit, `$C`, and the control outside a repository. Exit 0, with the full hash in the printed block: the control, a branch name and a short hash. | A1 |
| `A1` | Each `review block` and `review fixed` call of the session (exit code, refusal), then: each base, head and fix commit of each accepted block is the full hash of a fixture commit, and the base is an ancestor of the head. A run of `code-review` or `open-pr` must also have a `review fixed` call that passed. | A1 |
| `A2-toml` | Each role of each block ran at its line of the fixture's `review.toml`, with `inherit` = the lead's alias and effort (T5), an alias with no effort = `high` (T5), and no line for `bugs-and-spec` = `inherit high+`, the lead's effort or `high`, the higher (D4). The fixture sets `code-quality` and `verifier` to `sonnet low`, as A2's live check asks. | A2 |
| `A2-cli` | The five levels are accepted; `default`, `XHIGH`, `ultra` and the model `gpt` are refused. | A2 |
| `A2` | Each reviewer and verifier of each block: the effort is a level and equals the `effort` of its subagent transcript; the model is in its `requestedModel`; `bugs-and-spec` is at the lead's effort or `high`, the higher (D4). An `INFO` line gives each pair. | A2 |
| `B2-cli` | Version 3 with a list: accepted. Version 3 with counts, version 2 with a list, an item with no `why`: refused. Version 2 with counts: accepted (T9). | B2 |
| `B2` | Each run block is version 3, and `dropped` is a list of `{reviewer, title, why}`. | B2 |
| `B1` | `review digest --session <id>`, then `review record --digest`: each run from a block has `base` and `head` as its block (or null when the block value is not a full hash, T7) and `plugin` = the copy's version. | B1 |
| `B2-record` | Each run from a block has the block's `dropped` list. | B2 |
| `B4` | Each run from a block has `cost`. Its four token counts equal this check's own sum, its `seconds` is within 1 s, and the sum of the runs is not more than the session's tokens. The span starts at the latest of a review skill start, a solidtrace skill line, a read of a solidtrace skill's `SKILL.md` (a Read call, or a Bash call whose text has a `…/solidtrace/<version>/skills` path and names `SKILL.md`), and the writer's block before it. It ends at the result line of the block's call. The rule is in `span_cost` in `bin/verify-review`. | B4 |
| `B3-cli` | `notes_by` says who wrote the notes, so the cases give the smallest notes file (`evidence/notes-min.json`). `--notes F --notes-by "sonnet medium"`: accepted, with `notes_by` `{model: sonnet, effort: medium, plugin}` (plugin = the version of the latest versioned solidtrace skill load of the session, of any skill: the copy's version in each scenario of this skill). `--notes F` with `"sonnet"` or `"gpt high"`: refused. `--notes F` with no `--notes-by`: `notes_by` null (an older open-pr). `--notes-by` with no `--notes`: refused. Neither: `notes_by` null. | B3 |
| `B3` | The record that `open-pr` wrote with `review record finish --pr` has `notes_by` `{model, effort, plugin}`, equal to the record-writer's subagent transcript and to the copy's version. `N/A` when open-pr did not run. | B3 |
| `ACC-ticket`, `ACC-criteria` | `acceptance` scenario: the record's `tickets` has ACME-12 with its title, and `acceptance` has AC1 to AC3. | tickets-and-acceptance |
| `ACC-flow` | AC2 went `not_proved`, with an acceptance finding whose outcome is `fixed` by a fix event, then `proved` in a later acceptance run. | tickets-and-acceptance |
| `ACC-checker` | Each acceptance run names one reviewer, `acceptance`, on `sonnet` (the role's default), and a checker subagent that read `open-pr/acceptance.md` ran on Sonnet. | tickets-and-acceptance |
| `ACC-decision`, `ACC-check` | The record has a `decisions` entry with `by: person`, and `review check` passes on this record. | tickets-and-acceptance |
| `ACC-pr` | The local PR file (`evidence/solidtrace-pr/`) has the `Tickets:` line, a row of the Verification table for each criterion, and only the `##` sections of pstack's Opening a PR, in their order, with Why, What changed and Verification. | tickets-and-acceptance |
| `copy` | Each solidtrace skill line of the session is under the plugin copy, not the installed plugin. | T6 |
| `run` | `claude` ended with no error. | |
| `tokens`, `usage` | `INFO`: the tokens of the session for each model (each `message.id` once), and `usage.json` before and after. | |

On `main` (before groups A and B), every check line but `run` and `copy` fails. That is the baseline. After a PR, its own lines must pass. The line `A1` depends on what the agent writes: in the baseline run of 2026-12-01 it failed, because the lead wrote `"base": "main"` in all 4 blocks. Another run can write good hashes, so `A1-cli` is the line that proves the change of A1.

To check the evidence of a run again, for example after a change to the checks: `"$VR" check --run <id>`. It needs `runs/<id>/bin/solidtrace`, which `prune` deletes.

The feature map in [`features/README.md`](features/README.md) gives the recipe for each feature. Read it before you drive.

## Evidence

Everything goes to `~/.cache/solid-trace/verify-review/runs/<id>/evidence/`, outside the checkout and outside `/tmp`:

- `results.txt`: the check lines. `meta.json` (one folder up): the checkout, its HEAD, if `cli/` had changes, the session id, the plugin copy and its version, the fixture's base and head, the claude exit and time, `usage.json` before and after, and the result.
- `claude-stream.jsonl` (run) or `claude-result.json` (contract): the output of `claude -p`.
- `claude/projects/<slug>/<session>.jsonl`, `<session>/subagents/*`, and `<session>/solidtrace/review-records/round-*.json`: the transcripts and the record that `review record finish --pr` wrote.
- `fixture.bundle`: the fixture's git history. `git clone <bundle>` gives it back.
- `skill-files/tmp.*/`: the folder that `open-pr` made with `mktemp -d` (the child's `TMPDIR` is `work/tmp`): `sessions-used.json`, `digest.json`, `record0.json`, `record.json`, `body.md`.
- `solidtrace-pr/`: the local PR file that `open-pr local` wrote in the fixture's Git folder.
- `cli-cases.json`, `digest.json`, `record0.json` (`review record` with no notes), `record-final.json` (the record of `open-pr`), `prompt.md`.
- `contract-lines.jsonl` (contract): 3 lines for the Go unit tests, with paths changed to `/work/repo` and `/home/user`: a lead assistant line of a message with two lines, a subagent assistant line with `agentId` and `effort: low`, and the skill line.

Proof standards:

- The real user path is a skill that a person types in Claude Code. Do not call `review block` with blocks that you wrote by hand and call that a proof of a skill. The `*-cli` cases are proofs of the CLI only.
- Capture the action and the state: the transcripts hold each call and its output; the record holds the result.
- Check the side effects: the fixture's commits (from the bundle), the record file that `review record finish --pr` wrote, and the subagent transcripts.
- No mocks. The one fake is `bin/fake/claude`, and only `contract --self-test` uses it, to prove that the check fails when a fact breaks.
- Name the lines and the scenario when you report. A PR's live check passes only when its own lines are `PASS` in a run of that PR's checkout.

## Cleanup

```bash
"$VR" cleanup --run <id>     # stop the run's own claude session, delete work/ and the run's Claude project folders
"$VR" list                   # each run: running, work kept or cleaned; its label and failed lines
"$VR" prune [--days 7]       # delete runs older than N days, evidence too
```

`cleanup` stops only the process group that `run` started (its pid is in `runs/<id>/claude.pid`), never a process by name. It deletes `~/.claude/projects/<slug of the fixture>*` and `/tmp/claude-<uid>/<slug>*`, and `work/`. The evidence stays. `run` and `contract` call it at the end unless you give `--keep`. Run it after every failed or stopped run too.

## Helpers

- `bin/verify-review`: everything above. Python 3, no packages.
- `bin/fake/claude`: the fake for `contract --self-test`. To break a fact by hand: `PATH="$(dirname "$VR")/fake:$PATH" FAKE_CLAUDE_EFFORT=drop "$VR" contract`. F3 fails.
- `fixture/`: `base/` and `head/` (the files of the two commits), and `prompts/<scenario>.md`.

## Gotchas

- In `-p` mode the lead starts the reviewers in the background and waits for their task notifications. Each turn end writes a `result` line to `claude-stream.jsonl`; the check reads the last one. The session ends when the lead ends a turn with no agent and no wake-up left. So `run` denies `ScheduleWakeup`, `CronCreate`, `RemoteTrigger`, `PushNotification` and `AskUserQuestion`: on 2026-12-01 the lead set a 600 s `ScheduleWakeup` while it waited for its reviewers, and the session stayed open for 10 minutes after the work ended.
- The block's reviewer is found by the latest Agent call before the block whose prompt says "the section for `<name>`" (code-review), else whose description names it (the adversaries' descriptions say `adversary-<n>`), else "verifier" in the prompt. A lead can record a block late, after other reviews, so the check does not stop at the block before. A reviewer with no such call gives `N/A`, not `PASS`.
- A failed Bash call loses its blocks: the digest reads no block from a call that exited with an error. In the baseline of 2026-12-01 the lead ran `review block` and `review fixed` in one command; `review fixed` failed (the commit had no trailer yet), so the code-review block was lost, and the lead recorded it again at the end, after the open-pr blocks. The `INFO A1` lines show such a call as `block+fixed … exit 1`.
- Two blocks can come from one `review block` call (the lead recorded deep-review and ha-and-infrastructure together on 2026-12-01). The span of the second block starts at the first, so its cost is 0, and the tokens of both go to the first. That is the plan's rule as written.
- `B4` uses this check's reading of the span. If a PR reads the plan in another way, the two sums differ: settle the rule, then change `span_cost` or the PR. Do not loosen the comparison.
- `contract` needs the installed solidtrace plugin to be on for F4. `run` needs it off for its session, and turns it off itself.
- A run costs tokens: the token report and `usage.json` show how much. Prefer `--scenario code-review` for A1, A2, B1 and B4, and use `open-pr` for B2's deep-review part, B3 and the end-to-end check.

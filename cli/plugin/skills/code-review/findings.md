# The solidtrace-findings block

Each review records one block with `solidtrace review block`, which checks the block and prints it. The block records what each reviewer found and what you decided, at the time you decided it. `open-pr` adds what happened later. The block goes in the transcript through that command, so do not also write it in your reply. A subagent does the same, and its transcript is read too.

````
solidtrace review block <<'EOF'
{"version": 3, "run": 3, "skill": "code-review", "trigger": "agent", "stage": "step", "step": "otlp-03",
 "base": "<commit>", "head": "<git rev-parse HEAD>",
 "reviewers": [{"name": "bugs-and-spec", "model": "opus", "effort": "high"},
               {"name": "code-quality", "model": "sonnet", "effort": "high"}],
 "verifier": {"model": "opus", "effort": "xhigh"},
 "findings": [
  {"id": "F7", "reviewer": "bugs-and-spec", "kind": "hard", "severity": "high", "category": "security",
   "file": "app/routes.go", "line": 52, "title": "...", "scenario": "...",
   "events": [{"type": "found"}, {"type": "triage", "decision": "fix"}]},
  {"id": "F8", "reviewer": "code-quality", "kind": "judgement", "severity": "low", "category": "design",
   "file": "app/otlp.go", "line": 10, "title": "possible Data Clumps", "scenario": "...",
   "events": [{"type": "found"},
              {"type": "triage", "decision": "trivial", "why": "..."},
              {"type": "verify", "verdict": "CONFIRMED", "pushed_back": true, "why": "..."},
              {"type": "triage", "decision": "fix", "why": "the verifier showed that ..."}]},
  {"id": "F2", "reviewer": "tests", "kind": "hard", "severity": "medium", "category": "test-gap",
   "file": "app/otlp_test.go", "line": null, "title": "...", "scenario": "...",
   "events": [{"type": "refound"}, {"type": "triage", "decision": "fix"}]}],
 "confirmations": [{"id": "C1", "reviewer": "tests", "ask": "run the Go tests of ./handler"}],
 "dropped": [{"reviewer": "code-quality", "title": "possible Feature Envy", "why": "no next change reads it wrongly"}]}
EOF
````

Give the JSON in a heredoc, as here, so the transcript keeps the whole block even when the output is cut. Run `review block` and `review fixed` with their output to the transcript: not into a pipe, a file or a `$(…)`, because the digest reads what they print. Run each `review block` alone in its own Bash call, right after its review: not with another command, and not with another block. A failed command in the same call, or two blocks in one call, makes the record wrong. When the command refuses the block, fix what it names and run it again. It refuses a commit value that is not the full hash of a commit of this repository: when it gives the full hash, write that hash. When it says that `base` is not an ancestor of `head`, write the output of `git merge-base <base> HEAD` as `base`. When it says `version: 3 is not 2`, the CLI is older than this plugin. Update the CLI to the version in this plugin's `.claude-plugin/plugin.json`, as step 1 of the plugin's install guide says: `INSTALL.md`, two folders above this file (with `solidtrace auto-update on`, the machine keeps the CLI at the release of its instance). Then run the same command again. When you cannot update the CLI, tell the person.

- `base` and `head`: the full hashes that `git rev-parse <base>` and `git rev-parse HEAD` print, written as text. For a diff `<base>...HEAD`, `base` is `git merge-base <base> HEAD`. The quoted heredoc does not expand `$(…)` or a variable.
- `run`: 1 for the first block in this transcript, then 2, 3 and so on. `run` and the ids count only in this transcript. Another session or a subagent starts again at 1, and the record makes them unique.
- `skill`: `code-review`, `deep-review`, `ha-review`, `security-review` or `update-pr`. `trigger`: `person` when the person asked for this review, `agent` when you started it, `open-pr` in the final stage, `update-pr` for the reviews that `update-pr` runs on the commits that no review saw. A high availability or security block from plugin 0.29 and earlier can have `code-review`.
- `stage`: `step`, `final`, or `pr` for the feedback on an open PR and the reviews of `update-pr`. `step`: the step's name. In the `final` and `pr` stages, it is `null` for `deep-review`, and the reviewer's name (`ha-and-infrastructure` or `security`) for `ha-review` and `security-review`. In the `pr` stage, it is `round <N>` for the feedback.
- `reviewers` is `[]` on an `update-pr` feedback block, where each finding has `"reviewer": "pr-feedback"` and its own `found_by`.
- `reviewers` and `verifier`: the `model` and `effort` that you passed to each one, as [models.md](models.md) says. `verifier` is `null` when no finding went to a verifier.
- `skipped`: only on a `deep-review` block that did not run, with `"findings": []`, `"confirmations": []` and `"dropped": []`. It says why: `no code` (the diff changes only docs, tests or test data), `person`, or `covered by <head>`.
- `kind`, `severity` and `category`: as the reviewer gave them (see `reviewers.md`). `line` is `null` when no one line applies.
- `also`: the other reviewers that found the same root cause, when you merged their findings into this one. Leave it out when no other reviewer found it.
- `found_by`: only on an `update-pr` block, where a finding comes from the PR's feedback: `{"kind": "person", "name": "<login>", "access": "write", "ref": "<comment URL or id>"}` (`access` is the author's access to the repository; add `"self": true` when the author is the person who runs the session), `{"kind": "reviewer", "name": "<bot or tool>", "ref": "..."}` for a review bot, or `{"kind": "test", "name": "<check>", "ref": "..."}` for a failed check.
- `events`, in the order they happened:
  - `found`: the reviewer reported it in this run. `refound`: it has the id of a finding from an earlier block.
  - `triage`: your decision, one of those in `SKILL.md` › Decide each finding, with `why` for every decision but `fix`. `update-pr` also gives `tradeoffs`, the trade-offs it showed the person, and `"approved_by": "author"` when the person's own comment was the go-ahead. A second `triage` follows a verifier's push back.
  - `verify`: the verifier's `verdict` (`CONFIRMED`, `PLAUSIBLE` or `REFUTED`), `pushed_back` and `why`.
- `dropped`: each finding that a reviewer dropped itself because it had no scenario, and in `deep-review` each finding that no run proved, with its `reviewer`, its `title` and `why` (one line), as the reports give them. It is `[]` when no finding was dropped.
- With no findings, `findings` is `[]`.

## The update block

A decision or a fix after the report goes in a new block, not only in your text. Record an update block when, after a block:

- you fixed and committed findings,
- you changed a decision, for example a `trivial` finding that turned out to be real, or
- the person decided an `ask` finding.

`solidtrace review fixed` records the `fix` events of a commit from its trailers. Record any other update block with `solidtrace review block`:

````
solidtrace review block <<'EOF'
{"version": 3, "update": 1,
 "findings": [
  {"id": "F12", "events": [{"type": "triage", "decision": "fix", "why": "the digest of this session showed the input"},
                           {"type": "fix", "commit": "<git rev-parse HEAD>", "files": ["cli/review/digest.go"]}]}]}
EOF
````

- `update`: the `run` of the block that these findings came from, in this transcript. One update block has the findings of one run.
- `events`: only the new events, in the order they happened. `triage` as above. `fix`: `commit` is the full hash of the commit that holds the fix, and `files` are the files of the fix.

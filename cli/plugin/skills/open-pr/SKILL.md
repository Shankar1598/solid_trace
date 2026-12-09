---
name: open-pr
description: Run the final review, push this branch and open its PR, with a record of every review finding and every decision on it. Use when the person, or the plan that the agent follows, asks to open the PR of a finished branch, also in local mode.
---

# Open PR

The person typed this command, so push the branch and open the PR without asking again, except where a step says to ask. The PR body is for the human reviewer. The record is data for the team that improves its reviews.

**Local mode.** When the arguments include `local` (`$ARGUMENTS`), do every step but do not push and do not open a PR. Step 7 writes the PR to a file instead. Use it to test this skill, or to read the PR before it goes out. To test `update-pr local` after it, write feedback in the feedback file ([platforms.md](platforms.md), The local PR file).

**Unattended mode.** When the arguments include `unattended`, ask the person nothing and do not stop. `autobuild` runs this skill so, and the person reads the PR before it merges. Where a step says to ask, do this instead:

- **Step 1, a tree that is not clean:** commit the files that this session changed, with explicit paths. When other files are changed, stop and ask, because they are not yours.
- **Step 2, the sessions:** use the current session, each `strong` session, and each session that the sub-agent finds `related`.
- **Step 3, the `no-comments` encodings:** encode none, as step 3 says.
- **Step 3.1, the deep review:** run it, unless a skip rule of step 3.1 applies. Do not skip it, and do not ask to skip it, to save usage.
- **Steps 3.3 and 5, the findings for the person:** do not wait, and tell `security-review` that it is unattended. Keep your decision on each `high` finding. Do not fix an `ask` finding: it stays open, and the PR lists it in **Check these before you merge**. In `deep-review`, take the intent from the spec and the commits.

The final reply starts with **Decided for you**: the sessions that you used and the ones you left out, and each `ask` finding that is open, also the `ask` findings of the acceptance runs. The person decides them with `update-pr`.

## 1. Check the branch

- The branch is not the base branch. The base branch is the one the person names, else the remote's default branch (`git remote show origin`). Run `git fetch origin <base>`, and use `origin/<base>` as `<base>` in every later step, so that the diff holds only this branch's work. In local mode, use the local base branch: the person may not have pushed it.
- The branch has no open PR ([platforms.md](platforms.md), Find the open PR of the branch). When a PR exists, stop and tell the person to run `/solidtrace:update-pr`, which works on the PR's feedback.
- The working tree is clean. If it is not, list the changed files and ask the person whether to commit them. Continue when the tree is clean.

Make a folder for this PR's files: `dir=$(mktemp -d)`.

## 2. Find the sessions of this feature

A feature often spans several sessions. Run `solidtrace review sessions --base <base> --session ${CLAUDE_SESSION_ID} > "$dir/sessions.json"`. When it lists only the current session, run it again with `--all --days 3`.

Use the current session and each `strong` session (it made a commit of the PR), and do not ask about them. When no other session is listed, continue.

The other sessions are only candidates: the CLI lists each session that changed a file of the PR, also when it did other work with that file, and `--all` lists each session in the repository. Run `solidtrace review models` one time, and use its lines for each role of this skill, as `${CLAUDE_SKILL_DIR}/../code-review/models.md` says. Spawn one sub-agent with the `sessions` line. Give it the PR's commit subjects, its changed files (`git diff --name-only <base>...HEAD`), and the id, title, dates and links of each candidate. It replies with one line for each candidate: the id, `related`, `unrelated` or `unsure`, and the reason in a few words. A session is `related` only when its title or its links show the same work as the commits and the files.

- **Each candidate is `unrelated`.** Continue, and ask nothing.
- **Some are `related` or `unsure`.** Show the person a numbered list of only these sessions: the title, the dates, the links (for example "3 of the PR's commits, 7 of its files"), and the sub-agent's reason. The `related` ones are selected. Ask the person in one message which sessions to add or remove. Continue with the sessions that the person confirms.

Write the sessions that you use to `$dir/sessions-used.json`, as a list of `{"id": "...", "why": "..."}`. `why` says in a few words why the session is in the record: `the current session`, `made 3 of the PR's commits`, or the sub-agent's reason, with `the person added it` or `the person kept it` when the person chose. The record's story gives each session with its reason.

In the final reply, give the count of candidates that the sub-agent found `unrelated`.

## 3. Final review

Each fix can add a new fault, so the reviews here run on the final diff, and security runs last. The diff is `git diff <base>...HEAD`, so the `base` of a block on this diff is `git merge-base <base> HEAD`.

**Clean up first.** Before the reviews, run the `deslop` skill on the diff, so that the reviews read the code that ships. Skip it when the diff changes no code. Its file is the first that exists of `"$(git rev-parse --show-toplevel)/.claude/skills/deslop/SKILL.md"`, `~/.claude/skills/deslop/SKILL.md` and `${CLAUDE_SKILL_DIR}/../deslop/SKILL.md` (the copy in this plugin). Read it and follow it, with `<base>` as its base. Run the tests that cover the files that you changed, and commit them with explicit paths and the subject `Clean up the branch before the final review`. With nothing to remove, commit nothing.

**Then remove the comments.** After `deslop`, run pstack's `no-comments` skill on the diff, with `<base>` as its base branch. Skip it when the diff changes no code. The Skill tool does not run it, so read its file and follow it. Find the file with `ls -d ~/.claude/plugins/cache/*/pstack/*/skills/no-comments/SKILL.md 2>/dev/null | sort -V | tail -1`. With no pstack, skip this step and say so in the final reply. The sub-agent that it spawns is `subagent_type: "pstack:comment-sicko"`. When it offers to encode a constraint comment as a type, a test or a lint, ask the person and wait. In unattended mode, encode none: delete the comment, and give the constraint in the final reply as open. Run the tests that cover the files that you changed, and commit them with explicit paths and the subject `Remove comments before the final review`. With nothing to remove, commit nothing.

**Then check the acceptance criteria.** A criterion that a check proves wrong is not done: it is fixed as a deep-review bug is fixed. A checker that did not build the change checks each criterion.

- **Find the tickets** that the work started from: the tracker tickets in the person's words in the sessions (a Linear id or link), in the commit messages, and in the `acceptance` blocks of the sessions (`solidtrace review digest` with one `--session ID` for each confirmed session). With no ticket, skip this step, and say so in the final reply.
- **Read each ticket again** with the tracker's MCP tools of this session: its title, its link, its project, and its acceptance criteria. With no such tool, use the text that the person gave. Number the criteria `AC1`, `AC2` and on, in the ticket's order. Keep the ids of an earlier acceptance run of the ticket for the same criteria, and give a new criterion the next free number.
- **Spawn one checker** for all the tickets, with `isolation: "worktree"` and the `model` and `effort` of the `acceptance` line of `solidtrace review models`. Its prompt gives `git rev-parse HEAD`, the diff command `git diff <base>...HEAD`, each ticket with the id and the text of each criterion, and the evidence that the sessions name: the tests, the live checks and the Artifact links. Do not give it your own view of which criteria pass. The prompt ends with this line: "Read `${CLAUDE_SKILL_DIR}/acceptance.md`, and follow it." Write the full path.
- **Record one acceptance run for each ticket** from the checker's reply, with `solidtrace review block`, as `${CLAUDE_SKILL_DIR}/../code-review/findings.md` says in The acceptance run: `"trigger": "open-pr"`, `"stage": "final"`, `"step"` the ticket's id, and `reviewers` the checker with the model and effort that you passed. Copy the checker's result for each criterion. You can make a `not_checked` criterion `proved` only with a test or a live check that you ran yourself, named in `test` or `live`. You cannot overrule a `not_proved` result: it is a finding, with the checker's command, output and needed output as its `scenario`. A criterion that a decision of the person moved out of this work is `moved`, with that decision's id.
- **Fix each `not_proved` criterion** as a deep-review bug is fixed: its decision is `fix`, as `code-review/SKILL.md` › Report, then fix says (tests, a commit with the `Review-Findings` trailers, `solidtrace review fixed`). Then spawn the checker again on the failed criteria only, and record a new acceptance run of the ticket with only those criteria. Only when you cannot fix a criterion, its decision is `ask`, with your `why`. In unattended mode, do not stop: the `ask` finding stays open, and the PR lists it first in **Check these before you merge**. Else ask the person about it with the findings of step 3.3.

You read other skills' files here, and their `${CLAUDE_SKILL_DIR}` is not replaced when you read them. In each of them, it means the folder of that skill: `${CLAUDE_SKILL_DIR}/../deep-review` in `deep-review/SKILL.md`, and so on. In `code-review/SKILL.md` and `code-review/final-reviewer.md`, it means `${CLAUDE_SKILL_DIR}/../code-review`. Write the full path in each prompt that you give a reviewer.

1. **Deep review.** Skip it when the diff changes only docs, tests or test data, when the person said to skip it, or when a `deep-review` block in the confirmed sessions has `head` equal to `git rev-parse HEAD`. To find such a block, run `solidtrace review digest` with one `--session ID` for each confirmed session, and read its `findings` events. When you skip it, record a `deep-review` block with `solidtrace review block` that has `"findings": []` and `skipped` (see `${CLAUDE_SKILL_DIR}/../code-review/findings.md`). Else read `${CLAUDE_SKILL_DIR}/../deep-review/SKILL.md` and follow it on the diff.
2. **High availability and infrastructure.** Read `${CLAUDE_SKILL_DIR}/../ha-review/SKILL.md` and follow it on the range `<base>...HEAD`. Its block has `"trigger": "open-pr"`, `"stage": "final"` and `"step": "ha-and-infrastructure"`. Tell it that you ask the person: it reports and decides, and does not fix yet.
3. **Ask the person.** Ask about the findings of 1 and 2 in one message, as step 3 of `${CLAUDE_SKILL_DIR}/../code-review/final-reviewer.md` says.
4. **Fix.** Fix the findings with decision `fix` and the ones the person said to fix. Run the tests that cover them. Commit the fixes with explicit paths and the `Review-Findings` trailers, then run `solidtrace review fixed`, as in `code-review/SKILL.md` › Report, then fix.
5. **Security, last.** Read `${CLAUDE_SKILL_DIR}/../security-review/SKILL.md` and follow it on the range `<base>...HEAD`, which now has the fixes of step 4. Its block has `"trigger": "open-pr"`, `"stage": "final"` and `"step": "security"`. It asks the person, fixes and commits, and runs its second round on its fix diff. In the PR, list the fixes of the second round as fixed after the last review, and list what is still open.

## 4. Start the record and the push at the same time

- **The record.** Run the digest in a later message than your last block, because Claude Code writes a message to the transcript only when its tool calls end. Then:
  1. Run `solidtrace review digest` with one `--session ID` for each confirmed session, `> "$dir/digest.json"`.
  2. Run `solidtrace review record --digest "$dir/digest.json" > "$dir/record0.json"`. This is the mechanical part of the record.
  3. Spawn one sub-agent with `subagent_type: "solidtrace:record-writer"`, which can only read files, with the `model` and `effort` of the `record` line of `solidtrace review models`. Its prompt is the text of [record.md](record.md), then the three paths to read: `$dir/digest.json`, `$dir/record0.json` and `$dir/sessions-used.json`. It replies with the notes. Write them to `$dir/notes.json`.
  4. Run `solidtrace review record --digest "$dir/digest.json" --notes "$dir/notes.json" --notes-by "<model> <effort>" --round 1 > "$dir/record.json"`, with the `model` and the `effort` that you passed to the sub-agent in step 3. When the CLI does not know `--notes-by` (`flag provided but not defined: -notes-by`, from a CLI older than this plugin), run the command again without it, use it without `--notes-by` in step 8 too, and say in the final reply that the record does not tell who wrote its notes. When it refuses a note (exit 1), send the sub-agent the error, and wait for new notes. After two refusals, write the record with no notes: `solidtrace review record --digest "$dir/digest.json" --round 1 > "$dir/record.json"`, with no `--notes-by`, because a record with no notes has no writer of its notes. Use this command, not the one with `--notes`, when step 8 runs the command of this step again, and say in the final reply which notes were refused.
- **The push.** Run `git push -u origin HEAD`, and wait for its result. When it fails, stop before step 7: tell the person why, and do not open a PR on an older remote head. In local mode, skip it.

## 5. Check the record

Run `solidtrace review check --digest "$dir/digest.json" --record "$dir/record.json"`. It prints the problems it finds, and exits 1 when there are any.

When it finds problems, send the sub-agent the problems, wait for new notes, and merge them again. After two failed rounds, continue with the record as it is, and say so in the final reply.

## 6. Write the PR

Write the title and the body with three skills. The Skill tool runs none of them, so read each file and follow it:

- **`wait-what`** sets the words: write the body as the re-pitch that it asks for, to a reviewer who did not see this work. Its file is the first that exists of `"$(git rev-parse --show-toplevel)/.claude/skills/wait-what/SKILL.md"`, `~/.claude/skills/wait-what/SKILL.md` and `${CLAUDE_SKILL_DIR}/../wait-what/SKILL.md` (the copy in this plugin).
- **pstack's `technical-writing`** sets the form. Find its file with `ls -d ~/.claude/plugins/cache/*/pstack/*/skills/technical-writing/SKILL.md 2>/dev/null | sort -V | tail -1`.
- **pstack's `unslop`** cleans the text last. When the title and the body are written, check them against each of its rules, and rewrite each line that breaks one. Find its file with `ls -d ~/.claude/plugins/cache/*/pstack/*/skills/unslop/SKILL.md 2>/dev/null | sort -V | tail -1`.

Where they differ on the words, `wait-what` wins. The names of the code, and the words that the project's glossary or `CLAUDE.md` sets, stay as they are. With no pstack, follow `wait-what` only. The setup script of the plugin installs pstack.

The title is one line that says what the change does. The body is a briefing that a reviewer reads in a few minutes, in at most 80 lines. When the work started from tracker tickets, the body starts with one line that links each ticket and its project, from the record's `tickets`: `Tickets: [ACME-12](<url>) (project [Reports](<url>))`, with the plain id for a ticket with no link. Then it has these sections, in this order:

- **What changes**: one `##` section for each change that a user or an operator sees, from the record's `story`, with no parent heading. The heading says the point, for example "Review records moves into Agent sessions". The reviewer did not see this work, and may not know this part of the product. So open each section with one or two sentences of context: the thing that the user sees, how it worked before, and what went wrong. For example, "A Dashboard chart reads its Logs from the Project of its Section. In a Section with no Project, the chart showed no data." Write it also when the fact is only in a commit message. Then say what changes and why, and name the routes, the limits, the fallbacks and the code as the code names them. When the change removes or changes code that more than one caller uses, say what it did and what it does now for each caller, not in one general sentence.
- **Where to look**: the two to four files or functions that a reviewer reads first, and why each one. Each item must make sense without the other sections. A file that matters only to the test run goes in the Full run block of Evidence, not here.
  Then one line that names the files that a reviewer can skim, and why: generated files, lockfiles, test data, files renamed with no change (`R100` in `git diff --name-status -M <base>...HEAD`), and code that only moved. Leave out the line when there are none.
- **Evidence**: first one block for each acceptance criterion, from the record's `acceptance`, in the order of the ticket. Its heading is `### AC1: <text>`, with the ticket's id before `AC1` when the PR has more than one ticket. Its bullets are **Status:** (the newest status, and for `moved` the decision that moved it), **Test:**, **Live:** and **Files:**, as below. Then one block for each other claim, in the order of the What changes sections, so that the reviewer can match each claim to its proof. Before the blocks, one line tells how the live check ran: where, on which data, and whether it ran before or after the last changes. Add the link of the video of the whole journey when there is one. Leave out the line when no live check ran. Each block is a `###` heading that says the claim, then these bullets:
  - **Test:** the test that proves the claim. Say that it failed without the fix when you saw it fail.
  - **Live:** what the live check showed for this claim, or "The live check did not cover this."
  - **Files:** the links of this claim's Artifacts (below), on one line.

  A behavior that changed and that no test and no live check covers gets its block too, and the block says so. End with a **Full run** block: the totals of the suites that ran, the suites that did not run, the tests that failed and then passed when run again, and the repairs to test tools or test data. These do not prove a claim, so keep them out of the claim blocks.
- **Review**, in short sentences. Group the items by what the reviewer does with them, so the risks come first:
  - First, one line with the count of review runs and of their findings, the count of each type (below), and how many findings are fixed, deferred, accepted as they are (`disputed` or `ignored_by_person`), left as trivial, or open. Leave out a count of 0. Add the commits that the reviews covered, as `<base7>..<head7>`: `<base7>` is the short hash of `git merge-base <base> HEAD`, and `<head7>` of the `head` of the last `security` block.
  - **Check these before you merge:** each finding with the outcome `deferred`, `disputed`, `ignored_by_person` or `open`, with its outcome and why. Each confirmation that was not given, as **Not checked**. Each commit after the `head` of the last `security` block (`git log --no-merges --format='%h %s' <that head>..HEAD`) is an item of **Not checked** too, with its short hash and its subject: no review saw it. Normally there are none, because the final reviews run up to HEAD. A fix of the second security round is such a commit: name the findings that it fixes. Each part of the work that the PR leaves out, and each step that the operator must know about, as **Not done**. Each acceptance criterion whose newest status is not `proved`, as **Acceptance**: first each `not_proved` criterion with an open `ask` finding, then each `not_checked` one with its why, then each `moved` one with the id of its decision. Put the label with the most risk first, and in each label the item with the most risk first. Start each item with the risk.
  - **Fixed by the reviews:** each `fixed` finding of the reviews: what went wrong and what the fix does. Low findings of the same type and the same review can share one item.
  - **Decided during the build:** the record's `decisions`, as a table, after **Check these before you merge**. Leave out the group when the record has no decisions.

    ```markdown
    | ID | By | Decision | Why | Notes |
    |---|---|---|---|---|
    | D2 | person | The picker moves to ACME-13 | the picker needs a design first | AC4 of ACME-12 · follow-up |
    | D1 | agent | One table for all report preferences | the person asked for later report settings | |
    ```

    `ID` is the record id. `Notes` gives the `about` criterion, `follow-up` when `follow_up` is true, and `replaces D<n>` for `supersedes`, or stays empty. Leave out a decision that a later one replaces: the Notes of the later one names it. The person's decisions come first, then the agent's, each in time order. Write each cell on one line, keep it short, and write `\|` for a `|` in the text: the Review record has the full text. Give at most 8 rows. With more, add the line "The Review record has all N decisions." under the table.
  - **Changed outside the reviews:** each finding that the person, an agent or a test run found, with who found it and its outcome.

  In the first two groups, write one bullet for each label, with the label in bold, and its items as bullets under it. A finding's label is its type. Start a finding's item with the word high when it is high, then its outcome in the first group, then the review that found it in parentheses:

  ```markdown
  **Check these before you merge:**
  - **Not checked:**
    - The extra search load during the sale week is not measured. Each failed event now does one more search.
  - **HA and infrastructure:**
    - Deferred (final review): the search does not check `_shards` for a partial answer. A new ticket has it.
  ```

  The type is **Bug**, **Spec**, **Test**, **Code quality**, **HA and infrastructure**, **Security** or **Acceptance**. Take it from the finding's `reviewer`: `bugs-and-spec` is **Bug**, or **Spec** when the `category` is `spec`, and `acceptance` is **Acceptance**. For a deep-review finding, take the type from its `category` and title. Leave out a group with no items. End the section with one line that names the reviews that found nothing, and one line that says the Review record has each finding and its decisions.

In every section, do not quote the person's messages from the sessions: they are private, and can hold host names or secrets. Say what they asked for or decided in your own short words.

**The Artifacts.** Upload the screenshots, videos, HTML pages and Markdown text files that prove this PR to SolidTrace, for example the files of a verify-solidtrace run. They are in the run directory that its `up` command printed as its last line: each screenshot at `<run>/evidence/<name>.png`, and each video of a `flow --video` at `<run>/evidence/flow-<HHMMSS>/playwright/<test>/*.webm`. A Markdown text file (`.md`, in UTF-8, at most 1 MiB) can hold proof that has no picture, for example a test report, or a CLI transcript in a fenced code block. Console shows it as Markdown, as it shows the PR body. Upload an HTML page (`.html`) only when a reviewer must use the proof to see it, for example a test report with a table to filter, or a chart to click. Else a screenshot or a Markdown file is better. The page must hold all of its scripts, styles and pictures in its one file: `<script>` and `<style>` in the page, and each picture as a `data:` URL. It loads nothing from the internet: Console blocks each CDN library, web font and request to another host, so a page that needs one does not work. The page starts with `<!doctype html>` or `<html>`, is in UTF-8, and is at most 8 MiB. Console shows it in a locked frame, where its script runs. A reviewer who is a member of the Organization opens each link in Console after sign-in. Upload only the files that prove this PR. Look at each file before you upload it: each member of the Organization can see it, so upload only a file that shows no secret, token, password or private data. Read each Markdown file and the source of each HTML page in full. To check a video (`.webm`), read the steps of its flow, and look at the screenshots of the same pages, or at frames of the video when a tool on the machine can extract them. Upload the video only when these show no secret. You decide which files are safe, and no person confirms each file. With no such file, upload nothing.

Upload each file in its own call, with a caption that says what the file proves, in at most 200 characters:

```bash
solidtrace artifact add ~/.cache/solid-trace/verify/runs/20261122T085753Z-s1/evidence/review-records-list.png --caption "The Review records list, newest PR first"
```

For each file, the command prints one line: the link, the type and the size, for example `https://console.example.com/acme/artifacts/7c1d2e3f-4a5b-4c6d-8e9f-0a1b2c3d4e5f image/png 84 KB`. Put each link in the Files line of the claim that its file proves, with a short label that says what the file shows, for example `Logs page [before](<link>) / [after](<link>) · [Video: the chart menu](<link>)`. Start the label of a `video/` file with `Video:`, of an HTML page (`text/html`) with `Page:`, and of a Markdown file (`text/markdown`) with `Text:`. The video of the whole journey goes in the line before the blocks.

When a call exits with a code that is not 0, write no link for its file, and continue with the PR. In the final reply, give the file and the error that the command printed. For example, an old SolidTrace server says `this SolidTrace server is too old for Artifacts: ask the operator to upgrade it`.

End the body with the line `SolidTrace Review record · round 1`. It tells the reviewer the round, and `update-pr` reads it. It is plain text, because Bitbucket shows an HTML comment as text. Write the body to `$dir/body.md`.

## 7. Open the PR

Open the PR as [platforms.md](platforms.md) says, in Open a PR.

## 8. Final reply

Run the command of step 4.4 again, with the same `--round`, with `--pr-body "$dir/body.md"` (the body of step 6, which the Review record page shows), and with `--pr` set to the PR's URL, or to `local:<the file's path>` in local mode (no `--pr` when no PR opened). When it refuses the body because it has more than 65,536 characters, make the body shorter, change the PR body (Change the PR body in [platforms.md](platforms.md)), and run the command again. When the CLI does not know `--pr-body` (`flag provided but not defined: -pr-body`, from a CLI older than this plugin), run the command again without it, and say in the final reply that the record has no PR body. Then write the record to the Agent session with this command, with `$dir` the folder of step 1:

```bash
solidtrace review final "$dir/record.json"
```

It checks the record, and writes it to the folder of this Agent session, where the capture uploads it with the session. It prints the round, the counts and the path of the file on one line. When the CLI is signed in, a second line gives `link:` and the Review record's page in Console, which shows the record once the capture uploads it. When it refuses the record (exit 1), fix what it names and run it again. When it fails for another reason, for example no Agent session, say so in the final reply, with the path of `$dir/record.json`.

Then give the PR's URL, or in local mode the file's path, the Review record's link from the `link:` line, and a short summary of the findings. With no `link:` line, say that the CLI is not signed in, so the reply has no link to the Review record. Do not write the record's JSON in the reply.

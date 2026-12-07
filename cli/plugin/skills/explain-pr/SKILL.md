---
name: explain-pr
description: Make a narrated walkthrough video of a PR for its reviewer, as the author on a review call, with the diff in red and green in the order of the request flow. Use when asked to explain a PR, walk a reviewer through a PR, or make a video of a PR.
---

# Explain a PR

The reviewer gets a video in which the author of the PR walks them through the change, as on a review call. The PR is `$ARGUMENTS`. Let `<folder>` be `~/.cache/explain-pr/<slug>`, with `<slug>` a short name of the PR.

## 1. Read the PR

Get the base and head commits, the full diff and the commit list. Find the one request or job that most of the change is on: the **flow**. List the changes that are not on the flow (other paths, downloads, tests).

Done when each hunk of the diff is on the flow or on the list.

## 2. Make the review page

Read the `understand` skill of this plugin, `${CLAUDE_SKILL_DIR}/../understand/SKILL.md`, and follow it for this PR. Then add to the page:

- **Code changes**: the real diff hunks in red and green, in the order of the flow (one group per flow step), not file by file.
- Under each section heading, one line that says what the reader gets from the section.
- One worked example with numbers labelled "made-up numbers". Never show a number from a real store as an example of a different value.
- Flows drawn top to bottom, one step per line, with ↓ between steps. Labels end with a colon (Example:, Problem:, Fix:).
- An item that is not a bug in the PR gets the label "Question for the product owner, not a bug".

Publish the page with the Artifact tool, and give the person the link. Fix each correction that the person gives. A fact corrected on the page is a fact for the video.

Done when the person has no more corrections, or says to go on to the video.

## 3. Write the video beat file

Write `<folder>/beats.json` in the beat-file format of `${CLAUDE_SKILL_DIR}/../same-page/brief.md`, with a `say` line in each beat. Kinds `h1`, `h2`, `term`, `card`, `flow`, `code` and `diagram` work.

Scenes, in this order. All scenes with the same `kicker` are one chapter.

1. **Intro**: what the PR adds, in one sentence; then what you will show, in order.
2. **The new things**: one `term` for each new thing that the reviewer will see (a column, a setting, an endpoint).
3. **The flow**: one `diagram` of the flow, 3 to 6 nodes.
4. **The flow, step by step**: one scene for each flow step that the PR changes: an `h2` "N. <what this step does>", then a `code` beat with the hunks of that step. Code lines start with `+`, `-` or `@@ <file>`. Show 4 to 10 lines; cut the rest.
5. One scene for each change that is not on the flow.
6. **Please check**: what the reviewer must look at, 2 scenes at most. Mark each item: inferred or run, a bug or a question for the product owner. Name the commits that had no review.

Rules for each `say` line:

- Speak as the author: "I added", "Heads up", "Please confirm".
- Say in plain words what the code does. Never read a code name aloud: `share_of` is "which column it is a share of".
- Explain each word the first time a line uses it.
- Give one example with numbers that you say are made up.
- A line can add words for the ear, but no fact that the page does not have.

## 4. Check the narration

1. Read the pstack `unslop` skill, the last version of `~/.claude/plugins/cache/*/pstack/*/skills/unslop/SKILL.md`, and apply it to each `say` line and to the text of each `card`, `term` and `flow`. Keep the greeting, the thanks, the closing question, and the call phrases `Heads up`, `Please confirm` and `Please check`: rules 14, 20 and 22 do not apply to them. Leave `code` beats as they are.
2. Then follow `${CLAUDE_SKILL_DIR}/listener-check.md`. Run it after unslop, because a rewrite can add a word that a listener does not know.

## 5. Render

```sh
uv run --script ${CLAUDE_SKILL_DIR}/../same-page/brief.py <folder>/beats.json --video --by-scene
```

Run it in the background from the repository root. The script reads GSAP from `same_page.gsap` in `.solidtrace.yml`; `${CLAUDE_SKILL_DIR}/../same-page/video.md` tells what to do when that is missing. It writes `same-page.mp4` with one chapter marker per kicker, `narration.md` and `stills/`.

The first render of a 5-minute video takes about 8 minutes on the dev VM and about 2 minutes on an M3 Pro Mac. After that, a changed line renders only its own scene: about 50 s.

Look at each still. When text is cut or items overlap, make the text shorter or split the scene, and render again.

## 6. Give it

```sh
solidtrace artifact add <folder>/same-page.mp4 --caption "PR <n> walkthrough v<N>: <what changed>"
```

Give the person the link. A new version gets a new link: put "replaces <old id>" in the caption.

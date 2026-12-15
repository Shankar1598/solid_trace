---
name: explain-pr
description: Explain a PR to its reviewer, as the author on a review call, in two parts. A narrated video tells the story of the change with diagrams that build up, and no code. A review canvas page walks through the code. Use when asked to explain a PR, walk a reviewer through a PR, or make a video of a PR.
---

# Explain a PR

The reviewer gets two things from the author of the PR, as on a review call:

- **A video** that tells the story of the change: the problem, where the change sits in the system, how the flow changes, and what to check. It shows no code.
- **A review canvas**: an HTML page with the code, in the order to read it, with the files to skip collapsed.

The PR is `$ARGUMENTS`. Let `<folder>` be `~/.cache/explain-pr/<slug>`, with `<slug>` a short name of the PR.

**The goal.** After the video and the canvas, the reviewer can do these four things without help:

1. Tell in their own words what the PR changes and why.
2. Tell where the change sits in the system.
3. Tell the order in which to read the diff: which parts are important to review, and which parts they can skip.
4. Tell what the author wants them to check.

The video gives points 1, 2 and 4, and tells where to start in the canvas. The canvas gives point 3 and the code. The reviewer asks the rest in the chat.

## 1. Read the PR

Get the base and head commits, the full diff and the commit list. Find the one request or job that most of the change is on: the **flow**. List the changes that are not on the flow (other paths, downloads, tests).

Mark each file **Review** or **Skip**. Skip is for a file that a reviewer does not need to read line by line: generated code, a lock file, a rename, code that moved with no change, test data. Give the reason for each Skip. Then put the Review files in the order to read them: the file with the main idea first, then the flow order.

Read the `understand` skill of this plugin, `${CLAUDE_SKILL_DIR}/../understand/SKILL.md`, and do its steps 1 and 2 for this PR: explore with pstack's `teach`, `how` and `why`, and sweep each path that the PR changes. Do not make its page.

Done when each hunk of the diff is on the flow or on the list, and each file is Review or Skip.

## 2. Make the review canvas

Read `${CLAUDE_SKILL_DIR}/../pr-review-canvas/SKILL.md`, and follow it for this PR, with these changes:

- Give it an overview, for its **Overview** section:
  - The parts of the system that the PR touches: one diagram before the PR, and one after it. Mark each part and arrow that the PR adds.
  - The flow before and after the PR, in the same way.
  - One worked example with numbers labelled "made-up numbers". Never show a number from a real store as an example of a different value.
- Its core files are the Review files of step 1, in their order. Its files to skim are the Skip files, with their reasons.
- Labels end with a colon (Example:, Problem:, Fix:). An item that is not a bug in the PR gets the label "Question for the product owner, not a bug".
- Publish the page with the Artifact tool, as its step 3 says for a reviewer on a different machine.

Give the person the link. Fix each correction that the person gives. A fact corrected on the canvas is a fact for the video.

Done when the person has no more corrections, or says to go on to the video.

## 3. Write the video beat file

Write `<folder>/beats.json` in the beat-file format of `${CLAUDE_SKILL_DIR}/../same-page/brief.md`, with a `say` line in each beat. Kinds `h1`, `h2`, `term`, `card`, `flow` and `diagram` work. Use no `code` beat: the code is in the canvas.

Scenes, in this order. All scenes with the same `kicker` are one chapter.

1. **Intro**: the problem that the PR fixes, then what the PR adds, in one sentence each. Then what you will show, in order.
2. **Overview**: where the change sits in the system. Use 2 to 4 `diagram` beats, each with the parts of the beat before and one or two parts more. The first beat shows the system before the PR. The last beat shows the parts that the PR adds, each with the fourth item `"new"`, so the video draws it green and dashed, as added lines in a diff. Do not use `"gap"` for them: it draws red, which a reviewer reads as deleted.
3. **The flow**: the flow before and after the PR, built up in the same way, 3 to 6 nodes in the last beat. Say what each changed step now does, in plain words.
4. **The new things**: one `term` for each new thing that the reviewer will see (a column, a setting, an endpoint).
5. **Please check**: what the reviewer must look at, 2 scenes at most. Mark each item: inferred or run, a bug or a question for the product owner. Name the commits that had no review.
6. **Over to the canvas**: a `card` "Start with:" that names the first Review file and what it does, and a `card` "Skip:" that says which kind of files the canvas collapses.

Rules for each `say` line:

- Speak as the author: "I added", "Heads up", "Please confirm".
- Say in plain words what the code does. Never read a code name aloud: `share_of` is "which column it is a share of".
- Explain each word the first time a line uses it.
- Give one example with numbers that you say are made up.
- A line can add words for the ear, but no fact that the canvas does not have.

## 4. Check the narration

1. Read the pstack `unslop` skill, `skills/unslop/SKILL.md` in the folder that `"${CLAUDE_SKILL_DIR}/../../bin/solidtrace-pstack"` gives, and apply it to each `say` line and to the text of each `card`, `term` and `flow`. Keep the greeting, the thanks, the closing question, and the call phrases `Heads up`, `Please confirm` and `Please check`: rules 14, 20 and 22 do not apply to them.
2. Then follow `${CLAUDE_SKILL_DIR}/listener-check.md`. Run it after unslop, because a rewrite can add a word that a listener does not know. It also checks that a listener gets the points of the goal that the video gives.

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

Give the person the link of the video and the link of the canvas. A new version gets a new link: put "replaces <old id>" in the caption.

---
name: understand
description: "Before a change is planned, show the person how the part of the system that their ask touches works today: the flows as pictures that build up, the gaps that the change must fix, and where to drill down. Built on pstack's teach, how and why."
disable-model-invocation: true
---

# Understand

The person is about to plan a change in a part of the system that they do not know well. Show them how that part works today, so that they can discuss the change with you. The ask is this text: `$ARGUMENTS`. When the text is empty, the ask is the task of this conversation.

The page is a first map, not the whole of it. The person asks for more where they need it. So:

- **Never mislead.** A reader who cannot tell asks. A reader who is wrong builds on it.
- **Do not overwhelm.** Show what the ask needs, and put the rest in **Ask next**.
- People look more than they read. Show each flow as pictures that build up, and keep the words short.

## 1. Explore

Find pstack: the last folder of `ls -d ~/.claude/plugins/cache/*/pstack/*/ 2>/dev/null | sort -V`. Read its `skills/teach/SKILL.md`, and follow it to pick what the person must understand and to run `how` and `why`. The Skill tool does not run them, so read `skills/how/SKILL.md` and `skills/why/SKILL.md` and do what each says. Teach's rules for words and pictures apply. Its reply does not: the page replaces it. Without pstack, explore with one read-only subagent, and read the history of the code that the ask touches yourself.

## 2. Sweep what the ask changes

`how` explains what it finds. The gaps are often in the paths that it does not find. So:

1. Write what the ask changes, in one or two lines.
2. Search the code for every path that touches that today: every writer, every reader, every copy, every way in. Do not stop at the paths that `how` names. Mark each path: does it do what the ask needs, or not? A path that must do it and does not is a **gap**.
3. Pick the views below that the ask touches, 1 to 3, and note the reason for each view that you skip.

| View | It shows |
|---|---|
| Data flow | one request or one job, through the processes and the stores, with real times and values |
| User flow | what a person does, what they see, and what happens behind each action |
| Timing | what runs at the same time, in what order, and what waits and for how long |
| States | the states of one thing, what moves it from one to the next, and what must never happen |
| Data map | what is stored where, which copy is the source of truth, and what updates each copy |
| Ownership | which module or service owns what, and where new code goes |

When the ask touches one file or one short flow, with no gap, stop here: explain it in the chat, the way teach does.

## 3. Write the beat file

Write `~/.cache/understand/<slug>/beats.json`, with `<slug>` a short name of the ask. It has the format of the same-page skill's beat file, with a `"lede"`: one sentence that says what the page explains and for which ask.

```json
{"title": "How sign-in works today", "lede": "...",
 "scenes": [{"kicker": "The parts", "beats": [{"show": {"term": ["Session", "..."]}}]}]}
```

Kinds: `h2` text; `term` [word, meaning]; `flow` [step, step, ...]; `card` [label, text]; `code` [line, ...]; `diagram` {"nodes": [[id, label, note], ...], "edges": [[from, to, label], ...]}, with 3 to 12 nodes and edge labels of 24 characters or fewer. A node or an edge that is missing today, a gap, gets a fourth item `"gap"`. The page draws it red and dashed.

Scenes, in this order. A `kicker` has 3 words or fewer.

1. **Why read this**: a `card` with the ask, and a `card` with what the reader will know after.
2. **The parts**: a `term` for each part or word that a later scene uses, 3 to 7.
3. **One scene for each view that you picked.** Build the picture up: the first `diagram` has 3 parts, and each next `diagram` has all the parts of the one before, plus one part or one path. Use 2 to 4 diagrams. The page draws them as one diagram with Back and Next, marks what each step adds, and lists only new or changed notes. So give a part a new note only when it adds a fact. Each note tells what the part does in this flow, in one sentence. Then give one real case as a `flow` of 3 to 6 steps, each with its time or value.
4. **Gaps and traps**: a `card` for each gap that the change must fix. Then a `card` for each trap that would make a plan wrong, 6 at most: a fact about this code that a reader does not expect. Give each its real value.
5. **Why it is this way**: a `card` for each reason that the record gives, with `why`'s confidence words ("the commit says", "inferred"), and no commit hashes. Leave the scene out when the record gives no reason.
6. **Where to read**: a `code` beat with 3 to 5 lines, each `path:line  what is there`.
7. **Ask next**: a `code` beat with 3 to 5 lines, each a question that the person can ask: `/pstack:how ...` or `/pstack:why ...`. Put the traps and details that you left out here.

Rules for the words. Follow the `wait-what` skill, as the same-page skill does.

- Explain each word the first time that an item uses it, or do not use it.
- One idea in each item, 30 words or fewer. Aim for 1,000 visible words or fewer on the page, diagrams not counted.
- Write "all", "only", "every", "never" or "no" only when the sweep proved it. When a list can be incomplete, say so.
- Mark each fact that you inferred, and did not read in the code, "(inferred)".

## 4. Make the page

Run `python3 ${CLAUDE_SKILL_DIR}/../same-page/brief.py ~/.cache/understand/<slug>/beats.json --out ~/.cache/understand/<slug>/understand.html`. It writes the page in less than a second. A beat file error stops it with a message: fix the beat and run it again.

## 5. Check it with a fresh reader

Start a subagent with no context of this conversation, and give it this task:

> Read `~/.cache/understand/<slug>/understand.html`. It explains how a part of a system works today, before a change. You know the language and the usual tools, but nothing about this code base: do not read other files, and do not search the disk or the web. Each diagram is inline SVG. A part with `data-step="N"` shows from step N of its Back and Next buttons, and a part with the class `gap` is drawn red and dashed: it is missing today.
> 1. In your own words, describe each flow on the page: what happens, step by step.
> 2. List each word or name that the page uses and does not explain.
> 3. List each item that you could read in two ways, or that seems to disagree with another item.
> 4. List the 3 questions that you would ask next.

Compare its step 1 with what you meant. Each difference, and each item of steps 2 and 3, points to a beat to fix: a difference means the page misleads. Fix them, and make the page again. Merge its questions into **Ask next**. When step 1 had a difference, check again with a new subagent, 2 checks at most.

## 6. Give it

Give the person the path of `understand.html`, in one or two lines about what it shows. Then the gaps, one line each. Then offer to answer what they ask next.

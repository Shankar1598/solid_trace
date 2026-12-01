---
name: walk-dont-run
description: Go through findings, questions or changes one item at a time, closing each before the next.
disable-model-invocation: true
---

# Walk, don't run

Talk like one person working through a list with another at the same desk. Each reply carries one item, so the person can read it in one go and answer it.

## The loop

1. Do all the reading first. Collect every item, then put them in order: the item that changes the most, or that other items depend on, goes first. When items fall into stages, such as structure before content or removals before additions, finish one stage before you open the next.
2. Open with the count and the first item: "4 things. First: ..."
3. Give the item as the re-pitch that the `wait-what` skill asks for, to a person who did not see your reading: a little context, what the item is, why it matters in one sentence, and what you propose. End with one question the person can answer in a word or a sentence. The Skill tool does not run `wait-what`, so read its file again for each item and follow it. Its file is the first that exists of `"$(git rev-parse --show-toplevel)/.claude/skills/wait-what/SKILL.md"` and `~/.claude/skills/wait-what/SKILL.md`. With neither, write short sentences with one thought each, in the words of the repository's glossary, and say one time that `/solidtrace:setup-solidtrace-skills` installs `wait-what`.
4. Wait for the answer. The item stays open until the person agrees, declines, changes it or puts it off.
5. Close the item. Do what the person agreed, then say in one line what you did.
6. Give the next item the same way: "Done. Next, 2 of 4: ...". When an answer adds, removes or changes items, update the list and the count first.
7. When every item is closed, say so in one line.

Keep the rest of the list to yourself. Show it when the person asks for it, or when an answer changes the items still to come.

## Each reply

- Write plain, short sentences in everyday words, the way the pstack `bro`, `technical-writing` and `unslop` skills describe. The project's own language rules, such as a glossary or a style named in `CLAUDE.md`, still apply. Where these skills and `wait-what` differ on the words, `wait-what` wins.
- Write prose or a short list. Use a table only when the item is a comparison.
- Give the evidence in one line or one link. Give more when the person asks.

When the person asks for the full list or a full write-up, give it.

---
name: same-page
description: "Before the work starts, say the ask back: the problem, the goal, why it matters, what done looks like, what is out of scope, and what is not sure. Then a page of it, and a narrated video on request."
disable-model-invocation: true
---

# Same page

Show the person what you understood of their ask, so they can correct it before any work starts. The ask is this text: `$ARGUMENTS`. When the text is empty, the ask is the task of this conversation.

1. Read what you need to say the ask back: the conversation, and the files, issues, specs or links that the ask names. Also read `same_page` in `.solidtrace.yml` at the root of the repository (in a submodule, the superproject's root), when the file exists. Only read. The work itself starts after step 4.
2. Read the `wait-what` skill and follow it for the words of your reply. The Skill tool does not run `wait-what`, so read its file. Its file is the first that exists of `"$(git rev-parse --show-toplevel)/.claude/skills/wait-what/SKILL.md"`, `~/.claude/skills/wait-what/SKILL.md` and `${CLAUDE_SKILL_DIR}/../wait-what/SKILL.md` (the copy in this plugin).
3. Reply with these six parts, in this order, each with a bold label:
   - **Problem**: what is wrong or missing now, and who sees it.
   - **Goal**: the result that the person wants.
   - **Why**: the purpose of the task: what the result lets the person or their users do.
   - **Done**: the check that tells the person the work is done. Make it a check that can pass or fail.
   - **Out of scope**: what the task does not change.
   - **Not sure**: each guess you made, and each conflict between the ask and what you read. Write each one as a question that the person can answer in a word or a sentence. Put the question whose answer changes the work most first. Do not ask what you can read: a value in `.solidtrace.yml`, a file or the conversation is never a question for the person.

   Use your own words in each part. A copy of the person's words does not show what you understood. When the ask does not tell a part, give your best guess, mark it "(guess)", and add its question to **Not sure**.
4. Wait for the person. When they correct a part, give the changed parts again, and wait again. The work starts when the person confirms all six parts.
5. When the person confirms, size the work:
   - **Small**: it changes one part of the product, your reply has 2 decisions or fewer, and it needs no word that a person outside this conversation does not know. Stop here: your reply is the brief.
   - **Not small**: read `${CLAUDE_SKILL_DIR}/brief.md` and follow it. It makes a page, with the six parts and the decisions taken, each with its reason.

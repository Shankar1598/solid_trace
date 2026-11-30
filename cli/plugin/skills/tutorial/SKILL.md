---
name: tutorial
description: A short introduction to the skills of the SolidTrace plugin, to pstack and /pstack:poteto-mode, and to /pstack:poteto-help for questions. Use when the person is new to the plugin, or asks which skill to use.
disable-model-invocation: true
---

# Tutorial

Give the person a short introduction. Do no other work, and start no skill.

## 1. Check the state

Run `ls -d ~/.claude/plugins/cache/*/pstack/*/ 2>/dev/null | sort -V | tail -1`. When it gives no folder, pstack is not installed. Then, in the introduction, say once that `/solidtrace:setup-solidtrace-skills` installs it, and that `/solidtrace:autobuild` stops without it. When pstack is installed, say nothing about it.

## 2. Give the introduction

Write it in your words, in this order, in at most 50 lines. When the person typed words after the command, answer them first, with the part below that fits, and then give the rest in short.

**The SolidTrace skills.** One line for each. Give the command as the person types it.

| Command | When to use it |
| --- | --- |
| `/solidtrace:setup-solidtrace-skills` | Once. It installs pstack, sets up its models, and installs `/wait-what` and `deslop`, for this repository or for you. Start a new session after it. |
| `/solidtrace:code-review` | After each step of a feature. Focused reviewers find problems, and the agent records each decision. |
| `/solidtrace:deep-review` | Before a big PR. Several models try to break the whole branch, and only the findings that a run proves stay. |
| `/solidtrace:prove-it` | Before a PR. It proves the change with the repository's verification skill and gives links to the screenshots and videos. |
| `/solidtrace:open-pr` | When the branch is done. It runs the final review, pushes the branch and opens the PR, with the record of the review. `open-pr local` writes a local PR. |
| `/solidtrace:update-pr` | When the PR gets comments or a check fails. You approve each fix, and it replies to each comment. |
| `/solidtrace:try-pr <PR>` | To try a PR. It starts the dev stack of the PR in its own worktree. `try-pr done <PR>` stops it. |
| `/solidtrace:autobuild` | To build a spec or a task end to end with no more input. It runs poteto-mode, a code-review after each ticket, and open-pr at the end. |
| `/solidtrace:beta-pr-review-canvas <PR>` | Beta. It makes an HTML page that walks a reviewer through a PR. |

**The main workflow.** Give it more space than the table:

1. Decide what to build with the agent in the chat, or write the design doc.
2. Run `/solidtrace:autobuild`. It builds what you decided, with a code-review after each ticket, and opens the PR with no more questions.
3. For a small or very simple task, add `skip deep review`, such as `/solidtrace:autobuild skip deep review`. The deep review in open-pr takes the most time and tokens, and a small change seldom needs it.
4. Read the PR. Run `/solidtrace:update-pr` for each round of comments.

For work by hand: build with `/pstack:poteto-mode`, `/solidtrace:code-review` after each step, `/solidtrace:prove-it`, then `/solidtrace:open-pr`.

**pstack.** A plugin of engineering skills. It makes the agent find the smallest change, prove that it works, and review its work. Tell the person:

- `/pstack:setup-pstack` sets the model and the reasoning budget for each role. A smaller budget uses fewer tokens.
- `/pstack:poteto-mode <goal>` starts a task. It picks a playbook (bug fix, feature, refactoring and more) and follows its steps. Give the goal and how to know that it is done. Do not give a list of skills.
- Use poteto-mode for work that needs care. For a small question, ask with no command, because poteto-mode starts subagents and uses more tokens.

Give one example prompt, such as `/pstack:poteto-mode The sign-in page gives a 500 when the email has a space. Done when a test shows the bug, and passes after the fix.`

**Questions.** `/pstack:poteto-help <question>` answers a question about pstack: setup, which skill or playbook fits a task, and what to do when a run goes wrong. It gives a prompt to send and does not start the work. For a question about a SolidTrace skill, ask in the chat, or open its `SKILL.md` in the plugin.

End with one line: `/solidtrace:tutorial` gives this again.

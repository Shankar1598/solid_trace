---
name: tutorial
description: A short tutorial. Set up the SolidTrace skills, build a first change with /solidtrace:autobuild, and learn when to skip the deep review. Use when the person is new to the plugin.
disable-model-invocation: true
---

# Tutorial

Give the person the tutorial below, as written. Do no other work, and start no skill.

Before you give it, run `ls -d ~/.claude/plugins/cache/*/pstack/*/ 2>/dev/null | sort -V | tail -1`. When it gives a folder, pstack is installed. Then replace step 1 with one line: "Step 1 is done. pstack is installed."

When the person typed a question after the command, answer it first in one or two sentences, then give the tutorial.

---

## Build your first change with autobuild

In this tutorial, you set up the skills, and then you let `/solidtrace:autobuild` build a change and open its PR.

### 1. Set up the skills, one time

Type:

```
/solidtrace:setup-solidtrace-skills
```

It asks if the setup is for this repository or for you. Then it installs pstack, asks you for a reasoning budget, and installs the `/wait-what` and `deslop` skills. At the end, you see one line for each part, such as `pstack: installed`.

Start a new Claude Code session. A running session does not load new skills.

### 2. Decide what to build

Tell the agent in the chat what you want, and talk until you agree on it. For a bigger change, ask the agent to write a design doc, and read it.

You are ready when the agent can say what it will build, and how you will know that it works.

### 3. Run autobuild

Type:

```
/solidtrace:autobuild
```

Autobuild builds what you agreed on in step 2. It splits the work into tickets, does a code review after each ticket, and fixes the findings. At the end, it does the final review and opens the PR. It asks you no questions.

When it is done, you see the PR link, the review result of each ticket, and the findings that it kept open for you.

### 4. Skip the deep review for a small change

The deep review is part of the final review. Many models try to break the full branch. It uses the most time and tokens of the run.

For a small or simple change, skip it:

```
/solidtrace:autobuild skip deep review
```

Skip it for a one-file fix, a text or style change, or a small config change. Keep it when the change touches many files, data, money, security, or code that runs at the same time as other code. Autobuild skips it by itself when the change has only docs or tests.

### 5. Close the PR

Read the PR. The **Check these before you merge** part lists the findings that need your decision. When the PR gets comments or a check fails, type:

```
/solidtrace:update-pr
```

It shows each comment with its opinion. It fixes only what you approve, and it replies to each comment.

### When you are stuck

Ask pstack:

```
/pstack:poteto-help <your question>
```

It tells you which skill fits, and gives you a prompt to send. To see this tutorial again, type `/solidtrace:tutorial`.

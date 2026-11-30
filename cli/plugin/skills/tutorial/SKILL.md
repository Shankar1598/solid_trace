---
name: tutorial
description: A short tutorial. Set up the SolidTrace skills, plan a change, build it with /solidtrace:autobuild, see what it records and how it opens the PR, and ask /pstack:poteto-help a question. Use when the person is new to the plugin.
disable-model-invocation: true
---

# Tutorial

Give the person the tutorial below, as written. Do no other work, and start no skill.

Before you give it, run `ls -d ~/.claude/plugins/cache/*/pstack/*/ 2>/dev/null | sort -V | tail -1`. When it gives a folder, pstack is installed. Then replace the body of step 1 with one line: "Step 1 is done. pstack is installed."

When the person typed a question after the command, answer it first in one or two sentences, then give the tutorial.

---

## Build your first change with autobuild

In this tutorial, you set up the skills, plan a change, and let `/solidtrace:autobuild` build it and open its PR.

### 1. Set up the skills, one time

Type:

```
/solidtrace:setup-solidtrace-skills
```

It asks if the setup is for this repository or for you. Then it installs pstack, asks you for a reasoning budget, and installs the `/wait-what` and `deslop` skills. At the end, you see one line for each part, such as `pstack: installed`.

Start a new Claude Code session. A running session does not load new skills.

### 2. Plan the change

Tell the agent in the chat what you want. Talk until you agree on what to build. For a bigger change, ask the agent to write a design doc, and read it before you go on.

The plan is ready when the agent can say what it will build, and how you will know that it works.

### 3. Start autobuild

Type:

```
/solidtrace:autobuild
```

Autobuild builds the plan from step 2. It asks you no questions. It splits the work into tickets, does a code review after each ticket, and fixes the findings. At the end, it does the final review and opens the PR.

When it is done, you see the PR link, the review result of each ticket, and the findings that it kept open for you.

### 4. What autobuild records, and the PR

Each review writes its findings into your Agent session, with the decision on each finding: fix, dispute, defer, or ask you. The final review adds the fixes, and the problems that the reviews missed. Together, they make the **Review record** of the PR. The Agent session uploads to SolidTrace, and the Review record shows in Console.

Autobuild then pushes the branch and opens the PR. The PR body tells the reviewer what changed and where to look. It links to the Review record, and to the screenshots and videos that prove the change.

To keep the PR on your machine, type:

```
/solidtrace:autobuild use local pr
```

It pushes nothing. It writes the PR to `solidtrace-pr/<branch>.md` in the Git folder of the repository, so you can read it before it goes out.

### 5. Skip the deep review for a small change

The deep review is part of the final review. Many models try to break the full branch. It uses the most time and tokens of the run.

For a small or simple change, skip it:

```
/solidtrace:autobuild skip deep review
```

Skip it for a one-file fix, a text or style change, or a small config change. Keep it when the change touches many files, data, money, security, or code that runs at the same time as other code. Autobuild skips it by itself when the change has only docs or tests.

### 6. Close the PR

Read the PR. The **Check these before you merge** part lists the findings that need your decision. When the PR gets comments or a check fails, type:

```
/solidtrace:update-pr
```

It shows each comment with its opinion. It fixes only what you approve, and it replies to each comment.

### 7. Ask poteto-help when you are stuck

Type `/pstack:poteto-help` and your question in plain words. For example:

```
/pstack:poteto-help which skill do I use to find why a page is slow?
```

It tells you which skill or playbook fits, and gives you a prompt to send. It does not start the work.

To see this tutorial again, type `/solidtrace:tutorial`.

---
name: tutorial
description: A short tutorial. Check that pstack is installed, plan a change, build it with /solidtrace:autobuild, see what it records and how it opens the PR, and ask /pstack:poteto-help a question. Use when the person is new to the plugin.
disable-model-invocation: true
---

# Tutorial

Give the person the tutorial below, as written. Do no other work, and start no skill.

Before you give it, run `solidtrace-pstack`. When it gives a folder, pstack is installed. Then replace the body of step 1 with one line: "Step 1 is done. pstack is installed."

When the person typed a question after the command, answer it first in one or two sentences, then give the tutorial.

---

## Build your first change with autobuild

In this tutorial, you check that pstack is installed, design a change, and let `/solidtrace:autobuild` build it and open its PR.

### 1. Install pstack, one time

pstack is not installed. The setup command on Console's capture setup page (Settings → Agent sessions → Capture setup) installs it with the SolidTrace plugin. Run that command again in a terminal. Then run `/reload-plugins` in Claude Code, or start a new session. A running session does not load new plugins until then.

The SolidTrace plugin has its own copies of the `/wait-what` and `deslop` skills, so you do not install them.

### 2. Design the change

Settle the design first: the shape of the change. For a large change, then ask for the plan: the steps that build the design, each with a check. Use pstack for both.

For a small change (one or two files), ask poteto-mode for a design, and stop it before it builds:

```
/pstack:poteto-mode add a Copy link button to the order page. Done when a test clicks it and finds the link on the clipboard. Show me the design first, and change no code yet.
```

For a large change, such as a new feature or a change to many modules, settle the design with architect:

```
/pstack:architect email reminders for unpaid invoices
```

Architect traces each part of the system that the change touches. It sketches two shapes for the change (types, signatures, and modules) and picks one. When you agree on the design, ask for the plan:

```
/pstack:poteto-mode write the plan for this design
```

It writes the plan and does not build it.

Read the design and the plan, and talk with the agent until you agree. You are ready when the agent can say what it will build, and how you will know that it works. Keep the same session for step 3, because autobuild builds the newest design or plan of the conversation.

### 3. Start autobuild

Type:

```
/solidtrace:autobuild
```

Autobuild builds the design or the plan from step 2. It asks you no questions. It splits the work into tickets, does a code review after each ticket, and fixes the findings. At the end, it does the final review and opens the PR.

When it is done, you see the PR link, the review result of each ticket, and the findings that it kept open for you.

Autobuild expands your command into a pstack prompt. It runs as if you typed:

```
/pstack:poteto-mode <your design or plan> as an autonomous run, with the feature playbook for each ticket, and verify your work
```

Then it adds these rules:

- It builds on one feature branch from your current branch, with each ticket in its own worktree. It pushes nothing before the PR, and it merges nothing. You merge.
- For each ticket, it writes the tests that say what done is, then a Sonnet subagent builds the ticket. A script checks that the builder did not change or skip those tests, and a second Sonnet subagent runs the check in the real app. A ticket that fails twice on Sonnet goes to Opus.
- After each ticket, it runs `/solidtrace:code-review` on the ticket's commits.
- At the end, it runs `/solidtrace:open-pr unattended`, or `/solidtrace:open-pr local unattended` for a local PR.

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

Read the PR and its evidence. The **Blast Radius** section says what the change can break, and lists the findings that need your decision. When something looks wrong, fix it yourself, or ask your agent to fix it. Then type what you fixed, and what is still to fix:

```
/solidtrace:update-pr I changed how the two kinds of pins merge. Also fix the empty state of the list.
```

It fixes what is still to fix, reviews the new commits, pushes, and adds the fixes to the PR body and the Review record as **Fixed after human review**. It does not read or answer the comments on the PR: to work on a comment, ask your agent.

### 7. Ask poteto-help when you are stuck

Type `/pstack:poteto-help` and your question in plain words. For example:

```
/pstack:poteto-help which skill do I use to find why a page is slow?
```

It tells you which skill or playbook fits, and gives you a prompt to send. It does not start the work.

To see this tutorial again, type `/solidtrace:tutorial`.

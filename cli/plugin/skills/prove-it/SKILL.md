---
name: prove-it
description: Prove the change of this session. Pick the verification skill that fits the change, run it, upload its screenshots, videos and HTML pages to SolidTrace as Artifacts, and reply with each claim, its result and the links.
disable-model-invocation: true
---

# Prove it

The person typed this command to see proof that the change of this session works. Do the steps without asking. `$ARGUMENTS` can name what to prove, a verification skill to use, or both. The person's words win over your choice.

## 1. Name the claims

The change is what this session built: the work in the conversation, the uncommitted changes (`git status`, `git diff HEAD`), and the commits of the branch (`git log <base>..HEAD`, with `<base>` the remote's default branch). When the session committed on the base branch, or the range is empty, use the commits that this session made. Write each behavior that the change adds or changes as one claim that a run can prove false, in the words of what a user sees or gets. For example: "The Review records list shows the newest PR first", not "the sort works".

Done when: each behavior that a user or an operator sees change has a claim. A small behavior that you do not drive is a claim with the result **Not proved**, and why.

## 2. Pick the verification skill

Read the skill list of this session. Pick the skill whose description says that it proves a change in the running app, for the surfaces that the claims touch. Prefer the repository's own skill (in `.claude/skills/`) to a general one. For example, in SolidTrace it is `verify-solidtrace`. With no such skill, use Claude Code's `run` skill. With neither, prove each claim with the repository's tests and its own commands, as its `CLAUDE.md`, `AGENTS.md` or README says.

Say in one line which skill you picked and why, then go on.

## 3. Run it

Before a step that takes minutes, such as the start of a stack, tell the person in one line. Run the skill with the Skill tool, on the claims of step 1. The Skill tool loads the session's copy of the skill: run its helper from the checkout of the change, as the skill says for a worktree. Run the repository's tests that cover a claim too, next to the skill. To drive a state that the skill's tools do not reach, such as a tooltip on hover, write a script in the session's scratchpad, not in the repository. Change no file of the repository. For each claim that a screen shows, take a screenshot, or a video for a claim about a flow of steps. Prove the change that is there: when a claim fails, record the failure and go on to the next claim. The person decides the fix.

Done when: each claim has a result (passes, fails, or not proved, with why), and the files and the command output that show it.

## 4. Upload the screenshots, videos and pages

Upload them as `open-pr/SKILL.md` › Write the PR › **The Artifacts** says (`${CLAUDE_SKILL_DIR}/../open-pr/SKILL.md`), with three changes. Where that part says this PR, read the claims of step 1. Upload the files that show a failure too, with a caption that starts `Fails:`. Keep each link for the reply, not for a PR body.

Upload only images, videos and HTML pages. A claim that only text proves, such as a test run or a command's output, gets no link: its proof goes in the reply.

## 5. Reply

For each claim, in the order of step 1:

- the claim and its result: **Passes**, **Fails** or **Not proved**;
- the links of its files, when it has files, as `[Screenshot: <caption>](<link>)`, `[Video: <caption>](<link>)` or `[Page: <caption>](<link>)`;
- the text proof: the command that ran, and the lines of its output that show the result, in a code block of at most 15 lines.

Start the reply with the skill that ran and the count of claims that pass. End it with each upload that failed, with its file and the error that the command printed.

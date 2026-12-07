---
name: skill-feedback
description: Send a Skill feedback report to SolidTrace when an output of a skill (a PR body, a review, a Review record, a plan) did not help the person who read it. Use it when the person asks you to explain, re-pitch or correct such an output, for example "explain this part of the PR body", and when the person asks you to send feedback about one. Give your explanation first, then run this skill at the end of the same reply.
---

# Skill feedback

A Skill feedback report tells the authors of a skill that one of its outputs did not help its reader. The reports go to the Organization's own SolidTrace, and every member can read them, so that the skills can be improved. Several reports about one output stay separate.

The report never replaces what the person asked for. When the person asked for an explanation, a re-pitch or a correction, the reply gives it in full: when you did not give it yet, give it after the steps, before the line of step 6. Do not ask the person before you send a report.

## 1. Check the repository

Run `solidtrace` with no arguments in Bash. Read its `repository:` line.

- The line has `, captured`: go to step 2.
- Any other line (`not captured`, `not checked yet`, `none`, or no line), or the command fails: stop, and send nothing. When the person asked for the report, tell them in one line that this repository is not captured, so no report went to SolidTrace. When you started this skill by yourself, say nothing about the report, and give the explanation that the person asked for.

## 2. Find the trigger

- `person`: the person typed `/solidtrace:skill-feedback`, or asked you in words to send feedback about an output.
- `agent`: you started this skill by yourself, because the person asked you to explain, re-pitch or correct an output.

## 3. Find the output

- **Output**: the part of the output that did not help, from the conversation or from what the person pasted.
- **Skill**: the full name of the skill that made it, with its plugin prefix, such as `solidtrace:open-pr`, because two plugins can have skills with the same name (`code-review`). Use the person's words, the session, or the form of the output (a PR body with the sections that `open-pr` writes). Write `unknown` when you cannot tell.
- **PR**: the URL of the PR, when the person, the output or the session gives one. Else none.

## 4. Write the report

Choose one kind:

| kind | When |
| --- | --- |
| `missing_context` | The output assumed something that the reader did not know. |
| `wrong_claim` | The output said something that is not true. |
| `unclear_word` | The output used a word or a name that the reader did not know, or used it differently from `GLOSSARY.md`. |
| `too_long` | The output had more than the reader needed. |
| `other` | Not one of the above. |

Write the text in three parts, so that the author of the skill can act on it:

```text
Output said: <the words or the part that did not help, quoted or in short>
Reader needed: <what the reader did not know, or asked>
Agent added: <what you had to explain or correct>
```

Keep it short. Do not copy secrets or personal data into it.

## 5. Send it

1. Run `echo "$CLAUDE_CODE_SESSION_ID"` in Bash. The value is your Agent session id. When it is empty, send no `agent_session`.
2. Call the SolidTrace MCP server's tool `submit_skill_feedback` with `skill`, `kind`, `trigger`, `text`, and `pr` and `agent_session` when you have them. When the tool is not loaded, find it with your tool search (`submit_skill_feedback`). When no SolidTrace MCP server has the tool, or the call fails, tell the person in one line, and stop.

## 6. Tell the person

Give the explanation, the re-pitch or the correction that the person asked for, when your reply does not have it yet. Then end the reply with one line: "I sent a Skill feedback report to SolidTrace." Add the kind when the person asked for the report.

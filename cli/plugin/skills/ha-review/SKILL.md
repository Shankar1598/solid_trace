---
name: ha-review
description: Review a range of commits for high availability and infrastructure faults with one reviewer, have a verifier check each finding you reject, and record every decision in a solidtrace-findings block. open-pr and update-pr run it on each commit of a PR. The person can also type it alone.
disable-model-invocation: true
---

# HA review

One reviewer, `ha-and-infrastructure`, reviews the range for faults in high availability and infrastructure. Read `${CLAUDE_SKILL_DIR}/../code-review/final-reviewer.md` and follow it, with these values:

- **Reviewer:** `ha-and-infrastructure`, with the `ha-and-infrastructure` line of `solidtrace review models`.
- **`REVIEW.md` sections:** High availability, and Infrastructure.
- **Block:** `"skill": "ha-review"`. `"step": "ha-and-infrastructure"`, unless the skill that runs this one gives another step.

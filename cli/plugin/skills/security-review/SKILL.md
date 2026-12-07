---
name: security-review
description: Review a range of commits for security faults with one reviewer, have a verifier check each finding you reject, fix, and review the fix diff once more, with every decision in a solidtrace-findings block. open-pr and update-pr run it last on each commit of a PR. The person can also type it alone.
disable-model-invocation: true
---

# Security review

One reviewer, `security`, reviews the range for security faults. Each fix can add a new fault, so a caller runs this skill after its other reviews and fixes. Read `${CLAUDE_SKILL_DIR}/../code-review/final-reviewer.md` and follow it, with these values:

- **Reviewer:** `security`, with the `security` line of `solidtrace review models`.
- **`REVIEW.md` section:** Security.
- **Block:** `"skill": "security-review"`. `"step": "security"`, unless the skill that runs this one gives another step.

**The second round.** When a fix of step 4 of `final-reviewer.md` changed code, run the reviewer once more on the fix diff only (`git diff <the head before the fixes>..HEAD`), with the same values. Then stop: there is no third round. Decide its findings and record its block, but do not ask the person. Fix the findings that you decide to fix, and commit them as that step 4 says. In your reply, list these fixes as fixed after the last review, and list what is still open, for the PR body.

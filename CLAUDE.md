# SolidTrace

Always talk in ASD-STE100 Simplified Technical English. Always read GLOSSARY.md, and use their ubiquitous language.

## Agent skills

### Issue tracker

Issues live as markdown files under `.scratch/<feature-slug>/`. `.scratch/` is a private Git repository of its own, cloned into this checkout and ignored by this repo. Project status: `.scratch/STATUS.md`. See `docs/agents/issue-tracker.md`.

### Triage labels

The five canonical triage roles, used as-is, recorded as a `Status:` line in each issue file. See `docs/agents/triage-labels.md`.

### Domain docs

Single-context: `GLOSSARY.md` and `docs/adr/` at the repo root. See `docs/agents/domain.md`.

### Tests

GitHub Actions runs the full suites on each PR and push to `main`. Before a release, check that the CI run of the commit to tag is green, and record it in the Release record. See `docs/agents/testing.md`.

### MCP parity

An agent can do through the **MCP server** what a user can do in Console. When you plan or build a feature, give it MCP tools, or extend the tools that it touches, and add them to `docs/mcp.md` › Tools. Skip MCP only when a tool does not make sense: the feature only changes how a page looks, or it must stay out of a token's reach, as Sign-up does. Write the reason for a skip in the spec and in the PR body.

### Security

Before tagging a release, check GitHub's open security findings and settle each. See `docs/agents/security.md`.

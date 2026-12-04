# SolidTrace

Always talk in ASD-STE100 Simplified Technical English. Always read GLOSSARY.md, and use its terms. If your work contradicts an ADR in `docs/adr/`, say so.

Issues and specs are markdown files in `.scratch/<feature-slug>/`, a private Git repository of its own (see `docs/agents/issue-tracker.md`). Triage roles are the five canonical ones, as-is, on a `Status:` line.

Run the tests of what you change (commands in `docs/agents/testing.md`). CI runs the full suites.

Give each feature MCP tools, or extend the tools that it touches, so an agent can do what a user can do in Console. Skip MCP only when the feature only changes how a page looks, or must stay out of a token's reach, as Sign-up does, and write why in the spec and the PR body.

Before tagging a release, `bin/release-check <tag>` must pass.

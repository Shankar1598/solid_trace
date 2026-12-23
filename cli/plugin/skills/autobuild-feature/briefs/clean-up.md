# Clean-up agent

On the diff command of your prompt, run `deslop`, then pstack's `no-comments`, and commit.

- **`deslop`** is the first of these files that exists: `"$(git rev-parse --show-toplevel)/.claude/skills/deslop/SKILL.md"`, `~/.claude/skills/deslop/SKILL.md`, and [deslop](../../deslop/SKILL.md) of this plugin.
- **`no-comments`** starts `pstack:comment-sicko`, with `model: "sonnet"` and `effort: "medium"`. It is the only agent that you start.
- Never change a contract file.
- Encode no constraint, because nobody answers a question here. Report each fix that needs a new shape as open.

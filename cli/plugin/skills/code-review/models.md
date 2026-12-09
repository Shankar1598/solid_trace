# Models for each role

Run `solidtrace review models` one time. It prints one line for each role, `<role> <model> <effort>`, and one line `deep-review[<n>] <model> <effort>` for each adversary. Each time you spawn a role, pass the `model` and the `effort` of its line, and write these values in the block. When a line has no effort (only `sessions` can), do not pass `effort`. When a line says `inherit`, the model is your own alias. Tell the person each line that the command writes on stderr.

The repository can set the model and effort of each role in `.solidtrace/review.toml` at its root. A role with no line, or a repository with no file, uses the default below.

```toml
[models]
bugs-and-spec = "inherit high+"
tests = "inherit"
code-quality = "sonnet high"
verifier = "inherit"
ha-and-infrastructure = "inherit"
security = "inherit"
deep-review = ["opus xhigh", "opus xhigh", "opus xhigh"]
record = "sonnet medium"
sessions = "haiku"
acceptance = "sonnet high"
```

Each value is a model alias (`opus`, `sonnet`, `haiku` or `fable`) and an optional effort (`low`, `medium`, `high`, `xhigh` or `max`). An effort with `+`, such as `high+`, is that effort or this session's effort, the higher of the two. `inherit` is this session's model. `deep-review` is a list: one adversary for each entry.

| Role | Default | Used by |
|---|---|---|
| `bugs-and-spec` | `inherit high+` | code-review |
| `tests` | `inherit` | code-review |
| `code-quality` | `sonnet high` | code-review |
| `verifier` | `inherit` | code-review, ha-review, security-review, update-pr |
| `ha-and-infrastructure` | `inherit` | ha-review (open-pr and update-pr run it) |
| `security` | `inherit` | security-review (open-pr and update-pr run it) |
| `deep-review` | `["opus xhigh", "opus xhigh", "opus xhigh"]` | deep-review (open-pr and update-pr run it) |
| `record` | `sonnet medium` | open-pr, update-pr |
| `sessions` | `haiku` | open-pr, update-pr |
| `acceptance` | `sonnet high` | open-pr (the checker of its Acceptance step) |

## When the CLI does not know `review models`

An older CLI exits 2 and lists the review commands that it knows. Then find each role's value in `.solidtrace/review.toml`, else use the default above. For `inherit`, the model is this session's alias. The effort is the effort of the value. For an effort with `+`, it is that effort or the output of `echo "$CLAUDE_EFFORT"`, the higher of the two (`low`, `medium`, `high`, `xhigh`, `max`, from low to high). For `inherit` with no effort, it is the output of `echo "$CLAUDE_EFFORT"` (run it once; `high` when it prints nothing). For a model with no effort, it is `high`. In the block, write the alias and the effort that you passed, never `default`. The `sessions` role is the one exception: pass its alias as `model`, and pass `effort` only when its value has one.

A value that is not valid, such as an unknown alias, uses the default. Say so in your reply.

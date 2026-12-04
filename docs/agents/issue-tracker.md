# Issue tracker: local Markdown

- `.scratch/` is a private Git repository, cloned into the root of the main checkout and ignored by this public repo. Never add a `.scratch/` file to this repo. Commit with `git -C .scratch add -A && git -C .scratch commit -m "<message>" && git -C .scratch push`.
- Worktrees have no `.scratch/`. An agent in a worktree reads tickets at the main checkout's absolute path, or from its brief. Only a session in the main checkout commits to the tracker.
- One feature per directory, `.scratch/<feature-slug>/`; its spec is `spec.md`; one file per ticket at `issues/<NN>-<slug>.md`, numbered from `01`.
- Each ticket has a `Status:` line near the top: `needs-triage`, `needs-info`, `ready-for-agent`, `ready-for-human`, `claimed`, `open`, `resolved` or `wontfix`. Done is `resolved` or `wontfix`. Comments go at the bottom under `## Comments`.
- `.scratch/STATUS.md` has per-effort counts, the next ticket and a last-session note. Update it when a `Status:` line changes and at the end of a session. It links to tickets; it does not copy them.
- "Publish to the issue tracker" means: make a file under `.scratch/<feature-slug>/`. "Fetch the ticket" means: read the file at the path you were given.

## Wayfinding (`/wayfinder`)

- The map is `.scratch/<effort>/map.md` (Notes, Decisions so far, Fog). Child tickets are `.scratch/<effort>/issues/NN-<slug>.md`, with a `Type:` line (`research`, `prototype`, `grilling` or `task`).
- `Blocked by: NN, NN` near the top: unblocked when each listed ticket is `resolved`.
- Frontier: open, unblocked, unclaimed tickets; the lowest number first. Claim: set `Status: claimed` and save before any work.
- Resolve: append the answer under `## Answer`, set `Status: resolved`, then add a gist and a link to the map's Decisions so far.

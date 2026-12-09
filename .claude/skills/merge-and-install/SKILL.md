---
name: merge-and-install
description: Merge a finished branch that changes the CLI or the plugin into main, then install that main on this VM in place (the solidtrace CLI and the plugin's cache folder).
disable-model-invocation: true
---

# Merge and install

Merge one branch into `main`, then make this VM run that `main`: the `solidtrace` CLI in `~/.local/bin` and the plugin in the Claude Code cache. `claude plugin update` sees nothing new while `plugin.json` keeps the same version, so this skill copies the files in place.

**Arguments** (`$ARGUMENTS`): the branch, else the branch of this session's worktree. `push` also pushes `main` to `origin`. Without `push`, `main` stays local, and the final reply says so.

## 1. Check the branch

- The branch is not `main`, and its worktree is clean. Find its worktree with `git worktree list`. With changes that are not committed, stop and list them.
- The branch has commits that `main` does not have (`git log --oneline main..<branch>`). With none, skip to step 3.
- Run the tests that cover the changed files. `git diff --name-only main...<branch>` gives them. For a change under `cli/`, run `go vet ./...` and `go test -p 1` on the changed packages, from `cli/`. For a change under `cli/plugin/skills/`, also run `go test -p 1 ./internal/releasefiles/`. CI runs the full suites after the push.

Done when the tests pass. When one fails, stop and give its output.

## 2. Merge into main

`main` may be checked out in another worktree, often the main checkout `/home/shankar/Personal/solid_trace`. Make the merge commit in the branch's worktree, so that no other checkout moves:

```bash
git -C <branch worktree> switch --detach main
git -C <branch worktree> merge --no-ff <branch> -m "Merge <branch>: <what the branch does, in a few words>"
```

On a conflict, stop: run `git -C <branch worktree> merge --abort`, switch it back to the branch, and give the files.

Then move `main` to the merge commit, fast-forward only:

- **`main` is checked out in a worktree** (`git worktree list` shows `[main]`): its tree must be clean. Run `git -C <that worktree> merge --ff-only <merge commit>`. With changes there, stop: they belong to another session.
- **`main` is checked out nowhere:** run `git fetch . <merge commit>:main`.

With `push`, run `git push origin main`, and wait for its result.

Done when `git merge-base --is-ancestor <branch> main` succeeds.

## 3. Install on this VM

Build and copy from the merge commit, in the branch's worktree (it is detached at `main` now).

1. **Find the versions.** The repo's version is `.version` in `cli/plugin/.claude-plugin/plugin.json`. The installed folder is the `installPath` of `solidtrace@solidtrace` in `~/.claude/plugins/installed_plugins.json`, and its version is `version`. When the two versions differ, stop and ask the person: the folder name, `installed_plugins.json` and the plugin's version would no longer match.
2. **Back up** to `~/.cache/solid-trace/plugin-backup-<version>-<YYYYMMDDHHMM>/`: copy the installed folder and `~/.local/bin/solidtrace` there.
3. **Build the CLI**, from `cli/`:

   ```bash
   CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X github.com/solidtrace/cli/version.Version=v<version>" -o <scratchpad>/solidtrace ./cmd/solidtrace
   install -m 755 <scratchpad>/solidtrace ~/.local/bin/solidtrace
   ```

   Build it also when only the plugin changed: the plugin's `bin/solidtrace` only runs this binary, and a skill can need a CLI change.
4. **Copy the plugin:** `rsync -a --delete --exclude .in_use cli/plugin/ <installPath>/`.

Done when `diff -rq --exclude .in_use cli/plugin/ <installPath>/` prints nothing and `solidtrace --version` prints `solidtrace v<version>`.

## 4. Clean up

Switch the branch's worktree back to the branch. When this session made the worktree, remove it and delete the branch (`git branch -d` compares with HEAD, so check `git merge-base --is-ancestor <branch> main` first). Leave the worktrees and branches of other sessions.

## 5. Final reply

Give the merge commit and its subject, whether `main` is pushed, the tests that ran, the version installed, and the backup folder. Say that new and changed skills load in a new Claude Code session, not in the running one.

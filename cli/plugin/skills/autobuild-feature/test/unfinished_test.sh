#!/usr/bin/env bash
# Run the code blocks of rare-cases.md › Opus failed in a throwaway repository with a local bare remote: the save of an
# unfinished build in one checkout, the work that comes back in a fresh clone, and the delete of the save.
# shellcheck disable=SC2016,SC2034
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
tmp=$(cd "$(mktemp -d)" && pwd -P)
trap 'rm -rf "$tmp"' EXIT
export HOME=$tmp/home GIT_CONFIG_NOSYSTEM=1 GIT_CONFIG_GLOBAL=$tmp/gitconfig
mkdir -p "$HOME"
git config --global user.name Test
git config --global user.email test@example.com
git config --global init.defaultBranch main

failed=0 out=""
check() {
  if eval "$2"; then echo "ok    $1"; else echo "FAIL  $1"; printf '      | %s\n' "$out"; failed=1; fi
}

feature=feature/cart ticket=T2 saved=refs/heads/feature/cart-unfinished
# block <regex>: the code block of the section that matches, with the names of this build.
block() {
  awk -v re="$1" '
    /^## / { f = ($0 == "## Opus failed") }
    f && /^```bash$/ { inside = 1; body = ""; next }
    inside && /^```$/ { inside = 0; if (body ~ re) { printf "%s", body; exit } next }
    inside { body = body $0 "\n" }
  ' "$here/../rare-cases.md" | sed "s#<feature branch>#$feature#g; s#<ticket branch>#build/$ticket#g; s#<ticket>#$ticket#g"
}
block 'git commit' >"$tmp/save.sh"
block 'git worktree add' >"$tmp/continue.sh"
block '--delete' >"$tmp/delete.sh"
for name in save continue delete; do
  check "the section has the code block: $name" '[[ -s $tmp/$name.sh ]] && ! grep -q "<" "$tmp/$name.sh"'
done

# state: what a person sees in the checkout: each change that is not committed, and the content of each file.
state() {
  git status --porcelain --untracked-files=all
  git ls-files -co --exclude-standard | sort -u | while IFS= read -r f; do [[ ! -e $f ]] || git hash-object "$f"; done
}

# The first checkout: T1 is done, and T2 has a commit and work that is not committed. A hook refuses each commit and push.
git init -q --bare "$tmp/remote.git"
git clone -q "$tmp/remote.git" "$tmp/first" 2>/dev/null
cd "$tmp/first"
printf 'a\n' >kept.txt && printf 'b\n' >deleted.txt && printf '.env\n' >.gitignore
git add . && git commit -qm Start && git push -q origin main
git switch -q -c "$feature" && echo t1 >t1.txt && git add . && git commit -qm "Build T1"
start=$(git rev-parse HEAD)
git worktree add -q -b "build/$ticket" ".claude/worktrees/$ticket"
export run=$tmp/first/.git/solidtrace-autobuild/$feature
mkdir -p "$run/notes"
printf '%s\t.\tstart\t%s\n' "$ticket" "$start" >"$run/steps.tsv"
echo "The design" >"$run/design.md" && echo n >"$run/notes/n.txt"
cp -R "$run" "$tmp/run-before"
printf '#!/bin/sh\nexit 1\n' | tee .git/hooks/pre-commit >.git/hooks/pre-push
chmod +x .git/hooks/pre-commit .git/hooks/pre-push

cd ".claude/worktrees/$ticket"
echo t2 >t2.txt && git add . && git commit -q --no-verify -m "Build T2"
head=$(git rev-parse HEAD)
echo changed >>kept.txt && rm deleted.txt && echo new >new.txt && echo secret >.env
before=$(state)

git remote set-url origin "$tmp/none.git"
out=$(bash "$tmp/save.sh" 2>&1) || true
check "a save whose push fails says so, and leaves the checkout as it was" \
  '[[ $out == *"NOT SAVED"* && $(git rev-parse HEAD) == "$head" && $(state) == "$before" ]]'
git remote set-url origin "$tmp/remote.git"

out=$(bash "$tmp/save.sh" 2>&1) || true
check "the save goes to the remote" 'git --git-dir="$tmp/remote.git" rev-parse -q --verify "$saved" >/dev/null'
check "the save leaves the checkout as it was" '[[ $(git rev-parse HEAD) == "$head" && $(state) == "$before" ]]'
check "the save starts no CI" '[[ $(git --git-dir="$tmp/remote.git" log -1 --format=%B "$saved") == *"[skip ci]"* ]]'
check "a file that git ignores is not in the save" '[[ -z $(git --git-dir="$tmp/remote.git" ls-tree --name-only "$saved" .env) ]]'
echo more >>new.txt
before=$(state)
out=$(bash "$tmp/save.sh" 2>&1) || true
check "a second stop replaces the save" \
  '[[ $(git --git-dir="$tmp/remote.git" show "$saved:new.txt") == $'"'new\\nmore'"' ]]'

# The next Execution: a fresh clone, with no $run.
git clone -q "$tmp/remote.git" "$tmp/second"
cd "$tmp/second"
unset run
out=$(bash "$tmp/continue.sh" 2>&1) || true
again=$tmp/second/.git/solidtrace-autobuild/$feature
check "\$run comes back" 'diff -r "$tmp/run-before" "$again"'
cd ".claude/worktrees/$ticket"
check "the ticket's commits come back, and the save is not one of them" \
  '[[ $(git rev-parse HEAD) == "$head" && $(git branch --show-current) == "build/$ticket" ]]'
out=$(state)
check "the work that was not committed comes back" '[[ $out == "$before" ]]'
check "the ticket's start is in the new checkout" 'git merge-base --is-ancestor "$start" HEAD'

out=$(bash "$tmp/delete.sh" 2>&1) || true
check "the delete removes the save from the remote" '! git --git-dir="$tmp/remote.git" rev-parse -q --verify "$saved" >/dev/null'

# A stop in step 7 or 8 is in the feature branch's checkout, which has the worktrees of the tickets.
cd "$tmp/first" && echo late >late.txt
export run=$tmp/first/.git/solidtrace-autobuild/$feature
for ignored in "" .claude/worktrees/; do
  printf '%s\n' .env "$ignored" >.gitignore
  bash "$tmp/save.sh" >/dev/null 2>&1 || true
  out=$(git --git-dir="$tmp/remote.git" ls-tree -r --name-only "$saved" || true)
  check "a save in the feature branch's checkout has its work, and not the worktrees (.gitignore has ${ignored:-no line for them})" \
    '[[ $out == *late.txt* && $out != *worktrees* ]]'
  git --git-dir="$tmp/remote.git" update-ref -d "$saved"
done

exit "$failed"

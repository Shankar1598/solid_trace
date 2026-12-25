#!/usr/bin/env bash
# Run save, restore and unsave of step.sh in throwaway repositories with local bare remotes: a build that stops in one
# checkout, continues in a fresh clone, and deletes its save. One build has one repository, the other a submodule.
# shellcheck disable=SC2016,SC2034,SC2329
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
S=$here/../step.sh
tmp=$(cd "$(mktemp -d)" && pwd -P)
trap 'rm -rf "$tmp"' EXIT
export HOME=$tmp/home GIT_CONFIG_NOSYSTEM=1 GIT_CONFIG_GLOBAL=$tmp/gitconfig
mkdir -p "$HOME" "$tmp/bin"
git config --global user.name Test
git config --global user.email test@example.com
git config --global init.defaultBranch main
git config --global protocol.file.allow always

# No call reaches the real socket.
unset SOLIDTRACE_AGENT_SOCKET CLAUDE_CODE_SESSION_ID
printf '#!/bin/sh\nexit 0\n' >"$tmp/bin/solidtrace"
chmod +x "$tmp/bin/solidtrace"
export PATH=$tmp/bin:$PATH

failed=0 code=0 out=""
check() {
  if eval "$2"; then echo "ok    $1"; else echo "FAIL  $1"; printf '      | exit %s; %s\n' "$code" "$out"; failed=1; fi
}
step() { code=0; out=$("$S" "$@" 2>&1) || code=$?; }
has() { [[ $out == *"$1"* ]]; }
tip() { git -C "$1" rev-parse "${2:-HEAD}"; }
# state <checkout>: what a person sees in it: each change that is not committed, and the content of each file.
state() {
  git -C "$1" status --porcelain --untracked-files=all
  git -C "$1" ls-files -co --exclude-standard | sort -u | while IFS= read -r f; do [[ ! -f $1/$f ]] || git hash-object "$1/$f"; done
}

feature=feature/cart saved=refs/heads/feature/cart-unfinished
remote=$tmp/remote.git
at_remote() { git --git-dir="$remote" "$@"; }

# The first checkout: T1 is done, and T2 has a commit and work that is not committed. A hook refuses each commit and push.
git init -q --bare "$remote"
git clone -q "$remote" "$tmp/first" 2>/dev/null
cd "$tmp/first"
printf 'a\n' >kept.txt && printf 'b\n' >deleted.txt && printf '.env\n' >.gitignore
git add . && git commit -qm Start && git push -q origin main
"$S" init "$feature" >/dev/null
run=$tmp/first/.git/solidtrace-autobuild/$feature
echo t1 >t1.txt && git add . && git commit -qm "Build T1"
"$S" "$run" add branch . setup 'echo ready >.env.setup'
echo .env.setup >>.git/info/exclude
"$S" "$run" add T1 . path t1.txt
"$S" "$run" add T1 . stage "done"
"$S" "$run" add T2 . path t2.txt
"$S" "$run" add T3 . path t3.txt
"$S" "$run" open T2 >/dev/null
mkdir -p "$run/tickets" && echo "The design" >"$run/design.md" && echo "T2 it is" >"$run/tickets/T2.md"
cp -R "$run" "$tmp/run-before"
printf '#!/bin/sh\nexit 1\n' | tee .git/hooks/pre-commit >.git/hooks/pre-push
chmod +x .git/hooks/pre-commit .git/hooks/pre-push

W=$tmp/first/.claude/worktrees/feature-cart-T2
echo t2 >"$W/t2.txt" && git -C "$W" add t2.txt && git -C "$W" commit -q --no-verify -m "Build T2"
head=$(tip "$W")
echo changed >>"$W/kept.txt" && rm "$W/deleted.txt" && echo new >"$W/new.txt" && echo secret >"$W/.env"
git -C "$W" add new.txt
before=$(state "$W")

git remote set-url origin "$tmp/none.git"
step "$run" save
check "a save whose push fails says so, and fails" '((code == 1)) && has "NOT SAVED"'
check "it leaves the checkout as it was" '[[ $(tip "$W") == "$head" && $(state "$W") == "$before" ]]'
git remote set-url origin "$remote"

step "$run" save
check "the save goes to the remote, past the hooks" '((code == 0)) && at_remote rev-parse -q --verify "$saved" >/dev/null'
check "the save leaves the checkout as it was, also what is staged" '[[ $(tip "$W") == "$head" && $(state "$W") == "$before" ]]'
check "the save starts no CI" '[[ $(at_remote log -1 --format=%B "$saved") == *"[skip ci]"* ]]'
check "a file that git ignores is not in the save" '[[ -z $(at_remote ls-tree --name-only "$saved" .env) ]]'
step "$run" save
check "a second save has the same commits below it" '((code == 0)) && [[ $(at_remote rev-parse "$saved^") == "$head" ]]'
echo more >>"$W/new.txt"
git -C "$W" reset -q
before=$(state "$W")
step "$run" save
check "a second stop replaces the save" '[[ $(at_remote show "$saved:new.txt") == $'"'new\\nmore'"' ]]'
step restore "$feature"
check "restore is refused where the build still is" '((code == 1)) && has "$run is here" && [[ $(state "$W") == "$before" ]]'

echo mine >"$tmp/first/person.txt"
step "$run" save
check "a save names work in the feature checkout that it does not take" '((code == 1)) && has "NOT SAVED $tmp/first" && has "person.txt"'
rm "$tmp/first/person.txt"

# The next Execution: a fresh clone, with no $run.
git clone -q "$remote" "$tmp/second"
cd "$tmp/second"
echo .env.setup >>.git/info/exclude
step restore feature/other
check "restore of a build with no save fails, and changes nothing" \
  '((code == 1)) && has "no feature/other-unfinished" && [[ $(git branch --show-current) == main && ! -e .git/solidtrace-autobuild ]]'
step restore "$feature"
again=$tmp/second/.git/solidtrace-autobuild/$feature W=$tmp/second/.claude/worktrees/feature-cart-T2
check "restore gives the next step of the open ticket" '((code == 0)) && has "T2: contract, in $W. next: spawn the contract-writer"'
check "\$run comes back" 'diff -r "$tmp/run-before" "$again"'
check "the ticket's commits come back, and the save is not one of them" \
  '[[ $(tip "$W") == "$head" && $(git -C "$W" branch --show-current) == "$feature-T2" ]]'
check "the work that was not committed comes back" '[[ $(state "$W") == "$before" ]]'
check "the feature branch is at the ticket's start, and is checked out" \
  '[[ $(git branch --show-current) == "$feature" && $(tip .) == "$(tip . "$head^")" && -z $(git status --porcelain) ]]'
check "the setup commands ran in the new worktree" '[[ $(<"$W/.env.setup") == ready ]]'

# A person can commit on the branch of the save, because the report names it.
git clone -q -b "$feature-unfinished" "$remote" "$tmp/person" && echo help >"$tmp/person/help.txt"
git -C "$tmp/person" add help.txt && git -C "$tmp/person" commit -qm "Help of a person" && git -C "$tmp/person" push -q origin HEAD
theirs=$(at_remote rev-parse "$saved")
for verb in save unsave; do
  step "$again" "$verb"
  check "$verb keeps the commits of a person on the branch of the save, and says so" \
    '((code == 1)) && has "commits that are not a save" && [[ $(at_remote rev-parse "$saved") == "$theirs" ]]'
done
git clone -q "$remote" "$tmp/fifth"
code=0 && out=$(cd "$tmp/fifth" && "$S" restore "$feature" 2>&1) || code=$?
check "restore refuses such a branch, and changes nothing" \
  '((code == 1)) && has "commits that are not a save" && [[ $(git -C "$tmp/fifth" branch --show-current) == main ]]'
at_remote update-ref "$saved" "$theirs^"

step "$again" unsave
check "unsave removes the save from the remote" '((code == 0)) && ! at_remote rev-parse -q --verify "$saved" >/dev/null'
step "$again" unsave
check "unsave with no save does nothing" '((code == 0))'

# A stop in step 7 or 8 is in the feature branch's checkout, which has the worktrees of the tickets.
cd "$tmp/first"
"$S" "$run" add T2 . stage "done"
"$S" "$run" add T3 . stage dropped
for ignored in "" .claude/worktrees/; do
  printf '%s\n' .env "$ignored" >.gitignore
  echo late >late.txt
  step "$run" save
  out=$(at_remote ls-tree -r --name-only "$saved" || true)
  check "a save in the feature branch's checkout has its work, and not the worktrees (.gitignore has ${ignored:-no line for them})" \
    '[[ $out == *late.txt* && $out != *worktrees* ]]'
done
before=$(state .) head=$(tip .)
git clone -q "$remote" "$tmp/third"
cd "$tmp/third"
step restore "$feature"
check "it comes back in the feature branch's checkout, with no worktree" \
  '((code == 0)) && has "branch: no guard passed" && [[ $(tip .) == "$head" && $(state .) == "$before" && ! -e .claude/worktrees ]]'

git clone -q "$remote" "$tmp/fourth"
cd "$tmp/fourth"
git switch -q -c "$feature" && echo person >person.txt && git add . && git commit -qm "A commit of a person"
theirs=$(tip .)
step restore "$feature"
check "restore does not take away commits of the feature branch that the build does not have" \
  '((code == 1)) && has "has commits that the build does not have" && [[ $(tip .) == "$theirs" && -z $(git status --porcelain) ]]'

# saves: the repositories of the second build whose remote has the save.
saves() { for r in api web shop; do ! git --git-dir="$tmp/$r.git" rev-parse -q --verify "$saved" >/dev/null || echo "$r"; done; }
# A build of a superproject and two submodules. T1 changed web and is done. T2 changes api, and not the superproject.
for r in api web shop; do
  git init -q --bare "$tmp/$r.git" && git clone -q "$tmp/$r.git" "$tmp/src-$r" 2>/dev/null
  echo "$r" >"$tmp/src-$r/$r.txt"
  if [[ $r == shop ]]; then for m in api web; do git -C "$tmp/src-shop" submodule --quiet add "$tmp/$m.git" "$m"; done; fi
  git -C "$tmp/src-$r" add . && git -C "$tmp/src-$r" commit -qm Start && git -C "$tmp/src-$r" push -q origin main
done
top=$tmp/shop
git clone -q --recurse-submodules "$tmp/shop.git" "$top" 2>/dev/null
cd "$top"
"$S" init "$feature" >/dev/null
run=$top/.git/solidtrace-autobuild/$feature
"$S" "$run" add T1 web path web.txt
"$S" "$run" add T2 api path api.txt
"$S" "$run" open T1 >/dev/null 2>&1
W=$top/.claude/worktrees/feature-cart-T1
echo t1 >>"$W/web/web.txt" && git -C "$W/web" commit -qam "Build T1"
"$S" "$run" add T1 . stage review
"$S" "$run" guard T1 >/dev/null 2>&1
step "$run" close T1
check "T1 of the submodule web is closed" '((code == 0))'
web=$(tip web)
"$S" "$run" open T2 >/dev/null 2>&1
W=$top/.claude/worktrees/feature-cart-T2
echo t2 >>"$W/api/api.txt" && git -C "$W/api" commit -qam "Build T2" && echo half >"$W/api/half.txt"
api=$(tip "$W/api")
step "$run" save
check "the save has each repository of the build" \
  '((code == 0)) && [[ $(saves | wc -l) -eq 3 ]]'

echo lost >"$W/web/stray.txt"
step "$run" save
check "a save names a changed submodule that the build does not know as changed by the ticket" '((code == 1)) && has "NOT SAVED web"'
rm "$W/web/stray.txt"
step "$run" save

# A save with no part for one submodule still gives the rest, and restore can run again after it failed.
git clone -q "$tmp/shop.git" "$tmp/shop3"
git --git-dir="$tmp/web.git" update-ref "$saved-moved" "$saved" && git --git-dir="$tmp/web.git" update-ref -d "$saved"
code=0 && out=$(cd "$tmp/shop3" && "$S" restore "$feature" 2>&1) || code=$?
check "restore brings back what the save has, and names the repository that has none" \
  '((code == 0)) && has "no save of web" && has "T2: contract" && [[ $(tip "$tmp/shop3/.claude/worktrees/feature-cart-T2/api") == "$api" ]]'
git --git-dir="$tmp/web.git" update-ref "$saved" "$saved-moved"
git clone -q "$tmp/shop.git" "$tmp/shop4"
mv "$tmp/api.git" "$tmp/api-gone.git"
code=0 && out=$(cd "$tmp/shop4" && "$S" restore "$feature" 2>&1) || code=$?
check "a restore whose submodule cannot be cloned fails" '((code != 0)) && [[ ! -e $tmp/shop4/.git/solidtrace-autobuild/$feature ]]'
mv "$tmp/api-gone.git" "$tmp/api.git"
code=0 && out=$(cd "$tmp/shop4" && "$S" restore "$feature" 2>&1) || code=$?
check "it can run again" '((code == 0)) && [[ $(tip "$tmp/shop4/.claude/worktrees/feature-cart-T2/api") == "$api" ]]'

git clone -q "$tmp/shop.git" "$tmp/shop2"
cd "$tmp/shop2"
step restore "$feature"
W=$tmp/shop2/.claude/worktrees/feature-cart-T2
check "the open ticket comes back in its submodule, with the work that was not committed" \
  '((code == 0)) && [[ $(tip "$W/api") == "$api" && $(<"$W/api/half.txt") == half && $(git -C "$W/api" branch --show-current) == "$feature-T2" ]]'
check "the commits of the closed ticket come back on the feature branch of the other submodule" \
  '[[ $(tip web) == "$web" && $(git -C web branch --show-current) == "$feature" ]]'
check "the feature branch of the ticket's submodule is at the ticket's start" \
  '[[ $(tip api) == "$(tip "$W/api" "$api^")" && $(git -C api branch --show-current) == "$feature" ]]'
again=$tmp/shop2/.git/solidtrace-autobuild/$feature
rm "$W/api/half.txt"
"$S" "$again" add T2 . stage review
"$S" "$again" guard T2 >/dev/null 2>&1
step "$again" close T2
check "the ticket can close after the restore" '((code == 0)) && [[ $(tip api) == "$api" ]]'
step "$again" unsave
check "unsave removes the save of each repository" \
  '((code == 0)) && [[ -z $(saves) ]]'

exit "$failed"

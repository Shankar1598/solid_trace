#!/usr/bin/env bash
# Run step.sh on a build of a superproject and its submodule: one ticket that changes both, and one that changes only one.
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
printf '#!/bin/sh\necho "$*" >>%s\n' "$tmp/cli.log" >"$tmp/bin/solidtrace"
chmod +x "$tmp/bin/solidtrace"
export PATH=$tmp/bin:$PATH

failed=0 code=0 out="" log=""
check() {
  if eval "$2"; then echo "ok    $1"; else
    echo "FAIL  $1"
    printf '      | exit %s; solidtrace got: %s; output: %s\n' "$code" "$log" "$out"
    failed=1
  fi
}
step() {
  : >"$tmp/cli.log"
  code=0
  out=$("$S" "$run" "$@" 2>&1) || code=$?
  log=$(<"$tmp/cli.log")
}
has() { [[ $out == *"$1"* ]]; }
tip() { git -C "$1" rev-parse "${2:-HEAD}"; }
commit() { git -C "$1" add app test 2>/dev/null || git -C "$1" add app; git -C "$1" commit -qm "$2" ${3:+-m "$3"}; }
stage() { awk -F'\t' -v t="$1" '$1 == t && $3 == "stage" { s = $4 } END { print s }' "$run/steps.tsv"; }

# The superproject shop has the submodules api and web. api and web come from repositories with no feature branch.
for r in api web; do
  git init -q "$tmp/$r" && mkdir -p "$tmp/$r/app" "$tmp/$r/test"
  echo 'total() { echo 0; }' >"$tmp/$r/app/cart.sh" && echo x >"$tmp/$r/test/README" && commit "$tmp/$r" Start
done
top=$tmp/shop
git init -q "$top" && mkdir "$top/app" && echo old >"$top/app/schema.txt"
for r in api web; do git -C "$top" submodule --quiet add "$tmp/$r" "$r"; done
commit "$top" Start
run=$top/.git/solidtrace-autobuild/feature/cart
(cd "$top" && "$S" init feature/cart >/dev/null)
step add T1 . path app/
step add T1 api path app/
step add T2 api path app/
W1=$top/.claude/worktrees/feature-cart-T1 W2=$top/.claude/worktrees/feature-cart-T2
start_api=$(tip "$tmp/api") start_top=$(tip "$top")

step open T1
check "open makes the ticket's branch in both repositories, and the feature branch in the submodule" \
  '((code == 0)) && [[ $(git -C "$W1" branch --show-current) == feature/cart-T1 && $(git -C "$W1/api" branch --show-current) == feature/cart-T1 &&
     $(git -C "$top/api" branch --show-current) == feature/cart && $(tip "$W1/api") == "$start_api" && -z $log ]]'
check "open checks out the submodules that the ticket does not change too" '[[ -e $W1/web/app/cart.sh ]]'
step open T1
check "open two times changes nothing" '((code == 0)) && [[ $(tip "$W1/api") == "$start_api" && $(grep -c "start" "$run/steps.tsv") == 4 ]]'

echo 'source app/cart.sh; [[ $(total) == 5 ]]' >"$W1/api/test/cart_test.sh"
commit "$W1/api" "Test the total" $'Contract: T1\nContract-Test: bash test/cart_test.sh'
contract=$(tip "$W1/api")
step red T1
check "red finds the contract in the submodule" \
  '((code == 0)) && has "== api: bash test/cart_test.sh" && [[ $log == "ticket T1 contract --contract $contract --test bash test/cart_test.sh"$'\''\nticket T1 red'\'' ]]'
echo 'total() { echo 5; }' >"$W1/api/app/cart.sh" && commit "$W1/api" "Build the total"
echo x >"$W1/notes.txt" && git -C "$W1" add notes.txt && git -C "$W1" commit -qm "Note it"
step guard T1
check "a guard that fails in one of two repositories shows only that one, and records nothing" \
  '((code == 1)) && has "== ." && ! has "== api" && has "Note it: notes.txt" && [[ -z $log && $(stage T1) == build ]]'
git -C "$W1" reset -q --hard HEAD^ && echo new >"$W1/app/schema.txt" && commit "$W1" "Dump the schema"
step guard T1
check "a guard that passes in both repositories gives one record, and the commits of the submodule are not a change of the superproject" \
  '((code == 0)) && [[ $log == "ticket T1 guard" ]]'
step verified T1
echo x >>"$W1/web/app/cart.sh"
step guard T1
check "a change in a submodule that the ticket has no path in fails the guard" '((code == 1)) && has "uncommitted changes" && [[ -z $log ]]'
git -C "$W1/web" checkout -q app
step guard T1
check "the ticket is in review" '((code == 0)) && [[ $(stage T1) == review ]]'

echo x >"$W1/api/app/open.txt"
step close T1
check "close refuses a change in the submodule that is not committed" '((code == 1)) && has "api has changes" && [[ $(tip "$top/api") == "$start_api" && $(tip "$top") == "$start_top" ]]'
rm "$W1/api/app/open.txt"
echo x >"$W1/api/app/late.txt" && commit "$W1/api" "A late commit"
step close T1
check "close refuses a commit in the submodule that no guard saw, and moves no repository" \
  '((code == 1)) && [[ -z $log && $(tip "$top/api") == "$start_api" && $(tip "$top") == "$start_top" ]]'
git -C "$W1/api" reset -q --hard HEAD^
git -C "$top/api" switch -q main
step close T1
check "close refuses when the submodule of the feature checkout is on another branch" '((code == 1)) && has "is not on the branch feature/cart" && [[ $(tip "$top") == "$start_top" ]]'
git -C "$top/api" switch -q feature/cart

# A crash between the two repositories: the hook of the first merge kills step.sh.
last_top=$(tip "$W1") last_api=$(tip "$W1/api")
printf '#!/bin/sh\nkill -9 "$(cat %s)"\n' "$tmp/pid" >"$top/.git/hooks/post-merge" && chmod +x "$top/.git/hooks/post-merge"
code=0
{ bash -c 'echo $$ >"$1/pid"; exec "$2" "$3" close T1' _ "$tmp" "$S" "$run" || code=$?; } >/dev/null 2>&1
check "the crash test moves only the first repository" '((code == 137)) && [[ $(tip "$top") == "$last_top" && $(tip "$top/api") == "$start_api" && $(stage T1) == review ]]'
rm "$top/.git/hooks/post-merge"
step close T1
check "close finishes after the crash, and removes the worktree with its submodules" \
  '((code == 0)) && [[ $log == "ticket T1 done" && $(tip "$top") == "$last_top" && $(tip "$top/api" feature/cart) == "$last_api" && ! -e $W1 ]]'

step open T2
check "the next ticket starts in the submodule from commits that are not pushed" '((code == 0)) && [[ $(tip "$W2/api") == "$last_api" ]]'
echo 'source app/cart.sh; [[ $(total) == 5 && -e app/tax.sh ]]' >"$W2/api/test/tax_test.sh"
commit "$W2/api" "Test the tax" $'Contract: T2\nContract-Test: bash test/tax_test.sh'
step red T2
touch "$W2/api/app/tax.sh" && commit "$W2/api" "Build the tax"
echo x >"$W2/app/lost.txt" && commit "$W2" "A commit in the superproject"
step guard T2
check "a commit in a repository that the ticket has no path in fails the guard" \
  '((code == 1)) && has "outside the repositories of the ticket" && has "A commit in the superproject" && [[ -z $log ]]'
git -C "$W2" reset -q --hard HEAD^
step guard T2 && step verified T2 && step guard T2 && step close T2
check "a ticket that changes only the submodule ends" '((code == 0)) && [[ $log == "ticket T2 done" && $(tip "$top") == "$last_top" && ! -e $W2 && -e $top/api/app/tax.sh ]]'
step guard branch
check "guard branch passes in both repositories" '((code == 0)) && has "next: solidtrace:open-pr"'
echo x >"$top/api/app/late.txt" && commit "$top/api" "A late commit"
step status
check "status sees a commit in the submodule after guard branch" 'has "next: guard branch"'

step add T3 web path app/
step add T3 api path app/
step open T3
step add T3 . path app/
step guard T3
check "a path in a repository that open did not make ready is no silent pass" '((code != 0)) && [[ -z $log ]]'
step red T3
check "red says that the path came after open" '((code == 2)) && has "T3 has a path in ., but no start there"'
step open T3
step red T3
check "open again makes the new repository ready" '((code == 2)) && has "no commit at the tip"'

exit "$failed"

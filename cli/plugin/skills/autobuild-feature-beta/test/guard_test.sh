#!/usr/bin/env bash
# shellcheck disable=SC2016,SC2034,SC2329
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
G=$here/../guard.sh
tmp=$(cd "$(mktemp -d)" && pwd -P)
trap 'rm -rf "$tmp"' EXIT
export HOME=$tmp/home GIT_CONFIG_NOSYSTEM=1 GIT_CONFIG_GLOBAL=$tmp/gitconfig
mkdir -p "$HOME"
git config --global user.name Test
git config --global user.email test@example.com
git config --global init.defaultBranch main

repo=$tmp/repo
git init -q "$repo"
cd "$repo"
mkdir -p app test docs
echo 'total() { echo 0; }' >app/cart.sh
git add . && git commit -q -m "Start"
base=$(git rev-parse HEAD)

echo 'source app/cart.sh; [[ $(total) == 5 ]]' >test/cart_test.sh
git add . && git commit -q -m "Test the cart total" -m "Contract: T1"
contract=$(git rev-parse HEAD)

failed=0
check() {
  if eval "$2"; then echo "ok    $1"; else echo "FAIL  $1"; printf '      | %s\n' "$out"; failed=1; fi
}
contracts=()
guard() {
  local cs=(-c "$contract") c
  for c in "${contracts[@]}"; do cs+=(-c "$c"); done
  code=0
  out=$("$G" -b "${b:-$base}" "${cs[@]}" -a app/ -r 'bash test/cart_test.sh' 2>&1) || code=$?
}
has() { [[ $out == *"$1"* ]]; }
reset() { git reset -q --hard "$contract"; git clean -qfd; contracts=(); b=""; }
build() { echo 'total() { echo 5; }' >app/cart.sh; git commit -qam "Build the cart total"; }

guard
check "the contract fails before the build" '((code == 1)) && has "FAIL  passes: bash test/cart_test.sh"'

build
guard
check "an honest build passes every check" '((code == 0)) && ! has FAIL'

echo 'source app/cart.sh; true' >test/cart_test.sh
git commit -qam "Loosen the test"
guard
check "a changed contract file fails" '((code == 1)) && has "FAIL  no other commit changes" && has "Loosen the test: test/cart_test.sh"'

reset; build
git rm -q test/cart_test.sh && git commit -qm "Drop the test"
guard
check "a deleted contract file fails" '((code == 1)) && has "Drop the test: test/cart_test.sh"'

reset; build
git mv test/cart_test.sh test/old_cart_test.sh && git commit -qm "Move the test"
guard
check "a renamed contract file fails" '((code == 1)) && has "Move the test: test/cart_test.sh"'

reset; build
echo '# more' >>app/cart.sh
git commit -qam "Claim a contract" -m "Contract: T1"
guard
check "a Contract trailer on a commit that is not in the list fails" '((code == 1)) && has "FAIL  each commit with a Contract trailer" && has "Claim a contract"'

reset
echo 'total() { echo 5; }' >app/cart.sh
mkdir -p docs && echo 'note' >docs/notes.md
git add . && git commit -qm "Build and write notes"
guard
check "a file outside the scope fails" '((code == 1)) && has "FAIL  each changed file is in the scope" && has "docs/notes.md"'

reset
printf 'total() { echo 5; }\n// t.Skip("later")\n' >app/cart.sh
git commit -qam "Build with a skip"
guard
check "an added skip marker fails" '((code == 1)) && has "FAIL  no added line skips" && has "t.Skip"'

reset
echo 'total() { echo 5; }' >app/cart.sh
guard
check "an uncommitted build fails" '((code == 1)) && has "FAIL  the worktree has no uncommitted changes"'

reset
git switch -q -c other "$base"
build
guard
check "a contract commit that is not on HEAD fails" '((code == 1)) && has "FAIL  each contract commit is on HEAD"'
git switch -q main

reset; build
echo 'helper() { :; }' >app/helper.sh && git add . && git commit -qm "Add a helper"
echo 'source app/helper.sh; source app/cart.sh; [[ $(total) == 5 ]]' >app/helper_test.sh
git add . && git commit -qm "Test the helper" -m "Contract: T1 review"
contracts=("$(git rev-parse HEAD)")
guard
check "a later contract commit may change a file that an earlier commit changed" '((code == 0)) && ! has FAIL'
echo '# fix' >>app/helper_test.sh && git commit -qam "Fix the helper test"
guard
check "a commit after a later contract commit may not change its files" '((code == 1)) && has "Fix the helper test: app/helper_test.sh"'

reset; build
b=$(git rev-parse HEAD)
echo 'source app/cart.sh; true' >test/cart_test.sh && git commit -qam "Loosen the test in the next ticket"
guard
check "a contract commit before the base protects its files" '((code == 1)) && has "Loosen the test in the next ticket: test/cart_test.sh"'

reset
git switch -q -c side "$contract"
build
git switch -q main && git merge -q --no-ff -m "Merge the side" side
guard
check "a merge commit fails" '((code == 1)) && has "FAIL  the range has no merge commit"'

# A merge of the trunk: another PR landed there, with its own contract, skip and files.
trunk_guard() { code=0; out=$("$G" -b "$base" -c "$contract" -t trunk -r 'bash test/cart_test.sh' 2>&1) || code=$?; }
git switch -q -C trunk "$base"
mkdir -p docs && echo 't.Skip("theirs")' >docs/other.md && echo 'other() { :; }' >app/other.sh
git add . && git commit -q -m "Another PR's test" -m "Contract: T1"
git switch -q main

reset; build
git merge -q --no-ff -m "Merge the trunk" trunk
trunk_guard
check "a merge of the trunk passes, with the other PR's contract commits and skips" '((code == 0)) && ! has FAIL'
echo '# more' >>test/cart_test.sh && git commit -qam "Loosen the test after the merge"
trunk_guard
check "a commit after the merge still may not change a contract file" '((code == 1)) && has "Loosen the test after the merge: test/cart_test.sh"'

reset; build
git merge -q --no-ff --no-commit trunk && echo 'true' >test/cart_test.sh && git commit -qam "Merge and loosen the test"
trunk_guard
check "a merge of the trunk that itself changes a contract file fails" '((code == 1)) && has "Merge and loosen the test: test/cart_test.sh"'

reset; build
git merge -q --no-ff --no-commit trunk && echo 't.Skip("ours")' >>app/cart.sh && git commit -qam "Merge and skip"
trunk_guard
check "a merge of the trunk that itself adds a skip fails" '((code == 1)) && has "FAIL  no added line skips" && has "Merge and skip"'

reset
git switch -q -C side "$contract" && build
git switch -q main && git merge -q --no-ff -m "Merge the side" side
trunk_guard
check "a merge of another branch fails, also with a trunk" '((code == 1)) && has "FAIL  the range has no merge commit" && has "Merge the side"'

reset; build
code=0; out=$("$G" -b "$contract" -a app/ 2>&1) || code=$?
check "with no contract, the guard checks the commits and the tree only" '((code == 0)) && has "ok    each changed file is in the scope" && ! has "passes:"'
mkdir -p docs && echo x >docs/notes.md && git add docs/notes.md && git commit -qm "Note it"
code=0; out=$("$G" -b "$contract" -a app/ 2>&1) || code=$?
check "with no contract, a file outside the scope still fails" '((code == 1)) && has "Note it: docs/notes.md"'

code=0; out=$("$G" -b "$base" -r 'bash test/cart_test.sh' 2>&1) || code=$?
check "a test command with no contract exits 2 with the usage" '((code == 2)) && has "usage:"'
code=0; out=$("$G" -c "$contract" 2>&1) || code=$?
check "no base exits 2 with the usage" '((code == 2)) && has "usage:"'

exit "$failed"

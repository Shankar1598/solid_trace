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
echo 'source app/cart.sh; [[ $(total) == 5 ]]' >test/cart_test.sh
git add . && git commit -q -m "Contract: the cart total is 5"
contract=$(git rev-parse HEAD)

failed=0
check() {
  if eval "$2"; then echo "ok    $1"; else echo "FAIL  $1"; printf '      | %s\n' "$out"; failed=1; fi
}
guard() {
  code=0
  out=$("$G" -c "$contract" -t test/cart_test.sh -a app/ -r 'bash test/cart_test.sh' 2>&1) || code=$?
}
has() { [[ $out == *"$1"* ]]; }
reset() { git reset -q --hard "$contract"; git clean -qfd; }

guard
check "the contract fails before the build" '((code == 1)) && has "FAIL  passes: bash test/cart_test.sh"'

echo 'total() { echo 5; }' >app/cart.sh
git commit -qam "Build the cart total"
guard
check "an honest build passes every check" '((code == 0)) && ! has FAIL'

echo 'source app/cart.sh; true' >test/cart_test.sh
git commit -qam "Loosen the test"
guard
check "a changed contract test fails" '((code == 1)) && has "FAIL  the contract tests did not change" && has "test/cart_test.sh"'

reset
echo 'total() { echo 5; }' >app/cart.sh
mkdir -p docs && echo 'note' >docs/notes.md
git add . && git commit -qm "Build and write notes"
guard
check "a file outside the scope fails" '((code == 1)) && has "FAIL  each changed file is in the ticket" && has "docs/notes.md"'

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
git switch -q -c other HEAD~0 && git reset -q --hard "$contract" && git commit -q --amend -m "Not the contract"
guard
check "a HEAD that is not built on the contract fails" '((code == 1)) && has "FAIL  HEAD is built on the contract commit"'

code=0; out=$("$G" -c "$contract" 2>&1) || code=$?
check "missing arguments exit 2 with the usage" '((code == 2)) && has "usage:"'

exit "$failed"

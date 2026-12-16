#!/usr/bin/env bash
# shellcheck disable=SC2016,SC2034,SC2329
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
S=$here/../step.sh
tmp=$(cd "$(mktemp -d)" && pwd -P)
trap 'rm -rf "$tmp"' EXIT
export HOME=$tmp/home GIT_CONFIG_NOSYSTEM=1 GIT_CONFIG_GLOBAL=$tmp/gitconfig
mkdir -p "$HOME"
git config --global user.name Test
git config --global user.email test@example.com
git config --global init.defaultBranch main

# Two repositories under one root: "api" gets a contract, "schema" only a dump.
root=$tmp/root run=$tmp/run
mkdir -p "$root" "$run"
for r in api schema; do
  git init -q "$root/$r"
  (cd "$root/$r" && mkdir -p app test && echo 'total() { echo 0; }' >app/cart.sh && git add . && git commit -qm Start)
done
cd "$root"
start_api=$(git -C api rev-parse HEAD) start_schema=$(git -C schema rev-parse HEAD)

(cd api && echo 'source app/cart.sh; [[ $(total) == 5 ]]' >test/cart_test.sh && git add . && git commit -qm "Test the total" -m "Contract: T1")
contract=$(git -C api rev-parse HEAD)
test_cmd="cd $root/api && bash test/cart_test.sh"

failed=0 code=0 out=""
check() {
  if eval "$2"; then echo "ok    $1"; else echo "FAIL  $1"; printf '      | %s\n' "$out"; failed=1; fi
}
step() {
  code=0
  out=$("$S" "$run" "$@" 2>&1) || code=$?
}
has() { [[ $out == *"$1"* ]]; }

step guard T1
check "guard with no facts exits 2" '((code == 2)) && has "has no facts"'

step add T1 api start "$start_api"
step add T1 api path app/
step add T1 api test "$test_cmd"
step add T1 api contract "$contract"
step add T1 schema start "$start_schema"
step add T1 schema path app/
step add branch api start "$start_api"
step add branch schema start "$start_schema"
step add T1 api size 3
check "an unknown kind exits 2" '((code == 2))'

step red T1
check "the red check shows a failing contract test as red" '((code == 0)) && has "red      it fails" && has "== api: $test_cmd"'

step guard T1
check "the guard fails before the build" '((code == 1)) && has "FAIL  passes: $test_cmd"'

(cd api && echo 'total() { echo 5; }' >app/cart.sh && git commit -qam "Build the total")
(cd schema && echo 'cart' >app/schema.txt && git add . && git commit -qm "Dump the schema")
step guard T1
check "an honest build passes in both repositories" '((code == 0)) && ! has FAIL && has "== api" && has "== schema"'
check "the repository with no contract runs no test" '[[ $(grep -c "passes:" <<<"$out") == 1 ]]'

step red T1
check "the red check after the build says the test is not red" '((code == 1)) && has "NOT RED  it passes"'

(cd schema && mkdir -p docs && echo x >docs/notes.md && git add . && git commit -qm "Note it")
step guard T1
check "a file outside the scope fails in the repository with no contract" '((code == 1)) && has "Note it: docs/notes.md"'

step guard branch
check "the branch guard has no path limit" '((code == 0)) && ! has FAIL'

(cd api && echo 'source app/cart.sh; true' >test/cart_test.sh && git commit -qam "Loosen the test")
step guard branch
check "the branch guard keeps the contract" '((code == 1)) && has "Loosen the test: test/cart_test.sh"'

step guard T2
check "a ticket with no start exits 2" '((code == 2)) && has "no repository has a start for T2"'

step red T2
check "a ticket with no test exits 2" '((code == 2)) && has "has no test command"'

step bogus T1
check "an unknown verb exits 2 with the usage" '((code == 2)) && has "step.sh <run dir> guard"'

exit "$failed"

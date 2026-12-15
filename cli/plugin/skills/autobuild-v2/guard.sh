#!/usr/bin/env bash
# Check that a ticket's implementer kept the ticket's contract.
# Run it in the ticket's worktree, after the implementer's last commit.
#
#   guard.sh -c <contract commit> -t <contract test path>... [-a <allowed path prefix>...] -r <test command>...
#
# -c  the commit that holds the contract tests; the implementer commits on top of it
# -t  a contract test file or folder; the implementer must not change it
# -a  a path prefix that the implementer may change; with no -a, any path
# -r  a command that runs the contract tests; it must exit 0
#
# It prints one line for each check, ok or FAIL, and exits 1 when a check fails.
set -uo pipefail

contract=""
tests=() allowed=() runs=()
while getopts "c:t:a:r:" opt; do
  case $opt in
    c) contract=$OPTARG ;;
    t) tests+=("$OPTARG") ;;
    a) allowed+=("$OPTARG") ;;
    r) runs+=("$OPTARG") ;;
    *) exit 2 ;;
  esac
done
if [[ -z $contract || ${#tests[@]} -eq 0 || ${#runs[@]} -eq 0 ]]; then
  echo "usage: guard.sh -c <contract commit> -t <test path>... [-a <allowed prefix>...] -r <test command>..." >&2
  exit 2
fi

failed=0
ok() { echo "ok    $1"; }
fail() { echo "FAIL  $1"; [[ -n ${2:-} ]] && printf '      | %s\n' "$2"; failed=1; }

if ! git rev-parse -q --verify "$contract^{commit}" >/dev/null; then
  fail "the contract commit $contract exists"
  exit 1
fi

status=$(git status --porcelain)
if [[ -z $status ]]; then ok "the worktree has no uncommitted changes"
else fail "the worktree has no uncommitted changes" "$(head -5 <<<"$status")"; fi

if git merge-base --is-ancestor "$contract" HEAD; then ok "HEAD is built on the contract commit"
else fail "HEAD is built on the contract commit"; fi

changed_tests=$(git diff --name-only "$contract" HEAD -- "${tests[@]}")
if [[ -z $changed_tests ]]; then ok "the contract tests did not change"
else fail "the contract tests did not change" "$changed_tests"; fi

if ((${#allowed[@]})); then
  outside=""
  while IFS= read -r f; do
    [[ -z $f ]] && continue
    in=0
    for p in "${allowed[@]}"; do [[ $f == "$p"* ]] && in=1 && break; done
    ((in)) || outside+="$f"$'\n'
  done < <(git diff --name-only "$contract" HEAD)
  if [[ -z $outside ]]; then ok "each changed file is in the ticket's scope"
  else fail "each changed file is in the ticket's scope" "${outside%$'\n'}"; fi
fi

# Added lines that skip, focus or turn off a test, in Go, Ruby, JS/TS and Python.
markers='t\.Skip(Now|f)?\(|\b(it|test|describe|context)\.(skip|only|todo)\(|\b(xit|xdescribe|xtest|fit|fdescribe)\(|^\s*skip(\(|\s|$)|@pytest\.mark\.(skip|xfail)|@unittest\.skip|//go:build ignore'
skips=$(git diff "$contract" HEAD -U0 | grep -E '^\+[^+]' | cut -c2- | grep -E "$markers" || true)
if [[ -z $skips ]]; then ok "no added line skips or focuses a test"
else fail "no added line skips or focuses a test" "$(head -5 <<<"$skips")"; fi

for cmd in "${runs[@]}"; do
  if out=$(bash -c "$cmd" 2>&1); then ok "passes: $cmd"
  else fail "passes: $cmd" "$(tail -15 <<<"$out")"; fi
done

exit "$failed"

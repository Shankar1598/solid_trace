#!/usr/bin/env bash
# Check that the commits of a build kept its contracts.
# Run it in a ticket's worktree after the ticket's last commit, or on the feature branch for the whole branch.
#
#   guard.sh -b <base> [-c <contract commit>...] [-a <allowed path prefix>...] [-r <test command>...]
#
# -b  the commit that the checked range starts after: the ticket's start, or the feature branch's start
# -c  a contract commit that the lead accepted. Each file that it adds or changes is a contract file
#     from that commit on. Give every contract commit of the build, also those before the base.
# -a  a path prefix that the other commits may change; with no -a, any path
# -r  a command that runs the contract tests; it must exit 0. A -r needs at least one -c.
#
# A repository with no contract, such as one that only gets a schema dump, gets the checks of its
# commits and its tree only: no -c and no -r.
#
# It prints one line for each check, ok or FAIL, and exits 1 when a check fails.
set -uo pipefail

base=""
contracts=() allowed=() runs=()
while getopts "b:c:a:r:" opt; do
  case $opt in
    b) base=$OPTARG ;;
    c) contracts+=("$OPTARG") ;;
    a) allowed+=("$OPTARG") ;;
    r) runs+=("$OPTARG") ;;
    *) exit 2 ;;
  esac
done
if [[ -z $base ]] || ((${#runs[@]} > 0 && ${#contracts[@]} == 0)); then
  echo "usage: guard.sh -b <base> [-c <contract commit>...] [-a <allowed prefix>...] [-r <test command>...]; a -r needs a -c" >&2
  exit 2
fi

failed=0
ok() { echo "ok    $1"; }
fail() { echo "FAIL  $1"; [[ -n ${2:-} ]] && printf '      | %s\n' "$2"; failed=1; }
check() { if [[ -z $2 ]]; then ok "$1"; else fail "$1" "$(head -5 <<<"${2%$'\n'}")"; fi; }
label() { git log -1 --format='%h %s' "$1"; }
files_of() { git diff-tree -r --no-renames --no-commit-id --name-only "$1"; }

for ref in "$base" ${contracts[@]+"${contracts[@]}"}; do
  if ! git rev-parse -q --verify "$ref^{commit}" >/dev/null; then
    fail "the commit $ref exists"
    exit 1
  fi
done
base=$(git rev-parse "$base^{commit}")

status=$(git status --porcelain)
check "the worktree has no uncommitted changes" "$status"

# The files of a contract commit before the base are contract files from the start.
declare -A is_contract=() protected=()
not_on_head=""
for c in ${contracts[@]+"${contracts[@]}"}; do
  sha=$(git rev-parse "$c^{commit}")
  is_contract[$sha]=1
  if ! git merge-base --is-ancestor "$sha" HEAD; then
    not_on_head+="$(label "$sha")"$'\n'
  elif git merge-base --is-ancestor "$sha" "$base"; then
    while IFS= read -r f; do [[ -n $f ]] && protected[$f]=1; done < <(files_of "$sha")
  fi
done
check "each contract commit is on HEAD" "$not_on_head"

merges=$(git log --merges --format='%h %s' "$base..HEAD")
check "the range has no merge commit" "$merges"

# Added lines that skip, focus or turn off a test, in Go, Ruby, JS/TS and Python.
markers='t\.Skip(Now|f)?\(|\b(it|test|describe|context)\.(skip|only|todo)\(|\b(xit|xdescribe|xtest|fit|fdescribe)\(|^\s*skip(\(|\s|$)|@pytest\.mark\.(skip|xfail)|@unittest\.skip|//go:build ignore'

forged="" touched="" outside="" skips=""
while IFS= read -r c; do
  [[ -z $c ]] && continue
  if [[ -n ${is_contract[$c]:-} ]]; then
    while IFS= read -r f; do [[ -n $f ]] && protected[$f]=1; done < <(files_of "$c")
    continue
  fi
  if [[ -n $(git show -s --format='%(trailers:key=Contract,valueonly)' "$c") ]]; then
    forged+="$(label "$c")"$'\n'
  fi
  while IFS= read -r f; do
    [[ -z $f ]] && continue
    [[ -n ${protected[$f]:-} ]] && touched+="$(label "$c"): $f"$'\n'
    if ((${#allowed[@]})); then
      in=0
      for p in "${allowed[@]}"; do [[ $f == "$p"* ]] && in=1 && break; done
      ((in)) || outside+="$(label "$c"): $f"$'\n'
    fi
  done < <(files_of "$c")
  added=$(git show -U0 --format= "$c" | grep -E '^\+[^+]' | cut -c2- | grep -E "$markers" || true)
  [[ -n $added ]] && skips+="$(label "$c"): $added"$'\n'
done < <(git rev-list --reverse --no-merges "$base..HEAD")

check "each commit with a Contract trailer is a contract commit" "$forged"
check "no other commit changes, deletes or renames a contract file" "$touched"
((${#allowed[@]})) && check "each changed file is in the scope" "$outside"
check "no added line skips or focuses a test" "$skips"

for cmd in ${runs[@]+"${runs[@]}"}; do
  if out=$(bash -c "$cmd" 2>&1); then ok "passes: $cmd"
  else fail "passes: $cmd" "$(tail -15 <<<"$out")"; fi
done

exit "$failed"

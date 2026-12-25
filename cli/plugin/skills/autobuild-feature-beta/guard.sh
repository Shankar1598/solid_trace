#!/usr/bin/env bash
# Check that the commits of a build kept its contracts.
# Run it in a ticket's worktree after the ticket's last commit, or on the feature branch for the whole branch.
#
#   guard.sh -b <base> [-t <trunk ref>] [-c <contract commit>...] [-a <allowed path prefix>...] [-r <test command>...] [-k]
#
# -b  the commit that the checked range starts after: the ticket's start, or the feature branch's start
# -c  a contract commit that the lead accepted. Each file that it adds or changes is a contract file
#     from that commit on. Give every contract commit of the build, also those before the base.
# -a  a path prefix that the other commits may change; with no -a, any path
# -r  a command that runs the contract tests; it must exit 0. A -r needs at least one -c.
# -k  in a factory Run, run each -r with 'solidtrace check', so that the PR shows its result. The wrapper
#     stamps a check with the commit of the main checkout, so a linked worktree runs its -r directly.
#
# -t  the trunk, such as origin/main. A merge of a commit of the trunk is then allowed: the trunk's own
#     commits are not checked, and the merge is checked for what it changes beyond git's own merge.
#     With no -t, each merge commit fails.
#
# A repository with no contract, such as one that only gets a schema dump, gets the checks of its
# commits and its tree only: no -c and no -r.
#
# It prints one line for each check, ok or FAIL, and exits 1 when a check fails.
set -uo pipefail

base="" trunk=""
contracts=() allowed=() runs=() record_checks=0
while getopts "b:t:c:a:r:k" opt; do
  case $opt in
    b) base=$OPTARG ;;
    t) trunk=$OPTARG ;;
    c) contracts+=("$OPTARG") ;;
    a) allowed+=("$OPTARG") ;;
    r) runs+=("$OPTARG") ;;
    k) record_checks=1 ;;
    *) exit 2 ;;
  esac
done
if [[ -z $base ]] || ((${#runs[@]} > 0 && ${#contracts[@]} == 0)); then
  echo "usage: guard.sh -b <base> [-t <trunk ref>] [-c <contract commit>...] [-a <allowed prefix>...] [-r <test command>...] [-k]; a -r needs a -c" >&2
  exit 2
fi

failed=0
ok() { echo "ok    $1"; }
fail() { echo "FAIL  $1"; [[ -n ${2:-} ]] && printf '      | %s\n' "$2"; failed=1; }
check() { if [[ -z $2 ]]; then ok "$1"; else fail "$1" "$(head -5 <<<"${2%$'\n'}")"; fi; }
label() { git log -1 --format='%h %s' "$1"; }
is_merge() { git rev-parse -q --verify "$1^2" >/dev/null; }
# For a merge, files_of and patch_of give only what it changes beyond git's own merge.
files_of() {
  if is_merge "$1"; then git show --remerge-diff --no-renames --format= --name-only "$1"
  else git diff-tree -r --no-renames --no-commit-id --name-only "$1"; fi
}
patch_of() {
  if is_merge "$1"; then git show --remerge-diff -U0 --format= "$1"
  else git show -U0 --format= "$1"; fi
}

for ref in "$base" ${trunk:+"$trunk"} ${contracts[@]+"${contracts[@]}"}; do
  if ! git rev-parse -q --verify "$ref^{commit}" >/dev/null; then
    fail "the commit $ref exists"
    exit 1
  fi
done
if [[ -n $trunk ]] && ! git show --remerge-diff --format= --name-only HEAD >/dev/null 2>&1; then
  fail "git is 2.35 or newer, to check a merge of the trunk"
  exit 1
fi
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

# With a trunk, the build's commits are the first parents: its merges bring in the commits of other PRs.
range=("$base..HEAD")
[[ -n $trunk ]] && range=(--first-parent "$base..HEAD")
merges=""
while IFS= read -r m; do
  [[ -z $m ]] && continue
  for parent in $(git rev-parse "$m^@" | tail -n +2); do
    [[ -n $trunk ]] && git merge-base --is-ancestor "$parent" "$trunk" && continue
    merges+="$(label "$m")"$'\n'
    break
  done
done < <(git rev-list --merges "${range[@]}")
check "the range has no merge commit${trunk:+ other than of $trunk}" "$merges"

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
  added=$(patch_of "$c" | grep -E '^\+[^+]' | cut -c2- | grep -E "$markers" || true)
  [[ -n $added ]] && skips+="$(label "$c"): $added"$'\n'
done < <(git rev-list --reverse "${range[@]}")

check "each commit with a Contract trailer is a contract commit" "$forged"
check "no other commit changes, deletes or renames a contract file" "$touched"
((${#allowed[@]})) && check "each changed file is in the scope" "$outside"
check "no added line skips or focuses a test" "$skips"

if [[ -z ${SOLIDTRACE_AGENT_SOCKET:-} ]] || ! command -v solidtrace >/dev/null 2>&1 ||
  [[ $(cd "$(git rev-parse --git-dir)" && pwd -P) != "$(cd "$(git rev-parse --git-common-dir)" && pwd -P)" ]]; then
  record_checks=0
fi
quoted() { printf "'%s'" "${1//\'/\'\\\'\'}"; }
# The wrapper runs a check with sh in the Run's folder, so the check names this folder and bash.
# With no verdict, such as after the most checks of an Execution, the command runs directly.
run_test() {
  local out rc=0
  if ((record_checks)); then
    out=$(solidtrace check "cd $(quoted "$PWD") && bash -c $(quoted "$1")" 2>/dev/null </dev/null) || rc=$?
    if [[ $out == "pass "* || $out == "FAIL "* ]]; then
      printf '%s\n' "$out"
      return "$rc"
    fi
  fi
  bash -c "$1" 2>&1
}
for cmd in ${runs[@]+"${runs[@]}"}; do
  if out=$(run_test "$cmd"); then ok "passes: $cmd"
  else fail "passes: $cmd" "$(tail -15 <<<"$out")"; fi
done

exit "$failed"

#!/usr/bin/env bash
# Run the guard or the red check of a build in each of its repositories, from the facts of the build.
# Run it from the folder that the repository paths start from, the superproject's root or the repository,
# in the checkout to test: the ticket's worktree during a ticket, and the feature branch's after it.
#
#   step.sh <run dir> add <ticket> <repository> <kind> <value>
#   step.sh <run dir> guard <ticket>
#   step.sh <run dir> guard branch
#   step.sh <run dir> red <ticket>
#   step.sh <run dir> fail <ticket> <agent> sonnet|opus red|guard|verify
#
# add    appends one fact to <run dir>/steps.tsv. The kinds:
#          start     the ticket's start SHA in that repository; with the ticket "branch", the feature start
#          path      a path prefix that the ticket may change
#          test      a command that runs contract tests, relative to the repository's root: the same command
#                    runs in the ticket's worktree and on the feature branch. It may not name a worktree.
#          contract  a contract commit; it counts for every ticket of the build
#          trunk     with the ticket "branch", the ref that the feature branch merged, such as origin/main
#        The repository is its path from the current folder, "." for the current one.
# guard  runs guard.sh in each repository with a start of the ticket: that start, each contract commit of
#        the repository, and the ticket's paths and tests. "branch" runs it from the feature start, with
#        each contract commit and each test of the repository, no path limit, and merges of the trunk allowed.
#        In a factory Run, "branch" runs each test with 'solidtrace check', so that the PR shows its result.
# red    runs each test command of the ticket. A test command that passes is not red.
# fail   adds a fail of an agent's work to <run dir>/fails.tsv, and prints what comes next. The count is that
#        of the agent with that model in that ticket. <agent> is its role, with a number for a later agent
#        of the role in the ticket, such as fixer-2. An Opus agent that takes over keeps the name.
#
# It records the stages with the solidtrace CLI: "add branch <repository> start" records the Run stage criteria,
# a red check where each command is red records "ticket <ticket> red", and a "guard <ticket>" that passes records
# "ticket <ticket> guard", and "fail" records "ticket <ticket> fail". A check that fails records nothing: the
# lead decides if it is a fail of an agent. The ticket "branch" records nothing more, because the Dispatcher has
# no such ticket. It also takes no fail of a contract writer.
# A record never changes the exit code or the stdout. Its output goes to stderr. With no solidtrace, or one
# that has no such command, it is one note line at most.
#
# It exits 1 when a guard check fails or a test command is not red, and 2 on a usage error.
set -uo pipefail

here=$(cd "$(dirname "$0")" && pwd)
usage() {
  sed -n '6,10p' "$0" | sed 's/^# *//' >&2
  exit 2
}
record() {
  command -v solidtrace >/dev/null 2>&1 || return 0
  local out rc=0
  out=$(solidtrace "$@" 2>&1 </dev/null) || rc=$?
  if ((rc == 2)) && [[ $out == *"unknown command"* ]]; then
    echo "step.sh: this solidtrace has no $1 command: no stage recorded" >&2
  elif [[ -n $out ]]; then
    printf '%s\n' "$out" >&2
  fi
  return 0
}

(($# >= 3)) || usage
run=$1 verb=$2 ticket=$3
facts=$run/steps.tsv

if [[ $verb == add ]]; then
  (($# == 6)) || usage
  case $5 in start | path | test | contract | trunk) ;; *) usage ;; esac
  [[ $6 == *$'\n'* || $3$4 == *$'\t'* ]] && usage
  if [[ $5 == test && $6 == *.claude/worktrees/* ]]; then
    echo "step.sh: a test command must be relative to the repository, not name a worktree: on the feature branch it would test the old code of the ticket" >&2
    exit 2
  fi
  mkdir -p "$run" && printf '%s\t%s\t%s\t%s\n' "$3" "$4" "$5" "$6" >>"$facts" || exit 2
  [[ $3 == branch && $5 == start ]] && record stage criteria
  exit 0
fi
if [[ $verb == fail ]]; then
  (($# == 6)) || usage
  agent=$4 model=$5
  [[ $model == sonnet || $model == opus ]] || usage
  [[ $6 == red || $6 == guard || $6 == verify ]] || usage
  [[ $ticket$agent == *[$'\t\n']* ]] && usage
  printf '%s\t%s\t%s\t%s\n' "$ticket" "$agent" "$model" "$6" >>"$run/fails.tsv" || exit 2
  count=$(awk -F'\t' -v t="$ticket" -v a="$agent" -v m="$model" '$1 == t && $2 == a && $3 == m { n++ } END { print n + 0 }' "$run/fails.tsv")
  if ((count == 1)); then
    next="resume it with the output of the check"
  elif [[ $model == sonnet ]]; then
    next="spawn a fresh opus agent for its role, with the brief and the outputs, and record a decision block"
  else
    next="stop the build. Read rare-cases.md, Opus failed, before you do anything else"
  fi
  echo "fail $count of $agent ($model) in $ticket: $next"
  [[ $ticket == branch || $agent == contract-writer* ]] || record ticket "$ticket" fail
  exit 0
fi
if [[ $verb != guard && $verb != red ]] || (($# != 3)); then usage; fi
[[ -f $facts ]] || {
  echo "step.sh: $facts has no facts: add them first" >&2
  exit 2
}

# values <ticket|*> <repository|*> <kind>: the values of the matching facts, in order, without repeats.
values() {
  awk -F'\t' -v t="$1" -v r="$2" -v k="$3" '
    ($1 == t || t == "*") && ($2 == r || r == "*") && $3 == k {
      v = $0; sub(/^[^\t]*\t[^\t]*\t[^\t]*\t/, "", v)
      if (!(v in seen)) { seen[v] = 1; print v }
    }' "$facts"
}
repos_of() { awk -F'\t' -v t="$1" '$1 == t && $3 == "start" && !(s[$2]++) { print $2 }' "$facts"; }

failed=0
if [[ $verb == red ]]; then
  found=0
  while IFS=$'\t' read -r t repo kind cmd; do
    [[ $t == "$ticket" && $kind == test ]] || continue
    found=1
    echo "== $repo: $cmd"
    if out=$(cd "$repo" && bash -c "$cmd" 2>&1); then
      echo "NOT RED  it passes"
      failed=1
    else
      echo "red      it fails; check that it fails on an assertion, not on a load error"
    fi
    tail -15 <<<"$out" | sed 's/^/      | /'
  done <"$facts"
  ((found)) || {
    echo "step.sh: the ticket $ticket has no test command" >&2
    exit 2
  }
  [[ $ticket == branch ]] || ((failed)) || record ticket "$ticket" red
  exit "$failed"
fi

repos=$(repos_of "$ticket")
[[ -n $repos ]] || {
  echo "step.sh: no repository has a start for $ticket" >&2
  exit 2
}
while IFS= read -r repo; do
  args=(-b "$(values "$ticket" "$repo" start | tail -1)")
  while IFS= read -r v; do [[ -n $v ]] && args+=(-c "$v"); done < <(values '*' "$repo" contract)
  if [[ $ticket == branch ]]; then
    args+=(-k)
    tests=$(values '*' "$repo" test)
    trunk=$(values branch "$repo" trunk | tail -1)
    [[ -n $trunk ]] && args+=(-t "$trunk")
  else
    tests=$(values "$ticket" "$repo" test)
    while IFS= read -r v; do [[ -n $v ]] && args+=(-a "$v"); done < <(values "$ticket" "$repo" path)
  fi
  while IFS= read -r v; do [[ -n $v ]] && args+=(-r "$v"); done <<<"$tests"
  echo "== $repo"
  (cd "$repo" && "$here/guard.sh" "${args[@]}") || failed=1
done <<<"$repos"
[[ $ticket == branch ]] || ((failed)) || record ticket "$ticket" guard
exit "$failed"

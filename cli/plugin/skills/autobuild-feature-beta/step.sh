#!/usr/bin/env bash
# Run the life of a Build ticket: its worktree, its red check, its guard, its stage and its end.
#
#   step.sh init <feature branch>
#   step.sh <run> add <ticket> <repository> <kind> <value>...
#   step.sh <run> open <ticket>
#   step.sh <run> red <ticket|branch>
#   step.sh <run> guard <ticket|branch>
#   step.sh <run> verified <ticket>
#   step.sh <run> fix <ticket>
#   step.sh <run> fail <ticket|branch> <agent> sonnet|opus red|guard|verify
#   step.sh <run> close <ticket>
#   step.sh <run> drop <ticket>
#   step.sh <run> status
#   step.sh <run> brief <ticket|branch> <role> [findings file]
#   step.sh <run> save
#   step.sh restore <feature branch>
#   step.sh <run> unsave
#
# <run> is <git common dir>/solidtrace-autobuild/<feature branch>. init prints it. The script finds the checkouts
# from it, so each verb but init, restore and close runs from any folder. The feature checkout is the worktree that has the feature
# branch. A ticket's worktree has the branch <feature branch>-<ticket>. "branch" is the whole feature branch: the
# work after the last ticket. It has no stage and no record.
#
# init      runs in the repository's checkout, for submodules the superproject's. It switches to the feature branch,
#           and makes it when it does not exist. It makes <run> and saves the text of the person's command in ask.md.
# add       appends facts to <run>/steps.tsv. A repository is "." or the path of a submodule. The kinds:
#             path      a path prefix that the ticket may change
#             test      a command that runs contract tests, relative to the repository's root
#             contract  a contract commit; it counts for every ticket
#             start     the commit that the ticket starts from; with "branch", the feature start. The last one wins.
#             trunk     with "branch", the ref that the feature branch merged, such as origin/main. The last one wins.
#             setup     with "branch" and ".", a command that makes a new worktree ready
#             stage     with ".", the stage of the ticket, to correct it by hand. The last one wins.
#           The script also writes "guarded": the HEAD that the last guard passed on, or "none" when it failed.
# open      makes the ticket's branch and worktree from the tip of the feature branch, then runs the setup commands.
# red       takes the commits at the tip with the trailer "Contract: <ticket>" or "Contract: <ticket> review", and runs
#           their "Contract-Test: <command>" trailers. When each command fails, it adds the commits and commands as facts.
# guard     runs guard.sh in each repository with a start of the ticket. "branch" checks from the feature start, with
#           each contract and test of the build, no path limit, and merges of the trunk allowed. In a factory Run,
#           "branch" runs each test with 'solidtrace check', so that the PR shows its result.
# fail      adds a fail of an agent's work to <run>/fails.tsv, and prints what comes next. The count is that of the
#           agent with that model in that ticket. <agent> is its role, with a number for a later agent of the role.
# close     moves the feature branch forward to the ticket's last commit, and removes its worktree and branch. It
#           does not run from a folder of that worktree.
# status    prints the stage and the next step of each ticket.
# brief     prints what an agent of the role needs to start.
# save      pushes the build as it is to the branch <feature branch>-unfinished of each repository of the build: the
#           commits, then one commit with the work that is not committed, and in the first repository with <run>. It
#           takes the open ticket's worktree, else the feature checkout, and changes nothing in them. It prints a line
#           "NOT SAVED" for each change that it does not take, and exits 1.
# restore   runs in a new checkout that has no <run>, and makes the build from the save.
#           It names each submodule that has no save. When it fails, it can run again.
# unsave    deletes the save. No verb takes away commits that a person made on the branch of the save.
#
# The function "move" has the stages, and the solidtrace record of each step. A verb that is not legal in the stage
# changes nothing. The script writes the new stage, then records it. init and "add branch <repository> start" record
# the Run stage criteria. A record never changes the exit code or the stdout: with no solidtrace, or one that has no
# such command, it is one note line on stderr at most.
#
# It exits 1 when a check fails, a command is not red, or a verb is not legal now, and 2 on a usage error or a
# missing fact.
set -uo pipefail

here=$(cd "$(dirname "$0")" && pwd)
usage() {
  sed -n 's/^#   \(step\.sh .*\)/\1/p' "$0" >&2
  exit 2
}
die() {
  local rc=$1
  shift
  printf 'step.sh: %s\n' "$*" >&2
  exit "$rc"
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

# move <stage> <verb>: sets the new stage and the event to record, or fails when the verb is not legal.
# It is the ticketTable of factory/dispatcher/stages.go, so that the Dispatcher accepts each record.
to="" event=""
move() {
  case $1:$2 in
    none:open | contract:open) to=contract event="" ;;
    contract:red) to=build event=red ;;
    build:guard) to=verify event=guard ;;
    verify:verified) to=clean_up event=verified ;;
    clean_up:guard) to=review event=cleaned ;;
    review:guard) to=review event=guard ;;
    review:fix) to=fixing event=fix ;;
    fixing:red) to=fixing event=red ;;
    fixing:guard) to=review event=fixed ;;
    review:close | "done:close") to="done" event="done" ;;
    build:fail | verify:fail | clean_up:fail) to=build event=fail ;;
    fixing:fail) to=fixing event=fail ;;
    "done:drop" | dropped:drop) return 1 ;;
    *:drop) to=dropped event=drop ;;
    *) return 1 ;;
  esac
}
# next_of <ticket> <stage>: the next step of an open ticket.
next_of() {
  case $2 in
    none) echo "open $1" ;;
    contract) echo "spawn the contract-writer, then red $1" ;;
    build) echo "spawn the implementer, or resume the agent that failed, then guard $1" ;;
    verify) echo "spawn the verifier, then verified $1" ;;
    clean_up) echo "spawn the clean-up agent, then guard $1" ;;
    review) echo "run solidtrace:code-review one time, then fix $1 or close $1" ;;
    fixing) echo "spawn the review-test-writer for the bugs, then red $1. Then spawn the fixer, then guard $1" ;;
  esac
}

add_fact() { printf '%s\t%s\t%s\t%s\n' "$1" "$2" "$3" "$4" >>"$facts" || exit 2; }
last() { awk -F'\t' -v t="$1" -v r="$2" -v k="$3" '$1 == t && $2 == r && $3 == k { v = $4 } END { print v }' "$facts"; }
# values <ticket|*> <repository> <kind>: the values in order, without repeats and without those of a dropped ticket.
values() {
  awk -F'\t' -v t="$1" -v r="$2" -v k="$3" '
    NR == FNR { if ($3 == "stage") stage[$1] = $4; next }
    ($1 == t || (t == "*" && stage[$1] != "dropped")) && $2 == r && $3 == k {
      v = $0; sub(/^[^\t]*\t[^\t]*\t[^\t]*\t/, "", v)
      if (!(v in seen)) { seen[v] = 1; print v }
    }' "$facts" "$facts"
}
add_once() { grep -qxF -- "$4" <<<"$(values "$1" "$2" "$3")" || add_fact "$@"; }
repos_with() { awk -F'\t' -v t="$1" -v k="$2" '$1 == t && $3 == k && !(s[$2]++) { print $2 }' "$facts"; }
tickets() { awk -F'\t' '$1 != "branch" && !(s[$1]++) { print $1 }' "$facts"; }
stage_of() {
  local s
  s=$(last "$1" . stage)
  echo "${s:-none}"
}
ended() { [[ $1 == "done" || $1 == dropped ]]; }

exists() { git -C "$1" rev-parse -q --verify "refs/heads/$2" >/dev/null; }
head_of() { git -C "$1" rev-parse HEAD; }
on_branch() { [[ $(git -C "$1" symbolic-ref -q --short HEAD) == "$2" ]]; }
# listed <branch>: the folder that git has for the worktree with the branch, also when the folder is gone.
listed() {
  git --git-dir="$common" worktree list --porcelain |
    awk -v b="branch refs/heads/$1" '/^worktree / { p = substr($0, 10) } $0 == b { print p }'
}
# A folder with no .git is not a checkout: git would answer for the repository around it.
checkout_of() {
  local p
  p=$(listed "$1")
  [[ -n $p && (-e $p/.git || -f $p/HEAD) ]] && git -C "$p" rev-parse --show-toplevel
}
# at <root> <repository>: sets dir to the checkout of the repository.
at() {
  dir=$1
  [[ $2 == . ]] && return 0
  dir=$1/$2
  [[ -e $dir/.git ]] || die 2 "$dir has no checkout of the submodule $2"
}
# find_root: sets root to the feature checkout, or to the worktree of the ticket.
find_root() {
  local b=$feature
  [[ $1 == branch ]] || b=$feature-$1
  root=$(checkout_of "$b")
  [[ -n $root ]] || die 2 "no worktree has the branch $b checked out"
}
# find_repos: sets repos to the repositories with a start of the ticket.
find_repos() {
  local r
  repos=$(repos_with "$1" start)
  [[ -n $repos ]] || die 2 "no repository has a start for $1"
  while IFS= read -r r; do
    [[ -z $r || -n $(last "$1" "$r" start) ]] ||
      die 2 "$1 has a path in $r, but no start there. Add the stage contract to $1, run open $1 again, then add the stage that it had"
  done <<<"$(repos_with "$1" path)"
}
# unclean <root>: what is not committed in the root, without the submodules of $repos: they have their own check.
unclean() {
  local r skip=()
  while IFS= read -r r; do [[ $r == . ]] || skip+=(":(exclude)$r"); done <<<"$repos"
  git -C "$1" status --porcelain -- . ${skip[@]+"${skip[@]}"}
}
# stray <root>: changes outside the repositories of the ticket. They would be lost with the worktree.
stray() {
  unclean "$1"
  grep -qxF . <<<"$repos" || git -C "$1" log --format='commit %h %s' "refs/heads/$feature..HEAD"
}

# branch_next: sets line to the state of the feature branch, and next to its next step.
branch_next() {
  local r root dir
  line="the last guard passed on the present HEAD" next="solidtrace:open-pr"
  root=$(checkout_of "$feature")
  while IFS= read -r r; do
    dir=$root/$r
    if [[ -z $root || ! -e $dir/.git || $(last branch "$r" guarded) != "$(head_of "$dir")" ]]; then
      line="no guard passed on the present HEAD" next="guard branch"
      return 0
    fi
  done <<<"$(repos_with branch start)"
}
# print_next [ticket]: the next step of the ticket, or of the first open one, or of the feature branch.
print_next() {
  local t s line next
  for t in ${1:-$(tickets)}; do
    s=$(stage_of "$t")
    if ! ended "$s"; then
      echo "next: $(next_of "$t" "$s")"
      return 0
    fi
  done
  branch_next
  echo "next: $next"
}
legal() {
  stage=$(stage_of "$ticket")
  move "$stage" "$verb" && return 0
  echo "step.sh: $verb is not legal for $ticket: its stage is $stage. Nothing changed." >&2
  if ended "$stage"; then print_next >&2; else print_next "$ticket" >&2; fi
  exit 1
}
# advance [record]: writes the new stage, then gives the other record, then that of the event.
advance() {
  [[ $stage == "$to" ]] || add_fact "$ticket" . stage "$to"
  (($# == 0)) || record ticket "$ticket" "$@"
  [[ -z $event ]] || record ticket "$ticket" "$event"
}

# ignore_worktrees: else a worktree is an untracked file of the feature checkout, and guard branch fails on it.
ignore_worktrees() {
  git -C "$root" check-ignore -q "$path" || {
    mkdir -p "$common/info" && echo "/.claude/worktrees/" >>"$common/info/exclude" || exit 1
  }
}
# run_setup <worktree>: runs the setup commands of the build in it.
run_setup() {
  local c out
  while IFS= read -r c; do
    [[ -n $c ]] || continue
    out=$(cd "$1" && bash -c "$c" 2>&1 </dev/null) || {
      echo "step.sh: the setup command failed: $c" >&2
      tail -15 <<<"$out" | sed 's/^/      | /' >&2
      return 1
    }
  done <<<"$(values branch . setup)"
}

check_test() {
  [[ $1 != *.claude/worktrees/* ]] ||
    die 2 "a test command must be relative to the repository, not name a worktree: on the feature branch it would test the old code of the ticket"
}

init() {
  local ask f file="" text why
  git check-ref-format "refs/heads/$feature" || die 2 "$feature is not a branch name"
  if ! root=$(git rev-parse --show-toplevel) || ! git rev-parse -q --verify HEAD >/dev/null; then
    die 2 "run init in a checkout that has a commit"
  fi
  common=$(git rev-parse --path-format=absolute --git-common-dir)
  if ! on_branch "$root" "$feature"; then
    if exists "$root" "$feature"; then git switch -q "$feature"; else git switch -q -c "$feature"; fi || exit 1
  fi
  run=$common/solidtrace-autobuild/$feature
  facts=$run/steps.tsv ask=$run/ask.md
  mkdir -p "$run" && touch "$facts" || exit 2
  if [[ -z $(last branch . start) ]]; then
    add_fact branch . start "$(head_of "$root")"
    record stage criteria
  fi
  echo "run=$run"
  if [[ ! -s $ask ]]; then
    text=""
    for f in "${CLAUDE_CONFIG_DIR:-$HOME/.claude}"/projects/*/"${CLAUDE_CODE_SESSION_ID:-none}".jsonl; do
      [[ ! -f $f ]] || file=$f
    done
    if ! command -v jq >/dev/null 2>&1; then
      why="there is no jq"
    elif [[ -z $file ]]; then
      why="there is no transcript of this session"
    else
      why="the command has no arguments in the transcript"
      text=$(jq -nRr 'last(inputs | fromjson? | select(.type? == "user" and .isSidechain != true) | .message.content?
        | if type == "array" then .[] | .text? else . end | strings
        | capture("\\A\\s*(<command-message>[^<]*</command-message>\\s*)?<command-name>/solidtrace:autobuild-feature-beta</command-name>\\s*(<command-message>[^<]*</command-message>\\s*)?<command-args>(?<args>[\\s\\S]*)</command-args>\\s*\\z")
        | .args) // empty' "$file" 2>/dev/null)
    fi
    if [[ $text != *[![:space:]]* ]]; then
      echo "no ask: $why. Write the person's ask in $ask"
      return 0
    fi
    printf '%s\n' "$text" >"$ask.new" && mv "$ask.new" "$ask" || exit 2
  fi
  echo "ask=$ask"
}

add() {
  local repo=$1 kind=$2 v
  shift 2
  [[ -n $repo && $repo != *[$'\t\n']* && $repo != /* && $repo != */ && /$repo/ != */../* ]] || die 2 "a repository is . or the path of a submodule, not $repo"
  case $kind in
    path | test | contract) ;;
    start) (($# == 1)) || usage ;;
    trunk) [[ $# == 1 && $ticket == branch ]] || usage ;;
    setup) [[ $ticket == branch && $repo == . ]] || usage ;;
    stage)
      [[ $# == 1 && $ticket != branch && $repo == . ]] || usage
      case $1 in contract | build | verify | clean_up | review | fixing | done | dropped) ;; *) usage ;; esac
      ;;
    *) usage ;;
  esac
  for v in "$@"; do
    [[ -n $v && $v != *$'\n'* ]] || die 2 "a value is one line of text"
    [[ $kind == test ]] && check_test "$v"
  done
  mkdir -p "$run" || exit 2
  for v in "$@"; do add_fact "$ticket" "$repo" "$kind" "$v"; done
  if [[ $ticket == branch && $kind == start ]]; then record stage criteria; fi
}

open() {
  local t s r tip out wt path admin tb=$feature-$ticket fresh=0 started
  for t in $(tickets); do
    s=$(stage_of "$t")
    [[ $t == "$ticket" ]] || ended "$s" || [[ $s == none && -z $(repos_with "$t" start) ]] || {
      echo "step.sh: $t is open: only one ticket is open at a time. Nothing changed." >&2
      print_next "$t" >&2
      exit 1
    }
  done
  repos=$(repos_with "$ticket" path)
  [[ -n $repos ]] || die 2 "$ticket has no path fact: add the paths that it may change"
  find_root branch
  while IFS= read -r r; do
    [[ $r == . || $(git -C "$root" ls-files -s -- "$r") == "160000 "*$'\t'"$r" ]] ||
      die 2 "$r is not a submodule of $root"
  done <<<"$repos"

  started=$(repos_with "$ticket" start)
  [[ -n $started ]] || ! exists "$root" "$tb" ||
    die 1 "the branch $tb exists, but this build did not make it: delete it, or use another ticket id"
  wt=$(checkout_of "$tb")
  # A killed "git worktree add" leaves this lock on a folder that has only a part of the files.
  if [[ -n $wt ]]; then
    admin=$(git -C "$wt" rev-parse --absolute-git-dir)
    if grep -qs '^initializing' "$admin/locked"; then
      git -C "$root" worktree remove -f -f "$wt" || exit 1
      wt=""
    fi
  fi

  while IFS= read -r r; do
    if [[ $r != . && ! -e $root/$r/.git ]]; then git -C "$root" submodule -q update --init -- "$r" || exit 1; fi
    at "$root" "$r"
    if [[ -z $(last branch "$r" start) ]]; then
      if ! on_branch "$dir" "$feature"; then
        if exists "$dir" "$feature"; then git -C "$dir" switch -q "$feature"; else git -C "$dir" switch -q -c "$feature"; fi || exit 1
      fi
      add_fact branch "$r" start "$(head_of "$dir")"
    fi
    tip=$(git -C "$dir" rev-parse -q --verify "refs/heads/$feature") || die 1 "$dir has no branch $feature"
    if [[ $r != . ]]; then dir=$wt/$r; fi
    if [[ -z $(last "$ticket" "$r" start) || ($r != . && (-z $wt || ! -e $dir/.git)) ]] || ! exists "$dir" "$tb"; then
      [[ $(last "$ticket" "$r" start) == "$tip" ]] || add_fact "$ticket" "$r" start "$tip"
    fi
  done <<<"$repos"

  if [[ -z $wt ]]; then
    fresh=1
    path=$root/.claude/worktrees/${tb//\//-}
    ignore_worktrees
    [[ -e $path ]] || git -C "$root" worktree remove --force "$path" 2>/dev/null
    if exists "$root" "$tb"; then
      git -C "$root" worktree add -q "$path" "$tb"
    else
      git -C "$root" worktree add -q -b "$tb" "$path" "refs/heads/$feature"
    fi || exit 1
    wt=$(checkout_of "$tb")
  fi
  while IFS= read -r r; do
    [[ $r != . ]] || continue
    dir=$wt/$r
    if [[ ! -e $dir/.git ]]; then
      # It also fails when the superproject names a commit that is not pushed. The clone is then there.
      out=$(git -C "$wt" submodule -q update --init 2>&1) ||
        echo "step.sh: git submodule update --init did not finish: $(tail -1 <<<"$out")" >&2
      [[ -e $dir/.git ]] || die 1 "$dir has no checkout of the submodule $r"
    fi
    on_branch "$dir" "$tb" && continue
    if exists "$dir" "$tb"; then
      git -C "$dir" switch -q "$tb"
    else
      git -C "$dir" fetch -q "$root/$r" "refs/heads/$feature" &&
        git -C "$dir" switch -q --no-track -c "$tb" "$(last "$ticket" "$r" start)"
    fi || exit 1
  done <<<"$repos"

  if ((fresh)) || [[ $stage == none ]]; then
    run_setup "$wt" || die 1 "repair the cause, then run open $ticket again"
  fi
  advance
  echo "worktree: $wt"
  print_next "$ticket"
}

# trailer <key> <commit>: the values of the trailer in the commit of $dir, one on each line.
trailer() { git -C "$dir" show -s --format="%(trailers:key=$1,valueonly,unfold)" "$2"; }
red() {
  local r c cmd out i failed=0 own commits=() tests=() call=()
  find_root "$ticket"
  find_repos "$ticket"
  while IFS= read -r r; do
    at "$root" "$r"
    c=$(head_of "$dir") own=()
    # Only from the tip down: a commit of an implementer with a forged trailer is below another commit.
    while [[ $c != "$(last "$ticket" "$r" start)" ]]; do
      grep -qxF -e "$ticket" -e "$ticket review" <<<"$(trailer Contract "$c")" || break
      own=("$r"$'\t'"$c" ${own[@]+"${own[@]}"})
      c=$(git -C "$dir" rev-parse -q --verify "$c^") || break
    done
    for i in ${own[@]+"${own[@]}"}; do
      commits+=("$i")
      while IFS= read -r cmd; do
        [[ -n $cmd ]] || continue
        check_test "$cmd"
        grep -qxF -- "$r"$'\t'"$cmd" <<<"$(printf '%s\n' ${tests[@]+"${tests[@]}"})" || tests+=("$r"$'\t'"$cmd")
      done <<<"$(trailer Contract-Test "${i#*$'\t'}")"
    done
  done <<<"$repos"
  ((${#commits[@]})) || die 2 "no commit at the tip has the trailer \"Contract: $ticket\" or \"Contract: $ticket review\""
  ((${#tests[@]})) || die 2 "no contract commit at the tip has a trailer \"Contract-Test: <command>\""

  for i in "${tests[@]}"; do
    r=${i%%$'\t'*} cmd=${i#*$'\t'}
    at "$root" "$r"
    echo "== $r: $cmd"
    if out=$(cd "$dir" && bash -c "$cmd" 2>&1 </dev/null); then
      echo "NOT RED  it passes"
      failed=1
    else
      echo "red      it fails; check that it fails on an assertion, not on a load error"
    fi
    [[ -z $out ]] || tail -15 <<<"$out" | sed 's/^/      | /'
  done
  ((failed == 0)) || exit 1

  # Facts only now: when the writer amends a commit that was not red, the old one must not stay a contract.
  for i in "${commits[@]}"; do
    add_once "$ticket" "${i%%$'\t'*}" contract "${i#*$'\t'}"
    call+=(--contract "${i#*$'\t'}")
  done
  for i in "${tests[@]}"; do
    add_once "$ticket" "${i%%$'\t'*}" test "${i#*$'\t'}"
    call+=(--test "${i#*$'\t'}")
  done
  if [[ $ticket == branch ]]; then
    echo "next: spawn the fixer, then guard branch"
    return 0
  fi
  advance contract "${call[@]}"
  print_next "$ticket"
}

# run_guard <repository> <guard.sh arguments>: a submodule that has the commits of the build is not a change of ".".
run_guard() {
  local r=$1 n=${GIT_CONFIG_COUNT:-0}
  shift
  cd "$dir" || return 1
  if [[ $r == . && $repos == *$'\n'* && -z $(unclean "$root") ]]; then
    export "GIT_CONFIG_COUNT=$((n + 1))" "GIT_CONFIG_KEY_$n=diff.ignoreSubmodules" "GIT_CONFIG_VALUE_$n=all"
  fi
  "$here/guard.sh" "$@" 2>&1 </dev/null
}
guard() {
  local r v out sha trunk scope=$ticket failed=0 checks=0 args guarded=()
  find_root "$ticket"
  find_repos "$ticket"
  [[ $ticket != branch ]] || scope='*'
  while IFS= read -r r; do
    at "$root" "$r"
    sha=$(head_of "$dir")
    args=(-b "$(last "$ticket" "$r" start)")
    while IFS= read -r v; do [[ -z $v ]] || args+=(-c "$v"); done <<<"$(values '*' "$r" contract)"
    while IFS= read -r v; do [[ -z $v ]] || args+=(-r "$v"); done <<<"$(values "$scope" "$r" test)"
    if [[ $ticket == branch ]]; then
      trunk=$(last branch "$r" trunk)
      args+=(-k ${trunk:+-t "$trunk"})
    else
      while IFS= read -r v; do [[ -z $v ]] || args+=(-a "$v"); done <<<"$(values "$ticket" "$r" path)"
    fi
    if out=$(run_guard "$r" "${args[@]}"); then
      checks=$((checks + $(grep -c '^ok    ' <<<"$out")))
      guarded+=("$r"$'\t'"$sha")
    else
      failed=1
      echo "== $r"
      grep -v '^ok    ' <<<"$out"
    fi
  done <<<"$repos"
  out=""
  grep -qxF . <<<"$repos" || out=$(stray "$root")
  if [[ -n $out ]]; then
    failed=1
    printf '== .\nFAIL  no change is outside the repositories of the ticket\n'
    head -5 <<<"$out" | sed 's/^/      | /'
  fi
  if ((failed)); then
    while IFS= read -r r; do add_fact "$ticket" "$r" guarded none; done <<<"$repos"
    echo "guard $ticket: FAIL"
    exit 1
  fi
  for v in "${guarded[@]}"; do add_fact "$ticket" "${v%%$'\t'*}" guarded "${v#*$'\t'}"; done
  echo "guard $ticket: pass ($checks checks)"
  if [[ $ticket == branch ]]; then
    print_next
  else
    advance
    print_next "$ticket"
  fi
}

fail() {
  local agent=$1 model=$2 count next
  [[ $model == sonnet || $model == opus ]] || usage
  [[ $3 == red || $3 == guard || $3 == verify ]] || usage
  [[ -n $agent && $agent != *[$'\t\n']* ]] || usage
  printf '%s\t%s\t%s\t%s\n' "$ticket" "$agent" "$model" "$3" >>"$run/fails.tsv" || exit 2
  count=$(awk -F'\t' -v t="$ticket" -v a="$agent" -v m="$model" '$1 == t && $2 == a && $3 == m { n++ } END { print n + 0 }' "$run/fails.tsv")
  if ((count == 1)); then
    next="resume it with the output of the check"
  elif [[ $model == sonnet ]]; then
    next="spawn a fresh opus agent for its role, with the brief and the outputs, and record a decision block"
  else
    next="stop the build. Read rare-cases.md, Opus failed, before you do anything else"
  fi
  echo "fail $count of $agent ($model) in $ticket: $next"
  stage=$(stage_of "$ticket")
  # The Dispatcher counts no fail of a contract writer.
  [[ $ticket != branch && $agent != contract-writer* ]] && move "$stage" fail || return 0
  advance
  [[ $next == stop* ]] || print_next "$ticket"
}

close() {
  local r wt out tb=$feature-$ticket no="Nothing changed."
  find_root branch
  local feature_root=$root
  wt=$(listed "$tb")
  # Else the shell of the lead stands in a folder that is gone.
  [[ -z $wt || $(pwd -P)/ != "$wt"/* ]] || die 1 "close $ticket: this shell is in the worktree that close removes: run cd $feature_root first. $no"
  cd "$feature_root" || exit 1
  if [[ $stage == "done" ]]; then
    if [[ -z $(listed "$tb") ]] && ! exists "$feature_root" "$tb"; then
      echo "close $ticket: it is closed"
      print_next
      return 0
    fi
    while IFS= read -r r; do
      git -C "$feature_root/$r" merge-base --is-ancestor "$(last "$ticket" "$r" guarded)" "refs/heads/$feature" 2>/dev/null ||
        die 1 "close $ticket: its stage is done, but $feature does not have its last commit in $r. $no"
    done <<<"$(repos_with "$ticket" start)"
  else
    find_root "$ticket"
    wt=$root
    find_repos "$ticket"
    while IFS= read -r r; do
      at "$wt" "$r"
      [[ $(last "$ticket" "$r" guarded) == "$(head_of "$dir")" ]] ||
        die 1 "close $ticket: the last guard did not pass on the HEAD of $r: run guard $ticket. $no"
      out=$dir
      at "$feature_root" "$r"
      on_branch "$dir" "$feature" || die 1 "close $ticket: $dir is not on the branch $feature. $no"
      git -C "$out" merge-base --is-ancestor "$(head_of "$dir")" HEAD 2>/dev/null ||
        die 1 "close $ticket: $feature in $dir has commits that the ticket does not have. $no"
      [[ $r == . ]] || out=$(git -C "$out" status --porcelain)
      [[ $r == . || -z $out ]] || die 1 "close $ticket: $r has changes that are not committed. $no"$'\n'"$out"
    done <<<"$repos"
    out=$(stray "$wt")
    [[ -z $out ]] || die 1 "close $ticket: $wt has changes that are not committed, or are not in a repository of the ticket. $no"$'\n'"$out"
    while IFS= read -r r; do
      at "$feature_root" "$r"
      out=$(last "$ticket" "$r" guarded)
      [[ $r == . ]] || git -C "$dir" fetch -q "$wt/$r" "refs/heads/$tb" || exit 1
      git -C "$dir" merge -q --ff-only "$out" || exit 1
    done <<<"$repos"
  fi
  advance

  wt=$(listed "$tb")
  if [[ -n $wt ]]; then
    if [[ $wt == */.claude/worktrees/* && -d $wt && ! -e $wt/.git ]]; then
      # A remove that was killed. git does not remove a folder with no .git.
      rm -rf "$wt" && git worktree prune || exit 1
    else
      git worktree remove --force "$wt" || exit 1
    fi
  fi
  if exists "$feature_root" "$tb"; then git branch -q -d "$tb" || exit 1; fi
  echo "close $ticket: $feature has its commits, and its worktree is gone"
  print_next
}

status() {
  local t s wt line next left=0
  [[ -n $(tickets) ]] || echo "no ticket has a fact"
  for t in $(tickets); do
    s=$(stage_of "$t")
    if ended "$s"; then
      echo "$t: $s"
      continue
    fi
    left=1
    wt=$(checkout_of "$feature-$t")
    [[ $s != none ]] || s="not open"
    echo "$t: $s${wt:+, in $wt}. next: $(next_of "$t" "$(stage_of "$t")")"
  done
  if ((left == 0)) && [[ -n $(tickets) ]]; then
    branch_next
    echo "branch: $line. next: $next"
  fi
}

# find_place: sets ticket to the open ticket that has a start, or to branch, and repos to the repositories of the build.
find_place() {
  local t
  ticket=branch
  for t in $(tickets); do
    ended "$(stage_of "$t")" || [[ -z $(repos_with "$t" start) ]] || ticket=$t
  done
  repos=$(printf '.\n%s\n' "$(repos_with branch start)" | awk 'NF && !(s[$0]++)')
}
# in_ticket <repository>: the open ticket's worktree has the work of the repository. It always has that of ".".
in_ticket() { [[ $ticket != branch && ($1 == . || -n $(last "$ticket" "$1" start)) ]]; }

# fetch_save: sets sha to the tip of the branch of the save in the repository of $dir. It is empty when there is none.
fetch_save() {
  sha=$(git -C "$dir" ls-remote origin "refs/heads/$feature-unfinished") || return 1
  [[ -n $sha ]] || return 0
  git -C "$dir" fetch -q origin "refs/heads/$feature-unfinished" || return 1
  sha=$(git -C "$dir" rev-parse FETCH_HEAD)
}
is_save() { [[ $(git -C "$dir" show -s --format=%s "$sha") == "$save_subject" ]]; }
not_a_save="its branch of the save has commits that are not a save"
# not_taken: the changes that save does not take: in a submodule that is not of the ticket or of the build, and in the
# feature checkout while a ticket is open.
not_taken() {
  local r out
  while IFS= read -r r; do
    if [[ -z $r ]] || in_ticket "$r" || { [[ $ticket == branch ]] && grep -qxF -- "$r" <<<"$repos"; }; then continue; fi
    echo "NOT SAVED $r: $root/$r has changes, and it is not a repository of ${ticket/#branch/the build}"
  done <<<"$(git -C "$root" status --porcelain=v2 | awk '$1 == 1 && $3 ~ /^S/ && $3 != "S..."' | cut -d' ' -f9-)"
  [[ $ticket != branch ]] || return 0
  out=$(unclean "$1")
  [[ -z $out ]] || printf 'NOT SAVED %s: it has changes outside the worktree of %s\n%s\n' "$1" "$ticket" "$out"
}

save() {
  local r f sha feature_root wt="" index failed=0 left
  find_place
  find_root branch
  feature_root=$root
  if [[ $ticket != branch ]]; then find_root "$ticket" && wt=$root; fi
  index=$(mktemp) || exit 2
  # The work goes in with an index of its own, so that a save that is killed leaves the checkout as it was.
  staged() { GIT_INDEX_FILE=$index git -C "$dir" -c advice.addEmbeddedRepo=false "$@"; }
  while IFS= read -r r; do
    if in_ticket "$r"; then at "$wt" "$r"; else at "$feature_root" "$r"; fi
    cp "$(git -C "$dir" rev-parse --path-format=absolute --git-path index)" "$index" &&
      staged add -A && staged reset -q -- .claude/worktrees || exit 1
    if [[ $r == . ]]; then
      while IFS= read -r f; do
        sha=$(git -C "$dir" hash-object -w --no-filters -- "$run/$f") &&
          staged update-index --add --cacheinfo "100644,$sha,$saved_run/$f" || exit 1
      done <<<"$(cd "$run" && find . -type f | sed 's#^\./##')"
    fi
    if fetch_save && [[ -n $sha ]] && ! is_save; then
      echo "NOT SAVED $r: $not_a_save"
      failed=1
      continue
    fi
    sha=$(staged write-tree) && sha=$(git -C "$dir" commit-tree -p HEAD -m "$save_subject" "$sha") || exit 1
    if git -C "$dir" push -q --no-verify --force origin "$sha:refs/heads/$feature-unfinished"; then
      echo "saved $r: $feature-unfinished"
    else
      echo "NOT SAVED $r: the push failed"
      failed=1
    fi
  done <<<"$repos"
  rm -f "$index"
  left=$(not_taken "$feature_root")
  [[ -z $left ]] || { echo "$left"; failed=1; }
  return "$failed"
}

# take_save <repository>: sets sha to the commit of the save in the repository of $dir. It fails when there is none.
take_save() {
  fetch_save || die 1 "origin of $1 does not answer: run restore again"
  [[ -n $sha ]] || return 1
  is_save || die 1 "$1: $not_a_save. Move them to another branch, and run restore again"
}
# put_back: the checkout of $dir is at the commit below the save. Its work comes back, and is not committed.
put_back() { git -C "$dir" read-tree -m -u HEAD "$sha" && git -C "$dir" reset -q; }

restore() {
  local r start out sha path tb wt saved_facts
  root=$(git rev-parse --show-toplevel) || die 2 "run restore in the repository's checkout"
  common=$(git rev-parse --path-format=absolute --git-common-dir)
  run=$common/solidtrace-autobuild/$feature
  [[ ! -e $run ]] || die 1 "$run is here: run status. Only when it is not the stopped build, move it away and run restore again"
  dir=$root
  take_save . || die 1 "origin has no $feature-unfinished"
  saved_facts=$(mktemp) || exit 2
  git show "$sha:$saved_run/steps.tsv" >"$saved_facts" || die 1 "the save has no facts"
  facts=$saved_facts
  find_place
  tb=$feature-$ticket

  while IFS= read -r r; do
    if [[ $r != . && ! -e $root/$r/.git ]]; then
      # It also fails when the superproject names a commit that is not pushed. The clone is then there.
      git -C "$root" submodule -q update --init -- "$r" 2>/dev/null
    fi
    at "$root" "$r"
    take_save "$r" || {
      echo "step.sh: there is no save of $r: its work is not here" >&2
      continue
    }
    start=$(last "$ticket" "$r" start)
    if [[ $ticket == branch || -z $start ]]; then start=$sha^; fi
    if ! on_branch "$dir" "$feature"; then
      if exists "$dir" "$feature"; then git -C "$dir" switch -q "$feature"; else git -C "$dir" switch -q --no-track -c "$feature" "$start"; fi || exit 1
    fi
    git -C "$dir" merge -q --ff-only "$start" 2>/dev/null && [[ $(head_of "$dir") == "$(git -C "$dir" rev-parse "$start")" ]] ||
      die 1 "$feature in $dir has commits that the build does not have, or changes that are not committed"
    if ! in_ticket "$r"; then put_back || exit 1; fi
  done <<<"$repos"

  wt=$root
  if [[ $ticket != branch ]]; then
    path=$root/.claude/worktrees/${tb//\//-}
    ignore_worktrees
    dir=$root
    take_save . || exit 1
    git worktree add -q -b "$tb" "$path" "$sha^" || exit 1
    # Else a restore that fails now cannot run again. The save still has all of it.
    trap 'git -C "$root" worktree remove -f -f "$path"; git -C "$root" branch -q -D "$tb"' EXIT
    wt=$path dir=$path
    put_back || exit 1
    while IFS= read -r r; do
      [[ $r != . ]] || continue
      in_ticket "$r" || continue
      dir=$wt/$r
      git -C "$wt" submodule -q update --init -- "$r" 2>/dev/null
      [[ -e $dir/.git ]] || die 1 "$dir has no checkout of the submodule $r: run restore again"
      take_save "$r" || continue
      git -C "$dir" switch -q --no-track -c "$tb" "$sha^" && put_back || exit 1
    done <<<"$repos"
  fi
  # Last, so that restore is refused only where all of the build is.
  mkdir -p "${run%/*}" && mv "$wt/$saved_run" "$run" || exit 1
  trap - EXIT
  facts=$run/steps.tsv
  rm -f "$saved_facts"
  [[ $ticket == branch ]] || run_setup "$wt" || echo "step.sh: repair the cause, and run the setup command in $wt" >&2
  status
}

unsave() {
  local r sha failed=0
  find_place
  find_root branch
  while IFS= read -r r; do
    at "$root" "$r"
    fetch_save || failed=1
    [[ -n $sha ]] || continue
    is_save || {
      echo "$r: $not_a_save. They stay"
      failed=1
      continue
    }
    git -C "$dir" push -q --no-verify origin --delete "$feature-unfinished" || failed=1
  done <<<"$repos"
  return "$failed"
}

brief() {
  local role=$1 file=${2:-} found="" pstack r v start trunk scope=$ticket files=() flags=() body=""
  [[ $role =~ ^[a-z][a-z-]*$ && $role != common && -f $here/briefs/$role.md ]] || die 2 "there is no role $role in $here/briefs"
  if [[ -n $file ]]; then
    [[ $role != review-test-writer ]] || flags=(--bugs)
    found=$(solidtrace review findings "$file" ${flags[@]+"${flags[@]}"} </dev/null) || die 1 "solidtrace review findings $file failed"
  fi
  find_root "$ticket"
  pstack=$("$here/../../bin/solidtrace-pstack" 2>/dev/null)
  [[ -z $pstack ]] || files+=("$pstack/skills/poteto-mode/"{SKILL,worker}.md)
  files+=("$here/briefs/common.md" "$here/briefs/$role.md")
  case $role in
    product)
      files+=("$run/ask.md")
      body="Write the criteria: $run/acceptance.md"
      ;;
    designer)
      files+=("$run/ask.md" "$run/acceptance.md" "$run/design.md")
      body="Write the design note: $run/design.md
Write one file for each ticket: $run/tickets/<ticket>.md
Add the paths of each ticket, where <repository> is . or the path of a submodule:
  $(printf '%q %q' "$here/step.sh" "$run") add <ticket> <repository> path <prefix>...
Add a command that a new worktree needs before the tests run:
  $(printf '%q %q' "$here/step.sh" "$run") add branch . setup <command>"
      ;;
    *)
      if [[ $ticket != branch ]]; then
        files+=("$run/tickets/$ticket.md")
      else
        scope='*'
        for v in "$run"/tickets/*.md; do
          r=${v##*/}
          [[ $(stage_of "${r%.md}") == dropped ]] || files+=("$v")
        done
      fi
      files+=("$run/design.md")
      find_repos "$ticket"
      ;;
  esac
  echo "Read these files first, in this order:"
  for v in "${files[@]}"; do [[ ! -f $v ]] || echo "- $v"; done
  echo
  echo "Work in: $root"
  [[ $role == product || $role == designer ]] || echo "Ticket: $ticket"
  [[ -z $body ]] || printf '%s\n' "$body"
  if [[ -n ${repos:-} ]]; then
    local paths="" commands="" contracts="" diffs=""
    while IFS= read -r r; do
      at "$root" "$r"
      if [[ $ticket != branch ]]; then
        while IFS= read -r v; do [[ -z $v ]] || paths+="- $dir/$v"$'\n'; done <<<"$(values "$ticket" "$r" path)"
      fi
      while IFS= read -r v; do [[ -z $v ]] || commands+="- in $dir: $v"$'\n'; done <<<"$(values "$scope" "$r" test)"
      while IFS= read -r v; do [[ -z $v ]] || contracts+="- $dir/$v"$'\n'; done <<<"$(
        values '*' "$r" contract | while IFS= read -r v; do
          git -C "$dir" diff-tree -r --no-renames --no-commit-id --name-only "$v" 2>/dev/null
        done | sort -u
      )"
      start=$(last "$ticket" "$r" start) trunk=""
      [[ $ticket != branch ]] || trunk=$(last branch "$r" trunk)
      if [[ -n $trunk ]]; then v="$trunk...HEAD"; else v="$start HEAD"; fi
      diffs+="- cd $(printf %q "$dir") && git diff $v"$'\n'
    done <<<"$repos"
    [[ -z $paths ]] || printf '\nPaths that the ticket may change:\n%s' "$paths"
    [[ -z $commands ]] || printf '\nTest commands:\n%s' "$commands"
    [[ -z $contracts ]] || printf '\nContract files. They must not change:\n%s' "$contracts"
    printf '\nDiff commands:\n%s' "$diffs"
  fi
  [[ -z $found ]] || printf '\nFindings:\n%s\n' "$found"
}

# The folder of the save that has <run>, and the subject of its commit.
saved_run=.solidtrace-unfinished save_subject="Save the unfinished build [skip ci]"
if [[ ${1:-} == init || ${1:-} == restore ]]; then
  (($# == 2)) || usage
  feature=$2 ticket="" root="" dir="" repos=""
  "$1"
  exit 0
fi

(($# >= 2)) || usage
run=${1%/} verb=$2 ticket=${3:-} root="" dir="" repos="" stage=""
case $verb:$# in
  status:2 | save:2 | unsave:2) ;;
  open:3 | red:3 | guard:3 | verified:3 | fix:3 | close:3 | drop:3 | fail:6 | brief:4 | brief:5) ;;
  add:*) (($# >= 6)) || usage ;;
  *) usage ;;
esac
common=${run%/solidtrace-autobuild/*} feature=${run##*/solidtrace-autobuild/}
if [[ $run != */solidtrace-autobuild/?* ]] || ! common=$(cd "$common" 2>/dev/null && pwd -P) ||
  [[ $(git --git-dir="$common" rev-parse --path-format=absolute --git-common-dir 2>/dev/null) != "$common" ]]; then
  die 2 "$1 is not <git common dir>/solidtrace-autobuild/<feature branch>: init prints it"
fi
run=$common/solidtrace-autobuild/$feature
facts=$run/steps.tsv
[[ $# == 2 || $ticket =~ ^[A-Za-z0-9][A-Za-z0-9._-]*$ ]] || die 2 "a ticket id has letters, digits, '.', '_' and '-' only"
[[ $verb == add || -f $facts ]] || die 2 "$facts has no facts: run init first"

case $verb in
  add | fail | brief) "$verb" "${@:4}" ;;
  status | save | unsave) "$verb" ;;
  *)
    if [[ $ticket != branch ]]; then
      grep -qxF -- "$ticket" <<<"$(tickets)" || die 2 "$ticket has no facts"
      legal
    elif [[ $verb != red && $verb != guard ]]; then
      die 2 "branch is not a ticket: it has no $verb"
    fi
    case $verb in
      open | red | guard | close) "$verb" ;;
      verified | fix | drop)
        advance
        if [[ $verb == drop ]]; then print_next; else print_next "$ticket"; fi
        ;;
    esac
    ;;
esac

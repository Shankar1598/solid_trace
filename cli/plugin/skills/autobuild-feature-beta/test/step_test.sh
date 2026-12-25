#!/usr/bin/env bash
# Run step.sh on builds of one repository: the life of a ticket, its records, what each verb refuses, and the briefs.
# shellcheck disable=SC2016,SC2034,SC2329
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
S=$(cd "$here/.." && pwd)/step.sh
tmp=$(cd "$(mktemp -d)" && pwd -P)
trap 'rm -rf "$tmp"' EXIT
export HOME=$tmp/home GIT_CONFIG_NOSYSTEM=1 GIT_CONFIG_GLOBAL=$tmp/gitconfig
export GIT_AUTHOR_DATE="2026-01-01T00:00:00Z" GIT_COMMITTER_DATE="2026-01-01T00:00:00Z"
mkdir -p "$HOME" "$tmp/elsewhere"
git config --global user.name Test
git config --global user.email test@example.com
git config --global init.defaultBranch main

# No call reaches the real socket: each test runs with a fake solidtrace, or with none on the PATH.
unset SOLIDTRACE_AGENT_SOCKET SOLIDTRACE_PLUGIN_DIRS CLAUDE_CONFIG_DIR CLAUDE_CODE_SESSION_ID
tools=$tmp/tools
mkdir -p "$tools"
for t in awk bash cat cut dirname env git grep head ls mkdir mv rm sed sh sort tail touch wc; do
  ln -s "$(command -v "$t")" "$tools/$t"
done
mkdir -p "$tmp/jq" && ln -s "$(command -v jq)" "$tmp/jq/jq"
nojq=$tools nocli=$tools:$tmp/jq
cli_log=$tmp/cli.log
# fake <name> <body>: a solidtrace that logs its arguments, one call on each line, then runs <body>.
fake() {
  mkdir -p "$tmp/fakes/$1"
  printf '#!/usr/bin/env bash\nprintf "%%s\\n" "$*" >>%q\n%s\n' "$cli_log" "$2" >"$tmp/fakes/$1/solidtrace"
  chmod +x "$tmp/fakes/$1/solidtrace"
  echo "$tmp/fakes/$1:$nocli"
}
recorder=$(fake recorder 'exit 0')
noisy=$(fake noisy 'echo "T1: contract -> build"; exit 0')
older=$(fake older 'printf "solidtrace: unknown command \"%s\"\nhelp[1]:\n  Run \`solidtrace --help\`\n" "$1" >&2; exit 2')
broken=$(fake broken 'echo "solidtrace ticket: could not record: boom" >&2; exit 1')
cli=$recorder

failed=0 code=0 out="" err="" log="" run="" W="" top=""
check() {
  if eval "$2"; then echo "ok    $1"; else
    echo "FAIL  $1"
    printf '      | exit %s; stdout: %s; stderr: %s; solidtrace got: %s\n' "$code" "$out" "$err" "$log"
    failed=1
  fi
}
# call <step.sh arguments>: from a folder outside the repository. Sets code, out, err and log (the fake's calls).
call() {
  : >"$cli_log"
  code=0
  (cd "${from:-$tmp/elsewhere}" && PATH=$cli "$S" "$@") >"$tmp/stdout" 2>"$tmp/stderr" || code=$?
  out=$(<"$tmp/stdout") err=$(<"$tmp/stderr") log=$(<"$cli_log")
}
step() { call "$run" "$@"; }
has() { [[ $out == *"$1"* ]]; }
errs() { [[ $err == *"$1"* ]]; }
stage() { awk -F'\t' -v t="$1" '$1 == t && $3 == "stage" { s = $4 } END { print s }' "$run/steps.tsv"; }
tip() { git -C "$1" rev-parse "${2:-HEAD}"; }
commit() {
  git -C "$1" add -A
  git -C "$1" commit -qm "$2" ${3:+-m "$3"}
}
# lib <root> <a> <b>: the code of the repository. The contract tests want a=1 and b=1.
lib() { echo "a() { echo $2; }; b() { echo $3; }" >"$1/app/lib.sh"; }
want() { echo "source app/lib.sh; [[ \$($2) == 1 ]]" >"$1/test/$2_test.sh"; }

# scene <name>: a new repository with the feature branch, and a ticket T1 that may change app/.
scene() {
  top=$tmp/$1 run=$tmp/$1/.git/solidtrace-autobuild/feature/cart W=$tmp/$1/.claude/worktrees/feature-cart-T1
  git init -q "$top"
  mkdir -p "$top/app" "$top/test"
  lib "$top" 0 0
  echo start >"$top/test/README"
  commit "$top" Start
  from=$top call init feature/cart
  step add T1 . path app/
}
# contract <root> <ticket> <a|b> [review]
contract() {
  want "$1" "$3"
  commit "$1" "Test $3" "Contract: $2${4:+ $4}"$'\n'"Contract-Test: bash test/$3_test.sh"
}
# upto <stage>: takes T1 to the stage with the real verbs.
upto() {
  step open T1
  [[ $1 != contract ]] || return 0
  contract "$W" T1 a
  step red T1
  [[ $1 != build ]] || return 0
  lib "$W" 1 0
  commit "$W" "Build a"
  step guard T1
  [[ $1 != verify ]] || return 0
  step verified T1
  [[ $1 != clean_up ]] || return 0
  step guard T1
  [[ $1 != review ]] || return 0
  step fix T1
}

# The life of a ticket, with a fix round.
life() {
  local all="" text=""
  keep() { all+=${log:+$log$'\n'} text+="$out [$code]"$'\n' notes+=$err; }
  notes=""
  scene "$1"
  step open T1 && keep
  contract "$W" T1 a && first=$(tip "$W")
  step red T1 && keep
  step guard T1 && keep
  step fail T1 implementer sonnet guard && keep
  lib "$W" 1 0 && commit "$W" "Build a"
  step guard T1 && keep
  step verified T1 && keep
  step guard T1 && keep
  step guard T1 && keep
  step fix T1 && keep
  contract "$W" T1 b review && second=$(tip "$W")
  step red T1 && keep
  lib "$W" 1 1 && commit "$W" "Build b" && built=$(tip "$W")
  step guard T1 && keep
  step close T1 && keep
  records=$all said=${text//"$tmp/$1"/<top>}
}
life whole
want_records="ticket T1 contract --contract $first --test bash test/a_test.sh
ticket T1 red
ticket T1 fail
ticket T1 guard
ticket T1 verified
ticket T1 cleaned
ticket T1 guard
ticket T1 fix
ticket T1 contract --contract $second --test bash test/b_test.sh
ticket T1 red
ticket T1 fixed
ticket T1 done
"
log=$records
check "the life of a ticket gives exactly the records that the Dispatcher accepts" '[[ $records == "$want_records" ]]'
check "close moves the feature branch to the last commit, and removes the worktree and its branch" \
  '[[ $(tip "$top" feature/cart) == "$built" && ! -e $W && $(git -C "$top" branch --format="%(refname:short)") == $'\''feature/cart\nmain'\'' ]]'
plain=$said
for name in nocli older broken noisy; do
  cli=${!name}
  life "with-$name"
  out=$said
  check "the exit codes and the stdout are the same with this solidtrace: $name" '[[ $said == "$plain" ]]'
done
cli=$older
scene notes && upto build
check "an older solidtrace gives one note for each record, on stderr" '((code == 0)) && [[ $(grep -c "no stage recorded" <<<"$err") == 2 && $(wc -l <<<"$err") == 2 ]]'
cli=$broken
scene boom && upto build
check "the output of a record that fails reaches stderr" '((code == 0)) && errs "could not record: boom"'
step add branch . start "$(tip "$top" main)"
check "a record that fails does not change the exit code of add" '((code == 0)) && [[ $log == "stage criteria" ]]'
cli=$recorder

# The feature checkout is a linked worktree, and the main checkout stays on main.
scene linked && git -C "$top" switch -q main
git -C "$top" worktree add -q "$tmp/side" feature/cart
main=$top top=$tmp/side W=$tmp/side/.claude/worktrees/feature-cart-T1
upto review
built=$(tip "$W")
step close T1
check "a build in a linked worktree does not touch the main checkout" \
  '((code == 0)) && [[ $(tip "$tmp/side") == "$built" && $(git -C "$main" branch --show-current) == main && ! -e $W && ! -e $main/.claude ]]'

# Each stage with each verb. The table is that of factory/dispatcher/stages.go.
scene table && upto contract
legal=" contract:open contract:red build:guard verify:verified clean_up:guard review:guard review:fix review:close fixing:red \
fixing:guard done:close contract:drop build:drop verify:drop clean_up:drop review:drop fixing:drop "
wrong="" tried=0
for s in contract build verify clean_up review fixing "done" dropped; do
  step add T1 . stage "$s"
  before=$(<"$run/steps.tsv")
  for verb in open red guard verified fix close drop; do
    [[ $legal != *" $s:$verb "* ]] || continue
    tried=$((tried + 1))
    step "$verb" T1
    [[ $code == 1 && -z $log && -z $out && $err == *"$verb is not legal for T1: its stage is $s"*"next: "* &&
      $(<"$run/steps.tsv") == "$before" ]] || wrong+=" $s:$verb"
  done
done
out=$wrong
check "a verb that is not legal in the stage exits 1, says the stage and the next step, and changes and records nothing" \
  '[[ -z $wrong && $tried == 39 ]]'
scene unopened
for verb in red guard verified fix close; do
  step "$verb" T1
  check "$verb is not legal before open" '((code == 1)) && errs "next: open T1" && [[ -z $log ]]'
done

# A failed guard.
scene lost && upto build
lib "$W" 0 1 && commit "$W" "Build the wrong one"
before=$(stage T1)
code=0 && : >"$cli_log"
out=$(PATH=$cli "$S" "$run" guard T1 2>&1 | tail -1 || true; PATH=$cli "$S" "$run" verified T1 2>&1) || code=$?
log=$(<"$cli_log")
check "verified after a failed guard whose exit code a pipe hid changes and records nothing" \
  '((code == 1)) && [[ -z $log && $(stage T1) == build && $before == build ]] && has "guard T1: FAIL" && has "its stage is build"'
step guard T1
check "a guard that fails prints only the FAIL lines with their detail, then the result" \
  '((code == 1)) && [[ $out == "== ."$'\''\n'\''"FAIL  passes: bash test/a_test.sh"*"guard T1: FAIL" && $out != *"ok    "* && -z $log ]]'
lib "$W" 1 0 && commit "$W" "Build a"
step guard T1
check "a guard that passes prints one line and the next step" \
  '((code == 0)) && [[ $out =~ ^guard\ T1:\ pass\ \([0-9]+\ checks\)$'\''\n'\''next:\ spawn\ the\ verifier,\ then\ verified\ T1$ ]]'

scene flaky && upto contract
echo "[[ -e $tmp/service ]]" >"$W/test/a_test.sh"
commit "$W" "Test the service" $'Contract: T1\nContract-Test: bash test/a_test.sh'
step red T1
touch "$tmp/service"
step guard T1 && step verified T1 && step guard T1
[[ $(stage T1) == review ]] || check "the ticket is in review" false
rm "$tmp/service"
base=$(tip "$top")
step guard T1
check "a guard can fail on a commit that a guard passed before" '((code == 1)) && [[ -z $log ]]'
step close T1
check "close after a failed guard on the same commit changes and records nothing" \
  '((code == 1)) && [[ -z $log && $(stage T1) == review && $(tip "$top") == "$base" && -d $W ]]'

# What close refuses.
scene refused && upto review
base=$(tip "$top")
echo x >"$W/app/late.txt" && commit "$W" "A late commit"
step close T1
check "close refuses a commit that no guard saw" \
  '((code == 1)) && errs "run guard T1" && [[ -z $log && $(stage T1) == review && $(tip "$top") == "$base" ]]'
step guard T1
echo x >"$W/app/open.txt"
from=$W/app step close T1
check "close refuses to run from the worktree that it removes" \
  '((code == 1)) && errs "run cd $top first" && [[ -z $log && -e $W/.git && $(stage T1) == review ]]'
step close T1
check "close refuses a worktree with a change that is not committed" '((code == 1)) && errs "app/open.txt" && [[ -z $log && -e $W/app/open.txt ]]'
rm "$W/app/open.txt"
echo x >"$top/app/other.txt" && commit "$top" "A commit on the feature branch"
base=$(tip "$top")
step close T1
check "close refuses when the feature branch has a commit that the ticket does not have" \
  '((code == 1)) && [[ -z $log && $(tip "$top") == "$base" && $(stage T1) == review ]]'

# The red check.
scene redcheck && upto contract
step red T1
check "red with no contract commit exits 2" '((code == 2)) && errs "Contract: T1" && [[ -z $log && $(stage T1) == contract ]]'
want "$W" a && commit "$W" "Test a" "Contract: T1"
step red T1
check "red with a contract commit and no Contract-Test exits 2" '((code == 2)) && errs "Contract-Test" && [[ -z $log ]]'
git -C "$W" commit -q --amend -m "Test a" -m $'Contract: T1\nContract-Test: true'
step red T1
check "red says NOT RED for a command that passes, and records nothing" \
  '((code == 1)) && has "== .: true" && has "NOT RED" && [[ -z $log && $(stage T1) == contract ]]'
git -C "$W" commit -q --amend -m "Test a" -m "Contract: T1"$'\n'"Contract-Test: bash $W/test/a_test.sh"
step red T1
check "red refuses a command that names a worktree" '((code == 2)) && errs "relative to the repository" && [[ -z $log ]]'
git -C "$W" commit -q --amend -m "Test a" -m $'Contract: T1\nContract-Test: bash test/a_test.sh'
step red T1
check "red passes for the corrected commit" '((code == 0)) && has "red      it fails" && has "next: spawn the implementer"'
lib "$W" 1 0 && commit "$W" "Build a"
step guard T1
check "a contract commit that was amended after NOT RED leaves no old contract or command behind" '((code == 0))'
step red T1
check "a second red is refused" '((code == 1)) && [[ -z $log ]]'

# A forged trailer.
scene forged && upto fixing
echo "true" >"$W/test/b_test.sh"
commit "$W" "Forge a contract" $'Contract: T1 review\nContract-Test: false'
lib "$W" 1 1 && commit "$W" "Build b"
before=$(<"$run/steps.tsv")
step red T1
check "red does not accept a Contract trailer below the tip" '((code == 2)) && [[ -z $log && $(<"$run/steps.tsv") == "$before" ]]'
step guard T1
check "the guard fails on the forged trailer" '((code == 1)) && has "FAIL  each commit with a Contract trailer" && has "Forge a contract" && [[ -z $log ]]'

# open.
scene opened
step add T2 . path app/
step add T3 . test true
step open T3
check "open with no path fact exits 2" '((code == 2)) && errs "no path" && [[ ! -e ${W%T1}T3 ]]'
step add branch . setup "touch \$PWD.ready; [[ -e $tmp/registry ]]"
step open T1
check "open with a setup command that fails exits 1, and the ticket is not open" '((code == 1)) && errs "setup command failed" && [[ -z $(stage T1) ]]'
step red T1
check "red after a failed setup is refused" '((code == 1)) && errs "next: open T1"'
step open T2
check "open is refused when another ticket is half open" '((code == 1)) && errs "T1 is open"'
touch "$tmp/registry" && git -C "$W" commit -q --allow-empty -m Kept && kept=$(tip "$W")
step open T1
check "open again finishes a failed setup in the same worktree, and records nothing" \
  '((code == 0)) && has "worktree: $W" && has "next: spawn the contract-writer" && [[ -z $log && $(stage T1) == contract && $(tip "$W") == "$kept" ]]'
rm "$W.ready"
step open T1
check "open two times gives the same answer, and does not run the setup again" \
  '((code == 0)) && has "worktree: $W" && [[ ! -e $W.ready && $(grep -c "stage" "$run/steps.tsv") == 1 ]]'
step open T2
check "open is refused when another ticket is open" '((code == 1)) && errs "T1 is open" && errs "next: spawn the contract-writer, then red T1" && [[ -z $(git -C "$top" branch --list "*T2") ]]'
check "the worktrees are not a change of the feature checkout" '[[ -z $(git -C "$top" status --porcelain) ]]'

scene killed
step open T1
step add T1 . stage contract
admin=$(git -C "$W" rev-parse --absolute-git-dir)
echo initializing >"$admin/locked" && rm "$W/app/lib.sh"
step open T1
check "open makes a worktree again that a killed git left with a part of its files" '((code == 0)) && [[ -e $W/app/lib.sh && -z $(git -C "$W" status --porcelain) ]]'
rm -rf "$W"
step open T1
check "open makes a worktree again whose folder is gone" '((code == 0)) && [[ -e $W/app/lib.sh ]]'

scene foreign
git -C "$top" branch feature/cart-T1 main
step open T1
check "open refuses a ticket branch that it did not make" '((code == 1)) && errs "did not make it" && [[ -z $(stage T1) ]]'
step open T9
check "a ticket with no facts exits 2" '((code == 2)) && errs "T9 has no facts"'
step add T1 api path app/
step open T1
check "open refuses a repository that is not a submodule" '((code == 2)) && errs "api is not a submodule"'

# A crash of close, just after the stage: the fake kills step.sh.
scene crash && upto review
killer=$(fake killer 'kill -9 "$(cat '"$tmp"'/pid)"')
code=0
{ PATH=$killer bash -c 'echo $$ >"$1/pid"; exec "$2" "$3" close T1' _ "$tmp" "$S" "$run" || code=$?; } >/dev/null 2>&1
check "the crash test stops close before it removes the worktree" '((code == 137)) && [[ $(stage T1) == done && -d $W ]]'
rm "$W/.git"
step close T1
check "close finishes after a crash, also when the worktree is half removed, and gives the lost record again" \
  '((code == 0)) && [[ $log == "ticket T1 done" && ! -e $W && -z $(git -C "$top" branch --list "*T1") ]]'
step close T1
check "close of a closed ticket does and records nothing" '((code == 0)) && [[ -z $log ]] && has "next: guard branch"'

scene by-hand && upto verify
step add T1 . stage "done"
step close T1
check "close with a stage of done that is not true keeps the worktree" '((code == 1)) && errs "does not have its last commit" && [[ -z $log && -e $W/app/lib.sh ]]'

# A dropped ticket.
scene dropped && upto build
step add T2 . path app/
step drop T1
check "drop records the drop and names the next ticket" '((code == 0)) && [[ $log == "ticket T1 drop" ]] && has "next: open T2"'
step drop T1
check "a second drop is refused" '((code == 1)) && [[ -z $log ]]'
W2=${W%T1}T2
step open T2
contract "$W2" T2 b && step red T2
lib "$W2" 0 1 && commit "$W2" "Build b"
step guard T2
check "the contract of a dropped ticket does not break the guard of the next one" '((code == 0)) && [[ $log == "ticket T2 guard" ]]'
step verified T2 && step guard T2 && step close T2
step guard branch
check "the contract and the test of a dropped ticket do not break guard branch" '((code == 0)) && [[ -z $log ]]'
step add T3 . path app/ && step drop T3
check "a ticket can be dropped before it is open" '((code == 0)) && [[ $log == "ticket T3 drop" && $(stage T3) == dropped ]]'

# The feature branch.
scene branch && upto review
step status
check "status gives the stage, the worktree and the next step of an open ticket" \
  '[[ $out == "T1: review, in $W. next: run solidtrace:code-review one time, then fix T1 or close T1" ]]'
step close T1
check "the last close sends the lead to guard branch" 'has "next: guard branch"'
step status
check "status asks for guard branch when it did not run" '[[ $out == $'\''T1: done\nbranch: no guard passed on the present HEAD. next: guard branch'\'' ]]'
step guard branch
check "guard branch passes and records nothing" '((code == 0)) && has "guard branch: pass" && has "next: solidtrace:open-pr" && [[ -z $log ]]'
before=$(<"$run/steps.tsv")
step status
check "status says that guard branch passed, and writes nothing" 'has "branch: the last guard passed on the present HEAD. next: solidtrace:open-pr" && [[ $(<"$run/steps.tsv") == "$before" && -z $log ]]'
lib "$top" 4 0 && commit "$top" "Break a"
step status
check "status asks for guard branch after a new commit" 'has "next: guard branch"'
step guard branch
check "guard branch tests the code of the branch" '((code == 1)) && has "FAIL  passes: bash test/a_test.sh"'
git -C "$top" reset -q --hard HEAD^
step status
check "a guard branch that failed is the last one, also when the HEAD goes back" 'has "next: guard branch"'
contract "$top" branch b review
step red branch
check "red branch adds the review tests of the whole branch and records nothing" '((code == 0)) && has "== .: bash test/b_test.sh" && [[ -z $log ]] && ! has "a_test.sh"'
lib "$top" 1 1 && echo note >"$top/notes.txt" && commit "$top" "Build b"
step guard branch
check "guard branch has no path limit, and knows the contracts of the branch" '((code == 0))'
git -C "$top" switch -q -c trunk main
echo x >"$top/other.txt" && commit "$top" "Another PR" "Contract: T1"
git -C "$top" switch -q feature/cart && git -C "$top" merge -q --no-ff -m "Merge the trunk" trunk
step guard branch
check "guard branch fails on a merge with no trunk fact" '((code == 1)) && has "FAIL  the range has no merge commit"'
step add branch . trunk trunk
step guard branch
check "guard branch passes a merge of the trunk" '((code == 0))'
step brief branch verifier
check "the diff command of the branch starts from the trunk when a trunk is a fact" 'has "git diff trunk...HEAD"'
git -C "$top" switch -q main
step guard branch
check "a verb says when no worktree has the feature branch" '((code == 2)) && errs "no worktree has the branch feature/cart"'
git -C "$top" switch -q feature/cart

# In a factory Run. As the wrapper does: sh runs the check in another folder, and the output comes only with a FAIL.
checker=$(fake checker '[[ $1 == check ]] || exit 0
if o=$(cd / && sh -c "$2" 2>&1); then echo "pass $2: exit status 0 in 1ms"; else echo "FAIL $2: exit status 1 in 1ms"; echo "$o"; exit 1; fi')
full=$(fake full '[[ $1 == check ]] || exit 0; echo "solidtrace check: an Execution records at most 20 different checks" >&2; exit 1')
export SOLIDTRACE_AGENT_SOCKET=$tmp/socket
cli=$checker
step guard branch
check "in a Run, guard branch runs each test through solidtrace check" '((code == 0)) && [[ $(grep -c "^check cd " <<<"$log") == 2 ]]'
cli=$full
step guard branch
check "a check that cannot be recorded does not fail the guard" '((code == 0)) && [[ $log == *"check cd "* ]]'
cli=$checker
scene inrun && upto verify
check "in a Run, the guard of a ticket records no check" '[[ $log == "ticket T1 guard" ]]'
unset SOLIDTRACE_AGENT_SOCKET
cli=$recorder

scene scope && upto build
lib "$W" 1 0 && echo x >"$W/notes.txt" && commit "$W" "Note it"
step guard T1
check "a file outside the paths fails the guard of a ticket" '((code == 1)) && has "Note it: notes.txt"'
step add T1 . path notes.txt test/
step guard T1
check "add takes more than one value" '((code == 0))'
echo true >"$W/test/a_test.sh" && commit "$W" "Loosen the test"
step verified T1 && step guard T1
check "a changed contract test fails the guard" '((code == 1)) && has "Loosen the test: test/a_test.sh"'

# The fails.
scene fails && upto build
# next <label> <text> <record> <stage after> <fail arguments>
next() {
  local label=$1 text=$2 record=$3 after=$4
  shift 4
  step fail "$@"
  check "$label" '((code == 0)) && has "$text" && [[ $log == "$record" && $(stage T1) == "$after" ]]'
}
next "the first fail of a Sonnet agent: resume it" "resume it" "ticket T1 fail" build T1 implementer sonnet guard
step add T1 . stage clean_up
next "another agent has its own count, and a fail in clean_up goes back to build" "fail 1 of clean-up" "ticket T1 fail" build T1 clean-up sonnet guard
step add T1 . stage verify
next "the second fail of a Sonnet agent: a fresh Opus agent, and back to build" "spawn a fresh opus" "ticket T1 fail" build T1 implementer sonnet verify
next "the first fail of the Opus agent that took over: resume it" "resume it" "ticket T1 fail" build T1 implementer opus guard
next "the second fail of an Opus agent: stop the build" "stop the build" "ticket T1 fail" build T1 implementer opus guard
check "a stop has no next step" '! has "next: "'
step add T1 . stage fixing
next "a fail in fixing stays in fixing" "resume it" "ticket T1 fail" fixing T1 fixer sonnet guard
step add T1 . stage review
next "a stage with no fail counts it, and does not move or record" "fail 2 of fixer" "" review T1 fixer sonnet guard
step add T1 . stage build
next "the Dispatcher takes no fail of a contract writer" "resume it" "" build T1 contract-writer opus red
next "a fail on the feature branch is not recorded" "resume it" "" build branch fixer-2 sonnet verify
next "the same role in another ticket has its own count" "fail 1 of implementer" "" build T2 implementer sonnet verify
check "fails.tsv has one line for each fail" '[[ $(wc -l <"$run/fails.tsv") == 10 ]]'
for bad in "T1 fixer haiku guard" "T1 fixer sonnet lint" "T1 fixer sonnet"; do
  read -ra words <<<"$bad"
  step fail "${words[@]}"
  check "a fail with a wrong value exits 2 and counts nothing: $bad" '((code == 2)) && [[ -z $log && $(wc -l <"$run/fails.tsv") == 10 ]]'
done

# Usage.
before=$(<"$run/steps.tsv")
for bad in "add T1 . size 3" "add T1 . path" "add T1 . stage lost" "add branch . stage build" "add T1 . setup true" "add T1 . trunk main" \
  "add T1 . start a b" "bogus T1" "open" "open T1 T2" "status T1" "brief T1" "save T1" "unsave T1" "restore"; do
  read -ra words <<<"$bad"
  step "${words[@]}"
  check "a wrong call exits 2, prints the usage and adds no fact: $bad" \
    '((code == 2)) && [[ $(grep -c "^step.sh" <<<"$err") == 15 && $(wc -l <<<"$err") == 15 && $(<"$run/steps.tsv") == "$before" ]]'
done
for bad in "add T1 /api path app/" "add T1 ../api path app/" "add T1/x . path app/" "open branch" "close branch" "verified branch"; do
  read -ra words <<<"$bad"
  step "${words[@]}"
  check "a wrong value exits 2 and adds no fact: $bad" '((code == 2)) && [[ -n $err && $(<"$run/steps.tsv") == "$before" ]]'
done
step add T1 . path app/ ""
check "add checks each value before it adds the first" '((code == 2)) && [[ $(<"$run/steps.tsv") == "$before" ]]'
step add T1 . test "bash $W/test/a_test.sh"
check "a test command that names a worktree exits 2" '((code == 2)) && errs "relative to the repository"'
for bad in "$tmp/run" "$top/solidtrace-autobuild/feature/cart" "$top/.git/solidtrace-autobuild" "$tmp/none/.git/solidtrace-autobuild/x"; do
  call "$bad" status
  check "a run folder of another form exits 2: ${bad#"$tmp"}" '((code == 2)) && errs "init prints it"'
done
call "$top/.git/solidtrace-autobuild/other" status
check "a run folder with no facts exits 2" '((code == 2)) && errs "run init first"'

# init.
fresh() {
  top=$tmp/$1 run=$tmp/$1/.git/solidtrace-autobuild/feature/cart
  git init -q "$top" && echo x >"$top/x" && commit "$top" Start
}
start() { from=$top call init feature/cart; }
fresh first
start
check "init makes the branch, the run folder and the feature start, and records the stage criteria" \
  '((code == 0)) && [[ $out == "run=$run"* && $(git -C "$top" branch --show-current) == feature/cart && $log == "stage criteria" &&
     $(<"$run/steps.tsv") == $'\''branch\t.\tstart\t'\''$(tip "$top" main) ]]'
echo y >"$top/x" && commit "$top" Later && git -C "$top" switch -q main
start
check "init again goes to the branch, and keeps the feature start" \
  '((code == 0)) && [[ $(git -C "$top" branch --show-current) == feature/cart && -z $log && $(wc -l <"$run/steps.tsv") == 1 ]] && grep -q "$(tip "$top" main)" "$run/steps.tsv"'
fresh present && git -C "$top" switch -q -c feature/cart
start
check "init takes the branch that is checked out" '((code == 0)) && [[ $log == "stage criteria" && $(wc -l <"$run/steps.tsv") == 1 ]]'
from=$top call init "bad..name"
check "init refuses a name that is not a branch name" '((code == 2)) && [[ $(git -C "$top" branch --show-current) == feature/cart ]]'

# The ask. The transcript has an older command, other entries, and ends in half a line.
session=11111111-2222-3333-4444-555555555555
transcripts=$HOME/.claude/projects/-work-shop
mkdir -p "$transcripts"
command_entry() {
  jq -nc --arg name "$1" --arg args "$2" '{type: "user", isSidechain: false, message: {role: "user",
    content: "<command-message>\($name)</command-message>\n<command-name>/\($name)</command-name>\n<command-args>\($args)</command-args>"}}'
}
transcript() {
  {
    echo '{"type":"summary","summary":"x"}'
    command_entry solidtrace:autobuild-feature-beta "an older ask"
    command_entry solidtrace:autobuild-feature-beta "$1"
    command_entry solidtrace:code-review "another command"
    jq -nc '{type: "user", message: {role: "user", content: [{type: "tool_result", content: "<command-name>/solidtrace:autobuild-feature-beta</command-name>\n<command-args>not the ask</command-args>"}]}}'
    jq -nc '{type: "user", message: {role: "user", content: "I typed <command-name>/solidtrace:autobuild-feature-beta</command-name>\n<command-args>a quote</command-args>"}}'
    printf '{"type":"user","message":{"role":"us'
  } >"$transcripts/$session.jsonl"
}
export CLAUDE_CODE_SESSION_ID=$session
ask=$'Build the cart: a < b && c > d, "quoted" \\n $HOME\n\nEnd with </command-args> in the text & a 100% total'
transcript "$ask"
fresh asked && start
check "init saves the arguments of the last command as they are" '((code == 0)) && has "ask=$run/ask.md" && [[ $(<"$run/ask.md") == "$ask" ]]'
transcript "a new ask"
start
check "init keeps an ask.md that exists" 'has "ask=$run/ask.md" && [[ $(<"$run/ask.md") == "$ask" ]]'
fresh asked-list
jq -c 'if .message.content | type == "string" then .message.content = [{type: "text", text: .message.content}] else . end' \
  <<<"$(command_entry solidtrace:autobuild-feature-beta "a list")" >"$transcripts/$session.jsonl"
start
check "init reads a command whose content is a list" '[[ $(<"$run/ask.md") == "a list" ]]'
# noask <label> <reason>
noask() {
  check "$1" '((code == 0)) && has "run=$run" && has "'"$2"'" && has "Write the person'\''s ask in $run/ask.md" && [[ ! -e $run/ask.md ]]'
}
transcript "  "
fresh empty && start
noask "init with empty arguments says that the lead writes ask.md" "no arguments"
transcript "$ask"
cli=$nojq
fresh nojq && start
noask "init with no jq says that the lead writes ask.md" "no jq"
cli=$recorder
export CLAUDE_CODE_SESSION_ID=none-such
fresh notranscript && start
noask "init with no transcript says that the lead writes ask.md" "no transcript"
unset CLAUDE_CODE_SESSION_ID
fresh nosession && start
noask "init with no session says that the lead writes ask.md" "no transcript"

# The briefs.
finder=$(fake finder '[[ $* == "review findings"* ]] || exit 0; echo "F2 app/lib.sh:1 the total is wrong"')
mkdir -p "$tmp/plugins/pstack/skills"
export SOLIDTRACE_PLUGIN_DIRS=$tmp/plugins/pstack
scene briefs
step brief branch product
skill=${S%/step.sh}
check "the brief of the product agent names what to read and where to write, and leaves out a file that is not there" \
  '[[ $out == "Read these files first, in this order:
- $skill/briefs/common.md
- $skill/briefs/product.md

Work in: $top
Write the criteria: $run/acceptance.md" ]]'
mkdir -p "$tmp/plugins/pstack/skills/poteto-mode" "$run/tickets"
touch "$tmp/plugins/pstack/skills/poteto-mode/"{SKILL,worker}.md "$run/ask.md" "$run/acceptance.md"
step brief branch product
check "the brief of the product agent has poteto-mode and worker.md first, and the ask" \
  '[[ $(grep "^- " <<<"$out") == "- $tmp/plugins/pstack/skills/poteto-mode/SKILL.md
- $tmp/plugins/pstack/skills/poteto-mode/worker.md
- $skill/briefs/common.md
- $skill/briefs/product.md
- $run/ask.md" ]]'
step brief branch designer
check "the brief of the designer has the ask, the criteria, and where to write" \
  'has "- $run/ask.md" && has "- $run/acceptance.md" && has "Write the design note: $run/design.md" &&
   has "Write one file for each ticket: $run/tickets/<ticket>.md" && has "$S $run add <ticket> <repository> path <prefix>..." &&
   has "$S $run add branch . setup <command>"'
touch "$run/design.md" "$run/tickets/T1.md" "$run/tickets/T2.md"
step add T2 . path docs/
upto build
before=$(<"$run/steps.tsv") base=$(tip "$top")
step brief T1 implementer
check "the brief of the implementer has its files, worktree, paths, tests, contract files and diff command" \
  '((code == 0)) && [[ $out == *"- $skill/briefs/implementer.md
- $run/tickets/T1.md
- $run/design.md

Work in: $W
Ticket: T1

Paths that the ticket may change:
- $W/app/

Test commands:
- in $W: bash test/a_test.sh

Contract files. They must not change:
- $W/test/a_test.sh

Diff commands:
- cd $W && git diff $base HEAD" ]]'
cli=$finder
echo '{}' >"$tmp/found.json"
step brief T1 fixer "$tmp/found.json"
check "a brief with a findings file has the findings" 'has "F2 app/lib.sh:1 the total is wrong" && [[ $log == "review findings $tmp/found.json" ]]'
step brief T1 review-test-writer "$tmp/found.json"
check "the review-test writer gets the bugs only" 'has "F2 app/lib.sh:1" && [[ $log == "review findings $tmp/found.json --bugs" ]]'
cli=$older
step brief T1 fixer "$tmp/found.json"
check "a brief whose findings cannot be read exits 1 and prints no part of itself" '((code == 1)) && [[ -z $out ]]'
cli=$recorder
for role in tester common ../briefs/fixer; do
  step brief T1 "$role"
  check "an unknown role exits 2: $role" '((code == 2)) && errs "there is no role"'
done
step brief T2 implementer
check "a brief for a ticket that is not open exits 2" '((code == 2)) && errs "feature/cart-T2"'
check "brief writes nothing" '[[ $(<"$run/steps.tsv") == "$before" ]]'
step drop T2
step brief branch clean-up
check "the brief of the whole branch has each ticket file but that of a dropped ticket, and no path limit" \
  '((code == 0)) && has "- $run/tickets/T1.md" && ! has "T2.md" && has "Work in: $top" && has "Ticket: branch" && ! has "may change" && has "cd $top && git diff $base HEAD"'

exit "$failed"

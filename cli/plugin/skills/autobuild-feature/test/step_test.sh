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

# No call reaches the real socket: each test runs with a fake solidtrace, or with none on the PATH.
unset SOLIDTRACE_AGENT_SOCKET
tools=$tmp/tools keep=""
mkdir -p "$tools"
IFS=: read -ra dirs <<<"$PATH"
for d in "${dirs[@]}"; do [[ -n $d && ! -e $d/solidtrace ]] && keep+=:$d; done
for t in bash env git awk sed tail head grep cut cat dirname mkdir rm wc; do
  PATH=${keep#:} command -v "$t" >/dev/null || ln -s "$(command -v "$t")" "$tools/$t"
done
nocli=$tools$keep
cli_log=$tmp/cli.log
# fake <name> <body>: a solidtrace that logs its arguments, one call on each line, then runs <body>.
fake() {
  mkdir -p "$tmp/fakes/$1"
  printf '#!/usr/bin/env bash\nprintf "%%s\\n" "$*" >>%q\n%s\n' "$cli_log" "$2" >"$tmp/fakes/$1/solidtrace"
  chmod +x "$tmp/fakes/$1/solidtrace"
  echo "$tmp/fakes/$1:$nocli"
}
recorder=$(fake recorder 'echo "T1: contract -> build"; exit 0')
older=$(fake older 'printf "solidtrace: unknown command \"%s\"\nhelp[1]:\n  Run \`solidtrace --help\`\n" "$1" >&2; exit 2')
broken=$(fake broken 'echo "solidtrace ticket: could not record: boom" >&2; exit 1')
export PATH=$recorder
: >"$cli_log"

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
test_cmd="bash test/cart_test.sh"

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
check "a usage error prints the five forms of the call" '[[ $(grep -c "^step.sh <run dir>" <<<"$out") == 5 && $(wc -l <<<"$out") == 5 ]]'

step red T1
check "the red check shows a failing contract test as red" '((code == 0)) && has "red      it fails" && has "== api: $test_cmd"'

step guard T1
check "the guard fails before the build" '((code == 1)) && has "FAIL  passes: $test_cmd"'

(cd api && echo 'total() { echo 5; }' >app/cart.sh && git commit -qam "Build the total")
(cd schema && echo 'cart' >app/schema.txt && git add . && git commit -qm "Dump the schema")
step guard T1
check "an honest build passes in both repositories" '((code == 0)) && ! has FAIL && has "== api" && has "== schema"'
check "the repository with no contract runs no test" '[[ $(grep -c "passes:" <<<"$out") == 1 ]]'

step add T1 api test "bash $root/api/.claude/worktrees/T1/test/cart_test.sh"
check "a test command that names a worktree exits 2 and says why" '((code == 2)) && has "relative to the repository"'
step guard branch
check "a refused test command is not a fact" '((code == 0)) && ! has ".claude/worktrees"'

# The ticket's worktree keeps the good code while a later commit on the feature branch breaks it.
git -C api worktree add -q --detach "$tmp/T1" HEAD
(cd api && echo 'total() { echo 4; }' >app/cart.sh && git commit -qam "Break the total in a later ticket")
step guard branch
check "guard branch tests the code of the branch, not of the ticket's worktree" '((code == 1)) && has "FAIL  passes: $test_cmd"'
(cd api && git reset -q --hard HEAD^)

# The trunk moves, and the feature branch of api merges it.
(cd api && git switch -q -c trunk "$start_api" && echo x >other.txt && git add . && git commit -qm "Another PR" -m "Contract: T1" &&
  git switch -q main && git merge -q --no-ff -m "Merge the trunk" trunk)
step guard branch
check "guard branch fails on a merge with no trunk fact" '((code == 1)) && has "FAIL  the range has no merge commit"'
step add branch api trunk trunk
step guard branch
check "guard branch passes a merge of the trunk" '((code == 0)) && ! has FAIL'
(cd api && git reset -q --hard HEAD^1)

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

# The records. One repository, ".", with one ticket and two contract tests.
one=$tmp/one
git init -q "$one"
cd "$one"
mkdir -p app test
echo 'a() { echo 0; }; b() { echo 0; }' >app/lib.sh && git add . && git commit -qm Start
start=$(git rev-parse HEAD)
echo 'source app/lib.sh; [[ $(a) == 1 ]]' >test/a_test.sh
echo 'source app/lib.sh; [[ $(b) == 1 ]]' >test/b_test.sh
git add . && git commit -qm "Test a and b" -m "Contract: T1"
contract=$(git rev-parse HEAD)
test_a="cd $one && bash test/a_test.sh" test_b="cd $one && bash test/b_test.sh"

# call <PATH> <run dir> <step.sh arguments>: sets code, sout, serr, and log (the fake's calls).
call() {
  local path=$1 dir=$2
  shift 2
  : >"$cli_log"
  code=0
  env -u SOLIDTRACE_AGENT_SOCKET PATH="$path" "$S" "$dir" "$@" >"$tmp/stdout" 2>"$tmp/stderr" || code=$?
  sout=$(<"$tmp/stdout") serr=$(<"$tmp/stderr") log=$(<"$cli_log")
  out="exit $code; solidtrace got: ${log//$'\n'/, }; stderr: ${serr//$'\n'/ / }"
}
lines() { if [[ -z $1 ]]; then echo 0; else wc -l <<<"$1"; fi; }
# Each stdout line has a shape that step.sh printed before it recorded.
as_before() { [[ -z $1 ]] || ! grep -qvE '^(== |red      |NOT RED  |      \||ok    |FAIL  )' <<<"$1"; }

# same <label> <records> <exit code> <run dir> <step.sh arguments>: the call with no solidtrace on the PATH,
# with an older one (exit 2, "unknown command"), with one that exits 1, and with one that exits 0.
same() {
  local label=$1 n=$2 want=$3
  shift 3
  call "$nocli" "$@"
  local rc=$code ro=$sout re=$serr
  call "$older" "$@"
  local oc=$code oo=$sout oe=$serr ol=$log
  call "$broken" "$@"
  local bc=$code bo=$sout bl=$log
  call "$recorder" "$@"
  local fc=$code fo=$sout fl=$log
  out="no solidtrace: exit $rc, stderr: ${re//$'\n'/ / }; older: exit $oc, got: ${ol//$'\n'/, }, stderr: ${oe//$'\n'/ / }"
  check "$label: with no solidtrace or an older one, the exit code and stdout are as before, with at most $n note line on stderr" \
    '[[ -n $ol ]] && ((rc == want && oc == want)) && [[ $oo == "$ro" ]] && as_before "$ro" &&
     (($(lines "$re") <= n && $(lines "$oe") <= n))'
  out="no solidtrace: exit $rc; exits 1: exit $bc, got: ${bl//$'\n'/, }; exits 0: exit $fc, got: ${fl//$'\n'/, }"
  check "$label: the exit code of solidtrace changes nothing" \
    '[[ -n $bl && -n $fl ]] && ((rc == want && bc == want && fc == want)) && [[ $bo == "$ro" && $fo == "$ro" ]]'
}

r1=$tmp/run1 records=""
mkdir -p "$r1"
for fact in "T1 . start $start" "T1 . path app/" "T1 . test $test_a" "T1 . test $test_b" "T1 . contract $contract" \
  "branch . start $start"; do
  read -r t repo kind value <<<"$fact"
  call "$recorder" "$r1" add "$t" "$repo" "$kind" "$value"
  records+=${log:+$log$'\n'}
done
out="solidtrace got: ${records//$'\n'/, }" want_records=$'stage criteria\n'
check "add records the Run stage criteria for the feature start, and nothing for the other facts" \
  '[[ $records == "$want_records" ]]'
mkdir -p "$tmp/add"
same "add branch . start" 1 0 "$tmp/add" add branch . start "$start"

call "$recorder" "$r1" red T1
red_all=$log red_all_code=$code
same "red with each command red" 1 0 "$r1" red T1

(echo 'a() { echo 1; }; b() { echo 0; }' >app/lib.sh && git commit -qam "Build a")
call "$recorder" "$r1" red T1
out="each red: exit $red_all_code, got: $red_all; one not red: exit $code, got: ${log//$'\n'/, }"
check "red records the ticket's red only when each command is red" \
  '((red_all_code == 0 && code == 1)) && [[ $red_all == "ticket T1 red" && -z $log ]]'

call "$recorder" "$r1" guard T1
guard_fail=$log guard_fail_code=$code
call "$recorder" "$r1" guard branch
branch_fail=$log branch_fail_code=$code

(echo 'a() { echo 1; }; b() { echo 1; }' >app/lib.sh && git commit -qam "Build b")
call "$recorder" "$r1" guard T1
guard_pass=$log guard_pass_code=$code
call "$recorder" "$r1" guard branch
out="guard T1 fails: exit $guard_fail_code, got: $guard_fail; passes: exit $guard_pass_code, got: $guard_pass"
out+="; guard branch fails: got: $branch_fail; passes: exit $code, got: $log"
check "guard records the ticket's guard when it passes and nothing when it fails, and guard branch records nothing" \
  '((guard_fail_code == 1 && guard_pass_code == 0 && branch_fail_code == 1 && code == 0)) &&
   [[ -z $guard_fail && $guard_pass == "ticket T1 guard" && -z $branch_fail && -z $log ]]'
same "a guard that passes" 1 0 "$r1" guard T1

call "$recorder" "$tmp/new/run" add branch . start "$start"
check "the first add makes the run folder" '((code == 0)) && [[ $(<"$tmp/new/run/steps.tsv") == "branch"*"$start" ]]'
call "$recorder" "$tmp/new/run" add branch . test false
call "$recorder" "$tmp/new/run" red branch
check "the red check of a fix round on the feature branch records nothing, as branch is not a ticket" '((code == 0)) && [[ -z $log ]]'

# The fails. Each agent of a ticket has its own count, and the script says what comes next.
r2=$tmp/run2
mkdir -p "$r2"
# next <expected start of the reply> <expected record> <fail arguments>
next() {
  local label=$1 want=$2 record=$3
  shift 3
  call "$recorder" "$r2" fail "$@"
  out="exit $code; stdout: $sout; solidtrace got: $log"
  check "$label" '((code == 0)) && [[ $sout == *"$want"* && $log == "$record" ]]'
}
next "the first fail of a Sonnet agent: resume it" "resume it" "ticket T1 fail" T1 implementer sonnet guard
next "the first fail of another agent of the ticket has its own count" "resume it" "ticket T1 fail" T1 clean-up sonnet guard
next "the first fail of the same role in another ticket has its own count" "resume it" "ticket T2 fail" T2 implementer sonnet verify
next "the second fail of a Sonnet agent: a fresh Opus agent" "spawn a fresh opus" "ticket T1 fail" T1 implementer sonnet verify
next "the first fail of the Opus agent that took over: resume it" "resume it" "ticket T1 fail" T1 implementer opus guard
next "the second fail of an Opus agent: stop the build" "stop the build" "ticket T1 fail" T1 implementer opus guard
next "a later fixer has its own count" "resume it" "" branch fixer-2 sonnet verify
next "the Dispatcher takes no fail of a contract writer, so none is recorded" "resume it" "" T1 contract-writer opus red
check "fails.tsv has one line for each fail" '[[ $(wc -l <"$r2/fails.tsv") == 8 ]]'
for path in "$nocli" "$older" "$broken"; do
  call "$path" "$tmp/add" fail T1 fixer sonnet guard
  check "a fail says what comes next also when it cannot be recorded" '((code == 0)) && [[ $sout == "fail "* && $(lines "$serr") -le 1 ]]'
done
for bad in "T1 fixer haiku guard" "T1 fixer sonnet lint" "T1 fixer sonnet"; do
  read -ra words <<<"$bad"
  call "$recorder" "$r2" fail "${words[@]}"
  check "a fail with a wrong value exits 2 and counts nothing: $bad" \
    '((code == 2)) && [[ -z $log && $(wc -l <"$r2/fails.tsv") == 8 ]]'
done

# in_run <fake> <step.sh arguments>: the call as in a factory Run, with the agent's socket set.
in_run() {
  : >"$cli_log"
  code=0
  out=$(SOLIDTRACE_AGENT_SOCKET=$tmp/socket PATH="$1" "$S" "$r1" "${@:2}" 2>&1) || code=$?
  log=$(<"$cli_log")
  out+=" [exit $code; solidtrace got: $log]"
}
# As the wrapper does: sh runs the check in another folder, and the output comes only with a FAIL.
checker=$(fake checker '[[ $1 == check ]] || exit 0
if o=$(cd / && sh -c "$2" 2>&1); then echo "pass $2: exit status 0 in 1ms"; else echo "FAIL $2: exit status 1 in 1ms"; echo "$o"; exit 1; fi')
full=$(fake full '[[ $1 == check ]] || exit 0; echo "solidtrace check: an Execution records at most 20 different checks" >&2; exit 1')

in_run "$checker" guard branch
check "in a Run, guard branch runs each test through solidtrace check" \
  '((code == 0)) && ! has FAIL && (($(grep -c "^check cd " <<<"$log") == 2)) && [[ $log == *"$test_a"* && $log == *"$test_b"* ]]'
in_run "$checker" guard T1
check "in a Run, the guard of a ticket records no check" '((code == 0)) && [[ $log != *"check "* ]]'
in_run "$full" guard branch
check "a check that cannot be recorded does not fail the guard" '((code == 0)) && [[ $log == *"check cd "* ]] && ! has "FAIL  "'
git worktree add -q "$tmp/linked" HEAD
(cd "$tmp/linked" && in_run "$checker" guard branch
  check "a linked worktree records no check, as the stamp is of the main checkout" '((code == 0)) && [[ $log != *"check "* ]]'
  exit "$failed") || failed=1
git worktree remove --force "$tmp/linked"
(echo 'a() { echo 1; }; b() { echo "it'"'"'s 0"; }' >app/lib.sh && git commit -qam "Break b")
in_run "$checker" guard branch
check "in a Run, a test that fails fails guard branch, with its output" '((code == 1)) && has "FAIL  passes: $test_b"'

exit "$failed"

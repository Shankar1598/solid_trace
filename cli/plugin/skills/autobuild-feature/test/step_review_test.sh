#!/usr/bin/env bash
# Check the review findings of T4 in step.sh: one record for a ticket with two repositories, and the note of a record that fails.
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

# No call reaches the real socket: each test runs with a fake solidtrace.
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
recorder=$(fake recorder 'echo "T1: ok"; exit 0')
noisy=$(fake noisy 'echo "solidtrace ticket: could not record: boom" >&2; exit 0')
older=$(fake older 'printf "solidtrace: unknown command \"%s\"\nhelp[1]:\n  Run \`solidtrace --help\`\n" "$1" >&2; exit 2')

# Two repositories under one root, each with a start fact for T1 and no contract.
root=$tmp/root run=$tmp/run
mkdir -p "$root" "$run"
for r in api schema; do
  git init -q "$root/$r"
  (cd "$root/$r" && mkdir -p app && echo a >app/a.txt && git add . && git commit -qm Start)
done
cd "$root"
for r in api schema; do
  printf 'T1\t%s\tstart\t%s\n' "$r" "$(git -C "$r" rev-parse HEAD)" >>"$run/steps.tsv"
  printf 'T1\t%s\tpath\tapp/\n' "$r" >>"$run/steps.tsv"
done

failed=0 code=0 out="" log="" serr=""
check() {
  if eval "$2"; then echo "ok    $1"; else echo "FAIL  $1"; printf '      | %s\n' "$out"; failed=1; fi
}
# call <PATH> <step.sh arguments>: sets code, serr, and log (the fake's calls).
call() {
  local path=$1
  shift
  : >"$cli_log"
  code=0
  env -u SOLIDTRACE_AGENT_SOCKET PATH="$path" "$S" "$run" "$@" >"$tmp/stdout" 2>"$tmp/stderr" || code=$?
  serr=$(<"$tmp/stderr") log=$(<"$cli_log")
  out="exit $code; solidtrace got: ${log//$'\n'/, }; stderr: ${serr//$'\n'/ / }"
}
# n <text> <line>: how many lines of <text> are exactly <line>.
n() { grep -cxF -- "$2" <<<"$1" || true; }
lines() { if [[ -z $1 ]]; then echo 0; else wc -l <<<"$1"; fi; }

(cd api && echo b >app/b.txt && git add . && git commit -qm "Change api")
(cd schema && mkdir -p docs && echo x >docs/notes.md && git add . && git commit -qm "Note it")
call "$recorder" guard T1
check "a guard that fails in one of two repositories records one fail and no guard" \
  '((code == 1)) && [[ $(n "$log" "ticket T1 fail") == 1 && $(n "$log" "ticket T1 guard") == 0 && $(lines "$log") == 1 ]]'

(cd schema && git rm -q docs/notes.md && git reset -q --hard HEAD~1)
call "$recorder" guard T1
check "a guard that passes in both repositories records one guard and no fail" \
  '((code == 0)) && [[ $(n "$log" "ticket T1 guard") == 1 && $(n "$log" "ticket T1 fail") == 0 && $(lines "$log") == 1 ]]'

call "$noisy" guard T1
check "the output of a record that fails reaches stderr" '((code == 0)) && [[ $serr == *"could not record: boom"* ]]'

call "$older" guard T1
check "an older solidtrace gives one note line on stderr, which says that no stage is recorded" \
  '((code == 0)) && [[ $(lines "$serr") == 1 && $serr == *"no stage recorded"* ]]'

exit "$failed"

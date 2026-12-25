#!/usr/bin/env bash
# Check the code blocks that join a decision block and a stage or ticket record (step 3 of SKILL.md, the drop of rare-cases.md), by running them
# with a fake solidtrace, and check that the skill tells the lead what to do when a record is lost.
# shellcheck disable=SC2016,SC2034
set -uo pipefail

here=$(cd "$(dirname "$0")" && pwd)
skill=$here/../SKILL.md

failed=0
check() {
  if eval "$2"; then echo "ok    $1"; else echo "FAIL  $1"; failed=1; fi
}
# step <n>: the text of step <n> of "## Steps", with its sub-steps.
step() { awk -v n="$1" '$0 ~ "^" n "\\. " { f = 1; print; next } f && (/^[0-9]+\. / || /^## /) { exit } f' "$skill"; }
# block <step text> <regex>...: the first fenced code block of the text that matches each regex, without the fence's indent.
block() {
  local text=$1 re awk_prog
  shift
  awk_prog='
    function flush(   ok, i) {
      ok = 1
      for (i = 1; i <= n; i++) if (body !~ res[i]) ok = 0
      if (ok && !done) { printf "%s", body; done = 1 }
      body = ""
    }
    BEGIN { n = split(pats, res, "\001") }
    !infence && /^[ \t]*```/ { infence = 1; match($0, /^[ \t]*/); indent = RLENGTH; body = ""; next }
    infence && /^[ \t]*```[ \t]*$/ { infence = 0; flush(); next }
    infence { line = $0; if (substr(line, 1, indent) ~ /^[ \t]*$/) line = substr(line, indent + 1); body = body line "\n" }
  '
  local pats=""
  for re in "$@"; do pats+="${pats:+$'\001'}$re"; done
  awk -v pats="$pats" "$awk_prog" <<<"$text"
}

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
mkdir "$work/bin" "$work/cwd"
cat >"$work/bin/solidtrace" <<'FAKE'
#!/usr/bin/env bash
echo "$*" >>"$FAKE_LOG"
case "$1 ${2:-}" in
"review block") cat >/dev/null; exit "${FAKE_BLOCK_EXIT:-0}" ;;
esac
case "$1" in
stage | ticket)
  if [[ ${FAKE_RECORD_EXIT:-0} == 2 ]]; then echo "solidtrace: unknown command: $1" >&2; fi
  exit "${FAKE_RECORD_EXIT:-0}" ;;
esac
exit 0
FAKE
chmod +x "$work/bin/solidtrace"
printf '#!/usr/bin/env bash\nshift\necho "step.sh $*" >>"$FAKE_LOG"\n' >"$work/bin/step.sh"
chmod +x "$work/bin/step.sh"

# run_block <file> <block exit> <record exit>: run the block, with the fake. It sets code, out and logged.
run_block() {
  : >"$work/log"
  out=$(cd "$work/cwd" && env -u SOLIDTRACE_AGENT_SOCKET PATH="$work/bin:$PATH" FAKE_LOG="$work/log" FAKE_BLOCK_EXIT="$2" \
    FAKE_RECORD_EXIT="$3" bash "$1" 2>&1 </dev/null)
  code=$?
  logged=$(<"$work/log")
}

step3=$(step 3) rare=$(<"$here/../rare-cases.md")
printf '%s' "$(block "$step3" 'solidtrace review block' 'solidtrace stage build')" >"$work/stage.sh"
printf '%s' "$(block "$rare" 'solidtrace review block' 'drop <id>' | sed 's/<id>/T1/g')" >"$work/drop.sh"

# join <name> <file> <log regex of the record>
join() {
  local name=$1 file=$2 record=$3
  check "$name has a code block with the decision block and the record" '[[ -s $file ]]'
  if [[ -s $file ]]; then
    run_block "$file" 1 0
    check "$name: a refused decision block makes the call exit non-zero" '((code != 0))'
    check "$name: a refused decision block runs no record" '! grep -qE -- "$record" <<<"$logged"'
    check "$name: bash prints no syntax error with a refused block" '[[ $out != *"syntax error"* ]]'
    run_block "$file" 0 2
    check "$name: a record of an older CLI (exit 2, unknown command) leaves the call at exit 0" '((code == 0))'
    check "$name: the accepted block runs the record" 'grep -qE -- "$record" <<<"$logged"'
    check "$name: bash prints no syntax error with an accepted block" '[[ $out != *"syntax error"* ]]'
  else
    for what in "a refused decision block makes the call exit non-zero" "a refused decision block runs no record" \
      "bash prints no syntax error with a refused block" "a record of an older CLI (exit 2, unknown command) leaves the call at exit 0" \
      "the accepted block runs the record" "bash prints no syntax error with an accepted block"; do
      check "$name: $what" 'false'
    done
  fi
}
join "step 3 (stage build)" "$work/stage.sh" '^stage build( |$)'
join "Drop a ticket" "$work/drop.sh" '^step.sh drop T1$'

# units: rare-cases.md as paragraphs and list items, one for each line, with the lines of an item joined.
units() {
  awk '
    function out() { if (u != "") print u; u = "" }
    /^[ \t]*$/ { out(); next }
    /^[ \t]*(-|[0-9]+\.) / { out() }
    { u = u " " $0 }
    END { out() }
  ' "$here/../rare-cases.md"
}
lost_record_unit=$(units | grep -F 'could not record' | grep -F 'solidtrace status' | grep -E 'again' || true)
check "rare-cases.md has one paragraph that names could not record, solidtrace status and the record again" '[[ -n $lost_record_unit ]]'
check "SKILL.md sends the lead there after could not record" 'grep -qF "After \`could not record\`, see \`rare-cases.md\` › A lost record" "$skill"'

exit "$failed"

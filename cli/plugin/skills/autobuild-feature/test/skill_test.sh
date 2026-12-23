#!/usr/bin/env bash
# Check that SKILL.md and the files of the roles give each record of the stages to its step, and that GLOSSARY.md names the stages.
# shellcheck disable=SC2016
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
skill=$here/../SKILL.md
glossary=$(git -C "$here" rev-parse --show-toplevel)/GLOSSARY.md

failed=0
check() {
  if eval "$2"; then echo "ok    $1"; else echo "FAIL  $1"; failed=1; fi
}
# step <n>: the text of step <n> of "## Steps", with its sub-steps.
step() { awk -v n="$1" '$0 ~ "^" n "\\. " { f = 1; print; next } f && (/^[0-9]+\. / || /^## /) { exit } f' "$skill"; }
# entry <term>: the text of the glossary entry of <term>.
entry() { awk -v h="**$1**:" '$0 == h { f = 1; next } f && /^$/ { exit } f' "$glossary"; }
has() { grep -qE -- "$2" <<<"$1"; }
# lines <regex>: the lines of SKILL.md that match.
lines() { grep -E -- "$1" "$skill" || true; }
# brief <role>: the file of the role.
brief() { cat "$here/../briefs/$1.md"; }
# A ticket command of the skill: "solidtrace ticket <id> <event>", or "`ticket <id> <event>" in a list of them.
id='(<[^>]+>|[^ <`]+)'
full() { echo "solidtrace ticket $id $1([^a-z_]|\$)"; }
event() { echo "(solidtrace |\`)ticket $id $1([^a-z_]|\$)"; }
# count <regex> <text>: the number of matches.
count() { grep -oE -- "$1" <<<"$2" | wc -l || true; }

skill_text=$(<"$skill")
step3=$(step 3) step5=$(step 5) step6=$(step 6)

check "the designer starts with solidtrace stage design" 'has "$(brief designer)" "^1\\. .*solidtrace stage design"'
check "the designer registers each ticket of its note with add --title" 'has "$(brief designer)" "$(full add) *--title"'
check "the lead runs solidtrace stage build with the decision block of step 3" \
  'has "$step3" "solidtrace stage build" && has "$step3" "solidtrace review block"'
check "the contract writer registers its contract commits and test commands" \
  'has "$(brief contract-writer)" "$(full contract)--contract <SHA> --test"'
check "the review-test writer of the fix round registers its contract" 'has "$(brief review-test-writer)" "$(full contract)--contract <SHA> --test"'
check "the lead records verified at the verifier's pass" 'has "$step5" "$(event verified)"'
check "the lead counts a fail with step.sh, which records it" 'has "$step5" "step.sh \"\\\$run\" fail"'
check "the lead records cleaned after the clean-up" 'has "$step5" "$(event cleaned)"'
check "the lead records fix for a finding with decision fix" 'has "$skill_text" "$(event fix)"'
check "the lead records fixed in a Bash call separate from solidtrace review fixed" \
  'has "$step6" "$(event fixed)" && has "$step6" "[Ss]eparate" &&
   [[ -z $(lines "review fixed[^\`]*$(event fixed)") ]]'
check "the lead records done at the Log step" 'has "$step5" "$(event done)"'
check "the lead records drop in the same command as its decision block" \
  'has "$(cat "$here/../rare-cases.md")" "solidtrace review block .*$(full drop)"'
check "the lead runs solidtrace status after a compaction" 'has "$(lines "solidtrace status")" "[Cc]ompact"'
others=$(grep -oE 'solidtrace stage [a-z_]+' "$skill" | grep -vE 'stage (criteria|design|build)$' || true)
builds_out_of_step3=$(($(count "solidtrace stage build" "$skill_text") - $(count "solidtrace stage build" "$step3")))
check "the lead runs solidtrace stage for no other stage" \
  '[[ -z $others ]] && ((builds_out_of_step3 == 0)) && has "$step3" "solidtrace stage build"'

run_stage=$(entry "Run stage") build_ticket=$(entry "Build ticket")
check "GLOSSARY.md has Run stage, which is not a Start step" '[[ -n $run_stage ]] && has "$run_stage" "Start step"'
check "GLOSSARY.md has Build ticket, which is not a Tracker ticket or an Agent task, with the CLI command ticket" \
  '[[ -n $build_ticket ]] && has "$build_ticket" "Tracker ticket" && has "$build_ticket" "Agent task" &&
   has "$build_ticket" "\`(solidtrace )?ticket"'

exit "$failed"

#!/usr/bin/env bash
# Check that SKILL.md and the files of the roles give each record of the stages to its step, and that GLOSSARY.md names the stages.
# shellcheck disable=SC2016,SC2034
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
# A ticket command of the skill: "solidtrace ticket <id> <event>".
id='(<[^>]+>|[^ <`]+)'
full() { echo "solidtrace ticket $id $1([^a-z_]|\$)"; }
# count <regex> <text>: the number of matches.
count() { grep -oE -- "$1" <<<"$2" | wc -l || true; }

skill_text=$(<"$skill")
step3=$(step 3) step5=$(step 5) step6=$(step 6)

check "the designer starts with solidtrace stage design" 'has "$(brief designer)" "^1\\. .*solidtrace stage design"'
check "the designer registers each ticket of its note with add --title" 'has "$(brief designer)" "$(full add) *--title"'
check "the lead runs solidtrace stage build with the decision block of step 3" \
  'has "$step3" "solidtrace stage build" && has "$step3" "solidtrace review block"'
trailers='--trailer "Contract: <ticket>( review)?" --trailer "Contract-Test: <command>"'
check "the contract writer names its ticket and its commands in the trailers that red reads" 'has "$(brief contract-writer)" "$trailers"'
check "the review-test writer names them in the same trailers" 'has "$(brief review-test-writer)" "$trailers"'
check "the lead runs verified at the verifier's pass" 'has "$step5" "When it passes, run .verified."'
check "the lead counts a fail with step.sh" 'has "$step5" "step.sh \"\\\$run\" fail"'
check "the lead starts a ticket with open and ends it with close, from the feature checkout" \
  'has "$step5" "with .open." && has "$step5" "Run .cd <feature checkout>., then .close."'
check "the lead runs review fixed only after the guard passed" 'has "$step6" "When it passes, run .solidtrace review fixed."'
check "the lead drops a ticket in the same command as its decision block" \
  'has "$(cat "$here/../rare-cases.md")" "solidtrace review block .*step.sh \"\\\$run\" drop"'
check "the lead runs step.sh status after a compaction" 'has "$(lines "After a compaction")" "step.sh \"\\\$run\" status"'
# step.sh moves a ticket and records it: a record by hand would skip its checks.
by_hand=$(cat "$skill" "$here"/../briefs/*.md | grep -oE "$(full '(red|guard|fail|verified|cleaned|fix|fixed|done|drop|contract)')" || true)
check "no step of the skill records a move of a ticket by hand" '[[ -z $by_hand ]]'
# The texts of the lead name each verb of step.sh. "brief" is in the prompt of each agent.
usage=$("$here/../step.sh" 2>&1 | grep -oE "step\.sh (<run> )?[a-z]+" | sed 's/.* //' | sort -u || true)
lead_texts=$(cat "$skill" "$here/../rare-cases.md") unnamed=""
for verb in $usage; do
  has "$lead_texts" "(\`|step\.sh (\"\\\$run\" |<\\\$run> )?)${verb}[ \`]" || unnamed+=" $verb"
done
check "the lead's texts name each verb of step.sh${unnamed:+, but not$unnamed}" '[[ $(wc -w <<<"$usage") -gt 10 && -z $unnamed ]]'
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

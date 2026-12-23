#!/usr/bin/env bash
# Check the two review findings of T4 in SKILL.md: the record after a failed guard in step 5.6, and the stage map after a compaction.
# shellcheck disable=SC2016,SC2034,SC2329
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
skill=$here/../SKILL.md

failed=0
check() {
  if eval "$2"; then echo "ok    $1"; else echo "FAIL  $1"; failed=1; fi
}
# substep <n>: the text of sub-step <n> of step 5, up to the next sub-step or step.
substep() { awk -v n="$1" '$0 ~ "^ +" n "\\. " { f = 1; print; next } f && (/^ +[0-9]+\. / || /^[0-9]+\. / || /^## /) { exit } f' "$skill"; }
# stages: the text of "## The stages".
stages() { awk '/^## The stages/ { f = 1; next } f && /^## / { exit } f' "$skill"; }
has() { grep -qE -- "$2" <<<"$1"; }
id='(<[^>]+>|[^ <`]+)'
event() { echo "(solidtrace |\`)ticket $id $1([^a-z_]|\$)"; }

step56=$(substep 6)
after_clean_up=$(awk '/^## The guard failed after the clean-up/ { f = 1; next } f && /^## / { exit } f' "$here/../rare-cases.md")
check "step 5.6 sends the lead to rare-cases.md after a failed guard" 'has "$step56" "rare-cases.md. › The guard failed after the clean-up"'
check "rare-cases.md tells the lead to record verified again, before cleaned, after a failed guard" \
  'has "$after_clean_up" "fail" && has "$after_clean_up" "$(event verified).*$(event cleaned)"'
# Each pointer of the skill to a section of rare-cases.md names a section that exists.
sections=$(sed -n 's/^## //p' "$here/../rare-cases.md")
pointers=$(grep -ohE 'rare-cases\.md` › .*' "$skill" "$here/../rare-cases.md" | sed 's/rare-cases\.md` › /\n/g' | grep . || true)
check "SKILL.md points to rare-cases.md" '[[ -n $pointers ]]'
while IFS= read -r pointer; do
  found=""
  while IFS= read -r section; do [[ $pointer == "$section"* ]] && found=$section; done <<<"$sections"
  check "a pointer to rare-cases.md names a section that exists: ${found:-$pointer}" '[[ -n $found ]]'
done <<<"$pointers"

contract_clause=$(stages | grep -E '^\| `contract` \|' || true)
check "the stage map after a compaction maps contract to step 5.1 or 5.2" \
  '[[ -n $contract_clause ]] && has "$contract_clause" "5\.1" && has "$contract_clause" "5\.2"'
check "the stage map after a compaction does not map contract to step 5.3" \
  '[[ -n $contract_clause ]] && ! has "$contract_clause" "5\.3"'

fix_round=$(awk '/^6\. / { f = 1 } /^7\. / { exit } f' "$skill")
check "a fix round of step 8 runs the guard of the branch, not of one ticket" \
  'has "$fix_round" "In step 8 the work is on the feature branch, and the guard is .step.sh \"\\\$run\" guard branch"'

exit "$failed"

#!/usr/bin/env bash
# Check that SKILL.md and rare-cases.md point to sections that exist, and what they say after a failed guard of the clean-up.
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
has() { grep -qE -- "$2" <<<"$1"; }

step56=$(substep 6)
after_clean_up=$(awk '/^## The guard failed after the clean-up/ { f = 1; next } f && /^## / { exit } f' "$here/../rare-cases.md")
check "step 5.6 sends the lead to rare-cases.md after a failed guard" 'has "$step56" "rare-cases.md. › The guard failed after the clean-up"'
check "rare-cases.md tells the lead to run verified, then the guard again, after a failed guard" \
  'has "$after_clean_up" "fail" && has "$after_clean_up" "run .verified., then .guard. again"'
# Each pointer of the skill to a section of rare-cases.md names a section that exists.
sections=$(sed -n 's/^## //p' "$here/../rare-cases.md")
pointers=$(grep -ohE 'rare-cases\.md` › .*' "$skill" "$here/../rare-cases.md" | sed 's/rare-cases\.md` › /\n/g' | grep . || true)
check "SKILL.md points to rare-cases.md" '[[ -n $pointers ]]'
while IFS= read -r pointer; do
  found=""
  while IFS= read -r section; do [[ $pointer == "$section"* ]] && found=$section; done <<<"$sections"
  check "a pointer to rare-cases.md names a section that exists: ${found:-$pointer}" '[[ -n $found ]]'
done <<<"$pointers"

fix_round=$(awk '/^6\. / { f = 1 } /^7\. / { exit } f' "$skill")
check "a fix round of step 8 runs the guard of the branch, not of one ticket" \
  'has "$fix_round" "In step 8 the work is on the feature branch, and .<ticket>. is .branch."'

exit "$failed"

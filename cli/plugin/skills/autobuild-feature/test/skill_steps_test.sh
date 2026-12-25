#!/usr/bin/env bash
# Check that steps 5.1 and 6.1 of SKILL.md, and rare-cases.md for step 5.3, name the contract record, and that solidtrace stage appears only where it belongs.
# shellcheck disable=SC2016
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
skill=$here/../SKILL.md

failed=0
check() {
  if eval "$2"; then echo "ok    $1"; else echo "FAIL  $1"; failed=1; fi
}
# step <n>: the text of step <n> of "## Steps", with its sub-steps.
step() { awk -v n="$1" '$0 ~ "^" n "\\. " { f = 1; print; next } f && (/^[0-9]+\. / || /^## /) { exit } f' "$skill"; }
# substep <step text> <n>: the text of sub-step <n> in the text of a step.
substep() { awk -v n="$2" '$0 ~ "^ +" n "\\. " { f = 1; print; next } f && /^ +[0-9]+\. / { exit } f' <<<"$1"; }
has() { grep -qE -- "$2" <<<"$1"; }
id='(<[^>]+>|[^ <`]+)'

step3=$(step 3) step5=$(step 5) step6=$(step 6)
text5_1=$(substep "$step5" 1) text6_1=$(substep "$step6" 1)
for part in 5_1 6_1; do
  name=text$part text=${!name}
  check "step ${part/_/.} names ticket <id> contract" '[[ -n $text ]] && has "$text" "ticket $id contract([^a-z_]|\$)"'
done
check "step 5.3 sends the lead to rare-cases.md for a wrong contract test" \
  'has "$(substep "$step5" 3)" "rare-cases.md. › A contract test looks wrong"'
wrong_test=$(awk '/^## A contract test looks wrong/ { f = 1; next } f && /^## / { exit } f' "$here/../rare-cases.md")
check "rare-cases.md names ticket <id> contract for a fixed contract test" 'has "$wrong_test" "ticket $id contract([^a-z_]|\$)"'

designer=$(grep -E 'solidtrace stage design' <<<"$step3" || true)
check "solidtrace stage design is in the designer's brief in step 3" \
  '[[ -n $designer ]] && has "$designer" "[Ss]pawn the designer.*Its brief.*solidtrace stage design"'
check "solidtrace stage design is in no other place" \
  '[[ $(grep -c "solidtrace stage design" "$skill") == 1 ]]'

outside=""
for n in $(seq 1 8); do
  [[ $n == 3 ]] && continue
  outside+=$(step "$n" | grep -E 'solidtrace stage' || true)
done
check "solidtrace stage appears in no step other than 3" '[[ -z $outside ]]'

exit "$failed"

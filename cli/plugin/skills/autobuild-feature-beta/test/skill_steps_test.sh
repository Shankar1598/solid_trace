#!/usr/bin/env bash
# Check that each role has its file, that the fix of a contract test is recorded, and that solidtrace stage appears only where it belongs.
# shellcheck disable=SC2016,SC2034,SC2329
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

step5=$(step 5)
check "step 5.3 sends the lead to rare-cases.md for a wrong contract test" \
  'has "$(substep "$step5" 3)" "rare-cases.md. › A contract test looks wrong"'
fix=$(grep -F "change a test that the implementer could not pass" "$here/../briefs/contract-writer.md" || true)
check "the contract writer also gives the fix of a contract test" '[[ -n $fix ]] && has "$fix" "SHA of the fix"'
check "solidtrace stage design is only in the designer's file" \
  '[[ $(grep -rl "solidtrace stage design" "$here/.." --include="*.md") == */briefs/designer.md ]]'

# Each role of the table has its file, and each file its role.
roles=$(awk '/^## Roles/ { f = 1; next } f && /^## / { exit } f' "$skill" | sed -n 's/^| \(`[^|]*\)|.*/\1/p' | grep -oE '[a-z-]+' | sort)
files=$(cd "$here/../briefs" && printf '%s\n' *.md | grep -vx common.md | sed 's/\.md$//' | sort)
check "each role of the table has a file in briefs/, and each file a role" '[[ -n $roles && $roles == "$files" ]]'

# The Dispatcher reads the ticket and the role of a subagent from its description.
section=$(awk '/^## Roles/ { f = 1; next } f && /^## / { exit } f' "$skill")
spawn=$(grep -F 'subagent_type: "pstack:poteto-agent"' <<<"$section" || true)
check "the spawn of each role has a description with its ticket and its role" \
  'has "$spawn" "description" && has "$spawn" "<ticket> <role>: <a few words>"'
check "the ticket is branch in steps 2, 3, 7 and 8" 'has "$section" "steps 2, 3, 7 and 8, the ticket is .branch."'

outside=""
for n in $(seq 1 8); do
  [[ $n == 3 ]] && continue
  outside+=$(step "$n" | grep -E 'solidtrace stage' || true)
done
check "solidtrace stage appears in no step other than 3" '[[ -z $outside ]]'

exit "$failed"

# Machines

The Machines page shows the VMs that run now for the dev environments and the factory of an Organization, the idle ones too. Each row has the state, the Run and the base branch. The page reads the VMs from the Organization's Dispatcher, and the MCP tool `list_machines` gives the same answer.

## Sub-features

- `machines-sections`: `/<org>/machines` has `[data-machine-section="environment"]` with a `[data-group]` for each person, and `[data-machine-section="agent"]` with a `[data-group]` for each machine kind.
- `machines-row`: `tr[data-machine="<vm>"]` has `data-state` (`starting`, `in_use`, `idle`, `lost`, `deleting`, `failed`), the branch in `[data-text="branch"]`, the error of a failed VM in `[data-text="error"]`, and a link to the Run page.
- `machines-refresh`: the page reads the VMs again each 5 s, with no page load. After a failed read it keeps the last VMs.
- `machines-notices`: `[data-notice="runner-error"]` says that the idle VMs are missing. `[data-notice="dispatcher-upgrade"]` shows with an older Dispatcher, and `[data-notice="no-machines"]` with no VM.
- `machines-mcp`: `list_machines` gives the same VMs as a table.

## How to get to it (user POV)

- Sidebar group **Kitchen**, link `Machines`. It is there only when the Organization has a Dispatcher URL.
- The palette (Ctrl+K), page `Machines`.
- The line under the Runs board that says how many dev environments there are.
- The MCP tool `list_machines`.

## Driving it with verify

Preconditions:

- The baseline stack is up, and `"$V" doctor` is all `ok`.

- **The page.** `"$V" flow -- e2e/flows/machines.spec.ts`. A fake Dispatcher (`console/e2e/support/fakeDispatcher.ts`) gives the VMs. Pass: each VM is in its section and group, a state changes with no page load, the Runner notice and the upgrade notice show, the last VMs stay after a failed read, and the narrow page does not scroll to the side.
- **The link from the Runs board.** `"$V" flow -- e2e/flows/runs-board.spec.ts -g "exactly one column"`. Pass: the line under the board links to `/<org>/machines`.
- **Proof.** `machines-wide.png`, `machines-narrow.png` and `machines-runner-error.png` in the test folders of `<run>/evidence/flow-<time>/playwright/`, with the `trace.zip` files.

## Gotchas

- The flow does not use the real Dispatcher or Nomad. The Go tests of `factory/dispatcher/machines_internal_test.go` prove the join and the states, and those of `factory/nomadrunner` prove the read of the nodes.
- The Machines link is not in the Kitchen group until the Organization's Dispatcher URL is set.

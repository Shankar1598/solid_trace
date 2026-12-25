# Factory Runs

A Run is one piece of work that the factory's Dispatcher gives to an agent. A member starts a Run with the `solidtrace` CLI. A Monitor or a new Issue can also start one through the Factory Integration. The member then follows the Run on the Runs page and on the Run page (events, Executions, report, interventions), and can stop it with the Stop button. These pages and the MCP tools `list_runs` and `get_run` read the Runs from the Organization's Dispatcher. An admin sets the Project's repository and forge connection in the Project's Factory section, and a member sees that section read-only. The Execution's child token reads only its own Agent session and stops working when the Execution ends.

## Sub-features

- `runs-factory-section`: an admin edits `#factory-repository` in `[data-section="factory"]` on the Project page, and a member sees it `readonly`.
- `runs-cli-settings`: `solidtrace connections set forge` and `solidtrace projects set|get` from an admin. A member's token is refused with `only an Admin`.
- `runs-start-cli`: `solidtrace start --project <slug> "<prompt>"` prints `Run <id> is queued.` and the Run page's URL.
- `runs-list`: `/<org>/runs?view=list` has `tr[data-run="<id>"]` with the state (`Running`, `Stopped`, ...) and the prompt.
- `runs-board`: `/<org>/runs` has `[data-run-column="<key>"]` (`needs_you`, `queued`, `criteria`, `design`, `build`, `final_review`, `pr_open`, `no_stages`) with a `[data-run-card="<id>"]` for each Active Run that is not a dev environment. A card in `needs_you` has the question in `[data-text="question"]` and the stage in `[data-run-stage]`. It reads the Runs again each 5 s.
- `runs-page`: `/<org>/runs/<id>` shows the Run id, `[data-section="events"] [data-event=...]`, `[data-section="executions"]`, `[data-section="report"]` and `[data-section="interventions"]`.
- `runs-stop`: `[data-action="stop-run"]` (a confirm dialog) ends the Execution. Events `execution_ended` and `stop` appear, the intervention says `by <email>`, and the button goes away.
- `runs-token-scope`: the Execution's token gets 200 on its own Agent session, 403 on another, and 401 after the Execution.
- `runs-integration`: a Monitor with the `Factory` Integration starts one Run with a `Cause report`. A new Issue starts an Issue Run, whose token reads only its Project over MCP, and whose cause report is a comment by `Factory` (`factory-integration.spec.ts`).
- `runs-demo`: `bin/factory-demo up|down` starts six Runs of different outcomes, and puts back the settings (`demo.spec.ts`). The Runs go when the demo stops. Their Agent sessions stay.

## How to get to it (user POV)

- Sidebar group **Kitchen**, link `Runs`. It is there only when the Organization has a Dispatcher URL.
- `solidtrace start`, `solidtrace runs`, `solidtrace stop`, `solidtrace message`, `solidtrace take-over`, `solidtrace interrupt` and `solidtrace wait` in a terminal, after `solidtrace login --device`.
- The Project page's Factory section (`/<org>/projects/<project>`).
- Settings → Integrations → New, kind `Factory`, then a Monitor that tells it.

## Driving it with verify

Preconditions:

- The baseline stack is up, and `"$V" doctor` is all `ok`.
- Go can build `cli/` and `factory/` (the flows build both into `console/tmp/e2e-<flow>-<id>/`).
- At least 3 GB of memory is free. The flow runs Chromium, the Dispatcher and wrapper processes next to the stack.

- **Admin settings, read-only member.** `"$V" flow -- e2e/flows/runs.spec.ts -g "only an Admin"`. Pass: the repository saves and reloads, `solidtrace projects get` shows it with `forge`, and the member's field is `readonly` and has no `Save` button.
- **The Runs board.** `"$V" flow -- e2e/flows/runs-board.spec.ts`. It needs no kill boundary: a fake Dispatcher (`console/e2e/support/fakeDispatcher.ts`) gives the Runs. Pass: each Active Run is in one column, a card moves with no page load, a Run that waits on a person is in **Needs you** with its question and its stage, a hidden tab sends no request, the waits grow after failed reads, and the URL keeps the view.
- **Start, follow and stop a Run.** `"$V" flow -- e2e/flows/runs.spec.ts`. Pass: the member's `solidtrace start` exits 0 with `Run <id> is queued.`, and `tr[data-run=<id>]` shows `Running` and then `Stopped`. The Run page has one `execution_started` event, then `execution_ended` and `stop` events after the Stop button. The intervention names `member@solidtrace.local`, and the token is 403 on a different Agent session and 401 after the end.
- **Resume in a second Execution.** `"$V" flow -- e2e/flows/runs.spec.ts` (the last test, which needs the first one). Pass: after `solidtrace message` to the done Run, the second Execution's token is for the same Agent session, its wrapper log (`second-execution-wrapper.log` in the test's evidence folder, from the control API's `GET /executions/<id>/output`) has no `wrapper: restore:` line, and its harness' arguments (`second-harness-args.txt`) have `--resume <session id>`.
- **Integration and Issue Runs.** `"$V" flow -- e2e/flows/factory-integration.spec.ts`. Pass: one Run with the heading `Cause report`, and the Issue's `Comments` tab has a comment by the link `Factory`.
- **The repository's plugins.** `"$V" flow -- e2e/flows/repo-plugins.spec.ts`. Pass: the wrapper log (`wrapper.log` in the test's evidence folder) says that the harness loads `hello@team-mkt`, the Run page's `[data-event="plugins"]` says `loaded hello@team-mkt; failed missing@nowhere: ...`, and the Agent session shows the text of the plugin's skill. The fake harness plays the skill: the real `claude` is not in this flow.
- **The real Claude Code of the agent image.** Build the image (`factory/image/build factory/local/agent-machine/bin`, then `docker compose -f factory/local/compose.yml build agent-machine`), then run `.claude/skills/verify-solidtrace/bin/claude-init`. It needs no stack, no login and no network: it unsets the proxy variables, runs `factory-wrapper repo-plugins` on a checkout that enables `solidtrace@solidtrace` (the image's marketplace at `/opt/solidtrace/marketplace`), and starts `claude -p` with the wrapper's flags (`--plugin-dir`, `--model opus`, `--effort high`, `--append-system-prompt`). Pass: it prints `PASS`. The `system/init` event has a `claude-opus` model, the `solidtrace` plugin with its version, the skill `solidtrace:autobuild-feature` and the agents. The first message `/solidtrace:autobuild-feature ...` expands as a slash command (`<command-name>` in the transcript). No user line of the transcript has the factory's note. The fake harness of the flows cannot show this. Run it after a change to the wrapper's harness flags and after a Claude Code update.
- **Demo.** `"$V" flow -- e2e/flows/demo.spec.ts`. Pass: the six Runs show their states, `down` puts back the settings, the Runs list then has none of the six, and their Agent session still opens.
- **Side effects.** After a flow, read the Dispatcher's log in `console/tmp/e2e-runs-flowstack.log`. Also read the settings that the flow put back: `"$V" run -- bin/rails runner 'p [InstanceSetting.current.console_url, Organization.find_by!(slug: "solid-trace-org").dispatcher_url]'`. The result is `["http://localhost:4511", nil]` on a fresh stack.
- **Proof.** The flow's `trace.zip` files in `<run>/evidence/flow-<time>/playwright/`, and `output.txt` with `N passed`.

## Gotchas

- The fakes are the Runner (each Execution is a local wrapper process), Claude Code (a scripted harness), the Forge and the Tracker. The Dispatcher, the wrapper, the CLI, Console, EventStore and ClickHouse are real. Do not report forge or tracker behavior as verified from these flows.
- `factoryFlow.start` sets the install's `console_url` and the flow Organization's `dispatcher_url` with `rails runner`, and `stop` puts them back. A flow that is killed in the middle leaves `dispatcher_url` set. Fix it with `"$V" run -- bin/rails runner 'Organization.find_by!(slug: "solid-trace-org").update!(dispatcher_url: nil)'`, or use a new stack.
- A run event that you send to ingest with no Dispatcher makes no Run on a page or in a tool. Look for it in the Logs of the Agent Project, with `file == "runs/<id>"`.
- The Runs link is not in the Kitchen group until the Organization's Dispatcher URL is set. A page without the link on a fresh stack is correct.
- The first run of a factory flow builds Go binaries, which takes up to 4 minutes. The `beforeAll` timeout is 420 s.
- `bin/factory-demo` uses `--console-url` and `--ingest-url` with the default dev ports. Always give the stack's own ports, or the demo changes the dev stack on :4001.

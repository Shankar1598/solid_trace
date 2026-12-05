import { test, expect } from '@playwright/test'
import { execFileSync } from 'node:child_process'
import { existsSync, mkdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'
import { randomUUID } from 'node:crypto'
import { MEMBER, ORG, PROJECT } from '../support/data'
import { fakeAnthropicKey } from '../support/agentTranscripts'
import { watchErrors } from '../support/screens'
import { factoryFlow, filesIn, signedInPage } from '../support/factoryFlow'
import { rails } from '../support/rails'

// Seam 5: the real Dispatcher and the real wrapper against this stack's
// Console, EventStore and ClickHouse. The flow builds the factory's flow
// stack (factory/internal/flowstack): the Dispatcher with the Seam 3
// fakes for the Runner (each Execution is a local wrapper process), the
// Harness (a scripted Claude Code), the Forge and the Tracker. Each call
// that the factory makes to SolidTrace goes to the real API: the token
// checks by introspection with real roles, the child tokens, the run
// events and the uploads of the Agent session.
//
// The admin and the member sign the real `solidtrace` CLI in with the
// device flow. The admin saves the forge connection and the Factory
// settings; only an Admin edits the Factory section. The member starts a
// Run with the CLI, sees it on the Runs page and the Run page, and stops
// it with the Stop button. The Execution's child token reads only its own
// Agent session, its download for a resume is equal byte for byte to the
// redacted upload, and it stops working after the Execution. A message to
// a done Run starts a second Execution on another machine: its wrapper
// restores the Agent session from SolidTrace, and its harness resumes the
// same session id. A Run that the member starts in a terminal (the CLI's
// --interactive, and the MCP tool start_run) has one Execution, the
// member's take-over: get_run and the Run page give its attach command.
// The member changes a file in the terminal with no commit, and the MCP
// tool hand_back_run gives the Run back. The take-over ends, and a
// headless Execution continues the Agent session with the change, opens
// the PR, and reports. A dev environment that the member starts with
// start_run (kind environment) shows on the Runs page with its kind, and
// on its Run page with the attach command and the start steps, and no PR
// part; the Stop button ends it. It works with the member's Personal Bitbucket
// token, which the member sets on Settings → Account, and commits as the
// member.
// The Admin turns the task list on in the first save and later off: the
// first message of a Run that starts after that save has no instruction.

const ENTRY = 'flows.example/flowteam/*'
const INGEST_URL = process.env.E2E_INGEST_URL ?? 'http://localhost:4000'
const flow = factoryFlow('runs', ENTRY)
const RUN = flow.run
const REPOSITORY = `bitbucket.org/example/${PROJECT}`
const PROMPT = `Fix the cart total ${RUN}`

const { work, solidtrace, signIn, control } = flow
const admin = () => flow.machine('admin')
const member = () => flow.machine('member')
const stack = () => flow.stack()
const flowstackLog = () => flow.log()

test.describe.configure({ mode: 'serial' })

test.beforeAll(async ({ baseURL }) => {
  test.setTimeout(420_000)
  await flow.start(baseURL!)
})

test.afterAll(async () => {
  await flow.stop()
})

test('only an Admin edits the Factory section; a member sees it read-only', async ({ page, browser, baseURL }) => {
  test.setTimeout(180_000)
  const errors = watchErrors(page)
  const origin = new URL(baseURL!).origin

  await page.goto(`/${ORG}/runs`)
  await signIn(page, admin(), origin)
  const memberPage = await signedInPage(browser, MEMBER)
  await memberPage.goto(`/${ORG}/runs`)
  await signIn(memberPage, member(), origin)
  // With the Dispatcher URL set, the sidebar has the Runs page. The sign-in
  // left the page on the device page, so open the Runs page first.
  await page.goto(`/${ORG}/runs`)
  await expect(page.getByRole('link', { name: 'Runs', exact: true })).toBeVisible()

  // The Admin saves the forge connection and first settings with the CLI.
  const dispatcher = ['--dispatcher', stack().dispatcher_url]
  let r = solidtrace(admin(), ['connections', 'set', 'forge', '--kind', 'bitbucket', ...dispatcher], stack().forge_token)
  expect(r.code, r.out + r.err).toBe(0)
  r = solidtrace(admin(), ['projects', 'set', PROJECT, '--repository', `bitbucket.org/example/old-${RUN}`, '--connection', 'forge', ...dispatcher])
  expect(r.code, r.out + r.err).toBe(0)

  // A member's token is refused for an Admin's change, by its real role.
  r = solidtrace(member(), ['projects', 'set', PROJECT, '--repository', `bitbucket.org/example/member-${RUN}`, ...dispatcher])
  expect(r.code).not.toBe(0)
  expect(r.err).toContain('only an Admin')

  // The Admin changes the repository in the Factory section.
  await page.goto(`/${ORG}/projects/${PROJECT}`)
  const section = page.locator('[data-section="factory"]')
  const repository = section.locator('#factory-repository')
  await expect(repository).toHaveValue(`bitbucket.org/example/old-${RUN}`)
  await expect(repository).not.toHaveAttribute('readonly')
  await repository.fill(REPOSITORY)
  // The task list is off by default. The Admin turns it on in the same save.
  const taskList = section.locator('#factory-task_list')
  await expect(taskList).not.toBeChecked()
  await taskList.click()
  await section.getByRole('button', { name: 'Save' }).click()
  await expect(section.getByRole('button', { name: 'Save' })).toBeEnabled()
  await page.reload()
  await expect(page.locator('[data-section="factory"] #factory-repository')).toHaveValue(REPOSITORY)
  await expect(page.locator('[data-section="factory"] #factory-task_list')).toBeChecked()
  // The save kept the connection that the section does not show.
  r = solidtrace(admin(), ['projects', 'get', PROJECT])
  expect(r.code, r.out + r.err).toBe(0)
  expect(r.out).toContain(REPOSITORY)
  expect(r.out).toContain('forge')

  // The member reads the same values, and cannot change them.
  await memberPage.goto(`/${ORG}/projects/${PROJECT}`)
  const memberSection = memberPage.locator('[data-section="factory"]')
  await expect(memberSection.locator('#factory-repository')).toHaveValue(REPOSITORY)
  await expect(memberSection.locator('#factory-repository')).toHaveAttribute('readonly')
  await expect(memberSection.locator('#factory-task_list')).toBeChecked()
  await expect(memberSection.locator('#factory-task_list')).toBeDisabled()
  await expect(memberSection.getByRole('button', { name: 'Save' })).toHaveCount(0)
  await memberPage.context().close()

  expect(errors).toEqual([])
})

test('a member starts a Run with the CLI, sees its events, and stops it; the Execution token reads only its Agent session', async ({ browser, baseURL }) => {
  test.setTimeout(240_000)
  const memberPage = await signedInPage(browser, MEMBER)
  const errors = watchErrors(memberPage)
  const secret = fakeAnthropicKey()
  const kept = join(work, 'kept')

  // The agent replies with a secret in its text, keeps a copy of its
  // Claude project directory (the end deletes the home), and works until
  // the interrupt.
  await control('POST', '/agent', {
    lines: [
      JSON.stringify({ fake: 'await_message' }),
      JSON.stringify({ type: 'system', subtype: 'init', session_id: '', uuid: '', cwd: '', permissionMode: '', model: 'claude-haiku-5-5', tools: ['Bash', 'Read'] }),
      JSON.stringify({
        type: 'assistant', session_id: '', uuid: '', parent_tool_use_id: null,
        message: { id: 'msg_01Flow', type: 'message', role: 'assistant', model: 'claude-haiku-5-5', stop_reason: 'end_turn',
          content: [{ type: 'text', text: `The test server key is ${secret}. I am on the cart code.` }] },
      }),
      JSON.stringify({ fake: 'run', args: ['sh', '-c', `cp -R "$CLAUDE_CONFIG_DIR/projects/$CLAUDE_CODE_PROJECT_DIR_NAME" ${kept}`] }),
      JSON.stringify({ fake: 'busy', ms: 1000, eof_code: 0 }),
    ],
  })

  // The member starts the Run with the CLI.
  const started = solidtrace(member(), ['start', '--project', PROJECT, '--dispatcher', stack().dispatcher_url, PROMPT])
  expect(started.code, started.out + started.err + flowstackLog()).toBe(0)
  const runId = started.out.match(/^Run (\S+) is queued\.$/m)![1]
  // Its link is the Run page in Console.
  expect(started.out).toContain(`${new URL(baseURL!).origin}/${ORG}/runs/${runId}`)

  // The Execution's child token, as Console made it for the Dispatcher.
  const token = await (async () => {
    let tokens: { secret: string; scopes: string[]; agent_session_ids: string[] }[] = []
    await expect.poll(async () => {
      tokens = (await control('GET', '/child-tokens')).child_tokens
      return tokens.length
    }, { message: `the Dispatcher makes the Execution's token\n${flowstackLog()}`, timeout: 60_000 }).toBeGreaterThan(0)
    return tokens[tokens.length - 1]
  })()
  expect(token.scopes.sort()).toEqual(['sessions:read', 'sessions:write'])
  expect(token.agent_session_ids).toHaveLength(1)
  const session = token.agent_session_ids[0]
  const agent = (path: string, init: RequestInit = {}) => fetch(`${INGEST_URL}/api/agent/v1/agent-sessions/${path}`,
    { ...init, headers: { Authorization: `Bearer ${token.secret}` } })

  // The Runs page and the Run page show the running Run from its events.
  await expect(async () => {
    await memberPage.goto(`/${ORG}/runs`)
    await expect(memberPage.locator(`tr[data-run="${runId}"]`)).toContainText('Running', { timeout: 1_000 })
  }).toPass({ timeout: 60_000, intervals: [1_000, 2_000] })
  await expect(memberPage.locator(`tr[data-run="${runId}"]`)).toContainText(PROMPT)
  await memberPage.locator(`tr[data-run="${runId}"]`).getByRole('link', { name: PROMPT }).click()
  await expect(memberPage).toHaveURL(new RegExp(`/${ORG}/runs/${runId}`))
  await expect(memberPage.getByText(runId, { exact: true })).toBeVisible()
  await expect(memberPage.locator('[data-section="events"] [data-event="execution_started"]')).toHaveCount(1)

  // The download for a resume is equal byte for byte to the redacted
  // upload: the agent's files with the secret as '*'.
  await expect.poll(() => existsSync(join(kept, `${session}.jsonl`)), { message: 'the agent keeps its files', timeout: 60_000 }).toBe(true)
  const uploaded = filesIn(kept)
  const stars = '*'.repeat(secret.length)
  const redacted = Object.fromEntries(Object.entries(uploaded).map(([path, bytes]) => [path, bytes.toString('utf8').replaceAll(secret, stars)]))
  expect(redacted[`${session}.jsonl`]).toContain(`key is ${stars}.`)
  // The Run started after the Admin turned the task list on: its first
  // message tells the agent to keep a list of its Agent tasks.
  expect(redacted[`${session}.jsonl`]).toContain('Keep a task list')
  const downloads = join(work, 'download')
  await expect(async () => {
    const resp = await agent(`${session}/download`)
    expect(resp.status).toBe(200)
    rmSync(downloads, { recursive: true, force: true })
    mkdirSync(downloads, { recursive: true })
    execFileSync('tar', ['-x', '--warning=no-unknown-keyword', '-C', downloads], { input: Buffer.from(await resp.arrayBuffer()) })
    const got = Object.fromEntries(Object.entries(filesIn(downloads)).map(([path, bytes]) => [path, bytes.toString('utf8')]))
    expect(got).toEqual(redacted)
  }).toPass({ timeout: 60_000, intervals: [1_000, 2_000] })

  // The token works only for its own Agent session.
  expect((await agent(`${session}/files`)).status).toBe(200)
  const other = randomUUID()
  expect((await agent(`${other}/files`)).status).toBe(403)
  expect((await agent(`${other}/files`, { method: 'POST' })).status).toBe(403)
  expect((await agent(`${other}/download`)).status).toBe(403)

  // The Stop button stops the Run.
  memberPage.once('dialog', dialog => dialog.accept())
  await memberPage.locator('[data-action="stop-run"]').click()
  await expect(async () => {
    await memberPage.reload()
    await expect(memberPage.locator('[data-section="events"] [data-event="execution_ended"]')).toHaveCount(1, { timeout: 1_000 })
  }).toPass({ timeout: 60_000, intervals: [1_000, 2_000] })
  await expect(memberPage.getByText('Stopped', { exact: true }).first()).toBeVisible()
  await expect(memberPage.locator('[data-section="events"] [data-event="stop"]')).toHaveCount(1)
  // The stop is an intervention by the member who pressed the button.
  await expect(memberPage.locator('[data-section="interventions"] [data-event="stop"]')).toContainText(`by ${MEMBER.email}`)
  await expect(memberPage.locator('[data-action="stop-run"]')).toHaveCount(0)

  // After the Execution, its token stops working.
  await expect.poll(async () => (await agent(`${session}/download`)).status,
    { message: 'the Dispatcher revokes the token in the end step', timeout: 30_000 }).toBe(401)

  await memberPage.goto(`/${ORG}/runs`)
  await expect(memberPage.locator(`tr[data-run="${runId}"]`)).toContainText('Stopped')
  await memberPage.context().close()
  expect(errors).toEqual([])
})

test('a message to a done Run resumes its Agent session in a second Execution on another machine', async ({ browser }, testInfo) => {
  test.setTimeout(240_000)
  const memberPage = await signedInPage(browser, MEMBER)
  const errors = watchErrors(memberPage)
  const harnessArgs = join(work, 'second-harness-args')
  const reply = JSON.stringify({
    type: 'assistant', session_id: '', uuid: '', parent_tool_use_id: null,
    message: { id: 'msg_01Resume', type: 'message', role: 'assistant', model: 'claude-haiku-5-5', stop_reason: 'end_turn',
      content: [{ type: 'text', text: 'Done.' }] },
  })
  const result = JSON.stringify({ type: 'result', subtype: 'success', is_error: false, num_turns: 1, result: 'Done.',
    stop_reason: 'end_turn', session_id: '', uuid: '', total_cost_usd: 0 })
  const done = (summary: string) => JSON.stringify({ fake: 'run', args: ['solidtrace', 'report', '--outcome', 'done', '--summary', summary] })
  const awaitMessage = JSON.stringify({ fake: 'await_message' })

  // The first Execution does the task and is done. The second one gets the
  // message, and records the harness' arguments (its parent's command line).
  await control('POST', '/agent', {
    lines: [awaitMessage,
      JSON.stringify({ type: 'system', subtype: 'init', session_id: '', uuid: '', cwd: '', permissionMode: '', model: 'claude-haiku-5-5', tools: ['Bash', 'Read'] }),
      done('First'), reply, result, awaitMessage],
  })
  await control('POST', '/agent', {
    lines: [awaitMessage,
      JSON.stringify({ fake: 'run', args: ['sh', '-c', `tr '\\0' ' ' < /proc/$PPID/cmdline > ${harnessArgs}`] }),
      done('Second'), reply, result, awaitMessage],
  })

  const started = solidtrace(member(), ['start', '--project', PROJECT, '--dispatcher', stack().dispatcher_url, `Fix the tax ${RUN}`])
  expect(started.code, started.out + started.err + flowstackLog()).toBe(0)
  const runId = started.out.match(/^Run (\S+) is queued\.$/m)![1]
  const runPage = async (event: string, count: number) => {
    await expect(async () => {
      await memberPage.goto(`/${ORG}/runs/${runId}`)
      await expect(memberPage.locator(`[data-section="events"] [data-event="${event}"]`)).toHaveCount(count, { timeout: 1_000 })
    }).toPass({ timeout: 90_000, intervals: [1_000, 2_000] })
  }
  await runPage('report', 1)
  await runPage('execution_ended', 1)
  const first = (await flow.childTokens()).at(-1)!
  const session = first.agent_session_ids[0]

  // The member's message continues the Run in a new Execution.
  const sent = solidtrace(member(), ['message', '--dispatcher', stack().dispatcher_url, runId, 'Also fix the cart'])
  expect(sent.code, sent.out + sent.err + flowstackLog()).toBe(0)
  await runPage('report', 2)
  await runPage('execution_started', 2)

  // The second Execution's token is for the same Agent session, its
  // wrapper restored the transcript with no error, and its harness
  // resumed that session.
  const second = (await flow.childTokens()).at(-1)!
  expect(second.secret).not.toBe(first.secret)
  expect(second.agent_session_ids).toEqual([session])
  // The earlier test's Execution is in the list too: this Run's second
  // Execution is the last one.
  const executions: string[] = (await control('GET', '/executions')).executions
  const output = await (await fetch(`${stack().control_url}/executions/${executions.at(-1)}/output`)).text()
  writeFileSync(testInfo.outputPath('second-execution-wrapper.log'), output)
  // The log is the second Execution's: its agent reported done.
  expect(output).toMatch(/^Reported done\.$/m)
  expect(output).not.toMatch(/wrapper: restore:|restore the Agent session/)
  await expect.poll(() => existsSync(harnessArgs), { message: 'the second harness records its arguments', timeout: 30_000 }).toBe(true)
  const args = readFileSync(harnessArgs, 'utf8')
  writeFileSync(testInfo.outputPath('second-harness-args.txt'), args)
  expect(args).toContain(`--resume ${session}`)

  await memberPage.context().close()
  expect(errors).toEqual([])
})

test('a member starts a Run in a terminal with the CLI and over MCP; get_run and the Run page give the attach command', async ({ browser, baseURL }) => {
  test.setTimeout(240_000)
  const origin = new URL(baseURL!).origin
  const memberPage = await signedInPage(browser, MEMBER)
  const errors = watchErrors(memberPage)
  const tokenName = `flow-start-run-${RUN}`
  const secret = rails(`
    org = Organization.find_by!(slug: ${JSON.stringify(ORG)})
    _, secret = ApiToken.issue!(user: User.find_by!(email: ${JSON.stringify(MEMBER.email)}), name: ${JSON.stringify(tokenName)},
                                scopes: [ Oauth::Scopes::MCP ], organization_id: org.id)
    print secret
  `)
  // One tools/call over POST /mcp, as an MCP client makes it: the answer's JSON, before its Console link.
  const tool = async (name: string, args: object) => {
    const resp = await fetch(`${origin}/mcp`, {
      method: 'POST',
      headers: { Accept: 'application/json, text/event-stream', 'Content-Type': 'application/json', Authorization: `Bearer ${secret}` },
      body: JSON.stringify({ jsonrpc: '2.0', id: 1, method: 'tools/call', params: { name, arguments: args } }),
    })
    const body = await resp.json()
    const text: string = body.result.content.map((c: { text: string }) => c.text).join('\n')
    expect(body.result.isError, text).toBeFalsy()
    return JSON.parse(text.split('\nConsole: ')[0])
  }
  const executionsOf = async (runId: string) =>
    (await tool('get_run', { run: runId })).executions.map((e: { form: string; attach: string | null }) => [e.form, e.attach])
  const runIds: string[] = []

  try {
    // The CLI waits until the Run's only Execution runs, and prints the attach command.
    const started = solidtrace(member(), ['start', '--interactive', '--project', PROJECT, '--dispatcher', stack().dispatcher_url,
      `Fix the tax in a terminal ${RUN}`])
    expect(started.code, started.out + started.err + flowstackLog()).toBe(0)
    const runId = started.out.match(/^Run (\S+) is queued to start in a terminal\.$/m)![1]
    runIds.push(runId)
    const [, vm, attach] = started.out.match(/^Run \S+ is taken over\. Its Agent session starts in a terminal on (\S+)\.\nAttach with:\n {2}(.+)$/m)!

    // get_run gives the one Execution: interactive, with that attach command.
    await expect.poll(() => executionsOf(runId), { message: 'get_run gives the take-over Execution', timeout: 60_000 })
      .toEqual([['interactive', attach]])

    // The Run page shows the take-over with no headless Execution, and the Runs page its state.
    await memberPage.goto(`/${ORG}/runs/${runId}`)
    await expect(memberPage.locator('[data-take-over="vm"]')).toHaveText(vm)
    await expect(memberPage.locator('[data-take-over="attach"]')).toHaveText(attach)
    await expect(memberPage.locator('[data-execution]')).toHaveCount(1)
    await expect(memberPage.getByText('Taken over', { exact: true }).first()).toBeVisible()
    await expect(memberPage.locator('[data-section="events"] [data-event="take_over"]')).toHaveCount(1)
    await memberPage.goto(`/${ORG}/runs`)
    await expect(memberPage.locator(`tr[data-run="${runId}"]`)).toContainText('Taken over')

    // The flow stack's take-overs share one hc core on this host: the
    // next one starts when this one ended.
    const stopped = solidtrace(member(), ['stop', '--dispatcher', stack().dispatcher_url, runId])
    expect(stopped.code, stopped.out + stopped.err + flowstackLog()).toBe(0)
    await expect.poll(async () => (await tool('get_run', { run: runId })).executions.map((e: { reason: string | null }) => e.reason),
      { message: 'the stop ends the take-over', timeout: 60_000 }).toEqual(['stopped'])

    // start_run with interactive starts the same kind of Run, and get_run then gives its attach command.
    const terminalsBefore: number = (await control('GET', '/terminals')).terminals.length
    const viaMcp = await tool('start_run', { project: PROJECT, prompt: `Fix the cart in a terminal ${RUN}`, interactive: true })
    runIds.push(viaMcp.id)
    expect(viaMcp.state).toBe('queued')
    expect(viaMcp.reason).toContain('queued to start in a terminal for')
    await expect.poll(async () => {
      const got = await tool('get_run', { run: viaMcp.id })
      return [got.run.state, ...got.executions.map((e: { form: string; attach: string | null }) => [e.form, Boolean(e.attach)])]
    }, { message: `get_run gives the take-over Execution of the Run that start_run started\n${flowstackLog()}`, timeout: 60_000 })
      .toEqual(['taken_over', ['interactive', true]])

    // The member makes person.txt in the terminal, and does not commit it.
    await control('POST', `/terminals/${terminalsBefore + 1}/type`, { line: '!echo mine >person.txt && echo typed', want: 'typed' })

    // hand_back_run gives the Run back to the agent: the take-over ends,
    // and a headless Execution continues the Agent session. It has
    // person.txt, not committed, and commits it, opens the PR and reports.
    const line = (fields: object) => JSON.stringify({ session_id: '', uuid: '', ...fields })
    const continues = `seen="$(git status --porcelain) | $(cat person.txt)" && git add person.txt && git commit -q -m 'Add person.txt' && ` +
      `solidtrace pr --title 'Fix the cart in a terminal' && solidtrace report --outcome done --summary "$seen"`
    await control('POST', '/agent', {
      lines: [JSON.stringify({ fake: 'await_message' }),
        line({ type: 'system', subtype: 'init', cwd: '', permissionMode: '', model: 'claude-haiku-5-5', tools: ['Bash'] }),
        JSON.stringify({ fake: 'run', args: ['sh', '-c', continues] }),
        line({ type: 'assistant', parent_tool_use_id: null, message: { id: 'msg_01HandBack', type: 'message', role: 'assistant',
          model: 'claude-haiku-5-5', stop_reason: 'end_turn', content: [{ type: 'text', text: 'Done.' }] } }),
        line({ type: 'result', subtype: 'success', is_error: false, num_turns: 1, result: 'Done.', stop_reason: 'end_turn',
          total_cost_usd: 0 }),
        JSON.stringify({ fake: 'await_message' })],
    })
    const handedBack = await tool('hand_back_run', { run: viaMcp.id, message: `Open the PR ${RUN}` })
    expect(handedBack.id).toBe(viaMcp.id)
    await expect.poll(async () => {
      const got = await tool('get_run', { run: viaMcp.id })
      return [got.run.state, ...got.executions.map((e: { form: string; reason: string | null }) => [e.form, e.reason])]
    }, { message: `the hand-back ends the take-over, and a headless Execution reports\n${flowstackLog()}`, timeout: 90_000 })
      .toEqual(['done', ['interactive', 'handed back'], ['headless', 'reported']])
    const handedOn = await tool('get_run', { run: viaMcp.id })
    expect(handedOn.report.summary, 'the headless Execution has person.txt, not committed').toBe('?? person.txt | mine')
    expect(handedOn.run.pr.url, 'the Run has its PR').toBeTruthy()
    await memberPage.goto(`/${ORG}/runs/${viaMcp.id}`)
    await expect(memberPage.locator('[data-section="events"] [data-event="hand_back"]')).toHaveCount(1)
    await expect(memberPage.locator('[data-execution]')).toHaveCount(2)
  } finally {
    for (const id of runIds) solidtrace(member(), ['stop', '--dispatcher', stack().dispatcher_url, id])
    rails(`ApiToken.where(name: ${JSON.stringify(tokenName)}).delete_all`)
  }

  await memberPage.context().close()
  expect(errors).toEqual([])
})

// A dev environment: a Run of the kind environment, the member's shell on
// a new VM of the flow stack's environment kind dev-local, with no agent.
// The MCP tool start_run starts it. get_run gives its attach command first,
// and ready when its shell is ready. The Runs page shows its kind, and its
// Run page the attach command, the VM, the machine kind and the start
// steps, with no PR, report or Factory memory part. The Stop button ends it.
// A dev environment works with the member's Personal Bitbucket token: with
// none, 'solidtrace env start' is refused; the member sets it on Settings →
// Account, which then shows only when it was set. The member's commit in
// the shell has the member's name and email, and the stop's WIP save
// reaches the fake Forge with the member's token, as the member. Clear
// then removes the token: the card says "Not set" again.
test('a member sets their Personal Bitbucket token, starts a dev environment over MCP, commits as themselves, and its save pushes with their token', async ({ browser, baseURL }, testInfo) => {
  test.setTimeout(180_000)
  const origin = new URL(baseURL!).origin
  const memberPage = await signedInPage(browser, MEMBER)
  const errors = watchErrors(memberPage)
  const tokenName = `flow-dev-environment-${RUN}`
  const secret = rails(`
    org = Organization.find_by!(slug: ${JSON.stringify(ORG)})
    _, secret = ApiToken.issue!(user: User.find_by!(email: ${JSON.stringify(MEMBER.email)}), name: ${JSON.stringify(tokenName)},
                                scopes: [ Oauth::Scopes::MCP ], organization_id: org.id)
    print secret
  `)
  const tool = async (name: string, args: object) => {
    const resp = await fetch(`${origin}/mcp`, {
      method: 'POST',
      headers: { Accept: 'application/json, text/event-stream', 'Content-Type': 'application/json', Authorization: `Bearer ${secret}` },
      body: JSON.stringify({ jsonrpc: '2.0', id: 1, method: 'tools/call', params: { name, arguments: args } }),
    })
    const body = await resp.json()
    const text: string = body.result.content.map((c: { text: string }) => c.text).join('\n')
    expect(body.result.isError, text).toBeFalsy()
    return JSON.parse(text.split('\nConsole: ')[0])
  }
  let runId = ''
  const repo = `example/${PROJECT}`
  const memberName = rails(`print User.find_by!(email: ${JSON.stringify(MEMBER.email)}).name`)
  const memberPushes = async () =>
    (await control('GET', '/pushes')).pushes.filter((p: { repo: string; user: string }) => p.repo === repo && p.user === MEMBER.email).length

  try {
    // With no Personal Bitbucket token, the member cannot start a dev environment.
    const refused = solidtrace(member(), ['env', 'start', '--dispatcher', stack().dispatcher_url, '--project', PROJECT, '--region', 'local'])
    expect(refused.code, refused.out + refused.err).not.toBe(0)
    expect(refused.out + refused.err).toContain('set your Personal Bitbucket token in Settings first')

    // The member sets their Personal Bitbucket token (an Atlassian account's API token, on the fake Forge) on Settings → Account.
    const forgeToken = `ATATT-flow-${RUN}`
    await control('POST', '/person-tokens', { token: forgeToken, person: MEMBER.email })
    await memberPage.goto(`/${ORG}/settings/user`)
    const card = memberPage.locator('[data-section="forge-token"]')
    await expect(card.locator('[data-fact="forge-token-state"]')).toContainText('Not set')
    await card.getByLabel('Personal Bitbucket token', { exact: true }).fill(forgeToken)
    await card.locator('[data-action="set-forge-token"]').click()
    await expect(card.locator('[data-fact="forge-token-state"]')).toContainText('Set on')
    await expect(card.getByLabel('New Personal Bitbucket token', { exact: true })).toHaveValue('')
    expect(await memberPage.content(), 'the page never holds the token').not.toContain(forgeToken)
    await card.screenshot({ path: testInfo.outputPath('bitbucket-token-set.png') })
    const pushesBefore = await memberPushes()

    // start_run with kind environment and a region: the one environment kind whose name ends with -local.
    const started = await tool('start_run', { project: PROJECT, kind: 'environment', machine_kind: 'local' })
    runId = started.id
    expect([started.state, started.run_kind, started.machine_kind]).toEqual(['queued', 'environment', 'dev-local'])
    expect(started.kind, 'start_run calls the Run\'s kind run_kind, as get_run does').toBeUndefined()
    expect(started.reason).toContain('queued to start in a terminal for')

    // get_run gives the attach command first, and ready when the shell is ready.
    await expect.poll(async () => (await tool('get_run', { run: runId })).ready,
      { message: `get_run says that the dev environment's shell is ready\n${flowstackLog()}`, timeout: 90_000 }).toBe(true)
    const got = await tool('get_run', { run: runId })
    expect(Object.keys(got).slice(0, 3)).toEqual(['attach', 'ready', 'start_steps'])
    const vm = `env-${runId.toLowerCase()}`
    expect([got.run.run_kind, got.run.machine_kind, got.run.vm]).toEqual(['environment', 'dev-local', vm])
    expect(got.attach).toMatch(/ hc connect$/)
    expect(got.start_steps.map((s: { name: string }) => s.name)).toEqual(['queued', 'VM ready', 'cloned', 'setup returned', 'shell ready'])

    // list_runs gives the kind, the machine kind and the VM.
    const listed = await tool('list_runs', {})
    const columns: string[] = listed.runs.columns.map((c: { name: string }) => c.name)
    const row = listed.runs.rows.find((r: unknown[]) => r[columns.indexOf('id')] === runId)
    expect(['run_kind', 'machine_kind', 'vm'].map(name => row[columns.indexOf(name)])).toEqual(['environment', 'dev-local', vm])

    // The Runs page shows the dev environment's kind and machine kind.
    await memberPage.goto(`/${ORG}/runs`)
    await expect(memberPage.locator(`tr[data-run="${runId}"] [data-run-kind="environment"]`)).toContainText('Dev environment')
    await expect(memberPage.locator(`tr[data-run="${runId}"]`)).toContainText('dev-local')

    // Its Run page shows the attach command, the VM and the start steps, and no PR, report or memory part.
    await memberPage.goto(`/${ORG}/runs/${runId}`)
    await expect(memberPage.locator('[data-environment="attach"]')).toHaveText(got.attach)
    await expect(memberPage.locator('[data-environment="vm"]')).toHaveText(vm)
    await expect(memberPage.locator('[data-environment="machine-kind"]')).toHaveText('dev-local')
    await expect(memberPage.locator('[data-environment="not-ready"]')).toHaveCount(0)
    await expect(memberPage.locator('[data-start-step]')).toHaveCount(5)
    await expect(memberPage.locator('[data-start-step="shell ready"]')).toContainText('Shell ready')
    await expect(memberPage.locator('[data-section="report"]')).toHaveCount(0)
    await expect(memberPage.locator('[data-section="memory"]')).toHaveCount(0)
    await expect(memberPage.locator('[data-section="take-over"]')).toHaveCount(0)
    await expect(memberPage.getByText('No PR', { exact: true })).toHaveCount(0)
    await expect(memberPage.locator('[data-section="cli commands"]')).not.toContainText('hand-back')
    await expect(memberPage.locator('[data-section="cli commands"]')).toContainText('solidtrace env list')
    await memberPage.screenshot({ path: testInfo.outputPath('dev-environment-run-page.png'), fullPage: true })

    // The member commits in the shell (the newest terminal): git has the member's name and email.
    const terminals = (await control('GET', '/terminals')).terminals.length
    await control('POST', `/terminals/${terminals}/type`, {
      shell: true, want: `by-${memberName}-${MEMBER.email}`,
      line: 'echo mine > flow.txt && git add flow.txt && git commit -q -m Mine && git log -1 --format=by-%an-%ae && echo more > more.txt',
    })

    // The Stop button ends the dev environment, as it stops a task Run.
    memberPage.once('dialog', dialog => dialog.accept())
    await memberPage.locator('[data-action="stop-run"]').click()
    await expect(async () => {
      await memberPage.reload()
      await expect(memberPage.locator('[data-section="events"] [data-event="execution_ended"]')).toHaveCount(1, { timeout: 1_000 })
    }).toPass({ timeout: 60_000, intervals: [1_000, 2_000] })
    await expect(memberPage.getByText('Stopped', { exact: true }).first()).toBeVisible()
    await expect(memberPage.locator('[data-environment="attach"]')).toHaveCount(0)
    const ended = await tool('get_run', { run: runId })
    expect([ended.run.state, ended.attach, ended.ready]).toEqual(['stopped', null, false])

    // The stop's WIP save reached the fake Forge with the member's token, and it and the member's commit are the member's.
    expect(await memberPushes(), 'pushes with the member\'s token').toBeGreaterThan(pushesBefore)
    const wip = await control('GET', `/commits?repo=${repo}&ref=refs/agent-wip/${runId}`)
    expect(wip.authors).toEqual([`${memberName} <${MEMBER.email}>`, `${memberName} <${MEMBER.email}>`])

    // Clear removes the member's Personal Bitbucket token: the card says "Not set" again, with no Clear button.
    await memberPage.goto(`/${ORG}/settings/user`)
    memberPage.once('dialog', dialog => dialog.accept())
    await card.locator('[data-action="clear-forge-token"]').click()
    await expect(card.locator('[data-fact="forge-token-state"]')).toContainText('Not set')
    await expect(card.locator('[data-action="clear-forge-token"]')).toHaveCount(0)
  } finally {
    if (runId) solidtrace(member(), ['stop', '--dispatcher', stack().dispatcher_url, runId])
    rails(`ApiToken.where(name: ${JSON.stringify(tokenName)}).delete_all`)
  }

  await memberPage.context().close()
  expect(errors).toEqual([])
})

// The next dev environment of the same Project and branch restores the
// work that the last one did not commit: the file is back, and the shell
// shows one line about it before the login shell. A dev environment that
// 'solidtrace env start --fresh' starts has a clean checkout, and no line.
test('the next dev environment of a branch restores the work that the last one did not commit, and --fresh does not', async ({ browser }) => {
  test.setTimeout(240_000)
  const memberPage = await signedInPage(browser, MEMBER)
  const errors = watchErrors(memberPage)
  const started: string[] = []
  const start = (...args: string[]) => {
    const got = solidtrace(member(), ['env', 'start', '--dispatcher', stack().dispatcher_url, '--project', PROJECT, '--region', 'local', ...args])
    expect(got.code, got.out + got.err).toBe(0)
    const id = got.out.match(/^Dev environment (\S+) is ready on /m)![1]
    started.push(id)
    return id
  }
  // typeInShell types a line in the newest terminal (the shell of the
  // newest dev environment), and gives its screen when it holds want.
  const typeInShell = async (line: string, want: string): Promise<string> => {
    const n = (await control('GET', '/terminals')).terminals.length
    return (await control('POST', `/terminals/${n}/type`, { shell: true, line, want })).screen
  }
  // stop stops the dev environment, and waits until its Execution ended:
  // after its save at the end.
  const stop = async (id: string) => {
    const stopped = solidtrace(member(), ['stop', '--dispatcher', stack().dispatcher_url, id])
    expect(stopped.code, stopped.out + stopped.err).toBe(0)
    await expect(async () => {
      await memberPage.goto(`/${ORG}/runs/${id}`)
      await expect(memberPage.locator('[data-section="events"] [data-event="execution_ended"]')).toHaveCount(1, { timeout: 1_000 })
    }).toPass({ timeout: 60_000, intervals: [1_000, 2_000] })
  }

  try {
    const forgeToken = `ATATT-restore-${RUN}`
    await control('POST', '/person-tokens', { token: forgeToken, person: MEMBER.email })
    await memberPage.goto(`/${ORG}/settings/user`)
    const card = memberPage.locator('[data-section="forge-token"]')
    await card.getByRole('textbox', { name: /Personal Bitbucket token/ }).fill(forgeToken)
    await card.locator('[data-action="set-forge-token"]').click()
    await expect(card.locator('[data-fact="forge-token-state"]')).toContainText('Set on')

    // The member changes a file in the shell, with no commit, and stops the dev environment.
    const first = start()
    await typeInShell(`echo work-${RUN} > restore.txt && echo saved-$((1+1))`, 'saved-2')
    await stop(first)

    // The next dev environment of the branch has the change, and its shell says where it came from.
    const second = start()
    const screen = await typeInShell('cat restore.txt && echo read-$((1+2))', 'read-3')
    expect(screen).toContain(`SolidTrace: restored the work that was not committed from ${first} (`)
    expect(screen).toContain(`work-${RUN}\nread-3`)
    await stop(second)

    // --fresh: a clean checkout, and no line about a restore.
    start('--fresh')
    const fresh = await typeInShell('test -e restore.txt || echo clean-$((1+3))', 'clean-4')
    expect(fresh).not.toContain('SolidTrace: restored')
  } finally {
    for (const id of started) solidtrace(member(), ['stop', '--dispatcher', stack().dispatcher_url, id])
  }

  await memberPage.context().close()
  expect(errors).toEqual([])
})

test('an Admin turns the task list off; the first message of a Run that starts after the save has no instruction', async ({ page }) => {
  test.setTimeout(180_000)
  const errors = watchErrors(page)
  const kept = join(work, 'kept-off')

  await page.goto(`/${ORG}/projects/${PROJECT}`)
  const section = page.locator('[data-section="factory"]')
  await expect(section.locator('#factory-task_list')).toBeChecked()
  await section.locator('#factory-task_list').click()
  await section.getByRole('button', { name: 'Save' }).click()
  await expect(section.getByRole('button', { name: 'Save' })).toBeEnabled()
  await page.reload()
  await expect(page.locator('[data-section="factory"] #factory-task_list')).not.toBeChecked()

  await control('POST', '/agent', {
    lines: [
      JSON.stringify({ fake: 'await_message' }),
      JSON.stringify({ type: 'system', subtype: 'init', session_id: '', uuid: '', cwd: '', permissionMode: '', model: 'claude-haiku-5-5', tools: ['Bash', 'Read'] }),
      JSON.stringify({ fake: 'run', args: ['sh', '-c', `cp -R "$CLAUDE_CONFIG_DIR/projects/$CLAUDE_CODE_PROJECT_DIR_NAME" ${kept}`] }),
      JSON.stringify({ fake: 'run', args: ['solidtrace', 'report', '--outcome', 'done', '--summary', 'No list'] }),
      JSON.stringify({ fake: 'await_message' }),
    ],
  })
  const started = solidtrace(member(), ['start', '--project', PROJECT, '--dispatcher', stack().dispatcher_url, `Fix the labels ${RUN}`])
  expect(started.code, started.out + started.err + flowstackLog()).toBe(0)
  const runId = started.out.match(/^Run (\S+) is queued\.$/m)![1]
  try {
    const session = await (async () => {
      let ids: string[] = []
      await expect.poll(async () => {
        ids = (await flow.childTokens()).at(-1)?.agent_session_ids ?? []
        return existsSync(join(kept, `${ids[0]}.jsonl`))
      }, { message: `the agent keeps its files\n${flowstackLog()}`, timeout: 90_000 }).toBe(true)
      return ids[0]
    })()
    const transcript = readFileSync(join(kept, `${session}.jsonl`), 'utf8')
    expect(transcript).toContain('You work in a SolidTrace factory Run.')
    expect(transcript).toContain(`Fix the labels ${RUN}`)
    expect(transcript).not.toContain('Keep a task list')
  } finally {
    solidtrace(member(), ['stop', '--dispatcher', stack().dispatcher_url, runId])
  }
  expect(errors).toEqual([])
})

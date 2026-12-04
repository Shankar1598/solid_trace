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
  await page.goto(`/${ORG}/runs`)
  await expect(page.getByRole('link', { name: 'Runs', exact: true })).toBeVisible()

  const dispatcher = ['--dispatcher', stack().dispatcher_url]
  let r = solidtrace(admin(), ['connections', 'set', 'forge', '--kind', 'bitbucket', ...dispatcher], stack().forge_token)
  expect(r.code, r.out + r.err).toBe(0)
  r = solidtrace(admin(), ['projects', 'set', PROJECT, '--repository', `bitbucket.org/example/old-${RUN}`, '--connection', 'forge', ...dispatcher])
  expect(r.code, r.out + r.err).toBe(0)

  r = solidtrace(member(), ['projects', 'set', PROJECT, '--repository', `bitbucket.org/example/member-${RUN}`, ...dispatcher])
  expect(r.code).not.toBe(0)
  expect(r.err).toContain('only an Admin')

  await page.goto(`/${ORG}/projects/${PROJECT}`)
  const section = page.locator('[data-section="factory"]')
  const repository = section.locator('#factory-repository')
  await expect(repository).toHaveValue(`bitbucket.org/example/old-${RUN}`)
  await expect(repository).not.toHaveAttribute('readonly')
  await repository.fill(REPOSITORY)
  await section.getByRole('button', { name: 'Save' }).click()
  await expect(section.getByRole('button', { name: 'Save' })).toBeEnabled()
  await page.reload()
  await expect(page.locator('[data-section="factory"] #factory-repository')).toHaveValue(REPOSITORY)
  r = solidtrace(admin(), ['projects', 'get', PROJECT])
  expect(r.code, r.out + r.err).toBe(0)
  expect(r.out).toContain(REPOSITORY)
  expect(r.out).toContain('forge')

  await memberPage.goto(`/${ORG}/projects/${PROJECT}`)
  const memberSection = memberPage.locator('[data-section="factory"]')
  await expect(memberSection.locator('#factory-repository')).toHaveValue(REPOSITORY)
  await expect(memberSection.locator('#factory-repository')).toHaveAttribute('readonly')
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

  const started = solidtrace(member(), ['start', '--project', PROJECT, '--dispatcher', stack().dispatcher_url, PROMPT])
  expect(started.code, started.out + started.err + flowstackLog()).toBe(0)
  const runId = started.out.match(/^Run (\S+) is queued\.$/m)![1]
  expect(started.out).toContain(`${new URL(baseURL!).origin}/${ORG}/runs/${runId}`)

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

  await expect(async () => {
    await memberPage.goto(`/${ORG}/runs`)
    await expect(memberPage.locator(`tr[data-run="${runId}"]`)).toContainText('Running', { timeout: 1_000 })
  }).toPass({ timeout: 60_000, intervals: [1_000, 2_000] })
  await expect(memberPage.locator(`tr[data-run="${runId}"]`)).toContainText(PROMPT)
  await memberPage.locator(`tr[data-run="${runId}"]`).getByRole('link', { name: PROMPT }).click()
  await expect(memberPage).toHaveURL(new RegExp(`/${ORG}/runs/${runId}`))
  await expect(memberPage.getByText(runId, { exact: true })).toBeVisible()
  await expect(memberPage.locator('[data-section="events"] [data-event="execution_started"]')).toHaveCount(1)

  await expect.poll(() => existsSync(join(kept, `${session}.jsonl`)), { message: 'the agent keeps its files', timeout: 60_000 }).toBe(true)
  const uploaded = filesIn(kept)
  const stars = '*'.repeat(secret.length)
  const redacted = Object.fromEntries(Object.entries(uploaded).map(([path, bytes]) => [path, bytes.toString('utf8').replaceAll(secret, stars)]))
  expect(redacted[`${session}.jsonl`]).toContain(`key is ${stars}.`)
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

  expect((await agent(`${session}/files`)).status).toBe(200)
  const other = randomUUID()
  expect((await agent(`${other}/files`)).status).toBe(403)
  expect((await agent(`${other}/files`, { method: 'POST' })).status).toBe(403)
  expect((await agent(`${other}/download`)).status).toBe(403)

  memberPage.once('dialog', dialog => dialog.accept())
  await memberPage.locator('[data-action="stop-run"]').click()
  await expect(async () => {
    await memberPage.reload()
    await expect(memberPage.locator('[data-section="events"] [data-event="execution_ended"]')).toHaveCount(1, { timeout: 1_000 })
  }).toPass({ timeout: 60_000, intervals: [1_000, 2_000] })
  await expect(memberPage.getByText('Stopped', { exact: true }).first()).toBeVisible()
  await expect(memberPage.locator('[data-section="events"] [data-event="stop"]')).toHaveCount(1)
  await expect(memberPage.locator('[data-section="interventions"] [data-event="stop"]')).toContainText(`by ${MEMBER.email}`)
  await expect(memberPage.locator('[data-action="stop-run"]')).toHaveCount(0)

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

  const sent = solidtrace(member(), ['message', '--dispatcher', stack().dispatcher_url, runId, 'Also fix the cart'])
  expect(sent.code, sent.out + sent.err + flowstackLog()).toBe(0)
  await runPage('report', 2)
  await runPage('execution_started', 2)

  const second = (await flow.childTokens()).at(-1)!
  expect(second.secret).not.toBe(first.secret)
  expect(second.agent_session_ids).toEqual([session])
  const executions: string[] = (await control('GET', '/executions')).executions
  const output = await (await fetch(`${stack().control_url}/executions/${executions.at(-1)}/output`)).text()
  writeFileSync(testInfo.outputPath('second-execution-wrapper.log'), output)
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
    const started = solidtrace(member(), ['start', '--interactive', '--project', PROJECT, '--dispatcher', stack().dispatcher_url,
      `Fix the tax in a terminal ${RUN}`])
    expect(started.code, started.out + started.err + flowstackLog()).toBe(0)
    const runId = started.out.match(/^Run (\S+) is queued to start in a terminal\.$/m)![1]
    runIds.push(runId)
    const [, vm, attach] = started.out.match(/^Run \S+ is taken over\. Its Agent session starts in a terminal on (\S+)\.\nAttach with:\n {2}(.+)$/m)!

    await expect.poll(() => executionsOf(runId), { message: 'get_run gives the take-over Execution', timeout: 60_000 })
      .toEqual([['interactive', attach]])

    await memberPage.goto(`/${ORG}/runs/${runId}`)
    await expect(memberPage.locator('[data-take-over="vm"]')).toHaveText(vm)
    await expect(memberPage.locator('[data-take-over="attach"]')).toHaveText(attach)
    await expect(memberPage.locator('[data-execution]')).toHaveCount(1)
    await expect(memberPage.getByText('Taken over', { exact: true }).first()).toBeVisible()
    await expect(memberPage.locator('[data-section="events"] [data-event="take_over"]')).toHaveCount(1)
    await memberPage.goto(`/${ORG}/runs`)
    await expect(memberPage.locator(`tr[data-run="${runId}"]`)).toContainText('Taken over')

    const stopped = solidtrace(member(), ['stop', '--dispatcher', stack().dispatcher_url, runId])
    expect(stopped.code, stopped.out + stopped.err + flowstackLog()).toBe(0)
    await expect.poll(async () => (await tool('get_run', { run: runId })).executions.map((e: { reason: string | null }) => e.reason),
      { message: 'the stop ends the take-over', timeout: 60_000 }).toEqual(['stopped'])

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

    await control('POST', `/terminals/${terminalsBefore + 1}/type`, { line: '!echo mine >person.txt && echo typed', want: 'typed' })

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

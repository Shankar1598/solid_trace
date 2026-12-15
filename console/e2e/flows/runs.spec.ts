import { test, expect } from '@playwright/test'
import { execFileSync, spawnSync } from 'node:child_process'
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
  const taskList = section.locator('#factory-task_list')
  await expect(taskList).not.toBeChecked()
  await taskList.click()
  await section.getByRole('button', { name: 'Save' }).click()
  await expect(section.getByRole('button', { name: 'Save' })).toBeEnabled()
  await page.reload()
  await expect(page.locator('[data-section="factory"] #factory-repository')).toHaveValue(REPOSITORY)
  await expect(page.locator('[data-section="factory"] #factory-task_list')).toBeChecked()
  r = solidtrace(admin(), ['projects', 'get', PROJECT])
  expect(r.code, r.out + r.err).toBe(0)
  expect(r.out).toContain(REPOSITORY)
  expect(r.out).toContain('forge')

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

  await control('POST', '/agent', {
    lines: [
      JSON.stringify({ fake: 'await_message' }),
      JSON.stringify({ type: 'system', subtype: 'init', session_id: '', uuid: '', cwd: '', permissionMode: '', model: 'claude-haiku-5-5', tools: ['Bash', 'Read'] }),
      JSON.stringify({
        type: 'assistant', session_id: '', uuid: '', parent_tool_use_id: null,
        message: { id: 'msg_01Flow', type: 'message', role: 'assistant', model: 'claude-haiku-5-5', stop_reason: 'end_turn',
          content: [{ type: 'text', text: `The test server key is ${secret}. I am on the cart code.` }] },
      }),
      JSON.stringify({ fake: 'run', args: ['sh', '-c', `cat /proc/$PPID/cmdline > ${kept}.args && cp -R "$CLAUDE_CONFIG_DIR/projects/$CLAUDE_CODE_PROJECT_DIR_NAME" ${kept}`] }),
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
  const args = readFileSync(`${kept}.args`, 'utf8').split('\0')
  expect(args[args.indexOf('--append-system-prompt') + 1]).toContain('Keep a task list')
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

test('a member selects the model and the effort of a Run with the CLI; the harness gets them, and a Run with no choice uses the factory file', async ({ browser }) => {
  test.setTimeout(240_000)
  const memberPage = await signedInPage(browser, MEMBER)
  const errors = watchErrors(memberPage)
  const script = (argsFile: string) => ({
    lines: [
      JSON.stringify({ fake: 'await_message' }),
      JSON.stringify({ type: 'system', subtype: 'init', session_id: '', uuid: '', cwd: '', permissionMode: '', model: 'claude-haiku-5-5', tools: ['Bash', 'Read'] }),
      JSON.stringify({ fake: 'run', args: ['sh', '-c', `cat /proc/$PPID/cmdline > ${argsFile}`] }),
      JSON.stringify({ fake: 'run', args: ['solidtrace', 'report', '--outcome', 'done', '--summary', 'Done'] }),
      JSON.stringify({ fake: 'await_message' }),
    ],
  })
  const start = (flags: string[], prompt: string) => {
    const started = solidtrace(member(), ['start', '--project', PROJECT, '--dispatcher', stack().dispatcher_url, ...flags, prompt])
    expect(started.code, started.out + started.err + flowstackLog()).toBe(0)
    return started.out.match(/^Run (\S+) is queued\.$/m)![1]
  }
  const harnessLoaded = async (runId: string, text: string) => {
    await expect(async () => {
      await memberPage.goto(`/${ORG}/runs/${runId}`)
      await expect(memberPage.locator('[data-section="events"] [data-event="harness_loaded"]')).toContainText(text, { timeout: 1_000 })
    }).toPass({ timeout: 90_000, intervals: [1_000, 2_000] })
  }
  const fact = (label: string) => memberPage.locator('[data-section="run"] dt', { hasText: new RegExp(`^${label}$`) })
    .locator('xpath=following-sibling::dd[1]')
  const flagValue = (args: string[], flag: string) => args.includes(flag) ? args[args.indexOf(flag) + 1] : null
  const runIds: string[] = []
  try {
    const chosenArgs = join(work, 'chosen-harness-args')
    await control('POST', '/agent', script(chosenArgs))
    runIds.push(start(['--model', 'sonnet', '--effort', 'low'], `Fix the coupon ${RUN}`))
    await harnessLoaded(runIds[0], 'model sonnet, effort low')
    await expect(fact('Model')).toHaveText('sonnet')
    await expect(fact('Effort')).toHaveText('low')
    await expect.poll(() => existsSync(chosenArgs), { message: 'the harness records its arguments', timeout: 30_000 }).toBe(true)
    const chosen = readFileSync(chosenArgs, 'utf8').split('\0')
    expect(chosen).toContain('--append-system-prompt')
    expect([flagValue(chosen, '--model'), flagValue(chosen, '--effort')]).toEqual(['sonnet', 'low'])

    const defaultArgs = join(work, 'default-harness-args')
    await control('POST', '/agent', script(defaultArgs))
    runIds.push(start([], `Fix the coupon again ${RUN}`))
    await harnessLoaded(runIds[1], 'model claude-haiku-5-5, effort not given by the factory')
    await expect(fact('Model')).toHaveText('From the factory file')
    await expect(fact('Effort')).toHaveText('From the factory file')
    await expect.poll(() => existsSync(defaultArgs), { message: 'the harness records its arguments', timeout: 30_000 }).toBe(true)
    const none = readFileSync(defaultArgs, 'utf8').split('\0')
    expect(none).toContain('--append-system-prompt')
    expect([flagValue(none, '--model'), flagValue(none, '--effort')]).toEqual([null, null])
  } finally {
    for (const id of runIds) solidtrace(member(), ['stop', '--dispatcher', stack().dispatcher_url, id])
  }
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
    await expect(async () => {
      const got = await tool('get_run', { run: viaMcp.id })
      expect([got.run.state, ...got.executions.map((e: { form: string; attach: string | null }) => [e.form, Boolean(e.attach)])])
        .toEqual(['taken_over', ['interactive', true]])
    }, `get_run gives the take-over Execution of the Run that start_run started\n${flowstackLog()}`).toPass({ timeout: 60_000 })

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

test('a member sets their Personal Bitbucket and Claude tokens, gets the sign-in on by default, starts a dev environment over MCP, commits as themselves, its shells have the Claude token and sign in as them, and its save pushes with their token', async ({ browser, baseURL }, testInfo) => {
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
  const membership = `User.find_by!(email: ${JSON.stringify(MEMBER.email)}).organization_users.find_by!(organization: Organization.find_by!(slug: ${JSON.stringify(ORG)}))`
  const signIns = `ApiToken.sign_ins.where(user: User.find_by!(email: ${JSON.stringify(MEMBER.email)}), organization: Organization.find_by!(slug: ${JSON.stringify(ORG)}))`
  const defaultJobStepForMember = `
    membership = ${membership}
    print OrganizationUser.due_dev_environment_sign_in.exists?(membership.id)
    DevEnvironmentSignIn.new(user: membership.user, organization: membership.organization).turn_on_by_default
  `

  try {
    const refused = solidtrace(member(), ['env', 'start', '--dispatcher', stack().dispatcher_url, '--project', PROJECT, '--region', 'local'])
    expect(refused.code, refused.out + refused.err).not.toBe(0)
    expect(refused.out + refused.err).toContain('a dev environment needs your Personal Bitbucket token and your Personal ' +
      `Claude token, and you have none: set them in Settings first (Console, Settings → Account: `)
    expect(refused.out + refused.err).toContain(`/${ORG}/settings/user)`)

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

    const claudeSecret = `sk-ant-oat01-flow-${RUN}`
    const claudeCard = memberPage.locator('[data-section="claude-token"]')
    await expect(claudeCard.locator('[data-fact="claude-token-state"]')).toContainText('Not set')
    await claudeCard.getByLabel('Personal Claude token', { exact: true }).fill(`${claudeSecret}\n`)
    await claudeCard.locator('[data-action="set-claude-token"]').click()
    await expect(claudeCard.locator('[data-fact="claude-token-state"]')).toContainText('Set on')
    await expect(claudeCard.getByLabel('New Personal Claude token', { exact: true })).toHaveValue('')
    expect(await memberPage.content(), 'the page never holds the Claude token').not.toContain(claudeSecret)
    await claudeCard.screenshot({ path: testInfo.outputPath('claude-token-set.png') })

    rails(`${membership}.update!(dev_environment_sign_in_off_at: nil)`)
    expect(rails(`${defaultJobStepForMember}; print ${signIns}.count`), 'the default turns the sign-in on for the member').toMatch(/^(true|false)1$/)
    await memberPage.reload()
    const signInCard = memberPage.locator('[data-section="dev-environment-sign-in"]')
    await expect(signInCard.locator('[data-fact="dev-environment-sign-in-state"]')).toContainText('On since')
    await signInCard.screenshot({ path: testInfo.outputPath('dev-environment-sign-in-on.png') })
    const signInScopes = JSON.parse(rails(`
      print ${signIns}.map(&:scopes).to_json
    `))
    expect(signInScopes).toEqual([['sessions:write', 'mcp', 'tokens:create']])
    const pushesBefore = await memberPushes()

    const started = await tool('start_run', { project: PROJECT, kind: 'environment', machine_kind: 'local' })
    runId = started.id
    expect([started.state, started.run_kind, started.machine_kind]).toEqual(['queued', 'environment', 'dev-local'])
    expect(started.kind, 'start_run calls the Run\'s kind run_kind, as get_run does').toBeUndefined()
    expect(started.reason).toContain('queued to start in a terminal for')

    await expect(async () => expect((await tool('get_run', { run: runId })).ready).toBe(true),
      `get_run says that the dev environment's shell is ready\n${flowstackLog()}`).toPass({ timeout: 90_000 })
    const got = await tool('get_run', { run: runId })
    expect(Object.keys(got).slice(0, 6)).toEqual(['attach', 'shell', 'root_shell', 'herdr_via', 'ready', 'start_steps'])
    const vm = `env-member-${runId.toLowerCase()}`
    expect([got.run.run_kind, got.run.machine_kind, got.run.vm]).toEqual(['environment', 'dev-local', vm])
    expect(got.attach).toMatch(/ hc attach shell$/)
    expect(got.shell).toMatch(/ -t sudo -n -iu \S+$/)
    expect(got.root_shell).toMatch(/ -t sudo -n -i$/)
    expect(got.herdr_via).toMatch(/ -T sudo -n -u \S+ -H hc connect #$/)

    const shell = solidtrace(member(), ['env', 'shell', '--dispatcher', stack().dispatcher_url, runId])
    expect(shell.code, shell.out + shell.err).toBe(0)
    expect(shell.out).toBe(`The shell is ready.\nOpen the shell with:\n  ${got.shell}\n`)

    const herdrDir = join(work, 'herdr')
    mkdirSync(herdrDir, { recursive: true })
    writeFileSync(join(herdrDir, 'hc'), '#!/bin/sh\nprintf "%s\\n" "$*" >> "$HOME/calls"\n' +
      '[ "$1 $2" = "machine ls" ] && echo \'{"machines":[]}\'\nexit 0\n', { mode: 0o755 })
    const herdrEnv = { ...member().env, HOME: herdrDir, PATH: herdrDir }
    const herdrRun = (args: string[]) => {
      const r = spawnSync(flow.cli, ['env', 'herdr', '--dispatcher', stack().dispatcher_url, ...args, runId], { env: herdrEnv, timeout: 60_000 })
      return { code: r.status, out: r.stdout.toString(), err: r.stderr.toString() }
    }
    const added = herdrRun([])
    expect(added.code, added.out + added.err).toBe(0)
    expect(added.out).toContain(`Added the Herdr machine ${vm} for dev environment ${runId}.\n` +
      `Started claude in the checkout, in the Herdr machine ${vm} (terminal ${vm}/claude).\n`)
    expect(readFileSync(join(herdrDir, 'calls'), 'utf8'), 'with no gcloud on PATH, the via is the Dispatcher\'s').toBe(
      `machine ls --json\nmachine add --name ${vm} --via ${got.herdr_via}\nrun --on ${vm} --name claude --no-parent --bg bash -lic claude\n`)
    expect(got.start_steps.map((s: { name: string }) => s.name)).toEqual(['queued', 'VM ready', 'cloned', 'setup returned', 'shell ready'])

    const listed = await tool('list_runs', {})
    const columns: string[] = listed.runs.columns.map((c: { name: string }) => c.name)
    const row = listed.runs.rows.find((r: unknown[]) => r[columns.indexOf('id')] === runId)
    expect(['run_kind', 'machine_kind', 'vm'].map(name => row[columns.indexOf(name)])).toEqual(['environment', 'dev-local', vm])

    await memberPage.goto(`/${ORG}/runs`)
    await expect(memberPage.locator(`tr[data-run="${runId}"] [data-run-kind="environment"]`)).toContainText('Dev environment')
    await expect(memberPage.locator(`tr[data-run="${runId}"]`)).toContainText('dev-local')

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

    const terminals = (await control('GET', '/terminals')).terminals.length
    await control('POST', `/terminals/${terminals}/type`, {
      shell: true, want: `by-${memberName}-${MEMBER.email}`,
      line: 'echo mine > flow.txt && git add flow.txt && git commit -q -m Mine && git log -1 --format=by-%an-%ae && echo more > more.txt',
    })
    await control('POST', `/terminals/${terminals}/type`, {
      shell: true, want: `claude-${claudeSecret}.`,
      line: 'bash -lic \'echo "claude-${CLAUDE_CODE_OAUTH_TOKEN:-none}."\' 2>/dev/null',
    })
    const check = join(work, 'sign-in-check.sh')
    writeFileSync(check, [
      'f="$SOLIDTRACE_TOKEN_FILE"',
      'token=$(python3 -c \'import json,sys;print(json.load(open(sys.argv[1]))["token"])\' "$f")',
      'mcp=$(python3 -c \'import json,sys;print(json.load(open(sys.argv[1]))["mcp_url"])\' "$f")',
      '"$1" capture status | grep "Sign-in"',
      'curl -s "$mcp" -H "Authorization: Bearer $token" -H "Accept: application/json, text/event-stream" ' +
        '-H "Content-Type: application/json" ' +
        '-d \'{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"whoami","arguments":{}}}\' ' +
        '| grep -o "$2" | head -1 | sed "s/^/mcp-as-/"',
      'top="$(git rev-parse --show-toplevel)"',
      'helper=$(python3 -c \'import json,os,sys; p=json.load(open(os.environ["CLAUDE_CONFIG_DIR"]+"/.claude.json"))["projects"][sys.argv[1]]; ' +
        's=p["mcpServers"]["solidtrace"]; ' +
        'local=os.path.join(sys.argv[1], ".claude", "settings.local.json"); ' +
        'moved=json.load(open(local)).get("disabledMcpjsonServers", []) if os.path.exists(local) else []; ' +
        'print(s["headersHelper"] if "Authorization" not in s.get("headers", {}) and "solidtrace" in p.get("disabledMcpjsonServers", []) + moved else "")\' "$top")',
      'sh -c "$helper" | grep -o "Bearer $token" | sed "s/^Bearer .*/mcp-helper-ok/"',
      'grep -c "$token" "$CLAUDE_CONFIG_DIR/.claude.json" | sed "s/^/token-in-claude-json-/"',
      'echo "sign-in-$((1+4))"',
    ].join('\n') + '\n')
    const signedIn = await control('POST', `/terminals/${terminals}/type`, {
      shell: true, want: 'sign-in-5', line: `bash -lc 'sh ${check} ${flow.cli} ${MEMBER.email}' 2>/dev/null`,
    })
    expect(signedIn.screen).toContain(`as ${MEMBER.email}, in the Organization`)
    expect(signedIn.screen).toMatch(/✓ Sign-in/)
    expect(signedIn.screen).toContain(`mcp-as-${MEMBER.email}`)
    expect(signedIn.screen).toContain('mcp-helper-ok')
    expect(signedIn.screen).toContain('token-in-claude-json-0')
    const children = JSON.parse(rails(`
      print ${signIns}.sole.children.map(&:scopes).to_json
    `))
    expect(children).toEqual([['sessions:write', 'mcp']])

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
    await expect.poll(() => rails(`
      print ${signIns}.sole.children.count
    `), { message: 'the Dispatcher revokes the dev environment token at the end', timeout: 30_000 }).toBe('0')

    expect(await memberPushes(), 'pushes with the member\'s token').toBeGreaterThan(pushesBefore)
    const wip = await control('GET', `/commits?repo=${repo}&ref=refs/agent-wip/${runId}`)
    expect(wip.authors).toEqual([`${memberName} <${MEMBER.email}>`, `${memberName} <${MEMBER.email}>`])

    await memberPage.goto(`/${ORG}/settings/user`)
    memberPage.once('dialog', dialog => dialog.accept())
    await card.locator('[data-action="clear-forge-token"]').click()
    await expect(card.locator('[data-fact="forge-token-state"]')).toContainText('Not set')
    await expect(card.locator('[data-action="clear-forge-token"]')).toHaveCount(0)
    memberPage.once('dialog', dialog => dialog.accept())
    await claudeCard.locator('[data-action="clear-claude-token"]').click()
    await expect(claudeCard.locator('[data-fact="claude-token-state"]')).toContainText('Not set')
    await expect(claudeCard.locator('[data-action="clear-claude-token"]')).toHaveCount(0)
    memberPage.once('dialog', dialog => dialog.accept())
    await signInCard.locator('[data-action="dev-environment-sign-in"]').click()
    await expect(signInCard.locator('[data-fact="dev-environment-sign-in-state"]')).toContainText('Off')
    expect(rails(`${defaultJobStepForMember}; print ${signIns}.size`), 'the default keeps the off choice').toBe('false0')
  } finally {
    if (runId) solidtrace(member(), ['stop', '--dispatcher', stack().dispatcher_url, runId])
    rails(`
      ApiToken.where(name: ${JSON.stringify(tokenName)}).delete_all
      begin
        DevEnvironmentSignIn.new(user: User.find_by!(email: ${JSON.stringify(MEMBER.email)}),
                                 organization: Organization.find_by!(slug: ${JSON.stringify(ORG)})).turn_off
      rescue Dispatcher::Refused, Dispatcher::Unavailable => e
        warn "the Dispatcher did not clear its copy of the sign-in token: #{e.message}"
      end
    `)
  }

  await memberPage.context().close()
  expect(errors).toEqual([])
})

test('the Dispatcher gives the next dev environment of a branch the data disk record of the last one, and its new workspace restores the save; --fresh gets a new disk record and no restore', async ({ browser }) => {
  test.setTimeout(240_000)
  const memberPage = await signedInPage(browser, MEMBER)
  const errors = watchErrors(memberPage)
  const started: string[] = []
  const noHerdr = join(work, 'no-herdr')
  mkdirSync(noHerdr, { recursive: true })
  const start = (...args: string[]) => {
    const got = solidtrace({ ...member(), env: { ...member().env, PATH: noHerdr } },
      ['env', 'start', '--dispatcher', stack().dispatcher_url, '--project', PROJECT, '--region', 'local', ...args])
    expect(got.code, got.out + got.err).toBe(0)
    const id = got.out.match(/^Dev environment (\S+) is ready on /m)![1]
    started.push(id)
    return id
  }
  const typeInShell = async (line: string, want: string): Promise<string> => {
    const n = (await control('GET', '/terminals')).terminals.length
    return (await control('POST', `/terminals/${n}/type`, { shell: true, line, want })).screen
  }
  const disk = (id: string) => `data-${id.toLowerCase().replace(/[^a-z0-9]/g, '-')}`
  const dataDisk = memberPage.locator('[data-environment="data-disk"]')
  const stop = async (id: string) => {
    const stopped = solidtrace(member(), ['stop', '--dispatcher', stack().dispatcher_url, id])
    expect(stopped.code, stopped.out + stopped.err).toBe(0)
    await expect(async () => {
      await memberPage.goto(`/${ORG}/runs/${id}`)
      await expect(memberPage.locator('[data-section="events"] [data-event="execution_ended"]')).toHaveCount(1, { timeout: 1_000 })
      await expect(dataDisk.locator('[data-data-disk-state]')).toContainText('free until', { timeout: 1_000 })
    }).toPass({ timeout: 60_000, intervals: [1_000, 2_000] })
  }
  const showsDisk = async (id: string, name: string, origin: string) => {
    await memberPage.goto(`/${ORG}/runs/${id}`)
    await expect(dataDisk.locator(`[data-data-disk="${name}"]`)).toBeVisible()
    await expect(dataDisk.locator('[data-data-disk-origin]')).toContainText(origin)
    await expect(dataDisk.locator('[data-data-disk-state]')).toHaveText('a VM has it')
    await expect(dataDisk.locator('[data-data-disk-notes]')).toContainText('The checkout, the home and the Docker data stay on it.')
  }

  try {
    const forgeToken = `ATATT-restore-${RUN}`
    await control('POST', '/person-tokens', { token: forgeToken, person: MEMBER.email })
    await memberPage.goto(`/${ORG}/settings/user`)
    const card = memberPage.locator('[data-section="forge-token"]')
    await card.getByRole('textbox', { name: /Personal Bitbucket token/ }).fill(forgeToken)
    await card.locator('[data-action="set-forge-token"]').click()
    await expect(card.locator('[data-fact="forge-token-state"]')).toContainText('Set on')
    // A dev environment start needs both Personal tokens.
    const claudeCard = memberPage.locator('[data-section="claude-token"]')
    await claudeCard.getByLabel('Personal Claude token', { exact: true }).fill(`sk-ant-oat01-restore-${RUN}`)
    await claudeCard.locator('[data-action="set-claude-token"]').click()
    await expect(claudeCard.locator('[data-fact="claude-token-state"]')).toContainText('Set on')

    const first = start('--fresh')
    await showsDisk(first, disk(first), 'new: this Run made it')
    await typeInShell(`echo work-${RUN} > restore.txt && echo saved-$((1+1))`, 'saved-2')
    await stop(first)

    const second = start()
    const screen = await typeInShell('cat restore.txt && echo read-$((1+2))', 'read-3')
    expect(screen).toContain(`SolidTrace: restored the work that was not committed from ${first} (`)
    expect(screen).toContain(`work-${RUN}\nread-3`)
    await showsDisk(second, disk(first), `reused: made by Run ${first}`)
    await stop(second)

    const fresh = start('--fresh')
    const clean = await typeInShell('test -e restore.txt || echo clean-$((1+3))', 'clean-4')
    expect(clean).not.toContain('SolidTrace: restored')
    await showsDisk(fresh, disk(fresh), 'new: this Run made it')
  } finally {
    for (const id of started) solidtrace(member(), ['stop', '--dispatcher', stack().dispatcher_url, id])
  }

  await memberPage.context().close()
  expect(errors).toEqual([])
})

test('an Admin turns the task list off; the system prompt of a Run that starts after the save has no instruction', async ({ page }) => {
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
      JSON.stringify({ fake: 'run', args: ['sh', '-c', `cat /proc/$PPID/cmdline > ${kept}.args && cp -R "$CLAUDE_CONFIG_DIR/projects/$CLAUDE_CODE_PROJECT_DIR_NAME" ${kept}`] }),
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
    expect(transcript).toContain(`Fix the labels ${RUN}`)
    expect(transcript).not.toContain('You work in a SolidTrace factory Run.')
    const args = readFileSync(`${kept}.args`, 'utf8').split('\0')
    const note = args[args.indexOf('--append-system-prompt') + 1]
    expect(note).toContain('You work in a SolidTrace factory Run.')
    expect(note).not.toContain('Keep a task list')
  } finally {
    solidtrace(member(), ['stop', '--dispatcher', stack().dispatcher_url, runId])
  }
  expect(errors).toEqual([])
})

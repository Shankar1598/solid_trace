import { test, expect } from '@playwright/test'
import { execFileSync } from 'node:child_process'
import { randomUUID } from 'node:crypto'
import { mkdirSync } from 'node:fs'
import { join } from 'node:path'
import { ORG, PROJECT } from '../support/data'
import { shortSession, writeSession, type FixtureSession } from '../support/agentTranscripts'
import { watchErrors } from '../support/screens'
import { factoryFlow } from '../support/factoryFlow'

// Coding agents › Fleet, with the real Dispatcher, wrapper and capture (see
// factoryFlow.ts): a Run that waits on a person, a Run that works, and a
// local Agent session each have a row with the current step, the local one
// has its Agent tasks too, and the rows change after a new upload with no
// page reload.

const ENTRY = 'flows.example/flowteam/*'
const flow = factoryFlow('fleet', ENTRY)
const RUN = flow.run
const { solidtrace, signIn, control } = flow
/** The Runs that the test started, which it ends also when it fails. */
const started: string[] = []
const claude = join(flow.work, 'claude')

const json = JSON.stringify
const init = json({ type: 'system', subtype: 'init', session_id: '', uuid: '', cwd: '', permissionMode: '', model: 'claude-haiku-5-5', tools: ['Bash', 'Read'] })
const reply = (text: string) => json({
  type: 'assistant', session_id: '', uuid: '', parent_tool_use_id: null,
  message: { id: `msg_${randomUUID()}`, type: 'message', role: 'assistant', model: 'claude-haiku-5-5', stop_reason: 'end_turn', content: [{ type: 'text', text }] },
})

test.beforeAll(async ({ baseURL }) => {
  test.setTimeout(420_000)
  await flow.start(baseURL!)
})

test.afterEach(() => {
  for (const run of started) {
    const r = solidtrace(flow.machine('admin'), ['stop', '--dispatcher', flow.stack().dispatcher_url, run])
    expect.soft(r.code, r.out + r.err + flow.log()).toBe(0)
  }
})

test.afterAll(async () => {
  await flow.stop()
})

test('the Fleet page shows each Run and local Agent session with its current step and its Agent tasks, and its rows change with no reload', async ({ page, baseURL }, testInfo) => {
  test.setTimeout(300_000)
  const errors = watchErrors(page)
  const admin = flow.machine('admin')
  await page.goto(`/${ORG}/fleet`)
  await signIn(page, admin, new URL(baseURL!).origin)

  const dispatcher = ['--dispatcher', flow.stack().dispatcher_url]
  let r = solidtrace(admin, ['connections', 'set', 'forge', '--kind', 'bitbucket', ...dispatcher], flow.stack().forge_token)
  expect(r.code, r.out + r.err).toBe(0)
  r = solidtrace(admin, ['projects', 'set', PROJECT, '--repository', `bitbucket.org/example/${PROJECT}`, '--connection', 'forge', ...dispatcher])
  expect(r.code, r.out + r.err).toBe(0)
  const start = async (prompt: string, lines: string[]) => {
    await control('POST', '/agent', { lines })
    const r = solidtrace(admin, ['start', '--project', PROJECT, ...dispatcher, prompt])
    expect(r.code, r.out + r.err + flow.log()).toBe(0)
    const id = r.out.match(/^Run (\S+) is queued\.$/m)![1]
    started.push(id)
    return id
  }

  // The first Run asks a person; the second one works until it is stopped.
  const waiting = await start(`Show the price in the cart ${RUN}`, [
    json({ fake: 'await_message' }), init, reply('The cart can show a price in two ways.'),
    json({ fake: 'run', args: ['solidtrace', 'report', '--outcome', 'needs-a-person', '--summary', 'Two ways fit.',
      '--question', 'Must the price use <b>the buyer\'s</b> currency?'] }),
    reply('I wait for your answer.'),
    json({ type: 'result', subtype: 'success', is_error: false, num_turns: 1, result: 'Done.', stop_reason: 'end_turn', session_id: '', uuid: '', total_cost_usd: 0 }),
    json({ fake: 'await_message' }),
  ])
  const table = page.getByRole('table', { name: 'Fleet' })
  const row = (id: string) => table.locator(`tr[data-run="${id}"], tr[data-session="${id}"]`)
  await page.goto(`/${ORG}/fleet`)
  const group = (name: string) => table.locator(`tbody[data-group="${name}"]`)
  await expect(group('needs_you').locator(`tr[data-run="${waiting}"]`)).toBeVisible({ timeout: 90_000 })
  const working = await start(`Move the order history ${RUN}`, [
    json({ fake: 'await_message' }), init, reply('I start the move of the order history.'), json({ fake: 'busy', ms: 1000, eof_code: 0 }),
  ])

  // A local Agent session, captured as the plugin's hook runs it.
  const cwd = join(flow.work, 'app')
  mkdirSync(cwd, { recursive: true })
  const git = (...args: string[]) => execFileSync('git', args, { cwd, stdio: 'pipe', env: { ...process.env, GIT_CONFIG_GLOBAL: '/dev/null' } })
  git('init', '-q', '-b', 'main')
  git('remote', 'add', 'origin', `git@flows.example:flowteam/app-${RUN}.git`)
  const capture = (session: FixtureSession) => {
    const transcript = writeSession(join(claude, 'projects', cwd.replace(/[^A-Za-z0-9]/g, '-')), session)
    execFileSync(flow.cli, ['capture'], {
      input: json({ session_id: session.id, transcript_path: transcript, cwd, hook_event_name: 'Stop' }),
      env: { ...admin.env, CLAUDE_CONFIG_DIR: claude }, cwd, stdio: 'pipe', timeout: 60_000,
    })
  }
  const local = shortSession(cwd, 'Fix the tax rates.', { input: 1, output: 1, cacheRead: 1, cacheWrite: 1 }, new Date(Date.now() - 60_000))
  capture(local)

  // Each row comes with no reload: the Runs', then the local session's.
  await page.evaluate(() => { document.body.dataset.sameDocument = 'yes' })
  await expect(row(working)).toContainText('I start the move of the order history.', { timeout: 90_000 })
  await expect(group('working').locator(`tr[data-run="${working}"]`)).toBeVisible()
  await expect(row(local.id)).toContainText('Done.', { timeout: 60_000 })
  // The title says the person's message, so it is not shown a second time.
  await expect(row(local.id)).toContainText('Fix the tax rates.')
  await expect(row(local.id).locator('[data-text="person-message"]')).toHaveCount(0)
  await expect(row(local.id)).toContainText('Admin User')
  // The Run that waits is first, with its question as plain text.
  const question = row(waiting).locator('[data-text="question"]')
  await expect(question).toContainText('Must the price use <b>the buyer\'s</b> currency?')
  await expect(question.locator('b')).toHaveCount(0)
  expect(await table.locator('tr[data-run], tr[data-session]').first().getAttribute('data-run')).toBe(waiting)
  await expect(page.locator('[data-summary]')).toContainText('1 needs you')
  await page.screenshot({ path: testInfo.outputPath('fleet.png'), animations: 'disabled' })

  // A new upload of the local Agent session changes its row.
  const file = `${local.id}.jsonl`
  const lines = local.files[file].trimEnd().split('\n')
  const last = JSON.parse(lines.at(-1)!)
  // Claude Code writes each block of a reply on its own line.
  const block = (content: object) => json({
    ...last, uuid: randomUUID(), parentUuid: last.uuid, timestamp: new Date().toISOString(),
    message: { ...last.message, id: `msg_${randomUUID()}`, content: [content] },
  })
  lines.push(block({ type: 'text', text: 'I read the tax table.' }),
    block({ type: 'tool_use', id: 'toolu_fleet', name: 'Bash', input: { command: 'bin/test', description: 'Run <i>the tax tests</i>' } }))
  capture({ id: local.id, files: { [file]: lines.join('\n') + '\n' } })
  const taskList = row(local.id).locator('[data-text="task-list"]')
  await expect(taskList).toHaveCount(0)
  const call = row(local.id).locator('[data-text="tool-call"]')
  await expect(call).toContainText('Run <i>the tax tests</i>', { timeout: 60_000 })
  await expect(call.locator('i')).toHaveCount(0)

  // The agent keeps Agent tasks, and each upload of them changes the row.
  const task = (...args: string[]) => {
    const r = solidtrace({ ...admin, env: { ...admin.env, CLAUDE_CONFIG_DIR: claude } }, ['task', ...args, '--session', local.id])
    expect(r.code, r.out + r.err).toBe(0)
  }
  const upload = () => capture({ id: local.id, files: { [file]: lines.join('\n') + '\n' } })
  task('add', 'Read the tax table', '--start')
  task('add', 'Fix <b>the parse test</b>')
  task('add', 'Write the tests')
  upload()
  await expect(taskList).toContainText("Agent's list: 0 of 3 done", { timeout: 60_000 })
  await expect(taskList).toContainText('Read the tax table')
  await expect(taskList).toContainText('for a few seconds')
  task('done', 't1')
  task('start', 't2')
  task('drop', 't3')
  upload()
  await expect(taskList).toContainText("Agent's list: 1 of 2 done", { timeout: 60_000 })
  await expect(taskList).toContainText('Fix <b>the parse test</b>')
  await expect(taskList.locator('b')).toHaveCount(0)
  await expect(call).toBeVisible()
  expect(await page.evaluate(() => document.body.dataset.sameDocument)).toBe('yes')

  await page.setViewportSize({ width: 390, height: 844 })
  await page.screenshot({ path: testInfo.outputPath('fleet-phone.png'), animations: 'disabled' })
  await page.setViewportSize({ width: 1440, height: 900 })
  await page.screenshot({ path: testInfo.outputPath('fleet-after-upload.png'), animations: 'disabled' })

  expect(errors).toEqual([])
})

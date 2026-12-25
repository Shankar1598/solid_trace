import { test, expect, type Page } from '@playwright/test'
import { existsSync, readFileSync } from 'node:fs'
import { join } from 'node:path'
import { ORG, PROJECT } from '../support/data'
import { factoryFlow } from '../support/factoryFlow'
import { watchErrors } from '../support/screens'

const ENTRY = 'flows.example/flowteam/*'
const flow = factoryFlow('run-board', ENTRY)
const REPOSITORY = `bitbucket.org/example/${PROJECT}`
const T1_TEST = 'echo T1 passes'

const { solidtrace, signIn, control } = flow
const admin = () => flow.machine('admin')
const stack = () => flow.stack()

const line = (o: unknown) => JSON.stringify(o)
const awaitMessage = line({ fake: 'await_message' })
const init = line({ type: 'system', subtype: 'init', session_id: '', uuid: '', cwd: '', permissionMode: '', model: 'claude-haiku-5-5', tools: ['Bash', 'Read'] })
const agent = (...args: string[]) => line({ fake: 'run', args: ['solidtrace', ...args] })
const sh = (command: string) => line({ fake: 'run', args: ['sh', '-c', command] })

test.describe.configure({ mode: 'serial' })

test.beforeAll(async ({ baseURL }) => {
  test.setTimeout(420_000)
  await flow.start(baseURL!)
})

test.afterAll(async () => {
  await flow.stop()
})

async function shot(page: Page, name: string) {
  await page.screenshot({ path: test.info().outputPath(`${name}.png`), animations: 'disabled', fullPage: true })
}

test('the Run page shows the Run stage and each Build ticket as a board that moves with no reload', async ({ page, baseURL }) => {
  test.setTimeout(300_000)
  const errors = watchErrors(page)
  const dispatcher = ['--dispatcher', stack().dispatcher_url]
  const status = (n: number) => join(flow.work, `status-${n}.txt`)
  await page.goto(`/${ORG}/runs`)
  await signIn(page, admin(), new URL(baseURL!).origin)
  let r = solidtrace(admin(), ['connections', 'set', 'forge', '--kind', 'bitbucket', ...dispatcher], stack().forge_token)
  expect(r.code, r.out + r.err).toBe(0)
  r = solidtrace(admin(), ['projects', 'set', PROJECT, '--repository', REPOSITORY, '--connection', 'forge', ...dispatcher])
  expect(r.code, r.out + r.err).toBe(0)

  await control('POST', '/agent', {
    lines: [
      awaitMessage, init,
      awaitMessage,
      agent('stage', 'design'),
      agent('ticket', 'T1', 'add', '--title', 'Dispatcher'),
      agent('ticket', 'T2', 'add', '--title', 'Console'),
      awaitMessage,
      agent('stage', 'build'),
      agent('ticket', 'T1', 'contract', '--test', T1_TEST),
      agent('ticket', 'T1', 'red'),
      awaitMessage,
      agent('ticket', 'T1', 'guard'),
      agent('ticket', 'T2', 'guard'),
      sh(`solidtrace status > ${status(3)}`),
      awaitMessage,
      sh('echo T1 > t1.txt && git add t1.txt && git commit -q -m "Add T1"'),
      agent('check', T1_TEST),
      agent('pr', '--title', 'Build T1', '--description', 'T1 is in verify. T2 is in contract.'),
      sh(`solidtrace status > ${status(4)}`),
      awaitMessage,
    ],
  })
  const started = solidtrace(admin(), ['start', '--project', PROJECT, ...dispatcher, `Build the board ${flow.run}`])
  expect(started.code, started.out + started.err + flow.log()).toBe(0)
  const runId = started.out.match(/^Run (\S+) is queued\.$/m)![1]
  const next = (text: string) => {
    const sent = solidtrace(admin(), ['message', ...dispatcher, runId, text])
    expect(sent.code, sent.out + sent.err + flow.log()).toBe(0)
  }

  await expect(async () => {
    await page.goto(`/${ORG}/runs/${runId}`)
    await expect(page.locator('[data-section="events"] [data-event="execution_started"]')).toHaveCount(1, { timeout: 1_000 })
  }).toPass({ timeout: 90_000, intervals: [1_000, 2_000] })
  const board = page.locator('[data-section="run-board"]')
  const strip = board.locator('[data-run-stage]')
  const column = (stage: string) => board.locator(`[data-stage-column="${stage}"]`)
  const card = (id: string) => board.locator(`[data-ticket="${id}"]`)
  const moves = { timeout: 15_000 }
  await expect(board, 'a Run with no tickets has no board').toHaveCount(0)
  await page.evaluate(() => { document.body.dataset.sameDocument = 'yes' })

  next('Register the tickets')
  await expect(column('contract').locator('[data-ticket]')).toHaveCount(2, moves)
  await expect(strip).toHaveAttribute('data-run-stage', 'design')
  await expect(card('T1')).toContainText('Dispatcher')
  await expect(card('T1')).toContainText('No check')
  await expect(board.locator('[data-stage-column]')).toHaveCount(8)
  await shot(page, 'board-design')

  next('The design is approved')
  await expect(column('build').locator('[data-ticket="T1"]')).toBeVisible(moves)
  await expect(strip).toHaveAttribute('data-run-stage', 'build')
  await expect(column('contract').locator('[data-ticket="T2"]')).toBeVisible()

  next('Build T1')
  await expect(column('verify').locator('[data-ticket="T1"]')).toBeVisible(moves)
  await expect(card('T2')).toContainText('T2: guard is not legal in contract', moves)
  await expect.poll(() => existsSync(status(3)), { message: 'the agent writes solidtrace status', timeout: 30_000 }).toBe(true)
  const third = readFileSync(status(3), 'utf8')
  expect(third).toMatch(/^Run stage: build$/m)
  expect(third).toMatch(/^T1\s+verify\s+Dispatcher$/m)
  expect(third).toMatch(/^T2\s+contract\s+Console$/m)
  await shot(page, 'board-build')

  next('Open the PR')
  await expect(strip).toHaveAttribute('data-run-stage', 'pr', moves)
  await expect(card('T1')).toContainText(/Pass at [0-9a-f]{7}/, moves)
  const head = (await card('T1').innerText()).match(/Pass at ([0-9a-f]{7})/)![1]
  const refusals = page.locator('[data-would-refuse]')
  await expect(refusals).toHaveCount(1, moves)
  await expect(refusals).toHaveText(`Would refuse the PR at ${head}: no Review record came with the call; Build tickets are not done or dropped: T1 (verify), T2 (contract)`)
  await expect.poll(() => existsSync(status(4)), { message: 'the agent writes solidtrace status', timeout: 30_000 }).toBe(true)
  const fourth = readFileSync(status(4), 'utf8')
  expect(fourth).toMatch(/^Run stage: pr$/m)
  expect(fourth).toMatch(/^T1\s+verify\s+Dispatcher$/m)
  expect(fourth).toMatch(/^T2\s+contract\s+Console$/m)
  await shot(page, 'board-pr')

  expect(await page.evaluate(() => document.body.dataset.sameDocument), 'the board moved with no reload').toBe('yes')
  r = solidtrace(admin(), ['stop', ...dispatcher, runId])
  expect(r.code, r.out + r.err).toBe(0)
  expect(errors).toEqual([])
})

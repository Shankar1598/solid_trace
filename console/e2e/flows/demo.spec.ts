import { test, expect, type Page } from '@playwright/test'
import { execFileSync, spawn, type ChildProcessWithoutNullStreams } from 'node:child_process'
import { existsSync, mkdirSync, rmSync, writeFileSync } from 'node:fs'
import { join, resolve } from 'node:path'
import { ORG, PROJECT } from '../support/data'
import { watchErrors } from '../support/screens'

const INGEST_URL = process.env.E2E_INGEST_URL ?? 'http://localhost:4000'

const consoleDir = resolve(__dirname, '../..')
const work = join(consoleDir, 'tmp', `e2e-demo-${Date.now().toString(36)}`)
const demoBin = join(work, 'factory-demo')

const rails = (code: string) => execFileSync('mise', ['exec', '--', 'bin/rails', 'runner', code], {
  cwd: consoleDir, stdio: 'pipe', timeout: 120_000,
}).toString().trim()

const demoSettings = (): { console_url: string; dispatcher_url: string; tokens: number } => JSON.parse(rails(`
  print({ console_url: InstanceSetting.current.console_url.to_s,
          dispatcher_url: Organization.find_by!(slug: ${JSON.stringify(ORG)}).dispatcher_url.to_s,
          tokens: ApiToken.where("name LIKE ?", "Factory demo:%").count }.to_json)
`))

type Demo = { process: ChildProcessWithoutNullStreams; out: () => string; exited: Promise<number | null> }

let origin = ''
let before: ReturnType<typeof demoSettings>
let demo: Demo | undefined

function startDemo(command: 'up' | 'down'): Demo {
  const child = spawn(demoBin, ['demo', command, '--console-dir', consoleDir, '--console-url', origin, '--ingest-url', INGEST_URL])
  let out = ''
  child.stdout.on('data', d => { out += d })
  child.stderr.on('data', d => { out += d })
  const exited = new Promise<number | null>(done => child.on('exit', code => done(code)))
  return { process: child, out: () => out, exited }
}

async function ready(d: Demo): Promise<string[]> {
  await expect.poll(() => d.out(), { message: () => `the demo is ready:\n${d.out()}`, timeout: 300_000, intervals: [500] })
    .toContain('The demo runs.')
  const runs = d.out().split('The Runs:\n')[1].split('\n\n')[0]
  const ids = [...runs.matchAll(/^ {2}(\S+) {2}\S.*$/gm)].map(m => m[1])
  expect(ids, d.out()).toHaveLength(6)
  return ids
}

test.describe.configure({ mode: 'serial' })

test.beforeAll(async ({ baseURL }) => {
  test.setTimeout(420_000)
  origin = new URL(baseURL!).origin
  before = demoSettings()
  rmSync(work, { recursive: true, force: true })
  mkdirSync(work, { recursive: true })
  execFileSync('mise', ['exec', '--', 'go', 'build', '-o', demoBin, './internal/flowstack'], {
    cwd: resolve(consoleDir, '../factory'), stdio: 'pipe', timeout: 240_000,
  })
})

test.afterAll(async () => {
  if (demo && demo.process.exitCode === null) {
    demo.process.kill('SIGTERM')
    await Promise.race([demo.exited, new Promise(done => setTimeout(done, 120_000))])
    demo.process.kill('SIGKILL')
  }
  if (existsSync(join(consoleDir, 'tmp', 'factory-demo.json'))) await startDemo('down').exited
  if (demo) writeFileSync(join(consoleDir, 'tmp', 'e2e-demo.log'), demo.out())
  rmSync(work, { recursive: true, force: true })
})

let runs: string[] = []
let sessionPath = ''

test('the demo starts six Runs; the Runs list and a Run page show them', async ({ page }) => {
  test.setTimeout(420_000)
  const errors = watchErrors(page)
  demo = startDemo('up')
  runs = await ready(demo)
  expect(demo.out()).toContain(`${origin}/${ORG}/runs?view=list`)
  expect(demo.out()).toContain(`/${ORG}/projects/${PROJECT}`)

  const states = ['Done', 'Done', 'Waiting on a person', 'Failed', 'Stopped', 'Running']
  await expect(async () => {
    await page.goto(`/${ORG}/runs?view=list`)
    for (const [i, id] of runs.entries()) {
      await expect(page.locator(`tr[data-run="${id}"]`)).toContainText(states[i], { timeout: 1_000 })
    }
  }).toPass({ timeout: 90_000, intervals: [1_000, 2_000] })
  await page.screenshot({ path: join(consoleDir, 'tmp', 'demo-runs.png') })

  await page.goto(`/${ORG}/runs/${runs[0]}`)
  await expect(page.getByRole('link', { name: /\/pulls?\/|pull-requests/ }).first()).toBeVisible()
  await expect(page.locator('[data-section="report"] [data-check]')).toHaveCount(2)
  await expect(page.locator('[data-section="report"] [data-flag="no-artifacts"]')).toHaveCount(0)
  await expect(page.getByRole('link', { name: 'artifacts/cart-total.txt' })).toBeVisible()
  await expect(page.locator('[data-section="events"] [data-event="pr_opened"]')).toHaveCount(1)
  await expect(page.locator('[data-section="executions"] [data-execution]')).toHaveCount(1)
  await expect(page.getByText('Closed', { exact: true }).first()).toBeVisible()
  await page.screenshot({ path: join(consoleDir, 'tmp', 'demo-run.png'), fullPage: true })
  const session = page.locator('dl a[href*="/agent_sessions/"]').first()
  await expect(session).toBeVisible()
  sessionPath = (await session.getAttribute('href'))!
  await session.click()
  await expect(page).toHaveURL(/\/agent_sessions\//)

  await page.goto(`/${ORG}/runs/${runs[1]}`)
  await expect(page.locator('[data-flag="no-artifacts"]')).toBeVisible()
  await page.goto(`/${ORG}/runs/${runs[2]}`)
  await expect(page.getByText('buyer', { exact: false }).first()).toBeVisible()
  expect(errors).toEqual([])
})

test('the long Run stops with the Stop button in Console', async ({ page }) => {
  test.setTimeout(120_000)
  const errors = watchErrors(page)
  await page.goto(`/${ORG}/runs/${runs[5]}`)
  page.once('dialog', dialog => dialog.accept())
  await page.locator('[data-action="stop-run"]').click()
  await expect(async () => {
    await page.reload()
    await expect(page.locator('[data-section="events"] [data-event="execution_ended"]')).toHaveCount(1, { timeout: 1_000 })
  }).toPass({ timeout: 60_000, intervals: [1_000, 2_000] })
  await expect(page.getByText('Stopped', { exact: true }).first()).toBeVisible()
  expect(errors).toEqual([])
})

async function expectNoRuns(page: Page, ids: string[]) {
  await page.goto(`/${ORG}/runs?view=list`)
  await expect(page.getByRole('heading', { name: 'Runs', exact: true })).toBeVisible()
  for (const id of ids) await expect(page.locator(`tr[data-run="${id}"]`)).toHaveCount(0)
}

function expectRunsGo(out: string) {
  expect(out).toMatch(/Runs (go|are gone)\b/)
  expect(out).toContain('Agent sessions stay in SolidTrace')
  expect(out).not.toContain('Runs and')
}

test('Ctrl-C puts back the settings, the Runs go and the Agent sessions stay; a second up shows only its new Runs; down stops it', async ({ page }) => {
  test.setTimeout(600_000)
  const first = demo!
  expect(demoSettings().dispatcher_url).not.toBe(before.dispatcher_url)
  expect(demoSettings().tokens).toBe(before.tokens + 2)
  first.process.kill('SIGINT')
  expect(await first.exited, first.out()).toBe(0)
  expectRunsGo(first.out())
  expect(demoSettings()).toEqual(before)

  await expectNoRuns(page, runs)
  expect((await page.goto(sessionPath))?.status(), sessionPath).toBe(200)

  demo = startDemo('up')
  const second = await ready(demo)
  expect(second.filter(id => runs.includes(id))).toEqual([])
  await expect(async () => {
    await page.goto(`/${ORG}/runs?view=list`)
    for (const id of second) await expect(page.locator(`tr[data-run="${id}"]`)).toBeVisible({ timeout: 1_000 })
  }).toPass({ timeout: 60_000, intervals: [1_000, 2_000] })
  await expectNoRuns(page, runs)

  const down = startDemo('down')
  expect(await down.exited, down.out()).toBe(0)
  expectRunsGo(down.out())
  expect(await demo.exited, demo.out()).toBe(0)
  expect(demoSettings()).toEqual(before)
  await expectNoRuns(page, second)
})

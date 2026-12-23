import { test, expect, type Page } from '@playwright/test'
import { execFileSync, spawn, type ChildProcessWithoutNullStreams } from 'node:child_process'
import { existsSync, mkdirSync, rmSync, writeFileSync } from 'node:fs'
import { homedir } from 'node:os'
import { join, resolve } from 'node:path'
import { ADMIN, ADMIN_STATE, ORG, PROJECT } from '../support/data'

const INGEST_URL = process.env.E2E_INGEST_URL ?? 'http://localhost:4000'
const OUT = process.env.UI_PASS_DIR ?? join(homedir(), '.cache/solid-trace/factory-demo/screens/ui-pass')
const consoleDir = resolve(__dirname, '../..')
const RUN = Date.now().toString(36)
const work = join(consoleDir, 'tmp', `e2e-ui-pass-${RUN}`)
const demoBin = join(work, 'factory-demo')

type Demo = { process: ChildProcessWithoutNullStreams; out: () => string; exited: Promise<number | null> }

function startDemo(command: 'up' | 'down', origin: string): Demo {
  const child = spawn(demoBin, ['demo', command, '--console-dir', consoleDir, '--console-url', origin, '--ingest-url', INGEST_URL])
  let out = ''
  child.stdout.on('data', d => { out += d })
  child.stderr.on('data', d => { out += d })
  const exited = new Promise<number | null>(done => child.on('exit', code => done(code)))
  return { process: child, out: () => out, exited }
}

const SIZES = [
  { name: 'desktop', viewport: { width: 1440, height: 900 } },
  { name: 'phone', viewport: { width: 390, height: 844 } },
]
const THEMES = ['light', 'dark'] as const

type Screen = { name: string; go: (page: Page) => Promise<void>; element?: string }

let origin = ''
let demo: Demo | undefined
let runs: string[] = []
const problems: string[] = []

test.describe.configure({ mode: 'serial' })

test.beforeAll(async ({ baseURL }) => {
  test.setTimeout(420_000)
  origin = new URL(baseURL!).origin
  rmSync(work, { recursive: true, force: true })
  mkdirSync(work, { recursive: true })
  mkdirSync(OUT, { recursive: true })
  execFileSync('mise', ['exec', '--', 'go', 'build', '-o', demoBin, './internal/flowstack'], {
    cwd: resolve(consoleDir, '../factory'), stdio: 'pipe', timeout: 240_000,
  })
})

test.afterAll(async () => {
  if (demo && demo.process.exitCode === null) {
    demo.process.kill('SIGINT')
    await Promise.race([demo.exited, new Promise(done => setTimeout(done, 120_000))])
    demo.process.kill('SIGKILL')
  }
  if (existsSync(join(consoleDir, 'tmp', 'factory-demo.json'))) await startDemo('down', origin).exited
  rmSync(work, { recursive: true, force: true })
  mkdirSync(OUT, { recursive: true })
  writeFileSync(join(OUT, 'problems.txt'), problems.join('\n') + '\n')
})

test('the demo is up', async () => {
  test.setTimeout(420_000)
  demo = startDemo('up', origin)
  await expect.poll(() => demo!.out(), { message: () => `the demo is ready:\n${demo!.out()}`, timeout: 300_000, intervals: [500] })
    .toContain('The demo runs.')
  const list = demo.out().split('The Runs:\n')[1].split('\n\n')[0]
  runs = [...list.matchAll(/^ {2}(\S+) {2}\S.*$/gm)].map(m => m[1])
  expect(runs, demo.out()).toHaveLength(6)
})

test('every factory page at both sizes and themes', async ({ browser, baseURL }) => {
  test.setTimeout(900_000)
  const login = await browser.newContext({ baseURL })
  const lp = await login.newPage()
  await lp.goto('/login')
  await lp.fill('input[type=email]', ADMIN.email)
  await lp.fill('input[type=password]', ADMIN.password)
  await lp.click('button[type=submit]')
  await lp.waitForURL(u => !u.pathname.startsWith('/login'), { timeout: 30_000 })
  const state = await login.storageState()
  await login.close()

  const run = (id: string) => `/${ORG}/runs/${id}`
  const screens: Screen[] = [
    { name: 'runs-list', go: async p => { await p.goto(`/${ORG}/runs?view=list`); await expect(p.locator('tr[data-run]').first()).toBeVisible() } },
    { name: 'run-done', go: async p => { await p.goto(run(runs[0])); await expect(p.locator('[data-section="report"]')).toBeVisible() } },
    { name: 'run-done-no-artifacts', go: async p => { await p.goto(run(runs[1])); await expect(p.locator('[data-flag="no-artifacts"]')).toBeVisible() } },
    { name: 'run-waiting', go: async p => { await p.goto(run(runs[2])); await expect(p.locator('[data-section="events"]')).toBeVisible() } },
    { name: 'run-failed', go: async p => { await p.goto(run(runs[3])); await expect(p.locator('[data-section="events"]')).toBeVisible() } },
    {
      name: 'project-factory-section', element: '[data-section="factory"]',
      go: async p => {
        await p.goto(`/${ORG}/projects/${PROJECT}`)
        await expect(p.locator('[data-section="factory"] #factory-repository')).toBeVisible()
      },
    },
    { name: 'settings-instance', go: async p => { await p.goto(`/${ORG}/settings/instance`) } },
    { name: 'settings-agent-sessions', go: async p => { await p.goto(`/${ORG}/settings/agent_sessions`) } },
    { name: 'settings-capture-setup', go: async p => { await p.goto(`/${ORG}/settings/agent_sessions/setup`) } },
    { name: 'agent-sessions-list', go: async p => { await p.goto(`/${ORG}/agent_sessions`) } },
    {
      name: 'agent-session',
      go: async p => {
        await p.goto(run(runs[0]))
        const href = await p.locator('a[href*="/agent_sessions/"]').first().getAttribute('href')
        await p.goto(href!)
      },
    },
    {
      name: 'factory-dashboard',
      go: async p => {
        await p.goto(`/${ORG}/dashboards`)
        await p.getByRole('link', { name: 'Factory', exact: true }).first().click()
        await expect(p.getByRole('heading', { name: 'Factory', exact: true })).toBeVisible()
        for (let i = 0; i < 6; i++) {
          for (let j = 0; j < 30; j++) {
            if (await p.getByRole('status', { name: "Running the chart's Query" }).count() === 0) break
            await p.waitForTimeout(1000)
          }
          if (await p.getByText('Console is busy running other charts').count() === 0) break
          await p.getByRole('button', { name: 'Refresh', exact: true }).click()
          await p.waitForTimeout(1500)
        }
      },
    },
    { name: 'api-tokens', go: async p => { await p.goto(`/${ORG}/settings/api_tokens`) } },
  ]

  for (const size of SIZES) {
    for (const theme of THEMES) {
      const ctx = await browser.newContext({ baseURL, viewport: size.viewport, colorScheme: theme, storageState: state })
      await ctx.addInitScript(t => { try { localStorage.setItem('theme', t) } catch { /* private mode */ } }, theme)
      for (const s of screens) {
        const where = `${s.name} ${size.name}-${theme}`
        const page = await ctx.newPage()
        const errors: string[] = []
        page.on('pageerror', e => errors.push(`pageerror: ${e.message}`))
        page.on('console', m => {
          if (m.type() === 'error' && !/status of 503/.test(m.text())) errors.push(`console: ${m.text()}`)
        })
        try {
          await s.go(page)
          await page.waitForLoadState('networkidle', { timeout: 20_000 }).catch(() => {})
          await page.waitForTimeout(600)
          const extra = await page.evaluate(() => {
            let most = 0
            for (const el of document.querySelectorAll('*')) {
              const st = getComputedStyle(el)
              if ((st.overflowY === 'auto' || st.overflowY === 'scroll') && el.scrollHeight > el.clientHeight + 1) most = Math.max(most, el.scrollHeight - el.clientHeight)
            }
            return most
          })
          if (extra > 0) {
            await page.setViewportSize({ width: size.viewport.width, height: Math.min(size.viewport.height + extra, 12000) })
            await page.waitForTimeout(500)
          }
          const file = join(OUT, `${s.name}--${size.name}-${theme}.png`)
          await page.screenshot({ path: file, animations: 'disabled' })
          if (s.element) await page.locator(s.element).screenshot({ path: join(OUT, `${s.name}-only--${size.name}-${theme}.png`), animations: 'disabled' })

          const found = await page.evaluate(() => {
            const out: string[] = []
            const across = document.documentElement.scrollWidth - document.documentElement.clientWidth
            if (across > 1) out.push(`the page overflows across by ${across}px`)
            for (const el of document.querySelectorAll('*')) {
              const st = getComputedStyle(el)
              if ((st.overflowX === 'auto' || st.overflowX === 'scroll') && el.scrollWidth > el.clientWidth + 1 && el.clientWidth > 0) {
                const name = el.tagName.toLowerCase() + (el.className && typeof el.className === 'string' ? '.' + el.className.split(' ').slice(0, 3).join('.') : '')
                out.push(`${name} scrolls inside by ${el.scrollWidth - el.clientWidth}px`)
              }
            }
            const text = document.body.innerText
            for (const raw of [/\bundefined\b/, /\bnull\b/, /\bNone\b/, /\[object /, /\bNaN\b/]) {
              const m = text.match(raw)
              if (m) out.push(`the text has "${m[0]}"`)
            }
            return out
          })
          for (const f of found) problems.push(`${where}: ${f}`)
        } catch (e) {
          problems.push(`${where}: ${(e as Error).message.split('\n')[0]}`)
        }
        for (const e of errors) problems.push(`${where}: ${e}`)
        await page.close()
      }
      await ctx.close()
    }
  }
})

for (const width of [1280, 1440, 390]) {
  test(`the confirm checkbox of the captured repositories works at ${width} px`, async ({ browser, baseURL }) => {
    const ctx = await browser.newContext({ baseURL, viewport: { width, height: 800 }, storageState: join(consoleDir, ADMIN_STATE) })
    const page = await ctx.newPage()
    await page.goto(`/${ORG}/settings/agent_sessions`)
    const entries = page.locator('#captured_repositories')
    await entries.fill(`${await entries.inputValue()}\nflows.example/ui-pass-${RUN}/*`)
    const box = page.locator('#confirmed')
    await expect(box).toBeVisible()
    await box.scrollIntoViewIfNeeded()
    mkdirSync(OUT, { recursive: true })
    await page.screenshot({ path: join(OUT, `settings-agent-sessions-confirm--${width}.png`), animations: 'disabled' })
    await expect(box).toHaveAttribute('role', 'checkbox')
    const covered = await box.evaluate(el => {
      const r = el.getBoundingClientRect()
      const at = document.elementFromPoint(r.x + r.width / 2, r.y + r.height / 2)
      return !at || !el.contains(at)
    })
    expect(covered, 'something covers the confirm checkbox').toBe(false)
    await box.click({ timeout: 5_000 })
    await expect(box).toBeChecked()
    await ctx.close()
  })
}

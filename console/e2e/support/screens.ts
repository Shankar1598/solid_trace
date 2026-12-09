import { expect, test, type Locator, type Page, type TestInfo } from '@playwright/test'
import { mkdirSync } from 'node:fs'
import { homedir } from 'node:os'
import { join } from 'node:path'

const root = process.env.SCREENS_DIR ?? join(homedir(), '.cache/solid-trace/screenshots')
const set = process.env.SCREENS_SET ?? 'current'

export async function useTheme(page: Page, info: TestInfo) {
  const scheme = info.project.use.colorScheme ?? 'dark'
  await page.addInitScript(theme => {
    try { localStorage.setItem('theme', theme) } catch { /* private mode */ }
  }, scheme)
}

// idle: false shoots without waiting for the network to settle, for a
// loading state whose requests a test holds open. The wait stops after 5 s,
// so one request that never ends does not use up the test's time.
export async function shoot(page: Page, name: string, opts: { fullPage?: boolean; idle?: boolean } = {}) {
  const info = test.info()
  const dir = join(root, set)
  mkdirSync(dir, { recursive: true })
  if (opts.idle ?? true) await page.waitForLoadState('networkidle', { timeout: 5_000 }).catch(() => {})
  await page.waitForTimeout(250)
  const path = join(dir, `${name}--${info.project.name.replace(/^screens-/, '')}.png`)
  await page.screenshot({ path, fullPage: opts.fullPage ?? false, animations: 'disabled' })
  return path
}

export function watchErrors(page: Page, expected: RegExp[] = []) {
  const errors: string[] = []
  page.on('pageerror', e => errors.push(`pageerror: ${e.message}`))
  page.on('console', m => {
    if (m.type() === 'error' && !expected.some(e => e.test(m.text()))) errors.push(`console: ${m.text()}`)
  })
  return errors
}

export const failedLoad = (status: number) => new RegExp(`^Failed to load resource: the server responded with a status of ${status}\\b`)

export async function expectFits(box: Locator) {
  const overflow = await box.evaluate(el => ({ down: el.scrollHeight - el.clientHeight, across: el.scrollWidth - el.clientWidth }))
  expect(overflow.down, 'content below the box').toBeLessThanOrEqual(1)
  expect(overflow.across, 'content beside the box').toBeLessThanOrEqual(1)
}

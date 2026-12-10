import { expect, type Locator, type Page } from '@playwright/test'
import { execFileSync } from 'node:child_process'
import { existsSync, mkdirSync, readdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import { homedir } from 'node:os'
import { join, resolve } from 'node:path'
import { logsPath, PROJECT } from './data'

export async function openLogs(page: Page, search = '?range=24h') {
  await page.goto(logsPath(search))
  await settled(page)
}

export function last24h(mode = 'builder'): string {
  const to = new Date(Math.floor(Date.now() / 60_000) * 60_000)
  const from = new Date(to.getTime() - 24 * 3600_000)
  return `?${new URLSearchParams({ from: from.toISOString(), to: to.toISOString(), mode })}`
}

export const DUMMY_LOGS = `['${PROJECT}']\n| where isnotnull(region)`

export function dummyLogs(mode = 'builder'): string {
  return `${last24h(mode)}&${new URLSearchParams({ q: DUMMY_LOGS })}`
}

export function timeRange(page: Page): Locator {
  return page.getByRole('button', { name: /^Time range: / })
}

export async function pickQuickRange(page: Page, label: string) {
  await timeRange(page).click()
  await page.getByRole('dialog').getByRole('button', { name: label, exact: true }).click()
}

export async function settled(page: Page) {
  await expect(page.getByRole('button', { name: 'Run', exact: true })).toBeVisible()
  await expect(page.getByText('Counting Logs…')).toHaveCount(0)
  await expect(page.getByText(/^Running the (Query|SQL)…$/)).toHaveCount(0)
  await expect(page.getByText('Reading the Query…')).toHaveCount(0)
}

export async function runBy(page: Page, trigger: () => Promise<unknown>) {
  const counted = page.waitForResponse(response => /\/logs\/histogram\?/.test(response.url()))
  await trigger()
  await counted
  await settled(page)
}

export function editorText(box: Locator): Promise<string> {
  return box.evaluate(el => [...el.querySelectorAll('.cm-line')]
    .map(line => (line.querySelector('.cm-placeholder') ? '' : line.textContent ?? ''))
    .join('\n'))
}

export async function expectEditorText(box: Locator, expected: string | RegExp) {
  const text = expect.poll(() => editorText(box))
  if (typeof expected === 'string') await text.toBe(expected)
  else await text.toMatch(expected)
}

export async function logCount(page: Page): Promise<number> {
  const line = summaryLine(page)
  await expect(line).toBeVisible()
  const text = (await line.innerText()).replace(/\s+/g, ' ')
  const match = /([\d,]+) Logs?\b/.exec(text)
  if (!match) throw new Error(`no Log count in the summary line: ${text}`)
  return Number(match[1].replace(/,/g, ''))
}

export function summaryLine(page: Page): Locator {
  return page.locator('[data-summary-line]')
}

export function streamRows(page: Page): Locator {
  return page.locator('[data-stream-header] + div > div')
}

export function builderRow(page: Page, label: string): Locator {
  return page.locator('div.relative.flex', { has: page.getByText(label, { exact: true }) }).first()
}

export async function addFilter(page: Page, field: string, op: string, value: string) {
  await page.getByRole('button', { name: 'Add a filter' }).click()
  await page.getByLabel('Filter on a Field…').fill(field)
  await page.getByRole('option', { name: new RegExp(`^${escape(field)}\\b`) }).first().click()
  await page.getByLabel('Operator').selectOption(op)
  await page.getByLabel('Value', { exact: true }).fill(value)
  await page.getByRole('button', { name: 'Apply' }).click()
  await settled(page)
}

function escape(text: string) {
  return text.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')
}

const SQL_HOLDERS = join(homedir(), '.cache/solid-trace/playwright-sql-holders')
const SQL_BEFORE = join(SQL_HOLDERS, 'before')

export function holdSqlQueries() {
  mkdirSync(SQL_HOLDERS, { recursive: true })
  if (!existsSync(SQL_BEFORE)) writeFileSync(SQL_BEFORE, String(sqlQueriesOn()))
  writeFileSync(join(SQL_HOLDERS, String(process.pid)), '')
  setSqlQueries(true)
}

export function releaseSqlQueries() {
  rmSync(join(SQL_HOLDERS, String(process.pid)), { force: true })
  const holders = readdirSync(SQL_HOLDERS).filter(name => {
    if (name === 'before') return false
    if (alive(Number(name))) return true
    rmSync(join(SQL_HOLDERS, name), { force: true })
    return false
  })
  if (holders.length > 0) return
  const before = existsSync(SQL_BEFORE) ? readFileSync(SQL_BEFORE, 'utf8') : 'false'
  setSqlQueries(before === 'true')
  rmSync(SQL_BEFORE, { force: true })
}

function alive(pid: number): boolean {
  try {
    process.kill(pid, 0)
    return true
  } catch (error) {
    return (error as NodeJS.ErrnoException).code === 'EPERM'
  }
}

function sqlQueriesOn(): boolean {
  const out = execFileSync('mise', ['exec', '--', 'bin/rails', 'instance_settings:show'], {
    cwd: resolve(__dirname, '../..'), stdio: 'pipe', timeout: 120_000,
  }).toString()
  return /^SQL queries: on$/m.test(out)
}

export function setSqlQueries(on: boolean) {
  execFileSync('mise', ['exec', '--', 'bin/rails', 'instance_settings:set', `SQL_QUERIES_ENABLED=${on}`], {
    cwd: resolve(__dirname, '../..'), stdio: 'pipe', timeout: 120_000,
  })
}

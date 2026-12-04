import { expect, type APIRequestContext, type Page } from '@playwright/test'
import { execFileSync } from 'node:child_process'
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { gzipSync } from 'node:zlib'
import { PROJECT } from './data'

export const ingest = process.env.E2E_INGEST_URL ?? 'http://localhost:4000'

const fixtures = resolve(__dirname, '../../../event_store/ingest/normalise/testdata/otlp')

export const fixture = (name: string): Buffer => readFileSync(resolve(fixtures, name))

export const key = execFileSync('mise', ['exec', '--', 'bin/rails', 'runner',
  `puts Project.find_by!(slug: ${JSON.stringify(PROJECT)}).project_keys.first.public_key`], {
  cwd: resolve(__dirname, '../..'), stdio: 'pipe', timeout: 120_000,
}).toString().trim()

export async function postOtlp(request: APIRequestContext, route: string, body: Buffer, type: string, gzip = false) {
  const response = await request.post(`${ingest}${route}`, {
    headers: { Authorization: `Bearer ${key}`, 'Content-Type': type, ...(gzip ? { 'Content-Encoding': 'gzip' } : {}) },
    data: gzip ? gzipSync(body) : body,
  })
  expect(response.status(), await response.text()).toBe(200)
}

export function logsSince(day: string, query: string, view: 'stream' | 'table' = 'stream'): string {
  const from = `${day}T00:00:00.000Z`
  const to = new Date(Date.now() + 3600_000).toISOString()
  const params = new URLSearchParams({ from, to, mode: view === 'table' ? 'query' : 'builder', q: query })
  if (view === 'table') params.set('viz', 'table')
  return `?${params}`
}

export const inspector = (page: Page) => page.getByRole('complementary', { name: 'Log inspector' })

export const field = (page: Page, name: string) =>
  inspector(page).locator('div.group', { has: page.getByText(name, { exact: true }) }).first()

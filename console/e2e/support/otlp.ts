import { expect, type APIRequestContext, type Page } from '@playwright/test'
import { execFileSync } from 'node:child_process'
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { gzipSync } from 'node:zlib'
import { PROJECT } from './data'

export const ingest = process.env.E2E_INGEST_URL ?? 'http://localhost:4000'

const fixtures = resolve(__dirname, '../../../event_store/ingest/normalise/testdata/otlp')

export const fixture = (name: string): Buffer => readFileSync(resolve(fixtures, name))

/** The Logs of the Collector fixtures, sent one day ago: a Log older than the Retention does not keep its time. */
export function collectorLogs(): { protobuf: Buffer, json: Buffer } {
  const protobuf = fixture('collector.pb')
  let json = fixture('collector.json').toString()
  const times = [...json.matchAll(/"timeUnixNano":"(\d+)"/g)].map(match => BigInt(match[1]))
  const move = BigInt(Date.now() - 24 * 3600_000) * 1_000_000n - times[0]
  for (const time of times) {
    const bytes = Buffer.alloc(8)
    bytes.writeBigUInt64LE(time)
    const at = protobuf.indexOf(bytes)
    if (at < 0) throw new Error(`collector.pb has no Log with the time ${time} of collector.json`)
    protobuf.writeBigUInt64LE(time + move, at)
    json = json.replace(String(time), String(time + move))
  }
  return { protobuf, json: Buffer.from(json) }
}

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

import { expect, test, type Page } from '@playwright/test'
import { randomBytes } from 'node:crypto'
import { shortSession } from '../support/agentTranscripts'
import { ADMIN } from '../support/data'
import { FakeDispatcher } from '../support/fakeDispatcher'
import { INGEST_URL, rails } from '../support/rails'
import { watchErrors } from '../support/screens'

const SLUG = `dispatcher-down-${Date.now().toString(36)}`
const WAITS = 'runwaitsperson01'
const TRACE = randomBytes(16).toString('hex')
const ISSUE = 'The cart total is wrong'
const LOG = 'The cart total was read'
const SESSION_TITLE = 'Fix the tax rates'
const UNREACHABLE = 'Kitchen is unreachable'
const UPGRADE = 'The Dispatcher needs an upgrade'

const fake = new FakeDispatcher()
const session = shortSession('/work/shop', SESSION_TITLE, { input: 10, output: 20, cacheRead: 0, cacheWrite: 0 })
let token = ''

const json = JSON.stringify

async function send(path: string, headers: Record<string, string>, body: string) {
  const answer = await fetch(`${INGEST_URL}${path}`, { method: 'POST', headers, body })
  expect(answer.status, await answer.text()).toBeLessThan(300)
}

function transaction(key: string) {
  const start = Date.now() / 1000 - 5
  const id = randomBytes(16).toString('hex')
  return [
    json({ event_id: id, sent_at: new Date().toISOString(), trace: { trace_id: TRACE, sample_rate: '1', public_key: key } }),
    json({ type: 'transaction', content_type: 'application/json' }),
    json({
      event_id: id, type: 'transaction', platform: 'ruby', transaction: 'CartsController#show', transaction_info: { source: 'view' },
      start_timestamp: start, timestamp: start + 0.12, environment: 'production',
      contexts: { trace: { trace_id: TRACE, span_id: 'f000000000000001', op: 'http.server', status: 'ok' } }, spans: [],
    }),
  ].join('\n')
}

test.beforeAll(async () => {
  await fake.start()
  const [key, secret] = rails(`
    admin = User.find_by!(email: ${json(ADMIN.email)})
    org = Organization.create!(name: ${json(SLUG)}, slug: ${json(SLUG)}, dispatcher_url: ${json(fake.url)})
    org.add_admin(admin)
    shop = org.projects.create!(name: "Shop", slug: "shop")
    key = shop.project_keys.first || shop.project_keys.create!
    shop.issues.create!(title: ${json(ISSUE)}, kind: :error, first_seen_at: 1.hour.ago, last_seen_at: 1.minute.ago, times_seen: 1)
    result = AgentSessionsSettings.turn_on(organization: org, user: admin, entries: ["flows.example/${SLUG}/*"], confirmed: true)
    raise result.errors.inspect unless result.done?
    print key.public_key, " ", ApiToken.issue!(user: admin, name: ${json(SLUG)}, scopes: ["sessions:write", "mcp:read"], organization_id: org.id).last
  `).split('\n').pop()!.split(' ')
  token = secret
  await send('/api/logs', { Authorization: `Bearer ${key}`, 'Content-Type': 'application/json' }, json([{ message: LOG, time: new Date().toISOString() }]))
  await send('/api/1/envelope', { 'X-Sentry-Auth': `Sentry sentry_version=7, sentry_key=${key}`, 'Content-Type': 'application/x-sentry-envelope' }, transaction(key))
  const [file, lines] = Object.entries(session.files)[0]
  const query = new URLSearchParams({ path: file, version: '1', offset: '0', harness: 'claude-code', repository: `flows.example/${SLUG}/shop` })
  await send(`/api/agent/v1/agent-sessions/${session.id}/files?${query}`, { Authorization: `Bearer ${token}` }, lines)
})

test.afterAll(async () => {
  rails(`Organization.where(slug: ${json(SLUG)}).each do |org|
    ApiToken.where(organization_id: org.id).destroy_all
    OrganizationUser.where(organization: org).delete_all
    org.destroy!
  end`)
  await fake.stop()
})

test.beforeEach(async ({ page }) => {
  fake.older = false
  fake.version = 'v0.36.0'
  await fake.start()
  // EventStore stores the uploaded lines before it reads them, so the Agent session comes a moment later.
  await expect(async () => {
    await open(page, '/fleet')
    await expect(sessionRow(page)).toBeVisible({ timeout: 1_000 })
  }).toPass({ timeout: 30_000 })
})

const sessionRow = (page: Page) => page.locator(`tr[data-session="${session.id}"]`)
const runs = (page: Page) => page.locator('[data-run], [data-run-card]')

async function open(page: Page, path: string) {
  const answer = await page.goto(`/${SLUG}${path}`)
  expect(answer?.status(), path).toBe(200)
}

async function shot(page: Page, name: string) {
  await page.screenshot({ path: test.info().outputPath(`${name}.png`), animations: 'disabled', fullPage: true })
}

async function expectNotice(page: Page, title: string, texts: string[]) {
  const notice = page.getByRole('alert').filter({ hasText: title })
  await expect(notice).toHaveCount(1)
  for (const text of texts) await expect(notice).toContainText(text)
}

// Each page of Run state gives the notice and no Run, and the Fleet still has its Agent session.
async function expectNoticeOnEachPage(page: Page, name: string, title: string, texts: string[]) {
  for (const [path, file] of [['/runs', 'board'], ['/runs?view=list', 'list'], [`/runs/${WAITS}`, 'run'], ['/fleet', 'fleet']]) {
    await open(page, path)
    await expectNotice(page, title, texts)
    await expect(runs(page), `${path} shows no Run`).toHaveCount(0)
    await shot(page, `${name}-${file}`)
  }
  await expect(sessionRow(page)).toContainText(SESSION_TITLE)
  await expect(sessionRow(page)).toContainText('Done.')
  await expect(page.getByText('No agent waits on a person.')).toHaveCount(0)

  await open(page, '/runs?view=list')
  await expect(page.getByRole('combobox', { name: 'State' }), 'the filters stay').toBeVisible()
  await open(page, `/runs/${WAITS}`)
  await expect(page.getByText(WAITS).first()).toBeVisible()
  await expect(page.getByRole('button', { name: /stop/i })).toHaveCount(0)
}

async function tool(origin: string, name: string, args: object) {
  const answer = await fetch(`${origin}/mcp`, {
    method: 'POST',
    headers: { Authorization: `Bearer ${token}`, 'Content-Type': 'application/json', Accept: 'application/json, text/event-stream' },
    body: json({ jsonrpc: '2.0', id: 1, method: 'tools/call', params: { name, arguments: args } }),
  })
  expect(answer.status).toBe(200)
  const { result } = await answer.json()
  return { error: !!result.isError, text: result.content.map((part: { text: string }) => part.text).join('\n') as string }
}

async function expectToolErrors(origin: string, title: string, texts: string[]) {
  for (const [name, args] of [['list_runs', {}], ['get_run', { run: WAITS }]] as const) {
    const { error, text } = await tool(origin, name, args)
    expect(error, `${name}: ${text}`).toBe(true)
    expect(text).toContain(title)
    for (const part of texts) expect(text).toContain(part)
    expect(text).not.toContain('Fix the cart total')
  }
}

test('the Fleet has the Runs and the questions of the Dispatcher beside the Agent sessions', async ({ page }) => {
  const errors = watchErrors(page)
  await open(page, '/fleet')
  const waits = page.locator(`tbody[data-group="needs_you"] tr[data-run="${WAITS}"]`)
  await expect(waits.locator('[data-text="question"]')).toHaveText('Which rule wins?')
  await expect(waits).toContainText('Fix the cart total')
  await expect(page.locator('tr[data-run]')).toHaveCount(5)
  await expect(page.locator('tr[data-run="runmerged0000001"]')).toHaveCount(0)
  await expect(page.locator('[data-summary]')).toContainText('1 needs you')
  await expect(page.getByRole('alert')).toHaveCount(0)
  await shot(page, 'fleet')
  expect(errors).toEqual([])
})

test('while the Dispatcher is down, each page of Run state says so, and the other pages load', async ({ page, baseURL }) => {
  test.setTimeout(120_000)
  const errors = watchErrors(page)
  await open(page, '/fleet')
  await expect(page.locator(`tr[data-run="${WAITS}"]`)).toBeVisible()
  await page.evaluate(() => { document.body.dataset.sameDocument = 'yes' })

  await fake.stop()
  // The Fleet reads again each 15 seconds.
  await expect(page.getByRole('alert').filter({ hasText: UNREACHABLE })).toContainText(fake.url, { timeout: 25_000 })
  await expect(page.locator('tr[data-run]')).toHaveCount(0)
  await expect(sessionRow(page)).toBeVisible()
  expect(await page.evaluate(() => document.body.dataset.sameDocument), 'the page did not load again').toBe('yes')

  await expectNoticeOnEachPage(page, 'down', UNREACHABLE, [fake.url])
  await expectToolErrors(new URL(baseURL!).origin, UNREACHABLE, [fake.url])

  await open(page, '/issues')
  await expect(page.getByText(ISSUE)).toBeVisible()
  await open(page, '/projects/shop/logs?range=24h')
  await expect(page.getByText(LOG).first()).toBeVisible({ timeout: 30_000 })
  await expect(async () => {
    await open(page, `/traces/${TRACE}`)
    await expect(page.locator('[data-span="f000000000000001"]')).toContainText('CartsController#show', { timeout: 1_000 })
  }).toPass({ timeout: 30_000 })

  await fake.start()
  await open(page, '/fleet')
  await expect(page.locator(`tr[data-run="${WAITS}"]`)).toBeVisible()
  await expect(page.getByRole('alert')).toHaveCount(0)
  expect(errors).toEqual([])
})

test('with an older Dispatcher, each page and each tool gives both versions and none of its Runs', async ({ page, baseURL }) => {
  const errors = watchErrors(page)
  fake.older = true
  fake.version = 'v0.35.1'
  const texts = [fake.url, 'v0.35.1', 'v0.36.0']
  await expectNoticeOnEachPage(page, 'older', UPGRADE, texts)
  await expectToolErrors(new URL(baseURL!).origin, UPGRADE, texts)
  expect(errors).toEqual([])
})

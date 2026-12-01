import { test, expect } from '@playwright/test'
import { execFileSync } from 'node:child_process'
import { randomBytes } from 'node:crypto'
import { resolve } from 'node:path'
import { ORG, PROJECT } from '../support/data'
import { watchErrors } from '../support/screens'

// The Overview: Logs sent to two Projects show in the band, the rates, the
// daily Charts, the Projects table and the biggest sources. Each run makes
// its own second Project, and a quiet one whose last Log arrived two hours
// ago, and deletes them after.

const ingest = process.env.E2E_INGEST_URL ?? 'http://localhost:4000'
// The stack's ClickHouse, over HTTP, where the quiet Project's Ingest count
// is written back-dated: ingest counts what arrives by its own clock.
const clickhouse = process.env.E2E_CLICKHOUSE_URL ?? 'http://127.0.0.1:4201'
const clickhouseDatabase = process.env.E2E_CLICKHOUSE_DATABASE ?? 'solidtrace'
const second = `Second ${Date.now()}`
const secondSlug = second.toLowerCase().replace(' ', '-')
const quiet = `Quiet ${Date.now()}`
const quietSlug = quiet.toLowerCase().replace(' ', '-')
// The second Project's Logs come from a file of their own, a source.
const file = `overview-flow-${Date.now()}.log`

const runner = (code: string) => execFileSync('mise', ['exec', '--', 'bin/rails', 'runner', code], {
  cwd: resolve(__dirname, '../..'), stdio: 'pipe', timeout: 120_000,
}).toString().trim()

const keyOf = (slug: string) => runner(`puts Project.find_by!(slug: ${JSON.stringify(slug)}).project_keys.first.public_key`)

test.beforeAll(async ({ request }) => {
  const made = runner(`org = Organization.find_by!(slug: ${JSON.stringify(ORG)}); ` +
    [[second, secondSlug], [quiet, quietSlug]].map(([name, slug]) =>
      `p = Project.build_with_key(organization: org, name: ${JSON.stringify(name)}, slug: ${JSON.stringify(slug)}); p.save!; puts p.id`).join('; '))
  const quietId = Number(made.split('\n').at(-1))
  const twoHoursAgo = new Date(Date.now() - 2 * 3600_000).toISOString().slice(0, 19).replace('T', ' ')
  const written = await request.post(`${clickhouse}/?user=solidtrace&database=${clickhouseDatabase}`, {
    data: 'INSERT INTO log_ingest_counts (project_id, second, logs_received, bytes_received, bytes_on_wire, requests) ' +
      `VALUES (${quietId}, '${twoHoursAgo}', 1, 100, 100, 1)`,
  })
  expect(written.ok(), await written.text()).toBe(true)
})

test.afterAll(() => {
  runner(`Project.where(slug: ${JSON.stringify([secondSlug, quietSlug])}).destroy_all`)
})

test('Logs sent to two Projects show in the band and the rates, over Today and 7 days', async ({ page, request }) => {
  const errors = watchErrors(page)
  const now = Date.now()
  // The second Project's file sends 20 Logs of 2 KB of random text each, so
  // that it is among the 10 biggest sources by Logs and by bytes over the
  // other sources of the dev data, such as the Runs of 10 Logs and 9 KiB each
  // that the factory flows send to the Agent Project.
  for (const [slug, n] of [[PROJECT, 3], [secondSlug, 20]] as const) {
    const logs = Array.from({ length: n }, (_, i) => ({
      // A millisecond apart, so that the stream's newest Logs differ in time
      // for the flows after this one (shortcuts.spec.ts steps by the time).
      message: `overview flow ${i}`, time: new Date(now - i).toISOString(), service: 'overview-flow', file,
      ...(slug === secondSlug ? { padding: randomBytes(1024).toString('hex') } : {}),
    }))
    const sent = await request.post(`${ingest}/api/logs`, { headers: { Authorization: `Bearer ${keyOf(slug)}` }, data: logs })
    expect(sent.ok()).toBe(true)
  }

  await page.goto(`/${ORG}/issues`)
  await page.getByRole('navigation', { name: 'Main' }).getByRole('link', { name: 'Overview' }).click()
  await expect(page).toHaveURL(new RegExp(`/${ORG}/overview$`))
  await expect(page.getByRole('heading', { name: 'Overview', level: 1 })).toBeVisible()
  await expect(page.getByRole('button', { name: 'Today' })).toHaveAttribute('aria-pressed', 'true')

  // Ingest counts are written about once a second, for the seconds that
  // have ended, and Log processing stores the Logs and then their Source
  // counts about as often, each at its own time. The page reads them when it
  // loads, and the band already has the Organization's older Logs. So the
  // page loads again until the second Project, which is new in this run,
  // shows all three: its 20 Logs received, when the last one arrived, and
  // the bytes kept.
  const band = page.locator('[data-section="band"]')
  const projects = page.locator('[data-section="projects"]')
  const secondRow = projects.locator(`[data-project="${secondSlug}"]`)
  await expect(async () => {
    await page.reload()
    await expect(secondRow.locator('td').nth(1)).toHaveText('20', { timeout: 1000 })
    await expect(secondRow).toContainText(/ago/, { timeout: 1000 })
    await expect(secondRow.locator('td').nth(3)).not.toHaveText('0 B', { timeout: 1000 })
  }).toPass({ timeout: 20_000 })
  await expect(band.locator('[data-step="received"]')).toContainText('Logs')
  await expect(band.locator('[data-step="stored"]')).not.toContainText(/^Stored\s*0 B/)
  await expect(band.getByText('Received', { exact: true })).toBeVisible()
  await expect(band.locator('[data-step="kept"]')).toContainText(/Kept\s*\d/)
  await expect(band.getByText('Stored', { exact: true })).toBeVisible()
  await expect(band.getByText('Dropped by the Log transform')).toBeVisible()
  await expect(band.getByText(/× smaller/)).toBeVisible()
  await expect(band.getByText('Turned away as overloaded')).toBeVisible()

  const rates = page.locator('[data-section="rates"]')
  await expect(rates.locator('[data-rate="Logs per second"]')).toContainText(/peak at .* UTC/)
  await expect(rates.locator('[data-rate="Bytes per second"]')).toContainText(/\/s average/)
  await expect(rates.locator('[data-rate="Requests per second"]')).toContainText(/average/)
  await expect(rates.locator('[data-rate="last-five-minutes"]')).toContainText(/Logs per second/)

  // The daily Charts, each with its table, and the Projects: both that
  // sent Logs, and the quiet one marked as over an hour since its last.
  const daily = page.locator('[data-section="daily"]')
  for (const chart of ['logs', 'bytes', 'rates']) {
    await expect(daily.locator(`[data-chart="${chart}"] [data-chart-table] tbody tr`)).toHaveCount(1)
  }
  await expect(daily.locator('[data-chart="logs"] [data-chart-legend]')).toContainText(second)
  for (const slug of [PROJECT, secondSlug]) {
    await expect(projects.locator(`[data-project="${slug}"]`)).toContainText(/ago/)
    await expect(projects.locator(`[data-project="${slug}"] [data-stale]`)).toHaveCount(0)
  }
  await expect(projects.locator(`[data-project="${quietSlug}"] [data-stale]`)).toContainText(/about 2 hours ago/)

  // The second Project's file is a source, by Logs and, after the switch,
  // by bytes.
  const sources = page.locator('[data-section="sources"]')
  const source = `${secondSlug}/overview-flow/${file}`
  await expect(sources.locator(`[data-sources="by-logs"] [data-source="${source}"]`)).toContainText(second)
  await expect(sources.locator('[data-sources="by-bytes"]')).toBeHidden()
  await sources.getByRole('button', { name: 'By bytes' }).click()
  await expect(sources.locator(`[data-sources="by-bytes"] [data-source="${source}"]`)).toContainText(second)
  await expect(sources.locator('[data-sources="by-logs"]')).toBeHidden()
  await sources.getByRole('button', { name: 'By Logs' }).click()
  // Health: both Projects' processing; a read of the Logs explorer shows in
  // its Project's read times once ClickHouse writes its query_log (every
  // few seconds).
  const health = page.locator('[data-section="health"]')
  await expect(health.locator(`[data-health-project="${secondSlug}"]`)).toContainText(second)
  await expect(health.locator('[data-health="monitors"]')).toContainText('Monitors')
  await expect(health.locator('[data-health="issues"]')).toContainText(/Events? in the range/)
  await page.goto(`/${ORG}/projects/${PROJECT}/logs`)
  await expect(page.getByText('overview flow 0').first()).toBeVisible()
  await page.goto(`/${ORG}/overview`)
  await expect(async () => {
    await page.reload()
    await expect(health.locator(`[data-health-project="${PROJECT}"]`)).not.toContainText('No reads')
  }).toPass({ timeout: 30_000 })
  await expect(health.locator(`[data-health-project="${PROJECT}"]`)).toContainText(/Keeping up|Behind/)
  await expect(health.locator('[data-health="slowest-reads"]')).toContainText(/in .*UTC/)
  // Compared with other tools is left off the page; get_overview still answers it.
  await expect(page.locator('[data-section="other-tools"]')).toHaveCount(0)

  await page.getByRole('button', { name: '7 days' }).click()
  await expect(page).toHaveURL(new RegExp(`/${ORG}/overview\\?range=7d$`))
  await expect(page.getByRole('button', { name: '7 days' })).toHaveAttribute('aria-pressed', 'true')
  await expect(band.locator('[data-step="received"]')).toContainText('Logs')
  await expect(rates.locator('[data-rate="last-five-minutes"]')).toHaveCount(0)
  await expect(daily.locator('[data-chart="logs"] [data-chart-table] tbody tr')).toHaveCount(7)

  // A source opens the Logs explorer on its Project, filtered to it.
  await sources.locator(`[data-sources="by-logs"] [data-source="${source}"]`).getByRole('link').click()
  await expect(page).toHaveURL(new RegExp(`/${ORG}/projects/${secondSlug}/logs\\?.*q=`))
  await expect(page.getByText('overview flow 1').first()).toBeVisible()
  await expect(page.getByText(file).first()).toBeVisible()
  await page.goBack()

  // A row opens its Project's Logs.
  await projects.locator(`[data-project="${secondSlug}"] td`).nth(1).click()
  await expect(page).toHaveURL(new RegExp(`/${ORG}/projects/${secondSlug}/logs`))
  expect(errors).toEqual([])
})

test('the command palette opens the Overview', async ({ page }) => {
  await page.goto(`/${ORG}/issues`)
  await page.keyboard.press('ControlOrMeta+k')
  const palette = page.getByRole('dialog', { name: 'Command palette' })
  await page.getByLabel('Search the palette').fill('Overview')
  await palette.getByRole('option', { name: /^Overview/ }).first().click()
  await expect(page).toHaveURL(new RegExp(`/${ORG}/overview$`))
})

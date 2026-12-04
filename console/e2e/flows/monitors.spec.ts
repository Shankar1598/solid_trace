import { expect, test, type Page } from '@playwright/test'
import { execFileSync } from 'node:child_process'
import { createServer, type Server } from 'node:http'
import type { AddressInfo } from 'node:net'
import { resolve } from 'node:path'
import { ORG, PROJECT } from '../support/data'
import { last24h, openLogs, runBy } from '../support/logs'
import { shoot, useTheme, watchErrors } from '../support/screens'

const SOURCE = `['${PROJECT}']`

interface Stub {
  server: Server
  url: string
  bodies: unknown[]
}

function startSlackStub(): Promise<Stub> {
  const bodies: unknown[] = []
  const server = createServer((request, response) => {
    let text = ''
    request.on('data', chunk => { text += chunk })
    request.on('end', () => {
      try { bodies.push(JSON.parse(text)) } catch { bodies.push(text) }
      response.writeHead(200, { 'Content-Type': 'text/plain' })
      response.end('ok')
    })
  })
  return new Promise(done => server.listen(0, '127.0.0.1', () => {
    const { port } = server.address() as AddressInfo
    done({ server, url: `http://127.0.0.1:${port}/services/T000/B000/flow`, bodies })
  }))
}

function rails(ruby: string, env: Record<string, string>): string {
  return execFileSync('mise', ['exec', '--', 'bin/rails', 'runner', ruby], {
    cwd: resolve(__dirname, '../..'), env: { ...process.env, ...env }, stdio: 'pipe', timeout: 120_000,
  }).toString().trim()
}

let stub: Stub
const integration = { id: '', name: `Flow Slack ${Date.now()}` }

test.beforeAll(async () => {
  stub = await startSlackStub()
  integration.id = rails(
    `print Organization.find_by!(slug: ENV["ORG"]).integrations.create!(provider: "slack", name: ENV["NAME"], settings: {
      "webhook_url" => ENV["URL"], "notify_on_new_issue" => false, "notify_on_event_threshold" => false, "notify_on_assignment" => false
    }).id`,
    { ORG, NAME: integration.name, URL: stub.url },
  )
})

test.afterAll(async () => {
  if (integration.id) {
    rails('Notification.where(integration_id: ENV["ID"]).delete_all; Integration.find_by(id: ENV["ID"])&.destroy!', { ID: integration.id })
  }
  stub?.server.close()
})

const status = (page: Page) => page.locator('[data-monitor-status]').first()

async function newMonitor(page: Page) {
  await page.goto(`/${ORG}/monitors/new`)
  await expect(page.getByRole('heading', { name: 'New monitor' })).toBeVisible()
  const project = page.getByRole('combobox', { name: 'Project' }).first()
  await project.click()
  await page.getByRole('option', { name: 'SolidTrace Project', exact: true }).click()
  await expect(project).toHaveText('SolidTrace Project')
}

const REFUSED_PREVIEW = /status of 422 \(Unprocessable Content\)/

test('a member makes a Threshold monitor from the explorer; Run now fires it into Slack, and a higher threshold resolves it', async ({ page }) => {
  test.setTimeout(210_000)
  await useTheme(page, test.info())
  const errors = watchErrors(page)
  const name = `Flow monitor ${Date.now()}`

  await openLogs(page, last24h('query'))
  await page.getByLabel('Query', { exact: true }).fill(`${SOURCE}\n| summarize count() by bin_auto(time)`)
  await runBy(page, () => page.getByLabel('Query', { exact: true }).press('Control+Enter'))
  await expect(page.getByRole('button', { name: 'Add to dashboard' })).toBeVisible()
  await page.getByRole('link', { name: 'Create monitor' }).click()

  await expect(page.getByRole('heading', { name: 'New monitor' })).toBeVisible()
  await expect(page).toHaveTitle('New monitor · SolidTrace')
  const nav = page.getByRole('navigation', { name: 'Main' })
  await expect(nav.getByRole('link', { name: 'Monitors' })).toHaveClass(/bg-secondary/)
  await expect(nav.getByRole('link', { name: 'Logs' })).not.toHaveClass(/bg-secondary/)
  await expect(page.getByText(/time bins were taken out/)).toBeVisible()
  await expect(page.getByRole('group', { name: 'Kind' }).getByRole('button', { name: 'Threshold' })).toHaveAttribute('aria-pressed', 'true')
  await expect(page.getByLabel('Over the last (minutes)')).toHaveValue('1440')
  await expect(page.getByRole('combobox', { name: 'Project' }).first()).toHaveText('SolidTrace Project')

  await page.getByLabel('Name').fill(name)
  await page.getByRole('button', { name: 'Create monitor' }).click()
  await expect(page.getByText('Threshold is not a number')).toBeVisible()

  await page.getByLabel('Run every (minutes)').fill('60')
  await page.getByLabel('Threshold').fill('0')
  await page.getByRole('group', { name: 'Integrations' }).getByRole('checkbox', { name: integration.name }).click()
  await expect(page.locator('[data-monitor-groups]')).toContainText('1 group would fire now.')
  await expect(page.locator('[data-monitor-preview]').getByText('threshold 0')).toBeVisible()
  await shoot(page, 'monitor-new', { fullPage: true })
  await page.getByRole('button', { name: 'Create monitor' }).click()

  await expect(page.getByRole('heading', { name })).toBeVisible()
  await expect(page.getByText(`Tells ${integration.name} (Slack).`)).toBeVisible()
  await page.getByRole('button', { name: 'Run now' }).click()
  await expect(page.getByText('Ran the Monitor: 1 group firing.')).toBeVisible()
  await expect(status(page)).toHaveText('Firing')
  await expect(page.getByRole('table', { name: 'Groups' }).locator('[data-group-status="firing"]')).toHaveCount(1)
  await expect(page.getByRole('table', { name: 'Runs' })).toContainText('1 group firing')

  const about = (title: string) => stub.bodies.filter(b => JSON.stringify(b).includes(`${title}: ${name}`))
  await expect.poll(() => about('Firing').length, { timeout: 60_000, intervals: [1000] }).toBeGreaterThan(0)
  await shoot(page, 'monitor-show', { fullPage: true })

  await page.getByRole('link', { name: 'Monitors' }).first().click()
  const row = page.locator(`[data-monitor-row="${name}"]`)
  await expect(row.locator('[data-monitor-status]')).toHaveText('Firing')
  await expect(row).toContainText('Threshold')
  await page.keyboard.press('Control+k')
  const palette = page.getByRole('dialog', { name: 'Command palette' })
  await page.getByLabel('Search the palette').fill(name)
  await expect(palette.getByRole('option', { name: new RegExp(name) })).toBeVisible()
  await page.keyboard.press('Escape')
  await expect(palette).toHaveCount(0)
  await row.getByRole('link', { name }).click()

  await page.getByRole('link', { name: 'Edit' }).click()
  await expect(page.getByRole('heading', { name: `Edit ${name}` })).toBeVisible()
  await page.getByLabel('Threshold').fill('1000000000')
  await expect(page.locator('[data-monitor-groups]')).toContainText('Nothing would fire now.')
  await page.getByRole('button', { name: 'Save monitor' }).click()
  await expect(page.getByRole('heading', { name })).toBeVisible()
  await page.getByRole('button', { name: 'Run now' }).click()
  await expect(page.getByText('Ran the Monitor: nothing firing.')).toBeVisible()
  await expect(status(page)).toHaveText('OK')
  await expect(page.getByRole('table', { name: 'Groups' }).locator('[data-group-status="ok"]')).toHaveCount(1)
  await expect(page.getByRole('table', { name: 'Runs' }).locator('tbody tr').first()).toContainText('Nothing firing')

  await page.getByRole('button', { name: 'Turn off' }).click()
  await expect(status(page)).toHaveText('Off')
  await expect(page.getByRole('button', { name: 'Run now' })).toHaveCount(0)
  await page.getByRole('button', { name: 'Turn on' }).click()
  await expect(status(page)).toHaveText('OK')

  await page.getByRole('button', { name: 'Delete' }).click()
  await page.getByRole('alertdialog').getByRole('button', { name: 'Delete monitor' }).click()
  await expect(page.getByRole('heading', { name: 'Monitors', exact: true })).toBeVisible()
  await expect(page.locator(`[data-monitor-row="${name}"]`)).toHaveCount(0)

  await expect.poll(() => about('Resolved').length, { timeout: 100_000, intervals: [2000] }).toBeGreaterThan(0)
  const titles = stub.bodies.map(b => JSON.stringify(b))
  expect(titles.findIndex(t => t.includes(`Resolved: ${name}`))).toBeGreaterThan(titles.findIndex(t => t.includes(`Firing: ${name}`)))
  expect(errors).toEqual([])
})

test('a member makes a Monitor comparing the change from the range just before; Run now shows each group\'s Baseline and change', async ({ page }) => {
  test.setTimeout(120_000)
  const errors = watchErrors(page, [REFUSED_PREVIEW])
  const name = `Flow change monitor ${Date.now()}`

  await newMonitor(page)
  await page.getByLabel('Name').fill(name)
  await page.getByLabel('Over the last (minutes)').fill('1440')
  await page.getByLabel('Run every (minutes)').fill('60')

  await page.getByRole('group', { name: 'Compare' }).getByRole('button', { name: 'The change' }).click()
  await expect(page.getByRole('combobox', { name: 'Direction' })).toHaveText('rises by')
  await expect(page.getByRole('combobox', { name: 'Baseline' })).toHaveText('The range just before')
  await expect(page.getByLabel('Threshold', { exact: true })).toHaveCount(0)

  await page.getByLabel('Over the last (minutes)').fill('240')
  await page.getByRole('combobox', { name: 'Direction' }).click()
  await page.getByRole('option', { name: 'changes by' }).click()
  await page.getByLabel('Threshold percent').fill('0.0001')
  const preview = page.locator('[data-monitor-preview]')
  await expect(preview.getByText('Now', { exact: true })).toBeVisible()
  await expect(preview.getByText('Baseline', { exact: true })).toBeVisible()
  await expect(preview.getByText(/threshold/)).toHaveCount(0)
  const wouldFire = page.locator('[data-monitor-groups]')
  await expect(wouldFire).toContainText('1 group would fire now.')
  const firingRow = wouldFire.locator('[data-group-firing="true"]')
  await expect(firingRow.locator('[data-group-reading="value"]')).toHaveText(/^[\d,.]+$/)
  await expect(firingRow.locator('[data-group-reading="baseline"]')).toHaveText(/^[\d,.]+$/)
  await expect(firingRow.locator('[data-group-reading="change"]')).toHaveText(/^([+−][\d.]+%|up from 0|down from 0)$/)
  await expect(firingRow).toContainText(/fires$/)
  await shoot(page, 'monitor-form-change-preview', { fullPage: true })

  await page.getByLabel('Threshold percent').fill('1000000000')
  await expect(wouldFire).toContainText('Nothing would fire now.')
  await expect(wouldFire.locator('[data-group-firing="false"]')).toHaveCount(1)
  await page.getByRole('combobox', { name: 'Direction' }).click()
  await page.getByRole('option', { name: 'rises by' }).click()
  await page.getByLabel('Over the last (minutes)').fill('1440')

  await page.getByLabel('Threshold percent').fill('0')
  await expect(wouldFire).toContainText('Saving would refuse it: Threshold must be a percent greater than 0.')
  await expect(wouldFire.locator('[data-group-firing]')).toHaveCount(0)
  await page.getByRole('button', { name: 'Create monitor' }).click()
  await expect(page.getByText('Threshold must be a percent greater than 0', { exact: true })).toBeVisible()

  await page.getByLabel('Threshold percent').fill('1')
  await page.getByRole('button', { name: 'Create monitor' }).click()
  await expect(page.getByRole('heading', { name })).toBeVisible()
  await expect(page.getByText('fires when the number rises by 1% or more from the 1 day before.')).toBeVisible()

  await page.getByRole('button', { name: 'Run now' }).click()
  await expect(page.getByText(/Ran the Monitor: /)).toBeVisible()
  const groups = page.getByRole('table', { name: 'Groups' })
  for (const column of ['Last value', 'Baseline', 'Change']) {
    await expect(groups.getByRole('columnheader', { name: column, exact: true })).toBeVisible()
  }
  await expect(groups.locator('[data-group-reading="value"]').first()).toHaveText(/^[\d,.]+$/)
  await expect(groups.locator('[data-group-reading="baseline"]').first()).toHaveText(/^[\d,.]+$/)
  await expect(groups.locator('[data-group-reading="change"]').first()).toHaveText(/^([+−]?[\d.]+%|up from 0|down from 0)$/)
  await shoot(page, 'monitor-show-change', { fullPage: true })

  await page.getByRole('button', { name: 'Delete' }).click()
  await page.getByRole('alertdialog').getByRole('button', { name: 'Delete monitor' }).click()
  await expect(page.locator(`[data-monitor-row="${name}"]`)).toHaveCount(0)
  expect(errors).toEqual([])
})

test('a 1-day Baseline with a 2-day range is refused beside the Baseline; one falling 50% from 1 day earlier with a minimum saves', async ({ page }) => {
  test.setTimeout(120_000)
  const errors = watchErrors(page, [REFUSED_PREVIEW])
  const name = `Flow daily change monitor ${Date.now()}`

  await newMonitor(page)
  await page.getByLabel('Name').fill(name)
  await page.getByLabel('Over the last (minutes)').fill('2880')
  await page.getByLabel('Run every (minutes)').fill('60')
  await page.getByRole('group', { name: 'Compare' }).getByRole('button', { name: 'The change' }).click()
  await page.getByRole('combobox', { name: 'Direction' }).click()
  await page.getByRole('option', { name: 'falls by', exact: true }).click()
  await page.getByLabel('Threshold percent').fill('50')
  await page.getByRole('combobox', { name: 'Baseline' }).click()
  await page.getByRole('option', { name: '1 day earlier', exact: true }).click()
  await page.getByLabel('Minimum').fill('10')
  await expect(page.locator('[data-monitor-minimum-rule]')).toHaveText('A group whose number and Baseline are both under 10 stays ok.')

  await expect(page.locator('[data-monitor-groups]')).toContainText("Saving would refuse it: Baseline can't be 1 day earlier with a range over 1 day")
  await page.getByRole('button', { name: 'Create monitor' }).click()
  await expect(page.getByRole('alert').filter({ hasText: /^Baseline can't be 1 day earlier with a range over 1 day/ })).toBeVisible()

  await page.getByLabel('Over the last (minutes)').fill('60')
  await page.getByRole('button', { name: 'Create monitor' }).click()
  await expect(page.getByRole('heading', { name })).toBeVisible()
  await expect(page.getByText("fires when the number falls by 50% or more from the same 1 hour 1 day earlier. " +
    'A group whose number and Baseline are both under 10 stays ok.')).toBeVisible()

  await page.getByRole('button', { name: 'Delete' }).click()
  await page.getByRole('alertdialog').getByRole('button', { name: 'Delete monitor' }).click()
  await expect(page.locator(`[data-monitor-row="${name}"]`)).toHaveCount(0)
  expect(errors).toEqual([])
})

import { test, expect } from '@playwright/test'
import { execFileSync } from 'node:child_process'
import { resolve } from 'node:path'
import { ORG } from '../support/data'
import { watchErrors } from '../support/screens'

const name = `Empty ${Date.now()}`
const slug = name.toLowerCase().replace(' ', '-')
const firstLogs = 'Send this Project its first Logs'
const ingest = process.env.E2E_INGEST_URL ?? 'http://localhost:4000'
const ingestHost = new URL(ingest).host

test.afterAll(() => {
  execFileSync('mise', ['exec', '--', 'bin/rails', 'runner', `Project.find_by(slug: ${JSON.stringify(slug)})&.destroy`], {
    cwd: resolve(__dirname, '../..'), stdio: 'pipe', timeout: 120_000,
  })
})

test('an empty Project shows how to send it Logs, and a test Log shows at once', async ({ page }) => {
  const errors = watchErrors(page)
  await page.goto(`/${ORG}/projects/new`)
  await page.getByLabel('Name').fill(name)
  await page.getByRole('button', { name: 'Create project' }).click()
  await expect(page).toHaveURL(new RegExp(`/${ORG}/projects$`))

  await page.goto(`/${ORG}/projects/${slug}/logs?range=1h`)
  await expect(page.getByRole('heading', { name: firstLogs })).toBeVisible()

  const shown = page.getByRole('tabpanel').and(page.locator(':not([inert])'))
  await expect(shown).toContainText(/Authorization: Bearer [0-9a-f]{32}/)
  await expect(shown).toContainText(`${ingest}/api/logs`)
  for (const tab of ['Vector', 'Fluent Bit', 'Sentry SDK']) {
    await page.getByRole('tab', { name: tab }).click()
    await expect(shown).toContainText(tab === 'Sentry SDK' ? new RegExp(`dsn: 'http://[0-9a-f]{32}@${ingestHost}/\\d+'`) : /[0-9a-f]{32}/)
  }

  await page.getByRole('button', { name: 'Send a test Log' }).click()
  await expect(page.getByText(/A test Log from SolidTrace/).first()).toBeVisible({ timeout: 20_000 })
  await expect(page.getByRole('heading', { name: firstLogs })).toHaveCount(0)
  expect(errors).toEqual([])
})

import { test, expect, type Page } from '@playwright/test'
import { execFileSync } from 'node:child_process'
import { resolve } from 'node:path'
import { ADMIN, MEMBER, ORG } from '../support/data'
import { expectEditorText, settled, streamRows } from '../support/logs'
import { watchErrors } from '../support/screens'

const slug = `flow-log-transform-${Date.now()}`
const SEEDED = '.flow_check = "seeded"'
const FIXED = '.flow_check = "transformed"'
const MEMBER_DRAFT = '.flow_check = "member draft"'

const rails = (code: string) =>
  execFileSync('mise', ['exec', '--', 'bin/rails', 'runner', code], {
    cwd: resolve(__dirname, '../..'), stdio: 'pipe', timeout: 120_000,
  })

test.beforeAll(() => {
  rails(`org = Organization.find_by!(slug: ${JSON.stringify(ORG)}); ` +
    `project = org.projects.build_with_key(name: ${JSON.stringify(slug)}, slug: ${JSON.stringify(slug)}); project.save!; ` +
    `project.log_transform_versions.create!(program: ${JSON.stringify(SEEDED)}, user: User.find_by!(email: ${JSON.stringify(ADMIN.email)}))`)
})

test.afterAll(() => {
  rails(`Project.find_by(slug: ${JSON.stringify(slug)})&.destroy`)
})

const program = (page: Page) => page.getByLabel('Program', { exact: true })
const previewButton = (page: Page) => page.getByRole('button', { name: 'Preview', exact: true })
const previewResults = (page: Page) => page.getByRole('listitem', { name: 'Preview result' })
const versionRows = (page: Page) => page.getByRole('row').filter({ has: page.getByRole('button', { name: 'View' }) })

async function openFromSettings(page: Page) {
  await page.goto(`/${ORG}/projects/${slug}`)
  await page.getByRole('link', { name: 'Open the Log transform' }).click()
  await expect(page).toHaveURL(new RegExp(`/${ORG}/projects/${slug}/log_transform$`))
  await expect(page.getByRole('heading', { name: 'Log transform' })).toBeVisible()
}

async function pasteLogs(page: Page, text: string) {
  const runOnPasted = page.getByRole('group', { name: 'Run on' }).getByRole('button', { name: 'Pasted Logs' })
  if (await runOnPasted.getAttribute('aria-pressed') !== 'true') await runOnPasted.click()
  await page.getByLabel('Logs to preview on').fill(text)
}

async function replaceProgram(page: Page, text: string) {
  await program(page).click()
  await page.keyboard.press('Control+A')
  await page.keyboard.insertText(text)
  await expectEditorText(program(page), text)
}

test('an admin fixes a mistake, previews and saves the fix, finds the Attribute on a test Log, and restores the earlier version', async ({ page }) => {
  const errors = watchErrors(page)
  await openFromSettings(page)
  await expectEditorText(program(page), SEEDED)
  await expect(versionRows(page)).toHaveCount(1)

  await replaceProgram(page, '.flow_check = nope("transformed")')
  await expect(page.locator('.cm-lintRange-error')).toHaveText('nope')
  await expect(page.getByText('1 error', { exact: true })).toBeVisible()
  await expect(page.getByRole('button', { name: 'Save', exact: true })).toBeDisabled()

  await pasteLogs(page, '[{"message": "flow preview one"},]')
  await previewButton(page).click()
  await expect(page.getByText(/^The pasted Logs aren't JSON: /)).toBeVisible()
  await pasteLogs(page, '[{"message": "flow preview one", "service": "web"}, {"message": "flow preview two"}]')
  await previewButton(page).click()
  await expect(page.getByText("The program doesn't compile, so it can't be previewed.")).toBeVisible()

  await replaceProgram(page, FIXED)
  await expect(page.getByText('It compiles.')).toBeVisible()
  await expect(page.locator('.cm-lintRange-error')).toHaveCount(0)

  await previewButton(page).click()
  await expect(page.getByText('2 Logs: 2 kept, 0 dropped, 0 failed.')).toBeVisible()
  await expect(previewResults(page)).toHaveCount(2)
  const one = previewResults(page).filter({ hasText: 'flow preview one' })
  await expect(one.getByText('Kept', { exact: true })).toBeVisible()
  await expect(one.getByRole('region', { name: 'Before' })).toContainText('"service": "web"')
  await expect(one.getByRole('region', { name: 'Before' })).not.toContainText('flow_check')
  await expect(one.getByRole('region', { name: 'After' })).toContainText('"flow_check": "transformed"')

  await page.getByRole('button', { name: 'Save', exact: true }).click()
  const confirm = page.getByRole('alertdialog')
  await expect(confirm).toContainText("Logs already stored don't change.")
  await confirm.getByRole('button', { name: 'Save', exact: true }).click()
  await expect(page.getByText(/^Log transform saved\./)).toBeVisible()
  await expect(versionRows(page)).toHaveCount(2)
  await expectEditorText(program(page), FIXED)
  const failed = page.getByRole('link', { name: /^\d+$/ })
  await expect(failed).toHaveAttribute('href', /isnotnull%28solidtrace\.transform_error%29|isnotnull\(solidtrace\.transform_error\)/)

  await page.goto(`/${ORG}/projects/${slug}/logs?range=1h`)
  await page.getByRole('button', { name: 'Send a test Log' }).click()
  await expect(page.getByText(/A test Log from SolidTrace/).first()).toBeVisible({ timeout: 20_000 })
  const inspector = page.getByRole('complementary', { name: 'Log inspector' })
  await expect(async () => {
    await page.reload()
    await settled(page)
    await streamRows(page).first().click({ position: { x: 60, y: 15 } })
    await expect(inspector).toContainText('flow_check', { timeout: 2_000 })
  }).toPass({ timeout: 30_000 })
  await expect(inspector).toContainText('transformed')

  await page.goto(`/${ORG}/projects/${slug}/log_transform`)
  await page.getByRole('button', { name: /^Restore the version saved / }).click()
  await expect(confirm).toContainText('It is saved again as the newest version.')
  await confirm.getByRole('button', { name: 'Restore', exact: true }).click()
  await expect(page.getByText(/^Log transform saved\./)).toBeVisible()
  await expectEditorText(program(page), SEEDED)
  await expect(versionRows(page)).toHaveCount(3)
  expect(errors).toEqual([])
})

test.describe('as a member', () => {
  test.use({ storageState: { cookies: [], origins: [] } })

  test('a member edits and previews a draft of the Log transform, with no Save or Restore', async ({ page }) => {
    const errors = watchErrors(page)
    await page.goto('/login')
    await page.fill('input[type=email]', MEMBER.email)
    await page.fill('input[type=password]', MEMBER.password)
    await page.click('button[type=submit]')
    await page.waitForURL(url => !url.pathname.startsWith('/login'))

    await openFromSettings(page)
    await expectEditorText(program(page), /^\.flow_check = /)
    await expect(page.getByText('Only Organization admins can save or restore the Log transform.')).toBeVisible()
    await expect(page.getByRole('button', { name: 'Save', exact: true })).toHaveCount(0)
    await expect(page.getByRole('button', { name: /^Restore/ })).toHaveCount(0)
    await expect(versionRows(page).first()).toBeVisible()

    await replaceProgram(page, MEMBER_DRAFT)
    await expect(page.getByText('It compiles.')).toBeVisible()
    await pasteLogs(page, '{"message": "flow member preview"}')
    await previewButton(page).click()
    await expect(page.getByText('1 Log: 1 kept, 0 dropped, 0 failed.')).toBeVisible()
    await expect(previewResults(page).getByRole('region', { name: 'After' })).toContainText('"flow_check": "member draft"')
    await expect(page.getByRole('button', { name: 'Save', exact: true })).toHaveCount(0)
    await expect(page.getByRole('button', { name: /^Restore/ })).toHaveCount(0)
    expect(errors).toEqual([])
  })
})

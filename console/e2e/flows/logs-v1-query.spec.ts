import { test, expect, type Page } from '@playwright/test'
import { PROJECT } from '../support/data'
import { addFilter, builderRow, expectEditorText, last24h, logCount, openLogs, runBy, settled, streamRows, summaryLine } from '../support/logs'
import { watchErrors } from '../support/screens'

const SOURCE = `['${PROJECT}']`

async function typeQuery(page: Page, text: string) {
  const box = page.getByLabel('Query', { exact: true })
  await box.fill(text)
  return box
}

test('a Query runs by Run and by Ctrl+Enter, and a bad one shows its line and column', async ({ page }) => {
  const errors = watchErrors(page)
  await openLogs(page, last24h())
  const all = await logCount(page)

  await page.getByRole('button', { name: 'Query', exact: true }).click()
  const box = page.getByLabel('Query', { exact: true })
  await expectEditorText(box, SOURCE)
  await expect(page).toHaveURL(/mode=query/)

  await typeQuery(page, `${SOURCE}\n| where level == "error"`)
  await runBy(page, () => page.getByRole('button', { name: 'Run', exact: true }).click())
  const errorLogs = await logCount(page)
  expect(errorLogs).toBeGreaterThan(0)
  expect(errorLogs).toBeLessThan(all)
  await expect(page).toHaveURL(/q=.*error/)

  await typeQuery(page, `${SOURCE}\n| where level == "warn"`)
  await runBy(page, () => box.press('Control+Enter'))
  await expect(page).toHaveURL(/q=.*warn/)
  const warnLogs = await logCount(page)
  expect(warnLogs).toBeGreaterThan(0)
  expect(warnLogs).not.toBe(errorLogs)

  await typeQuery(page, `${SOURCE}\n| where level ==`)
  await page.getByRole('button', { name: 'Run', exact: true }).click()
  await expect(page.getByText(/^Line 2, column \d+: /)).toBeVisible()
  await expect(page).toHaveURL(/q=.*warn/)
  expect(await logCount(page)).toBe(warnLogs)

  await typeQuery(page, `${SOURCE}\n| where level == "error"`)
  await runBy(page, () => box.press('Control+Enter'))
  await expect(page.getByText(/^Line 2, column \d+: /)).toHaveCount(0)
  expect(await logCount(page)).toBe(errorLogs)
  expect(errors).toEqual([])
})

test('back to the Builder: silent when it can show the Query, asking when it cannot', async ({ page }) => {
  const errors = watchErrors(page)
  await openLogs(page, last24h())
  await page.getByRole('button', { name: 'Query', exact: true }).click()

  await typeQuery(page, `${SOURCE}\n| where level == "warn"`)
  await runBy(page, () => page.getByRole('button', { name: 'Run', exact: true }).click())
  const warnLogs = await logCount(page)
  await page.getByRole('button', { name: 'Builder', exact: true }).click()
  await settled(page)
  await expect(builderRow(page, 'Where').getByRole('button', { name: 'level == "warn"', exact: true })).toBeVisible()
  await expect(page).toHaveURL(/mode=builder/)
  expect(await logCount(page)).toBe(warnLogs)

  await page.getByRole('button', { name: 'Query', exact: true }).click()
  const unshowable = `${SOURCE}\n| where level == "warn"\n| project time, message`
  await typeQuery(page, unshowable)
  await runBy(page, () => page.getByRole('button', { name: 'Run', exact: true }).click())
  await page.getByRole('button', { name: 'Builder', exact: true }).click()
  await expect(page.getByText(/The Builder can't show/)).toBeVisible()
  await expect(page.getByText(/The Builder can't show/)).toContainText('project time, message')

  await page.getByRole('button', { name: 'Stay in Query' }).click()
  await expect(page.getByText(/The Builder can't show/)).toHaveCount(0)
  await expectEditorText(page.getByLabel('Query', { exact: true }), unshowable)
  await expect(page).toHaveURL(/mode=query/)

  await page.getByRole('button', { name: 'Builder', exact: true }).click()
  await page.getByRole('button', { name: 'Discard and switch' }).click()
  await settled(page)
  await expect(page).toHaveURL(/mode=builder/)
  await expect(builderRow(page, 'Where').getByRole('button', { name: 'level == "warn"', exact: true })).toBeVisible()
  expect(await logCount(page)).toBe(warnLogs)
  expect(errors).toEqual([])
})

test('Discard drops a Query that never ran: Run afterwards runs what the Builder shows', async ({ page }) => {
  const errors = watchErrors(page)
  const unshowable = `${SOURCE}\n| where level == "warn"\n| project time, message`
  const discardTyped = async () => {
    await page.getByRole('button', { name: 'Query', exact: true }).click()
    await typeQuery(page, unshowable)
    await page.getByRole('button', { name: 'Builder', exact: true }).click()
    await page.getByRole('button', { name: 'Discard and switch' }).click()
    await expect(page).toHaveURL(/mode=builder/)
  }
  const run = () => runBy(page, () => page.getByRole('button', { name: 'Run', exact: true }).click())
  const ranQuery = () => new URL(page.url()).searchParams.get('q') ?? ''

  await openLogs(page, last24h())
  const all = await logCount(page)
  await discardTyped()
  await run()
  expect(ranQuery()).not.toContain('| project')
  expect(await logCount(page)).toBe(all)
  await expect(builderRow(page, 'Where').getByRole('button', { name: /==/ })).toHaveCount(0)

  await addFilter(page, 'level', '==', 'error')
  const errorLogs = await logCount(page)
  await discardTyped()
  await run()
  expect(ranQuery()).not.toContain('| project')
  await expect(builderRow(page, 'Where').getByRole('button', { name: 'level == "error"', exact: true })).toBeVisible()
  expect(await logCount(page)).toBe(errorLogs)
  expect(errors).toEqual([])
})

test('an untouched Query is no edit: running it or going back to the Builder adds no history entry', async ({ page }) => {
  const errors = watchErrors(page)
  const entries = () => page.evaluate(() => history.length)

  await openLogs(page, last24h('query'))
  const opened = await entries()
  await runBy(page, () => page.getByRole('button', { name: 'Run', exact: true }).click())
  expect(await entries()).toBe(opened)

  await page.getByRole('button', { name: 'Builder', exact: true }).click()
  await expect(page).toHaveURL(/mode=builder/)
  expect(await entries()).toBe(opened)

  await page.getByRole('button', { name: 'Query', exact: true }).click()
  await expectEditorText(page.getByLabel('Query', { exact: true }), SOURCE)
  await page.getByRole('button', { name: 'Builder', exact: true }).click()
  await expect(page).toHaveURL(/mode=builder/)
  expect(await entries()).toBe(opened)
  expect(errors).toEqual([])
})

test('in Query mode a Level count and Hide add wheres after the Query, which starts with the Project', async ({ page }) => {
  const errors = watchErrors(page)
  await openLogs(page, last24h('query'))
  const box = page.getByLabel('Query', { exact: true })
  await expectEditorText(box, SOURCE)

  const warn = summaryLine(page).getByRole('button', { name: /^warn [\d,]+$/ })
  const warnCount = Number((await warn.innerText()).replace(/[^\d]/g, ''))
  await runBy(page, () => warn.click())
  await expectEditorText(box, `${SOURCE}\n| where level == "warn"`)
  expect(await logCount(page)).toBe(warnCount)

  await streamRows(page).nth(0).click({ position: { x: 60, y: 15 } })
  const inspector = page.getByRole('complementary', { name: 'Log inspector' })
  const line = inspector.locator('div.group', { has: page.getByText('service', { exact: true }) }).first()
  const service = (await line.locator('> div').nth(1).innerText()).trim()
  await line.hover()
  await runBy(page, () => line.getByRole('button', { name: `Hide service == "${service}"` }).click())
  await expectEditorText(box, `${SOURCE}\n| where level == "warn"\n| where service != "${service}"`)
  expect(await logCount(page)).toBeLessThan(warnCount)
  expect(errors).toEqual([])
})

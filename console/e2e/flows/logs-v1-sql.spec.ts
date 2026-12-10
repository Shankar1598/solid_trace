import { test, expect, type Locator } from '@playwright/test'
import { PROJECT } from '../support/data'
import { builderRow, expectEditorText, holdSqlQueries, last24h, logCount, openLogs, releaseSqlQueries, runBy, settled } from '../support/logs'
import { failedLoad, watchErrors } from '../support/screens'

const clickhouseDatabase = process.env.E2E_CLICKHOUSE_DATABASE ?? 'solidtrace'

test.beforeAll(() => { holdSqlQueries() })
test.afterAll(() => { releaseSqlQueries() })

test('SQL mode opens with the readable SQL, runs on Run, and asks before discarding edits', async ({ page }) => {
  const errors = watchErrors(page, [failedLoad(400)])
  await openLogs(page, last24h())
  const all = await logCount(page)

  await page.getByRole('button', { name: 'SQL', exact: true }).click()
  const box = page.getByLabel('SQL', { exact: true })
  await expectEditorText(box, /FROM logs/i)
  await expect(page).toHaveURL(/mode=sql/)
  await expect(page.getByText('Press Run to run the SQL.')).toBeVisible()

  await page.route(/\/logs\/sql$/, () => {})
  await page.getByRole('button', { name: 'Run', exact: true }).click()
  await expect(page.getByText('Running the SQL…')).toBeVisible()
  await page.getByRole('button', { name: 'Cancel' }).click()
  await expect(page.getByText('SQL cancelled. Run it again.')).toBeVisible()
  await page.unroute(/\/logs\/sql$/)

  await page.getByRole('button', { name: 'Run', exact: true }).click()
  await settled(page)
  await expect(page.getByRole('button', { name: 'Run', exact: true })).toBeVisible()
  const header = page.locator('.sticky.top-0').filter({ hasText: 'message' })
  await expect(header).toBeVisible()

  await box.fill('SELECT level, count(*) AS n FROM logs GROUP BY level ORDER BY n DESC')
  await box.press('Control+Enter')
  await settled(page)
  const table = page.locator('.sticky.top-0').filter({ hasText: /^level\s*n$/ })
  await expect(table).toBeVisible()
  const counts = await table.locator('xpath=following-sibling::div[1]/div/div[2]').allInnerTexts()
  expect(counts.length).toBeGreaterThan(1)
  expect(counts.reduce((sum, n) => sum + Number(n.replace(/,/g, '')), 0)).toBe(all)

  await box.fill("SELECT message FROM logs WHER level = 'error'")
  await page.getByRole('button', { name: 'Run', exact: true }).click()
  const error = page.getByRole('alert')
  await expect(error).toContainText('Syntax error: failed at position 31 (level)')
  await expectCaretUnder(error, 'level')

  await page.getByRole('button', { name: 'Builder', exact: true }).click()
  await expect(page.getByText(/SQL can't be turned back into a Query/)).toBeVisible()
  await page.getByRole('button', { name: 'Stay in SQL' }).click()
  await expect(page.getByText(/SQL can't be turned back into a Query/)).toHaveCount(0)
  await expectEditorText(box, "SELECT message FROM logs WHER level = 'error'")

  await page.getByRole('button', { name: 'Builder', exact: true }).click()
  await page.getByRole('button', { name: 'Discard and switch' }).click()
  await settled(page)
  await expect(page).toHaveURL(/mode=builder/)
  expect(await logCount(page)).toBe(all)
  expect(errors).toEqual([])
})

test('leaving SQL mode without edits is silent', async ({ page }) => {
  const errors = watchErrors(page)
  await openLogs(page)
  await page.getByRole('button', { name: 'SQL', exact: true }).click()
  await expectEditorText(page.getByLabel('SQL', { exact: true }), /FROM logs/i)
  await page.getByRole('button', { name: 'Query', exact: true }).click()
  await settled(page)
  await expect(page.getByText(/SQL can't be turned back into a Query/)).toHaveCount(0)
  await expect(page).toHaveURL(/mode=query/)
  await expectEditorText(page.getByLabel('Query', { exact: true }), `['${PROJECT}']`)
  expect(errors).toEqual([])
})

test('leaving SQL for the Builder drops a Query typed in Query mode that never ran', async ({ page }) => {
  const errors = watchErrors(page)
  await openLogs(page, last24h())
  const all = await logCount(page)

  await page.getByRole('button', { name: 'Query', exact: true }).click()
  await page.getByLabel('Query', { exact: true }).fill(`['${PROJECT}'] | where level == "warn" | project time, message`)
  await page.getByRole('button', { name: 'SQL', exact: true }).click()
  await expectEditorText(page.getByLabel('SQL', { exact: true }), /'warn'/)
  await page.getByRole('button', { name: 'Builder', exact: true }).click()
  await settled(page)
  await expect(page.getByText(/SQL can't be turned back into a Query/)).toHaveCount(0)
  await expect(page).toHaveURL(/mode=builder/)

  await runBy(page, () => page.getByRole('button', { name: 'Run', exact: true }).click())
  expect(new URL(page.url()).searchParams.get('q') ?? '').not.toContain('warn')
  await expect(builderRow(page, 'Where')).not.toContainText('warn')
  expect(await logCount(page)).toBe(all)
  expect(errors).toEqual([])
})

test('SQL that would change anything or read beyond its Project\'s logs and events is refused, and a SELECT still runs', async ({ page }) => {
  const errors = watchErrors(page, [failedLoad(400)])
  await openLogs(page, last24h())
  await page.getByRole('button', { name: 'SQL', exact: true }).click()
  const box = page.getByLabel('SQL', { exact: true })
  await expectEditorText(box, /FROM logs/i)

  await box.fill('DROP TABLE log_key_counts')
  await page.getByRole('button', { name: 'Run', exact: true }).click()
  await expect(page.getByRole('alert')).toContainText('Not enough privileges')
  await expect(page.getByRole('alert')).toContainText(`DROP TABLE ON ${clickhouseDatabase}.log_key_counts`)

  await box.fill('SELECT count(*) FROM log_key_counts')
  await page.getByRole('button', { name: 'Run', exact: true }).click()
  await expect(page.getByRole('alert')).toContainText('Not enough privileges')
  await expect(page.getByRole('alert')).toContainText(`SELECT ON ${clickhouseDatabase}.log_key_counts`)

  await box.fill('SELECT count(*) AS log_count FROM logs')
  await page.getByRole('button', { name: 'Run', exact: true }).click()
  await settled(page)
  await expect(page.getByRole('alert')).toHaveCount(0)
  await page.getByRole('group', { name: 'Chart' }).getByRole('button', { name: 'Table' }).click()
  await expect(page.locator('.sticky.top-0').filter({ hasText: /^log_count$/ })).toBeVisible()
  expect(errors).toEqual([])
})

test('on a phone a SQL error keeps its caret under the mistake', async ({ page }) => {
  const errors = watchErrors(page, [failedLoad(400)])
  await page.setViewportSize({ width: 390, height: 844 })
  await openLogs(page, last24h())
  await page.getByRole('button', { name: 'SQL', exact: true }).click()
  await page.getByLabel('SQL', { exact: true }).fill("SELECT service, count() AS n FROM logs WHER environment = 'production' GROUP BY service ORDER BY n DESC")
  await page.getByRole('button', { name: 'Run', exact: true }).click()
  const error = page.getByRole('alert')
  await expect(error).toContainText('Syntax error: failed at position 45 (environment)')
  await expectCaretUnder(error, 'environment')
  expect(errors).toEqual([])
})

async function expectCaretUnder(error: Locator, word: string) {
  const at = await error.evaluate((el, word) => {
    const walker = document.createTreeWalker(el, NodeFilter.SHOW_TEXT)
    for (let node = walker.nextNode(); node; node = walker.nextNode()) {
      const text = node.textContent ?? ''
      const line = text.indexOf('LINE ')
      if (line < 0) continue
      const box = (from: number) => {
        const range = document.createRange()
        range.setStart(node, from)
        range.setEnd(node, from + 1)
        return range.getBoundingClientRect()
      }
      const mistake = box(text.indexOf(word, line))
      const caret = box(text.indexOf('^', line))
      return { mistake: { x: mistake.left, y: mistake.top }, caret: { x: caret.left, y: caret.top }, lineHeight: parseFloat(getComputedStyle(node.parentElement!).lineHeight) }
    }
    return null
  }, word)
  expect(at, 'a LINE in the error').not.toBeNull()
  expect(Math.abs(at!.caret.x - at!.mistake.x)).toBeLessThan(2)
  expect(at!.caret.y - at!.mistake.y).toBeCloseTo(at!.lineHeight, 0)
}

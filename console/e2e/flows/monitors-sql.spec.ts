import { expect, test } from '@playwright/test'
import { ORG } from '../support/data'
import { expectEditorText, holdSqlQueries, releaseSqlQueries } from '../support/logs'
import { failedLoad, watchErrors } from '../support/screens'

// Threshold monitors with SQL on the form, with SQL queries on: a member
// switches a Threshold monitor to SQL, which opens with the Query's readable
// SQL, previews the groups the SQL finds, gets SQL that does not run back at
// the SQL editor, saves it, and sees its language on its page and the list.
// Edit opens it in SQL again, and saving keeps it SQL.

test.beforeAll(() => { holdSqlQueries() })
test.afterAll(() => { releaseSqlQueries() })

// The groups preview sends the SQL as it is typed, and only EventStore can
// say that it does not run. Console gives EventStore's refusal as a 400, as
// the Logs explorer's SQL run does, and the browser logs it.
const REFUSED_PREVIEW = failedLoad(400)

test('a member makes a Threshold monitor with SQL on the form, previews it, saves it and sees it in the list', async ({ page }) => {
  test.setTimeout(120_000)
  const errors = watchErrors(page, [REFUSED_PREVIEW])
  const name = `Flow SQL monitor ${Date.now()}`

  await page.goto(`/${ORG}/monitors/new`)
  await expect(page.getByRole('heading', { name: 'New monitor' })).toBeVisible()
  // The form starts on the first Project by name, which can be the Agent
  // Project of an earlier flow, with no dummy Logs.
  const project = page.getByRole('combobox', { name: 'Project' }).first()
  await project.click()
  await page.getByRole('option', { name: 'SolidTrace Project', exact: true }).click()
  await expect(project).toHaveText('SolidTrace Project')
  await page.getByLabel('Name').fill(name)
  await page.getByLabel('Over the last (minutes)').fill('1440')
  await page.getByLabel('Run every (minutes)').fill('60')
  await page.getByLabel('Threshold').fill('0')

  // The switch, as in the Logs explorer: SQL opens with the Query's readable SQL.
  const modes = page.getByRole('group', { name: 'Edit the Query in, or write SQL' })
  await modes.getByRole('button', { name: 'SQL', exact: true }).click()
  const box = page.getByLabel('SQL', { exact: true })
  await expectEditorText(box, /FROM logs/i)

  // A Match monitor runs a Query: the switch hides, and Threshold goes back to the SQL.
  await page.getByRole('group', { name: 'Kind' }).getByRole('button', { name: 'Match' }).click()
  await expect(page.getByText('A Match monitor runs a Query. Pick Threshold to go back to the SQL.')).toBeVisible()
  await expect(page.getByRole('group', { name: 'Edit the Query in', exact: true }).getByRole('button', { name: 'SQL', exact: true })).toHaveCount(0)
  await page.getByRole('group', { name: 'Kind' }).getByRole('button', { name: 'Threshold' }).click()
  await expect(modes.getByRole('button', { name: 'SQL', exact: true })).toHaveAttribute('aria-pressed', 'true')
  await expectEditorText(box, /FROM logs/i)

  // The preview lists the SQL's groups, with no chart.
  await box.fill('SELECT level, count() AS n FROM logs GROUP BY level')
  const wouldFire = page.locator('[data-monitor-groups]')
  await expect(wouldFire).toContainText(/\d+ groups? would fire now\./)
  await expect(wouldFire.locator('[data-group-firing="true"]').first()).toBeVisible()
  await expect(page.locator('[data-monitor-preview]')).toHaveCount(0)
  await expect(page.getByText('There is no chart: the SQL reads one range')).toBeVisible()

  // SQL that does not run: the preview gives ClickHouse's message in place of
  // the groups, and saving gives it at the SQL editor. The flow waits for the
  // preview, so that its refusal comes each time, not only when saving is slow.
  await box.fill('SELECT levl, count() AS n FROM logs GROUP BY levl')
  await expect(wouldFire.getByRole('alert')).toContainText('levl')
  await page.getByRole('button', { name: 'Create monitor' }).click()
  await expect(page.locator('[data-monitor-sql]').getByRole('alert').filter({ hasText: /^SQL can't run: / })).toBeVisible()

  await box.fill('SELECT level, count() AS n FROM logs GROUP BY level')
  await page.getByRole('button', { name: 'Create monitor' }).click()
  await expect(page.getByRole('heading', { name })).toBeVisible()
  await expect(page.getByText('Threshold monitor in SQL on')).toBeVisible()
  await expect(page.locator('[data-monitor-language]')).toHaveText('SQL')
  await expect(page.locator('[data-monitor-query]')).toHaveText('SELECT level, count() AS n FROM logs GROUP BY level')

  // The list shows its language.
  await page.getByRole('link', { name: 'Monitors' }).first().click()
  const row = page.locator(`[data-monitor-row="${name}"]`)
  await expect(row.locator('[data-monitor-language]')).toHaveText('SQL')

  // Edit opens it in SQL, and saving keeps it SQL.
  await row.getByRole('link', { name }).click()
  await page.getByRole('link', { name: 'Edit' }).click()
  await expect(page.getByRole('heading', { name: `Edit ${name}` })).toBeVisible()
  await expectEditorText(page.getByLabel('SQL', { exact: true }), 'SELECT level, count() AS n FROM logs GROUP BY level')
  await page.getByRole('button', { name: 'Save monitor' }).click()
  await expect(page.getByRole('heading', { name })).toBeVisible()
  await expect(page.locator('[data-monitor-language]')).toHaveText('SQL')

  await page.getByRole('button', { name: 'Delete' }).click()
  await page.getByRole('alertdialog').getByRole('button', { name: 'Delete monitor' }).click()
  await expect(page.locator(`[data-monitor-row="${name}"]`)).toHaveCount(0)
  expect(errors).toEqual([])
})

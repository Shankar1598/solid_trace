import { test, expect } from '@playwright/test'
import { execFileSync } from 'node:child_process'
import { resolve } from 'node:path'
import { ADMIN, MEMBER, ORG } from '../support/data'
import { watchErrors } from '../support/screens'

// Organization settings → Agent sessions → Task lists: an Admin turns on
// the task list of a captured repository with its checkbox, and a member
// reads which ones are on.
const ENTRY = 'flows.example/flowteam/*'
const consoleDir = resolve(__dirname, '../..')

const rails = (code: string) => execFileSync('mise', ['exec', '--', 'bin/rails', 'runner', code], {
  cwd: consoleDir, stdio: 'pipe', timeout: 120_000,
}).toString().trim()

const taskLists = () => rails(`print Organization.find_by!(slug: ${JSON.stringify(ORG)}).agent_project.task_list_repositories.join(",")`)

test.beforeAll(() => {
  rails(`
    org = Organization.find_by!(slug: ${JSON.stringify(ORG)})
    admin = User.find_by!(email: ${JSON.stringify(ADMIN.email)})
    project = org.agent_project
    result = if project
      AgentSessionsSettings.save(project: project, user: admin, entries: project.captured_repositories | [${JSON.stringify(ENTRY)}], confirmed: true)
    else
      AgentSessionsSettings.turn_on(organization: org, user: admin, entries: [${JSON.stringify(ENTRY)}], confirmed: true)
    end
    raise result.errors.inspect unless result.done?
    result.project.update!(task_list_repositories: [])
  `)
})

test.afterAll(() => {
  rails(`Organization.find_by!(slug: ${JSON.stringify(ORG)}).agent_project&.update!(task_list_repositories: [])`)
})

test('an Admin turns on the task list of a captured repository with its checkbox', async ({ page }) => {
  const errors = watchErrors(page)
  await page.goto(`/${ORG}/settings/agent_sessions`)
  const section = page.locator('[data-section="task-lists"]')
  const box = section.getByRole('checkbox', { name: ENTRY })
  await expect(box).not.toBeChecked()

  await box.click()
  await section.getByRole('button', { name: 'Save' }).click()
  await expect(page.getByText('Task lists saved')).toBeVisible()
  expect(taskLists()).toBe(ENTRY)
  await page.reload()
  await expect(section.getByRole('checkbox', { name: ENTRY })).toBeChecked()
  expect(errors).toEqual([])
})

test.describe('as a member', () => {
  test.use({ storageState: { cookies: [], origins: [] } })

  test('a member reads which task lists are on, with no checkbox', async ({ page }) => {
    rails(`Organization.find_by!(slug: ${JSON.stringify(ORG)}).agent_project.update!(task_list_repositories: [${JSON.stringify(ENTRY)}])`)
    const errors = watchErrors(page)
    await page.goto('/login')
    await page.fill('input[type=email]', MEMBER.email)
    await page.fill('input[type=password]', MEMBER.password)
    await page.click('button[type=submit]')
    await page.waitForURL(url => !url.pathname.startsWith('/login'))

    await page.goto(`/${ORG}/settings/agent_sessions`)
    const section = page.locator('[data-section="task-lists"]')
    await expect(section).toContainText(ENTRY)
    await expect(section).toContainText('Only an Admin can change this.')
    await expect(section.getByRole('checkbox')).toHaveCount(0)
    expect(errors).toEqual([])
  })
})

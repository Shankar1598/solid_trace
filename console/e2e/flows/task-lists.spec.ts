import { test, expect } from '@playwright/test'
import { execFileSync } from 'node:child_process'
import { resolve } from 'node:path'
import { ADMIN, MEMBER, ORG } from '../support/data'
import { watchErrors } from '../support/screens'
import { issueMcpToken, revokeTokens, setSetting } from '../support/settings'

const ENTRY = 'flows.example/flowteam/*'
const TOKEN_NAME = `e2e task lists ${Date.now().toString(36)}`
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
  revokeTokens(TOKEN_NAME)
})

test("an Admin's Claude turns on the task list of a captured repository, and the More settings box shows it", async ({ page, baseURL }) => {
  const errors = watchErrors(page)
  await page.goto(`/${ORG}/settings/agent_sessions`)
  await expect(page.locator('[data-section="task-lists"]')).toHaveCount(0)
  await expect(page.getByRole('checkbox', { name: ENTRY })).toHaveCount(0)
  const row = page.locator('[data-section="more-settings"] [data-setting="agent_sessions.task_list_repositories"]')
  await expect(row).not.toContainText(ENTRY)

  await setSetting(baseURL!, issueMcpToken(ADMIN.email, ORG, TOKEN_NAME), 'agent_sessions.task_list_repositories', [ENTRY])

  expect(taskLists()).toBe(ENTRY)
  await page.reload()
  await expect(row).toContainText(ENTRY)
  expect(errors).toEqual([])
})

test.describe('as a member', () => {
  test.use({ storageState: { cookies: [], origins: [] } })

  test('a member reads the captured repositories, with no form and no More settings box', async ({ page }) => {
    rails(`Organization.find_by!(slug: ${JSON.stringify(ORG)}).agent_project.update!(task_list_repositories: [${JSON.stringify(ENTRY)}])`)
    const errors = watchErrors(page)
    await page.goto('/login')
    await page.fill('input[type=email]', MEMBER.email)
    await page.fill('input[type=password]', MEMBER.password)
    await page.click('button[type=submit]')
    await page.waitForURL(url => !url.pathname.startsWith('/login'))

    await page.goto(`/${ORG}/settings/agent_sessions`)
    await expect(page.locator('[data-fact="agent-project"]')).toBeVisible()
    await expect(page.getByText(ENTRY, { exact: true }).first()).toBeVisible()
    await expect(page.locator('#captured_repositories')).toHaveCount(0)
    await expect(page.locator('[data-section="more-settings"]')).toHaveCount(0)
    await expect(page.locator('[data-section="task-lists"]')).toHaveCount(0)
    expect(errors).toEqual([])
  })
})

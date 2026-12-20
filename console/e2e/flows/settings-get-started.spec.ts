import { test, expect, type Page } from '@playwright/test'
import { ADMIN, ORG } from '../support/data'
import { rails } from '../support/rails'
import { watchErrors } from '../support/screens'

// A new Organization with Agent sessions off, a new member and a new admin:
// the person who opens Settings for the first time.
const NEW_ORG = `${ORG}-gs`
const NEW_MEMBER = { email: `gs-member-${ORG}@solidtrace.local`, password: 'password123' }
const NEW_ADMIN = { email: `gs-admin-${ORG}@solidtrace.local`, password: 'password123' }
const ENTRY = 'flows.example/flowteam/*'

test.use({ permissions: ['clipboard-read', 'clipboard-write'] })

test.beforeAll(() => {
  rails(`
    org = Organization.create!(name: "Get started flow", slug: ${JSON.stringify(NEW_ORG)})
    [[${JSON.stringify(NEW_MEMBER.email)}, :member], [${JSON.stringify(NEW_ADMIN.email)}, :admin]].each do |email, role|
      user = User.create!(name: "Flow #{role}", email: email, password: ${JSON.stringify(NEW_MEMBER.password)})
      OrganizationUser.create!(organization: org, user: user, role: role)
    end
    main = Organization.find_by!(slug: ${JSON.stringify(ORG)})
    main.agent_project || AgentSessionsSettings.turn_on(organization: main,
      user: User.find_by!(email: ${JSON.stringify(ADMIN.email)}), entries: [${JSON.stringify(ENTRY)}], confirmed: true)
  `)
})

test.afterAll(() => {
  rails(`
    User.where(email: [${JSON.stringify(NEW_MEMBER.email)}, ${JSON.stringify(NEW_ADMIN.email)}]).each do |user|
      ApiToken.where(user: user).delete_all
      OrganizationUser.where(user: user).delete_all
      user.destroy!
    end
    Organization.where(slug: ${JSON.stringify(NEW_ORG)}).each(&:destroy!)
  `)
})

const machineStep = (page: Page) => page.getByRole('region', { name: 'Set up this machine' })
const devStep = (page: Page) => page.getByRole('region', { name: 'Set up your dev environments' })
const mcpStep = (page: Page) => page.getByRole('region', { name: 'Connect Claude to SolidTrace (MCP)' })
const recording = (page: Page) => page.locator('[data-section="recording"]')
const clipboard = (page: Page) => page.evaluate(() => navigator.clipboard.readText())

async function signIn(page: Page, who: { email: string; password: string }) {
  await page.goto('/login')
  await page.fill('input[type=email]', who.email)
  await page.fill('input[type=password]', who.password)
  await page.click('button[type=submit]')
  await page.waitForURL(url => !url.pathname.startsWith('/login'))
}

test.describe('a new person', () => {
  test.use({ storageState: { cookies: [], origins: [] } })

  test('a new member clicks Settings once and gets the setup command, with Copy, Trouble? and the MCP step', async ({ page, baseURL }) => {
    const errors = watchErrors(page)
    const origin = new URL(baseURL!).origin
    await signIn(page, NEW_MEMBER)
    await page.goto(`/${NEW_ORG}/issues`)

    await page.getByRole('navigation', { name: 'Main' }).getByRole('link', { name: 'Settings', exact: true }).click()

    await expect(page).toHaveURL(new RegExp(`/${NEW_ORG}/settings$`))
    const step = machineStep(page)
    await expect(step).toBeVisible()
    await expect(step.getByRole('img', { name: 'Not done' })).toBeVisible()
    await expect(page.getByRole('link', { name: 'Get started', exact: true })).toHaveClass(/bg-secondary/)

    await page.evaluate(() => navigator.clipboard.writeText(''))
    await step.getByRole('button', { name: 'Copy command' }).click()
    await expect(page.getByText('Setup command copied')).toBeVisible()
    const command = await clipboard(page)
    expect(command).toMatch(/^curl -fsSL https:\/\/raw\.githubusercontent\.com\/Shankar1598\/solid_trace\/[^/]+\/cli\/setup-claude-code\.sh \| /)
    expect(command).toContain(`SOLIDTRACE_CONSOLE_URL=${origin}`)
    await expect(step.getByText(command, { exact: true })).toBeVisible()

    const login = step.getByText(new RegExp(`^solidtrace login .*${origin.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')}$`))
    const prompt = step.getByText(/Set up SolidTrace capture for Claude Code on this machine/)
    await expect(login).toBeHidden()
    await expect(prompt).toBeHidden()
    await step.getByText('Trouble?', { exact: true }).click()
    await expect(login).toBeVisible()
    await expect(prompt).toBeVisible()

    await expect(devStep(page)).toHaveCount(0)
    const mcp = mcpStep(page)
    await expect(mcp.getByRole('region', { name: 'Sign-in snippets' })
      .or(mcp.getByText(/Sign-in through the browser needs an HTTPS Console URL/))).toBeVisible()
    await expect(mcp.getByLabel('Token name', { exact: true })).toBeVisible()

    await expect(recording(page)).toContainText('An Admin turns on Agent sessions first')
    await expect(recording(page).getByRole('link')).toHaveCount(0)

    expect(errors).toEqual([])
  })

  test('a new member makes an API token in step 3, sees it in the list at once, and step 3 is done', async ({ page }) => {
    const errors = watchErrors(page)
    const name = `Get started ${Date.now()}`
    await signIn(page, NEW_MEMBER)
    await page.goto(`/${NEW_ORG}/settings`)

    const mcp = mcpStep(page)
    await expect(mcp.getByRole('img', { name: 'Not done' })).toBeVisible()
    await expect(mcp.getByText('No API tokens yet.')).toBeVisible()

    await mcp.getByLabel('Token name', { exact: true }).fill(name)
    await mcp.getByRole('button', { name: 'Make token' }).click()

    await expect(mcp.getByRole('region', { name: 'New API token' })).toContainText(/st_[A-Za-z0-9_-]{43}/)
    await expect(mcp.getByRole('table', { name: 'API tokens' }).getByRole('row').filter({ hasText: name })).toBeVisible()
    await expect(mcp.getByRole('img', { name: 'Done' })).toBeVisible()
    await expect(mcp.getByRole('img', { name: 'Not done' })).toHaveCount(0)
    expect(errors).toEqual([])
  })

  test('a new admin, with Agent sessions off, goes from Get started to Agent sessions in one click', async ({ page }) => {
    const errors = watchErrors(page)
    await signIn(page, NEW_ADMIN)
    await page.goto(`/${NEW_ORG}/settings`)

    await expect(machineStep(page)).toBeVisible()
    await recording(page).getByRole('link', { name: 'Turn on Agent sessions' }).click()

    await expect(page).toHaveURL(new RegExp(`/${NEW_ORG}/settings/agent_sessions$`))
    expect(errors).toEqual([])
  })
})

test('with Agent sessions on, the top line says where Console records', async ({ page }) => {
  const errors = watchErrors(page)
  const entries: string[] = JSON.parse(rails(`print Organization.find_by!(slug: ${JSON.stringify(ORG)}).agent_project.captured_repositories.to_json`).split('\n').pop()!)
  await page.goto(`/${ORG}/settings`)

  await expect(recording(page)).toContainText('Recording in:')
  for (const entry of entries) await expect(recording(page)).toContainText(entry)
  expect(errors).toEqual([])
})

test('an old Capture setup link and an old API tokens & MCP link open Get started, which holds their content', async ({ page }) => {
  const errors = watchErrors(page)

  await page.goto(`/${ORG}/settings/agent_sessions/setup`)
  await expect(page).toHaveURL(new RegExp(`/${ORG}/settings$`))
  await expect(machineStep(page).getByRole('button', { name: 'Copy command' })).toBeVisible()
  await expect(page.getByText(/extraKnownMarketplaces|OTEL_EXPORTER_OTLP_HEADERS/)).toHaveCount(0)

  await page.goto(`/${ORG}/settings/api_tokens`)
  await expect(page).toHaveURL(new RegExp(`/${ORG}/settings#mcp$`))
  await expect(mcpStep(page).getByLabel('Token name', { exact: true })).toBeVisible()
  expect(errors).toEqual([])
})
